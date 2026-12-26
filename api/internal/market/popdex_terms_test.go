package market

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// termsServer answers each path with its pages in turn, the cursor being the page's number.
func termsServer(t *testing.T, pages map[string][]string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		list := pages[strings.TrimPrefix(r.URL.Path, "/api/v1/")]
		var i int
		if err := json.Unmarshal([]byte(r.URL.Query().Get("cursor")), &i); err != nil || i >= len(list) || list[i] == "" {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		next := ""
		if i+1 < len(list) {
			next = string(rune('0' + i + 1))
		}
		w.Write([]byte(`{"code":"200","msg":"success","cursor":"` + next + `","data":` + list[i] + `}`))
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL)
	c.PopdexBase = srv.URL
	return c
}

const (
	twoTickers = `[{"symbol":"NVDAUSDT","status":"Trading"},{"symbol":"GMEUSDT","status":"Suspended"}]`
	twoCaps    = `[{"symbol":"NVDAUSDT","fundingCap":"0.0225"},{"symbol":"GMEUSDT","fundingCap":0.0225}]`
)

func TestReadPopdexTerms(t *testing.T) {
	want := []PopdexTier{{200e3, 20, 0.03}, {500e3, 10, 0.06}}
	for name, tiers := range map[string][]string{
		"a row per step, over two pages, in any order": {
			`[{"symbol":"NVDAUSDT","tier":"2","minTierValue":"200000","maxTierValue":"500000","leverage":"10","mmr":"0.06"}]`,
			`[{"symbol":"NVDAUSDT","tier":"1","minTierValue":"0","maxTierValue":"200000","leverage":"20","mmr":"0.03"},
			  {"symbol":"NVDAUSDT","tier":"1","minTierValue":"0","maxTierValue":"200000","leverage":"20","mmr":"0.03"}]`},
		"a row per contract": {`[{"symbol":"NVDAUSDT","tiers":[{"upTo":200000,"maxLeverage":20,"maintenanceMarginRate":0.03},{"upTo":500000,"maxLeverage":10,"maintenanceMarginRate":0.06}]}]`},
	} {
		got := termsServer(t, map[string][]string{"market/tickers": {twoTickers}, "config/futures-tier": tiers, "config/symbols": {twoCaps}}).ReadPopdexTerms(t.Context())
		if got.TiersErr != nil || got.StatusErr != nil || got.FundingCapsErr != nil || !slices.Equal(got.Tiers["NVDAUSDT"], want) || len(got.Bad) != 0 ||
			got.Status["NVDAUSDT"] != PopdexTrading || got.Status["GMEUSDT"] != "Suspended" || got.FundingCaps["GMEUSDT"] != 0.0225 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// What cannot be read is an error or a contract left out, never fewer steps.
func TestReadPopdexTermsGarbled(t *testing.T) {
	good := `{"symbol":"GMEUSDT","maxTierValue":"200000","leverage":"5","mmr":"0.12"}`
	for name, x := range map[string]struct {
		pages []string
		shape bool
		says  string
	}{
		"the second page fails": {[]string{"[" + good + "]", ""}, false, "503"},
		"an unknown field name": {[]string{`[{"symbol":"GMEUSDT","ceiling":"200000","leverage":"5","mmr":"0.12"}]`}, true, "ceiling, leverage, mmr, symbol"},
		"two that could be it":  {[]string{`[{"symbol":"GMEUSDT","maxTierValue":"200000","maxNotional":"1","leverage":"5","mmr":"0.12"}]`}, true, "maxNotional"},
		"no contract":           {[]string{`[{"maxTierValue":"200000","leverage":"5","mmr":"0.12"}]`}, true, "leverage"},
		"an empty list":         {[]string{`[]`}, false, "empty"},
		"another type":          {[]string{`{"list":[]}`}, false, "futures-tier"},
	} {
		got := termsServer(t, map[string][]string{"market/tickers": {twoTickers}, "config/futures-tier": x.pages}).ReadPopdexTerms(t.Context())
		if got.TiersErr == nil || got.Tiers != nil || errors.Is(got.TiersErr, ErrPopdexShape) != x.shape || !strings.Contains(got.TiersErr.Error(), x.says) {
			t.Errorf("%s: %v %+v", name, got.TiersErr, got.Tiers)
		}
		if got.StatusErr != nil || got.FundingCapsErr == nil {
			t.Errorf("%s: each list stands alone: %v %v", name, got.StatusErr, got.FundingCapsErr)
		}
	}
	for name, bad := range map[string]string{
		"not a number":        `{"symbol":"NVDAUSDT","maxTierValue":"lots","leverage":"20","mmr":"0.03"}`,
		"half a leverage":     `{"symbol":"NVDAUSDT","maxTierValue":"200000","leverage":"2.5","mmr":"0.03"}`,
		"a missing step":      `{"symbol":"NVDAUSDT","minTierValue":"200000","maxTierValue":"500000","leverage":"10","mmr":"0.06"}`,
		"not a finite number": `{"symbol":"NVDAUSDT","maxTierValue":"Infinity","leverage":"20","mmr":"0.03"}`,
	} {
		got := termsServer(t, map[string][]string{"config/futures-tier": {"[" + good + "," + bad + "]"}}).ReadPopdexTerms(t.Context())
		if got.TiersErr != nil || len(got.Tiers) != 1 || !slices.Equal(got.Bad, []string{"NVDAUSDT"}) {
			t.Errorf("%s: %v %+v %v", name, got.TiersErr, got.Tiers, got.Bad)
		}
	}
}
