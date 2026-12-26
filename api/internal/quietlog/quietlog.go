// Package quietlog keeps a problem that lasts from burying the others. A server whose exchanges can't be reached writes the
// same handful of warnings on every poll, hundreds in a few minutes; here each is written once, and then once per window with
// how many were held back.
package quietlog

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	window  = 10 * time.Minute // a warning that goes on is written once in this long
	maxKeys = 500              // different warnings remembered at once; past it lines are written as they come
)

// Handler passes everything below WARN on as it is.
type Handler struct {
	next slog.Handler
	*state
	bound string // the attributes and groups of a derived logger, part of what makes two lines the same
}

type state struct {
	mu    sync.Mutex
	lines map[string]*line
	next  time.Time // when the first window ends
}

type line struct {
	last  slog.Record
	to    slog.Handler
	until time.Time
	held  int
}

func New(next slog.Handler) *Handler {
	return &Handler{next: next, state: &state{lines: map[string]*line{}}}
}

func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *Handler) WithAttrs(as []slog.Attr) slog.Handler {
	return &Handler{h.next.WithAttrs(as), h.state, h.bound + slog.GroupValue(as...).String()}
}

func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{h.next.WithGroup(name), h.state, h.bound + "." + name}
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	for _, l := range h.ended(r.Time) {
		sum := l.last.Clone()
		sum.Time = r.Time
		sum.Add("repeated", l.held)
		_ = l.to.Handle(ctx, sum)
	}
	if r.Level >= slog.LevelWarn {
		key, gone := describe(r)
		if gone || h.repeats(h.bound+key, r) {
			return nil
		}
	}
	return h.next.Handle(ctx, r)
}

// describe names what makes two lines the same: the level, the message and the attributes, but not which symbol it was, so
// that one dead source is one line and not one for each market. gone: a warning only because its reader left (a closed page,
// a shutdown), which says nothing about the server.
func describe(r slog.Record) (key string, gone bool) {
	var b strings.Builder
	b.WriteString(r.Level.String())
	b.WriteString(r.Message)
	symbol := ""
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "symbol" {
			symbol = a.Value.String()
			return true
		}
		if err, ok := a.Value.Any().(error); ok && r.Level == slog.LevelWarn && errors.Is(err, context.Canceled) {
			gone = true
		}
		b.WriteString(" " + a.Key + "=" + a.Value.String())
		return true
	})
	key = b.String()
	if symbol != "" {
		key = strings.ReplaceAll(key, symbol, "") + " symbol"
	}
	return key, gone
}

// repeats reports whether r was written already in the running window, and counts it there. The first one opens the window.
func (h *Handler) repeats(key string, r slog.Record) bool {
	s := h.state
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.lines[key]; l != nil {
		l.last, l.held = r.Clone(), l.held+1
		return true
	}
	if len(s.lines) < maxKeys {
		until := r.Time.Add(window)
		if len(s.lines) == 0 || until.Before(s.next) {
			s.next = until
		}
		s.lines[key] = &line{to: h.next, until: until}
	}
	return false
}

// ended is the lines whose window is over and that had repeats, each starting a new window; those without are forgotten.
func (s *state) ended(now time.Time) []line {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lines) == 0 || now.Before(s.next) {
		return nil
	}
	var out []line
	s.next = now.Add(window)
	for key, l := range s.lines {
		switch {
		case now.Before(l.until):
		case l.held == 0:
			delete(s.lines, key)
			continue
		default:
			out = append(out, *l)
			l.held, l.until = 0, now.Add(window)
		}
		if l.until.Before(s.next) {
			s.next = l.until
		}
	}
	return out
}
