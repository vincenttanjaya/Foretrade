package stress

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// leg is one position as the replay needs it.
type leg struct {
	Symbol string
	value  float64 // USD at today's mark, < 0 for a short
	terms  paper.PerpMargin
	// lev is the leverage set, 0 when unknown.
	lev int
	// own is an isolated position's money: its margin and open result. The rest
	// of the account doesn't stand behind it.
	isolated bool
	own      *float64
	line     *line // nil: left out, held at today's price
}

// holding is one account: its shared money and its legs.
type holding struct {
	equity     *float64 // behind the legs that aren't isolated; nil when unknown
	unmargined bool     // nothing is liquidated in it: the paper account on standard rules
	legs       []leg
	first      int32 // the grid's first day
	days       int   // its length
}

// stand is an account after a set of moves.
type stand struct {
	pnl     float64
	need    float64 // money that would have kept every part of it
	gone    bool    // its shared margin was used up, or an isolated position's
	lost    []int   // the isolated legs that were liquidated
	unknown bool    // for a part of it there is nothing to tell by
}

// after moves every leg's price to ratio × today's.
func (h *holding) after(ratio []float64) stand {
	var s stand
	shared, maintenance, any := 0.0, 0.0, false
	for i, l := range h.legs {
		value := l.value * ratio[i]
		pnl := value - l.value
		s.pnl += pnl
		if h.unmargined {
			continue
		}
		m := l.terms.Maintenance(math.Abs(value))
		switch {
		case !l.isolated:
			any, shared, maintenance = true, shared+pnl, maintenance+m
		case l.own == nil:
			s.unknown = true
		default:
			if short := m - (*l.own + pnl); short >= 0 {
				s.gone, s.need, s.lost = true, s.need+short, append(s.lost, i)
			}
		}
	}
	if any && h.equity == nil {
		s.unknown = true
	} else if any {
		if short := maintenance - (*h.equity + shared); short >= 0 {
			s.gone, s.need = true, s.need+short
		}
	}
	return s
}

// ratios are the legs' prices at day t against the end of day base: at the
// mark, or each at its own worst of that day. missing is the part of the
// measured exposure that had no price then; it is held still.
func (h *holding) ratios(base, t int, worst bool) (out []float64, missing []int) {
	out = make([]float64, len(h.legs))
	for i, l := range h.legs {
		out[i] = 1
		if l.line == nil {
			continue
		}
		p := l.line.mark[t]
		if worst {
			p = l.line.low[t]
			if l.value < 0 {
				p = l.line.high[t]
			}
		}
		if r := p / l.line.mark[base]; !math.IsNaN(r) {
			out[i] = r
		} else {
			missing = append(missing, i)
		}
	}
	return out, missing
}

func (h *holding) gross(legs []int) (part, all float64) {
	for i, l := range h.legs {
		if l.line == nil {
			continue
		}
		all += math.Abs(l.value)
		if slices.Contains(legs, i) {
			part += math.Abs(l.value)
		}
	}
	return part, all
}

// covered is the least of the measured exposure that must have had a price for a past stretch to count.
const covered = 0.8

func (h *holding) counts(missing []int) bool {
	part, all := h.gross(missing)
	return all > 0 && part <= (1-covered)*all
}

// Fates of an account over a past stretch.
const (
	Liquidated = "liquidated" // at the end of a day in it
	Maybe      = "maybe"      // only if every position had been at its own worst price of a day at once
	Kept       = "kept"
	Unknown    = "unknown" // the account's money isn't known
	None       = "none"    // nothing is liquidated in this account
)

// Past is one stretch of the past played on today's positions.
type Past struct {
	Kind    string `json:"kind"` // day | week | gap | shock
	From    string `json:"from"` // YYYY-MM-DD
	To      string `json:"to"`
	Weekend bool   `json:"weekend"` // a gap across a weekend, From its Saturday

	Pnl       float64  `json:"pnl"`       // of the whole move, whatever was liquidated on the way
	EquityPct *float64 `json:"equityPct"` // Pnl in % of the account's equity
	Fate      string   `json:"fate"`
	On        string   `json:"on"`      // the day it was liquidated, "" when it wasn't
	Lost      []string `json:"lost"`    // isolated positions liquidated on their own margin
	Need      float64  `json:"need"`    // collateral that was short at a day's end, at most
	NeedLow   float64  `json:"needLow"` // the same with every position at its worst price of the day at once
	Moves     []Move   `json:"moves"`   // the dearest first

	Missing    []string `json:"missing"`    // had no price then, so counted as unmoved
	MissingPct float64  `json:"missingPct"` // their share of the measured exposure
}

// Move is what one position did in it.
type Move struct {
	Symbol  string  `json:"symbol"`
	MovePct float64 `json:"movePct"`
	Pnl     float64 `json:"pnl"`
}

func (h *holding) date(t int) string { return date(h.first + int32(t)) }

func date(day int32) string { return time.Unix(int64(day)*86400, 0).UTC().Format(time.DateOnly) }

// stretch plays the days from..to, from the end of the day before from.
func (h *holding) stretch(kind string, from, to int) Past {
	p := Past{Kind: kind, From: h.date(from), To: h.date(to)}
	for t := from; t <= to; t++ {
		at, _ := h.ratios(from-1, t, false)
		low, _ := h.ratios(from-1, t, true)
		h.note(&p, h.after(at), h.after(low), h.date(t))
	}
	ratio, missing := h.ratios(from-1, to, false)
	h.close(&p, ratio, missing)
	return p
}

// note takes one day's end and its worst into p.
func (h *holding) note(p *Past, at, low stand, day string) {
	p.Need, p.NeedLow = max(p.Need, at.need), max(p.NeedLow, at.need, low.need)
	for _, i := range at.lost {
		if name := h.legs[i].Symbol; !slices.Contains(p.Lost, name) {
			p.Lost = append(p.Lost, name)
		}
	}
	switch {
	case h.unmargined:
		p.Fate = None
	case at.gone && p.Fate != Liquidated:
		p.Fate, p.On = Liquidated, day
	case p.Fate == Liquidated:
	case low.gone:
		p.Fate = Maybe
	case p.Fate == Maybe:
	case at.unknown:
		p.Fate = Unknown
	default:
		p.Fate = cmp.Or(p.Fate, Kept)
	}
}

// close fills in what the whole move came to.
func (h *holding) close(p *Past, ratio []float64, missing []int) {
	p.Moves, p.Missing = []Move{}, []string{}
	if p.Lost == nil {
		p.Lost = []string{}
	}
	for i, l := range h.legs {
		if l.line == nil && p.Kind != kindShock || slices.Contains(missing, i) {
			continue
		}
		pnl := l.value * (ratio[i] - 1)
		p.Pnl += pnl
		p.Moves = append(p.Moves, Move{l.Symbol, (ratio[i] - 1) * 100, pnl})
	}
	slices.SortStableFunc(p.Moves, func(a, b Move) int { return cmp.Compare(a.Pnl, b.Pnl) })
	for _, i := range missing {
		p.Missing = append(p.Missing, h.legs[i].Symbol)
	}
	if part, all := h.gross(missing); all > 0 {
		p.MissingPct = part / all * 100
	}
}

const (
	kindDay   = "day"
	kindWeek  = "week"
	kindGap   = "gap"
	kindShock = "shock"

	worstDays, worstWeeks, worstGaps = 5, 3, 3
)

// History is the replay of everything that is covered.
type History struct {
	Days       int     `json:"days"`       // single days played
	Liquidated int     `json:"liquidated"` // of them, how many end with a liquidation
	Maybe      int     `json:"maybe"`      // and how many more could have had one within the day
	Need       float64 `json:"need"`       // collateral that would have outlasted every one of them at its end
	From       string  `json:"from"`       // "" without a day
	To         string  `json:"to"`
	WorstDays  []Past  `json:"worstDays"` // the dearest first, losses only
	WorstWeeks []Past  `json:"worstWeeks"`
	WorstGaps  []Past  `json:"worstGaps"`
}

type played struct {
	at  int // the last day of it, or a gap's key
	pnl float64
}

func dearest(a, b played) int { return cmp.Or(cmp.Compare(a.pnl, b.pnl), b.at-a.at) }

// replay plays every past day, week and closure of the grid.
func (h *holding) replay() History {
	out := History{WorstDays: []Past{}, WorstWeeks: []Past{}, WorstGaps: []Past{}}
	var days, weeks []played
	for t := 1; t < h.days; t++ {
		at, missing := h.ratios(t-1, t, false)
		if h.counts(missing) {
			s := h.after(at)
			days = append(days, played{t, s.pnl})
			if out.Days++; out.Days == 1 {
				out.From = h.date(t)
			}
			out.To, out.Need = h.date(t), max(out.Need, s.need)
			if s.gone {
				out.Liquidated++
			} else if low, _ := h.ratios(t-1, t, true); h.after(low).gone {
				out.Maybe++
			}
		}
		if t >= 7 {
			if at, missing := h.ratios(t-7, t, false); h.counts(missing) {
				weeks = append(weeks, played{t, h.after(at).pnl})
			}
		}
	}
	slices.SortFunc(days, dearest)
	for _, d := range days {
		if d.pnl >= 0 || len(out.WorstDays) == worstDays {
			break
		}
		out.WorstDays = append(out.WorstDays, h.stretch(kindDay, d.at, d.at))
	}
	// Weeks that share a day are one bad week told twice.
	slices.SortFunc(weeks, dearest)
	var taken []int
	for _, w := range weeks {
		if w.pnl >= 0 || len(out.WorstWeeks) == worstWeeks {
			break
		}
		if slices.ContainsFunc(taken, func(t int) bool { return max(t-w.at, w.at-t) < 7 }) {
			continue
		}
		taken = append(taken, w.at)
		out.WorstWeeks = append(out.WorstWeeks, h.stretch(kindWeek, w.at-6, w.at))
	}
	out.WorstGaps = h.gaps()
	return out
}

// gaps are the worst moves between a close and the next open.
func (h *holding) gaps() []Past {
	keys := map[int32]bool{}
	for _, l := range h.legs {
		if l.line != nil {
			for k := range l.line.gaps {
				keys[k] = true
			}
		}
	}
	var all []played
	at := func(key int32) (ratio []float64, missing []int) {
		ratio = make([]float64, len(h.legs))
		for i, l := range h.legs {
			ratio[i] = 1
			if l.line == nil {
				continue
			}
			if g, ok := l.line.gaps[key]; ok {
				ratio[i] = 1 + g
			} else if k := int(key - h.first); k < 1 || k >= h.days || math.IsNaN(l.line.mark[k-1]) {
				missing = append(missing, i) // not listed yet, unlike a market that was simply open
			}
		}
		return ratio, missing
	}
	for key := range keys {
		if ratio, missing := at(key); h.counts(missing) {
			all = append(all, played{int(key), h.after(ratio).pnl})
		}
	}
	slices.SortFunc(all, dearest)
	out := []Past{}
	for _, g := range all {
		if g.pnl >= 0 || len(out) == worstGaps {
			break
		}
		ratio, missing := at(int32(g.at))
		p := Past{Kind: kindGap, From: date(int32(g.at)), To: date(int32(g.at)), Weekend: weekday(int32(g.at)) == saturday}
		if p.Weekend {
			p.To = date(int32(g.at) + 1)
		}
		s := h.after(ratio)
		h.note(&p, s, s, p.From)
		h.close(&p, ratio, missing)
		// A market that didn't close that night has no gap to show.
		p.Moves = slices.DeleteFunc(p.Moves, func(m Move) bool { return m.MovePct == 0 })
		out = append(out, p)
	}
	return out
}

// room is how far everything can go against the account at once, in percent of
// each price, before something in it is liquidated; of is the isolated
// position that goes first, "" for the shared margin. ok is false when it
// can't be told, room is nil when no such move does it.
func (h *holding) room() (room *float64, of string, ok bool) {
	if h.unmargined || len(h.legs) == 0 {
		return nil, "", true
	}
	try := func(legs []leg, equity *float64) (float64, bool) {
		part := holding{equity: equity, legs: legs}
		gone := func(x float64) bool {
			ratio := make([]float64, len(legs))
			for i, l := range legs {
				if ratio[i] = 1 + x; l.value > 0 {
					ratio[i] = max(1-x, 0)
				}
			}
			return part.after(ratio).gone
		}
		lo, hi := 0.0, 5.0
		if gone(lo) {
			return 0, true
		}
		if !gone(hi) {
			return 0, false
		}
		for range 50 {
			if mid := (lo + hi) / 2; gone(mid) {
				hi = mid
			} else {
				lo = mid
			}
		}
		return hi * 100, true
	}
	ok = true
	var shared []leg
	take := func(x float64, found bool, name string) {
		if found && (room == nil || x < *room) {
			room, of = &x, name
		}
	}
	for _, l := range h.legs {
		switch {
		case !l.isolated:
			shared = append(shared, l)
		case l.own == nil:
			ok = false
		default:
			x, found := try([]leg{l}, nil)
			take(x, found, l.Symbol)
		}
	}
	if len(shared) > 0 {
		if h.equity == nil {
			return room, of, false
		}
		x, found := try(shared, h.equity)
		take(x, found, "")
	}
	return room, of, ok
}
