package pluginkit

import (
	"slices"
	"strings"
	"testing"
)

// TestNetworkContribution (WMI-3536, WMI-3541): contributes.network is
// checked, Core alone runs its handlers, and it asks for consent.
func TestNetworkContribution(t *testing.T) {
	good := func() Manifest {
		m := siteRouteManifest()
		m.API = 22
		m.Contributes.SiteRoute = nil
		m.Contributes.Network = &Network{Label: "Example DNS", Leases: "publishOptions", Records: "publishOptions", Apply: "routeApply"}
		return m
	}
	m := good()
	if p := m.Problems(nil); len(p) != 0 {
		t.Fatal(p)
	}
	if !slices.Contains(m.Grants(), "network:leases") || !slices.Contains(m.Grants(), "network:dns") {
		t.Fatal(m.Grants())
	}
	if m.CoreContribution("routeApply") != "network" || !m.ContributionHandlers()["routeApply"] {
		t.Fatal("the apply handler can be reached without Core")
	}
	for want, change := range map[string]func(*Manifest){
		"needs api 22":               func(m *Manifest) { m.API = 21 },
		"label is required":          func(m *Manifest) { m.Contributes.Network.Label = "" },
		"records and apply go":       func(m *Manifest) { m.Contributes.Network.Apply = "" },
		"name leases, or records":    func(m *Manifest) { *m.Contributes.Network = Network{Label: "Empty"} },
		"contributes.network leases": func(m *Manifest) { m.Contributes.Network.Leases = "nope" },
		"contributes.network apply":  func(m *Manifest) { m.Contributes.Network.Apply = "publishOptions" },
	} {
		m := good()
		change(&m)
		if p := strings.Join(m.Problems(nil), "\n"); !strings.Contains(p, want) {
			t.Errorf("want %q in %q", want, p)
		}
	}
}
