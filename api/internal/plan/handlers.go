package plan

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

// Register mounts /api/plan/* behind require (the session check).
func (s *Service) Register(mux *http.ServeMux, require func(http.Handler) http.Handler) {
	for route, f := range map[string]http.HandlerFunc{
		"GET /api/plan/rules":     s.getRules,
		"PUT /api/plan/rules":     s.putRules,
		"GET /api/plan/today":     s.today,
		"POST /api/plan/check":    s.check,
		"POST /api/plan/size":     s.size,
		"GET /api/plan/overrides": s.overrides,
	} {
		mux.Handle(route, require(f))
	}
}

func (s *Service) getRules(w http.ResponseWriter, r *http.Request) {
	out, err := s.Settings(r.Context(), httpx.UserID(r.Context()))
	reply(w, r, out, err)
}

func (s *Service) putRules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TimeZone string `json:"timeZone"`
		Rules    []Rule `json:"rules"`
	}
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Rules == nil { // a body without the list must not turn everything off
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Send the whole list of rules.")
		return
	}
	out, err := s.Save(r.Context(), httpx.UserID(r.Context()), req.TimeZone, req.Rules)
	reply(w, r, out, err)
}

func (s *Service) today(w http.ResponseWriter, r *http.Request) {
	out, err := s.Today(r.Context(), httpx.UserID(r.Context()))
	reply(w, r, out, err)
}

func (s *Service) check(w http.ResponseWriter, r *http.Request) {
	var req OrderCheck
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	out, err := s.CheckOrder(r.Context(), httpx.UserID(r.Context()), req)
	reply(w, r, out, err)
}

func (s *Service) size(w http.ResponseWriter, r *http.Request) {
	var req SizeRequest
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	out, err := s.SizeOrder(r.Context(), httpx.UserID(r.Context()), req)
	reply(w, r, out, err)
}

func (s *Service) overrides(w http.ResponseWriter, r *http.Request) {
	days := 90
	if q := r.URL.Query().Get("days"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > 366 {
			httpx.Error(w, http.StatusBadRequest, "bad_request", "days must be 1..366.")
			return
		}
		days = n
	}
	list, worst, err := s.broken(r.Context(), httpx.UserID(r.Context()), s.now().AddDate(0, 0, -days))
	reply(w, r, map[string]any{"days": days, "overrides": list, "worst": worst}, err)
}

func reply(w http.ResponseWriter, r *http.Request, v any, err error) {
	var invalid *paper.ValidationError
	var wrong *BadRequest
	switch {
	case err == nil:
		httpx.JSON(w, http.StatusOK, v)
	case errors.As(err, &wrong):
		httpx.Error(w, http.StatusBadRequest, "bad_request", wrong.Msg)
	case errors.As(err, &invalid):
		httpx.Error(w, http.StatusBadRequest, "bad_request", invalid.Msg)
	case errors.Is(err, market.ErrUpstream):
		slog.Warn("plan upstream", "path", r.URL.Path, "err", err)
		httpx.Error(w, http.StatusBadGateway, "upstream", "Market data is unavailable right now. Try again shortly.")
	default:
		httpx.ServerError(w, r, err)
	}
}

// Today is where the paper account stands against its rules, for a glance.
type Today struct {
	TimeZone      string     `json:"timeZone"` // "" = UTC, none picked
	Rules         int        `json:"rules"`    // how many are on
	Equity        float64    `json:"equity"`
	Day           Period     `json:"day"`
	Week          Period     `json:"week"`
	OpenRiskUsd   float64    `json:"openRiskUsd"` // lost from here if every stop, or liquidation, were hit at once
	OpenRiskPct   *float64   `json:"openRiskPct"` // of the equity; null without equity
	Unstopped     []string   `json:"unstopped"`   // positions without a stop
	Leverage      float64    `json:"leverage"`    // value of every position ÷ equity
	Positions     int        `json:"positions"`
	LosingStreak  int        `json:"losingStreak"`
	CoolDownUntil *time.Time `json:"coolDownUntil"` // null when none is running
}

// Period is a day or week so far. Pnl is null when it couldn't be worked out.
type Period struct {
	EndsAt   time.Time `json:"endsAt"`
	Pnl      *float64  `json:"pnl"`      // change of the equity since it began, open positions included
	PnlPct   *float64  `json:"pnlPct"`   // of the equity then
	LimitUsd *float64  `json:"limitUsd"` // the loss limit in force; null without one
	Mode     string    `json:"mode"`     // of that limit: remind | stop, "" without one
	// Hit: the limit is reached, now or earlier in this day or week. ReachedAt is when that was first seen.
	Hit       bool       `json:"hit"`
	ReachedAt *time.Time `json:"reachedAt"`
}

// Today reads userID's paper account against their rules.
func (s *Service) Today(ctx context.Context, userID string) (Today, error) {
	st, _, err := s.read(ctx, userID)
	if err != nil {
		return Today{}, err
	}
	rules, err := rulesAt(ctx, s.db, userID, st.At)
	if err != nil {
		return Today{}, err
	}
	name, _, err := zoneOf(ctx, s.db, userID, st.At, "")
	if err != nil {
		return Today{}, err
	}
	risk, unstopped := st.OpenRisk()
	out := Today{TimeZone: name, Rules: len(rules), Equity: st.Equity, OpenRiskUsd: risk, Unstopped: append([]string{}, unstopped...),
		Leverage: st.Leverage(), Positions: len(st.Positions), LosingStreak: st.Losses,
		Day:  period(st.Day, st.DayReached, find(rules, DayLoss), nextDay(st.At, st.Zone)),
		Week: period(st.Week, st.WeekReached, find(rules, WeekLoss), weekStart(st.At, st.Zone).AddDate(0, 0, 7))}
	if st.Equity > 0 {
		out.OpenRiskPct = new(risk / st.Equity * 100)
	}
	if r := find(rules, CoolDown); r != nil && st.Losses >= r.Losses {
		if until := st.LastLoss.Add(time.Duration(r.Value) * time.Minute); until.After(st.At) {
			out.CoolDownUntil = &until
		}
	}
	return out, nil
}

func period(p *Pnl, r *Reached, limit *Rule, ends time.Time) Period {
	out := Period{EndsAt: ends.UTC()}
	if p != nil {
		out.Pnl = &p.Change
		if p.From > 0 {
			out.PnlPct = new(p.Change / p.From * 100)
		}
	}
	if limit != nil {
		out.Mode = limit.Mode
		out.LimitUsd = limitNow(*limit, p)
		if r.past(out.LimitUsd) {
			out.Hit, out.ReachedAt = true, new(r.At.UTC())
		} else if p != nil {
			out.Hit = -p.Change >= *out.LimitUsd
		}
	}
	return out
}
