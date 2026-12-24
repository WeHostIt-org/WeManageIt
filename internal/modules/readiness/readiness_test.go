package readiness

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

var at = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) *time.Time { t := at.Add(-d); return &t }

// ready is a service that meets every check that applies to it.
func ready() Facts {
	return Facts{ID: "s1", Name: "Checkout", OwnerID: "team", Tier: 1, Monitors: 1, RoutedMonitors: 1, SLOs: 1, Runbooks: 1, Docs: 1, OnCall: 1,
		Data:  []DataFacts{{State: "known", LastCopy: ago(time.Hour), LastTested: ago(day)}, {State: "stateless"}},
		Units: 2, Limited: 2, Healthy: 2, Images: 2, Scanned: 2, Servers: 1, ServersChecked: 1, Certificates: 1, FirstExpiry: ago(-60 * day), Secrets: &SecretFacts{Total: 2}}
}

func resultOf(t *testing.T, c Card, key string) Result {
	t.Helper()
	for _, r := range c.Checks {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no check %s", key)
	return Result{}
}

// TestBuiltInChecks has a fixture for every state of every built-in check.
func TestBuiltInChecks(t *testing.T) {
	s := defaultSettings()
	cases := []struct {
		check, state, detail string
		change               func(*Facts)
	}{
		{"owner", Pass, "Owned", nil},
		{"owner", Fail, "No team", func(f *Facts) { f.OwnerID = "" }},
		{"documentation", Pass, "1 page", nil},
		{"documentation", Fail, "No Docs page", func(f *Facts) { f.Docs = 0 }},
		{"monitoring", Pass, "1 active monitor", nil},
		{"monitoring", Fail, "No monitor", func(f *Facts) { f.Monitors = 0 }},
		{"monitoring", Fail, "paused", func(f *Facts) { f.Monitors, f.PausedMonitors = 0, 2 }},
		{"alerts", Pass, "1 source of alerts reaches someone", nil},
		{"alerts", Pass, "escalation", func(f *Facts) { f.RoutedMonitors, f.AlertingSLOs = 0, 0; f.Escalations = 1 }},
		{"alerts", Fail, "no alerter", func(f *Facts) { f.RoutedMonitors = 0 }},
		{"alerts", Fail, "Nothing raises", func(f *Facts) { f.Monitors, f.RoutedMonitors = 0, 0; f.Escalations = 1 }},
		{"slo", Pass, "1 SLO", nil},
		{"slo", Fail, "No SLO", func(f *Facts) { f.SLOs = 0 }},
		{"runbook", Pass, "1 runbook", nil},
		{"runbook", Fail, "No runbook", func(f *Facts) { f.Runbooks = 0 }},
		{"on-call", Pass, "1 on-call schedule", nil},
		{"on-call", Pass, "escalation policy", func(f *Facts) { f.OnCall, f.Escalations = 0, 1 }},
		{"on-call", Fail, "no on-call schedule", func(f *Facts) { f.OnCall = 0 }},
		{"on-call", Fail, "nobody", func(f *Facts) { f.OnCall, f.OwnerID = 0, "" }},
		{"backup", Pass, "48 hours", nil},
		{"backup", Fail, "1 of 2 parts with data is not fully", func(f *Facts) { f.Data = append(f.Data, DataFacts{State: "none"}) }},
		{"backup", Fail, "no backup from the last 48 hours", func(f *Facts) { f.Data[0].LastCopy = ago(49 * time.Hour) }},
		{"backup", Fail, "no backup from the last", func(f *Facts) { f.Data[0].LastCopy = nil }},
		{"backup", Unknown, "not known", func(f *Facts) { f.Data[0].State = "unknown" }},
		{"backup", NotApplicable, "keeps no data", func(f *Facts) { f.Data = f.Data[1:] }},
		{"restore-test", Pass, "90 days", nil},
		{"restore-test", Fail, "never", func(f *Facts) { f.Data[0].LastTested = nil }},
		{"restore-test", Fail, "older than 90 days", func(f *Facts) { f.Data[0].LastTested = ago(91 * day) }},
		{"restore-test", Unknown, "not known", func(f *Facts) { f.Data[0].State = "unknown" }},
		{"restore-test", NotApplicable, "keeps no data", func(f *Facts) { f.Data = nil }},
		{"limits", Pass, "Every container has a memory limit", nil},
		{"limits", Fail, "1 of 2 containers does not have a memory limit", func(f *Facts) { f.Limited, f.NoLimit = 1, 1 }},
		{"limits", Unknown, "is not known", func(f *Facts) { f.Limited = 1 }},
		{"limits", NotApplicable, "runs no container", func(f *Facts) { f.Units = 0 }},
		{"health-check", Pass, "Its container has a health check", func(f *Facts) { f.Units, f.Healthy = 1, 1 }},
		{"health-check", Fail, "2 of 2 containers do not have a health check", func(f *Facts) { f.Healthy, f.Unhealthy = 0, 2 }},
		{"vulnerabilities", Pass, "No open", nil},
		{"vulnerabilities", Fail, "3 open critical", func(f *Facts) { f.Critical = 3 }},
		{"vulnerabilities", Unknown, "1 of 2 images has not been scanned", func(f *Facts) { f.Scanned = 1 }},
		{"vulnerabilities", NotApplicable, "", func(f *Facts) { f.Images = 0 }},
		{"exposure", Pass, "No open", nil},
		{"exposure", Fail, "1 open exposure finding on", func(f *Facts) { f.Exposures = 1 }},
		{"exposure", Unknown, "1 of 1 Server has not been checked", func(f *Facts) { f.ServersChecked = 0 }},
		{"exposure", NotApplicable, "", func(f *Facts) { f.Servers = 0 }},
		{"tls", Pass, "valid until 2027-01-09", nil},
		{"tls", Fail, "does not verify", func(f *Facts) { f.InvalidCertificates = 1 }},
		{"tls", Fail, "expired on 2026-11-09", func(f *Facts) { f.FirstExpiry = ago(day) }},
		{"tls", Fail, "expires on 2026-11-20", func(f *Facts) { f.FirstExpiry = ago(-10 * day) }},
		{"tls", NotApplicable, "No certificate", func(f *Facts) { f.Certificates = 0 }},
		{"secrets", Pass, "Every secret", nil},
		{"secrets", Fail, "1 secret is due", func(f *Facts) { f.Secrets.Overdue = 1 }},
		{"secrets", NotApplicable, "manages no secret", func(f *Facts) { f.Secrets = nil }},
	}
	seen := map[string]map[string]bool{}
	for _, x := range cases {
		f := ready()
		if x.change != nil {
			x.change(&f)
		}
		r := resultOf(t, Judge(f, s, nil, nil, nil, at), x.check)
		if r.State != x.state || !strings.Contains(r.Detail, x.detail) {
			t.Errorf("%s: %s %q, want %s with %q", x.check, r.State, r.Detail, x.state, x.detail)
		}
		if (r.State == Fail || r.State == Unknown) != (r.Fix != "" && r.Link != "") {
			t.Errorf("%s %s: fix %q link %q", x.check, r.State, r.Fix, r.Link)
		}
		if seen[x.check] == nil {
			seen[x.check] = map[string]bool{}
		}
		seen[x.check][r.State] = true
	}
	for _, b := range Built {
		if !seen[b.Key][Pass] || !seen[b.Key][Fail] {
			t.Errorf("%s has no fixture that passes and one that fails", b.Key)
		}
	}
	// A feature this installation does not serve takes its check out.
	f := ready()
	f.Off, f.Monitors = []string{"monitoring"}, 0
	if r := resultOf(t, Judge(f, s, nil, nil, nil, at), "monitoring"); r.State != NotApplicable {
		t.Errorf("a check that cannot be made is %s", r.State)
	}
}

func TestScoreAndLevels(t *testing.T) {
	s := defaultSettings()
	c := Judge(ready(), s, nil, nil, nil, at)
	if c.Score != 100 || c.Rank != 3 || c.Level.Name != "Gold" || c.Next != nil || c.Missing != 0 {
		t.Fatalf("%+v", c)
	}
	// A required check keeps a level away whatever the score.
	f := ready()
	f.Data[0].LastTested = nil
	c = Judge(f, s, nil, nil, nil, at)
	if c.Score < 90 || c.Level.Name != "Silver" || c.Next.Name != "Gold" || strings.Join(c.Next.Checks, ",") != "restore-test" {
		t.Fatalf("%d %+v %+v", c.Score, c.Level, c.Next)
	}
	// Without an owner there is no level, not even a higher one.
	f = ready()
	f.OwnerID = ""
	if c = Judge(f, s, nil, nil, nil, at); c.Level != nil || c.Rank != 0 || c.Next.Name != "Bronze" {
		t.Fatalf("%+v", c)
	}
	// Weights: only two checks, 3 to 1. What is unknown is not met, what
	// does not apply is left out.
	for _, b := range Built {
		s.Weights[b.Key] = 0
	}
	s.Weights["owner"], s.Weights["slo"], s.Weights["secrets"] = 3, 1, 50
	f = ready()
	f.SLOs, f.Secrets = 0, nil
	if c = Judge(f, s, nil, nil, nil, at); c.Score != 75 || len(c.Checks) != 3 {
		t.Fatalf("%d %+v", c.Score, c.Checks)
	}
	// Nothing to check is no score and no level.
	s.Weights["owner"], s.Weights["slo"], s.Weights["secrets"] = 0, 0, 0
	if c = Judge(f, s, nil, nil, nil, at); c.Score != 0 || c.Level != nil {
		t.Fatalf("%+v", c)
	}
}

func TestExemptionExpires(t *testing.T) {
	s := defaultSettings()
	f := ready()
	f.Data[0].LastTested = nil
	e := Exemption{ID: "e", Check: "restore-test", Reason: "New service", ExpiresAt: at.Add(day)}
	ex := map[string]Exemption{"restore-test": e}
	c := Judge(f, s, ex, nil, nil, at)
	r := resultOf(t, c, "restore-test")
	if r.State != Exempt || c.Score != 100 || c.Level.Name != "Gold" || c.Exempt != 1 || r.Exemption == nil {
		t.Fatalf("%+v %+v", c, r)
	}
	for name, now := range map[string]time.Time{"the moment it expires": e.ExpiresAt, "later": at.Add(36 * time.Hour)} {
		c = Judge(f, s, ex, nil, nil, now)
		if r = resultOf(t, c, "restore-test"); r.State != Fail || c.Level.Name != "Silver" || r.Exemption == nil {
			t.Errorf("%s: %+v", name, r)
		}
	}
	e.EndedAt = ago(time.Minute)
	if r = resultOf(t, Judge(f, s, map[string]Exemption{"restore-test": e}, nil, nil, at), "restore-test"); r.State != Fail {
		t.Errorf("an ended exemption still applies: %+v", r)
	}
	// An exemption does not hide that a check is met.
	if r = resultOf(t, Judge(ready(), s, ex, nil, nil, at), "restore-test"); r.State != Pass || r.Exemption != nil {
		t.Errorf("%+v", r)
	}
}

func TestRules(t *testing.T) {
	s := defaultSettings()
	f := ready()
	f.Data[0].LastTested = nil // Silver
	rules := []Rule{
		{ID: "a", Name: "Tier 1 is Gold", Tiers: []int{1}, LevelID: "level-3", Enabled: true, Block: true},
		{ID: "b", Name: "Tier 1 is Silver", Tiers: []int{1}, LevelID: "level-2", Enabled: true},
		{ID: "c", Name: "Off", Tiers: []int{1}, LevelID: "level-3"},
		{ID: "d", Name: "Tier 2 is Gold", Tiers: []int{2}, LevelID: "level-3", Enabled: true},
	}
	c := Judge(f, s, nil, nil, rules, at)
	if len(c.Shortfalls) != 1 || c.Shortfalls[0].RuleID != "a" || !c.Shortfalls[0].Blocks || c.Shortfalls[0].Level != "Gold" {
		t.Fatalf("%+v", c.Shortfalls)
	}
	// A service without a tier answers to no rule.
	f.Tier = 0
	if c = Judge(f, s, nil, nil, rules, at); len(c.Shortfalls) != 0 {
		t.Fatalf("%+v", c.Shortfalls)
	}
}

func TestInventoryQuery(t *testing.T) {
	part := func(kind, image string, ports ...string) Asset {
		return Asset{Kind: kind, Values: map[string][]string{"kind": {kind}, "facts.image": {image}, "facts.ports": ports, "facts.cpus": {"4"}}}
	}
	service := Asset{Kind: "service", Values: map[string][]string{"name": {"Checkout"}, "tags": {"pci", "eu"}, "tier": {"1"}}}
	parts := []Asset{part("container", "registry.example.com/shop:1.2"), part("container", "nginx:latest", "443->443/tcp"), part("volume", "")}
	q := func(of, kind, need string, conditions ...Condition) Query {
		return Query{Of: of, PartKind: kind, Need: need, Conditions: conditions}
	}
	for name, x := range map[string]struct {
		q    Query
		want string
	}{
		"tag":              {q("service", "", "", Condition{Field: "tags", Op: "is", Value: "PCI"}), Pass},
		"no tag":           {q("service", "", "", Condition{Field: "tags", Op: "is-not", Value: "pci"}), Fail},
		"set":              {q("service", "", "", Condition{Field: "description", Op: "set"}), Fail},
		"not set":          {q("service", "", "", Condition{Field: "description", Op: "not-set"}), Pass},
		"both":             {q("service", "", "", Condition{Field: "tier", Op: "at-most", Value: "2"}, Condition{Field: "name", Op: "contains", Value: "check"}), Pass},
		"none latest":      {q("parts", "container", "none", Condition{Field: "facts.image", Op: "matches", Value: ":latest$"}), Fail},
		"every registry":   {q("parts", "container", "every", Condition{Field: "facts.image", Op: "contains", Value: "registry.example.com/"}), Fail},
		"any port":         {q("parts", "container", "any", Condition{Field: "facts.ports", Op: "contains", Value: "443->"}), Pass},
		"every has cpus":   {q("parts", "container", "every", Condition{Field: "facts.cpus", Op: "at-least", Value: "2"}), Pass},
		"no such part":     {q("parts", "database", "every", Condition{Field: "name", Op: "set"}), NotApplicable},
		"not contains all": {q("parts", "", "every", Condition{Field: "facts.image", Op: "not-contains", Value: "alpine"}), Pass},
	} {
		if err := x.q.valid(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if a := x.q.Ask(service, parts); a.State != x.want {
			t.Errorf("%s: %+v", name, a)
		}
	}
	// The answer counts parts and never names one.
	a := q("parts", "container", "none", Condition{Field: "facts.image", Op: "contains", Value: "nginx"})
	if got := a.Ask(service, parts); got.Detail != "1 of 2 parts meets the conditions" {
		t.Error(got.Detail)
	}
}

// TestQueryIsBounded is the sandbox of inventory checks: they take known
// fields, comparisons and values of a bounded size, and nothing to run.
func TestQueryIsBounded(t *testing.T) {
	ok := func() Query {
		return Query{Of: "parts", Need: "every", Conditions: []Condition{{Field: "name", Op: "is", Value: "x"}}}
	}
	for name, change := range map[string]func(*Query){
		"target":          func(q *Query) { q.Of = "database" },
		"need":            func(q *Query) { q.Need = "" },
		"kind":            func(q *Query) { q.PartKind = "x'; DROP TABLE users" },
		"another service": func(q *Query) { q.PartKind = "service" },
		"no conditions":   func(q *Query) { q.Conditions = nil },
		"too many":        func(q *Query) { q.Conditions = make([]Condition, 11) },
		"field":           func(q *Query) { q.Conditions[0].Field = "password" },
		"fact path":       func(q *Query) { q.Conditions[0].Field = "facts.a.b" },
		"comparison":      func(q *Query) { q.Conditions[0].Op = "eval" },
		"empty value":     func(q *Query) { q.Conditions[0].Value = "" },
		"long value":      func(q *Query) { q.Conditions[0].Value = strings.Repeat("x", 201) },
		"pattern":         func(q *Query) { q.Conditions[0].Op, q.Conditions[0].Value = "matches", "(" },
		"number":          func(q *Query) { q.Conditions[0].Op, q.Conditions[0].Value = "at-least", "many" },
	} {
		q := ok()
		change(&q)
		if q.valid() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A pattern that would hang a backtracking engine answers at once.
	q := Query{Of: "service", Conditions: []Condition{{Field: "name", Op: "matches", Value: "^(a+)+$"}}}
	if err := q.valid(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	q.Ask(Asset{Values: map[string][]string{"name": {strings.Repeat("a", 1000) + "!"}}}, nil)
	if time.Since(start) > 2*time.Second {
		t.Error("the pattern took too long")
	}
	for link, good := range map[string]bool{"": true, "#Backups": true, "https://docs.example.com/x": true, "javascript:alert(1)": false, "http://example.com": false,
		"https://user:pw@example.com": false, "https://example.com/\"><b>": false, "//example.com": false} {
		if _, err := safeLink(link); (err == nil) != good {
			t.Errorf("link %q: %v", link, err)
		}
	}
}

func TestFlowAnswers(t *testing.T) {
	services := []Service{{Facts: Facts{ID: "a"}}, {Facts: Facts{ID: "b"}}, {Facts: Facts{ID: "c"}}, {Facts: Facts{ID: "d"}}}
	got, err := flowAnswers(json.RawMessage(`{"results":{"a":true,"b":{"pass":false,"detail":"No\n  change  record `+strings.Repeat("x", 400)+`"},"c":{"pass":"yes"},"other":true}}`), services)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["a"].State != Pass || got["b"].State != Fail || !strings.HasPrefix(got["b"].Detail, "No change record xx") || len([]rune(got["b"].Detail)) > 201 {
		t.Fatalf("%+v", got)
	}
	if got, err = flowAnswers(json.RawMessage(`{"d":{"pass":true}}`), services); err != nil || got["d"].State != Pass {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range []string{`true`, `"x"`, `null1`, `{"results":[1]}`} {
		if _, err := flowAnswers(json.RawMessage(bad), services); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	// A service without an answer reads as unknown, never as met.
	c := Check{ID: "x", Name: "Change record", Weight: 10, Enabled: true, answers: got}
	f := ready()
	if r := resultOf(t, Judge(f, defaultSettings(), nil, []Check{c}, nil, at), "custom:x"); r.State != Unknown || r.Group != "Custom" {
		t.Fatalf("%+v", r)
	}
}

func TestSettingsValid(t *testing.T) {
	s := defaultSettings()
	if err := s.valid(nil); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Settings){
		"no levels":       func(s *Settings) { s.Levels = nil },
		"same name":       func(s *Settings) { s.Levels[1].Name = "bronze" },
		"no name":         func(s *Settings) { s.Levels[1].Name = " " },
		"order":           func(s *Settings) { s.Levels[1].Score = 95 },
		"unknown check":   func(s *Settings) { s.Levels[0].Required = []string{"custom:gone"} },
		"weight":          func(s *Settings) { s.Weights["owner"] = 101 },
		"unknown weight":  func(s *Settings) { s.Weights["x"] = 1 },
		"backup hours":    func(s *Settings) { s.BackupHours = 0 },
		"interval":        func(s *Settings) { s.IntervalMinutes = 1 },
		"history":         func(s *Settings) { s.HistoryDays = 1 },
		"level ID":        func(s *Settings) { s.Levels[0].ID = "A b" },
		"score above 100": func(s *Settings) { s.Levels[2].Score = 101 },
	} {
		s := defaultSettings()
		change(&s)
		if s.valid(nil) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestFleet(t *testing.T) {
	st := &state{settings: defaultSettings(), before: map[string]past{
		"s1": {Score: 100, Rank: 3, Level: "Gold", Failing: []string{}},
		"s2": {Score: 10, Rank: 0, Failing: []string{"owner"}},
	}, at: map[string]time.Time{"s1": at}}
	a, b := ready(), ready()
	a.OwnerName, a.Critical, a.SLOs = "Payments", 2, 0
	b.ID, b.Name, b.OwnerID, b.Tier = "s2", "=Blog", "", 0
	st.facts = []Facts{a, b}
	v := Viewer{Source: func(k string) bool { return k != "vulnerabilities" }}
	cards := []Card{}
	for _, c := range st.cards(at) {
		cards = append(cards, v.hide(c))
	}
	o := fleet(st, v, cards)
	if o.Services != 2 || len(o.Heatmap) != 2 || o.Heatmap[0].OwnerName != "Payments" || o.Heatmap[1].OwnerID != "" || len(o.Levels) != 4 {
		t.Fatalf("%+v", o)
	}
	if len(o.Slipped) != 1 || o.Slipped[0].FromName != "Gold" || strings.Join(o.Slipped[0].Lost, ",") != "Service level" {
		t.Fatalf("%+v", o.Slipped)
	}
	// What the reader may not see is not among the gaps, but it counts.
	for _, g := range o.Gaps {
		if g.Check == "vulnerabilities" {
			t.Error("a hidden check is among the gaps")
		}
	}
	if r := resultOf(t, cards[0], "vulnerabilities"); r.State != Hidden || strings.Contains(r.Detail, "2") || cards[0].Score > 85 {
		t.Fatalf("%+v %d", r, cards[0].Score)
	}
	if csvSafe("=Blog") != "'=Blog" || csvSafe("Blog") != "Blog" {
		t.Error("csv")
	}
}

// TestPartsNeedEveryServer: the right to manage readiness is no way to ask
// about parts on Servers its holder may not see, by a preview or a check.
func TestPartsNeedEveryServer(t *testing.T) {
	everything := false
	m := &Module{now: func() time.Time { return at },
		HasRight: func(context.Context, string, string) bool { return true },
		Gather: func(context.Context) (Collected, error) {
			part := Asset{Kind: "container", Values: map[string][]string{"facts.image": {"secret-image"}}}
			return Collected{Services: []Service{{Facts: ready(), Parts: []Asset{part}}, {Facts: Facts{ID: "s2", Name: "Unseen"}}}}, nil
		},
		Viewer: func(context.Context, platform.User) Viewer {
			return Viewer{Service: func(id string) bool { return id == "s1" }, Everything: everything}
		}}
	mux := http.NewServeMux()
	m.Register(mux)
	call := func(path, of string) (int, string) {
		body := `{"name":"x","kind":"inventory","weight":1,"query":{"of":"` + of + `","need":"any","conditions":[{"field":"facts.image","op":"matches","value":"^s"}]}}`
		if strings.HasSuffix(path, "preview") {
			body = `{"query":{"of":"` + of + `","need":"any","conditions":[{"field":"facts.image","op":"matches","value":"^s"}]}}`
		}
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u1", Username: "bob", Role: "viewer"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, path := range []string{"/api/readiness/checks/preview", "/api/readiness/checks"} {
		if code, body := call(path, "parts"); code != 403 || !strings.Contains(body, "every Server") {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
	if code, body := call("/api/readiness/checks/preview", "service"); code != 200 || !strings.Contains(body, "Checkout") || strings.Contains(body, "Unseen") {
		t.Errorf("a question about the service: %d %s", code, body)
	}
	everything = true
	if code, body := call("/api/readiness/checks/preview", "parts"); code != 200 || !strings.Contains(body, `"pass"`) {
		t.Errorf("someone who sees every Server: %d %s", code, body)
	}
}
