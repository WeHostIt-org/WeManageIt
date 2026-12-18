package pluginkit

import (
	"strings"
	"testing"
)

// A cutover contribution (API 12) names a read handler that lists the
// records and write handlers that change them.
func TestCutoverContributionProblems(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	mk := func() Manifest {
		m := api12Manifest()
		m.Handlers["records"] = Handler{File: "h.ts", Export: "records", Mode: "read"}
		m.Handlers["apply"] = Handler{File: "h.ts", Export: "apply", Mode: "write"}
		m.Handlers["page"] = Handler{File: "h.ts", Export: "page", Mode: "write"}
		m.Contributes = &Contributes{Cutover: &Cutover{Label: "DNS records", Records: "records", Apply: "apply", Maintenance: "page"}}
		return m
	}
	good := mk()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	for want, change := range map[string]func(m *Manifest){
		"contributes.cutover needs api 12": func(m *Manifest) { m.API = 11; m.Consoles = nil },
		"label is required":                func(m *Manifest) { m.Contributes.Cutover.Label = "" },
		"contributes.cutover records":      func(m *Manifest) { m.Contributes.Cutover.Records = "apply" },
		"contributes.cutover apply":        func(m *Manifest) { m.Contributes.Cutover.Apply = "records" },
		"contributes.cutover maintenance":  func(m *Manifest) { m.Contributes.Cutover.Maintenance = "nope" },
	} {
		m := mk()
		change(&m)
		if p := m.Problems(files); !strings.Contains(strings.Join(p, "\n"), want) {
			t.Errorf("%s: got %v", want, p)
		}
	}
}
