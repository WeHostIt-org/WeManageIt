package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/versions"
	"wemanageit/internal/selfupgrade"
	"wemanageit/internal/version"
)

// TestVersions shows Core's and each agent's version, and a newer release
// from the release feed, without sending anything about the installation.
func TestVersions(t *testing.T) {
	// Restored in a cleanup registered before the fixture's, so it runs
	// after the fixture has stopped its agent, which reads the version.
	previous := version.Version
	t.Cleanup(func() { version.Version = previous })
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
	// Another feed starts over: what the old one said no longer applies.
	json.Unmarshal(f.call("GET", "/api/versions", nil, 200), &o)
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": "https://releases.example.org/latest", "autoCheck": true, "version": o.Version}, 200), &o)
	if o.Update != "unknown" || o.Latest.Version != "" || o.Latest.URL != "" {
		t.Fatalf("after changing the feed %+v", o)
	}
}

// TestVersionChecksDefaultOn checks for releases daily, once there is a
// feed, unless an administrator turned it off.
func TestVersionChecksDefaultOn(t *testing.T) {
	f := newBackupFixture(t)
	var o struct {
		AutoCheck bool
		Version   int
		Feed      string
	}
	// A build without a release feed of its own has nothing to check.
	json.Unmarshal(f.call("GET", "/api/versions", nil, 200), &o)
	if o.AutoCheck != (o.Feed != "") {
		t.Fatalf("daily checks without a feed, or none with one: %+v", o)
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE version_settings SET feed='https://releases.invalid/latest'`); err != nil {
		t.Fatal(err)
	}
	if _, err := versions.New(f.ctx, f.db); err != nil {
		t.Fatal(err)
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

// TestVersionCheckFailures records a feed that fails as the check's result
// and answers with the overview (a 502 is replaced by HTML at many reverse
// proxies), keeps a feed token sealed and write-only, and says why agents
// cannot be upgraded until the feed works.
func TestVersionCheckFailures(t *testing.T) {
	f := newBackupFixture(t)
	f.app.Versions.Current = "1.21.0"
	auth := ""
	feed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(404)
		w.Write([]byte(`{"message":"404 Project Not Found"}`))
	}))
	defer feed.Close()
	f.app.Versions.Client = feed.Client()
	type overview struct {
		Core, Update, Feed    string
		Development, TokenSet bool
		Version               int
		Latest                struct{ Version, Error string }
		AgentUpgrade          struct {
			Eligible bool
			Reason   string
		}
	}
	var o overview
	json.Unmarshal(f.call("GET", "/api/versions", nil, 200), &o)
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": feed.URL + "/latest", "autoCheck": true, "version": o.Version}, 200), &o)
	body := f.call("POST", "/api/versions/check", nil, 200)
	json.Unmarshal(body, &o)
	if o.Development || o.Update != "unknown" || !strings.Contains(o.Latest.Error, "HTTP 404 (404 Project Not Found)") || !strings.Contains(o.Latest.Error, "access token") {
		t.Fatalf("a private feed: %+v", o)
	}
	if o.AgentUpgrade.Eligible || !strings.Contains(o.AgentUpgrade.Reason, "release feed") {
		t.Fatalf("agents are offered an upgrade without a signed release: %+v", o.AgentUpgrade)
	}
	// The token is sealed, sent to the feed, and never returned.
	body = f.call("PUT", "/api/versions/settings", map[string]any{"feed": o.Feed, "autoCheck": true, "version": o.Version, "token": "glpat-versions-test"}, 200)
	json.Unmarshal(body, &o)
	if !o.TokenSet || strings.Contains(string(body), "glpat") {
		t.Fatalf("token: %s", body)
	}
	var stored string
	f.db.QueryRow(f.ctx, `SELECT feed_token FROM version_settings`).Scan(&stored)
	if stored == "" || strings.Contains(stored, "glpat") {
		t.Fatalf("the token is stored as %q", stored)
	}
	json.Unmarshal(f.call("POST", "/api/versions/check", nil, 200), &o)
	if auth != "Bearer glpat-versions-test" || !strings.Contains(o.Latest.Error, "Check that the access token is valid") {
		t.Fatalf("with a token: %q %+v", auth, o)
	}
	// Saving the same feed keeps it; another host forgets it.
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": o.Feed, "autoCheck": true, "version": o.Version}, 200), &o)
	if !o.TokenSet {
		t.Fatal("saving the feed again dropped the token")
	}
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": "https://releases.example.org/latest", "autoCheck": true, "version": o.Version}, 200), &o)
	if o.TokenSet {
		t.Fatal("the token was kept for another host")
	}
	f.call("PUT", "/api/versions/settings", map[string]any{"feed": o.Feed, "version": o.Version, "token": "two\nlines"}, 400)
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": o.Feed, "version": o.Version, "token": "abc"}, 200), &o)
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": o.Feed, "version": o.Version, "clearToken": true}, 200), &o)
	if o.TokenSet {
		t.Fatal("clearToken kept the token")
	}
	// No feed: the check cannot run.
	json.Unmarshal(f.call("PUT", "/api/versions/settings", map[string]any{"feed": "", "version": o.Version}, 200), &o)
	f.call("POST", "/api/versions/check", nil, 400)
}

// TestValkeyNoticeAcknowledged: an administrator puts the Compose file
// notice out of their own header for seven days; it is kept on the account,
// other administrators still see it, and nobody else may.
func TestValkeyNoticeAcknowledged(t *testing.T) {
	f := newBackupFixture(t)
	const route = "/api/versions/valkey-notice/acknowledge"
	t.Setenv(selfupgrade.ValkeyMarker, "")
	f.call("POST", route, nil, 404)
	t.Setenv(selfupgrade.ValkeyMarker, "wemanageit-valkey-1")
	now := time.Now().UTC().Truncate(time.Second)
	f.app.Versions.Now = func() time.Time { return now }
	other, viewer := f.person("second-admin", "admin"), f.person("reader", "viewer")
	until := func(c *http.Client) *time.Time {
		t.Helper()
		body := []byte(nil)
		if c == nil {
			body = f.call("GET", "/api/versions", nil, 200)
		} else {
			body = f.as(c, "GET", "/api/versions", nil, 200)
		}
		var o struct {
			ValkeyNotice *struct{ AcknowledgedUntil *time.Time }
		}
		if err := json.Unmarshal(body, &o); err != nil || o.ValkeyNotice == nil {
			t.Fatalf("no notice: %v", err)
		}
		return o.ValkeyNotice.AcknowledgedUntil
	}
	if at := until(nil); at != nil {
		t.Fatalf("before: %v", at)
	}
	f.as(viewer, "POST", route, nil, 403)
	var out versions.ValkeyAcknowledged
	json.Unmarshal(f.call("POST", route, nil, 200), &out)
	week := now.Add(7 * 24 * time.Hour)
	if at := until(nil); !out.AcknowledgedUntil.Equal(week) || at == nil || !at.Equal(week) {
		t.Fatalf("acknowledged until %v and %v, want %v", out.AcknowledgedUntil, at, week)
	}
	if at := until(other); at != nil {
		t.Fatalf("another administrator: %v", at)
	}
	now = week.Add(-time.Minute)
	if until(nil) == nil {
		t.Fatal("back before seven days")
	}
	now = week
	if at := until(nil); at != nil {
		t.Fatalf("still away after seven days: %v", at)
	}
	// Again, for another seven days.
	f.call("POST", route, nil, 200)
	if until(nil) == nil {
		t.Fatal("a second acknowledgement did nothing")
	}
}
