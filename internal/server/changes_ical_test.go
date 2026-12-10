package server

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"wemanageit/internal/modules/changes"
)

// TestChangeCalendarFeed covers the iCal feed end to end: a token shown
// once and stored hashed, the feed read without a session as the token's
// owner with their rights now, no free text in it, ETag, regenerate,
// revoke by the owner and by administrators (401 after), and the audit.
func TestChangeCalendarFeed(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB

	// A freeze on the Server, a change request touching it and an override,
	// each with text that may hold secrets.
	var stack struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "shop", "definition": "services: {}\n"}, 200), &stack)
	now := time.Now().UTC()
	freeze := map[string]any{"title": "Year end", "description": "SECRETMARKER-description", "mode": "approval", "scope": map[string]any{"servers": []string{f.env}},
		"schedule": map[string]any{"strategy": "single", "active": true, "starts": now.Add(-time.Hour), "ends": now.Add(2 * time.Hour)}}
	f.call(f.admin, "POST", "/api/changes/freezes", freeze, 201)
	var held map[string]any
	f.decode(f.call(f.admin, "POST", "/api/stacks/"+stack.ID+"/deploy", map[string]any{}, 409), &held)
	change := held["decision"].(map[string]any)["change"].(map[string]any)
	change["reason"] = "Rotate the SECRETMARKER-reason credentials now"
	f.call(f.admin, "POST", "/api/changes/requests", change, 201)

	// The token is shown once; reads give only its hint.
	var created changes.ICalTokenCreated
	f.decode(f.call(f.viewer, "POST", "/api/changes/ical-token", nil, 201), &created)
	if !strings.HasPrefix(created.Token, "wmical_") || len(created.Token) < 40 || !strings.Contains(created.URL, "/api/changes/calendar.ics?token=") {
		t.Fatalf("created %+v", created.ICalToken)
	}
	status := f.call(f.viewer, "GET", "/api/changes/ical-token", nil, 200)
	if bytes.Contains(status, []byte(created.Token)) || !bytes.Contains(status, []byte(`"active":true`)) || !bytes.Contains(status, []byte(created.Hint)) {
		t.Fatalf("status %s", status)
	}
	var stored int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM change_ical_tokens WHERE digest=$1`, []byte(created.Token)).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("token stored in the clear: %d %v", stored, err)
	}

	read := func(token, etag string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/api/changes/calendar.ics?token="+url.QueryEscape(token), nil)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		res, err := http.DefaultClient.Do(req) // no session
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}
	res, body := read(created.Token, "")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/calendar") || res.Header.Get("ETag") == "" {
		t.Fatalf("feed %d %v %s", res.StatusCode, res.Header, body)
	}
	for _, want := range []string{"Change freeze: Year end (Require Approval)", "Change request CHG-"} {
		if !strings.Contains(body, want) {
			t.Fatalf("feed lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "SECRETMARKER") || strings.Contains(body, created.Token) {
		t.Fatalf("feed shows free text or its token:\n%s", body)
	}
	if _, err := ical.NewDecoder(strings.NewReader(body)).Decode(); err != nil {
		t.Fatalf("feed does not parse: %v", err)
	}
	if res, _ = read(created.Token, res.Header.Get("ETag")); res.StatusCode != http.StatusNotModified {
		t.Fatalf("If-None-Match: %d", res.StatusCode)
	}
	var used bool
	if err := db.QueryRow(f.ctx, `SELECT last_used_at IS NOT NULL FROM change_ical_tokens WHERE id::text=$1`, created.ID).Scan(&used); err != nil || !used {
		t.Fatalf("last used not kept: %v", err)
	}
	if _, body = read(created.Token+"x", ""); !strings.Contains(body, "not valid") {
		t.Fatalf("wrong token: %s", body)
	}
	if res, _ = read(created.Token, ""); res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	if res, _ = read("", ""); res.StatusCode != 401 {
		t.Fatalf("no token: %d", res.StatusCode)
	}
	req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/api/changes/calendar.ics?kinds=secrets&token="+url.QueryEscape(created.Token), nil)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 400 {
		t.Fatalf("unknown kind: %v %v", res, err)
	}

	// Rights are read again on every request: in resource mode the viewer
	// may not read the Server, so the request touching it leaves the feed;
	// a permission brings it back.
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	if _, body = read(created.Token, ""); strings.Contains(body, "CHG-") {
		t.Fatalf("feed shows a change the owner cannot read:\n%s", body)
	}
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + f.ids["inc-viewer"], "kind": "server", "target": f.env, "level": "read"}, 200)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + f.ids["inc-viewer"], "kind": "stack", "target": stack.ID, "level": "read"}, 200)
	if _, body = read(created.Token, ""); !strings.Contains(body, "CHG-") {
		t.Fatalf("feed lacks a change the owner may read now:\n%s", body)
	}
	// Filters: only freezes.
	req, _ = http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/api/changes/calendar.ics?kinds=freezes&token="+url.QueryEscape(created.Token), nil)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatalf("filtered: %v %v", res, err)
	} else {
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if strings.Contains(string(b), "CHG-") || !strings.Contains(string(b), "Year end") {
			t.Fatalf("kinds=freezes:\n%s", b)
		}
	}

	// Regenerate: the old address stops working.
	var again changes.ICalTokenCreated
	f.decode(f.call(f.viewer, "POST", "/api/changes/ical-token", nil, 201), &again)
	if res, _ = read(created.Token, ""); res.StatusCode != 401 {
		t.Fatalf("old token after regenerate: %d", res.StatusCode)
	}
	if res, _ = read(again.Token, ""); res.StatusCode != 200 {
		t.Fatalf("new token: %d", res.StatusCode)
	}

	// Administrators list and revoke anyone's; others may not.
	f.call(f.viewer, "GET", "/api/changes/ical-tokens", nil, 403)
	f.call(f.operator, "POST", "/api/changes/ical-tokens/"+again.ID+"/revoke", nil, 403)
	var list []changes.ICalToken
	f.decode(f.call(f.admin, "GET", "/api/changes/ical-tokens", nil, 200), &list)
	if len(list) != 1 || list[0].ID != again.ID || list[0].Username != "inc-viewer" || list[0].LastUsedAt == nil {
		t.Fatalf("list %+v", list)
	}
	f.call(f.admin, "POST", "/api/changes/ical-tokens/"+again.ID+"/revoke", nil, 200)
	f.call(f.admin, "POST", "/api/changes/ical-tokens/"+again.ID+"/revoke", nil, 404)
	if res, _ = read(again.Token, ""); res.StatusCode != 401 {
		t.Fatalf("revoked token: %d", res.StatusCode)
	}

	// The owner revokes their own.
	var mine changes.ICalTokenCreated
	f.decode(f.call(f.operator, "POST", "/api/changes/ical-token", nil, 201), &mine)
	f.call(f.operator, "POST", "/api/changes/ical-token/revoke", nil, 200)
	f.call(f.operator, "POST", "/api/changes/ical-token/revoke", nil, 404)
	if res, _ = read(mine.Token, ""); res.StatusCode != 401 {
		t.Fatalf("revoked own token: %d", res.StatusCode)
	}

	// Creation, regeneration and revocation are audited, never the token.
	for _, action := range []string{"change.ical_token.create", "change.ical_token.regenerate", "change.ical_token.revoke"} {
		var n int
		if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n); err != nil || n == 0 {
			t.Errorf("no %s in the audit: %v", action, err)
		}
	}
	var leaked int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE details::text LIKE '%'||$1||'%' OR details::text LIKE '%'||$2||'%'`, created.Token[7:], again.Token[7:]).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("token in the audit: %d %v", leaked, err)
	}
}
