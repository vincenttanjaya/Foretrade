package main

import (
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/llm/llmtest"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

const (
	valueIdeaKeys = "symbol name venue perp region sector currency price priceDate fit reason business cheap pressure warnings serious " +
		"pe peMedian peDiscountPct epsGrowthPct from52wPct accountsTo spark saved summary"
	valueStockKeys = "symbol name venue perp region sector cyclical currency accountsCurrency price priceDate high52wOn fit summary " +
		"reason business cheap pressure trap warnings serious measures quarters peHistory prices leverage source sourceUrl measuredAt tested saved note noteCost canNote"
)

// Conviction ideas from boot to a cited note: the job reads a company's prices
// and accounts from the fake Yahoo, the list and the card show it, a save
// sticks, the note is charged, sourced and kept, and its thesis is accepted by
// the scheduled review it is offered to.
func TestIntegrationValueIdeas(t *testing.T) {
	s := boot(t, options{value: true, brave: true, yahoo: func(f *yahootest.Fake) {
		end := time.Now().UTC().Truncate(24 * time.Hour).Add(-4 * time.Hour)
		daily := func(symbol string, at func(x float64) float64) {
			var bars []yahoo.Bar
			const n = 5 * 365
			for i := range n {
				d := end.AddDate(0, 0, i-n+1)
				if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
					continue
				}
				c := at(float64(i) / n)
				bars = append(bars, yahoo.Bar{T: d, O: c, H: c * 1.01, L: c * 0.99, C: c, Adj: c, V: 10})
			}
			f.Set(yahoo.Chart{Meta: yahoo.Meta{Symbol: symbol, Currency: "USD", Timezone: "America/New_York"}, Bars: bars})
		}
		daily("NVDA", func(x float64) float64 {
			if x > 0.9 {
				return 200 - 800*(x-0.9)
			}
			return 100 + 100*x/0.9
		})
		daily("^GSPC", func(x float64) float64 { return 5000 + 2000*x })
		var pts []yahoo.FundamentalPoint
		add := func(item string, annual bool, months int, at time.Time, v float64) {
			pts = append(pts, yahoo.FundamentalPoint{Item: item, Annual: annual, Months: months, End: at, Value: v, Currency: "USD"})
		}
		quarterEnd := time.Date(end.Year(), end.Month()-2, 0, 0, 0, 0, 0, time.UTC)
		for i := range 5 {
			at := time.Date(quarterEnd.Year(), quarterEnd.Month()-time.Month(3*i)+1, 0, 0, 0, 0, 0, time.UTC)
			k := 1 - 0.03*float64(i)
			for item, v := range map[string]float64{"TotalRevenue": 1000, "OperatingIncome": 300, "DilutedEPS": 2, "NetIncomeCommonStockholders": 200, "OperatingCashFlow": 260, "CapitalExpenditure": -40} {
				add(item, false, 3, at, v*k)
			}
			add("DilutedAverageShares", false, 3, at, 100)
			add("StockholdersEquity", false, 3, at, 2000)
			add("TotalDebt", false, 3, at, 100)
			add("CashCashEquivalentsAndShortTermInvestments", false, 3, at, 400)
		}
		for y := range 4 {
			at := quarterEnd.AddDate(-1-y, 0, 0)
			k := 1 - 0.12*float64(y+1)
			for item, v := range map[string]float64{"TotalRevenue": 4000, "OperatingIncome": 1200, "DilutedEPS": 8, "NetIncomeCommonStockholders": 800} {
				add(item, true, 12, at, v*k)
			}
		}
		f.SetFundamentals("NVDA", pts...)
	}, model: func(r llmtest.Request) llmtest.Reply {
		if !strings.HasPrefix(r.System, "You explain why a company's shares are down") {
			return llmtest.Reply{Text: "{}"}
		}
		return llmtest.Reply{Text: `{"whatHappened":[{"text":"Shares fell while its P/E went to [[pe]].","sources":[1]}],"verdict":"mixed","verdictWhy":{"text":"Both are argued.","sources":[1]},
			"marketFears":[],"provesRight":[{"text":"Orders hold.","by":"the next quarterly report","sources":[]}],"provesWrong":[],
			"bearCase":{"text":"Demand could fall.","sources":[1]},"thesis":{"statement":"Orders hold through the year.","invalidation":"Revenue falls from a year earlier."}}`}
	}})
	c := s.signIn(t)
	var page any
	eventually(t, 20*time.Second, "the job's first company", func() bool {
		page = c.call("GET", "/api/value/ideas?q=nvda", nil, 200)
		return num(t, page, "read") == 1
	})
	shape(t, page, "", "ideas total counts covered read sectors asOf rankedBy tested sec running")
	shapeAll(t, page, "ideas", valueIdeaKeys)
	row := list(t, page, "ideas")[0]
	if str(t, row, "symbol") != "NVDA" || str(t, row, "business.verdict") != "pass" || str(t, row, "pressure.verdict") != "pass" ||
		num(t, row, "pe") < 10 || num(t, row, "pe") > 20 {
		t.Fatalf("%v", row)
	}
	var record any
	eventually(t, 20*time.Second, "the first pick on record", func() bool {
		record = c.call("GET", "/api/value/record", nil, 200)
		return num(t, record, "forward.count") == 1
	})
	shape(t, record, "", "rule forward past verdicts")
	shape(t, record, "forward", "since count status text lines picks")
	shapeAll(t, record, "forward.picks", "symbol name fit pickedOn price currency to changePct indexPct index gone")
	shapeAll(t, record, "forward.lines", "months n gone medianPct index list noDividend noIndex")
	shape(t, record, "forward.lines.0.list", "n beat medianPct medianRange averagePct averageRange stretches status text")
	shape(t, record, "past", "state read of finishedAt from to dates companies judged thin dated picks unread lines status text biases")
	shape(t, record, "verdicts", "rule count waiting other lines")
	shapeAll(t, record, "verdicts.lines", "months temporary lasting differencePct range stretches status text")
	if str(t, record, "forward.status") != "too_few" {
		t.Fatalf("a claim from one pick: %v", record)
	}
	stock := c.call("GET", "/api/value/stocks/nvda", nil, 200)
	shape(t, stock, "", valueStockKeys)
	shapeAll(t, stock, "measures", "key group label value unit text note to filed filedEstimated source url")
	if !isNull(t, stock, "saved") || !isNull(t, stock, "note") {
		t.Fatalf("%v", stock)
	}
	c.call("PUT", "/api/value/saves/NVDA", "{}", 200)
	if saved := c.call("GET", "/api/value/ideas?saved=1", nil, 200); num(t, saved, "total") != 1 {
		t.Fatalf("%v", saved)
	}

	started := c.call("POST", "/api/value/notes", map[string]any{"symbol": "NVDA"}, 201)
	id := str(t, started, "note.id")
	var note any
	eventually(t, 20*time.Second, "the note", func() bool {
		note = c.call("GET", "/api/value/notes/"+id, nil, 200)
		return str(t, note, "status") != "running"
	})
	if str(t, note, "status") != "done" || str(t, note, "note.verdict") != "mixed" || len(list(t, note, "sources")) != 1 {
		t.Fatalf("%v", note)
	}
	if n := s.count(t, "select coalesce(sum(credits), 0) from ai_usage where user_id = $1", c.id); n != 3 {
		t.Fatalf("%d credits", n)
	}
	s.signIn(t).fail("GET", "/api/value/notes/"+id, nil, 404, "not_found")
	c.call("POST", "/api/alerts", map[string]any{"trigger": "schedule", "action": "research", "prompt": "Review the investment thesis for NVDA against current evidence and its invalidation condition.",
		"thesis": at(t, note, "note.thesis"), "notifyWhen": "changed", "every": "week", "weekday": 1, "at": "13:07"}, 201)
	c.fail("GET", "/api/value/ideas?fit=best", nil, 400, "bad_request")
	s.client(t).fail("GET", "/api/value/ideas", nil, 401, "unauthorized")
}
