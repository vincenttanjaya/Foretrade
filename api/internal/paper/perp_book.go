package paper

import (
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// ContractTerms are the margin terms a venue publishes for one contract, as
// they are stored and compared (internal/venues).
type ContractTerms struct {
	Tiers      []PerpTier `json:"tiers"`
	FundingCap float64    `json:"fundingCap"` // on the 8-hour rate
}

// MaxLeverage is the cap of a small position, 0 without terms.
func (t *ContractTerms) MaxLeverage() int {
	if t == nil || len(t.Tiers) == 0 {
		return 0
	}
	return t.Tiers[0].MaxLeverage
}

// What a contract can be besides trading (perpTerms.Status).
const (
	Halted   = "halted"
	Delisted = "delisted"
)

// Entry is a PopDEX contract in a TermsBook.
type Entry struct {
	ContractTerms
	AsOf, Since time.Time // last seen published, first seen
	Status      string    // Halted, Delisted or ""
}

// TermsBook is PopDEX's terms of every contract at one moment. It is never
// changed once made, so any number of readers share it.
type TermsBook struct {
	by   map[string]perpTerms // by the name before "USDT"
	read time.Time            // when PopDEX last answered with the whole list; zero: these are the recorded ones
}

// termsInForce is what every calculation reads.
// ponytail: each lookup loads it anew, so a calculation over several positions
// that runs in the very moment a change is put in force can mix the two once.
// The next read, 15 seconds later at most, is right.
var termsInForce atomic.Pointer[TermsBook]

// InForce is the terms everything here computes with.
func InForce() *TermsBook { return termsInForce.Load() }

// SetTerms puts b in force; nil goes back to the recorded table.
func SetTerms(b *TermsBook) {
	if b == nil {
		b = RecordedBook()
	}
	termsInForce.Store(b)
}

// RecordedBook is the table typed in at perp_terms.go.
func RecordedBook() *TermsBook { return &TermsBook{by: perpContracts} }

// Recorded is that table by contract, and its day.
func Recorded() (by map[string]ContractTerms, on time.Time) {
	by = make(map[string]ContractTerms, len(perpContracts))
	for _, t := range perpContracts {
		by[t.Contract] = ContractTerms{t.Tiers, t.fundingCap}
	}
	on, _ = time.Parse(time.DateOnly, perpTermsAsOf)
	return by, on
}

// With is b with the contracts ("NVDAUSDT") of changed as given, the ones that
// are nil left out, last read at read (zero keeps b's). Entries whose steps
// make no sense are refused: what b says of them stays.
func (b *TermsBook) With(changed map[string]*Entry, read time.Time) *TermsBook {
	next := &TermsBook{by: maps.Clone(b.by), read: read}
	if read.IsZero() {
		next.read = b.read
	}
	for contract, e := range changed {
		name, usdt := strings.CutSuffix(contract, "USDT")
		switch {
		case !usdt || name == "":
		case e == nil:
			delete(next.by, name)
		case CheckTerms(e.ContractTerms) == nil:
			next.by[name] = perpTerms{MaxLeverage: e.Tiers[0].MaxLeverage, Tiers: e.Tiers, Contract: contract, fundingCap: e.FundingCap,
				AsOf: day(e.AsOf), Since: day(e.Since), Status: e.Status}
		}
	}
	return next
}

func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// ReadAt is when PopDEX last answered with its whole list, zero when it never has.
func (b *TermsBook) ReadAt() time.Time { return b.read }

// AsOf is the day b's terms are of.
func (b *TermsBook) AsOf() string {
	if b.read.IsZero() {
		return perpTermsAsOf
	}
	return day(b.read)
}

// Says is where the terms come from, for the user.
func (b *TermsBook) Says() string {
	if b.read.IsZero() {
		return "Leverage caps, margin tiers, the taker fee and the funding cap are PopDEX's published figures of " + perpTermsAsOf + ", written down that day and not confirmed since. It can change them at any time."
	}
	return "Leverage caps, margin tiers and the funding cap are PopDEX's published figures, last read on " + b.AsOf() + ". The taker fee is the one it published on " + perpTermsAsOf + ". It can change them at any time."
}

// The widest terms any exchange is known to offer, with room. Past them a figure is a misread.
const (
	mostLeverage      = 200
	leastMaintenance  = 0.0005
	mostFundingCap    = 0.25
	mostPositionValue = 1e11
	mostTiers         = 60
)

// CheckTerms is why t cannot be a contract's terms, nil when it can. The
// formulas rely on it: steps rise in value, leverage never rises with them and
// maintenance never falls, and the margin at a step's own leverage covers its maintenance.
func CheckTerms(t ContractTerms) error {
	if len(t.Tiers) == 0 || len(t.Tiers) > mostTiers {
		return fmt.Errorf("%d steps", len(t.Tiers))
	}
	if !(t.FundingCap > 0 && t.FundingCap <= mostFundingCap) {
		return fmt.Errorf("a funding cap of %v", t.FundingCap)
	}
	before := PerpTier{MaxLeverage: mostLeverage, MaintenanceRate: leastMaintenance}
	for i, x := range t.Tiers {
		switch {
		case !(x.UpTo > before.UpTo && x.UpTo <= mostPositionValue):
			return fmt.Errorf("step %d ends at %v after %v", i+1, x.UpTo, before.UpTo)
		case x.MaxLeverage < 1 || x.MaxLeverage > before.MaxLeverage:
			return fmt.Errorf("step %d has %dx after %dx", i+1, x.MaxLeverage, before.MaxLeverage)
		case !(x.MaintenanceRate >= before.MaintenanceRate && (x.MaintenanceRate+PerpFeeRate)*float64(x.MaxLeverage) < 1):
			return fmt.Errorf("step %d has a maintenance rate of %v at %dx after %v", i+1, x.MaintenanceRate, x.MaxLeverage, before.MaintenanceRate)
		}
		before = x
	}
	return nil
}

// Equal reports the same figures.
func (t ContractTerms) Equal(o ContractTerms) bool {
	return t.Same(o) && math.Abs(t.FundingCap-o.FundingCap) < 1e-9
}

// Same reports the same steps, whatever the funding cap.
func (t ContractTerms) Same(o ContractTerms) bool {
	if len(t.Tiers) != len(o.Tiers) {
		return false
	}
	for i, x := range t.Tiers {
		y := o.Tiers[i]
		if x.MaxLeverage != y.MaxLeverage || math.Abs(x.UpTo-y.UpTo) > 0.005 || math.Abs(x.MaintenanceRate-y.MaintenanceRate) > 1e-9 {
			return false
		}
	}
	return true
}

// Tighter compares what the terms ask of positions of any size: 1 when t asks
// more than o somewhere and less nowhere, -1 the other way round, 0 when
// neither or both.
func (t ContractTerms) Tighter(o ContractTerms) int {
	more, less := false, false
	note := func(d float64) { more, less = more || d > 1e-9, less || d < -1e-9 }
	at := func(ts []PerpTier, value float64) (PerpTier, bool) {
		for _, x := range ts {
			if value <= x.UpTo {
				return x, true
			}
		}
		return PerpTier{}, false
	}
	if len(t.Tiers) == 0 || len(o.Tiers) == 0 {
		return 0
	}
	for _, edge := range append(append([]PerpTier{}, t.Tiers...), o.Tiers...) {
		a, ok1 := at(t.Tiers, edge.UpTo)
		b, ok2 := at(o.Tiers, edge.UpTo)
		if !ok1 || !ok2 {
			continue // too large for one of them: the last comparison below
		}
		note(a.MaintenanceRate - b.MaintenanceRate)
		note(1/float64(a.MaxLeverage) - 1/float64(b.MaxLeverage))
	}
	note(o.Tiers[len(o.Tiers)-1].UpTo - t.Tiers[len(t.Tiers)-1].UpTo) // the largest position it takes
	switch {
	case more && !less:
		return 1
	case less && !more:
		return -1
	}
	return 0
}

// Under is what one paper position's danger is on a book's terms.
type Under struct {
	MaxLeverage int
	Liquidation *float64 // nil: no price of this position alone does it
}

// Under is each position of the perp account p, by symbol, on the terms of b.
// ok is false when a position has no live price: then nothing can be said.
func (b *TermsBook) Under(p Portfolio) (by map[string]Under, ok bool) {
	if p.Perp == nil || len(p.Perp.Unpriced) > 0 {
		return nil, false
	}
	terms := func(symbol string) perpTerms {
		info, _ := market.Lookup(symbol)
		t, _ := b.of(info)
		return t
	}
	maintenance := 0.0
	for _, x := range p.Positions {
		maintenance += terms(x.Symbol).maintenance(math.Abs(x.Qty) * x.MarkPrice)
	}
	by = map[string]Under{}
	for _, x := range p.Positions {
		t := terms(x.Symbol)
		by[x.Symbol] = Under{t.MaxLeverage, liquidationPrice(p.Perp.MarginEquity, maintenance, x.Qty, x.MarkPrice, t)}
	}
	return by, true
}

// MaxLeverage is b's cap for a PopDEX contract ("NVDAUSDT"), 0 when it has none.
func (b *TermsBook) MaxLeverage(contract string) int {
	return b.by[strings.TrimSuffix(contract, "USDT")].MaxLeverage
}

func percentText(rate float64) string { return strconv.FormatFloat(rate*100, 'g', 4, 64) + "%" }
