package server

import (
	"net/http"
	"strings"
	"testing"
)

// tenantRunbooks tries every open Runbooks route as alpha's Owner on what
// bravo and the platform wrote, and the same the other way round: the
// platform's own pages list no tenant's Runbook.
func (f tenancyFixture) tenantRunbooks(cover func(...string), clean func(string, string, []byte), ann, otto, vera, ben *http.Client) {
	t := f.t
	type runbook struct {
		ID      string
		Version int
		Can     []string
	}
	steps := func(words string) map[string]any {
		return map[string]any{"steps": []map[string]any{
			{"id": "look", "kind": "instruction", "title": words + " look"},
			{"id": "ok", "kind": "check", "title": "Is it well?", "answers": []map[string]any{{"label": "Yes", "pass": true}, {"label": "No", "pass": false}}},
			{"id": "who", "kind": "input", "title": "Who", "fields": []map[string]any{{"name": "who", "label": "Who", "type": "text", "required": true}}}}}
	}
	write := func(c *http.Client, name, words string) (b runbook) {
		t.Helper()
		f.decode(f.expect(c, "POST", "/api/runbooks", map[string]any{"name": name, "draft": steps(words)}, nil, 201, ""), &b)
		f.decode(f.expect(c, "POST", "/api/runbooks/"+b.ID+"/publish", map[string]any{"version": b.Version, "changeNote": words}, nil, 200, ""), &b)
		return b
	}
	type run struct {
		ID     string
		Number int
		State  string
	}
	start := func(c *http.Client, id string) (x run) {
		t.Helper()
		f.decode(f.expect(c, "POST", "/api/runbooks/"+id+"/runs", map[string]any{}, nil, 201, ""), &x)
		return x
	}
	// The same name is free in every tenant.
	bravo, platform, alpha := write(ben, "Restart", "bravo-secret"), write(f.admin, "Restart", "platform-secret"), write(ann, "Restart", "alpha")
	bravoRun, platformRun := start(ben, bravo.ID), start(f.admin, platform.ID)
	cover("POST /api/runbooks", "GET /api/runbooks", "GET /api/runbook-runs")
	for _, c := range []*http.Client{ann, otto, vera} {
		for _, p := range []string{"/api/runbooks", "/api/runbooks?deleted=true", "/api/runbook-runs", "/api/runbook-runs?runbook=" + bravo.ID, "/api/runbook-runs?limit=200&workspace="} {
			clean("alpha", "GET "+p, f.expect(c, "GET", p, nil, nil, 200, ""))
		}
	}
	// The platform's lists hold the platform's rows only.
	for _, p := range []string{"/api/runbooks", "/api/runbook-runs"} {
		if body := string(f.expect(f.admin, "GET", p, nil, nil, 200, "")); strings.Contains(body, bravo.ID) || strings.Contains(body, alpha.ID) || !strings.Contains(body, platform.ID) {
			t.Errorf("the platform's %s: %s", p, body)
		}
	}
	f.expect(f.admin, "GET", "/api/runbooks/"+bravo.ID, nil, nil, 404, "")
	f.expect(f.admin, "GET", "/api/runbook-runs/"+bravoRun.ID, nil, nil, 404, "")

	version := map[string]any{"version": 2}
	for _, b := range []runbook{bravo, platform} {
		for _, q := range []struct {
			pattern string
			body    any
		}{
			{"GET /api/runbooks/{id}", nil}, {"PUT /api/runbooks/{id}", map[string]any{"name": "Taken", "version": 2}}, {"DELETE /api/runbooks/{id}", version},
			{"POST /api/runbooks/{id}/restore", version}, {"DELETE /api/runbooks/{id}/draft", version}, {"POST /api/runbooks/{id}/publish", version},
			{"GET /api/runbooks/{id}/versions", nil}, {"GET /api/runbooks/{id}/versions/{version}", nil}, {"POST /api/runbooks/{id}/runs", map[string]any{}},
		} {
			cover(q.pattern)
			method, path, _ := strings.Cut(q.pattern, " ")
			clean("alpha", q.pattern, f.expect(ann, method, strings.NewReplacer("{id}", b.ID, "{version}", "1").Replace(path), q.body, nil, 404, "Runbook not found"))
		}
	}
	for _, id := range []string{bravoRun.ID, platformRun.ID, itoa(bravoRun.Number), "RUN-" + itoa(platformRun.Number)} {
		for _, q := range []string{"GET /api/runbook-runs/{id}", "POST /api/runbook-runs/{id}/steps/{step}/{action}", "POST /api/runbook-runs/{id}/finish", "POST /api/runbook-runs/{id}/abandon"} {
			cover(q)
			method, path, _ := strings.Cut(q, " ")
			var body any
			if method == "POST" {
				body = map[string]any{"note": "x"}
			}
			clean("alpha", q, f.expect(ann, method, strings.NewReplacer("{id}", id, "{step}", "look", "{action}", "done").Replace(path), body, nil, 404, "Run not found"))
		}
	}

	// What a tenant's Runbook holds, and who writes and runs it.
	for _, step := range []map[string]any{
		{"id": "a", "kind": "action", "title": "Run it", "item": "00000000-0000-4000-8000-000000000000"},
		{"id": "a", "kind": "approval", "title": "Ask"},
	} {
		f.expect(ann, "POST", "/api/runbooks", map[string]any{"name": "Reach out", "draft": map[string]any{"steps": []any{step}}}, nil, 400, "Step 1: Runbooks in a tenant have instructions, checks and inputs only")
	}
	f.expect(vera, "POST", "/api/runbooks", map[string]any{"name": "Vera's"}, nil, 403, "")
	f.expect(vera, "POST", "/api/runbooks/"+alpha.ID+"/runs", map[string]any{}, nil, 403, "")
	f.expect(otto, "POST", "/api/runbooks/"+alpha.ID+"/runs", map[string]any{"subjectKind": "environment", "subjectId": bravo.ID}, nil, 400, "Runs in a tenant have no subject")
	mine := start(otto, alpha.ID)
	step := func(id, action string, body map[string]any, status int, message string) {
		t.Helper()
		f.expect(otto, "POST", "/api/runbook-runs/"+mine.ID+"/steps/"+id+"/"+action, body, nil, status, message)
	}
	step("look", "assign", map[string]any{"user": "ben"}, 400, "Unknown user")
	step("look", "assign", map[string]any{"user": "vera"}, 200, "")
	step("look", "done", map[string]any{}, 200, "")
	step("ok", "answer", map[string]any{"answer": "Yes"}, 200, "")
	step("who", "input", map[string]any{"values": map[string]any{"who": "Otto"}}, 200, "")
	f.decode(f.expect(otto, "POST", "/api/runbook-runs/"+mine.ID+"/finish", map[string]any{}, nil, 200, ""), &mine)
	if mine.State != "completed" {
		t.Fatalf("the run ended %q", mine.State)
	}
	// The trail is alpha's, and bravo's run is as it was.
	var here, away int
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE tenant_id=(SELECT id FROM tenants WHERE slug='alpha')),count(*) FILTER (WHERE tenant_id=1) FROM audit WHERE action LIKE 'runbook.%' AND resource=ANY($1)`, []string{mine.ID, alpha.ID}).Scan(&here, &away); err != nil || here < 7 || away != 0 {
		t.Fatalf("the trail has %d entries here and %d on the platform (%v)", here, away, err)
	}
	f.decode(f.expect(ben, "GET", "/api/runbook-runs/"+bravoRun.ID, nil, nil, 200, ""), &bravoRun)
	if bravoRun.State != "running" {
		t.Fatalf("bravo's run is %q", bravoRun.State)
	}
	// What a tenant has no use for does not exist there.
	for _, q := range []string{"GET /api/runbooks/suggest", "PUT /api/runbooks/" + alpha.ID + "/links", "GET /api/runbook-runs/" + mine.ID + "/steps/look/output"} {
		method, path, _ := strings.Cut(q, " ")
		f.expect(ann, method, path, nil, nil, 404, "")
	}
}

func TestTenantRunbooks(t *testing.T) {
	f, _, _, ann, ben := ownServersFixture(t, "tenantrunbooks")
	otto, vera := f.join(ann, "operator", "otto"), f.join(ann, "viewer", "vera")
	f.tenantRunbooks(func(...string) {}, func(_, what string, body []byte) {
		if strings.Contains(string(body), "secret") {
			t.Errorf("%s shows %s", what, body)
		}
	}, ann, otto, vera, ben)
}
