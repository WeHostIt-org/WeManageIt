package pluginkit

import (
	"slices"
	"strings"
	"testing"
)

// TestWorkCustomer (WMI-1873): contributes.workCustomer is checked, only
// Work runs its handler, and installing it asks for consent.
func TestWorkCustomer(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	make := func() Manifest {
		m := signOnManifest()
		m.Handlers["customer"] = Handler{File: "h.ts", Export: "customer", Mode: "read"}
		m.Contributes.WorkCustomer = &WorkCustomer{Label: "Billing", Source: "customer"}
		return m
	}
	good := make()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	for want, change := range map[string]func(m *Manifest){
		"workCustomer needs api 24": func(m *Manifest) { m.API = 23 },
		"label is required":         func(m *Manifest) { m.Contributes.WorkCustomer.Label = "" },
		"contributes.workCustomer":  func(m *Manifest) { m.Contributes.WorkCustomer.Source = "signOnApply" },
	} {
		m := make()
		change(&m)
		if p := strings.Join(m.Problems(files), "; "); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
	if !good.ContributionHandlers()["customer"] || !slices.Contains(good.Grants(), "work-customer") {
		t.Fatalf("handlers or grants: %v", good.Grants())
	}
	good.API = 23
	if good.WorkCustomer() != nil || slices.Contains(good.Grants(), "work-customer") {
		t.Fatal("api 23 has no customer context")
	}
}
