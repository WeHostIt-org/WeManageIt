package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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
}
