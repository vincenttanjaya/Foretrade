package quietlog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

var start = time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)

// lines writes the records through a Handler and answers what came out.
func lines(records ...slog.Record) []string {
	var out bytes.Buffer
	h := New(slog.NewTextHandler(&out, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}))
	for _, r := range records {
		h.Handle(context.Background(), r)
	}
	return strings.Split(strings.TrimSpace(out.String()), "\n")
}

func rec(after time.Duration, l slog.Level, msg string, args ...any) slog.Record {
	r := slog.NewRecord(start.Add(after), l, msg, 0)
	r.Add(args...)
	return r
}

func TestHandler(t *testing.T) {
	down := errors.New("status 503")
	symbol := func(s string) slog.Record {
		return rec(time.Second, slog.LevelWarn, "analysis failed", "symbol", s, "err", fmt.Errorf("yahoo: %s unavailable", s))
	}
	for name, c := range map[string]struct {
		in   []slog.Record
		want []string
	}{
		"a repeated warning is written once, then counted when its window ends": {
			[]slog.Record{
				rec(0, slog.LevelWarn, "source down", "err", down), rec(time.Minute, slog.LevelWarn, "source down", "err", down),
				rec(2*time.Minute, slog.LevelWarn, "source down", "err", down), rec(11*time.Minute, slog.LevelInfo, "http"),
				rec(12*time.Minute, slog.LevelWarn, "source down", "err", down), rec(22*time.Minute, slog.LevelInfo, "http"),
			},
			[]string{`level=WARN msg="source down" err="status 503"`, `level=WARN msg="source down" err="status 503" repeated=2`, `level=INFO msg=http`,
				`level=WARN msg="source down" err="status 503" repeated=1`, `level=INFO msg=http`},
		},
		"one that stopped is new when it comes back": {
			[]slog.Record{rec(0, slog.LevelWarn, "source down"), rec(11*time.Minute, slog.LevelInfo, "http"), rec(12*time.Minute, slog.LevelWarn, "source down")},
			[]string{`level=WARN msg="source down"`, `level=INFO msg=http`, `level=WARN msg="source down"`},
		},
		"the same reason for many symbols is one line": {
			[]slog.Record{symbol("NVDA"), symbol("TSLA"), symbol("BTC")},
			[]string{`level=WARN msg="analysis failed" symbol=NVDA err="yahoo: NVDA unavailable"`},
		},
		"another reason, another path and an error beside a warning are their own": {
			[]slog.Record{
				rec(0, slog.LevelWarn, "upstream", "path", "/a", "err", down), rec(0, slog.LevelWarn, "upstream", "path", "/b", "err", down),
				rec(0, slog.LevelWarn, "upstream", "path", "/a", "err", errors.New("status 401")), rec(0, slog.LevelError, "upstream", "path", "/a", "err", down),
			},
			[]string{`level=WARN msg=upstream path=/a err="status 503"`, `level=WARN msg=upstream path=/b err="status 503"`,
				`level=WARN msg=upstream path=/a err="status 401"`, `level=ERROR msg=upstream path=/a err="status 503"`},
		},
		"a warning because the reader left is none; an error is kept": {
			[]slog.Record{rec(0, slog.LevelWarn, "upstream", "err", fmt.Errorf("get: %w", context.Canceled)), rec(0, slog.LevelError, "stopped", "err", context.Canceled)},
			[]string{`level=ERROR msg=stopped err="context canceled"`},
		},
		"requests are all written": {
			[]slog.Record{rec(0, slog.LevelInfo, "http"), rec(0, slog.LevelInfo, "http")},
			[]string{`level=INFO msg=http`, `level=INFO msg=http`},
		},
	} {
		if got := lines(c.in...); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
}

// A line that names something else each time must not fill the memory: past the limit lines are written, never lost.
func TestHandlerLimit(t *testing.T) {
	var in []slog.Record
	for i := range maxKeys + 5 {
		in = append(in, rec(0, slog.LevelWarn, "odd", "id", i))
	}
	in = append(in, rec(0, slog.LevelWarn, "odd", "id", maxKeys+1), rec(0, slog.LevelWarn, "odd", "id", 1))
	if got := lines(in...); len(got) != maxKeys+6 {
		t.Errorf("%d lines", len(got))
	}
}

// A derived logger's own attributes are part of the line.
func TestHandlerWith(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(New(slog.NewTextHandler(&out, nil)))
	log.With("job", "a").Warn("failed")
	log.With("job", "b").Warn("failed")
	log.With("job", "a").Warn("failed")
	if n := strings.Count(out.String(), "failed"); n != 2 || !strings.Contains(out.String(), "job=b") {
		t.Errorf("%d lines: %s", n, out.String())
	}
}
