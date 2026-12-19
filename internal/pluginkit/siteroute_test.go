package pluginkit

import (
	"slices"
	"strings"
	"testing"
)

func siteRouteManifest() Manifest {
	m := api14Manifest()
	m.API = 17
	m.Handlers["routeApply"] = Handler{File: "h.ts", Export: "routeApply", Mode: "write"}
	m.Handlers["routeRemove"] = Handler{File: "h.ts", Export: "routeRemove", Mode: "write"}
	m.Contributes.SiteRoute = &SiteRoute{Label: "Proxy route", Apply: "routeApply", Remove: "routeRemove"}
	return m
}

// TestSiteRoute (WMI-2308): contributes.siteRoute is checked, its handlers
// are Core's only, need no person, and installing it asks for consent.
func TestSiteRoute(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := siteRouteManifest()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	for want, change := range map[string]func(m *Manifest){
		"siteRoute needs api 17": func(m *Manifest) { m.API = 16 },
		"label is required":      func(m *Manifest) { m.Contributes.SiteRoute.Label = " " },
		"siteRoute apply":        func(m *Manifest) { m.Contributes.SiteRoute.Apply = "nope" },
		"siteRoute remove":       func(m *Manifest) { m.Contributes.SiteRoute.Remove = "" },
		"different handlers":     func(m *Manifest) { m.Contributes.SiteRoute.Remove = "routeApply" },
		"siteRoute apply\"":      func(m *Manifest) { m.Contributes.SiteRoute.Apply = "publishOptions" },
	} {
		m := siteRouteManifest()
		change(&m)
		p := strings.Join(m.Problems(files), "; ")
		if !strings.Contains(p, strings.TrimSuffix(want, "\"")) {
			t.Errorf("%s: %s", want, p)
		}
	}
	for _, h := range []string{"routeApply", "routeRemove"} {
		if good.CoreContribution(h) != "siteRoute" || !good.ContributionHandlers()[h] {
			t.Errorf("%s is not Core's only", h)
		}
	}
	if !slices.Contains(good.Grants(), "site-route") {
		t.Fatalf("grants %v", good.Grants())
	}
	// A step-up or an approval on them is refused: nobody is there.
	stepped := siteRouteManifest()
	h := stepped.Handlers["routeApply"]
	h.StepUp = true
	stepped.Handlers["routeApply"] = h
	if len(stepped.Problems(files)) == 0 {
		t.Fatal("a site route handler that needs a recent sign-in")
	}
	old := siteRouteManifest()
	old.API = 16
	if old.CoreContribution("routeApply") != "" || old.ContributionHandlers()["routeApply"] || slices.Contains(old.Grants(), "site-route") {
		t.Fatal("api 16 has no site routes")
	}
}
