package practice

import (
	"errors"
	"net/http"
	"strconv"
	"uuid"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
)

// Register mounts the practice endpoints (contract "Practice").
func Register(mux *http.ServeMux, d *app.Deps) { New(d).register(mux) }

func (s *Service) register(mux *http.ServeMux) {
	handle := func(pattern string, h func(http.ResponseWriter, *http.Request, string) error) {
		mux.Handle(pattern, s.d.Auth.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			err := h(w, r, httpx.UserID(r.Context()))
			if errors.Is(err, errStale) {
				httpx.Error(w, http.StatusConflict, "stale_round", "This round has moved on, here or on another device.")
			} else if err != nil {
				app.WriteError(w, err)
			}
		})))
	}
	handle("GET /api/practice", s.home)
	handle("GET /api/practice/rounds", s.history)
	handle("POST /api/practice/rounds", s.start)
	handle("GET /api/practice/rounds/{id}", s.round)
	handle("POST /api/practice/rounds/{id}/steps", s.step)
}

func (s *Service) home(w http.ResponseWriter, r *http.Request, user string) error {
	round, err := s.Open(r.Context(), user)
	if err != nil {
		return err
	}
	stats, err := s.Stats(r.Context(), user)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"round": round, "stats": stats})
	return nil
}

func (s *Service) history(w http.ResponseWriter, r *http.Request, user string) error {
	limit := pageSize
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxPage {
			return bad("limit must be 1 to " + strconv.Itoa(maxPage) + ".")
		}
		limit = n
	}
	from, ok := httpx.Before(r)
	if !ok {
		return bad("before is not a cursor of this list.")
	}
	rounds, next, err := s.History(r.Context(), user, limit, from)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"rounds": rounds, "nextCursor": next.Encode()})
	return nil
}

func (s *Service) start(w http.ResponseWriter, r *http.Request, user string) error {
	var q NewRound
	if err := httpx.Decode(w, r, &q); err != nil {
		return bad(err.Error())
	}
	v, err := s.Start(r.Context(), user, q)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"round": v})
	return nil
}

func (s *Service) round(w http.ResponseWriter, r *http.Request, user string) error {
	id, err := roundID(r)
	if err != nil {
		return err
	}
	v, err := s.Round(r.Context(), user, id)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"round": v})
	return nil
}

func (s *Service) step(w http.ResponseWriter, r *http.Request, user string) error {
	id, err := roundID(r)
	if err != nil {
		return err
	}
	var q Step
	if err := httpx.Decode(w, r, &q); err != nil {
		return bad(err.Error())
	}
	v, err := s.Step(r.Context(), user, id, q)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"round": v})
	return nil
}

func roundID(r *http.Request) (string, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return "", app.ErrNotFound
	}
	return id.String(), nil
}
