package hold

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// nightShare is how much further than the exchange's own sessions a stock perp
// swings against a position in a day, in daily standard deviations: a perp
// trades nights, weekends and before the bell, where the listing's daily bar
// shows nothing. ESTIMATE, measured on 2026-12-25: hourly mark prices of 29
// PopDEX US stock perps against their listings' Yahoo bars, 1,340 stock-days
// from mid-November 2026. Every day's low (high for a short) pushed 0.10σ
// (0.07σ) further gives the same mean worst move over 5, 10 and 20 sessions as the perps had.
// ponytail: one number for every stock, from six calm weeks; measure again, and per region, once the perps are a year old.
const nightShare = 0.1

// History says which prices the answer rests on.
type History struct {
	Source   string  `json:"source"`
	Currency string  `json:"currency"`
	From     string  `json:"from"` // YYYY-MM-DD
	To       string  `json:"to"`
	Sessions int     `json:"sessions"`
	Nights   bool    `json:"nights"` // exchange sessions only, so nightShare is added; false for 24/7 bars
	High52w  float64 `json:"high52w"`
}

// series is one instrument's daily bars, oldest first, as columns.
type series struct {
	symbol, name string
	perp         bool // an instrument here with a perpetual, else a stock only Yahoo prices
	instrument   bool
	early        bool    // Daily.Early
	day          []int32 // days since 1970, the session's own date
	o, h, l, c   []float64
	night        []float64 // each day's extra swing, a fraction of the price (nightShare)
	high         []float64 // highest close of the 365 days up to and including the day
	info         History
}

// usTicker is a US share's Yahoo ticker (ADBE, BRK-B). A stock that is no
// instrument here can still be looked up: it may trade on another venue.
var usTicker = regexp.MustCompile(`^[A-Z]{1,5}(-[A-Z])?$`)

// loadSeries reads symbol's longest daily history, as market.DailyHistoryUSD
// does but with the highs and lows: the listing's whole Yahoo history in USD,
// or the venue's own bars for a coin or a perp without a listing.
func loadSeries(ctx context.Context, d *app.Deps, symbol string) (*series, error) {
	info, ok := market.Lookup(symbol)
	s := &series{symbol: info.Symbol, name: info.Name, instrument: ok, perp: ok && !info.QuoteFeed()}
	ticker := ""
	switch {
	case !ok:
		if s.symbol, ok = yahoo.Normalize(symbol); !ok || !usTicker.MatchString(s.symbol) {
			return nil, errUnknown
		}
		ticker = s.symbol
	case info.QuoteFeed():
		ticker = info.Pair
	case info.Listing != nil:
		ticker = info.Listing.Yahoo
	}
	if ticker == "" {
		bars, err := d.Market.Candles(ctx, info.Symbol, "1d", 3000)
		if err != nil {
			return nil, err
		}
		for _, b := range bars {
			s.add(int32(b.T/86400), b.O, b.H, b.L, b.C)
		}
		s.info = History{Source: info.VenueName() + " daily bars (" + info.Pair + ")", Currency: "USD"}
		return s, s.finish()
	}
	src := d.YahooSource()
	ch, err := src.Chart(ctx, ticker, "max", "1d")
	if yahoo.IsNotFound(err) {
		return nil, errUnknown
	}
	if err != nil {
		return nil, err
	}
	if t := ch.Meta.InstrumentType; !s.instrument && t != "EQUITY" && t != "ETF" {
		return nil, errUnknown
	}
	if s.name == "" {
		s.name = ch.Meta.Name()
	}
	bars, note, ccy := ch.Bars, "", ch.Meta.Currency
	if ccy != "" && ccy != "USD" {
		fx, err := src.FXHistory(ctx, ccy, "max")
		if err != nil { // the listing's own currency: the perp's FX moves are then missing
			note = ", FX history unavailable"
		} else {
			bars, note, ccy = yahoo.ToUSD(bars, fx), ", in USD at Yahoo daily FX", "USD"
		}
	}
	loc := ch.Meta.Location()
	_, east := time.Unix(0, 0).In(loc).Zone()
	s.early = east >= 5*3600
	for _, b := range bars {
		y, m, dd := b.T.In(loc).Date()
		s.add(int32(time.Date(y, m, dd, 0, 0, 0, 0, time.UTC).Unix()/86400), b.O, b.H, b.L, b.C)
	}
	exchange := ch.Meta.Exchange()
	if exchange != "" {
		exchange += ": "
	}
	s.info = History{Source: "Yahoo Finance daily bars (" + exchange + ticker + ")" + note, Currency: ccy, Nights: true}
	return s, s.finish()
}

// Day is one daily bar: the session's own date in days since 1970, prices in Daily's currency.
type Day struct {
	Day        int32
	O, H, L, C float64
}

// Daily is one instrument's whole daily history, oldest first.
type Daily struct {
	Symbol, Name string
	Days         []Day
	History      History
	// Early: the exchange has closed before New York opens (Asia), so the day
	// New York has next is only in its next session's open.
	Early bool
	// Shuts: the bars are an exchange's sessions. False for bars of 24 hours a day.
	Shuts bool
}

// ReadDaily is the history the planner plays, for whoever plays something else
// on it: the listing's Yahoo bars in USD, or the venue's own.
func ReadDaily(ctx context.Context, d *app.Deps, symbol string) (Daily, error) {
	s, err := loadSeries(ctx, d, symbol)
	if err != nil {
		return Daily{}, err
	}
	out := Daily{Symbol: s.symbol, Name: s.name, History: s.info, Early: s.early, Shuts: s.info.Nights, Days: make([]Day, len(s.day))}
	for i := range s.day {
		out.Days[i] = Day{s.day[i], s.o[i], s.h[i], s.l[i], s.c[i]}
	}
	return out, nil
}

var errUnknown = &app.BadRequest{Msg: "Unknown symbol. Use one from the market list, or a US stock ticker such as ADBE."}

// add appends one day; a bar that is not a price is left out, one of the same day replaces it.
func (s *series) add(day int32, o, h, l, c float64) {
	for _, x := range []float64{o, h, l, c} {
		if !(x > 0) || math.IsInf(x, 0) {
			return
		}
	}
	if n := len(s.day); n > 0 && s.day[n-1] >= day {
		if s.day[n-1] > day {
			return
		}
		s.day, s.o, s.h, s.l, s.c = s.day[:n-1], s.o[:n-1], s.h[:n-1], s.l[:n-1], s.c[:n-1]
	}
	// Yahoo's oldest bars can hold an open outside the day's range.
	s.day, s.o, s.h, s.l, s.c = append(s.day, day), append(s.o, o), append(s.h, max(h, o, c)), append(s.l, min(l, o, c)), append(s.c, c)
}

// finish derives the columns a hold needs: each day's night swing, from the
// 60 returns before it, and the 52-week high.
func (s *series) finish() error {
	n := len(s.day)
	if n < 2 {
		return fmt.Errorf("%w: no daily history for %s", market.ErrUpstream, s.symbol)
	}
	s.night, s.high = make([]float64, n), make([]float64, n)
	if s.info.Nights {
		const window = 60
		ret := make([]float64, n)
		for i := 1; i < n; i++ {
			ret[i] = math.Log(s.c[i] / s.c[i-1])
		}
		whole := stdev(ret[1:])
		for i := range s.night {
			sigma := whole
			if i > window {
				sigma = stdev(ret[i-window : i])
			}
			s.night[i] = nightShare * sigma
		}
	}
	// A queue of indexes whose closes fall: its head is the window's highest.
	var top []int
	for i := range s.c {
		for len(top) > 0 && s.c[top[len(top)-1]] <= s.c[i] {
			top = top[:len(top)-1]
		}
		top = append(top, i)
		for s.day[i]-s.day[top[0]] > 365 {
			top = top[1:]
		}
		s.high[i] = s.c[top[0]]
	}
	s.info.From, s.info.To, s.info.Sessions, s.info.High52w = date(s.day[0]), date(s.day[n-1]), n, s.high[n-1]
	return nil
}

func stdev(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	mean, ss := 0.0, 0.0
	for _, v := range x {
		mean += v / float64(len(x))
	}
	for _, v := range x {
		ss += (v - mean) * (v - mean)
	}
	return math.Sqrt(ss / float64(len(x)-1))
}

func date(day int32) string {
	return time.Unix(int64(day)*86400, 0).UTC().Format(time.DateOnly)
}

// ends is, for each start day, the last bar on or before days later, -1 when
// the history stops short of it. Entry is at the start day's close.
func (s *series) ends(days int) []int {
	out := make([]int, len(s.day))
	last, j := s.day[len(s.day)-1], 0
	for i := range s.day {
		target := s.day[i] + int32(days)
		if target > last {
			out[i] = -1
			continue
		}
		for j+1 < len(s.day) && s.day[j+1] <= target {
			j++
		}
		out[i] = max(j, i)
	}
	return out
}

// Funding is what the position pays for being held: the hourly rates its
// contract settled lately, in percent of its value. Positive: longs pay shorts.
type Funding struct {
	Source  string  `json:"source"`
	NowPct  float64 `json:"nowPct"`  // the last settled hour
	AvgPct  float64 `json:"avgPct"`  // the mean of Hours
	HighPct float64 `json:"highPct"` // one hour in ten was dearer for this side: the 90th percentile for a long, the 10th for a short
	Hours   int     `json:"hours"`
	Assumed bool    `json:"assumed"` // no rate could be read: the venue's base rate stands in
}

const fundingHours = 720 // 30 days, two reads

// loadRates reads the hourly rates the symbol's perp settled over the last 30
// days: PopDEX's contract, else the one Hyperliquid lists, or Binance's where only it prices the symbol. nil, nil when neither has one.
func loadRates(ctx context.Context, m *market.Client, symbol string, now time.Time) (rates []float64, source string, err error) {
	to := now.UTC().Truncate(time.Hour)
	half := to.Add(-fundingHours / 2 * time.Hour)
	spans := [][2]time.Time{{half.Add(-fundingHours / 2 * time.Hour), half}, {half.Add(time.Hour), to}}
	read := func(get func(context.Context, string, time.Time, time.Time) ([]market.FundingRate, bool, error)) ([]float64, error) {
		var out []float64
		for _, s := range spans {
			got, listed, err := get(ctx, symbol, s[0], s[1])
			if err != nil || !listed {
				return nil, err
			}
			for _, r := range got {
				out = append(out, r.Rate)
			}
		}
		return out, nil
	}
	rates, err = read(m.PopdexFunding)
	if len(rates) > 0 {
		return rates, "PopDEX", nil
	}
	info, _ := market.Lookup(symbol)
	if info.Venue == market.PopdexVenue {
		return nil, "", err
	}
	rates, err2 := read(m.FundingHistory)
	if len(rates) > 0 {
		if info.Venue == market.BinanceFuturesVenue {
			return rates, info.VenueName(), nil
		}
		return rates, "Hyperliquid", nil
	}
	return nil, "", errors.Join(err, err2)
}

// fundingFor sums rates up for one side of a position.
func fundingFor(rates []float64, source string, side float64, t Terms) Funding {
	if len(rates) == 0 {
		base := t.BaseFunding * 100
		return Funding{Source: "assumed: " + t.Venue + "'s base rate", NowPct: base, AvgPct: base, HighPct: base, Assumed: true}
	}
	f := Funding{Source: source, Hours: len(rates), NowPct: rates[len(rates)-1] * 100}
	for _, r := range rates {
		f.AvgPct += r * 100 / float64(len(rates))
	}
	sorted := slices.Clone(rates)
	slices.Sort(sorted)
	i := int(math.Ceil(0.9*float64(len(sorted)))) - 1
	if side < 0 {
		i = len(sorted) - 1 - i
	}
	f.HighPct = sorted[i] * 100
	if limit := t.FundingCap * 100; limit > 0 {
		clamp := func(x *float64) { *x = max(-limit, min(*x, limit)) }
		clamp(&f.NowPct)
		clamp(&f.AvgPct)
		clamp(&f.HighPct)
	}
	return f
}

func normSide(side string) (float64, error) {
	switch strings.ToLower(side) {
	case "", "long":
		return 1, nil
	case "short":
		return -1, nil
	}
	return 0, &app.BadRequest{Msg: "side must be long or short."}
}
