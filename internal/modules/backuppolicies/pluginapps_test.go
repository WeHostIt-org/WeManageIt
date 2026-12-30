package backuppolicies

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
)

// TestAppBackups gives a plugin (API 24) the containers that run its own
// apps with their volumes, and nothing of any other container.
func TestAppBackups(t *testing.T) {
	c := trim(Coverage{Servers: []ServerCoverage{{ID: "s1", Name: "web-1", Resources: []CoveredResource{
		{Kind: "host", Name: "web-1", Status: "protected"},
		{Kind: "volume", Name: "vault_data", Detail: "/var/lib/docker/volumes/vault_data/_data", Status: "protected", Policies: []string{"nightly"}},
		{Kind: "volume", Name: "db_data", Status: "unprotected"},
		{Kind: "container", Name: "vault", Detail: "vaultwarden/server:1.34.1@sha256:abc", Status: "unprotected", Reason: "Not backed up: /srv/keys", Volumes: []string{"vault_data"}},
		{Kind: "container", Name: "db", Detail: "postgres:17", Project: "vault", Volumes: []string{"db_data"}},
		{Kind: "container", Name: "mail", Detail: "ghcr.io/mailcow/postfix:1", Project: "mailcow"},
		{Kind: "container", Name: "postfix", Detail: "ghcr.io/mailcow/postfix:1"},
	}}}})
	got := appBackups(c, []pluginkit.App{{ID: "vaultwarden", Images: []string{"vaultwarden/server*"}}, {ID: "mailcow", Project: "mailcow*", Images: []string{"ghcr.io/mailcow/*"}}})
	raw, _ := json.Marshal(got)
	if len(got) != 2 || got[0].App != "vaultwarden" || got[0].Name != "vault" || got[0].Server.Name != "web-1" || got[0].Reason != "mount-not-covered" ||
		len(got[0].Volumes) != 1 || got[0].Volumes[0].Name != "vault_data" || got[0].Volumes[0].Status != "protected" || got[1].Name != "mail" {
		t.Fatal(string(raw))
	}
	for _, leak := range []string{"db", "/srv", "/var/lib", "1.34.1", "postfix:1"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%q reached the plugin: %s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), `"name":"vault"`) || !strings.Contains(string(raw), `"status":"unprotected"`) {
		t.Fatal(string(raw))
	}
}
