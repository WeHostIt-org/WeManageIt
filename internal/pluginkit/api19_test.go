package pluginkit

import (
	"slices"
	"strings"
	"testing"
)

func rotatorManifest() Manifest {
	m := siteRouteManifest()
	m.API = 19
	for name, mode := range map[string]string{"tokenCheck": "read", "tokenCreate": "write", "tokenRevoke": "write"} {
		m.Handlers[name] = Handler{File: "h.ts", Export: name, Mode: mode}
	}
	m.Egress = append(slices.Clone(m.Egress), "api.example.com")
	m.Contributes.SecretRotators = []SecretRotator{{ID: "api-token", Label: "Example API Token", Hosts: []string{"api.example.com"}, Check: "tokenCheck", Create: "tokenCreate", Revoke: "tokenRevoke",
		Settings: []SecretRotatorSetting{{Name: "url", Label: "Address", Required: true, Egress: true}, {Name: "days", Label: "Days"}}}}
	return m
}

// TestSecretRotators: contributes.secretRotators is checked, its handlers
// are Core's only, and installing one asks for consent.
func TestSecretRotators(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := rotatorManifest()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	for want, change := range map[string]func(r *SecretRotator, m *Manifest){
		"needs api 19":           func(_ *SecretRotator, m *Manifest) { m.API = 17 },
		"ids are unique":         func(r *SecretRotator, _ *Manifest) { r.ID = "Token" },
		"label is required":      func(r *SecretRotator, _ *Manifest) { r.Label = "" },
		"\"api-token\" check":    func(r *SecretRotator, _ *Manifest) { r.Check = "tokenCreate" },
		"\"api-token\" revoke":   func(r *SecretRotator, _ *Manifest) { r.Revoke = "" },
		"different handlers":     func(r *SecretRotator, _ *Manifest) { r.Revoke = "tokenCreate" },
		"egress lists too":       func(r *SecretRotator, _ *Manifest) { r.Hosts = []string{"other.example.com"} },
		"setting is required":    func(r *SecretRotator, _ *Manifest) { r.Settings[0].Required = false },
		"name the provider's ho": func(r *SecretRotator, _ *Manifest) { r.Hosts, r.Settings = nil, r.Settings[1:] },
	} {
		m := rotatorManifest()
		change(&m.Contributes.SecretRotators[0], &m)
		if p := strings.Join(m.Problems(files), "; "); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
	for _, h := range []string{"tokenCheck", "tokenCreate", "tokenRevoke"} {
		if good.CoreContribution(h) != "secretRotator" || !good.ContributionHandlers()[h] {
			t.Errorf("%s is not Core's only", h)
		}
	}
	if !slices.Contains(good.Grants(), "secret-rotator:api-token") {
		t.Fatalf("grants %v", good.Grants())
	}
}
