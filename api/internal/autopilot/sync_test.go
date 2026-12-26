package autopilot

import (
	"errors"
	"math"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/market/markettest"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// The autopilot's position closed or cut by other fills books their P&L: the
// card's equity must not jump back to the entry price when the user takes a
// loss off by hand, and the drawdown cap must still see it.
func TestSyncBooksOutsideFills(t *testing.T) {
	order := func(t *testing.T, e *apptest.Env, side string, qty float64) paper.Trade {
		t.Helper()
		tr, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "SOL", Side: side, Qty: &qty})
		if err != nil {
			t.Fatal(err)
		}
		return tr
	}
	// open deploys and enters at the fake's price, then moves the market down 4%.
	open := func(t *testing.T) (*apptest.Env, *pilot, paper.Trade) {
		t.Helper()
		e := apptest.New(t, Register, apptest.Options{})
		p := deployed(t, e, spec(nil), 10_000, 20)
		in := mustStep(t, e, p, bar1)
		e.Binance.SetPrice("SOLUSDT", markettest.Price("SOLUSDT")*0.96)
		fresh(e)
		return e, p, in[0]
	}

	t.Run("closed by hand", func(t *testing.T) {
		e, p, in := open(t)
		out := order(t, e, "sell", in.Qty)
		mustStep(t, e, p, bar1)
		if want := -in.Fee + in.Qty*(out.Price-in.Price) - out.Fee; p.Qty != 0 || !near(p.Realized, want) ||
			p.Log[0].Text != "Position closed outside the autopilot (manual)." {
			t.Fatalf("realized %v, want %v: %+v", p.Realized, want, p)
		}
	})

	t.Run("cut by hand in two sales, one tick apart, then closed", func(t *testing.T) {
		e, p, in := open(t)
		want := -in.Fee
		third := in.Qty / 3
		for i, qty := range []float64{third, third, 0} {
			if qty == 0 {
				qty = math.Abs(holdingOf(t, e, "SOL").Qty)
			}
			out := order(t, e, "sell", qty)
			want += qty*(out.Price-in.Price) - out.Fee
			mustStep(t, e, p, bar1)
			if !near(p.Realized, want) || p.Log[0].Kind != "sync" || len(p.Log) != 2+i {
				t.Fatalf("sale %d: realized %v, want %v: %+v", i, p.Realized, want, p)
			}
		}
		if p.Qty != 0 {
			t.Fatalf("still holds %v", p.Qty)
		}
	})

	t.Run("stopped, then traded by hand before the next check", func(t *testing.T) {
		e, p, in := open(t)
		stop, _, err := e.Paper.Close(ctx, e.User, "SOL", "stop_loss")
		if err != nil {
			t.Fatal(err)
		}
		order(t, e, "buy", 1)
		mustStep(t, e, p, bar1)
		if want := -in.Fee + in.Qty*(stop.Price-in.Price) - stop.Fee; p.Qty != 0 || !near(p.Realized, want) ||
			p.Log[0].Text != "Position closed outside the autopilot (stop loss)." {
			t.Fatalf("realized %v, want %v: %+v", p.Realized, want, p)
		}
		if pos := holdingOf(t, e, "SOL"); pos == nil || pos.Qty != 1 {
			t.Fatalf("the user's own position: %+v", pos)
		}
	})

	t.Run("a sale out of the user's own part books nothing", func(t *testing.T) {
		e, p, in := open(t)
		order(t, e, "buy", 2)
		order(t, e, "sell", 2)
		mustStep(t, e, p, bar1)
		if p.Qty != in.Qty || p.Realized != -in.Fee || len(p.Log) != 1 {
			t.Fatalf("books %+v", p)
		}
	})

	t.Run("a reset, then a new position by hand, books nothing", func(t *testing.T) {
		e, p, in := open(t)
		if _, err := e.Paper.Reset(ctx, e.User); err != nil {
			t.Fatal(err)
		}
		order(t, e, "buy", 1)
		mustStep(t, e, p, bar1)
		if p.Qty != 0 || p.Realized != -in.Fee || p.Log[0].Text != "Position closed outside the autopilot (account reset)." {
			t.Fatalf("books %+v", p)
		}
	})
}

// A reset or a stop fill that lands between the check's read of the account
// and its close must not turn the close into a short nobody asked for.
func TestCloseAfterThePositionWentAway(t *testing.T) {
	for name, gone := range map[string]func(e *apptest.Env) error{
		"reset": func(e *apptest.Env) error { _, err := e.Paper.Reset(ctx, e.User); return err },
		"stop":  func(e *apptest.Env) error { _, _, err := e.Paper.Close(ctx, e.User, "SOL", "stop_loss"); return err },
	} {
		for _, want := range []string{"flat", "short"} {
			t.Run(name+" before "+want, func(t *testing.T) {
				e := apptest.New(t, Register, apptest.Options{})
				p := deployed(t, e, spec(nil), 10_000, 20)
				in := mustStep(t, e, p, bar1)
				if err := gone(e); err != nil {
					t.Fatal(err)
				}
				if trades, _, err := p.trade(ctx, e.Deps, want, in[0].Price, bar1); !errors.Is(err, paper.ErrPositionChanged) || len(trades) != 0 {
					t.Fatalf("trades %+v, err %v", trades, err)
				}
				if pos := holdingOf(t, e, "SOL"); pos != nil {
					t.Fatalf("left an untracked position: %+v", pos)
				}
				if mustStep(t, e, p, bar1); p.Qty != 0 || p.Log[0].Kind != "sync" { // the next check catches up
					t.Fatalf("books %+v", p)
				}
			})
		}
	}
}

func TestSignedUSD(t *testing.T) {
	for x, want := range map[float64]string{12.3: "+$12.30", 0: "+$0", 0.4215: "+$0.4215", -0.4215: "-$0.4215", -1234.5: "-$1,234.50"} {
		if got := signedUSD(x); got != want {
			t.Errorf("signedUSD(%v) = %q, want %q", x, got, want)
		}
	}
}

// The fills and the autopilot's books commit together: a crash between them
// used to leave a position the restarted autopilot did not know, and entered again.
func TestTradeStoresTheBooksWithTheFills(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	p := deployed(t, e, spec(nil), 10_000, 20)
	mark := markettest.Price("SOLUSDT")
	if _, err := e.DB.Exec(ctx, `create function refuse_books() returns trigger language plpgsql as $$ begin raise exception 'disk full'; end $$;
		create trigger refuse_books before update on autopilots for each row when (new.position_qty <> 0) execute function refuse_books()`); err != nil {
		t.Fatal(err)
	}
	drop := func() { e.DB.Exec(ctx, "drop function if exists refuse_books() cascade") }
	t.Cleanup(drop)
	if _, _, err := step(ctx, e.Deps, p, bar1); err == nil || p.Qty != 0 || p.LastBarT != nil || holdingOf(t, e, "SOL") != nil {
		t.Fatalf("err %v, books %+v, position %+v; want no fill without its books", err, p, holdingOf(t, e, "SOL"))
	}
	drop()

	trades, _, err := p.trade(ctx, e.Deps, "long", mark, bar1)
	if err != nil || len(trades) != 1 {
		t.Fatalf("trades %+v, err %v", trades, err)
	}
	stored, err := scan(e.DB.QueryRow(ctx, "select "+columns+" from autopilots where id = $1", p.ID)) // as a restart would read it
	if err != nil || !near(stored.Qty, trades[0].Qty) || !near(stored.Avg, trades[0].Price) || len(stored.Log) != len(p.Log) {
		t.Fatalf("stored %+v, err %v; want %+v", stored, err, trades[0])
	}
}

// An entry against a position the user holds the other way would only shrink
// theirs, so it is refused and said so; a close before it still goes through.
func TestEntryAgainstTheUsersOwnPosition(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	p := deployed(t, e, spec(nil), 10_000, 20)
	mark, three := markettest.Price("SOLUSDT"), 3.0
	if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "SOL", Side: "sell", Qty: &three}); err != nil {
		t.Fatal(err)
	}
	const skipped = "Entry skipped: your account already holds SOL the other way."
	if fills := mustStep(t, e, p, bar1); len(fills) != 0 || p.Qty != 0 || p.Realized != 0 || p.Log[0].Text != skipped {
		t.Fatalf("fills %+v, books %+v", fills, p)
	}
	if pos := holdingOf(t, e, "SOL"); pos == nil || pos.Qty != -3 {
		t.Fatalf("the user's short moved: %+v", pos)
	}

	// Long beside the user's own long, then a flip to short: only the close fills.
	if _, _, err := e.Paper.Close(ctx, e.User, "SOL", "manual"); err != nil {
		t.Fatal(err)
	}
	many := 100_000 / mark / 2
	if _, _, err := e.Paper.Order(ctx, e.User, paper.OrderRequest{Symbol: "SOL", Side: "buy", Qty: &many}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.trade(ctx, e.Deps, "long", mark, bar1); err != nil || p.Qty <= 0 {
		t.Fatalf("beside the user's long: %+v %v", p, err)
	}
	trades, _, err := p.trade(ctx, e.Deps, "short", mark, bar1)
	if err != nil || len(trades) != 1 || p.Qty != 0 || p.Log[0].Kind != "exit" || p.Log[1].Text != skipped {
		t.Fatalf("flip: %+v %v, books %+v", trades, err, p)
	}
	if pos := holdingOf(t, e, "SOL"); pos == nil || !near(pos.Qty, many) {
		t.Fatalf("the user's long moved: %+v, want %v", pos, many)
	}
}
