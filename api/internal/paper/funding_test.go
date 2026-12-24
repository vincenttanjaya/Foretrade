package paper

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

// fundingRig is a perp account whose clock the test owns: hour(n) is n hours
// after it was reset, and trades are moved to where the test says they happened.
type fundingRig struct {
	t    *testing.T
	e    *Engine
	bin  *markettest.Binance
	user string
	h0   time.Time
}

func newFundingRig(t *testing.T) *fundingRig {
	t.Helper()
	pool, bin := storetest.Schema(t), markettest.New(t)
	f := &fundingRig{t: t, e: NewEngine(pool, testMarketClient(bin.URL)), bin: bin, user: storetest.User(t, pool),
		h0: time.Now().UTC().Truncate(time.Hour).Add(-300 * time.Hour)}
	if _, err := f.e.ResetTo(t.Context(), f.user, ModePerp); err != nil {
		t.Fatal(err)
	}
	f.exec("update accounts set funded_to = $2 where user_id = $1", f.h0)
	return f
}

func (f *fundingRig) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.e.db.Exec(f.t.Context(), sql, append([]any{f.user}, args...)...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fundingRig) hour(n float64) time.Time {
	return f.h0.Add(time.Duration(n * float64(time.Hour)))
}

// order fills qty (signed) at the mark and dates the trade at hour n.
func (f *fundingRig) order(symbol string, qty, n float64) Trade {
	f.t.Helper()
	side := "buy"
	if qty < 0 {
		side = "sell"
	}
	tr, _, err := f.e.Order(f.t.Context(), f.user, OrderRequest{Symbol: symbol, Side: side, Qty: ptr(math.Abs(qty))})
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec("update trades set created_at = $3 where user_id = $1 and id = $2", tr.ID, f.hour(n))
	return tr
}

func (f *fundingRig) settle(n float64) Portfolio {
	f.t.Helper()
	if err := f.e.settleFunding(f.t.Context(), f.hour(n)); err != nil {
		f.t.Fatal(err)
	}
	p, err := f.e.Portfolio(f.t.Context(), f.user)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// closes makes every hourly candle of coin close at price.
func (f *fundingRig) closes(coin string, price float64) {
	rows := []map[string]any{}
	for n := -200; n <= 300; n++ {
		ms := f.hour(float64(n)).UnixMilli()
		rows = append(rows, map[string]any{"t": ms, "T": ms + 3_600_000 - 1, "s": coin, "i": "1h", "o": fmtFloat(price), "h": fmtFloat(price), "l": fmtFloat(price), "c": fmtFloat(price), "v": "1"})
	}
	f.bin.SetCandleRows(coin, rows)
}

// By hand, NVDA closing every hour at $200: 100 shares long pays 100 × 200 × rate.
// Hour 1 at 0.0001 → −2.00; hour 2 at −0.0002 → +4.00; hour 3 with 60 left at 0.0005 → −6.00.
func TestFundingByHand(t *testing.T) {
	f := newFundingRig(t)
	f.closes("xyz:NVDA", 200)
	rates := map[time.Time]float64{f.hour(1): 0.0001, f.hour(2): -0.0002, f.hour(3): 0.0005}
	f.bin.SetFunding("popdex:NVDAUSDT", func(h time.Time) (float64, bool) { r, ok := rates[h]; return r, ok })
	f.order("NVDA", 100, 0.5)
	before := f.settle(1) // 1:00:00 — a minute early
	if before.Perp.Funding != 0 {
		t.Fatalf("settled before the hour is a minute old: %+v", before.Perp)
	}
	p := f.settle(1.02)
	if !cents(p.Perp.Funding, -2) || !cents(p.Cash, before.Cash-2) || !cents(p.RealizedPnl, before.RealizedPnl-2) || !cents(p.Positions[0].Perp.Funding, -2) ||
		p.Revision != before.Revision+1 {
		t.Fatalf("hour 1: %+v %+v", p, p.Perp)
	}
	if again := f.settle(1.9); again.Revision != p.Revision { // booked once, however often it is checked
		t.Fatalf("hour 1 twice: %+v", again)
	}
	// Restart: another engine on the same database, late, after part of the position was sold in hour 3's first minute.
	f.order("NVDA", -40, 2.5)
	f.e = NewEngine(f.e.db, testMarketClient(f.bin.URL))
	f.order("NVDA", 10, 3.001) // after the hour: not in its quantity
	if p = f.settle(3.5); !cents(p.Perp.Funding, -2+4-6) || !cents(p.Positions[0].Perp.Funding, -4) || p.Perp.FundingMissed != 0 {
		t.Fatalf("hours 2 and 3: %+v %+v", p.Perp, p.Positions)
	}
	entries, err := f.e.Funding(t.Context(), f.user, 10)
	if err != nil || len(entries) != 3 || !entries[0].At.Equal(f.hour(3)) || entries[0].Qty != 60 || entries[0].Price != 200 || entries[0].Rate != 0.0005 || !cents(entries[0].Amount, -6) {
		t.Fatalf("entries %+v %v", entries, err)
	}
	reconcile(t, f.e, f.user)
	if p, err = f.e.Reset(t.Context(), f.user); err != nil || p.Perp.Funding != 0 {
		t.Fatalf("reset: %+v %v", p, err)
	}
	if entries, err := f.e.Funding(t.Context(), f.user, 10); err != nil || len(entries) != 0 {
		t.Fatalf("entries after a reset: %+v %v", entries, err)
	}
}

// reconcile checks that the trades and cash entries rebuild the user's account.
func reconcile(t *testing.T, e *Engine, user string) {
	t.Helper()
	p, trades, stakes, err := e.history(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	marks := map[string]float64{}
	for _, pos := range p.Positions {
		marks[pos.Symbol] = pos.MarkPrice
	}
	end := replay(p.StartingBalance, trades, stakes, []int64{1 << 40}, func(sym string, _ int64) float64 { return marks[sym] })
	a, err := e.Attribution(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	total, funding := 0.0, 0.0
	for _, s := range a.Sources {
		total += s.TotalPnl
		if s.Source == "funding" {
			funding = s.TotalPnl
		}
	}
	booked := 0.0
	if p.Perp != nil {
		booked = p.Perp.Funding
	}
	if !cents(end[0].V, p.Equity) || !cents(total, p.TotalPnl) || !cents(funding, booked) || !cents(p.Equity, p.StartingBalance+p.RealizedPnl+p.UnrealizedPnl) {
		t.Fatalf("ledger: replayed %v attributed %v funding %v; account %+v %+v", end[0].V, total, funding, p, p.Perp)
	}
}

// What cannot be priced: an outage waits, a rate Hyperliquid never publishes
// and hours older than the catch-up are counted and not charged.
func TestFundingUnpricedHours(t *testing.T) {
	f := newFundingRig(t)
	f.closes("xyz:NVDA", 200)
	f.bin.SetFunding("popdex:NVDAUSDT", func(h time.Time) (float64, bool) { return 0.0001, !h.Equal(f.hour(2)) })
	f.order("NVDA", 100, 0.5)
	f.bin.Down("funding", true)
	if p := f.settle(1.05); p.Perp.Funding != 0 || p.Perp.FundingMissed != 0 {
		t.Fatalf("outage: %+v", p.Perp)
	}
	f.bin.Down("funding", false)
	if p := f.settle(2.05); !cents(p.Perp.Funding, -2) || p.Perp.FundingMissed != 0 { // hour 1 made up; hour 2 may still be published
		t.Fatalf("after the outage: %+v", p.Perp)
	}
	if p := f.settle(2.5); !cents(p.Perp.Funding, -2) || p.Perp.FundingMissed != 1 {
		t.Fatalf("hour 2 has no rate: %+v", p.Perp)
	}
	// A coin with no perp on Hyperliquid is held beside it from hour 2.6, then the server is off until hour 200:
	// hours 3 to 31 are past the week's catch-up (2 positions each), 32 to 200 are charged on NVDA and missed on PAXG.
	f.order("PAXG", 1, 2.6)
	p := f.settle(200.5)
	if !cents(p.Perp.Funding, -2-2*169) || p.Perp.FundingMissed != 1+29*2+169 {
		t.Fatalf("after 8 days off: %+v", p.Perp)
	}
	reconcile(t, f.e, f.user)
	if n := f.bin.Requests("funding:xyz:NVDA"); n > 6 {
		t.Errorf("%d rate reads for one symbol", n)
	}
}

// Funding booked late counts toward the position it was charged on: one
// closed and opened again since starts from zero, and a flat account whose
// losses it deepens still ends at zero.
func TestFundingAfterThePositionClosed(t *testing.T) {
	f := newFundingRig(t)
	f.closes("xyz:NVDA", 200)
	f.bin.SetFunding("popdex:NVDAUSDT", func(time.Time) (float64, bool) { return 0.0001, true })
	f.order("NVDA", 100, 0.5)
	f.order("NVDA", -100, 1.001)
	f.order("NVDA", -50, 1.002)
	if p := f.settle(1.05); !cents(p.Perp.Funding, -2) || p.Positions[0].Perp.Funding != 0 {
		t.Fatalf("a new position: %+v %+v", p.Perp, p.Positions[0].Perp)
	}
	if p := f.settle(2.05); !cents(p.Perp.Funding, -1) || !cents(p.Positions[0].Perp.Funding, 1) { // the short receives 50 × 200 × 0.0001
		t.Fatalf("short: %+v %+v", p.Perp, p.Positions[0].Perp)
	}
	f.order("NVDA", 100, 2.5) // 50 long at hour 3, closed just after it with $0.40 left: the $1.00 due is not all there
	f.order("NVDA", -50, 3.001)
	f.exec("update accounts set realized_pnl = realized_pnl - cash + 0.4, cash = 0.4 where user_id = $1")
	if p := f.settle(3.05); p.Equity != 0 || !cents(p.Perp.Funding, -2) {
		t.Fatalf("shortfall: %+v %+v", p, p.Perp)
	}
	// Idle for days: no rate is read and nothing is missed.
	reads := f.bin.Requests("funding:xyz:NVDA")
	if p := f.settle(290.5); p.Perp.FundingMissed != 0 || f.bin.Requests("funding:xyz:NVDA") != reads {
		t.Fatalf("idle account: %+v", p.Perp)
	}
}

func TestFundingLeavesStandardAccountsAlone(t *testing.T) {
	f := newFundingRig(t)
	if _, err := f.e.ResetTo(t.Context(), f.user, ModeStandard); err != nil {
		t.Fatal(err)
	}
	f.exec("update accounts set funded_to = $2 where user_id = $1", f.h0)
	f.order("NVDA", 100, 0.5)
	before, _ := f.e.Portfolio(t.Context(), f.user)
	if p := f.settle(5.5); p.Revision != before.Revision || p.Cash != before.Cash {
		t.Fatalf("standard account charged: %+v", p)
	}
	// A pass that picked the account while it was still a perp one finds out under the lock.
	if need, done, err := f.e.bookFunding(t.Context(), f.user, f.hour(5), nil); need != nil || !done || err != nil {
		t.Fatalf("booking a standard account: %v %v %v", need, done, err)
	}
	var n int
	if err := f.e.db.QueryRow(t.Context(), "select count(*) from perp_cash").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func fmtFloat(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }
