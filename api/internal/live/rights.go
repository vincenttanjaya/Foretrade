package live

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/vincenttanjaya/Foretrade/api/internal/live/readonly"
)

// rights is what an exchange said of a key that can only read.
type rights struct {
	ref     string // which account it opens, or the key's hash
	ipBound *bool
	unified bool // Bitget
}

// keyProblem is a key that must not be used: it can do more than read, or
// nobody can tell. msg is for the user.
type keyProblem struct{ problem, msg string }

func (p *keyProblem) Error() string { return "live: " + p.problem }

// rightsOf asks venue what the key may do. Only an answer that names nothing
// but reading, in words known here, is no error.
func (s *Service) rightsOf(ctx context.Context, venue string, k readonly.Key) (rights, error) {
	if venue == VenueBinance {
		var d map[string]json.RawMessage
		if _, err := s.exchange.Get(ctx, readonly.BinanceRights, k, nil, &d); err != nil {
			return rights{}, err
		}
		r, err := binanceRights(d)
		r.ref = hashed(k.Key) // the answer has no account id: ownerOf may know it
		return r, err
	}
	var classic struct {
		UserID      any
		IPs         *json.RawMessage
		Authorities []string
	}
	_, err := s.exchange.Get(ctx, readonly.BitgetRights, k, nil, &classic)
	if err == nil {
		return bitgetRights(classic.UserID, classic.IPs, classic.Authorities)
	}
	if readonly.KindOf(err) != readonly.Unified {
		return rights{}, err
	}
	var d struct {
		UserID      any
		IPs         *json.RawMessage
		PermType    string
		Permissions []string
	}
	if _, err := s.exchange.Get(ctx, readonly.UnifiedRights, k, nil, &d); err != nil {
		return rights{}, err
	}
	return unifiedRights(d.UserID, d.IPs, d.PermType, d.Permissions)
}

// owned is a Binance account's ref when its own id is known, not only the key's hash.
const owned = "uid:"

// ownerOf is the id of the Binance account k opens, "" when a key that only
// reads futures is not told. It stands in the spot account's answer, the only
// place that has one; nothing else of that answer is kept.
func (s *Service) ownerOf(ctx context.Context, k readonly.Key) (string, error) {
	var d struct{ UID int64 }
	_, err := s.exchange.Get(ctx, readonly.BinanceOwner, k, url.Values{"omitZeroBalances": {"true"}}, &d)
	switch kind := readonly.KindOf(err); {
	case kind == readonly.BadKey || kind == readonly.NoRight || err == nil && d.UID <= 0:
		return "", nil
	case err != nil:
		return "", err
	}
	return owned + strconv.FormatInt(d.UID, 10), nil
}

// other reports that two refs name different accounts, as far as they tell.
func other(venue, a, b string) bool {
	return a != b && (venue == VenueBitget || strings.HasPrefix(a, owned) && strings.HasPrefix(b, owned))
}

// binanceBoxes are the rights Binance tells of a key, by the box that gives
// them in API Management. must: an answer without it is not the documented one.
//
// From documentation, not seen live: GET /sapi/v1/account/apiRestrictions in
// binance-sdk-wallet 14.2.0 and Binance's published spot API description. The
// page's own words can differ a little.
var binanceBoxes = []struct {
	field, box string
	must       bool
}{
	{"enableFutures", "Enable Futures", true},
	{"enableSpotAndMarginTrading", "Enable Spot & Margin Trading", true},
	{"enableMargin", "Enable Margin Loan, Repay & Transfer", true},
	{"enableWithdrawals", "Enable Withdrawals", true},
	{"enableInternalTransfer", "Enable Internal Transfer", true},
	{"permitsUniversalTransfer", "Permits Universal Transfer", true},
	{"enableVanillaOptions", "Enable European Options", true},
	{"enablePortfolioMarginTrading", "Enable Portfolio Margin Trading", false},
	{"enableFixApiTrade", "FIX API trading", false},
}

// binanceHarmless say nothing a key may do besides reading.
var binanceHarmless = []string{"ipRestrict", "enableReading", "enableFixReadOnly", "createTime", "tradingAuthorityExpirationTime"}

func unclear(venue, detail string) *keyProblem {
	return &keyProblem{problemUnclear, venueNames[venue] + "'s answer about what this key may do was not understood" + detail + ", and Foretrade uses no key it is not sure of."}
}

func binanceRights(d map[string]json.RawMessage) (rights, error) {
	flag := func(field string) (on, ok bool) {
		switch string(d[field]) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
		return false, false
	}
	var boxes, odd []string
	for _, b := range binanceBoxes {
		on, ok := flag(b.field)
		if _, there := d[b.field]; !ok && (there || b.must) {
			odd = append(odd, b.field)
		}
		if on {
			boxes = append(boxes, b.box)
		}
	}
	for field, v := range d {
		known := slices.Contains(binanceHarmless, field)
		for _, b := range binanceBoxes {
			known = known || b.field == field
		}
		if !known && string(v) != "false" && string(v) != "null" { // a right this code has not heard of
			odd = append(odd, field)
		}
	}
	reads, ok := flag("enableReading")
	if !ok {
		odd = append(odd, "enableReading")
	}
	bound, ok := flag("ipRestrict")
	if !ok {
		odd = append(odd, "ipRestrict")
	}
	switch {
	case len(boxes) > 0:
		return rights{}, &keyProblem{problemRights, "This key can do more than read. At Binance, open API Management, choose this key, then Edit restrictions, and untick: " + strings.Join(boxes, ", ") +
			". Leave only Enable Reading ticked."}
	case len(odd) > 0:
		return rights{}, unclear(VenueBinance, detail(odd))
	case !reads:
		return rights{}, &keyProblem{problemUnclear, "This key may not read. At Binance, tick Enable Reading and nothing else."}
	}
	return rights{ipBound: &bound}, nil
}

func detail(words []string) string {
	if n := named(words); n != "" {
		return " (" + n + ")"
	}
	return ""
}

// The codes Bitget tells of a classic key, GET /api/v2/spot/account/info
// ("Get Account Information"): from documentation, not seen live. Whatever is
// not in bitgetReads refuses the key.
var (
	bitgetReads  = []string{"coor", "cpor", "stor", "smor", "ttor", "wtor", "taxr", "chor", "p2pr"}
	bitgetWrites = map[string]string{
		"coow": "futures orders", "cpow": "futures holdings", "stow": "spot trading", "smow": "margin trading", "ttow": "copy trading",
		"wtow": "transfers", "wwow": "withdrawals", "chow": "subaccounts", "p2p": "P2P",
	}
)

func bitgetRights(user any, ips *json.RawMessage, codes []string) (rights, error) {
	r := rights{ipBound: bound(ips)}
	var writes, odd []string
	for _, c := range codes {
		if name, ok := bitgetWrites[c]; ok {
			writes = append(writes, name)
		} else if !slices.Contains(bitgetReads, c) {
			odd = append(odd, c)
		}
	}
	var ok bool
	r.ref, ok = number(user)
	switch {
	case len(writes) > 0:
		return r, bitgetTooMuch(writes)
	case len(odd) > 0 || len(codes) == 0 || !ok:
		return r, unclear(VenueBitget, detail(odd))
	case !slices.Contains(codes, "coor") || !slices.Contains(codes, "cpor"):
		return r, &keyProblem{problemUnclear, "This key can't read futures. At Bitget, edit the key and tick futures orders and futures holdings, with Read-only chosen."}
	}
	return r, nil
}

func bitgetTooMuch(what []string) *keyProblem {
	return &keyProblem{problemRights, "This key can do more than read. At Bitget, open API management, edit this key, choose Read-only, and untick: " + strings.Join(what, ", ") + "."}
}

// unifiedRights reads GET /api/v3/account/info ("Get Account Info"), which any
// key of a unified account may ask. From documentation, not seen live; the
// type of right is spelled in more than one way there.
func unifiedRights(user any, ips *json.RawMessage, kind string, permissions []string) (rights, error) {
	r := rights{ipBound: bound(ips), unified: true}
	var odd []string
	for _, p := range permissions {
		if p == "withdraw" {
			return r, bitgetTooMuch([]string{"withdrawals"})
		}
		if !slices.Contains([]string{"uta_mgt", "uta_trade", "copy_futures_position", "copy_futures_order"}, p) {
			odd = append(odd, p)
		}
	}
	var ok bool
	r.ref, ok = number(user)
	switch strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(kind)) {
	case "readonly":
	case "readandwrite", "readwrite":
		return r, &keyProblem{problemRights, "This key can do more than read. At Bitget, open API management, edit this key and choose Read-only instead of Read and write."}
	default:
		return r, unclear(VenueBitget, "")
	}
	switch {
	case len(odd) > 0 || !ok:
		return r, unclear(VenueBitget, detail(odd))
	case !slices.Contains(permissions, "uta_mgt") || !slices.Contains(permissions, "uta_trade"):
		return r, &keyProblem{problemUnclear, "This key can't read futures. At Bitget, edit the key and tick both UTA management and UTA trade, with Read-only chosen."}
	}
	return r, nil
}

// number is an account id, a string or a number in JSON.
func number(v any) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, v != "" && len(v) <= 64
	case float64:
		b, err := json.Marshal(v)
		return string(b), err == nil && v > 0
	}
	return "", false
}

// bound reports whether addresses are listed: a text or a list of them.
func bound(ips *json.RawMessage) *bool {
	if ips == nil {
		return nil
	}
	var text string
	var list []string
	switch {
	case json.Unmarshal(*ips, &text) == nil:
		return new(strings.TrimSpace(text) != "")
	case json.Unmarshal(*ips, &list) == nil:
		return new(len(list) > 0)
	}
	return nil
}
