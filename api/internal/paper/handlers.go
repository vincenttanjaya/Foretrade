package paper

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
)

// Register mounts the paper-trading endpoints behind require (the session check).
func (e *Engine) Register(mux *http.ServeMux, require func(http.Handler) http.Handler) {
	mux.Handle("GET /api/portfolio", require(http.HandlerFunc(e.handlePortfolio)))
	mux.Handle("GET /api/portfolio/trades", require(http.HandlerFunc(e.handleTrades)))
	mux.Handle("GET /api/portfolio/trades.csv", require(http.HandlerFunc(e.handleTradesCSV)))
	mux.Handle("POST /api/orders", require(http.HandlerFunc(e.handleOrder)))
	mux.Handle("POST /api/portfolio/close", require(http.HandlerFunc(e.handleClose)))
	mux.Handle("POST /api/portfolio/reset", require(http.HandlerFunc(e.handleReset)))
	mux.Handle("GET /api/portfolio/funding", require(http.HandlerFunc(e.handleFunding)))
	mux.Handle("GET /api/portfolio/perp-rules", require(http.HandlerFunc(e.handlePerpRules)))
	mux.Handle("PATCH /api/portfolio/positions/{symbol}", require(http.HandlerFunc(e.handleProtect)))
	mux.Handle("PUT /api/portfolio/positions/{symbol}/exits", require(http.HandlerFunc(e.handleExits)))
}

func (e *Engine) handlePortfolio(w http.ResponseWriter, r *http.Request) {
	p, err := e.Portfolio(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"portfolio": p})
}

func (e *Engine) handleTrades(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 200 {
			httpx.Error(w, http.StatusBadRequest, "bad_request", "limit must be 1..200.")
			return
		}
		limit = n
	}
	before, ok := httpx.Before(r)
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "Invalid history cursor.")
		return
	}
	trades, next, err := e.tradesPage(r.Context(), httpx.UserID(r.Context()), "", limit, before)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trades": trades, "nextCursor": next.Encode()})
}

func (e *Engine) handleOrder(w http.ResponseWriter, r *http.Request) {
	var req OrderRequest
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	req.ByHand = true
	t, p, err := e.Order(r.Context(), httpx.UserID(r.Context()), req)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trade": t, "portfolio": p})
}

func (e *Engine) handleClose(w http.ResponseWriter, r *http.Request) {
	var req CloseRequest
	if err := httpx.Decode(w, r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	t, p, err := e.ClosePart(r.Context(), httpx.UserID(r.Context()), req)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trade": t, "portfolio": p})
}

func (e *Engine) handleReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"` // "" keeps the account's rules
	}
	if r.ContentLength != 0 { // a bare POST has always been a reset
		if err := httpx.Decode(w, r, &req); err != nil {
			httpx.Error(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	p, err := e.ResetTo(r.Context(), httpx.UserID(r.Context()), req.Mode)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"portfolio": p})
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var ve *ValidationError
	var halted *HaltedError
	var rule *RuleError
	switch {
	case errors.As(err, &rule): // before ve, which it also is
		status, code := rule.HTTP()
		httpx.Error(w, status, code, rule.Msg)
	case errors.As(err, &ve):
		httpx.Error(w, http.StatusBadRequest, "bad_request", ve.Msg)
	case errors.As(err, &halted):
		httpx.Error(w, http.StatusConflict, "conflict", halted.Error())
	case errors.Is(err, ErrInsufficient):
		httpx.Error(w, http.StatusBadRequest, "insufficient_buying_power", InsufficientMessage(err))
	case errors.Is(err, ErrNoPosition):
		httpx.Error(w, http.StatusNotFound, "not_found", "No open position in that symbol.")
	case errors.Is(err, ErrProposalFilled):
		httpx.Error(w, http.StatusConflict, "conflict", "This proposal was already filled.")
	case errors.Is(err, ErrPositionChanged):
		httpx.Error(w, http.StatusConflict, "conflict", "Your position changed in the meantime. Check its size and set the exits again.")
	case errors.Is(err, ErrLevelsChanged):
		httpx.Error(w, http.StatusConflict, "conflict",
			"This position's stop or target changed since the card was drafted. Ask the agent for fresh levels.")
	case errors.Is(err, market.ErrUpstream):
		slog.Warn("paper upstream", "path", r.URL.Path, "err", err)
		httpx.Error(w, http.StatusBadGateway, "upstream", "Market data is unavailable right now. Try again shortly.")
	default:
		httpx.ServerError(w, r, err)
	}
}
