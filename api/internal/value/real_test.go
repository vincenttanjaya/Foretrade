package value

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo"
)

// yahooPoints reads a recorded Yahoo answer through the real client.
func yahooPoints(t *testing.T, symbol string) []yahoo.FundamentalPoint {
	t.Helper()
	raw, err := os.ReadFile("../yahoo/testdata/fundamentals-" + symbol + ".json")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(raw) }))
	defer srv.Close()
	pts, err := yahoo.New(yahoo.Config{Base: srv.URL, Unpaced: true}).Fundamentals(context.Background(), symbol)
	if err != nil {
		t.Fatal(err)
	}
	return pts
}
