package proxmox

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCleanExpose: nothing is public by default and a request is checked
// before any plugin sees it.
func TestCleanExpose(t *testing.T) {
	ok := ExposeInput{Mode: "private", Plugin: "example.proxy", Hostname: "App.Example.com", Port: 8080, AuthProvider: "sso", Groups: []string{"ops", "ops", " dev "}}
	if msg := cleanExpose(&ok); msg != "" || ok.Hostname != "app.example.com" || ok.Proto != "tcp" || len(ok.Groups) != 2 {
		t.Fatalf("%q %+v", msg, ok)
	}
	internal := ExposeInput{Mode: "internal", Plugin: "x", Hostname: "a.example.com", Port: 1}
	if msg := cleanExpose(&internal); msg != "" || internal.Plugin != "" || internal.Port != 0 {
		t.Fatalf("internal keeps nothing to publish: %q %+v", msg, internal)
	}
	for want, in := range map[string]ExposeInput{
		"Choose internal, public or private": {Mode: "open"},
		"give a reason":                      {Mode: "public", Plugin: "p", Hostname: "a.example.com", Port: 80},
		"as a DNS name":                      {Mode: "private", Plugin: "p", Hostname: "not a host", Port: 80, AuthProvider: "sso"},
		"The port is 1 to 65535":             {Mode: "private", Plugin: "p", Hostname: "a.example.com", Port: 70000, AuthProvider: "sso"},
		"authentication the proxy":           {Mode: "private", Plugin: "p", Hostname: "a.example.com", Port: 80},
		"Choose the proxy":                   {Mode: "private", Hostname: "a.example.com", Port: 80, AuthProvider: "sso"},
		"roles or groups the proxy offers":   {Mode: "private", Plugin: "p", Hostname: "a.example.com", Port: 80, AuthProvider: "sso", Groups: []string{"a b"}},
	} {
		in := in
		if msg := cleanExpose(&in); !strings.Contains(msg, want) {
			t.Errorf("want %q, got %q", want, msg)
		}
	}
	pub := ExposeInput{Mode: "public", Plugin: "p", Hostname: "a.example.com", Port: 443, Note: "Public website", AuthProvider: "sso", Groups: []string{"x"}}
	if msg := cleanExpose(&pub); msg != "" || pub.AuthProvider != "" || len(pub.Groups) != 0 {
		t.Fatalf("public drops auth: %q %+v", msg, pub)
	}
}

// TestPluginAnswersBounded: what a proxy plugin answers is checked and
// bounded before it is kept or shown.
func TestPluginAnswersBounded(t *testing.T) {
	long := strings.Repeat("x", 5000)
	raw, _ := json.Marshal(map[string]any{"resourceId": long, "detail": long, "tunnel": map[string]any{"state": "<script>", "note": long}})
	p := parsePublished(raw)
	if len(p.ResourceID) > 130 || len(p.Detail) > 510 || len(p.TunnelNote) > 510 || p.Tunnel != "unknown" {
		t.Fatalf("%d %d %d %q", len(p.ResourceID), len(p.Detail), len(p.TunnelNote), p.Tunnel)
	}
	if parsePublished(json.RawMessage(`{"tunnel":{"state":"picked-up"}}`)).Tunnel != "picked-up" {
		t.Fatal("a known state is kept")
	}
	o := parseOptions(json.RawMessage(`{"authProviders":[{"id":"sso","label":"SSO"},{"id":"bad id"}],"groups":[{"id":"ops"}],"note":"` + long + `"}`))
	if len(o.AuthProviders) != 1 || o.Groups[0].Label != "ops" || len(o.Note) > 510 || o.TargetModes == nil {
		t.Fatalf("%+v", o)
	}
}
