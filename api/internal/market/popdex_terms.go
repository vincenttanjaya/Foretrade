package market

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PopDEX's margin terms, read without a key: which contracts trade
// (market/tickers), their margin steps (config/futures-tier) and funding caps
// (config/symbols). internal/venues compares them with the last ones and
// decides what to believe; nothing here is put in force.
//
// The tickers' shape is known from live answers. What a margin step's fields
// are called is NOT: config/futures-tier could not be read from the machine
// this was written on, only its address and its figures were recorded
// (paper/perp_terms.go). So a step is read by any of the names exchanges give
// those fields, each must be there exactly once, and an answer that has them
// under another name is an error that lists the names it does have.

// PopdexTier is one margin step: it holds for the part of a position's value up to UpTo.
type PopdexTier struct {
	UpTo            float64
	MaxLeverage     int
	MaintenanceRate float64
}

// PopdexTerms is one read of PopDEX's lists. Each of the three can fail on its
// own; a map is nil exactly where its error is not.
type PopdexTerms struct {
	Status    map[string]string // by contract ("NVDAUSDT"), as PopDEX words it: "Trading"
	StatusErr error

	Tiers    map[string][]PopdexTier // ascending; not checked for sense
	Bad      []string                // contracts whose steps could not be read
	TiersErr error

	FundingCaps    map[string]float64 // on the 8-hour rate
	FundingCapsErr error
}

// PopdexTrading is PopDEX's word for a contract that takes orders.
const PopdexTrading = "Trading"

const (
	popdexConfigPages = 40 // more is not a list of contracts
	popdexConfigPause = 200 * time.Millisecond
)

// ReadPopdexTerms reads the three lists, one request at a time.
func (c *Client) ReadPopdexTerms(ctx context.Context) PopdexTerms {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var out PopdexTerms
	out.Status, out.StatusErr = c.popdexStatus(ctx)
	out.Tiers, out.Bad, out.TiersErr = c.popdexTiers(ctx)
	out.FundingCaps, out.FundingCapsErr = c.popdexFundingCaps(ctx)
	return out
}

type popdexRow = map[string]json.RawMessage

// popdexList reads every page of a list. A page that fails fails the whole
// list: half of one would read as contracts that are gone.
func (c *Client) popdexList(ctx context.Context, path string, q url.Values) ([]popdexRow, error) {
	const page = 100
	q.Set("limit", strconv.Itoa(page))
	var out []popdexRow
	seen := map[string]bool{}
	for cursor := "0"; !seen[cursor]; {
		if len(seen) == popdexConfigPages {
			return nil, fmt.Errorf("%w: popdex: %s: more than %d pages", ErrUpstream, path, popdexConfigPages)
		}
		if seen[cursor] = true; len(seen) > 1 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(popdexConfigPause):
			}
		}
		q.Set("cursor", cursor)
		var rows []popdexRow
		next, _, err := c.popdexRead(ctx, path, q, &rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(rows) == 0 || next == "" {
			break
		}
		cursor = next
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: popdex: %s: an empty list", ErrUpstream, path)
	}
	return out, nil
}

func (c *Client) popdexStatus(ctx context.Context) (map[string]string, error) {
	rows, err := c.popdexList(ctx, "market/tickers", url.Values{"category": {"Futures"}})
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range rows {
		name, status := popdexText(r["symbol"]), popdexText(r["status"])
		if name == "" || status == "" {
			return nil, popdexUnread("tickers", r)
		}
		out[name] = status
	}
	return out, nil
}

// The names a step's figures go by, lower case.
var (
	tierContract    = []string{"symbol", "contract"}
	tierUpTo        = []string{"maxtiervalue", "maxvalue", "endunit", "upperbound", "maxnotional", "notionalcap", "positionlimit", "maxpositionvalue", "upto"}
	tierLeverage    = []string{"leverage", "maxleverage"}
	tierMaintenance = []string{"mmr", "maintenancemarginrate", "maintenancemarginratio", "maintmarginrate", "maintmarginratio", "keepmarginrate", "maintenancerate"}
	tierFrom        = []string{"mintiervalue", "minvalue", "startunit", "lowerbound", "minnotional", "notionalfloor", "minpositionvalue"}
)

// popdexField is the field of r called one of names; ok is false when it has none, or two and it is unclear which is meant.
func popdexField(r popdexRow, names []string) (json.RawMessage, bool) {
	var found json.RawMessage
	n := 0
	for k, v := range r {
		if slices.Contains(names, strings.ToLower(k)) {
			found = v
			n++
		}
	}
	return found, n == 1
}

// popdexTiers are the margin steps by contract. The list has a row per step,
// or a row per contract with the steps in one array: both are read.
func (c *Client) popdexTiers(ctx context.Context) (by map[string][]PopdexTier, bad []string, err error) {
	rows, err := c.popdexList(ctx, "config/futures-tier", url.Values{})
	if err != nil {
		return nil, nil, err
	}
	type step struct {
		PopdexTier
		from float64 // -1 where the row does not say
	}
	steps, wrong := map[string][]step{}, map[string]bool{}
	for _, r := range rows {
		raw, ok := popdexField(r, tierContract)
		name := popdexText(raw)
		if !ok || name == "" {
			return nil, nil, popdexUnread("futures-tier", r)
		}
		list := []popdexRow{r}
		for _, v := range r {
			var inner []popdexRow
			if json.Unmarshal(v, &inner) == nil && len(inner) > 0 {
				list = inner
			}
		}
		for _, x := range list {
			upTo, ok1 := popdexField(x, tierUpTo)
			leverage, ok2 := popdexField(x, tierLeverage)
			rate, ok3 := popdexField(x, tierMaintenance)
			if !ok1 || !ok2 || !ok3 {
				return nil, nil, popdexUnread("futures-tier", x)
			}
			s := step{from: -1}
			var okUpTo, okLeverage, okRate, okFrom bool
			var lev float64
			s.UpTo, okUpTo = popdexNumber(upTo)
			lev, okLeverage = popdexNumber(leverage)
			s.MaintenanceRate, okRate = popdexNumber(rate)
			okFrom = true
			if from, ok := popdexField(x, tierFrom); ok {
				s.from, okFrom = popdexNumber(from)
			}
			if s.MaxLeverage = int(lev); !okUpTo || !okLeverage || !okRate || !okFrom || lev != math.Trunc(lev) || math.Abs(lev) > 1e6 {
				wrong[name] = true
				continue
			}
			if !slices.Contains(steps[name], s) { // a row again on the next page, when the list moved
				steps[name] = append(steps[name], s)
			}
		}
	}
	by = map[string][]PopdexTier{}
	for name, list := range steps {
		slices.SortFunc(list, func(a, b step) int { return cmp.Compare(a.UpTo, b.UpTo) })
		before := 0.0
		for _, s := range list {
			if s.from >= 0 && math.Abs(s.from-before) > 1+before*1e-6 { // one unit of slack: some exchanges start a step a dollar on
				wrong[name] = true // a step between them is missing
			}
			by[name], before = append(by[name], s.PopdexTier), s.UpTo
		}
	}
	for name := range wrong {
		delete(by, name)
	}
	return by, slices.Sorted(maps.Keys(wrong)), nil
}

func (c *Client) popdexFundingCaps(ctx context.Context) (map[string]float64, error) {
	rows, err := c.popdexList(ctx, "config/symbols", url.Values{"category": {"Futures"}})
	if err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for _, r := range rows {
		name := popdexText(r["symbol"])
		limit, ok := popdexNumber(r["fundingCap"])
		if name == "" || r["fundingCap"] == nil {
			return nil, popdexUnread("symbols", r)
		}
		if ok {
			out[name] = limit
		}
	}
	return out, nil
}

// popdexText is a JSON string, "" for anything else.
func popdexText(raw json.RawMessage) (s string) {
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// popdexNumber is a finite JSON number, or a string that is one.
func popdexNumber(raw json.RawMessage) (float64, bool) {
	s := popdexText(raw)
	if s == "" {
		s = string(raw)
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && finite(v)
}

// popdexUnread is a list whose rows are not what this file expects. It names
// what they do have, so one log line is enough to correct it.
func popdexUnread(what string, r popdexRow) error {
	names := slices.Sorted(maps.Keys(r))
	return fmt.Errorf("%w: popdex: %s: %w: a row has %s", ErrUpstream, what, ErrPopdexShape, clipText(strings.Join(names, ", "), 300))
}

// ErrPopdexShape: PopDEX answered with a list this server cannot read.
var ErrPopdexShape = errors.New("an unknown shape")

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
