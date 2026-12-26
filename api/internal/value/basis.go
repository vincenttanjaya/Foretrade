package value

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// Keys of a Basis's figures.
const (
	FigPrice   = "price"
	FigFrom52w = "from52w"
	FigPE      = "pe"
	FigEPS     = "eps"
	FigRevenue = "revenue"
	FigMargin  = "margin"
	FigFCF     = "fcf"
	FigNetDebt = "netDebt"
	FigDebt    = "debtEbitda"
)

// Figure is one number of a Basis. Without a Value it is unknown, and Why says so.
type Figure struct {
	Key    string   `json:"key"`
	Label  string   `json:"label"`
	Value  *float64 `json:"value"`
	Unit   string   `json:"unit"` // %, x or a currency
	Text   string   `json:"text"` // the value as written
	To     string   `json:"to"`   // the day it reaches
	Filed  string   `json:"filed"`
	Source string   `json:"source"`
	Why    string   `json:"why"`
}

// Basis is what is known of a company at one moment, small enough to keep: what
// a saved reason (internal/reasons) stores, and holds against a later one.
type Basis struct {
	Currency   string     `json:"currency"`         // the price's
	Accounts   string     `json:"accountsCurrency"` // "" without accounts
	PriceDate  string     `json:"priceDate"`
	MeasuredAt *time.Time `json:"measuredAt"`
	Fit        string     `json:"fit"`
	Business   PartSum    `json:"business"`
	Cheap      PartSum    `json:"cheap"`
	Pressure   PartSum    `json:"pressure"`
	Trap       []Warning  `json:"trap"`
	Figures    []Figure   `json:"figures"`
}

// Figure is the one with this key; ok is false when the company has none of
// its kind (a bank's margin).
func (b Basis) Figure(key string) (Figure, bool) {
	for _, f := range b.Figures {
		if f.Key == key {
			return f, true
		}
	}
	return Figure{}, false
}

// Company is a company now, with the accounts behind it.
type Company struct {
	Symbol, Name string
	Basis        Basis
	book         *book
	splits       []yahoo.Split
	now          time.Time
}

// Company reads what a reason is saved with and compared to. Like Snapshot, it
// reads the database only.
func (s *Service) Company(ctx context.Context, symbol string) (*Company, error) {
	snap, err := s.Snapshot(ctx, symbol)
	if err != nil {
		return nil, err
	}
	c := &Company{Symbol: snap.Symbol, Name: snap.Name, now: s.now(), Basis: Basis{Currency: snap.Currency, Accounts: snap.Accounts,
		PriceDate: snap.PriceDate, MeasuredAt: snap.MeasuredAt, Fit: snap.Fit, Business: sum(snap.Business), Cheap: sum(snap.Cheap),
		Pressure: sum(snap.Pressure), Trap: snap.Trap}}
	var raw, spl []byte
	err = s.d.DB.QueryRow(ctx, "select measured, splits from value_companies where symbol = $1", snap.Symbol).Scan(&raw, &spl)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var r *record
	if raw != nil {
		if err := errors.Join(json.Unmarshal(raw, &r), json.Unmarshal(spl, &c.splits)); err != nil {
			return nil, err
		}
	}
	c.Basis.Figures = figures(r, companies[snap.Symbol], snap.Reason)
	if r == nil {
		return c, nil
	}
	facts, err := loadFacts(ctx, s.d, snap.Symbol, r.Source)
	if err != nil {
		return nil, err
	}
	c.book = newBook(facts, c.splits)
	return c, nil
}

// figures picks a record's numbers. A line that says nothing about this kind of
// company is left out; one the source lacks stays, unknown.
func figures(r *record, co company, unread string) []Figure {
	if r == nil {
		r = &record{}
	}
	src := sourceName(r.Source)
	var out []Figure
	add := func(key, label, unit string, v *float64, to, filed, source, why string) {
		f := Figure{Key: key, Label: label, Unit: unit}
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			f.Why = why
			if r.PriceDate == "" {
				f.Why = unread
			}
		} else {
			x := *v
			f.Value, f.Text, f.To, f.Filed, f.Source = &x, Say(key, unit, x), to, filed, source
		}
		out = append(out, f)
	}
	at := func(f *figure) (v *float64, to, filed string) {
		if f == nil {
			return nil, "", ""
		}
		return &f.V, f.To, f.Filed
	}

	var price, high *float64
	if r.Price > 0 {
		price = &r.Price
	}
	if r.From52w != nil {
		high = &r.From52w.Pct
	}
	add(FigPrice, "Price", r.Currency, price, r.PriceDate, "", "Yahoo Finance", "No price.")
	add(FigFrom52w, "From its 52-week high", "%", high, r.PriceDate, "", "Yahoo Finance", "No 52-week high.")
	why := "There is no P/E."
	if r.NoPE != "" {
		why = r.NoPE
	} else if r.EPS != nil && r.EPS.V <= 0 {
		why = "No P/E for a loss."
	}
	add(FigPE, "P/E, last twelve months", "x", r.PE, r.PriceDate, "", "Yahoo Finance", why)

	v, to, filed := at(r.EPS)
	why = "The source has no full year of earnings per share."
	if r.NoPE != "" && !strings.HasPrefix(r.NoPE, noRate) {
		v, why = nil, r.NoPE // the per-share figures themselves are in doubt
	}
	add(FigEPS, "Earnings per share, twelve months", r.Accounts, v, to, filed, src, why)

	v, to, filed = nil, "", ""
	if c := r.Revenue; c != nil {
		v, to, filed = at(&c.Now)
		if c.Since != nil { // Now is an older full year; this is the last twelve months
			v, to, filed = at(c.Since)
		}
	}
	add(FigRevenue, "Revenue, twelve months", r.Accounts, v, to, filed, src, "The source has no two comparable years of revenue.")
	if co.Bank {
		return out
	}
	add(FigMargin, "Operating margin", "%", r.Margin, r.MarginTo, "", src, "The source has no year of operating income and revenue.")
	v, to, filed = at(r.FCF)
	add(FigFCF, "Free cash flow, twelve months", r.Accounts, v, to, filed, src, "The source has no full year of cash flow.")
	v, to, filed = at(r.NetDebt)
	add(FigNetDebt, "Net debt", r.Accounts, v, to, filed, src, "The source has no debt and cash figures.")
	if v != nil && *v > 0 {
		add(FigDebt, "Net debt to EBITDA", "x", r.DebtToOp, to, filed, src, "The source has no EBITDA to set the debt against.")
	}
	return out
}

// Say writes a figure's value the way the ideas pages do.
func Say(key, unit string, v float64) string {
	switch {
	case key == FigPrice && v > 0 && v < 1: // a coin: four digits that mean something
		return unit + " " + strconv.FormatFloat(v, 'f', 3-int(math.Floor(math.Log10(v))), 64)
	case key == FigPrice && math.Abs(v) < 10_000:
		return fmt.Sprintf("%s %.2f", unit, v)
	case key == FigPrice:
		s := fmt.Sprintf("%.0f", v)
		for i := len(s) - 3; i > 0; i -= 3 {
			s = s[:i] + "," + s[i:]
		}
		return unit + " " + s
	case key == FigNetDebt && v <= 0:
		return money(-v, unit) + " more cash than debt"
	case unit == "%":
		return pct(v)
	case unit == "x":
		return num(v) + "×"
	}
	return money(v, unit)
}

// Again is what the source says today about the period (or the balance) that
// ended on to: another figure than was kept then is a correction. ok is false
// when it cannot say, or key is no line of the accounts.
func (c *Company) Again(key, to string) (v float64, ok bool) {
	end := parse(to)
	if c.book == nil || end.IsZero() {
		return 0, false
	}
	year := func(spans []span) (float64, bool) { s, ok := yearEnding(spans, end); return s.V, ok }
	balance := func(concept string) (float64, bool) {
		for _, s := range c.book.known(concept, c.now) {
			if near(s.End, end) {
				return s.V, true
			}
		}
		return 0, false
	}
	switch key {
	case FigEPS:
		return year(c.book.flows(cEPS, c.now))
	case FigRevenue:
		return year(c.book.flows(cRevenue, c.now))
	case FigMargin:
		op, ok1 := year(c.book.operating(c.now))
		rev, ok2 := year(c.book.flows(cRevenue, c.now))
		p := pctOf(op, rev)
		if !ok1 || !ok2 || p == nil {
			return 0, false
		}
		return *p, true
	case FigFCF:
		cfo, ok1 := year(c.book.flows(cCFO, c.now))
		capex, ok2 := year(c.book.flows(cCapex, c.now))
		return cfo - capex, ok1 && ok2
	case FigNetDebt:
		debt, ok1 := balance(cDebt)
		cash, ok2 := balance(cCash)
		return debt - cash, ok1 && ok2
	}
	return 0, false
}

// Split is how many of today's shares one share of a past day became: 10 after
// a 10-for-1 split, 1 without any. A price or a per-share figure kept that day
// is divided by it.
func (c *Company) Split(since string) float64 {
	ratio := 1.0
	for _, s := range c.splits {
		if d := dstr(s.At); s.Ratio > 0 && d > since && d <= c.Basis.PriceDate {
			ratio *= s.Ratio
		}
	}
	return ratio
}
