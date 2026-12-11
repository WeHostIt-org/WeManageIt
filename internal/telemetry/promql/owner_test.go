package promql

import (
	"context"
	"testing"

	"wemanageit/internal/telemetry/model"
)

// TestOwnerScope: inside a tenant the owner matcher is added to every
// selector, the viewer's own matchers on the owner label cannot widen it,
// series of other tenants and of the platform stay out of reach, and an
// expression that was not restricted is not proven.
func TestOwnerScope(t *testing.T) {
	m := memory{
		series(`up{wmi_environment="e1",wmi_owner="7"}`, 0, 15000, ones(41)...),
		series(`up{wmi_environment="e1",wmi_owner="8"}`, 0, 15000, ones(41)...),
		series(`up{wmi_environment="e1"}`, 0, 15000, ones(41)...),
		series(`up{wmi_environment="e2",wmi_owner="7"}`, 0, 15000, ones(41)...),
	}
	scope := Scope{Environments: []string{"e1"}, Owner: "7"}
	for _, q := range []string{
		`up`,
		`up{wmi_owner=~".*"}`,
		`up{wmi_owner!="7"}`,
		`up{wmi_owner=""}`,
		`sum by (wmi_owner) (up)`,
		`up or on() vector(1) * up{wmi_owner="8"}`,
		`max_over_time(up{wmi_owner=~"7|8"}[1m:15s])`,
		`count(up) without (wmi_owner)`,
	} {
		e, err := Parse(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if err := Proven(e, scope); err == nil && len(Selectors(e)) > 0 {
			t.Errorf("%s: proven before it was restricted", q)
		}
		if err := Restrict(e, scope); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if err := Proven(e, scope); err != nil {
			t.Fatalf("%s: not proven after Restrict: %v", q, err)
		}
		res, err := (&Engine{}).Instant(context.Background(), m, e, 300000)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		for _, s := range res.Series {
			if o := s.Labels.Get(model.Owner); o != "" && o != "7" {
				t.Errorf("%s leaked %s", q, s.Labels)
			}
			if env := s.Labels.Get(model.Environment); env != "" && env != "e1" {
				t.Errorf("%s leaked %s", q, s.Labels)
			}
		}
		if q == `up` && len(res.Series) != 1 {
			t.Errorf("up: %d series, want only tenant 7's on e1", len(res.Series))
		}
	}
	// A value that only looks like the owner matcher does not prove it.
	e, _ := Parse(`up{wmi_owner=~"7"}`)
	if Proven(e, scope) == nil {
		t.Error("a regexp owner matcher was taken as proof")
	}
	for _, q := range []string{
		`label_replace(up, "wmi_owner", "7", "", "")`,
		`label_join(up, "wmi_owner", ",", "job")`,
		`count_values("wmi_owner", up)`,
	} {
		e, _ := Parse(q)
		if err := Restrict(e, scope); err == nil {
			t.Errorf("%s: writing the owner label was allowed", q)
		}
	}
}
