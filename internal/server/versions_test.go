package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"wemanageit/internal/modules/versions"
	"wemanageit/internal/version"
)

// TestVersions shows Core's and each agent's version, and a newer release
// from the release feed, without sending anything about the installation.
func TestVersions(t *testing.T) {
	defer func(v string) { version.Version = v }(version.Version)
	version.Version = "1.3.0"
	f := newBackupFixture(t)
	f.app.Versions.Current = "1.4.0"
	requests := 0
	feed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("the feed was sent %q %v", r.URL.RawQuery, r.Header)
		}
		w.Write([]byte(`{"tag_name":"v1.5.0","released_at":"2026-10-01T12:00:00Z","_links":{"self":"https://git.example.org/releases/v1.5.0"}}`))
	}))
	defer feed.Close()
	f.app.Versions.Client = feed.Client()
	type overview struct {
		Core, Update, Feed string
		AutoCheck          bool
		Version            int
		Latest             struct{ Version, URL, Error string }
		Agents             []struct{ Name, Version, Platform, Status string }
	}
	var o overview
	// The agent is online once it enrolls; its version comes with its first
	// signed request.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		json.Unmarshal(f.call("GET", "/api/versions", nil, 200), &o)
		if len(o.Agents) != 1 || o.Agents[0].Version != "" || !time.Now().Before(deadline) {
			break
		}
	}
	if o.Core != "1.4.0" || o.Update != "unknown" || len(o.Agents) != 1 || o.Agents[0].Version != "1.3.0" || o.Agents[0].Status != "behind" || o.Agents[0].Platform == "" {
		t.Fatalf("before a check %+v", o)
	}
	f.call("PUT", "/api/versions/settings", map[string]any{"feed": "http://insecure.example.org/latest", "autoCheck": true, "version": o.Version}, 400)
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": feed.URL + "/latest", "autoCheck": true, "version": o.Version}, 200), &o)
	json.Unmarshal(f.call("POST", "/api/versions/check", nil, 200), &o)
	if requests != 1 || o.Update != "available" || o.Latest.Version != "1.5.0" || o.Latest.URL != "https://git.example.org/releases/v1.5.0" || !o.AutoCheck {
		t.Fatalf("after a check %+v", o)
	}
	// In-app upgrades need Core in a container on :latest with the Docker
	// socket; without them the overview says why and upgrading is refused.
	f.app.Versions.Socket = "/nonexistent/docker.sock"
	var upgrade struct {
		CoreUpgrade struct {
			Eligible bool
			Reason   string
		}
		Agents []struct {
			ID      string
			Upgrade struct{ Eligible bool }
		}
	}
	json.Unmarshal(f.call("GET", "/api/versions", nil, 200), &upgrade)
	if upgrade.CoreUpgrade.Eligible || upgrade.CoreUpgrade.Reason == "" || len(upgrade.Agents) != 1 {
		t.Fatalf("core upgrade %+v", upgrade)
	}
	f.call("POST", "/api/versions/upgrade/core", map[string]any{"backup": true}, 409)
	// Agents wait for Core: 1.5.0 is published and Core runs 1.4.0.
	f.call("POST", "/api/versions/upgrade/agents", map[string]any{"ids": []string{upgrade.Agents[0].ID}}, 409)
	f.call("GET", "/api/versions/upgrades/00000000-0000-0000-0000-000000000000", nil, 404)
}

// TestVersionChecksDefaultOn checks for releases daily unless an
// administrator turned it off.
func TestVersionChecksDefaultOn(t *testing.T) {
	f := newBackupFixture(t)
	var o struct {
		AutoCheck bool
		Version   int
		Feed      string
	}
	json.Unmarshal(f.call("GET", "/api/versions", nil, 200), &o)
	if !o.AutoCheck {
		t.Fatalf("daily checks are off by default: %+v", o)
	}
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": o.Feed, "autoCheck": false, "version": o.Version}, 200), &o)
	if _, err := versions.New(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(f.call("GET", "/api/versions", nil, 200), &o)
	if o.AutoCheck {
		t.Fatal("an administrator's choice was overridden on start")
	}
}
