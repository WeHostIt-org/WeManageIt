package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestAIFromChat asks the assistant as chat does (docs/CHATOPS.md): the
// right, the rules and the kill switch hold as they do on its page, nothing
// but reading is offered, and the conversation is the person's own.
func TestAIFromChat(t *testing.T) {
	f := newIncidentFixture(t)
	ctx := tenant.AsPlatform(f.ctx)
	fake := &fakeModel{}
	fake.srv = httptest.NewServer(http.HandlerFunc(fake.handle))
	defer fake.srv.Close()
	viewer := platform.User{ID: f.ids["inc-viewer"], Username: "inc-viewer", Role: "viewer"}
	refused := func(u platform.User, want string) {
		t.Helper()
		n := fake.calls()
		if _, err := f.app.AI.Ask(ctx, u, "", "hello"); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q: %v", want, err)
		}
		if fake.calls() != n {
			t.Fatal("a model was asked")
		}
	}
	refused(viewer, "Use AI")
	var role struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "Assistant users", "rights": []string{"ai.use"}}, 200), &role)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + viewer.ID}, 200)
	refused(viewer, "not available")
	f.call(f.admin, "POST", "/api/ai/permissions/preset", map[string]any{"layer": "instance", "preset": "troubleshoot", "apply": true, "reason": "Test", "version": rulesVersion(t, f)}, 200)
	refused(viewer, "No AI provider")
	var pol struct {
		Version   int
		Providers []struct {
			Name   string
			Policy struct{ Version int }
		}
	}
	f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	for _, p := range pol.Providers {
		if p.Name == "ai_ollama" {
			f.call(f.admin, "PUT", "/api/ai/policy/providers/ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": fake.srv.URL + "/v1", "defaultModel": "fake-chat", "version": p.Policy.Version}, 200)
		}
	}
	first, err := f.app.AI.Ask(ctx, viewer, "", "hello")
	if err != nil || first.Text != "Hello from the fake model." || first.Locality != "local" || first.Conversation == "" {
		t.Fatalf("answer: %+v %v", first, err)
	}
	// Only reading: what would propose or act is not offered, and a model
	// that asks for it anyway is refused and opens nothing.
	for _, x := range fake.lastTools() {
		if strings.Contains(x, "propose") || strings.Contains(x, "restart") || x == "remember" {
			t.Fatal("offered:", x)
		}
	}
	if _, err := f.app.AI.Ask(ctx, viewer, first.Conversation, "propose a change"); err != nil {
		t.Fatal(err)
	}
	var requests, messages, running int
	db := f.app.AI.DB
	_ = db.QueryRow(ctx, `SELECT (SELECT count(*) FROM ai_requests),(SELECT count(*) FROM ai_conversation_messages WHERE conversation_id::text=$1),(SELECT count(*) FROM ai_turns WHERE state='running')`, first.Conversation).Scan(&requests, &messages, &running)
	if requests != 0 || messages != 4 || running != 0 {
		t.Fatal("requests, messages, running:", requests, messages, running)
	}
	// It is on the person's Assistant page, and nobody else goes on in it.
	if got := string(f.call(f.viewer, "GET", "/api/ai/assistant/conversations/"+first.Conversation, nil, 200)); !strings.Contains(got, "Hello from the fake model.") {
		t.Fatal(got)
	}
	f.call(f.admin, "GET", "/api/ai/assistant/conversations/"+first.Conversation, nil, 404)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + f.ids["inc-operator"]}, 200)
	other, err := f.app.AI.Ask(ctx, platform.User{ID: f.ids["inc-operator"], Username: "inc-operator", Role: "operator"}, first.Conversation, "hello")
	if err != nil || other.Conversation == first.Conversation {
		t.Fatalf("someone else's conversation: %+v %v", other, err)
	}
	if _, err := db.Exec(ctx, `UPDATE ai_policy SET kill_switch=true`); err != nil {
		t.Fatal(err)
	}
	refused(viewer, "")
}
