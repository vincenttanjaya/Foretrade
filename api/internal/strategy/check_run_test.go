package strategy

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
)

type checkBody struct {
	Check *Check `json:"check"`
}

func TestCheckEndpoint(t *testing.T) {
	h := &handler{}
	e := envOf(t, h)
	if w := e.DoAs(nil, "POST", "/api/strategies/check", "{}"); w.Code != 401 {
		t.Errorf("without a session: %d", w.Code)
	}
	s := tried()["both ways, always in"]
	s.Bars = 800
	spec, _ := json.Marshal(s)
	for body, msg := range map[string]string{
		`{`:                                      "not valid JSON",
		`{}`:                                     "spec is required.",
		`{"spec":` + string(spec) + `,"endT":5}`: "endT must be",
		`{"spec":` + string(spec) + `,"endT":99999999999}`:             "endT must be",
		`{"spec":` + string(spec) + `,"perp":{"leverage":0}}`:          "everage",
		strings.Replace(`{"spec":`+string(spec)+`}`, "BTC", "NOPE", 1): "not in the universe",
	} {
		if w := e.Do("POST", "/api/strategies/check", body); w.Code != 400 || !strings.Contains(w.Body.String(), msg) {
			t.Errorf("%.60s: %d %s", body, w.Code, w.Body)
		}
	}

	ask := func(body map[string]any) *Check {
		t.Helper()
		w := e.Do("POST", "/api/strategies/check", body)
		if w.Code != 200 {
			t.Fatalf("check: %d %s", w.Code, w.Body)
		}
		return apptest.JSON[checkBody](t, w).Check
	}
	res := apptest.JSON[Result](t, e.Do("POST", "/api/strategies/backtest", map[string]any{"spec": s}))
	first := ask(map[string]any{"spec": s, "endT": res.Metrics.EndT})
	if first.TotalReturnPct != res.Metrics.TotalReturnPct || first.Trades != res.Metrics.Trades || first.EndT != res.Metrics.EndT || first.StartT != res.Metrics.StartT {
		t.Errorf("it checks another run than the one on screen: %+v, %+v", first, res.Metrics)
	}
	if first.Luck == nil || first.Luck.Runs != luckRuns || first.Parts == nil || first.Nearby == nil || first.Costs == nil || first.Headline == "" || len(first.Notes) == 0 {
		t.Errorf("%+v", first)
	}
	s.Name = "Another name"
	if again := ask(map[string]any{"spec": s}); !reflect.DeepEqual(first, again) || len(h.checks.kept) != 1 {
		t.Errorf("asked again it differs or is worked out twice (%d kept)", len(h.checks.kept))
	}

	// An older run is checked on its own bars, and it says so when they are gone.
	bars, err := h.closed(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	old := bars[len(bars)-40].T
	if got := ask(map[string]any{"spec": s, "endT": old}); got.EndT != old || strings.Contains(got.Notes[0], "no longer offered") {
		t.Errorf("an older run: ends %d, want %d; %q", got.EndT, old, got.Notes[0])
	}
	if got := ask(map[string]any{"spec": s, "endT": old + 1}); got.EndT != bars[len(bars)-1].T || !strings.Contains(got.Notes[0], "no longer offered") {
		t.Errorf("a run whose last bar is not there: %d %q", got.EndT, got.Notes[0])
	}

	// Under the exchange's rules it is the leveraged run that is checked.
	perp := map[string]any{"leverage": 5, "mode": "isolated"}
	lev := apptest.JSON[Result](t, e.Do("POST", "/api/strategies/backtest", map[string]any{"spec": s, "perp": perp}))
	got := ask(map[string]any{"spec": s, "perp": perp, "endT": lev.Metrics.EndT})
	if got.Leverage != 5 || got.TotalReturnPct != lev.Metrics.TotalReturnPct || !strings.Contains(strings.Join(got.Notes, " "), "leverage and funding") {
		t.Errorf("5×: %+v, the backtest has %v", got, lev.Metrics.TotalReturnPct)
	}
	if creditsUsed(t, e) != 0 {
		t.Error("a check is free")
	}
}

// With every turn taken a check waits, and one whose reader left gives up without being kept.
func TestCheckWaitsForATurn(t *testing.T) {
	h := &handler{}
	e := envOf(t, h)
	var done []func()
	free, err := h.checks.turn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	done = append(done, free)
	for range cap(h.checks.turns) - 1 {
		free, _ := h.checks.turn(context.Background())
		done = append(done, free)
	}
	s := tried()["cross"]
	s.Bars = 400
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := h.examine(ctx, s, nil, 0); err == nil || len(h.checks.kept) != 0 {
		t.Errorf("no turn, and still an answer: %v, %d kept", err, len(h.checks.kept))
	}
	for _, f := range done {
		f()
	}
	if w := e.Do("POST", "/api/strategies/check", map[string]any{"spec": s}); w.Code != 200 {
		t.Errorf("turns are free again: %d %s", w.Code, w.Body)
	}
}

// envOf is an env around h, to look inside it.
func envOf(t *testing.T, h *handler) *apptest.Env {
	return apptest.New(t, func(mux *http.ServeMux, d *app.Deps) { h.d = d; register(mux, h) }, apptest.Options{})
}
