package stress

import (
	"math"
	"net/http"
	"strconv"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// Register mounts GET /api/risk and GET /api/risk/what-if.
func Register(mux *http.ServeMux, d *app.Deps) {
	s := Of(d)
	mux.Handle("GET /api/risk", d.Auth.Require(http.HandlerFunc(s.handleBooks)))
	mux.Handle("GET /api/risk/what-if", d.Auth.Require(http.HandlerFunc(s.handleWhatIf)))
}

func (s *Service) handleBooks(w http.ResponseWriter, r *http.Request) {
	books, err := s.Books(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"at": s.clock().UTC(), "books": books})
}

func (s *Service) handleWhatIf(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	a := Ask{Book: q.Get("book"), Symbol: q.Get("symbol"), Side: q.Get("side"), Moves: map[string]float64{}}
	number := func(name string) float64 {
		x, err := strconv.ParseFloat(q.Get(name), 64)
		if err != nil {
			return math.NaN()
		}
		return x
	}
	for _, g := range []string{Chips, Stocks, Coins, Other} {
		if q.Get(g) != "" {
			a.Moves[g] = number(g) // NaN is refused with the range
		}
	}
	if q.Get("size") != "" {
		a.Size = number("size")
	}
	if v := q.Get("leverage"); v != "" {
		x, err := strconv.Atoi(v)
		if err != nil {
			app.WriteError(w, &app.BadRequest{Msg: "leverage must be a whole number from 1 to 200."})
			return
		}
		a.Leverage = x
	}
	if len(a.Moves) == 0 && a.Symbol == "" {
		app.WriteError(w, &app.BadRequest{Msg: "Give a move (chips, stocks, coins or other) or a trade (symbol and size)."})
		return
	}
	out, err := s.WhatIf(r.Context(), httpx.UserID(r.Context()), a)
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}
