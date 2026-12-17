package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestPlanArchive covers clearing old remediation plans: archiving several
// at once (skipping plans waiting in Approvals or with a run in progress),
// what an archived plan refuses, restoring, deleting only archived plans
// with a step-up, who may do it, the audit log, and retention archiving
// and deleting plans on its own.
func TestPlanArchive(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "planarchive_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{15}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Vulns.Scanner = &fakeScanner{updated: time.Now()}
	startLeader(t, app)
	srv := httptest.NewServer(app)
	defer srv.Close()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator := client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "archive-admin", "password": "archive-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "archive-operator", "password": "archive-operator-password", "role": "operator"}, 201)
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "archive-operator", "password": "archive-operator-password"}, 200)

	// Plans in every state, made directly: a draft, a reviewed plan whose
	// run finished, a plan waiting in Approvals and one with a scheduled run.
	plan := func(name, status, age string) string {
		t.Helper()
		id := platform.ID()
		if _, err := db.Exec(ctx, `INSERT INTO vuln_plans(id,name,status,created_by,created_at) VALUES($1,$2,$3,'archive-admin',now()-$4::interval)`, id, name, status, age); err != nil {
			t.Fatal(err)
		}
		return id
	}
	runOf := func(planID, status, age string) {
		t.Helper()
		if _, err := db.Exec(ctx, `INSERT INTO vuln_runs(id,plan_id,status,requested_by,created_at,finished_at) VALUES($1,$2,$3,'archive-admin',now()-$4::interval,
 CASE WHEN $3 IN ('succeeded','failed','partial','cancelled') THEN now()-$4::interval END)`, platform.ID(), planID, status, age); err != nil {
			t.Fatal(err)
		}
	}
	draft := plan("Old draft", "draft", "1 day")
	done := plan("Finished", "reviewed", "1 day")
	runOf(done, "succeeded", "1 day")
	pending := plan("Waiting", "pending", "1 day")
	scheduled := plan("Scheduled", "reviewed", "1 day")
	runOf(scheduled, "scheduled", "1 hour")
	missing := platform.ID()

	type planRow struct {
		ID, Status, ArchivedBy string
		ArchivedAt             *time.Time
		LastRun                *struct{ Status string }
	}
	list := func(query string) map[string]planRow {
		t.Helper()
		var rows []planRow
		if err := json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/plans"+query, nil, 200), &rows); err != nil {
			t.Fatal(err)
		}
		out := map[string]planRow{}
		for _, r := range rows {
			out[r.ID] = r
		}
		return out
	}
	if p := list("")[done]; p.LastRun == nil || p.LastRun.Status != "succeeded" {
		t.Fatalf("list shows the latest run: %+v", p)
	}

	// Operators and analysts cannot archive.
	call(operator, "POST", "/api/vulnerabilities/plans/archive", map[string]any{"ids": []string{draft}}, 403)
	call(admin, "POST", "/api/vulnerabilities/plans/archive", map[string]any{"ids": []string{}}, 400)

	var batch struct {
		Done    []string
		Skipped []struct{ ID, Name, Reason string }
	}
	json.Unmarshal(call(admin, "POST", "/api/vulnerabilities/plans/archive", map[string]any{"ids": []string{draft, done, pending, scheduled, missing, draft}}, 200), &batch)
	if len(batch.Done) != 2 || len(batch.Skipped) != 3 {
		t.Fatalf("batch %+v", batch)
	}
	reasons := map[string]string{}
	for _, s := range batch.Skipped {
		reasons[s.ID] = s.Reason
	}
	if !strings.Contains(reasons[pending], "Approvals") || !strings.Contains(reasons[scheduled], "scheduled") || reasons[missing] != "Plan not found" {
		t.Fatalf("skipped %+v", batch.Skipped)
	}
	active, archived := list(""), list("?archived=true")
	if _, ok := active[draft]; ok || len(archived) != 2 || archived[done].ArchivedBy != "archive-admin" || archived[done].ArchivedAt == nil {
		t.Fatalf("active %+v archived %+v", active, archived)
	}
	// The run history stays.
	var runs int
	db.QueryRow(ctx, `SELECT count(*) FROM vuln_runs WHERE plan_id=$1`, done).Scan(&runs)
	if runs != 1 {
		t.Fatalf("%d runs kept", runs)
	}

	// Archived plans do not change or run.
	call(admin, "PUT", "/api/vulnerabilities/plans/"+draft+"/review", map[string]string{"note": "ok"}, 409)
	call(admin, "POST", "/api/vulnerabilities/plans/"+done+"/runs", map[string]any{"when": "now"}, 409)
	call(operator, "POST", "/api/vulnerabilities/plans/"+draft+"/dry-run", nil, 409)
	call(admin, "PUT", "/api/vulnerabilities/plans/"+draft+"/amendment", map[string]any{"procedures": map[string]string{}}, 409)

	// Only archived plans are deleted (a step-up by default, which the
	// administrator's fresh sign-in counts as), taking their runs; the audit
	// log keeps what went.
	call(operator, "DELETE", "/api/vulnerabilities/plans/"+done, nil, 403)
	call(admin, "DELETE", "/api/vulnerabilities/plans/"+pending, nil, 409)
	call(admin, "DELETE", "/api/vulnerabilities/plans/"+draft+"x", nil, 404)
	call(admin, "DELETE", "/api/vulnerabilities/plans/"+done, nil, 200)
	var recorded int
	db.QueryRow(ctx, `SELECT count(*) FROM vuln_runs WHERE plan_id=$1`, done).Scan(&runs)
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='vulnerability.plan.delete' AND resource=$1 AND details->>'name'='Finished' AND (details->>'runs')::int=1`, done).Scan(&recorded)
	if runs != 0 || recorded != 1 {
		t.Fatalf("delete: %d runs left, %d audit entries", runs, recorded)
	}

	// Restore puts a plan back as it was.
	json.Unmarshal(call(admin, "POST", "/api/vulnerabilities/plans/restore", map[string]any{"ids": []string{draft, pending}}, 200), &batch)
	if len(batch.Done) != 1 || batch.Done[0] != draft || len(batch.Skipped) != 1 || batch.Skipped[0].Reason != "Not archived" {
		t.Fatalf("restore %+v", batch)
	}
	if p := list("")[draft]; p.Status != "draft" || p.ArchivedAt != nil {
		t.Fatalf("restored %+v", p)
	}

	// Each plan is in the audit log, refusals with their reason.
	var archivedN, refused, restored int
	db.QueryRow(ctx, `SELECT count(*) FILTER(WHERE action='vulnerability.plan.archive' AND outcome='success'),
 count(*) FILTER(WHERE action='vulnerability.plan.archive' AND outcome='refused' AND details->>'reason' LIKE '%Approvals%'),
 count(*) FILTER(WHERE action='vulnerability.plan.restore' AND outcome='success') FROM audit`).Scan(&archivedN, &refused, &restored)
	if archivedN != 2 || refused != 1 || restored != 1 {
		t.Fatalf("audit: %d archived, %d refused, %d restored", archivedN, refused, restored)
	}

	// Retention: plans with nothing happening for planArchiveDays are
	// archived (not plans waiting or reviewed and never run), and plans
	// archived for planDeleteDays go with their runs.
	var policy map[string]any
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/policy", nil, 200), &policy)
	retention := policy["retention"].(map[string]any)
	retention["planArchiveDays"], retention["planDeleteDays"] = 30, 90
	call(admin, "PUT", "/api/vulnerabilities/policy", policy, 200)
	stale := plan("Stale draft", "draft", "40 days")
	ran := plan("Ran long ago", "reviewed", "60 days")
	runOf(ran, "failed", "45 days")
	waiting := plan("Approved, not run", "reviewed", "60 days")
	oldPending := plan("Old pending", "pending", "60 days")
	recent := plan("Recent", "draft", "5 days")
	gone := plan("Archived long ago", "draft", "200 days")
	runOf(gone, "succeeded", "200 days")
	if _, err = db.Exec(ctx, `UPDATE vuln_plans SET archived_at=now()-interval '100 days',archived_by='archive-admin' WHERE id=$1`, gone); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE vuln_settings SET pruned_at=NULL`); err != nil {
		t.Fatal(err)
	}
	if err = app.Vulns.Check(ctx); err != nil {
		t.Fatal(err)
	}
	archived = list("?archived=true")
	for _, id := range []string{stale, ran} {
		if archived[id].ArchivedBy != "system" {
			t.Fatalf("%s not archived by retention: %+v", id, archived)
		}
	}
	for _, id := range []string{waiting, oldPending, recent, gone} {
		if _, ok := archived[id]; ok {
			t.Fatalf("%s archived: %+v", id, archived[id])
		}
	}
	var left, deleted int
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM vuln_plans WHERE id=$1)+(SELECT count(*) FROM vuln_runs WHERE plan_id=$1)`, gone).Scan(&left)
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='vulnerability.plan.delete' AND actor='system' AND resource=$1`, gone).Scan(&deleted)
	if left != 0 || deleted != 1 {
		t.Fatalf("archived plan: %d rows left, %d audit entries", left, deleted)
	}
}
