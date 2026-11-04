package pluginkit

import (
	"strings"
	"testing"
)

func TestCostsContribution(t *testing.T) {
	withCosts := func(costs map[string]any) func(m map[string]any) {
		return func(m map[string]any) {
			m["contributes"].(map[string]any)["costs"] = costs
			m["handlers"].(map[string]any)["costLines"] = map[string]any{"file": "main.ts", "export": "costLines", "mode": "read"}
		}
	}
	m := parse6(t, withCosts(map[string]any{"source": "costLines"}))
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("valid costs: %v", p)
	}
	c := m.Contributes.Costs
	if c.Every().Hours() != 6 || c.History() != 13 {
		t.Fatalf("defaults: %v %d", c.Every(), c.History())
	}
	if !strings.Contains(strings.Join(m.Grants(), " "), "costs") {
		t.Fatalf("grants lack costs: %v", m.Grants())
	}
	for name, costs := range map[string]map[string]any{
		"every":    {"source": "costLines", "every": "10m"},
		"months":   {"source": "costLines", "months": 40},
		"currency": {"source": "costLines", "currency": "euro"},
		"handler":  {"source": "missing"},
	} {
		m := parse6(t, withCosts(costs))
		if p := m.Problems(map[string]bool{"main.ts": true}); len(p) == 0 {
			t.Errorf("%s: no problem reported", name)
		}
	}
	// A write handler cannot be the source.
	m = parse6(t, func(raw map[string]any) {
		withCosts(map[string]any{"source": "costLines"})(raw)
		raw["handlers"].(map[string]any)["costLines"] = map[string]any{"file": "main.ts", "export": "costLines", "mode": "write"}
	})
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) == 0 {
		t.Error("write source: no problem reported")
	}
}
