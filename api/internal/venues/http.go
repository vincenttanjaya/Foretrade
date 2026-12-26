package venues

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// OldAfter is how old PopDEX's terms are before the user is told their date
// without asking: a day's read can fail without meaning anything.
const OldAfter = 3 * 24 * time.Hour

// Terms is how current an exchange's margin terms are here.
type Terms struct {
	Venue string `json:"venue"`
	AsOf  string `json:"asOf"`  // YYYY-MM-DD, the day the terms were last seen published
	Read  bool   `json:"read"`  // read from the exchange, rather than written down by hand on that day
	Old   bool   `json:"old"`   // too old to be taken for today's
	Says  string `json:"says"`  // the same for the user
	Watch bool   `json:"watch"` // a change of them is noticed
}

// PopdexTerms is how current PopDEX's margin terms are at now.
func PopdexTerms(now time.Time) Terms {
	b := paper.InForce()
	t := Terms{Venue: PopDEX, AsOf: b.AsOf(), Read: !b.ReadAt().IsZero(), Watch: true}
	of := b.ReadAt()
	if !t.Read {
		_, of = paper.Recorded()
	}
	t.Old = now.Sub(of) > OldAfter
	day := inWords(t.AsOf)
	switch {
	case t.Read && !t.Old:
		t.Says = "Margin terms last read on " + day + "."
	case t.Read:
		t.Says = "Margin terms are those of " + day + ". PopDEX could not be read since, so a change after that day is not known here."
	default:
		t.Says = "Margin terms are those written down on " + day + ". They have not been confirmed with PopDEX by this server yet."
	}
	return t
}

// inWords is "2027-01-06" as "Jan 6, 2027".
func inWords(date string) string {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return d.Format("Jan 2, 2006")
}

func binanceTerms() Terms {
	return Terms{Venue: Binance, AsOf: paper.BinanceTermsAsOf, Old: true, Says: "Margin terms are those a public project recorded on " + inWords(paper.BinanceTermsAsOf) +
		". Binance shows them only to its own customers, so a change after that day is not known here. New, halted and dropped contracts are noticed."}
}

// changeView is a Change as the API shows it.
type changeView struct {
	ID        string    `json:"id"`
	Venue     string    `json:"venue"`
	Contract  string    `json:"contract"`
	Symbol    string    `json:"symbol"` // "" when Foretrade has no page for it
	Kind      string    `json:"kind"`
	Direction string    `json:"direction"` // tighter | looser | ""
	Says      []string  `json:"says"`
	From      time.Time `json:"from"` // the old state was last seen then
	At        time.Time `json:"at"`   // the new one was first seen then
	Mine      bool      `json:"mine"` // the user holds or follows it
}

const mostChanges = 200

// Register mounts "What changed on the exchanges" behind the session check.
func Register(mux *http.ServeMux, d *app.Deps) {
	mux.Handle("GET /api/market/terms-changes", d.Auth.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := 50
		if s := r.URL.Query().Get("limit"); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 || n > mostChanges {
				app.WriteError(w, &app.BadRequest{Msg: "limit must be a whole number from 1 to " + strconv.Itoa(mostChanges)})
				return
			}
			limit = n
		}
		ctx, user := r.Context(), httpx.UserID(r.Context())
		rows, err := d.DB.Query(ctx, "select "+changeColumns+" from venue_changes order by at desc, contract, kind limit $1", limit)
		if err != nil {
			app.WriteError(w, err)
			return
		}
		list, err := pgx.CollectRows(rows, scanChange)
		if err != nil {
			app.WriteError(w, err)
			return
		}
		mine := map[string]interest{}
		if len(list) > 0 {
			if mine, err = (&termsWatch{d: d}).audience(ctx, grouped(list), user); err != nil {
				app.WriteError(w, err)
				return
			}
		}
		out := make([]changeView, len(list))
		for i, c := range list {
			a := mine[user]
			_, held := a.paper[c.Symbol]
			out[i] = changeView{c.ID, c.Venue, c.Contract, c.Symbol, c.Kind, c.Direction(), c.Says(), c.BeforeAt, c.At, held || a.watched[c.Symbol] || a.real[c.Symbol] || c.Venue == PopDEX && a.real[c.Contract]}
			if _, ok := market.Lookup(c.Symbol); !ok {
				out[i].Symbol = ""
			}
		}
		exchanges := []Terms{PopdexTerms(time.Now())}
		if slices.ContainsFunc(d.Market.Venues(), func(v market.VenueStatus) bool { return v.State != market.FuturesOff }) {
			exchanges = append(exchanges, binanceTerms())
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"exchanges": exchanges, "changes": out})
	})))
}
