package main

import (
	"strings"
	"testing"
	"time"

	"github.com/vincenttanjaya/Foretrade/api/internal/yahoo/yahootest"
)

// A report date read by the real job reaches the calendar and the user's
// "nothing new before earnings" rule.
func TestIntegrationCalendar(t *testing.T) {
	report := time.Now().Add(30 * time.Hour)
	s := boot(t, options{earnings: true, yahoo: func(f *yahootest.Fake) {
		f.Set(yahootest.Daily("NVDA", "USD", 100, 101, 102))
		f.SetReports("NVDA", report)
	}})
	c, other := s.signIn(t), s.signIn(t)
	var page any
	eventually(t, 20*time.Second, "NVDA's date", func() bool {
		page = c.call("GET", "/api/calendar?symbols=NVDA", nil, 200)
		return str(t, page, "reports.0.state") == "listed"
	})
	shape(t, page, "", "from to events holding watching reports missing reminders")
	shapeAll(t, page, "events", "id kind key title about symbol name day at when certainty from to major mine region venues source sourceUrl moves liquidation")
	shape(t, page, "reports.0", "symbol name state why event")

	c.call("PUT", "/api/plan/rules", `{"timeZone":"Asia/Jakarta","rules":[{"key":"earnings","mode":"stop","value":72}]}`, 200)
	c.fail("POST", "/api/orders", `{"symbol":"NVDA","side":"buy","notional":1000}`, 409, "rule_blocked")
	check := c.call("POST", "/api/plan/check", `{"symbol":"NVDA","side":"buy","notional":1000}`, 200)
	if text := str(t, check, "lines.0.text"); !strings.HasPrefix(text, "NVDA reports ") {
		t.Fatalf("the rule says %q", text)
	}
	other.call("POST", "/api/orders", `{"symbol":"NVDA","side":"buy","notional":1000}`, 200)
	if mine := other.call("GET", "/api/calendar?mine=true", nil, 200); str(t, mine, "holding.0") != "NVDA" {
		t.Fatalf("holding: %v", mine)
	}

	if on := c.call("PUT", "/api/calendar/reminders", `{"on":true}`, 200); at(t, on, "on") != true {
		t.Fatalf("reminders: %v", on)
	}
	day := time.Now().AddDate(0, 0, 40).Format(time.DateOnly)
	if r := c.call("PUT", "/api/calendar/earnings/TSM", `{"day":"`+day+`","session":"before"}`, 200); str(t, r, "state") != "yours" || str(t, r, "event.day") != day {
		t.Fatalf("own date: %v", r)
	}
	if r := other.call("GET", "/api/calendar?symbols=TSM", nil, 200); str(t, r, "reports.0.state") == "yours" {
		t.Fatalf("someone else's date: %v", r)
	}
	c.call("DELETE", "/api/calendar/earnings/TSM", nil, 200)
	c.fail("PUT", "/api/calendar/earnings/BTC", `{"day":"`+day+`"}`, 404, "not_found")
	c.fail("GET", "/api/calendar?from=2027-01-01&to=2028-01-01", nil, 400, "bad_request")
}
