package strategy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/app"
	"github.com/vincenttanjaya/Foretrade/api/internal/httpx"
	"github.com/vincenttanjaya/Foretrade/api/internal/market"
	"github.com/vincenttanjaya/Foretrade/api/internal/paper"
)

const (
	checkTimeout = 45 * time.Second // waiting for a turn and the candles included
	checkKept    = 300              // answers kept in memory
	checkFresh   = 6 * time.Hour
)

// checker keeps the answers of this process, and the turns to work one out: a
// check is a second or so of pure arithmetic, and the rest of the server needs
// the processor too. The scans' random runs take the same turns.
type checker struct {
	once  sync.Once
	turns chan struct{}
	mu    sync.Mutex
	kept  map[[32]byte]*keptCheck
}

type keptCheck struct {
	done chan struct{} // closed when got is there, or the one working on it gave up
	got  *Check
	at   time.Time
}

// turn waits for a turn to compute; give it back with the returned func.
func (c *checker) turn(ctx context.Context) (func(), error) {
	c.once.Do(func() {
		c.turns, c.kept = make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2)), map[[32]byte]*keptCheck{}
	})
	select {
	case c.turns <- struct{}{}:
		return func() { <-c.turns }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// answer is the kept answer to key, or what work finds. Two who ask at once share one.
func (c *checker) answer(ctx context.Context, key [32]byte, work func() (*Check, error)) (*Check, error) {
	for {
		c.mu.Lock()
		if c.kept == nil {
			c.kept = map[[32]byte]*keptCheck{}
		}
		k, ok := c.kept[key]
		if ok && k.got != nil && time.Since(k.at) > checkFresh {
			ok = false
		}
		if !ok {
			k = &keptCheck{done: make(chan struct{}), at: time.Now()}
			c.drop()
			c.kept[key] = k
			c.mu.Unlock()
			got, err := work()
			c.mu.Lock()
			if k.got = got; err != nil {
				k.got = nil
				if c.kept[key] == k {
					delete(c.kept, key)
				}
			}
			c.mu.Unlock()
			close(k.done)
			return got, err
		}
		c.mu.Unlock()
		select {
		case <-k.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		c.mu.Lock()
		got := k.got
		c.mu.Unlock()
		if got != nil {
			return got, nil
		}
		// The other one failed or went away: this one works it out itself.
	}
}

// drop makes room for one more: the oldest finished answer goes. c.mu is held.
func (c *checker) drop() {
	if len(c.kept) < checkKept {
		return
	}
	var oldest [32]byte
	found := false
	for key, k := range c.kept {
		if k.got != nil && (!found || k.at.Before(c.kept[oldest].at)) {
			oldest, found = key, true
		}
	}
	if found {
		delete(c.kept, oldest)
	}
}

// checkRun is POST /api/strategies/check: {spec, perp?, endT?}, where endT is
// the last bar of the run on screen, so the answer is about that run and not
// about one that ends today.
func (h *handler) checkRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Spec *Spec        `json:"spec"`
		Perp *PerpOptions `json:"perp"`
		EndT int64        `json:"endT"`
	}
	err := httpx.Decode(w, r, &req)
	s, perp, ok := validSpec(w, err, req.Spec, req.Perp)
	if !ok {
		return
	}
	if req.EndT != 0 && (req.EndT < 1_000_000_000 || req.EndT > time.Now().Unix()) {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "endT must be the unix time of a bar that has opened.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
	defer cancel()
	got, err := h.examine(ctx, s, perp, req.EndT)
	if errors.Is(err, context.DeadlineExceeded) && r.Context().Err() == nil {
		httpx.Error(w, http.StatusServiceUnavailable, "unavailable", "The server is busy with other checks. Try again in a minute.")
		return
	}
	if err != nil {
		app.WriteError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"check": got})
}

// examine is the kept or new Check of s over the bars that end with the one
// that opened at endT; 0 is the last closed one.
func (h *handler) examine(ctx context.Context, s Spec, o *PerpOptions, endT int64) (*Check, error) {
	if endT == 0 {
		candles, err := h.closed(ctx, s)
		if err != nil {
			return nil, err
		}
		if len(candles) == 0 {
			return nil, &app.BadRequest{Msg: "There is no price history to check these rules on."}
		}
		endT = candles[len(candles)-1].T
	}
	named := s
	named.Name = ""
	raw, err := json.Marshal([]any{named, o, endT})
	if err != nil {
		return nil, err
	}
	return h.checks.answer(ctx, sha256.Sum256(raw), func() (*Check, error) {
		candles, moved, err := h.barsTo(ctx, s, endT)
		if err != nil {
			return nil, err
		}
		others, err := LoadOthers(ctx, h.d, s, candles)
		if err != nil {
			return nil, err
		}
		var rules func(int) *perp
		if o != nil {
			if err := o.validate(); err != nil {
				return nil, &app.BadRequest{Msg: err.Error()}
			}
			last := time.Unix(candles[len(candles)-1].T+market.BarSeconds(s.Interval), 0)
			rates := h.funding.read(ctx, h.d.Market, s.Symbol, time.Unix(candles[0].T, 0), last)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			terms, listed := paper.PopdexMargin(s.Symbol)
			rules = func(start int) *perp {
				p, _ := perpRules(s, candles, start, *o, terms, listed, rates)
				return &p
			}
		}
		done, err := h.checks.turn(ctx)
		if err != nil {
			return nil, err
		}
		defer done()
		b, err := ready(s, candles, others, rules)
		if err != nil {
			return nil, &app.BadRequest{Msg: err.Error()}
		}
		got, err := b.check(ctx)
		if err == nil && moved {
			got.Notes = append([]string{"The bars of the run on screen are no longer offered by the market feed, so this checks the same rules on the newest bars instead."}, got.Notes...)
		}
		return got, err
	})
}

// barsTo are s's closed bars up to the one that opened at endT, or, moved, the
// newest ones when the feed no longer has that one.
func (h *handler) barsTo(ctx context.Context, s Spec, endT int64) (candles []market.Candle, moved bool, err error) {
	candles, err = h.closed(ctx, s)
	if err != nil {
		return nil, false, err
	}
	if n := len(candles); n > 0 && candles[n-1].T == endT {
		return candles, false, nil
	}
	old, err := h.d.Market.CandlesBefore(ctx, s.Symbol, s.Interval, time.Unix(endT+1, 0), s.Bars)
	if err != nil {
		return nil, false, err
	}
	if m := len(old); m > 0 && old[m-1].T == endT && endT+market.BarSeconds(s.Interval) <= time.Now().Unix() {
		return old, false, nil
	}
	if len(candles) == 0 {
		return nil, false, &app.BadRequest{Msg: "There is no price history to check these rules on."}
	}
	return candles, true, nil
}
