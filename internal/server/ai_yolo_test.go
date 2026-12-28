package server

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestAIYolo covers YOLO Mode (docs/YOLO-MODE.md): off until the policy
// allows it, the confirmation steps held on the server for people with a
// password and people with SSO only, what runs without asking and what
// still asks, and everything that ends it.
func TestAIYolo(t *testing.T) {
	k := newAssistantKit(t, "operator")
	f, ctx := k.f, k.f.ctx
	db, op, admin := f.app.AI.DB, f.operator, f.admin
	k.settings(nil, 200)

	alert := func(key string) string {
		t.Helper()
		f.raise(key, "warning", "Disk filling on "+key, nil)
		var id string
		if err := db.QueryRow(ctx, `SELECT id::text FROM alerts WHERE resource_name=$1 AND resolved_at IS NULL`, key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	resolved := func(id string) (ok bool) {
		_ = db.QueryRow(ctx, `SELECT resolved_at IS NOT NULL FROM alerts WHERE id::text=$1`, id).Scan(&ok)
		return ok
	}
	resolve := func(c *http.Client, conv, id string) map[string]any {
		t.Helper()
		return opened(k.stream(ctx, c, conv, chatBody(`call: wmi_alerts_resolve {"alert":"`+id+`","why":"Test"}`), 200, nil))
	}
	policy := func(change map[string]any) {
		t.Helper()
		p := map[string]any{"allowed": true, "who": "admins", "groups": []string{}, "maxMinutes": 60, "maxUsd": 10}
		for key, v := range change {
			p[key] = v
		}
		f.call(admin, "PUT", "/api/ai/yolo/policy", p, 200)
	}
	type step struct {
		ID, Method  string
		Step, Steps int
		On          bool
	}
	begin := func(c *http.Client, conv string, want int) (s step) {
		t.Helper()
		body := f.call(c, "POST", "/api/ai/yolo", map[string]any{"conversationId": conv, "minutes": 15, "maxUsd": 2}, want)
		if want == 201 {
			f.decode(body, &s)
		}
		return s
	}
	confirm := func(c *http.Client, id string, body map[string]any, want int) (s step) {
		t.Helper()
		b := f.call(c, "POST", "/api/ai/yolo/"+id+"/confirm", body, want)
		if want == 200 {
			f.decode(b, &s)
		}
		return s
	}
	agreed := map[string]any{"step": 2, "agreed": []bool{true, true, true}}
	const password = "inc-admin-password"
	turnOn := func(c *http.Client, conv string) string {
		t.Helper()
		s := begin(c, conv, 201)
		confirm(c, s.ID, agreed, 200)
		if s = confirm(c, s.ID, map[string]any{"step": 3, "password": password}, 200); !s.On {
			t.Fatalf("not on: %+v", s)
		}
		return s.ID
	}
	type view struct {
		ID, EndedWhy, Method, Title string
		On                          bool
		Acted, Asked                int
	}
	last := func(c *http.Client, conv string) view {
		t.Helper()
		var s struct{ Last *view }
		f.decode(f.call(c, "GET", "/api/ai/yolo?conversation="+conv, nil, 200), &s)
		if s.Last == nil {
			t.Fatal("no YOLO Mode for the conversation")
		}
		return *s.Last
	}

	// Rights: the operator and the administrator may act with AI; the act
	// tier is on.
	var adminID string
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	var role struct{ ID string }
	f.decode(f.call(admin, "POST", "/api/iam/roles", map[string]any{"name": "YOLO actors", "rights": []string{"ai.use", "ai.act"}}, 200), &role)
	for _, u := range []string{adminID, f.ids["inc-operator"]} {
		f.call(admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + u}, 200)
	}
	var p map[string]any
	f.decode(f.call(admin, "GET", "/api/ai/policy", nil, 200), &p)
	f.call(admin, "PUT", "/api/ai/policy", map[string]any{"redaction": p["redaction"], "actEnabled": true, "retentionDays": p["retentionDays"], "version": p["version"]}, 200)

	// Off by default, for administrators too; only they read or change it.
	conv := k.conv(admin)
	begin(admin, conv, 403)
	f.call(op, "GET", "/api/ai/yolo/policy", nil, 403)
	f.call(op, "GET", "/api/ai/yolo/active", nil, 403)
	f.call(op, "PUT", "/api/ai/yolo/policy", map[string]any{"allowed": true, "who": "admins", "maxMinutes": 60, "maxUsd": 10}, 403)
	f.call(admin, "PUT", "/api/ai/yolo/policy", map[string]any{"allowed": true, "who": "groups", "maxMinutes": 60, "maxUsd": 10}, 400)
	f.call(admin, "PUT", "/api/ai/yolo/policy", map[string]any{"allowed": true, "who": "admins", "maxMinutes": 600, "maxUsd": 10}, 400)
	policy(nil)

	// Administrators only, one's own conversation only, inside the limits.
	opConv := k.conv(op)
	begin(op, opConv, 403)
	begin(admin, opConv, 404)
	f.call(admin, "POST", "/api/ai/yolo", map[string]any{"conversationId": conv, "minutes": 240, "maxUsd": 2}, 400)
	f.call(admin, "POST", "/api/ai/yolo", map[string]any{"conversationId": conv, "minutes": 15, "maxUsd": 11}, 400)

	// The steps cannot be skipped, and the password is always checked.
	s := begin(admin, conv, 201)
	if s.Method != "password" || s.Steps != 3 {
		t.Fatalf("steps: %+v", s)
	}
	confirm(admin, s.ID, map[string]any{"step": 3, "password": password}, 409)
	confirm(admin, s.ID, map[string]any{"step": 2, "agreed": []bool{true, false, true}}, 400)
	confirm(op, s.ID, agreed, 409)
	confirm(admin, s.ID, agreed, 200)
	confirm(admin, s.ID, map[string]any{"step": 3}, 403)
	confirm(admin, s.ID, map[string]any{"step": 3, "password": "wrong"}, 403)
	confirm(admin, s.ID, map[string]any{"step": 3, "phrase": "YOLO MODE"}, 403)
	first := alert("yolo-1")
	if r := resolve(admin, conv, first); r["state"] != "waiting" || resolved(first) {
		t.Fatalf("not on yet, but: %+v", r)
	}
	confirm(admin, s.ID, map[string]any{"step": 3, "password": password}, 200)
	confirm(admin, s.ID, map[string]any{"step": 3, "password": password}, 409)

	// On: resolving an alert runs without an Approval, as the person. A
	// plan still asks, and so does another conversation.
	r := resolve(admin, conv, first)
	if r["state"] != "done" || r["unasked"] != true || r["approvalId"] != "" || !resolved(first) {
		t.Fatalf("on: %+v", r)
	}
	if !strings.Contains(k.fake.lastBody(), "YOLO Mode is on in this conversation") {
		t.Fatal("the model is not told")
	}
	r = opened(k.stream(ctx, admin, conv, chatBody(`call: wmi_plans_propose {"title":"T","steps":"1. A","why":"B"}`), 200, nil))
	if r["state"] != "waiting" || r["why"] == "" {
		t.Fatalf("a plan did not ask: %+v", r)
	}
	other, second := k.conv(admin), alert("yolo-2")
	if r = resolve(admin, other, second); r["state"] != "waiting" || resolved(second) {
		t.Fatalf("another conversation: %+v", r)
	}
	if v := last(admin, conv); !v.On || v.Acted != 1 || v.Asked != 1 || v.Method != "password" {
		t.Fatalf("counts: %+v", v)
	}
	var audits int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('ai.yolo.on','ai.mcp.call') AND (action='ai.yolo.on' OR details::text LIKE '%ran in YOLO Mode%')`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("audited %d", audits)
	}

	// The rest of the policy still decides: with the act tier off nothing
	// runs, and nobody can turn it on.
	tier := func(on bool) {
		t.Helper()
		var p map[string]any
		f.decode(f.call(admin, "GET", "/api/ai/policy", nil, 200), &p)
		f.call(admin, "PUT", "/api/ai/policy", map[string]any{"redaction": p["redaction"], "actEnabled": on, "retentionDays": p["retentionDays"], "version": p["version"]}, 200)
	}
	tier(false)
	if r = resolve(admin, conv, second); r != nil || resolved(second) {
		t.Fatalf("with the act tier off: %+v", r)
	}
	begin(admin, conv, 403)
	tier(true)

	// Ending it, the time, the cap, the policy and the kill switch.
	f.call(op, "POST", "/api/ai/yolo/"+s.ID+"/end", nil, 404)
	f.call(admin, "POST", "/api/ai/yolo/"+s.ID+"/end", nil, 200)
	asks := func(why string) {
		t.Helper()
		if v := last(admin, conv); v.On || !strings.Contains(v.EndedWhy, why) {
			t.Fatalf("want ended by %q: %+v", why, v)
		}
		if r := resolve(admin, conv, second); r != nil && r["state"] != "waiting" || resolved(second) {
			t.Fatalf("ended by %q, but: %+v", why, r)
		}
	}
	asks("You ended it")
	id := turnOn(admin, conv)
	_, _ = db.Exec(ctx, `UPDATE ai_yolo SET expires_at=now()-interval '1 second' WHERE id::text=$1`, id)
	asks("time ran out")
	id = turnOn(admin, conv)
	_, _ = db.Exec(ctx, `UPDATE ai_yolo SET spent_micros=cap_micros WHERE id::text=$1`, id)
	asks("spending cap")
	id = turnOn(admin, conv)
	_, _ = db.Exec(ctx, `UPDATE ai_yolo SET session_id='gone' WHERE id::text=$1`, id)
	asks("sign-in")
	turnOn(admin, conv)
	policy(map[string]any{"allowed": false})
	asks("AI Policy")
	policy(nil)
	turnOn(admin, conv)
	f.call(admin, "POST", "/api/ai/kill-switch", map[string]any{"on": true, "reason": "Test"}, 200)
	begin(admin, conv, 403)
	f.call(admin, "POST", "/api/ai/kill-switch", map[string]any{"on": false, "reason": "Test"}, 200)
	asks("kill switch")

	// SSO only: the phrase, a wait and one more confirmation. Groups may be
	// let in; an administrator sees theirs on the list, without its title.
	var g struct{ ID string }
	f.decode(f.call(admin, "POST", "/api/iam/groups", map[string]any{"name": "On-Call"}, 200), &g)
	f.call(admin, "PUT", "/api/iam/groups/"+g.ID+"/members/"+f.ids["inc-operator"], nil, 200)
	policy(map[string]any{"who": "groups", "groups": []string{g.ID}})
	if _, err := db.Exec(ctx, `UPDATE users SET password_hash='' WHERE id::text=$1`, f.ids["inc-operator"]); err != nil {
		t.Fatal(err)
	}
	s = begin(op, opConv, 201)
	if s.Method != "prompts" || s.Steps != 4 {
		t.Fatalf("SSO steps: %+v", s)
	}
	confirm(op, s.ID, agreed, 200)
	confirm(op, s.ID, map[string]any{"step": 3, "phrase": "yes"}, 400)
	confirm(op, s.ID, map[string]any{"step": 3, "phrase": "yolo mode"}, 200)
	confirm(op, s.ID, map[string]any{"step": 4}, 409)
	time.Sleep(3100 * time.Millisecond)
	if s = confirm(op, s.ID, map[string]any{"step": 4}, 200); !s.On {
		t.Fatalf("SSO: %+v", s)
	}
	if r = resolve(op, opConv, second); r["state"] != "done" || !resolved(second) {
		t.Fatalf("SSO on: %+v", r)
	}
	var list []struct{ ID, Username, Title, Method string }
	f.decode(f.call(admin, "GET", "/api/ai/yolo/active", nil, 200), &list)
	if len(list) != 1 || list[0].Username != "inc-operator" || list[0].Title != "" || list[0].Method != "prompts" {
		t.Fatalf("active: %+v", list)
	}
	f.call(admin, "POST", "/api/ai/yolo/"+list[0].ID+"/end", nil, 200)
	if v := last(op, opConv); v.On || !strings.Contains(v.EndedWhy, "inc-admin") {
		t.Fatalf("ended by an administrator: %+v", v)
	}
}
