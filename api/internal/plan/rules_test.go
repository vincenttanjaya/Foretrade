package plan

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"
)

func TestWaits(t *testing.T) {
	r := func(k Key, mode string, value float64) *Rule {
		return &Rule{Key: k, Mode: mode, Value: value, Unit: "pct"}
	}
	for name, tc := range map[string]struct {
		cur, next *Rule
		want      bool
	}{
		"new rule":                    {nil, r(RiskPerTrade, Stop, 1), false},
		"tighter":                     {r(RiskPerTrade, Stop, 2), r(RiskPerTrade, Stop, 1), false},
		"looser":                      {r(RiskPerTrade, Stop, 1), r(RiskPerTrade, Stop, 2), true},
		"off":                         {r(RiskPerTrade, Stop, 1), nil, true},
		"stop to remind":              {r(RiskPerTrade, Stop, 1), r(RiskPerTrade, Remind, 1), true},
		"a reminder may loosen":       {r(RiskPerTrade, Remind, 1), r(RiskPerTrade, Remind, 2), false},
		"a reminder may go":           {r(RiskPerTrade, Remind, 1), nil, false},
		"a daily reminder may not":    {r(DayLoss, Remind, 3), r(DayLoss, Remind, 4), true},
		"nor be turned off":           {r(DayLoss, Remind, 3), nil, true},
		"daily reminder to stop":      {r(DayLoss, Remind, 3), r(DayLoss, Stop, 3), false},
		"fewer cool-down minutes":     {r(CoolDown, Stop, 60), r(CoolDown, Stop, 30), true},
		"more cool-down minutes":      {r(CoolDown, Stop, 60), r(CoolDown, Stop, 90), false},
		"after more losses":           {&Rule{Key: CoolDown, Mode: Stop, Value: 60, Losses: 3}, &Rule{Key: CoolDown, Mode: Stop, Value: 60, Losses: 4}, true},
		"less reward":                 {r(RewardRisk, Stop, 2), r(RewardRisk, Stop, 1), true},
		"dollars for percent":         {r(DayLoss, Stop, 3), &Rule{Key: DayLoss, Mode: Stop, Value: 100, Unit: "usd"}, true},
		"tighter number, looser mode": {r(RiskPerTrade, Stop, 2), r(RiskPerTrade, Remind, 1), true},
	} {
		if got := waits(tc.cur, tc.next); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestClean(t *testing.T) {
	got, err := clean(Suggested())
	if err != nil || !slices.Equal(got, Suggested()) {
		t.Fatalf("the suggestions themselves: %+v %v", got, err)
	}
	got, err = clean([]Rule{{Key: RiskPerTrade, Mode: Stop, Value: 2, Losses: 9}, {Key: StopRequired, Mode: Remind, Value: 5}})
	if err != nil || !slices.Equal(got, []Rule{{Key: StopRequired, Mode: Remind, Unit: "pct"}, {Key: RiskPerTrade, Mode: Stop, Value: 2, Unit: "pct"}}) {
		t.Errorf("%+v %v", got, err)
	}
	for name, rules := range map[string][]Rule{
		"unknown":        {{Key: "luck", Mode: Stop, Value: 1}},
		"twice":          {{Key: RiskPerTrade, Mode: Stop, Value: 1}, {Key: RiskPerTrade, Mode: Remind, Value: 2}},
		"off":            {{Key: RiskPerTrade, Mode: Off, Value: 1}},
		"zero":           {{Key: RiskPerTrade, Mode: Stop}},
		"negative":       {{Key: DayLoss, Mode: Stop, Value: -3}},
		"not a number":   {{Key: DayLoss, Mode: Stop, Value: math.NaN()}},
		"infinite":       {{Key: DayLoss, Mode: Stop, Value: math.Inf(1), Unit: "usd"}},
		"over 100%":      {{Key: DayLoss, Mode: Stop, Value: 101}},
		"half a trade":   {{Key: Positions, Mode: Stop, Value: 2.5}},
		"risk in $":      {{Key: RiskPerTrade, Mode: Stop, Value: 50, Unit: "usd"}},
		"after 0 losses": {{Key: CoolDown, Mode: Stop, Value: 30}},
	} {
		var wrong *BadRequest
		if _, err := clean(rules); !errors.As(err, &wrong) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDaysInTheUsersZone(t *testing.T) {
	jakarta, _ := time.LoadLocation("Asia/Jakarta")
	ny, _ := time.LoadLocation("America/New_York")
	at := func(s string) time.Time {
		x, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, tc := range []struct {
		now             string
		loc             *time.Location
		day, next, week string
	}{
		{"2026-12-23T16:59:00Z", jakarta, "2026-12-22T17:00:00Z", "2026-12-23T17:00:00Z", "2026-12-20T17:00:00Z"},
		{"2026-12-23T17:00:00Z", jakarta, "2026-12-23T17:00:00Z", "2026-12-24T17:00:00Z", "2026-12-20T17:00:00Z"},
		{"2026-12-20T16:00:00Z", jakarta, "2026-12-19T17:00:00Z", "2026-12-20T17:00:00Z", "2026-12-13T17:00:00Z"}, // Sunday: still last Monday's week
		{"2026-03-08T12:00:00Z", ny, "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z", "2026-03-02T05:00:00Z"},      // a 23-hour day
	} {
		now := at(tc.now)
		if d, n, w := dayStart(now, tc.loc), nextDay(now, tc.loc), weekStart(now, tc.loc); !d.Equal(at(tc.day)) || !n.Equal(at(tc.next)) || !w.Equal(at(tc.week)) {
			t.Errorf("%s in %s: %s %s %s", tc.now, tc.loc, d.UTC(), n.UTC(), w.UTC())
		}
	}
	for _, name := range []string{"", "Local", "Mars/Olympus", "../etc/passwd"} {
		if _, err := zone(name); err == nil {
			t.Errorf("%q passed", name)
		}
	}
}
