package incidents

import (
	"testing"

	"wemanageit/internal/modules/alerts"
)

// Observe alert rules and plugins raise alerts whose labels are details
// named label.<name>; label matchers name the label itself.
func TestLabelMatchersReadAlertLabels(t *testing.T) {
	c := Conditions{LabelMatchers: []LabelMatcher{{Label: "job", Op: "=", Value: "api"}, {Label: "severity", Op: "=~", Value: "crit.*"}}}
	if err := c.compile(); err != nil {
		t.Fatal(err)
	}
	obs := map[string]string{"label.job": "api", "label.severity": "critical", "rule_uid": "r1"}
	for _, lm := range c.LabelMatchers {
		if !lm.matches(obs) {
			t.Fatalf("%s did not match %v", lm.Label, obs)
		}
	}
	if (LabelMatcher{Label: "job", Op: "=", Value: "web"}).matches(obs) {
		t.Fatal("matched another value")
	}
	// A detail of the label's own name wins over label.<name>.
	if !(LabelMatcher{Label: "team", Op: "=", Value: "shop"}).matches(map[string]string{"team": "shop", "label.team": "other"}) {
		t.Fatal("plain detail")
	}
	if !alerts.KnownType(alerts.ObservabilityRule) {
		t.Fatal("Observe alerts would be refused by alerts.Raise")
	}
}
