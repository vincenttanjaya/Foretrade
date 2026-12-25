package yahoo

import (
	"testing"
)

func TestParseReports(t *testing.T) {
	doc := func(events string) []byte {
		return []byte(`{"chart":{"result":[{"events":` + events + `}],"error":null}}`)
	}
	const a, b = "1763586000", "1771970400" // 2025-11-19 21:00 and 2026-02-24 22:00 UTC
	for name, c := range map[string]struct {
		body []byte
		want int
	}{
		"map":          {doc(`{"earnings":{"` + b + `":{"date":` + b + `,"epsActual":1.2},"` + a + `":{"date":` + a + `}}}`), 2},
		"list":         {doc(`{"earnings":[{"date":` + b + `},{"date":` + a + `},{"date":` + a + `}]}`), 2},
		"none":         {doc(`{}`), 0},
		"null":         {doc(`null`), 0},
		"empty":        {doc(`{"earnings":{}}`), 0},
		"other shape":  {doc(`{"earnings":"soon"}`), 0},
		"no date":      {doc(`{"earnings":{"x":{"epsEstimate":1}}}`), 0},
		"milliseconds": {doc(`{"earnings":[{"date":` + a + `000}]}`), 0},
		"not json":     {[]byte("<html>"), 0},
	} {
		got := parseReports(c.body)
		if len(got) != c.want {
			t.Errorf("%s: %v", name, got)
		}
		if len(got) == 2 && !got[0].At.Before(got[1].At) {
			t.Errorf("%s: not oldest first: %v", name, got)
		}
	}
}
