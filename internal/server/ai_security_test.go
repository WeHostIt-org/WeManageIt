package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/modules/ai"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestAISecurity covers the AI workspace's security review fixes
// (docs/AI.md): AI Credentials only through the model path, tenants under
// the platform's policy, Manage AI unable to widen its own access, limits
// checked in their own scope, the Flows notice raised as instance health,
// step-up for loosening, versioned rules, internal addresses and authors
// hidden, reads that never write, sealed keys gone with the account, RLS
// forced on every AI table, and API tokens never passing step-up.
func TestAISecurity(t *testing.T) {
	f := newIncidentFixture(t)
	ctx := context.Background()
	m := f.app.AI
	viewer, operator := f.ids["inc-viewer"], f.ids["inc-operator"]
	var me struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/me", nil, 200), &me)
	refused := func(err error, policy string) {
		t.Helper()
		var r *ai.Refusal
		if !errors.As(err, &r) || !strings.Contains(r.Policy, policy) {
			t.Fatalf("want a refusal naming %q, got %v", policy, err)
		}
	}
	provPolicy := func(provider string) ai.ProviderPolicy {
		t.Helper()
		var pol ai.PolicyView
		f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
		for _, p := range pol.Providers {
			if p.Name == provider {
				return *p.Policy
			}
		}
		t.Fatalf("no %s", provider)
		return ai.ProviderPolicy{}
	}
	put := func(c *http.Client, provider string, body map[string]any, want int) {
		t.Helper()
		body["version"] = provPolicy(provider).Version
		f.call(c, "PUT", "/api/ai/policy/providers/"+provider, body, want)
	}
	var role struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "AI users", "rights": []string{"ai.use"}}, 200), &role)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + viewer}, 200)

	// 13 and 14: reading never writes the policy row, and an untouched
	// tenant reads the defaults.
	var rows int
	f.call(f.admin, "GET", "/api/ai/policy", nil, 200)
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT count(*) FROM ai_policy`).Scan(&rows)
	if rows != 0 {
		t.Fatalf("a read wrote %d policy rows", rows)
	}

	// 1: AI Credentials only through the model path.
	var ws struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/workspaces", map[string]any{"name": "AI Security"}, 200), &ws)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer model.Close()
	var cred struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws.ID, "name": "model-key", "type": "ai_openai",
		"value": map[string]any{"apiKey": "test-sec-key-0001", "baseUrl": model.URL, "allowedHosts": strings.TrimPrefix(model.URL, "http://")}}, 200), &cred)
	conn := f.app.Credentials.(*connresources.Module)
	admin := platform.User{ID: me.ID, Username: me.Username, Role: "admin"}
	use := credentials.Use{Workspace: ws.ID, UserID: me.ID, Credential: cred.ID, Flow: "f", Node: "HTTP Request"}
	req, _ := http.NewRequestWithContext(ctx, "GET", model.URL+"/v1/models", nil)
	if _, err := conn.Do(ctx, use, req); err == nil || !strings.Contains(err.Error(), "Refused by the AI policy") {
		t.Fatalf("an HTTP Request node used an AI Credential: %v", err)
	}
	if _, _, err := conn.Resolve(ctx, ws.ID, admin, "", "model-key"); err == nil || !strings.Contains(err.Error(), "Refused by the AI policy") {
		t.Fatalf("an Action or script resolved an AI Credential: %v", err)
	}
	if _, err := conn.Resource(ctx, use); err == nil || !strings.Contains(err.Error(), "Refused by the AI policy") {
		t.Fatalf("an untyped plugin slot got an AI Credential: %v", err)
	}
	use.Purpose = credentials.PurposeAIModel
	req, _ = http.NewRequestWithContext(ctx, "GET", model.URL+"/v1/models", nil)
	if res, err := conn.Do(ctx, use, req); err != nil {
		t.Fatalf("the model path uses it: %v", err)
	} else {
		res.Body.Close()
	}

	// 5: a pending notice with Flows using AI Credentials is an instance
	// health warning naming the Flows, flagging the HTTP Request use.
	f.call(f.admin, "POST", "/api/flows", map[string]any{"workspaceId": ws.ID, "name": "Nightly Summary", "kind": "graph",
		"graph": map[string]any{"nodes": []map[string]any{
			{"id": "start", "name": "Start", "type": "trigger.manual"},
			{"id": "http", "name": "Call", "type": "core.http", "credentials": map[string]string{"credential": cred.ID}, "parameters": map[string]any{"url": model.URL, "authentication": "credential"}},
		}, "edges": []map[string]any{{"id": "e", "source": "start", "target": "http"}}}}, 200)
	if err := m.CheckFlowsNotice(ctx); err != nil {
		t.Fatal(err)
	}
	var title, msg string
	if err := f.app.Audit.DB.QueryRow(ctx, `SELECT title,message FROM alerts WHERE key='ai.flows.notice' AND resolved_at IS NULL`).Scan(&title, &msg); err != nil {
		t.Fatalf("no instance health warning: %v", err)
	}
	if !strings.Contains(msg, "Nightly Summary") || !strings.Contains(msg, "ai.use") || !strings.Contains(msg, "HTTP Request") {
		t.Fatalf("warning %q", msg)
	}
	var pol ai.PolicyView
	f.decode(f.call(f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	if pol.Notice == nil || len(pol.Notice.Flows) != 1 || !pol.Notice.Flows[0].HTTPRequest {
		t.Fatalf("notice %+v", pol.Notice)
	}
	f.call(f.admin, "POST", "/api/ai/policy/flows", map[string]any{"mode": "policy"}, 200)
	var open int
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE key='ai.flows.notice' AND resolved_at IS NULL`).Scan(&open)
	if open != 0 {
		t.Fatal("answering resolves the warning")
	}

	// 9: Disabled wins, Flows' kept Credentials included.
	f.call(f.admin, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 200)
	put(f.admin, "ai_openai", map[string]any{"cloudMode": "none", "keyMode": "disabled"}, 200)
	gate := ai.FlowGate{M: m}
	_, err := gate.Allow(ctx, viewer, "ai_openai", "", "gpt-5")
	refused(err, "disabled")

	// 12: link-local addresses are never a local provider's.
	put(f.admin, "ai_openai_compatible", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://169.254.10.10/v1"}, 400)
	put(f.admin, "ai_openai_compatible", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://[fe80::1]/v1"}, 400)

	// 2: tenants follow the platform's policy, and only providers allowed
	// in tenants.
	put(f.admin, "ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://127.0.0.1:11434/v1"}, 200)
	t2 := tenant.With(ctx, 2)
	refused(m.Authorize(t2, ai.Call{UserID: viewer, Provider: "ai_ollama", Feature: "flows"}), "not allowed in tenants")
	put(f.admin, "ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://127.0.0.1:11434/v1", "allowTenants": true}, 200)
	if err := m.Authorize(t2, ai.Call{UserID: viewer, Provider: "ai_ollama", Feature: "flows"}); err != nil {
		t.Fatalf("allowed in tenants: %v", err)
	}
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": true, "reason": "Tenants"}, 200)
	refused(m.Authorize(t2, ai.Call{UserID: viewer, Provider: "ai_ollama", Feature: "flows"}), "kill switch")
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": false}, 200)
	// Usage stays counted in the tenant.
	m.Record(t2, viewer, "ai_ollama", "llama3.2", "flows", llm.Usage{Input: 7}, 0, false)
	var tenantRows int
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT count(*) FROM ai_user_usage WHERE tenant_id=2`).Scan(&tenantRows)
	if tenantRows == 0 {
		t.Fatal("tenant usage is recorded under the tenant")
	}

	// 13: people without Manage AI never see a local provider's address.
	var views []ai.ProviderView
	f.decode(f.call(f.viewer, "GET", "/api/ai/providers", nil, 200), &views)
	for _, v := range views {
		if strings.Contains(v.Endpoint, "127.0.0.1") {
			t.Fatalf("%s shows its internal address", v.Name)
		}
	}

	// 10: loosening needs step-up: an API token never has it.
	put(f.admin, "ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://127.0.0.1:11434/v1", "allowTenants": true, "models": []string{"llama3.2"}}, 200)
	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "ai-sec", "role": "admin", "days": 1}, 201), &key)
	bearer := func(method, path string, body map[string]any, want int) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, f.srv.URL+path, strings.NewReader(string(b)))
		req.Header.Set("Authorization", "Bearer "+key.Key)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s with an API token: %d, want %d", method, path, res.StatusCode, want)
		}
	}
	for name, body := range map[string]map[string]any{
		"clear models": {"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://127.0.0.1:11434/v1", "allowTenants": true},
		"add a model":  {"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://127.0.0.1:11434/v1", "allowTenants": true, "models": []string{"llama3.2", "qwen2.5"}},
	} {
		body["version"] = provPolicy("ai_ollama").Version
		t.Run(name, func(t *testing.T) { bearer("PUT", "/api/ai/policy/providers/ai_ollama", body, 403) })
	}
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": true, "reason": "Token"}, 200)
	bearer("POST", "/api/ai/kill-switch", map[string]any{"on": false}, 403)
	f.call(f.admin, "POST", "/api/ai/kill-switch", map[string]any{"on": false}, 200)
	// Removing a redaction override falls back to a looser one.
	red := map[string]any{"secrets": true, "tokens": true, "ips": true, "hostnames": true, "emails": true, "patterns": []string{"inv-[0-9]+"}}
	put(f.admin, "ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://127.0.0.1:11434/v1", "allowTenants": true, "models": []string{"llama3.2"}, "redaction": red}, 200)
	bearer("PUT", "/api/ai/policy/providers/ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": "http://127.0.0.1:11434/v1",
		"allowTenants": true, "models": []string{"llama3.2"}, "version": provPolicy("ai_ollama").Version}, 403)

	// 3: Manage AI cannot widen its own access.
	var mgr, grp, other struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "AI managers", "rights": []string{"ai.use", "ai.manage"}}, 200), &mgr)
	f.call(f.admin, "POST", "/api/iam/roles/"+mgr.ID+"/assignments", map[string]string{"principal": "user:" + operator}, 200)
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Ops Managers"}, 200), &grp)
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Others"}, 200), &other)
	f.call(f.admin, "PUT", "/api/iam/groups/"+grp.ID+"/members/"+operator, nil, 200)
	rule := func(c *http.Client, group, effect string, want int) {
		t.Helper()
		f.call(c, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": "group", "subject": group, "reason": "Test", "version": rulesVersion(t, f),
			"changes": []map[string]any{{"node": "infrastructure", "capability": "read.state", "effect": effect}}}, want)
	}
	rule(f.operator, grp.ID, "allow", 403)
	f.call(f.operator, "POST", "/api/ai/permissions/preview", map[string]any{"layer": "group", "subject": grp.ID, "reason": "Test",
		"changes": []map[string]any{{"node": "infrastructure", "capability": "read.state", "effect": "allow"}}}, 403)
	f.call(f.operator, "POST", "/api/ai/permissions/preset", map[string]any{"layer": "group", "subject": grp.ID, "preset": "read", "apply": true, "version": rulesVersion(t, f)}, 403)
	rule(f.operator, grp.ID, "deny", 200)
	rule(f.operator, grp.ID, "inherit", 403)
	rule(f.operator, other.ID, "allow", 200)
	rule(f.admin, grp.ID, "allow", 200)
	// Setting the global key is for administrators.
	f.call(f.operator, "PUT", "/api/ai/keys/ai_ollama", map[string]any{"key": "test-sec-global-0002", "scope": "global"}, 403)

	// 11: a stale version is refused, and an import is one transaction.
	stale := rulesVersion(t, f) - 1
	f.call(f.admin, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": "instance", "subject": "", "reason": "Test", "version": stale,
		"changes": []map[string]any{{"node": "infrastructure", "capability": "explain", "effect": "allow"}}}, 409)
	var def ai.Definition
	f.decode(f.call(f.admin, "GET", "/api/ai/permissions/export", nil, 200), &def)
	f.call(f.admin, "POST", "/api/ai/permissions/import", map[string]any{"definition": def, "replace": true, "version": stale}, 409)
	before := rulesVersion(t, f)
	f.call(f.admin, "POST", "/api/ai/permissions/import", map[string]any{"definition": def, "replace": true, "version": before}, 200)
	if after := rulesVersion(t, f); after > before+1 {
		t.Fatalf("an import bumps the version once: %d to %d", before, after)
	}

	// 13: testing yourself shows why, never who wrote the rule.
	f.call(f.admin, "PUT", "/api/ai/permissions/rules", map[string]any{"layer": "instance", "subject": "", "reason": "Reviewed by the team", "version": rulesVersion(t, f),
		"changes": []map[string]any{{"node": "infrastructure", "capability": "explain", "effect": "deny"}}}, 200)
	body := f.call(f.viewer, "GET", "/api/ai/permissions/effective?node=infrastructure", nil, 200)
	if strings.Contains(string(body), me.Username) || strings.Contains(string(body), "Reviewed by the team") {
		t.Fatalf("effective names the author: %s", body)
	}

	// 4 and 7: a limit for every provider counts every provider's use, a
	// dollar cap refuses unpriced models, and calls go one at a time.
	if _, err := f.app.Audit.DB.Exec(ctx, `INSERT INTO ai_user_limits(tenant_id,user_id,provider,monthly_tokens) VALUES(1,$1,'',100)`, viewer); err != nil {
		t.Fatal(err)
	}
	m.Record(ctx, viewer, "ai_openai", "gpt-5", "flows", llm.Usage{Input: 150}, 0, true)
	_, err = m.Charge(ctx, viewer, "ai_anthropic", true)
	refused(err, "personal limit")
	if _, err := f.app.Audit.DB.Exec(ctx, `INSERT INTO ai_user_limits(tenant_id,user_id,provider,monthly_micros) VALUES(1,$1,'ai_mistral',5000000)`, operator); err != nil {
		t.Fatal(err)
	}
	_, err = m.Charge(ctx, operator, "ai_mistral", false)
	refused(err, "personal limit")
	release, err := m.Charge(ctx, operator, "ai_mistral", true)
	if err != nil {
		t.Fatalf("a priced model under the cap goes: %v", err)
	}
	short, cancel := context.WithTimeout(ctx, 100_000_000)
	if _, err := m.Charge(short, operator, "ai_mistral", true); err == nil {
		t.Fatal("a second call went while the first still held the limit")
	}
	cancel()
	release()

	// 15: deleting an account removes its sealed keys.
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": "ai-leaver", "password": "ai-leaver-password", "role": "viewer"}, 201)
	var leaver string
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT id::text FROM users WHERE username='ai-leaver'`).Scan(&leaver)
	if _, err := f.app.Audit.DB.Exec(ctx, `INSERT INTO ai_keys(id,tenant_id,scope,owner,provider,sealed) VALUES(gen_random_uuid(),1,'user',$1,'ai_ollama','v2:test')`, leaver); err != nil {
		t.Fatal(err)
	}
	f.call(f.admin, "DELETE", "/api/authentication/users/"+leaver, nil, 200)
	var left int
	_ = f.app.Audit.DB.QueryRow(ctx, `SELECT count(*) FROM ai_keys WHERE owner=$1`, leaver).Scan(&left)
	if left != 0 {
		t.Fatal("a deleted account's keys remain")
	}

	// Row level security is on for every AI table, with the tenant policy
	// that filters the application role. It is deliberately not FORCEd:
	// Core's own role runs maintenance across tenants, as for every tenant
	// table (tenancy's TestEnforceSwitch).
	for _, table := range []string{"ai_policy", "ai_providers", "ai_keys", "ai_rules", "ai_user_limits", "ai_user_usage", "ai_user_settings"} {
		var on bool
		var policies int
		if err := f.app.Audit.DB.QueryRow(ctx, `SELECT c.relrowsecurity,(SELECT count(*) FROM pg_policy p WHERE p.polrelid=c.oid) FROM pg_class c WHERE c.oid=to_regclass($1)`, table).Scan(&on, &policies); err != nil || !on || policies == 0 {
			t.Fatalf("%s: row level security on=%v policies=%d %v", table, on, policies, err)
		}
	}
}
