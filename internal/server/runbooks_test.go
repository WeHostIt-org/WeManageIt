package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/runbooks"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestRunbooks covers Runbooks end to end through the API: drafts,
// publishing and versions, workspace roles, links and incident
// suggestions, a run attached to an incident with every step kind, stale
// writes, retries, pass-when, approvals, the responder exception, the
// timeline, and deleting and restoring. Run steps start through a fake
// starter, so no runtime is needed; the run access check is the real one.
func TestRunbooks(t *testing.T) {
	// Run steps: record what would run, and say how it ended. The hooks are
	// set before the background Reconcile loop starts, which reads them.
	var mu sync.Mutex
	started := []map[string]any{}
	outcomes := map[string]string{}
	f := newIncidentFixtureWith(t, func(app *App) {
		app.Runbooks.Prepare = func(ctx context.Context, kind, id string, args map[string]any) (runbooks.Starter, error) {
			return func(ctx context.Context, tx pgx.Tx, u platform.User) (string, string, error) {
				mu.Lock()
				defer mu.Unlock()
				job := platform.ID()
				started = append(started, map[string]any{"kind": kind, "id": id, "args": args, "user": u.Username, "job": job})
				return job, "job:" + job, nil
			}, nil
		}
		app.Runbooks.Outcome = func(ctx context.Context, ref string) (string, string, json.RawMessage) {
			mu.Lock()
			defer mu.Unlock()
			result, ok := outcomes[ref]
			if !ok {
				return "", "", nil
			}
			return "succeeded", "", json.RawMessage(result)
		}
		app.Runbooks.Output = func(ctx context.Context, job string) string { return "restarted [REDACTED]\n" }
	})
	db := f.app.Runbooks.DB
	for name, role := range map[string]string{"inc-operator": "operator", "inc-viewer": "viewer"} {
		if _, err := db.Exec(f.ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1,$2,$3,'test')`, workspaces.DefaultID, f.ids[name], role); err != nil {
			t.Fatal(err)
		}
	}
	var action struct {
		ID string `json:"id"`
	}
	f.decode(f.call(f.admin, "POST", "/api/actions", map[string]any{"name": "Restart service", "script": "export async function main() { return { ok: true } }"}, 200), &action)

	steps := []map[string]any{
		{"id": "look", "kind": "instruction", "title": "Open the dashboard", "body": "Check **latency**.", "section": "Diagnose"},
		{"id": "healthy", "kind": "check", "title": "Is the database up?", "answers": []map[string]any{{"label": "Yes", "pass": true}, {"label": "No", "pass": false}}, "onFail": "Page the database team."},
		{"id": "details", "kind": "input", "title": "Record the ticket", "fields": []map[string]any{{"name": "ticket", "label": "Ticket", "type": "text", "required": true}, {"name": "token", "label": "API token", "type": "secret"}}},
		{"id": "restart", "kind": "action", "title": "Restart the service", "section": "Fix", "item": action.ID, "arguments": map[string]any{"ticket": "{{inputs.ticket}}", "server": "{{subject.id}}", "note": "INC-{{incident.number}}"}, "passWhen": "result.ok === true"},
		{"id": "signoff", "kind": "approval", "title": "Approve closing", "roles": []string{"admin"}},
	}
	// Validation and roles.
	f.call(f.viewer, "POST", "/api/runbooks", map[string]any{"name": "Database Down", "draft": map[string]any{"steps": steps}}, 403)
	f.call(f.admin, "POST", "/api/runbooks", map[string]any{"name": "Bad", "draft": map[string]any{"steps": []map[string]any{{"id": "a", "kind": "action", "title": "x", "item": action.ID, "arguments": map[string]any{"x": "{{inputs.nope}}"}}}}}, 400)
	f.call(f.admin, "POST", "/api/runbooks", map[string]any{"name": "Bad", "draft": map[string]any{"steps": []map[string]any{{"id": "a", "kind": "check", "title": "x", "answers": []map[string]any{{"label": "No", "pass": false}, {"label": "Nope"}}}}}}, 400)
	var b runbooks.Runbook
	b = decodeRunbook(f, f.call(f.admin, "POST", "/api/runbooks", map[string]any{"name": "Database Down", "description": "When the shop database stops", "draft": map[string]any{"steps": steps}}, 201))
	f.call(f.admin, "POST", "/api/runbooks", map[string]any{"name": "database down"}, 409)
	if b.Published != 0 || b.Draft == nil || len(b.Draft.Steps) != 5 || !strings.Contains(strings.Join(b.Can, ","), "edit") {
		t.Fatalf("created %+v", b)
	}
	f.call(f.operator, "POST", "/api/runbooks/"+b.ID+"/runs", map[string]any{}, 409)
	f.call(f.operator, "POST", "/api/runbooks/"+b.ID+"/publish", map[string]any{"version": b.Version}, 403)
	f.call(f.admin, "POST", "/api/runbooks/"+b.ID+"/publish", map[string]any{"version": b.Version + 5}, 409)
	b = decodeRunbook(f, f.call(f.admin, "POST", "/api/runbooks/"+b.ID+"/publish", map[string]any{"version": b.Version, "changeNote": "First version"}, 200))
	if b.Published != 1 || b.Draft != nil || b.Definition == nil {
		t.Fatalf("published %+v", b)
	}
	var versions []runbooks.Version
	f.decode(f.call(f.viewer, "GET", "/api/runbooks/"+b.ID+"/versions", nil, 200), &versions)
	if len(versions) != 1 || versions[0].ChangeNote != "First version" || versions[0].PublishedBy != "inc-admin" {
		t.Fatalf("versions %+v", versions)
	}
	f.call(f.admin, "PUT", "/api/runbooks/"+b.ID+"/links", map[string]any{"links": []map[string]string{{"kind": "nope", "ref": "x"}}}, 400)
	b = decodeRunbook(f, f.call(f.admin, "PUT", "/api/runbooks/"+b.ID+"/links", map[string]any{"links": []map[string]string{{"kind": "environment", "ref": f.env}, {"kind": "alert-type", "ref": "uptime.down"}}}, 200))
	if len(b.Links) != 2 {
		t.Fatalf("links %+v", b.Links)
	}

	// An incident on the linked Server suggests it.
	var inc incidents.Incident
	f.decode(f.call(f.operator, "POST", "/api/incidents", map[string]any{"title": "Shop down", "severity": 2, "resources": []map[string]string{{"kind": "server", "id": f.env}}}, 201), &inc)
	var detail struct {
		SuggestedRunbooks []runbooks.Suggestion `json:"suggestedRunbooks"`
	}
	f.decode(f.call(f.operator, "GET", "/api/incidents/"+inc.ID, nil, 200), &detail)
	if len(detail.SuggestedRunbooks) != 1 || detail.SuggestedRunbooks[0].RunbookID != b.ID || detail.SuggestedRunbooks[0].Reason != "Server on this incident" {
		t.Fatalf("suggested %+v", detail.SuggestedRunbooks)
	}

	// The run.
	f.call(f.viewer, "POST", "/api/runbooks/"+b.ID+"/runs", map[string]any{}, 403)
	var run runbooks.Run
	run = decodeRun(f, f.call(f.operator, "POST", "/api/runbooks/"+b.ID+"/runs", map[string]any{"subjectKind": "environment", "subjectId": f.env, "incident": "INC-" + strconv.FormatInt(inc.Number, 10)}, 201))
	if run.Incident == nil || run.Subject == nil || run.Subject.Name != "prod" || len(run.Steps) != 5 || run.Version != 1 || !strings.Contains(run.Title, "Database Down") {
		t.Fatalf("run %+v", run)
	}
	step := func(c *http.Client, id, action string, body map[string]any, want int) runbooks.Run {
		t.Helper()
		body["rev"] = run.Rev
		var out runbooks.Run
		data := f.call(c, "POST", "/api/runbook-runs/"+run.ID+"/steps/"+id+"/"+action, body, want)
		if want == 200 {
			f.decode(data, &out)
			run = out
		}
		return out
	}
	stateOf := func(r runbooks.Run, id string) runbooks.RunStep {
		for _, s := range r.Steps {
			if s.StepID == id {
				return s
			}
		}
		t.Fatalf("no step %s", id)
		return runbooks.RunStep{}
	}
	// A viewer who is not a responder reads but does not act.
	f.call(f.viewer, "GET", "/api/runbook-runs/"+strconv.FormatInt(run.Number, 10), nil, 200)
	step(f.viewer, "look", "done", map[string]any{}, 403)
	step(f.operator, "look", "done", map[string]any{"note": "p99 is 4 s"}, 200)
	stale := run.Rev - 1
	f.call(f.operator, "POST", "/api/runbook-runs/"+run.ID+"/steps/healthy/answer", map[string]any{"rev": stale, "answer": "Yes"}, 409)
	step(f.operator, "healthy", "answer", map[string]any{"answer": "Maybe"}, 400)
	if s := stateOf(step(f.operator, "healthy", "answer", map[string]any{"answer": "No"}, 200), "healthy"); s.State != "failed" {
		t.Fatalf("failing answer %+v", s)
	}
	step(f.operator, "healthy", "retry", map[string]any{}, 200)
	if s := stateOf(step(f.operator, "healthy", "answer", map[string]any{"answer": "Yes"}, 200), "healthy"); s.State != "done" || len(s.Attempts) != 1 || s.Attempt != 1 {
		t.Fatalf("retried check %+v", s)
	}
	step(f.operator, "details", "input", map[string]any{"values": map[string]any{"token": "x"}}, 400)
	step(f.operator, "details", "input", map[string]any{"values": map[string]any{"ticket": "OPS-7", "token": "hunter2 is my password"}}, 400)
	step(f.operator, "details", "input", map[string]any{"values": map[string]any{"ticket": "OPS-7", "token": "shop-api-token"}}, 200)
	if run.Inputs["ticket"] != "OPS-7" || run.Inputs["token"] != "shop-api-token" {
		t.Fatalf("inputs %+v", run.Inputs)
	}

	// Run step: arguments resolve; pass-when fails, then a retry passes.
	step(f.operator, "restart", "run", map[string]any{}, 200)
	mu.Lock()
	first := started[0]
	args := first["args"].(map[string]any)
	if first["user"] != "inc-operator" || first["id"] != action.ID || args["ticket"] != "OPS-7" || args["server"] != f.env || args["note"] != "INC-"+strconv.FormatInt(inc.Number, 10) {
		mu.Unlock()
		t.Fatalf("started %+v", first)
	}
	outcomes["job:"+first["job"].(string)] = `{"ok":false}`
	mu.Unlock()
	f.app.Runbooks.Reconcile(f.ctx)
	run = decodeRun(f, f.call(f.operator, "GET", "/api/runbook-runs/"+run.ID, nil, 200))
	if s := stateOf(run, "restart"); s.State != "failed" || !strings.Contains(s.Message, "does not pass") || s.Output != "restarted [REDACTED]\n" {
		t.Fatalf("failed pass-when %+v", s)
	}
	step(f.operator, "restart", "run", map[string]any{}, 200)
	mu.Lock()
	outcomes["job:"+started[1]["job"].(string)] = `{"ok":true}`
	mu.Unlock()
	f.app.Runbooks.Reconcile(f.ctx)
	run = decodeRun(f, f.call(f.operator, "GET", "/api/runbook-runs/"+run.ID, nil, 200))
	if s := stateOf(run, "restart"); s.State != "done" || len(s.Attempts) != 1 {
		t.Fatalf("passed %+v", s)
	}
	var out map[string]string
	f.decode(f.call(f.viewer, "GET", "/api/runbook-runs/"+run.ID+"/steps/restart/output", nil, 200), &out)
	if out["output"] != "restarted [REDACTED]\n" {
		t.Fatalf("output %+v", out)
	}

	// Approval: the operator asks; only an administrator approves.
	f.call(f.operator, "POST", "/api/runbook-runs/"+run.ID+"/finish", map[string]any{}, 409)
	s := stateOf(step(f.operator, "signoff", "approval", map[string]any{"note": "All clear"}, 200), "signoff")
	if s.State != "waiting" || s.ApprovalID == "" {
		t.Fatalf("approval %+v", s)
	}
	f.call(f.operator, "POST", "/api/approvals/"+s.ApprovalID+"/approve", map[string]any{}, 403)
	f.call(f.admin, "POST", "/api/approvals/"+s.ApprovalID+"/approve", map[string]any{}, 200)
	run = decodeRun(f, f.call(f.operator, "GET", "/api/runbook-runs/"+run.ID, nil, 200))
	if s := stateOf(run, "signoff"); s.State != "done" || s.Actor != "inc-admin" {
		t.Fatalf("approved %+v", s)
	}
	run = decodeRun(f, f.call(f.operator, "POST", "/api/runbook-runs/"+run.ID+"/finish", map[string]any{"rev": run.Rev, "note": "Back up"}, 200))
	if run.State != "completed" || run.Progress.Done != 5 {
		t.Fatalf("finished %+v", run)
	}
	step(f.operator, "look", "done", map[string]any{}, 409)

	// The incident's timeline has the run.
	var timeline incidents.TimelinePage
	f.decode(f.call(f.operator, "GET", "/api/incidents/"+inc.ID+"/timeline", nil, 200), &timeline)
	kinds := map[string]int{}
	for _, item := range timeline.Items {
		if strings.HasPrefix(item.Kind, "runbook.") {
			kinds[item.Kind]++
			if !strings.HasPrefix(item.Link, "#runbook-run/") {
				t.Fatalf("timeline link %+v", item)
			}
		}
	}
	if kinds["runbook.start"] != 1 || kinds["runbook.finish"] != 1 || kinds["runbook.step"] < 6 {
		t.Fatalf("timeline %v", kinds)
	}

	// Responders on the incident do manual steps even as viewers, but
	// not Run steps.
	run = decodeRun(f, f.call(f.operator, "POST", "/api/runbooks/"+b.ID+"/runs", map[string]any{"incident": inc.ID}, 201))
	f.call(f.operator, "POST", "/api/incidents/"+inc.ID+"/responders", map[string]any{"userId": f.ids["inc-viewer"], "role": "responder"}, 200)
	step(f.viewer, "look", "done", map[string]any{}, 200)
	step(f.viewer, "restart", "run", map[string]any{}, 403)
	step(f.viewer, "healthy", "skip", map[string]any{}, 400)
	step(f.viewer, "healthy", "skip", map[string]any{"note": "Checked by the DBA"}, 200)
	f.call(f.viewer, "POST", "/api/runbook-runs/"+run.ID+"/abandon", map[string]any{"note": "x"}, 403)
	f.call(f.operator, "POST", "/api/runbook-runs/"+run.ID+"/abandon", map[string]any{}, 400)
	run = decodeRun(f, f.call(f.operator, "POST", "/api/runbook-runs/"+run.ID+"/abandon", map[string]any{"note": "Duplicate"}, 200))
	if run.State != "abandoned" {
		t.Fatalf("abandoned %+v", run)
	}

	// Deleting keeps the Runbook and its runs; restoring brings it back.
	b = decodeRunbook(f, f.call(f.admin, "GET", "/api/runbooks/"+b.ID, nil, 200))
	b = decodeRunbook(f, f.call(f.admin, "DELETE", "/api/runbooks/"+b.ID, map[string]any{"version": b.Version}, 200))
	if b.DeletedAt == nil {
		t.Fatal("not deleted")
	}
	f.call(f.operator, "POST", "/api/runbooks/"+b.ID+"/runs", map[string]any{}, 409)
	var list []runbooks.Runbook
	f.decode(f.call(f.viewer, "GET", "/api/runbooks", nil, 200), &list)
	if len(list) != 0 {
		t.Fatalf("deleted listed %+v", list)
	}
	var runs runbooks.RunList
	f.decode(f.call(f.viewer, "GET", "/api/runbook-runs?runbook="+b.ID, nil, 200), &runs)
	if len(runs.Runs) != 2 {
		t.Fatalf("runs kept %d", len(runs.Runs))
	}
	b = decodeRunbook(f, f.call(f.admin, "POST", "/api/runbooks/"+b.ID+"/restore", map[string]any{"version": b.Version}, 200))
	f.decode(f.call(f.viewer, "GET", "/api/runbooks", nil, 200), &list)
	if len(list) != 1 || list[0].LastRun == nil || list[0].Can == nil || len(list[0].Can) != 0 {
		t.Fatalf("restored %+v", list)
	}
	var audits int
	_ = db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'runbook.%'`).Scan(&audits)
	if audits < 15 {
		t.Fatalf("audit entries %d", audits)
	}
	var leaked int
	_ = db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='runbook.run.step' AND details::text LIKE '%OPS-7%'`).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("input values in the audit trail")
	}
}

// decodeRunbook and decodeRun decode into fresh values, so fields left
// out of a response are not kept from an earlier one.
func decodeRunbook(f *incidentFixture, data []byte) runbooks.Runbook {
	var b runbooks.Runbook
	f.decode(data, &b)
	return b
}

func decodeRun(f *incidentFixture, data []byte) runbooks.Run {
	var run runbooks.Run
	f.decode(data, &run)
	return run
}
