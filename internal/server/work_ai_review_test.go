package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// aiWorkKit is an issue with an internal note, AI allowed by a preset and
// a provider reaching the fake model.
type aiWorkKit struct {
	f            *incidentFixture
	fake         *fakeModel
	issue, other string
	helper       string
}

func newAIWorkKit(t *testing.T, preset string) *aiWorkKit {
	t.Helper()
	f := newIncidentFixture(t)
	k := &aiWorkKit{f: f, fake: &fakeModel{}}
	k.fake.srv = httptest.NewServer(http.HandlerFunc(k.fake.handle))
	t.Cleanup(k.fake.srv.Close)
	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "AIR", "name": "AI Review", "template": "software"}, 201)
	var types []struct{ ID, Name string }
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	typeID := ""
	for _, ty := range types {
		if ty.Name == "Task" {
			typeID = ty.ID
		}
	}
	var is struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/work/issues", map[string]any{"projectId": "AIR", "typeId": typeID, "summary": "Replication lag on the primary database",
		"description": "Lag grows every night."}, 201), &is)
	k.issue = is.Key
	f.call(f.admin, "POST", "/api/work/issues/"+is.Key+"/comments", map[string]any{"body": "Internal-note-5521 key AKIAABCDEFGHIJKLMNOP", "visibility": "internal"}, 201)
	f.decode(f.call(f.admin, "POST", "/api/work/issues", map[string]any{"projectId": "AIR", "typeId": typeID, "summary": "Replication lag after the upgrade"}, 201), &is)
	k.other = is.Key
	k.helper = "/api/work/issues/" + k.issue + "/ai"
	f.call(f.admin, "POST", "/api/ai/permissions/preset", map[string]any{"layer": "instance", "preset": preset, "apply": true, "reason": "Test", "version": rulesVersion(t, f)}, 200)
	k.provider("ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "per_user", "endpoint": k.fake.srv.URL + "/v1", "defaultModel": "fake-chat"})
	return k
}

func (k *aiWorkKit) provider(name string, body map[string]any) {
	var pol struct {
		Providers []struct {
			Name   string
			Policy struct{ Version int }
		}
	}
	k.f.decode(k.f.call(k.f.admin, "GET", "/api/ai/policy", nil, 200), &pol)
	for _, p := range pol.Providers {
		if p.Name == name {
			body["version"] = p.Policy.Version
			k.f.call(k.f.admin, "PUT", "/api/ai/policy/providers/"+name, body, 200)
		}
	}
}

func (k *aiWorkKit) offered(t *testing.T) string {
	t.Helper()
	var o struct{ Helpers []string }
	k.f.decode(k.f.call(k.f.admin, "GET", k.helper, nil, 200), &o)
	return strings.Join(o.Helpers, ",")
}

// TestWorkAIHelperReview covers WK9 review items 1, 4, 5 and 6: helpers
// hold a running slot under the assistant's limits and a per-issue
// limit; a reply never reads internal comments; duplicates are open
// issues only and rate limited; helpers are offered only with a usable
// provider.
func TestWorkAIHelperReview(t *testing.T) {
	k := newAIWorkKit(t, "operator")
	f := k.f
	db := f.app.Audit.DB
	ctx := context.Background()

	// 4: a reply never reads internal comments, even from a local model.
	var ans struct {
		Text            string
		InternalLeftOut bool
	}
	f.decode(f.call(f.admin, "POST", k.helper, map[string]any{"helper": "reply"}, 200), &ans)
	if k.fake.sent("Internal-note-5521") || !ans.InternalLeftOut {
		t.Fatal("a reply draft read an internal comment")
	}

	// 1: a helper takes a running slot under the assistant's limits.
	var adminID, issueID string
	_ = db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin' LIMIT 1`).Scan(&adminID)
	_ = db.QueryRow(ctx, `SELECT id::text FROM work_issues WHERE key=$1`, k.issue).Scan(&issueID)
	if adminID == "" || issueID == "" {
		t.Fatal("the fixture's ids")
	}
	if _, err := db.Exec(ctx, `INSERT INTO ai_assistant_settings(tenant_id,max_running_person) VALUES(1,1) ON CONFLICT(tenant_id) DO UPDATE SET max_running_person=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO ai_turns(id,tenant_id,user_id,kind,item) VALUES(gen_random_uuid(),1,$1,'helper','other')`, adminID); err != nil {
		t.Fatal(err)
	}
	if resp := f.call(f.admin, "POST", k.helper, map[string]any{"helper": "summary"}, 429); !strings.Contains(string(resp), "being written") {
		t.Fatalf("the per-person limit: %s", resp)
	}
	_, _ = db.Exec(ctx, `UPDATE ai_turns SET state='done' WHERE kind='helper'`)
	_, _ = db.Exec(ctx, `UPDATE ai_assistant_settings SET max_running_person=10`)
	// Per issue: two others are already asking about it.
	for range 2 {
		_, _ = db.Exec(ctx, `INSERT INTO ai_turns(id,tenant_id,user_id,kind,item) VALUES(gen_random_uuid(),1,'someone-else','helper',$1)`, "work_issue:"+issueID)
	}
	f.call(f.admin, "POST", k.helper, map[string]any{"helper": "summary"}, 429)
	_, _ = db.Exec(ctx, `UPDATE ai_turns SET state='done' WHERE kind='helper'`)
	f.call(f.admin, "POST", k.helper, map[string]any{"helper": "summary"}, 200)
	var running int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM ai_turns WHERE kind='helper' AND state='running'`).Scan(&running)
	if running != 0 {
		t.Fatalf("%d helper slots were not released", running)
	}

	// 5: duplicates are open issues only.
	var dups []struct{ Key string }
	f.decode(f.call(f.admin, "GET", "/api/work/issues/"+k.issue+"/duplicates", nil, 200), &dups)
	if len(dups) != 1 || dups[0].Key != k.other {
		t.Fatalf("duplicates: %+v", dups)
	}
	if _, err := db.Exec(ctx, `UPDATE work_issues i SET status_id=(SELECT s.id FROM work_statuses s WHERE s.tenant_id=i.tenant_id AND s.category='done' LIMIT 1) WHERE key=$1`, k.other); err != nil {
		t.Fatal(err)
	}
	f.decode(f.call(f.admin, "GET", "/api/work/issues/"+k.issue+"/duplicates", nil, 200), &dups)
	if len(dups) != 0 {
		t.Fatalf("a done issue is a possible duplicate: %+v", dups)
	}
	_, _ = db.Exec(ctx, `UPDATE work_rate SET count=1000 WHERE kind='duplicates'`)
	f.call(f.admin, "GET", "/api/work/issues/"+k.issue+"/duplicates", nil, 429)

	// 6: no usable provider, no helpers offered.
	if got := k.offered(t); got != "summary,suggest,reply,explain,breakdown" {
		t.Fatalf("offered: %s", got)
	}
	k.provider("ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "disabled", "endpoint": k.fake.srv.URL + "/v1"})
	if got := k.offered(t); got != "" {
		t.Fatalf("offered without a provider: %s", got)
	}
}

// TestWorkAIHelperCloud covers review item 10: through a cloud provider,
// internal comments are left out until an administrator allows them;
// secrets are masked either way; every call is audited.
func TestWorkAIHelperCloud(t *testing.T) {
	k := newAIWorkKit(t, "troubleshoot")
	f := k.f
	m := f.app.AI
	// The cloud provider's address is a public name; the client reaches
	// the fake whatever the address.
	fake, _ := url.Parse(k.fake.srv.URL)
	m.Resolve = func(_ context.Context, host string) ([]string, error) { return []string{"203.0.113.9"}, nil }
	m.Client = func(bool) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			r.URL.Scheme, r.URL.Host = fake.Scheme, fake.Host
			return http.DefaultTransport.RoundTrip(r)
		})}
	}
	t.Cleanup(func() { m.Client, m.Resolve = nil, nil })
	k.provider("ai_ollama", map[string]any{"cloudMode": "none", "keyMode": "disabled", "endpoint": k.fake.srv.URL + "/v1"})
	k.provider("ai_openai_compatible", map[string]any{"cloudMode": "all", "keyMode": "global", "endpoint": "https://models.example.com/v1", "defaultModel": "fake-chat"})
	f.call(f.admin, "PUT", "/api/ai/keys/ai_openai_compatible", map[string]any{"key": "test-cloud-key-0009", "scope": "global"}, 200)

	var ans struct {
		Text, Locality  string
		InternalLeftOut bool
	}
	f.decode(f.call(f.admin, "POST", k.helper, map[string]any{"helper": "summary"}, 200), &ans)
	if ans.Locality != "cloud" || !ans.InternalLeftOut || k.fake.sent("Internal-note-5521") {
		t.Fatalf("a cloud model read an internal comment: %+v", ans)
	}
	// Only administrators allow cloud models to read them.
	var s map[string]any
	f.decode(f.call(f.admin, "GET", "/api/work/settings", nil, 200), &s)
	for _, k := range []string{"updatedBy", "updatedAt", "canCreateProjects", "canAdminister"} {
		delete(s, k)
	}
	s["aiInternalComments"] = true
	f.call(f.operator, "PUT", "/api/work/settings", s, 403)
	f.call(f.admin, "PUT", "/api/work/settings", s, 200)
	f.decode(f.call(f.admin, "POST", k.helper, map[string]any{"helper": "summary"}, 200), &ans)
	if ans.InternalLeftOut || !k.fake.sent("Internal-note-5521") {
		t.Fatalf("allowed, the internal comment was not sent: %+v", ans)
	}
	if k.fake.sent("AKIAABCDEFGHIJKLMNOP") {
		t.Fatal("a secret reached the cloud model")
	}
	var audited int
	_ = f.app.Audit.DB.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE action='work.ai.summary'`).Scan(&audited)
	if audited < 2 {
		t.Fatalf("audited %d calls", audited)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
