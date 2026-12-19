package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// TestApprovalsNeedAPerson covers the approvals hardening: an
// administrator's API key cannot approve what needs a person; a role raised
// for one request answers with the person's own role; self-approval goes
// by account, so renaming does not get round it; and a resume link no
// longer answers a kind that says who may answer it (a freeze change).
func TestApprovalsNeedAPerson(t *testing.T) {
	f := newSec16(t)
	for _, name := range []string{"dana", "vic"} {
		f.person(name)
	}
	f.join(f.wsA, "dana", "developer")
	f.join(f.wsA, "vic", "viewer")
	ap := f.app.Flows.Approvals
	user := func(name string) platform.User {
		var u platform.User
		f.db.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username=$1`, name).Scan(&u.ID, &u.Username, &u.Role)
		return u
	}
	open := func(q approvals.Request) approvals.Approval {
		t.Helper()
		q.WorkspaceID, q.RunID, q.Timeout = f.wsA, platform.ID(), time.Hour
		if q.Key == "" {
			q.Key = "gate"
		}
		a, err := ap.Open(f.ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	// An administrator's API key is not a person.
	var key struct{ Key string }
	json.Unmarshal(f.call("root", "POST", "/api/me/api-keys", map[string]any{"name": "ci", "role": "admin", "days": 1}, 201), &key)
	gate := open(approvals.Request{Kind: "flow", Title: "Deploy", RequireAuth: true, StartedBy: user("dana")})
	if status, data := f.send(key.Key, "POST", "/api/approvals/"+gate.ID+"/approve", map[string]any{}); status != 403 || !strings.Contains(string(data), "API keys") {
		t.Fatalf("an administrator's API key approved: %d %s", status, data)
	}
	var seen approvals.Approval
	json.Unmarshal(f.call(key.Key, "GET", "/api/approvals/"+gate.ID, nil, 200), &seen)
	if seen.CanRespond {
		t.Error("an API key was told it may answer")
	}
	// Rejecting needs a person too (WMI-3040), for every kind, but no
	// recent sign-in.
	if status, data := f.send(key.Key, "POST", "/api/approvals/"+gate.ID+"/reject", map[string]any{"message": "no"}); status != 403 || !strings.Contains(string(data), "API keys") {
		t.Fatalf("an administrator's API key rejected: %d %s", status, data)
	}
	change0 := open(approvals.Request{Kind: "change", Key: "request", Title: "Change During Freeze", Roles: []string{"admin"}, StartedBy: user("vic")})
	if status, data := f.send(key.Key, "POST", "/api/approvals/"+change0.ID+"/reject", map[string]any{}); status != 403 {
		t.Fatalf("an API key rejected a change approval: %d %s", status, data)
	}
	f.call("root", "POST", "/api/approvals/"+change0.ID+"/reject", map[string]any{"message": "not now"}, 200)
	f.call("root", "POST", "/api/approvals/"+gate.ID+"/approve", map[string]any{}, 200)
	// An open workflow or Flow approval stays open to keys: its link would
	// answer it anyway.
	openGate := open(approvals.Request{Kind: "flow", Title: "Open"})
	f.call(key.Key, "POST", "/api/approvals/"+openGate.ID+"/approve", map[string]any{}, 200)
	openReject := open(approvals.Request{Kind: "flow", Key: "open-reject", Title: "Open"})
	f.call(key.Key, "POST", "/api/approvals/"+openReject.ID+"/reject", map[string]any{}, 200)

	// A role raised for one request does not answer for the person. (No
	// route raises approving today; Core's in-process calls carry raises.)
	admins := open(approvals.Request{Kind: "flow", Title: "Admins only", RequireAuth: true, Roles: []string{"admin"}, StartedBy: user("dana")})
	mux := http.NewServeMux()
	ap.Register(mux, http.NewServeMux())
	vic := user("vic")
	raised := vic
	raised.Role = "admin"
	ctx := platform.WithDelegation(platform.WithUser(f.ctx, raised), platform.Delegation{Grant: "right:test", Role: vic.Role})
	req := httptest.NewRequestWithContext(ctx, "POST", "http://wmi.example/api/approvals/"+admins.ID+"/approve", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "Only admin") {
		t.Fatalf("a viewer raised to administrator approved: %d %s", rec.Code, rec.Body)
	}

	// Self-approval is by account: dana renamed is still dana, and someone
	// new under her old name is not.
	mine := open(approvals.Request{Kind: "flow", Title: "Not mine", RequireAuth: true, DisallowSelf: true, StartedBy: user("dana")})
	if _, err := f.db.Exec(f.ctx, `UPDATE users SET username='dana-renamed' WHERE username='dana'`); err != nil {
		t.Fatal(err)
	}
	if status, data := f.send("dana", "POST", "/api/approvals/"+mine.ID+"/approve", map[string]any{}); status != 403 || !strings.Contains(string(data), "someone else") {
		t.Fatalf("dana approved her own run after a rename: %d %s", status, data)
	}
	f.person("dana")
	f.join(f.wsA, "dana", "developer")
	f.call("dana", "POST", "/api/approvals/"+mine.ID+"/approve", map[string]any{}, 200)

	// A freeze change names its approvers: no link answers it, and none is
	// handed out, even without sign-in, groups or self-approval rules.
	change := open(approvals.Request{Kind: "change", Key: "request", Title: "Change During Freeze", Roles: []string{"admin"}, StartedBy: user("vic")})
	json.Unmarshal(f.call("vic", "GET", "/api/approvals/"+change.ID, nil, 200), &seen)
	if seen.URLs != nil {
		t.Error("a viewer was handed the resume link of a change approval")
	}
	links, err := ap.URLs(f.ctx, change.Kind, change.RunID, change.Key)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(f.srv.URL+links.Resume[strings.Index(links.Resume, "/hooks/"):], "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("a resume link approved a change approval: %d", res.StatusCode)
	}
	if a, _ := ap.ByID(f.ctx, change.ID); a.State != "waiting" {
		t.Fatalf("the change approval is %s", a.State)
	}
}
