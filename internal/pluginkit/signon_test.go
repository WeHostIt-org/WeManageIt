package pluginkit

import (
	"slices"
	"strings"
	"testing"
)

func signOnManifest() Manifest {
	m := api14Manifest()
	m.API = 24
	m.Handlers["signOnApply"] = Handler{File: "h.ts", Export: "signOnApply", Mode: "write"}
	m.Handlers["signOnRemove"] = Handler{File: "h.ts", Export: "signOnRemove", Mode: "write"}
	m.Contributes.SignOn = &SignOn{Label: "OpenID Connect client", Apply: "signOnApply", Remove: "signOnRemove"}
	return m
}

// TestSignOn (WMI-3780): contributes.signOn is checked, its handlers
// are Core's only, need no person, and installing it asks for consent.
func TestSignOn(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := signOnManifest()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	for want, change := range map[string]func(m *Manifest){
		"signOn needs api 24": func(m *Manifest) { m.API = 23 },
		"label is required":   func(m *Manifest) { m.Contributes.SignOn.Label = " " },
		"signOn apply":        func(m *Manifest) { m.Contributes.SignOn.Apply = "nope" },
		"signOn remove":       func(m *Manifest) { m.Contributes.SignOn.Remove = "" },
		"different handlers":  func(m *Manifest) { m.Contributes.SignOn.Remove = "signOnApply" },
		"signOn apply\"":      func(m *Manifest) { m.Contributes.SignOn.Apply = "publishOptions" },
	} {
		m := signOnManifest()
		change(&m)
		p := strings.Join(m.Problems(files), "; ")
		if !strings.Contains(p, strings.TrimSuffix(want, "\"")) {
			t.Errorf("%s: %s", want, p)
		}
	}
	for _, h := range []string{"signOnApply", "signOnRemove"} {
		if good.CoreContribution(h) != "signOn" || !good.ContributionHandlers()[h] {
			t.Errorf("%s is not Core's only", h)
		}
	}
	if !slices.Contains(good.Grants(), "sign-on") {
		t.Fatalf("grants %v", good.Grants())
	}
	// A step-up or an approval on them is refused: nobody is there.
	stepped := signOnManifest()
	h := stepped.Handlers["signOnApply"]
	h.StepUp = true
	stepped.Handlers["signOnApply"] = h
	if len(stepped.Problems(files)) == 0 {
		t.Fatal("a sign-on handler that needs a recent sign-in")
	}
	old := signOnManifest()
	old.API = 23
	if old.CoreContribution("signOnApply") != "" || old.ContributionHandlers()["signOnApply"] || slices.Contains(old.Grants(), "sign-on") {
		t.Fatal("api 23 has no sign-on")
	}
}
