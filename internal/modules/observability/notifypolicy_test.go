package observability

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestTimeIntervalMatches(t *testing.T) {
	// Monday 2026-12-07 10:30 UTC.
	mon := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	cases := []struct {
		spec TimeIntervalSpec
		at   time.Time
		want bool
	}{
		{TimeIntervalSpec{Times: []TimeRange{{"09:00", "17:00"}}}, mon, true},
		{TimeIntervalSpec{Times: []TimeRange{{"09:00", "10:30"}}}, mon, false}, // end is exclusive
		{TimeIntervalSpec{Weekdays: []string{"monday:friday"}}, mon, true},
		{TimeIntervalSpec{Weekdays: []string{"saturday", "sunday"}}, mon, false},
		{TimeIntervalSpec{DaysOfMonth: []string{"1:7"}}, mon, true},
		{TimeIntervalSpec{DaysOfMonth: []string{"-1"}}, time.Date(2026, 12, 31, 1, 0, 0, 0, time.UTC), true},
		{TimeIntervalSpec{DaysOfMonth: []string{"-1"}}, time.Date(2026, 2, 28, 1, 0, 0, 0, time.UTC), true},
		{TimeIntervalSpec{DaysOfMonth: []string{"-1"}}, time.Date(2026, 2, 27, 1, 0, 0, 0, time.UTC), false},
		{TimeIntervalSpec{Months: []string{"december"}}, mon, true},
		{TimeIntervalSpec{Months: []string{"1:11"}}, mon, false},
		{TimeIntervalSpec{Years: []string{"2026:2027"}}, mon, true},
		// 10:30 UTC is 11:30 in Amsterdam (winter), outside 09:00 to 11:00.
		{TimeIntervalSpec{Times: []TimeRange{{"09:00", "11:00"}}, Location: "Europe/Amsterdam"}, mon, false},
		{TimeIntervalSpec{Times: []TimeRange{{"11:00", "12:00"}}, Location: "Europe/Amsterdam"}, mon, true},
		{TimeIntervalSpec{Weekdays: []string{"monday"}, Times: []TimeRange{{"00:00", "24:00"}}}, mon, true},
	}
	for i, c := range cases {
		if err := checkInterval(c.spec); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if got := c.spec.Matches(c.at); got != c.want {
			t.Errorf("case %d %+v at %s: %v", i, c.spec, c.at, got)
		}
	}
	for _, bad := range []TimeIntervalSpec{
		{Times: []TimeRange{{"17:00", "09:00"}}},
		{Times: []TimeRange{{"25:00", "26:00"}}},
		{Weekdays: []string{"funday"}},
		{Weekdays: []string{"friday:monday"}},
		{DaysOfMonth: []string{"0"}},
		{DaysOfMonth: []string{"-3:5"}},
		{Months: []string{"13"}},
		{Location: "Mars/Olympus"},
	} {
		if checkInterval(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

const (
	alerterA = "aaaaaaaa-0000-0000-0000-000000000001"
	alerterB = "aaaaaaaa-0000-0000-0000-000000000002"
	alerterC = "aaaaaaaa-0000-0000-0000-000000000003"
)

func testTree() PolicyTree {
	return PolicyTree{Root: Policy{Receivers: []string{alerterA}, Routes: []Policy{
		{Matchers: []PolicyMatcher{{"team", "=", "db"}}, Receivers: []string{alerterB}, Continue: true, MuteTimeIntervals: []string{"nights"}},
		{Matchers: []PolicyMatcher{{"severity", "=~", "critical|page"}}, Receivers: []string{alerterC}, Routes: []Policy{
			{Matchers: []PolicyMatcher{{"env", "!=", "prod"}}, ActiveTimeIntervals: []string{"office"}},
		}},
		{Matchers: []PolicyMatcher{{"team", "=", "db"}}, Receivers: []string{alerterC}},
	}}}
}

func TestPolicyRouting(t *testing.T) {
	iv := map[string][]TimeIntervalSpec{
		"nights": {{Times: []TimeRange{{"00:00", "06:00"}}}},
		"office": {{Weekdays: []string{"monday:friday"}, Times: []TimeRange{{"09:00", "17:00"}}}},
	}
	day := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)    // Monday
	night := time.Date(2026, 12, 7, 3, 0, 0, 0, time.UTC)   // Monday night
	sunday := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC) // Sunday
	tree := testTree()
	route := func(labels map[string]string, at time.Time) ([]string, bool) {
		return deliver(tree.Route(labels, at, iv))
	}
	// No child matches: the root's Alerter.
	if r, held := route(map[string]string{"team": "web"}, day); !slices.Equal(r, []string{alerterA}) || held {
		t.Fatalf("default: %v %v", r, held)
	}
	// The db policy continues, so the critical one is tried too; the third
	// (also db) is not reached because the critical one does not continue.
	if r, _ := route(map[string]string{"team": "db", "severity": "critical", "env": "prod"}, day); !slices.Equal(r, []string{alerterB, alerterC}) {
		t.Fatalf("continue: %v", r)
	}
	// Muted at night: only the policies that are not muted deliver.
	if r, held := route(map[string]string{"team": "db"}, night); !slices.Equal(r, []string{alerterC}) || held {
		t.Fatalf("db at night: %v %v", r, held)
	}
	// A child without Alerters uses its parent's, and only in office hours.
	if r, held := route(map[string]string{"severity": "page", "env": "staging"}, day); !slices.Equal(r, []string{alerterC}) || held {
		t.Fatalf("inherited: %v %v", r, held)
	}
	if r, held := route(map[string]string{"severity": "page", "env": "staging"}, sunday); len(r) != 0 || !held {
		t.Fatalf("outside active times: %v %v", r, held)
	}
	// An empty tree routes nothing: alerts go to every matching Alerter.
	if (PolicyTree{}).active() {
		t.Fatal("empty tree is active")
	}
}

func TestPolicyAPIAndEvaluator(t *testing.T) {
	m, _ := testModule(t)
	var log alertLog
	log.hook(m)
	h, _ := mux(m)
	ctx := context.Background()
	// Viewers cannot change policies.
	if w := call(t, h, "POST", "/api/observe/time-intervals", TimeInterval{Name: "always", TimeIntervals: []TimeIntervalSpec{{}}}, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer made an interval: %d", w.Code)
	}
	if w := call(t, h, "POST", "/api/observe/time-intervals", TimeInterval{Name: "bad", TimeIntervals: []TimeIntervalSpec{{Weekdays: []string{"funday"}}}}, operatorUser, nil); w.Code != 400 {
		t.Fatalf("bad interval: %d", w.Code)
	}
	w := call(t, h, "POST", "/api/observe/time-intervals", TimeInterval{Name: "always", TimeIntervals: []TimeIntervalSpec{{}}}, operatorUser, nil)
	if w.Code != 200 {
		t.Fatalf("interval: %d %s", w.Code, w.Body)
	}
	var made struct{ ID string }
	_ = json.Unmarshal(w.Body.Bytes(), &made)
	// A policy naming an interval that does not exist is refused.
	bad := PolicyTree{Root: Policy{Routes: []Policy{{Matchers: []PolicyMatcher{{"job", "=", "api"}}, MuteTimeIntervals: []string{"never-made"}}}}}
	if w := call(t, h, "PUT", "/api/observe/policies", bad, operatorUser, nil); w.Code != 400 {
		t.Fatalf("unknown interval: %d", w.Code)
	}
	tree := PolicyTree{Root: Policy{Receivers: []string{alerterA}, Routes: []Policy{
		{Matchers: []PolicyMatcher{{"job", "=", "api"}}, Receivers: []string{alerterB}, MuteTimeIntervals: []string{"always"}},
		{Matchers: []PolicyMatcher{{"job", "=", "web"}}, Receivers: []string{alerterC}},
	}}}
	if w := call(t, h, "PUT", "/api/observe/policies", tree, operatorUser, nil); w.Code != 200 {
		t.Fatalf("save tree: %d %s", w.Code, w.Body)
	}
	// A stale version is refused.
	if w := call(t, h, "PUT", "/api/observe/policies", tree, operatorUser, nil); w.Code != 409 {
		t.Fatalf("stale save: %d", w.Code)
	}
	// An interval in use cannot be deleted.
	if w := call(t, h, "DELETE", "/api/observe/time-intervals/"+made.ID, nil, operatorUser, nil); w.Code != 409 {
		t.Fatalf("delete in use: %d", w.Code)
	}
	var res struct {
		Receivers []string `json:"receivers"`
		Held      bool     `json:"held"`
	}
	w = call(t, h, "POST", "/api/observe/policies/test", PolicyTest{Labels: map[string]string{"job": "web"}}, viewerUser, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if !slices.Equal(res.Receivers, []string{alerterC}) || res.Held {
		t.Fatalf("test route: %s", w.Body)
	}

	// The evaluator sends web alerts to C only, and holds api alerts back
	// while their policy is muted.
	now := time.Now()
	web := createRule(t, h, thresholdRule("Web", "web_load", 0, 0))
	writeSample(t, m, "web_load", map[string]string{"job": "web"}, now, 9)
	_ = m.evalGroup(ctx, web.Group.ID, now)
	log.mu.Lock()
	if len(log.raised) != 1 || !slices.Equal(log.raised[0].Route, []string{alerterC}) {
		t.Fatalf("raised %+v", log.raised)
	}
	log.mu.Unlock()
	api := createRule(t, h, thresholdRule("Api", "api_load", 0, 0))
	writeSample(t, m, "api_load", map[string]string{"job": "api"}, now, 9)
	_ = m.evalGroup(ctx, api.Group.ID, now)
	st := states(t, h, api.UID)
	if len(st) != 1 || st[0].State != "firing" || !st[0].Silenced || st[0].Raised {
		t.Fatalf("muted instance: %+v", st)
	}
	if r, _ := log.counts(); r != 1 {
		t.Fatal("a muted policy's alert was raised")
	}
}
