package proxmox

import (
	"encoding/json"
	"slices"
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

// TestExposeGuestIdentity: an exposure names a guest, not a number: a
// different creation time is another guest; without one, the cards' MAC
// addresses keep a reconfigured guest the same; addresses come from the
// cards when the agent gives none; no wildcard names; a status answer
// naming a resource means it may be live (review PX7 3, 6, 7 and 12).
func TestExposeGuestIdentity(t *testing.T) {
	cfg := GuestConfig{Name: "web", Created: "1700000000", Digest: "d1", Entries: []ConfigEntry{
		{Key: "net0", Value: "virtio=bc:24:11:00:00:01,bridge=vmbr0"}, {Key: "ipconfig0", Value: "ip=10.0.0.5/24,gw=10.0.0.1"},
		{Key: "net1", Value: "name=eth1,bridge=vmbr1,hwaddr=BC:24:11:00:00:02,ip=dhcp,ip6=fd00::5/64"}, {Key: "scsi0", Value: "ip=10.9.9.9"}}}
	macs, addrs := cardFacts(cfg)
	if !slices.Equal(macs, []string{"BC:24:11:00:00:01", "BC:24:11:00:00:02"}) || !slices.Equal(addrs, []string{"10.0.0.5", "fd00::5"}) {
		t.Fatalf("macs %v addresses %v", macs, addrs)
	}
	id := exposureIdentity(cfg)
	if err := sameExposedGuest(id, cfg); err != nil {
		t.Fatal(err)
	}
	other := cfg
	other.Created = "1800000000"
	if err := sameExposedGuest(id, other); err == nil {
		t.Fatal("a different guest with the same number and name passed")
	}
	// A container records no creation time: a changed digest with the same
	// cards is the same guest; new cards are not.
	ct := GuestConfig{Name: "db", Digest: "a", Entries: []ConfigEntry{{Key: "net0", Value: "name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:03,ip=10.0.0.7/24"}}}
	raw, _ := json.Marshal(exposureIdentity(ct))
	var stored map[string]any
	json.Unmarshal(raw, &stored)
	edited := ct
	edited.Digest = "b"
	if err := sameExposedGuest(stored, edited); err != nil {
		t.Fatalf("an edited container counted as another guest: %v", err)
	}
	edited.Entries = []ConfigEntry{{Key: "net0", Value: "name=eth0,bridge=vmbr0,hwaddr=BC:24:11:00:00:04"}}
	if err := sameExposedGuest(stored, edited); err == nil {
		t.Fatal("a container with other cards and digest passed")
	}
	if sameExposedGuest(nil, ct) == nil {
		t.Fatal("no recorded identity passed")
	}
	wild := ExposeInput{Mode: "public", Plugin: "example.proxy", Hostname: "*.example.com", Port: 80, Note: "Public website"}
	if msg := cleanExpose(&wild); !strings.Contains(msg, "wildcards") {
		t.Fatalf("wildcard: %q", msg)
	}
	if !parsePublished(json.RawMessage(`{"exists":true}`)).Exists || !parsePublished(json.RawMessage(`{"resourceId":"r"}`)).Exists || parsePublished(json.RawMessage(`{}`)).Exists {
		t.Fatal("status answer")
	}
	for state, live := range map[string]bool{"done": true, "unknown": true, "orphaned": true, "failed": false, "removed": false, "expired": false} {
		if (Exposure{Mode: "public", State: state}).live() != live {
			t.Errorf("%s live %v", state, !live)
		}
	}
}
