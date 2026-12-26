package main

import (
	"testing"
	"time"
)

const reasonKeys = "id symbol name known company side origin words savedAt reviewOn reviewedAt due closedAt outcome happened check note noteCost canNote"

// A reason on a market from the save to the record: its figures kept, its
// condition judged against the live price, closed with an outcome.
func TestIntegrationReasons(t *testing.T) {
	s := boot(t, options{})
	c := s.signIn(t)
	day := time.Now().UTC().AddDate(0, 0, 30).Format(time.DateOnly)
	ch := c.call("GET", "/api/reasons/choices?symbol=BTC", nil, 200)
	shape(t, ch, "", "symbol name company facts conditions open")
	shapeAll(t, ch, "facts", "key label value unit text to filed source why")
	shapeAll(t, ch, "conditions", "kind label unit suggest now why keys")
	line := num(t, ch, "facts.0.value") * 0.9

	r := c.call("POST", "/api/reasons", map[string]any{"symbol": "BTC", "words": "Scarce.", "reviewOn": day, "origin": "paper",
		"conditions": []any{map[string]any{"kind": "price_below", "value": line}}}, 201)
	shape(t, r, "reason", reasonKeys)
	shape(t, r, "reason.check", "state headline why onlyPrice newReport split conditions facts answers signs priceDate")
	shape(t, r, "reason.check.facts.0", "key label then now change changeText way note")
	id := str(t, r, "reason.id")
	if str(t, r, "reason.check.state") != "true" || str(t, r, "reason.check.conditions.0.state") != "holding" {
		t.Fatalf("%v", r)
	}

	// The price is under the line now: the line is moved, the fake price is not.
	if _, err := s.db.Exec(t.Context(), `update reasons set checked_at = now() - interval '1 day', conditions = jsonb_set(conditions, '{0,value}', to_jsonb($2::float8))
		where id = $1`, id, line*2); err != nil {
		t.Fatal(err)
	}
	r = c.call("GET", "/api/reasons/"+id, nil, 200)
	if str(t, r, "reason.check.state") != "broken" {
		t.Fatalf("%v", r)
	}
	list1 := c.call("GET", "/api/reasons", nil, 200)
	shape(t, list1, "", "reasons open closed more record")
	r = c.call("POST", "/api/reasons/"+id+"/close", map[string]any{"outcome": "wrong", "happened": "It fell."}, 200)
	if str(t, r, "reason.outcome") != "wrong" {
		t.Fatalf("%v", r)
	}
	if p := c.call("GET", "/api/reasons?show=closed", nil, 200); num(t, p, "record.wrong") != 1 || num(t, p, "open") != 0 {
		t.Fatalf("%v", p)
	}
	s.signIn(t).fail("GET", "/api/reasons/"+id, nil, 404, "not_found")
	c.fail("POST", "/api/reasons", map[string]any{"symbol": "BTC", "words": "", "reviewOn": day}, 400, "bad_request")
	c.call("DELETE", "/api/reasons/"+id, nil, 204)
}
