package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/platform/tenant"
)

// TestAIWorkspace covers the AI workspace's security properties
// (docs/AI.md): cloud providers refused until enabled, local ones needing
// Use AI, the kill switch stopping every AI call and MCP, people's own keys
// sealed and never returned or usable by anyone else, the key order, keys
// that never follow a changed address, the outbound guard, Flows' gate
// with its one-time notice, the permission engine's rules and audit
// entries without keys.
func TestAIWorkspace(t *testing.T) {
	f := newIncidentFixture(t)
	ctx := context.Background()
	m := f.app.AI
	viewer, operator := f.ids["inc-viewer"], f.ids["inc-operator"]
	var adminID string
	var me struct{ ID string }
	f.decode(f.call(f.admin, "GET", "/api/me", nil, 200), &me)
	adminID = me.ID

	// Test keys, made up for this test.
	const viewerKey, groupKey, globalKey = "test-viewer-key-0001", "test-group-key-0002", "test-global-key-0003"

	var mu sync.Mutex
	seen := map[string][]string{}
	fake := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen[name] = append(seen[name], r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
			mu.Unlock()
			if r.URL.Path != "/v1/models" {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"llama3.2"},{"id":"qwen2.5"}]}`)
		}))
	}
	local, other := fake("local"), fake("other")
	defer local.Close()
	defer other.Close()
	sent := func(name, key string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, s := range seen[name] {
			if strings.Contains(s, key) {
				return true
			}
		}
		return false
	}
	refused := func(err error, policy string) {
		t.Helper()
		var r *ai.Refusal
		if !errors.As(err, &r) || !strings.Contains(r.Policy, policy) {
			t.Fatalf("want a refusal naming %q, got %v", policy, err)
		}
	}

	// A fresh install is local only: cloud providers are refused, even for
	// administrators, and the refusal names the policy.
	refused(m.Authorize(ctx, ai.Call{UserID: adminID, Provider: "ai_anthropic", Feature: "test"}), "local only")
	var pol ai.PolicyView
	f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	for _, p := range pol.Providers {
		if p.Policy == nil || p.Policy.CloudMode != "none" {
			t.Fatalf("%s starts with cloud use off: %+v", p.Name, p.Policy)
		}
	}
	f.call(f.viewer, "GET", "/api/ai/policy", nil, 403)
	f.call(f.viewer, "POST", "/api/ai/kill-switch", map[string]any{"on": true, "reason": "x"}, 403)

	// Groups: cloud use for one group reaches its members only, and a new
	// group starts without it.
	var ops, fresh struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "AI Ops"}, 200), &ops)
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Newcomers"}, 200), &fresh)
	f.call(f.admin, "PUT", "/api/iam/groups/"+ops.ID+"/members/"+viewer, nil, 200)
	f.call(f.admin, "PUT", "/api/iam/groups/"+fresh.ID+"/members/"+operator, nil, 200)
	provPolicy := func(provider string) ai.ProviderPolicy {
		f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
		for _, p := range pol.Providers {
			if p.Name == provider {
				return *p.Policy
			}
		}
		t.Fatalf("no %s", provider)
		return ai.ProviderPolicy{}
	}
	put := func(provider string, body map[string]any, want int) []byte {
		t.Helper()
		body["version"] = provPolicy(provider).Version
		return f.call(f.admin, "PUT", "/api/ai/policy/providers/"+provider, body, want)
	}
	put("ai_anthropic", map[string]any{"cloudMode": "groups", "groups": []string{ops.ID}, "keyMode": "per_user"}, 200)
	var role struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "AI users", "rights": []string{"ai.use"}}, 200), &role)
	for _, u := range []string{viewer, operator} {
		f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + u}, 200)
	}
	if err := m.Authorize(ctx, ai.Call{UserID: viewer, Provider: "ai_anthropic", Feature: "test"}); err != nil {
		t.Fatalf("a member of the enabled group may use it: %v", err)
	}
	refused(m.Authorize(ctx, ai.Call{UserID: operator, Provider: "ai_anthropic", Feature: "test"}), "cloud use for")
	refused(m.Authorize(ctx, ai.Call{UserID: viewer, Provider: "ai_openai", Feature: "test"}), "local only")

	// Local providers: allowed, but only with Use AI.
	put("ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": local.URL + "/v1"}, 200)
	if err := m.Authorize(ctx, ai.Call{UserID: viewer, Provider: "ai_ollama", Feature: "test"}); err != nil {
		t.Fatalf("local providers need no cloud policy: %v", err)
	}
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": "ai-nobody", "password": "ai-nobody-password", "role": "viewer"}, 201)
	var nobody string
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username='ai-nobody'`).Scan(&nobody)
	jar, _ := cookiejar.New(nil)
	nobodyC := &http.Client{Jar: jar}
	f.call(nobodyC, "POST", "/api/auth/login", map[string]string{"username": "ai-nobody", "password": "ai-nobody-password"}, 200)
	refused(m.Authorize(ctx, ai.Call{UserID: nobody, Provider: "ai_ollama", Feature: "test"}), "Use AI right")
	// Metadata addresses are never a provider's.
	put("ai_openai_compatible", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://169.254.169.254/v1"}, 400)

	// A person's own key: sealed, never returned, theirs alone.
	keyBody := f.call(f.viewer, "PUT", "/api/ai/me/keys/ai_ollama", map[string]any{"key": viewerKey}, 200)
	for name, body := range map[string][]byte{
		"save":              keyBody,
		"providers (owner)": f.call(f.viewer, "GET", "/api/ai/providers", nil, 200),
		"providers (admin)": f.call(f.admin, "GET", "/api/ai/providers", nil, 200),
		"me":                f.call(f.viewer, "GET", "/api/ai/me", nil, 200),
		"policy":            f.call(f.admin, "GET", "/api/ai/policy", nil, 200),
		"overview":          f.call(f.admin, "GET", "/api/ai/overview", nil, 200),
	} {
		if strings.Contains(string(body), viewerKey) {
			t.Fatalf("%s returned a key", name)
		}
	}
	var stored string
	if err := f.app.Audit.DB.QueryRow(ctx, `SELECT sealed FROM ai_keys WHERE scope='user' AND owner=$1`, viewer).Scan(&stored); err != nil || strings.Contains(stored, viewerKey) || !strings.HasPrefix(stored, "v2:") {
		t.Fatalf("the key is sealed: %v", err)
	}
	f.call(nobodyC, "PUT", "/api/ai/me/keys/ai_ollama", map[string]any{"key": "test-other-key-9999"}, 403)
	var keyID string
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT id::text FROM ai_keys WHERE scope='user' AND owner=$1`, viewer).Scan(&keyID)
	f.call(f.admin, "POST", "/api/ai/keys/"+keyID+"/remove", nil, 404)
	if r, err := m.ResolveKey(ctx, operator, "ai_ollama"); err != nil || r.Key == viewerKey {
		t.Fatalf("another person never gets this key: %+v %v", r.Source, err)
	}
	if r, err := m.ResolveKey(ctx, adminID, "ai_ollama"); err != nil || r.Key == viewerKey {
		t.Fatalf("nor does an administrator: %+v %v", r.Source, err)
	}

	// Its connection test lists the models through the outbound guard.
	var test ai.TestResult
	f.decode(f.call(f.viewer, "POST", "/api/ai/me/keys/ai_ollama/test", nil, 200), &test)
	if !test.OK || len(test.Models) != 2 || test.Locality != "local" || !sent("local", "Bearer "+viewerKey) {
		t.Fatalf("test %+v", test)
	}

	// Key order: user, then group, then global.
	f.call(f.admin, "PUT", "/api/ai/keys/ai_ollama", map[string]any{"key": groupKey, "scope": "group", "groupId": ops.ID}, 200)
	f.call(f.admin, "PUT", "/api/ai/keys/ai_ollama", map[string]any{"key": globalKey, "scope": "global"}, 200)
	f.call(f.viewer, "PUT", "/api/ai/keys/ai_ollama", map[string]any{"key": globalKey, "scope": "global"}, 403)
	resolve := func(user, want, source string) {
		t.Helper()
		r, err := m.ResolveKey(ctx, user, "ai_ollama")
		if err != nil || r.Key != want || r.Source != source {
			t.Fatalf("resolve for %s: %s %v, want %s", user, r.Source, err, source)
		}
	}
	resolve(viewer, viewerKey, "user")
	resolve(operator, globalKey, "global")
	f.call(f.viewer, "POST", "/api/ai/me/keys/ai_ollama/remove", nil, 200)
	resolve(viewer, groupKey, "group")
	put("ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "global", "endpoint": local.URL + "/v1"}, 200)
	resolve(viewer, globalKey, "global")
	f.call(f.viewer, "PUT", "/api/ai/me/keys/ai_ollama", map[string]any{"key": viewerKey}, 403)
	put("ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "disabled", "endpoint": local.URL + "/v1"}, 200)
	if _, err := m.ResolveKey(ctx, viewer, "ai_ollama"); err == nil {
		t.Fatal("a disabled provider has no key")
	}
	refused(m.Authorize(ctx, ai.Call{UserID: viewer, Provider: "ai_ollama", Feature: "test"}), "disabled")

	// A stored key never follows a changed address.
	var saved ai.ProviderPolicySaved
	f.decode(put("ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": other.URL + "/v1"}, 200), &saved)
	if saved.KeysStopped < 2 {
		t.Fatalf("the group and global keys stop: %+v", saved.KeysStopped)
	}
	f.decode(f.call(f.admin, "POST", "/api/ai/providers/ai_ollama/test", map[string]any{"source": "global"}, 200), &test)
	if test.OK || sent("other", globalKey) || sent("other", groupKey) {
		t.Fatalf("a key went to a new address: %+v", test)
	}
	if r, err := m.ResolveKey(ctx, viewer, "ai_ollama"); err != nil || r.Key != "" {
		t.Fatalf("no stored key is used at the new address: %v", err)
	}

	// The outbound guard checks the address actually reached: a name that
	// looked public when saved but reaches this machine is refused.
	m.Resolve = func(_ context.Context, host string) ([]string, error) {
		if host == "localhost" {
			return []string{"203.0.113.9"}, nil
		}
		return nil, errors.New("unknown")
	}
	port := local.URL[strings.LastIndex(local.URL, ":")+1:]
	put("ai_openai_compatible", map[string]any{"cloudMode": "all", "keyMode": "global", "endpoint": "https://localhost:" + port + "/v1"}, 200)
	m.Resolve = nil
	f.call(f.admin, "PUT", "/api/ai/keys/ai_openai_compatible", map[string]any{"key": globalKey, "scope": "global"}, 200)
	before := len(seen["local"])
	f.decode(f.call(f.admin, "POST", "/api/ai/providers/ai_openai_compatible/test", map[string]any{"source": "global"}, 200), &test)
	if test.OK || !strings.Contains(test.Message, "public addresses") || len(seen["local"]) != before {
		t.Fatalf("the guard let a cloud provider reach a private address: %+v", test)
	}

	// Flows: their cloud calls follow the policy until an administrator
	// keeps today's Credentials working, after a one-time notice.
	var ws struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "AI"}, 200), &ws)
	f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws.ID, "name": "Model", "type": "ai_openai",
		"value": map[string]any{"apiKey": "test-flow-key-0004"}}, 200)
	f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	if !pol.NoticeDue || pol.FlowCredentials != 1 {
		t.Fatalf("the notice is due once AI Credentials exist: %+v", pol.NoticeDue)
	}
	gate := ai.FlowGate{M: m}
	allow := func(user, provider, endpoint, model string) error {
		_, err := gate.Allow(ctx, user, provider, endpoint, model)
		return err
	}
	refused(allow(viewer, "ai_openai", "", "gpt-5"), "local only")
	f.call(f.viewer, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 403)
	f.call(f.admin, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 200)
	if err := allow(viewer, "ai_openai", "", "gpt-5"); err != nil {
		t.Fatalf("kept Credentials work: %v", err)
	}
	f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	if pol.NoticeDue {
		t.Fatal("the notice is answered")
	}

	// The kill switch stops every AI call, Flows' kept Credentials and MCP
	// included.
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": true}, 200)
	refused(allow(viewer, "ai_openai", "", "gpt-5"), "kill switch")
	refused(m.Authorize(ctx, ai.Call{UserID: viewer, Provider: "ai_anthropic", Feature: "test"}), "kill switch")
	f.call(f.admin, "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, 503)
	// Every page's banner reads the state.
	var st struct {
		KillSwitch bool       `json:"killSwitch"`
		KillReason string     `json:"killReason"`
		KillAt     *time.Time `json:"killAt"`
	}
	f.decode(f.call(f.admin, "GET", "/api/ai/status", nil, 200), &st)
	if !st.KillSwitch || st.KillReason != "" || st.KillAt == nil {
		t.Fatalf("status = %+v", st)
	}
	// The reason comes afterwards and leaves the switch as it was. Pressing
	// the switch again keeps the reason and the time.
	stopped := *st.KillAt
	f.call(f.viewer, "PUT", "/api/ai/kill-switch/reason", map[string]any{"reason": "x"}, 403)
	f.call(f.admin, "PUT", "/api/ai/kill-switch/reason", map[string]any{"reason": " "}, 400)
	f.call(f.admin, "PUT", "/api/ai/kill-switch/reason", map[string]any{"reason": "Investigating"}, 200)
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": true}, 200)
	f.decode(f.call(f.admin, "GET", "/api/ai/status", nil, 200), &st)
	if !st.KillSwitch || st.KillReason != "Investigating" || st.KillAt == nil || !st.KillAt.Equal(stopped) {
		t.Fatalf("status with its reason = %+v", st)
	}
	f.call(f.admin, "POST", "/api/ai/providers/ai_ollama/test", map[string]any{"source": "global"}, 403)
	if d := m.Decide(ctx, ai.Question{UserID: adminID, Node: "infrastructure", Capability: "explain"}); d.Allowed {
		t.Fatal("the kill switch denies every permission")
	}
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": false}, 200)
	f.call(f.admin, "PUT", "/api/ai/kill-switch/reason", map[string]any{"reason": "Late"}, 409)
	f.call(f.admin, "POST", "/api/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, 200)

	// The permission engine through its API.
	type effective struct {
		Decisions map[string]ai.Decision
		Summary   string
	}
	eff := func(c *http.Client, query string, want int) effective {
		t.Helper()
		var e effective
		if b := f.call(c, "GET", "/api/ai/permissions/effective?"+query, nil, want); want == 200 {
			f.decode(b, &e)
		}
		return e
	}
	if e := eff(f.viewer, "node=infrastructure", 200); e.Decisions["read.state"].Allowed || e.Decisions["available"].Allowed {
		t.Fatalf("off by default: %+v", e)
	}
	if e := eff(f.viewer, "node=no-such-area", 200); e.Decisions["available"].Allowed {
		t.Fatal("unknown pages are denied")
	}
	rules := func(c *http.Client, layer, subject string, changes []map[string]any, want int) {
		t.Helper()
		f.call(c, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": layer, "subject": subject, "changes": changes, "reason": "Test", "version": rulesVersion(t, f)}, want)
	}
	allowInfra := []map[string]any{{"node": "infrastructure", "capability": "available", "effect": "allow"}, {"node": "infrastructure", "capability": "read.state", "effect": "allow"}}
	rules(f.viewer, "instance", "", allowInfra, 403)
	rules(f.admin, "instance", "", []map[string]any{{"node": "nowhere", "capability": "read.state", "effect": "allow"}}, 400)
	rules(f.admin, "instance", "", []map[string]any{{"node": "infrastructure", "capability": "read.secrets", "effect": "allow"}}, 400)
	rules(f.admin, "instance", "", allowInfra, 200)
	if e := eff(f.viewer, "node=infrastructure/servers", 200); !e.Decisions["read.state"].Allowed || e.Summary == "" {
		t.Fatalf("a category's allow reaches its pages: %+v", e)
	}
	if e := eff(nobodyC, "node=infrastructure", 200); e.Decisions["read.state"].Allowed {
		t.Fatal("rules need Use AI too")
	}
	rules(f.admin, "instance", "", []map[string]any{{"node": "infrastructure/servers", "capability": "read.state", "itemKind": "server", "itemId": "db-1", "effect": "deny"}}, 200)
	if e := eff(f.viewer, "node=infrastructure/servers&itemKind=server&itemId=db-1", 200); e.Decisions["read.state"].Allowed {
		t.Fatal("an item deny beats a category allow")
	}
	rules(f.admin, "group", ops.ID, []map[string]any{{"node": "infrastructure/servers", "capability": "read.state", "effect": "deny"}}, 200)
	rules(f.viewer, "user", "", []map[string]any{{"node": "infrastructure/servers", "capability": "read.state", "effect": "allow"}}, 400)
	if e := eff(f.viewer, "node=infrastructure/servers", 200); e.Decisions["read.state"].Allowed {
		t.Fatal("a person cannot widen what a group denied")
	}
	if e := eff(f.operator, "node=infrastructure/servers", 200); !e.Decisions["read.state"].Allowed {
		t.Fatal("another group's deny is not the operator's")
	}
	rules(f.operator, "user", "", []map[string]any{{"node": "infrastructure", "capability": "read.state", "effect": "deny"}}, 200)
	rules(f.operator, "user", viewer, []map[string]any{{"node": "infrastructure", "capability": "read.state", "effect": "deny"}}, 403)
	if e := eff(f.operator, "node=infrastructure/servers", 200); e.Decisions["read.state"].Allowed {
		t.Fatal("a person narrows for themselves")
	}
	eff(f.viewer, "node=infrastructure&userId="+operator, 403)
	if e := eff(f.admin, "node=infrastructure&userId="+viewer, 200); !e.Decisions["read.state"].Allowed {
		t.Fatal("administrators test as another person")
	}
	var def ai.Definition
	f.decode(f.call(f.admin, "GET", "/api/ai/permissions/export", nil, 200), &def)
	if def.Kind != "AIPermissions" || len(def.Rules) < 4 {
		t.Fatalf("export %+v", def)
	}
	f.call(f.admin, "POST", "/api/ai/permissions/import", map[string]any{"definition": def, "replace": true, "version": rulesVersion(t, f)}, 200)

	// Tenants' work follows the platform's policy, and only for providers
	// the platform allows in tenants (off by default).
	other2 := tenant.With(ctx, 2)
	refused(m.Authorize(other2, ai.Call{UserID: viewer, Provider: "ai_anthropic", Feature: "test"}), "not allowed in tenants")
	if r, _ := m.ResolveKey(other2, viewer, "ai_ollama"); r.Key != "" {
		t.Fatal("keys stay in their tenant")
	}

	// Audit entries name scopes and providers, never a key.
	rows, err := f.app.Audit.DB.Query(ctx, `SELECT action,COALESCE(details::text,'') FROM audit WHERE action LIKE 'ai.%'`)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for rows.Next() {
		var action, details string
		_ = rows.Scan(&action, &details)
		actions[action] = true
		for _, k := range []string{viewerKey, groupKey, globalKey} {
			if strings.Contains(details, k) {
				t.Fatalf("%s audited a key", action)
			}
		}
	}
	rows.Close()
	for _, a := range []string{"ai.key.create", "ai.key.remove", "ai.killswitch.on", "ai.killswitch.reason", "ai.killswitch.off", "ai.permissions.update", "ai.policy.update"} {
		if !actions[a] {
			t.Fatalf("%s was not audited: %v", a, actions)
		}
	}
}

// rulesVersion is the AI rules version every change names.
func rulesVersion(t *testing.T, f *incidentFixture) int64 {
	t.Helper()
	var l ai.RuleList
	f.decode(f.call(f.admin, "GET", "/api/ai/permissions/rules?layer=instance", nil, 200), &l)
	return l.Version
}
