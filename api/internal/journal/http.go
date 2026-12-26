package journal

import (
	"cmp"
	"encoding/csv"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Register mounts the journal's endpoints (contract: "Trading journal").
func (s *Service) Register(mux *http.ServeMux) {
	handle := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		mux.Handle(pattern, s.d.Auth.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				app.WriteError(w, err)
			}
		})))
	}
	handle("GET /api/journal/trades", s.handleTrades)
	handle("GET /api/journal/trades.csv", s.handleCSV)
	handle("GET /api/journal/trades/{id}", s.handleTrade)
	handle("GET /api/journal/trades/{id}/exit", s.handleExit)
	handle("GET /api/journal/exits", s.handleExits)
	handle("PATCH /api/journal/trades/{id}/note", s.handleNote)
	handle("PUT /api/journal/trades/{id}/sure", s.handleSure)
	handle("GET /api/journal/stats", s.handleStats)
	handle("GET /api/journal/settings", s.handleSettings)
	handle("PUT /api/journal/settings", s.handleSaveSettings)
	handle("GET /api/journal/prompt", s.handlePrompt)
	handle("GET /api/journal/week", s.handleWeek)
	handle("GET /api/journal/reviews", s.handleReviews)
	handle("POST /api/journal/reviews", s.handleStartReview)
	handle("GET /api/journal/reviews/{id}", s.handleReview)
	handle("DELETE /api/journal/reviews/{id}", s.handleDeleteReview)
}

const (
	pageSize = 50
	maxPage  = 200
)

func badRequest(msg string) error { return &app.BadRequest{Msg: msg} }

func readAccount(v string) (string, error) {
	if v = cmp.Or(v, Paper); v != Paper && v != Real {
		return "", badRequest("account must be paper or real.")
	}
	return v, nil
}

// readZone reads an IANA zone; "" is UTC.
func readZone(name string) (*time.Location, error) {
	zone, err := time.LoadLocation(name)
	if err != nil || name == "Local" || len(name) > 64 {
		return nil, badRequest("tz must be a time zone such as Asia/Jakarta.")
	}
	return zone, nil
}

// readFilter reads the query's filter. Days are the user's, both ends included.
func readFilter(r *http.Request) (f Filter, err error) {
	q := r.URL.Query()
	if f.Account, err = readAccount(q.Get("account")); err != nil {
		return f, err
	}
	if f.Zone, err = readZone(q.Get("tz")); err != nil {
		return f, err
	}
	f.Status, f.Side, f.Symbol, f.Setup, f.Source = q.Get("status"), q.Get("side"), strings.ToUpper(q.Get("symbol")), q.Get("setup"), q.Get("source")
	f.SinceReset = q.Get("since") == "reset"
	if !slices.Contains([]string{"", "open", "closed"}, f.Status) {
		return f, badRequest("status must be open or closed.")
	}
	if !slices.Contains([]string{"", "long", "short"}, f.Side) {
		return f, badRequest("side must be long or short.")
	}
	day := func(name string, plus int) (time.Time, error) {
		v := q.Get(name)
		if v == "" {
			return time.Time{}, nil
		}
		at, err := time.ParseInLocation(time.DateOnly, v, f.Zone)
		if err != nil {
			return at, badRequest(name + " must be a date (YYYY-MM-DD).")
		}
		return at.AddDate(0, 0, plus), nil
	}
	if f.From, err = day("from", 0); err != nil {
		return f, err
	}
	f.To, err = day("to", 1)
	return f, err
}

func (s *Service) handleTrades(w http.ResponseWriter, r *http.Request) error {
	f, err := readFilter(r)
	if err != nil {
		return err
	}
	limit := pageSize
	if v := r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxPage {
			return badRequest("limit must be 1 to 200.")
		}
	}
	ctx, user := r.Context(), httpx.UserID(r.Context())
	h, err := s.load(ctx, user, f.Account)
	if err != nil {
		return err
	}
	trades := h.pick(f)
	total := len(trades)
	if before := r.URL.Query().Get("before"); before != "" {
		i := slices.IndexFunc(trades, func(t Trade) bool { return t.ID == before })
		if i < 0 {
			return badRequest("before must be the nextCursor of this list. Reload it.")
		}
		trades = trades[i+1:]
	}
	var next *string
	if len(trades) > limit {
		trades = trades[:limit]
		next = &trades[limit-1].ID
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trades": trades, "nextCursor": next, "total": total, "counts": s.counts(ctx, user, h),
		"measuring": s.measureSoon(ctx, user, trades), "skipped": h.skipped})
	return nil
}

func (s *Service) handleStats(w http.ResponseWriter, r *http.Request) error {
	f, err := readFilter(r)
	if err != nil {
		return err
	}
	ctx, user := r.Context(), httpx.UserID(r.Context())
	h, err := s.load(ctx, user, f.Account)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, struct {
		Stats
		Counts    map[string]*count `json:"counts"`
		Measuring int               `json:"measuring"`
	}{h.stats(f), s.counts(ctx, user, h), s.measureSoon(ctx, user, h.pick(f))})
	return nil
}

// owned is one of the user's own trades by its id.
func (s *Service) owned(r *http.Request) (*Trade, error) {
	id, account := r.PathValue("id"), Paper
	if strings.HasPrefix(id, "r_") {
		account = Real
	}
	h, err := s.load(r.Context(), httpx.UserID(r.Context()), account)
	if err != nil {
		return nil, err
	}
	t := h.find(id)
	if t == nil {
		return nil, app.ErrNotFound
	}
	return t, nil
}

func (s *Service) handleTrade(w http.ResponseWriter, r *http.Request) error {
	t, err := s.owned(r)
	if err != nil {
		return err
	}
	s.measureNow(r.Context(), httpx.UserID(r.Context()), t)
	settings, err := s.settings(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		return err
	}
	levels := t.levels
	if levels == nil {
		levels = []Level{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trade": t, "fills": t.fills, "levels": levels, "setups": settings.Setups})
	return nil
}

func (s *Service) handleNote(w http.ResponseWriter, r *http.Request) error {
	var in notePatch
	if err := httpx.Decode(w, r, &in); err != nil {
		return badRequest(err.Error())
	}
	t, err := s.owned(r)
	if err != nil {
		return err
	}
	if err := s.annotate(r.Context(), httpx.UserID(r.Context()), t, in); err != nil {
		return err
	}
	if t, err = s.owned(r); err != nil { // the note can change its risk and R
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trade": t})
	return nil
}

func (s *Service) handleSettings(w http.ResponseWriter, r *http.Request) error {
	out, err := s.settings(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": out})
	return nil
}

func (s *Service) handleSaveSettings(w http.ResponseWriter, r *http.Request) error {
	var in Settings
	if err := httpx.Decode(w, r, &in); err != nil {
		return badRequest(err.Error())
	}
	out, err := s.saveSettings(r.Context(), httpx.UserID(r.Context()), in)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": out})
	return nil
}

func (s *Service) handlePrompt(w http.ResponseWriter, r *http.Request) error {
	ctx, user := r.Context(), httpx.UserID(r.Context())
	settings, err := s.settings(ctx, user)
	if err != nil {
		return err
	}
	var t *Trade
	if settings.Prompt {
		if t, err = s.toAsk(ctx, user, time.Now()); err != nil {
			return err
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trade": t, "setups": settings.Setups})
	return nil
}

func (s *Service) handleWeek(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	account, err := readAccount(q.Get("account"))
	if err != nil {
		return err
	}
	zone, err := readZone(q.Get("tz"))
	if err != nil {
		return err
	}
	start, err := weekOf(q.Get("start"), time.Now(), zone)
	if err != nil {
		return err
	}
	ctx, user := r.Context(), httpx.UserID(r.Context())
	week, err := s.Week(ctx, user, account, start, zone)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, struct {
		Week
		Measuring int `json:"measuring"`
	}{week, s.measureSoon(ctx, user, week.Trades)})
	return nil
}

func (s *Service) handleReviews(w http.ResponseWriter, r *http.Request) error {
	account, err := readAccount(r.URL.Query().Get("account"))
	if err != nil {
		return err
	}
	before, ok := httpx.Before(r)
	if !ok {
		return badRequest("before must be the nextCursor of this list.")
	}
	list, next, err := s.reviewsPage(r.Context(), httpx.UserID(r.Context()), account, before)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"reviews": list, "nextCursor": next.Encode()})
	return nil
}

func (s *Service) handleStartReview(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Account   string `json:"account"`
		WeekStart string `json:"weekStart"`
		Zone      string `json:"zone"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return badRequest(err.Error())
	}
	account, err := readAccount(in.Account)
	if err != nil {
		return err
	}
	zone, err := readZone(in.Zone)
	if err != nil {
		return err
	}
	review, credits, err := s.startReview(r.Context(), httpx.UserID(r.Context()), account, in.WeekStart, zone)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"review": review, "credits": credits})
	return nil
}

func reviewID(r *http.Request) (string, error) {
	id := r.PathValue("id")
	if _, err := uuid.Parse(id); err != nil || len(id) != 36 {
		return "", app.ErrNotFound
	}
	return id, nil
}

func (s *Service) handleReview(w http.ResponseWriter, r *http.Request) error {
	id, err := reviewID(r)
	if err != nil {
		return err
	}
	review, err := s.review(r.Context(), httpx.UserID(r.Context()), id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"review": review})
	return nil
}

func (s *Service) handleDeleteReview(w http.ResponseWriter, r *http.Request) error {
	id, err := reviewID(r)
	if err != nil {
		return err
	}
	if err := s.deleteReview(r.Context(), httpx.UserID(r.Context()), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// csvColumns is the export's header, part of the contract: add columns at the end.
var csvColumns = []string{"openedAt", "closedAt", "account", "venue", "symbol", "side", "status", "holdSec", "qty", "entry", "exit", "notional", "leverage",
	"gross", "fees", "funding", "pnl", "pnlPct", "firstStop", "stopFrom", "target", "riskUsd", "r", "bestPct", "worstPct", "source", "exitSource", "flags",
	"setup", "planStop", "planTarget", "invalidation", "feeling", "mistakes", "rating", "note", "beforeReset", "id",
	"partial", "feesMissing", "fundingMissing", "sure"}

func (s *Service) handleCSV(w http.ResponseWriter, r *http.Request) error {
	f, err := readFilter(r)
	if err != nil {
		return err
	}
	trades, err := s.Trades(r.Context(), httpx.UserID(r.Context()), f)
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="foretrade-journal-`+f.Account+`-`+time.Now().In(f.zone()).Format(time.DateOnly)+`.csv"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute))
	out := csv.NewWriter(w)
	out.UseCRLF = true
	out.Write(csvColumns)
	for i := range trades {
		out.Write(csvRecord(&trades[i]))
	}
	out.Flush() // an error here means the reader is gone
	return nil
}

func csvRecord(t *Trade) []string {
	n := t.Note
	if n == nil {
		n = &Note{}
	}
	closed := ""
	if t.ClosedAt != nil {
		closed = t.ClosedAt.UTC().Format(time.RFC3339Nano)
	}
	num, text := paper.CSVNumber, paper.CSVText
	opt := func(v *float64) string {
		if v == nil {
			return ""
		}
		return num(*v)
	}
	return []string{t.OpenedAt.UTC().Format(time.RFC3339Nano), closed, t.Account, text(t.Venue), text(t.Symbol), t.Side, t.Status, strconv.FormatInt(t.HoldSec, 10),
		num(t.Qty), num(t.Entry), opt(t.Exit), num(t.Notional), opt(t.Leverage), num(t.Gross), num(t.Fees), num(t.Funding), num(t.Pnl), num(t.PnlPct),
		opt(t.Stop), t.StopFrom, opt(t.Target), opt(t.RiskUsd), opt(t.R), opt(t.Excursion.BestPct), opt(t.Excursion.WorstPct), text(t.Source), text(t.ExitSource),
		strings.Join(t.Flags, " "), text(n.Setup), opt(n.PlanStop), opt(n.PlanTarget), text(n.Invalidation), n.Feeling, strings.Join(n.Mistakes, " "), n.Rating,
		text(n.Text), strconv.FormatBool(t.BeforeReset), text(t.ID),
		strconv.FormatBool(t.Partial), strconv.FormatBool(t.FeesMissing), strconv.FormatBool(t.FundingMissing), t.sureText()}
}
