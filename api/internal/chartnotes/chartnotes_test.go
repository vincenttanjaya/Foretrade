package chartnotes

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/vincenttanjaya/Foretrade/api/internal/app/apptest"
	"github.com/vincenttanjaya/Foretrade/api/internal/store/storetest"
)

func list(t *testing.T, e *apptest.Env, symbol string) []Drawing {
	t.Helper()
	w := e.Do("GET", "/api/chart/drawings?symbol="+symbol, nil)
	if w.Code != 200 {
		t.Fatalf("list %s: %d %s", symbol, w.Code, w.Body)
	}
	return apptest.JSON[struct{ Drawings []Drawing }](t, w).Drawings
}

const line = `{"symbol":"nvda","kind":"trend","points":[{"t":1790928000,"price":171.2},{"t":1791014400,"price":182.4}],"currency":"USD","color":"gold","text":""}`

// A drawing is saved under the browser's id, changed by a second save, listed
// for its own symbol, deleted once, and put back by an undo.
func TestSaveListDelete(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	if got := list(t, e, "NVDA"); got == nil || len(got) != 0 {
		t.Fatalf("before: %v", got)
	}
	id := uuid.New().String()
	path := "/api/chart/drawings/" + id
	w := e.Do("PUT", path, line)
	d := apptest.JSON[struct{ Drawing Drawing }](t, w).Drawing
	if w.Code != 200 || d.ID != id || d.Symbol != "NVDA" || d.Kind != "trend" || len(d.Points) != 2 || d.Points[1] != (Point{T: 1791014400, Price: 182.4}) || d.CreatedAt.IsZero() {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w = e.Do("PUT", path, strings.Replace(line, "171.2", "170.5", 1))
	if moved := apptest.JSON[struct{ Drawing Drawing }](t, w).Drawing; w.Code != 200 || moved.Points[0].Price != 170.5 || !moved.CreatedAt.Equal(d.CreatedAt) {
		t.Fatalf("move: %d %s", w.Code, w.Body)
	}
	if got := list(t, e, "NVDA"); len(got) != 1 || got[0].Points[0].Price != 170.5 {
		t.Fatalf("list: %+v", got)
	}
	if got := list(t, e, "BTC"); len(got) != 0 {
		t.Fatalf("another symbol: %+v", got)
	}
	// An id names one drawing: it cannot turn into another symbol's or another kind.
	if w := e.Do("PUT", path, strings.Replace(line, "nvda", "BTC", 1)); w.Code != 409 {
		t.Fatalf("same id on BTC: %d %s", w.Code, w.Body)
	}
	if w := e.Do("PUT", path, strings.Replace(line, "trend", "fib", 1)); w.Code != 409 {
		t.Fatalf("same id as a fib: %d %s", w.Code, w.Body)
	}
	for i, want := range []int{204, 404} {
		if w := e.Do("DELETE", path, nil); w.Code != want {
			t.Fatalf("delete %d: %d %s", i, w.Code, w.Body)
		}
	}
	if w := e.Do("PUT", path, line); w.Code != 200 || len(list(t, e, "NVDA")) != 1 { // undo of the delete
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
}

// One user can never read, change or delete another's drawing, even with its id.
func TestOwnerOnly(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	path := "/api/chart/drawings/" + uuid.New().String()
	if w := e.Do("PUT", path, line); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	other := e.Session(storetest.User(t, e.DB))
	if w := e.DoAs(other, "GET", "/api/chart/drawings?symbol=NVDA", nil); w.Code != 200 || strings.Contains(w.Body.String(), "171.2") {
		t.Fatalf("other's list: %d %s", w.Code, w.Body)
	}
	if w := e.DoAs(other, "DELETE", path, nil); w.Code != 404 {
		t.Fatalf("other's delete: %d", w.Code)
	}
	// The same id is a drawing of the other user's own, not the first one's.
	if w := e.DoAs(other, "PUT", path, strings.Replace(line, "171.2", "1", 1)); w.Code != 200 {
		t.Fatalf("other's save: %d %s", w.Code, w.Body)
	}
	if got := list(t, e, "NVDA"); len(got) != 1 || got[0].Points[0].Price != 171.2 {
		t.Fatalf("changed by another user: %+v", got)
	}
	for _, m := range []string{"PUT", "DELETE"} {
		if w := e.DoAs(nil, m, path, line); w.Code != 401 {
			t.Fatalf("%s signed out: %d", m, w.Code)
		}
	}
	if w := e.DoAs(nil, "GET", "/api/chart/drawings?symbol=NVDA", nil); w.Code != 401 {
		t.Fatalf("list signed out: %d", w.Code)
	}
}

func TestRefuses(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	good := "/api/chart/drawings/" + uuid.New().String()
	for name, tc := range map[string][3]string{
		"id":         {"/api/chart/drawings/1", line, "id must be a UUID."},
		"symbol":     {good, strings.Replace(line, "nvda", "NOPE", 1), `unknown symbol "NOPE"`},
		"kind":       {good, strings.Replace(line, "trend", "circle", 1), "kind must be hline, trend, zone, fib or text."},
		"too many":   {good, strings.Replace(line, "trend", "hline", 1), "A hline takes 1 points."},
		"currency":   {good, strings.Replace(line, "USD", "$", 1), "currency must be a three-letter code."},
		"color":      {good, strings.Replace(line, "gold", "url(x)", 1), "color must be gold, blue, green, red or gray."},
		"price":      {good, strings.Replace(line, "171.2", "0", 1), "Each point needs a time and a price above zero."},
		"huge price": {good, strings.Replace(line, "171.2", "1e300", 1), "Each point needs a time and a price above zero."},
		"time":       {good, strings.Replace(line, "1790928000", "-5", 1), "Each point needs a time and a price above zero."},
		"empty note": {good, `{"symbol":"NVDA","kind":"text","points":[{"t":1,"price":1}],"currency":"USD","color":"gray","text":"  "}`, "Write the note first."},
		"long note":  {good, `{"symbol":"NVDA","kind":"text","points":[{"t":1,"price":1}],"currency":"USD","color":"gray","text":"` + strings.Repeat("é", 201) + `"}`, "text must be at most 200 characters."},
	} {
		w := e.Do("PUT", tc[0], tc[1])
		if w.Code != 400 || !strings.Contains(w.Body.String(), strings.ReplaceAll(tc[2], `"`, `\"`)) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := e.Do("GET", "/api/chart/drawings?symbol=NOPE", nil); w.Code != 400 {
		t.Errorf("list of an unknown symbol: %d", w.Code)
	}
	if got := list(t, e, "NVDA"); len(got) != 0 {
		t.Fatalf("a refused drawing was stored: %+v", got)
	}
}

// The cap holds when many saves arrive at once, and an existing drawing can
// still be moved on a full chart.
func TestCap(t *testing.T) {
	e := apptest.New(t, Register, apptest.Options{})
	s, ctx := New(e.DB), context.Background()
	d := Drawing{Symbol: "NVDA", Kind: "hline", Points: []Point{{T: 1, Price: 1}}, Currency: "USD", Color: "gold"}
	if _, err := e.DB.Exec(ctx, `insert into chart_drawings (user_id, id, symbol, kind, points, currency, color)
		select $1, gen_random_uuid(), 'NVDA', 'hline', '[{"t":1,"price":1}]', 'USD', 'gold' from generate_series(1, $2)`, e.User, perSymbol-1); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() {
			one := d
			one.ID = uuid.New().String()
			_, errs[i] = s.Save(ctx, e.User, one)
		})
	}
	wg.Wait()
	stored := 0
	for _, err := range errs {
		if err == nil {
			stored++
		} else if err.Error() != fmt.Sprintf("This chart has %d drawings, the most it keeps. Delete one first.", perSymbol) {
			t.Fatal(err)
		}
	}
	got, err := s.List(ctx, e.User, "NVDA")
	if err != nil || stored != 1 || len(got) != perSymbol {
		t.Fatalf("%d of %d stored, %d kept (%v)", stored, len(errs), len(got), err)
	}
	moved := got[0]
	moved.Points = []Point{{T: 2, Price: 2}}
	if m, err := s.Save(ctx, e.User, moved); err != nil || m.Points[0].Price != 2 {
		t.Fatalf("move on a full chart: %+v %v", m, err)
	}
	d.ID, d.Symbol = uuid.New().String(), "BTC"
	if _, err := s.Save(ctx, e.User, d); err != nil {
		t.Fatalf("another chart: %v", err)
	}
}
