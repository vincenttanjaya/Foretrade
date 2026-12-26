package live

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The layouts of Binance's futures trade history as others describe them: not checked against a real export.
const (
	binanceOne = "\ufeffTime(UTC+8),Symbol,Side,Price,Quantity,Amount,Fee,Realized Profit,Buyer,Maker,Trade ID,Order ID\n" +
		`2026-12-01 18:00:00,NVDAUSDT,BUY,180.5,10,"1,805.00",0.9025USDT,0,true,false,1001,77` + "\n" +
		`2026-12-02 18:00:00,NVDAUSDT,SELL,190.5,4,762,0.0341BNFCR,40,false,true,1002,78` + "\n"
	binanceTwo = "Date(UTC),Pair,Side,Price,Quantity,Amount,Fee,Realized Profit\n2026-12-01 10:00:00,SAMSUNGUSDT,SELL,\"1,180.5\",10,\"11,805.00 USDT\",0.001 BNB,-3.5\n"
)

func TestParseCSV(t *testing.T) {
	got, err := parseCSV(binanceOne, 5*time.Hour) // the file's own zone wins
	if err != nil || len(got.fills) != 2 || len(got.errors) != 0 || got.zone != "UTC+8" {
		t.Fatalf("%+v %v", got, err)
	}
	f := got.fills[1]
	if f.Symbol != "NVDA" || f.VenueSymbol != "NVDAUSDT" || f.Side != "sell" || f.Price != 190.5 || f.Qty != 4 || f.Fee != 0.0341 || f.FeeAsset != "BNFCR" ||
		*f.RealizedPnl != 40 || !*f.Maker || f.OrderID != "78" || !f.At.Equal(time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("fill %+v", f)
	}
	got, err = parseCSV(binanceTwo, 5*time.Hour)
	if err != nil || len(got.fills) != 1 || got.zone != "UTC" {
		t.Fatalf("%+v %v", got, err)
	}
	if f := got.fills[0]; f.Symbol != "SMSN" || f.Price != 1180.5 || f.FeeAsset != "BNB" || f.Fee != 0.001 || *f.RealizedPnl != -3.5 || !f.At.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("fill %+v", f)
	}

	for name, c := range map[string]struct {
		text string
		want string // side position qty price time
	}{
		"a title first":      {"My trades\n\ntime,symbol,side,qty,price\n2026-12-01 10:00:00,NVDA,buy,1,100", "buy  1 100 03:00:00"},
		"tabs":               {"time\tsymbol\tside\tqty\tprice\n2026-12-01 10:00\tNVDA\tb\t1\t100", "buy  1 100 03:00:00"},
		"decimal commas":     {"time;symbol;side;qty;price\n2026/12/01 10:00:00;NVDA;Sell;1,5;1.234,5", "sell  1.5 1234.5 03:00:00"},
		"open and close":     {"time,symbol,side,qty,price\n2026-12-01T10:00:00Z,NVDA,Close Short,1,100", "buy short 1 100 10:00:00"},
		"position side":      {"time,symbol,side,position_side,qty,price\n1764583200000,NVDA,SELL,LONG,1,100", "sell long 1 100 10:00:00"},
		"seconds":            {"timestamp,contract,direction,size,price\n1764583200,NVDA,sell,1,100", "sell  1 100 10:00:00"},
		"dollars and blanks": {"time,symbol,side,qty,price,fee\n\n2026-12-01 10:00:00.250,NVDA,sell,1,$100,-\n,,,,,\n", "sell  1 100 03:00:00"},
	} {
		got, err := parseCSV(c.text, 7*time.Hour)
		if err != nil || len(got.fills) != 1 || len(got.errors) != 0 {
			t.Errorf("%s: %+v %v", name, got, err)
			continue
		}
		f := got.fills[0]
		if s := fmt.Sprintf("%s %s %v %v %s", f.Side, f.PositionSide, f.Qty, f.Price, f.At.Format(time.TimeOnly)); s != c.want {
			t.Errorf("%s: %q, want %q", name, s, c.want)
		}
	}
	for text, want := range map[string]float64{"1e5": 100_000, "1.5E-3": 0.0015, "2": 2, "0.5BTC": 0.5, "1,234,567.5 USDT": 1_234_567.5, "-3.5": -3.5} {
		if v, _, ok := parseNumber(text, false); !ok || v != want {
			t.Errorf("%q is %v %v", text, v, ok)
		}
	}
	for text, want := range map[string]string{
		"":                                      "empty",
		"PK\x03\x04zip":                         "Excel",
		"hello":                                 "No header",
		"time,symbol,side,price\n1,2,3,4":       "no column for: qty",
		"time,symbol,side,qty,price\n":          "no rows",
		"time,symbol,side,amount,price\n1,2,,,": "no column for: qty", // an amount in dollars is no quantity
		"time,symbol,side,qty,price\n" + strings.Repeat("2026-12-01 10:00:00,NVDA,buy,1,100\n", maxImportRows+1): "more than",
	} {
		if _, err := parseCSV(text, 0); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.40q: %v, want %q", text, err, want)
		}
	}
}

func TestParseCSVRowsLeftOut(t *testing.T) {
	rows := map[string]string{
		"03/04/2026 10:00:00,NVDA,buy,1,100,":         "time", // two days, by who reads it
		"26-12-01 10:00:00,NVDA,buy,1,100,":           "time",
		"2999-01-01 10:00:00,NVDA,buy,1,100,":         "past",
		"2026-12-01 10:00:00,,buy,1,100,":             "symbol",
		"2026-12-01 10:00:00,<b>,buy,1,100,":          "symbol",
		"2026-12-01 10:00:00,BTCUSD_PERP,buy,1,100,":  "Coin-margined",
		"2026-12-01 10:00:00,NVDA,hold,1,100,":        "side",
		"2026-12-01 10:00:00,NVDA,buy,0,100,":         "quantity",
		"2026-12-01 10:00:00,NVDA,buy,NaN,100,":       "quantity",
		"2026-12-01 10:00:00,NVDA,buy,0x10,100,":      "quantity",
		"2026-12-01 10:00:00,NVDA,buy,1,-100,":        "price",
		"2026-12-01 10:00:00,NVDA,buy,1,\"1,5\",":     "price", // 1.5 or 15?
		"2026-12-01 10:00:00,NVDA,buy,1,1e999,":       "price",
		"2026-12-01 10:00:00,NVDA,buy,1,100,lots":     "fee",
		"2026-12-01 10:00:00,NVDA,buy,1":              "price",
		"2026-12-01 10:00:00,NVDA,\"=cmd()\",1,100,1": "side",
	}
	for row, want := range rows {
		got, err := parseCSV("time,symbol,side,qty,price,fee\n2026-12-01 10:00:00,NVDA,buy,1,100,\n"+row+"\n", 0)
		if err != nil || len(got.fills) != 1 || len(got.errors) != 1 || got.errors[0].Row != 3 || !strings.Contains(got.errors[0].Message, want) {
			t.Errorf("%s: %+v %v", row, got.errors, err)
		}
	}
}

func TestImport(t *testing.T) {
	e := newEnv(t)
	e.Binance.SetPrice("xyz:NVDA", 200)
	send := func(path, csv string, more map[string]any) map[string]json.RawMessage {
		t.Helper()
		body := map[string]any{"csv": csv}
		for k, v := range more {
			body[k] = v
		}
		return e.call(t, e.Cookie, "POST", path, body, 200)
	}
	count := func(m map[string]json.RawMessage) string {
		return fmt.Sprintf("added %s known %s skipped %s", m["added"], m["known"], m["skipped"])
	}
	head := "time,symbol,side,qty,price,realized_pnl\n"
	row := func(day int, rest string) string { return fmt.Sprintf("2026-12-%02d 10:00:00,NVDA,%s\n", day, rest) }
	first := head + row(1, "buy,1,100,0") + row(1, "buy,1,100,0") + row(2, "buy,2,130,0") + "junk\n" // two equal fills in one second are two

	p := send("/api/live/import/preview", first, nil)
	if string(p["rows"]) != "4" || string(p["fills"]) != "3" || string(p["known"]) != "0" || string(p["errorCount"]) != "1" || string(p["timeZone"]) != `""` {
		t.Fatalf("preview %s", p)
	}
	var open []Position
	if err := json.Unmarshal(p["open"], &open); err != nil || len(open) != 1 || open[0].Qty != 4 || open[0].Entry != 115 {
		t.Fatalf("preview's position %+v %v", open, err)
	}
	if snap, err := e.Snapshot(t.Context(), e.User); err != nil || len(snap.Accounts) != 0 {
		t.Fatalf("the preview stored something: %+v %v", snap, err)
	}

	m := send("/api/live/import", first, nil)
	a := account(t, m)
	if got := count(m); got != "added 3 known 0 skipped 1" || a.Venue != VenueImport || a.Label != "Imported" || len(a.Positions) != 1 {
		t.Fatalf("%s %+v", got, a)
	}
	pos := a.Positions[0]
	if pos.Stops != "unknown" || pos.Leverage != nil || pos.LiquidationPrice != nil || pos.Margin != nil || pos.ID != "" {
		t.Errorf("the file does not say: %+v", pos)
	}
	near(t, "pnl", pos.UnrealizedPnl, 4*85)

	// The same file, then a longer one that overlaps it.
	if got := count(send("/api/live/import", first, nil)); got != "added 0 known 3 skipped 1" {
		t.Errorf("again: %s", got)
	}
	second := head + row(1, "buy,1,100,0") + row(1, "buy,1,100,0") + row(2, "buy,2,130,0") + row(3, "sell,3,140,75")
	if p := send("/api/live/import/preview", second, map[string]any{"accountId": a.ID}); string(p["known"]) != "3" {
		t.Errorf("preview knows %s", p["known"])
	}
	m = send("/api/live/import", second, map[string]any{"accountId": a.ID})
	if got, p := count(m), account(t, m).Positions[0]; got != "added 1 known 3 skipped 0" || p.Qty != 1 || p.Entry != 115 || p.Partial {
		t.Errorf("longer: %s %+v", got, p)
	}

	// With the right time zone the times are corrected, not doubled.
	if got := count(send("/api/live/import", second, map[string]any{"utcOffset": 420})); got != "added 0 known 4 skipped 0" {
		t.Errorf("another zone: %s", got)
	}
	fills, err := e.Fills(t.Context(), e.User, time.Time{})
	if err != nil || len(fills) != 4 || fills[0].At.Hour() != 3 {
		t.Errorf("fills %+v %v", fills, err)
	}

	// The balance makes an estimate of equity and liquidation possible.
	a = account(t, e.call(t, e.Cookie, "PATCH", "/api/live/accounts/"+a.ID, map[string]any{"balance": 50}, 200))
	near(t, "equity", a.Equity, 50+85)
	if p := a.Positions[0]; p.LiquidationPrice == nil || !p.LiquidationEstimated || *p.LiquidationPrice >= 200 {
		t.Errorf("liquidation %v", show(p.LiquidationPrice))
	}

	// Into an account of its own, by name.
	if m := send("/api/live/import", first, map[string]any{"label": "Old account"}); account(t, m).Label != "Old account" || count(m) != "added 3 known 0 skipped 1" {
		t.Errorf("new account: %s", count(m))
	}
	for _, body := range []any{map[string]any{"csv": ""}, map[string]any{"csv": first, "utcOffset": 9999}, map[string]any{"csv": "time\x00,"}, map[string]any{"csv": head + "junk\n"},
		map[string]any{"csv": strings.Repeat("x", importBody)}} {
		if w := e.Do("POST", "/api/live/import", body); w.Code != 400 {
			t.Errorf("%.60v = %d %s", body, w.Code, w.Body)
		}
	}
}

func FuzzParseCSV(f *testing.F) {
	f.Add(binanceOne)
	f.Add(binanceTwo)
	f.Add("time;symbol;side;qty;price\n2026/12/01 10:00:00;NVDA;Sell;1,5;1.234,5")
	f.Fuzz(func(t *testing.T, text string) {
		got, err := parseCSV(text, time.Hour)
		if err != nil {
			return
		}
		for _, x := range got.fills {
			if !(x.Qty > 0) || !(x.Price > 0) || !finite(x.Qty) || !finite(x.Fee) || x.ExtID == "" || secretLike(x.VenueSymbol) || secretLike(x.OrderID) {
				t.Errorf("%+v", x)
			}
		}
		held, _ := replay(got.fills, nil)
		for _, h := range held {
			if !(h.Qty > 0) || !(h.Entry > 0) {
				t.Errorf("%+v", h)
			}
		}
	})
}
