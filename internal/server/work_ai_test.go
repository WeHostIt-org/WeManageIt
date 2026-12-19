package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestWorkAIHelpers covers Work's AI helpers (WK9) through the AI area:
// off until the permission engine allows them, a summary from a local
// model that may read internal comments, capability checks per helper,
// the kill switch, and duplicates that call no model.
func TestWorkAIHelpers(t *testing.T) {
	f := newIncidentFixture(t)
	fake := &fakeModel{}
	fake.srv = httptest.NewServer(http.HandlerFunc(fake.handle))
	defer fake.srv.Close()

	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "AIH", "name": "AI Helpers", "template": "software"}, 201)
	var types []struct{ ID, Name string }
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	typeID := ""
	for _, ty := range types {
		if ty.Name == "Task" {
			typeID = ty.ID
		}
	}
	var issue struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/work/issues", map[string]any{"projectId": "AIH", "typeId": typeID, "summary": "Backup job fails on the database host",
		"description": "The nightly backup stops with a timeout."}, 201), &issue)
	f.call(f.admin, "POST", "/api/work/issues/"+issue.Key+"/comments", map[string]any{"body": "Internal-note-7731 about the storage vendor", "visibility": "internal"}, 201)
	var other struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/work/issues", map[string]any{"projectId": "AIH", "typeId": typeID, "summary": "Backup job fails again after upgrade"}, 201), &other)
	helper := "/api/work/issues/" + issue.Key + "/ai"

	// Off by default: no AI rules, so no helper is offered.
	var offered struct{ Helpers []string }
	f.decode(f.call(f.admin, "GET", helper, nil, 200), &offered)
	if len(offered.Helpers) != 0 {
		t.Fatalf("offered with AI off: %v", offered.Helpers)
	}
	if resp := f.call(f.admin, "POST", helper, map[string]any{"helper": "summary"}, 403); !strings.Contains(string(resp), "not allowed here") {
		t.Fatalf("off by default: %s", resp)
	}
	f.call(f.admin, "POST", "/api/ai/permissions/preset", map[string]any{"layer": "instance", "preset": "troubleshoot", "apply": true, "reason": "Test", "version": rulesVersion(t, f)}, 200)
	var pol struct {
		Providers []struct {
			Name   string
			Policy struct{ Version int }
		}
	}
	f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	for _, p := range pol.Providers {
		if p.Name == "ai_ollama" {
			f.call(f.admin, "PUT", "/api/ai/policy/providers/ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": fake.srv.URL + "/v1",
				"defaultModel": "fake-chat", "version": p.Policy.Version}, 200)
		}
	}

	// The troubleshoot preset explains but does not propose.
	f.decode(f.call(f.admin, "GET", helper, nil, 200), &offered)
	if strings.Join(offered.Helpers, ",") != "summary,explain" {
		t.Fatalf("offered: %v", offered.Helpers)
	}
	f.decode(f.call(f.admin, "GET", "/api/work/ai/thread?project=AIH", nil, 200), &offered)
	if len(offered.Helpers) != 0 {
		t.Fatalf("thread offered without propose: %v", offered.Helpers)
	}
	// A summary from the local model, which may read internal comments.
	var ans struct {
		Text, Locality, Helper string
		InternalLeftOut        bool
	}
	f.decode(f.call(f.admin, "POST", helper, map[string]any{"helper": "summary"}, 200), &ans)
	if ans.Text != "Hello from the fake model." || ans.Locality != "local" || ans.InternalLeftOut {
		t.Fatalf("summary: %+v", ans)
	}
	if !fake.sent("Internal-note-7731") || !fake.sent("The nightly backup stops") {
		t.Fatal("the local model was not sent the ticket")
	}
	// A reply draft proposes, which the troubleshoot preset does not allow.
	if resp := f.call(f.admin, "POST", helper, map[string]any{"helper": "reply"}, 403); !strings.Contains(string(resp), "not allowed here") {
		t.Fatalf("reply needs propose: %s", resp)
	}
	f.call(f.admin, "POST", helper, map[string]any{"helper": "nope"}, 400)
	f.call(f.admin, "POST", "/api/work/issues/AIH-999/ai", map[string]any{"helper": "summary"}, 404)

	// Duplicates use Work's own search: no model call.
	calls := fake.calls()
	var dups []struct{ Key string }
	f.decode(f.call(f.admin, "GET", "/api/work/issues/"+issue.Key+"/duplicates", nil, 200), &dups)
	if len(dups) != 1 || dups[0].Key != other.Key || fake.calls() != calls {
		t.Fatalf("duplicates: %+v", dups)
	}
	// Someone who may not browse the project learns nothing.
	f.call(f.viewer, "GET", "/api/work/issues/"+issue.Key+"/duplicates", nil, 404)
	f.call(f.viewer, "POST", helper, map[string]any{"helper": "summary"}, 404)
	f.call(f.viewer, "GET", helper, nil, 404)
	f.call(f.viewer, "GET", "/api/work/ai/thread?project=AIH", nil, 404)
}
