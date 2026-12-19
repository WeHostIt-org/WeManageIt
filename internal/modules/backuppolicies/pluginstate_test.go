package backuppolicies

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestPluginCoverageTrimmed checks that plugins (host backups.read, plugin
// API 17) get only kind, name, status, policies, times and a fixed reason
// code: no detail, mount points or paths, and no agent error.
func TestPluginCoverageTrimmed(t *testing.T) {
	at := time.Now()
	c := Coverage{StaleHours: 48, VerifyDays: 30, Servers: []ServerCoverage{{
		ID: "s1", Name: "web-1", Error: "Could not list its containers and volumes: dial agent 10.0.0.5: secret-token refused",
		Resources: []CoveredResource{
			{Kind: "host", Name: "web-1", Detail: "Files backed up from the server", Status: "protected", Policies: []string{"nightly"}, LastCopy: &at, LastVerified: &at},
			{Kind: "volume", Name: "db-data", Detail: "/var/lib/docker/volumes/db-data/_data", Status: "stale", Reason: "Never backed up successfully"},
			{Kind: "volume", Name: "cache", Detail: "/srv/cache", Status: "stale", Reason: "Last backed up 2026-01-01", LastCopy: &at},
			{Kind: "container", Name: "app", Detail: "registry.example/app:1", Status: "unprotected", Reason: "Not backed up: /srv/private-mount"},
			{Kind: "container", Name: "proxy", Status: "stateless", Reason: "No volumes or bind mounts to back up"},
			{Kind: "host", Name: "web-2", Status: "unverified", Reason: "No passed restore test in 30 days"},
			{Kind: "host", Name: "web-3", Status: "unprotected", Reason: "No enabled policy backs it up"},
		},
	}}}
	out := trim(c)
	raw, _ := json.Marshal(out)
	for _, leak := range []string{"/var/lib", "/srv", "registry.example", "secret-token", "10.0.0.5", "detail", "Files backed up"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("%q reached plugins: %s", leak, raw)
		}
	}
	got := []string{}
	for _, r := range out.Servers[0].Resources {
		got = append(got, r.Reason)
	}
	want := []string{"", "never-copied", "copy-stale", "mount-not-covered", "no-data", "not-restore-tested", "no-policy"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("reasons %v, want %v", got, want)
	}
	if out.Servers[0].Error != "inventory-unavailable" || out.Totals["stale"] != 2 {
		t.Fatalf("server error %q totals %v", out.Servers[0].Error, out.Totals)
	}
	for _, r := range out.Servers[0].Resources {
		if r.Policies == nil {
			t.Fatal("policies must be a list")
		}
	}
}
