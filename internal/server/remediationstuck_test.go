package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestRemediationStuckRecreate covers a redeploy that does not finish: it
// fails once the step's time is up, saying so, and the rollback gets time
// of its own; the run ends failed rather than cancelled by the execution
// timeout. A redeploy that recreates a container on its own removes the
// original it kept stopped once the step is healthy. A run whose execution
// ended without finishing it (Core restarted) is finished on read.
func TestRemediationStuckRecreate(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	vulnerable, fixed := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("f", 64)
	engine := &fakeImages{exports: map[string]int{}, names: map[string]string{vulnerable: "ccc/web:1", fixed: "ccc/web:1"},
		images: map[string][]string{vulnerable: {"openssl@3.0.9-1"}, fixed: {"openssl@3.0.11-1~deb12u2"}},
		containers: []map[string]any{
			{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "ccc/web:1", "ImageID": vulnerable, "State": "running"},
		}}
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_stuck_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{12}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
	}}
	app.Vulns.Dir = filepath.Join(t.TempDir(), "work")
	app.Vulns.StepTime = 2 * time.Second
	var mu sync.Mutex
	hang := true
	var ignore chan struct{}
	calls, removed := []string{}, []string{}
	app.Vulns.Redeploy = func(ctx context.Context, env environments.Environment, target vulnerabilities.Target, pull bool, out io.Writer) error {
		mu.Lock()
		stuck := hang && pull
		deaf := ignore
		mu.Unlock()
		if deaf != nil && pull {
			// A deploy that does not stop when asked.
			<-deaf
		}
		if stuck {
			// Compose up waiting on health checks that never pass.
			<-ctx.Done()
			mu.Lock()
			calls = append(calls, "deploy timed out")
			mu.Unlock()
			return ctx.Err()
		}
		mu.Lock()
		if ctx.Err() != nil {
			calls = append(calls, "redeploy with no time left")
		} else if pull {
			calls = append(calls, "deploy")
		} else {
			calls = append(calls, "rollback")
		}
		mu.Unlock()
		if !pull {
			return nil
		}
		// The original is kept stopped as a backup, as container.replace does.
		engine.mu.Lock()
		defer engine.mu.Unlock()
		for _, c := range engine.containers {
			if c["Names"].([]string)[0] == "/"+target.Name {
				c["Names"], c["State"] = []string{"/wmi-backup-0123456789ab"}, "exited"
			}
		}
		engine.containers = append(engine.containers, map[string]any{"Id": strings.Repeat("2", 64), "Names": []string{"/" + target.Name}, "Image": "ccc/web:1", "ImageID": fixed, "State": "running"})
		return nil
	}
	app.Vulns.RemoveContainer = func(_ context.Context, _, name string) error {
		mu.Lock()
		removed = append(removed, name)
		mu.Unlock()
		engine.mu.Lock()
		defer engine.mu.Unlock()
		engine.containers = slices.DeleteFunc(engine.containers, func(c map[string]any) bool { return c["Names"].([]string)[0] == "/"+name })
		return nil
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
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
	idOf := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(b []byte) (string, string) {
		t.Helper()
		job := idOf(b)
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "stuck-admin", "password": "stuck-long-password", "setupToken": "setup"}, 200)
	docker := httptest.NewTLSServer(engine)
	defer docker.Close()
	cert := docker.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	env := idOf(call("POST", "/api/environments", map[string]any{"name": "netsec01", "endpoint": docker.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": env}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	var o struct{ Settings struct{ Version int } }
	json.Unmarshal(call("GET", "/api/vulnerabilities", nil, 200), &o)
	call("PUT", "/api/vulnerabilities/policy", map[string]any{
		"remediation": map[string]any{"backupMaxAgeHours": 0, "batchSize": 1, "failureLimit": 1, "healthSeconds": 5, "stepMinutes": 1},
		"version":     o.Settings.Version}, 400)
	call("PUT", "/api/vulnerabilities/policy", map[string]any{
		"remediation": map[string]any{"backupMaxAgeHours": 0, "batchSize": 1, "failureLimit": 1, "healthSeconds": 5, "stepMinutes": 45},
		"version":     o.Settings.Version}, 200)
	var plan struct {
		ID    string
		Items []vulnerabilities.PlanItem
	}
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch netsec01", "filter": map[string]any{"environment": env}}, 200), &plan)
	step := slices.IndexFunc(plan.Items, func(i vulnerabilities.PlanItem) bool { return i.Action == "rebuild-image" })
	if step < 0 {
		t.Fatalf("plan %+v", plan.Items)
	}
	call("PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 200)
	type runView struct {
		ID, Status, JobID string
		Steps             []vulnerabilities.StepResult
	}
	lastRun := func() runView {
		var list []runView
		json.Unmarshal(call("GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &list)
		return list[0]
	}

	// The deploy hangs: the step fails after its time and says so, and the
	// rollback has time of its own.
	began := time.Now()
	state, output := wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	r := lastRun()
	s := r.Steps[step]
	mu.Lock()
	got := slices.Clone(calls)
	mu.Unlock()
	if state != "failed" || r.Status != "failed" || s.Status != "failed" || !strings.Contains(s.Detail, "timed out after 2s, the policy's step time") ||
		!s.Rollback.Attempted || s.Rollback.Result != "Restored the previous images" || !slices.Equal(got, []string{"deploy timed out", "rollback"}) ||
		strings.Contains(output, "Execution stopped or timed out") || time.Since(began) > time.Minute {
		t.Fatalf("%s %s %+v %q\n%s", state, r.Status, s, got, output)
	}

	// A redeploy that keeps the original stopped removes it once healthy.
	mu.Lock()
	hang = false
	mu.Unlock()
	state, output = wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	r = lastRun()
	mu.Lock()
	gone := slices.Clone(removed)
	mu.Unlock()
	if state != "succeeded" || r.Steps[step].Status != "succeeded" || !slices.Equal(gone, []string{"wmi-backup-0123456789ab"}) {
		t.Fatalf("%s %+v removed %q\n%s", state, r.Steps[step], gone, output)
	}

	// Core restarted during a run: its execution failed and the run was
	// left running, with the step in progress never recorded.
	r.Steps[step].Status, r.Steps[step].Detail = "skipped", ""
	steps, _ := json.Marshal(r.Steps)
	if _, err = db.Exec(ctx, `UPDATE vuln_runs SET status='running',finished_at=NULL,steps=$2 WHERE id::text=$1`, r.ID, steps); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE jobs SET state='failed',interrupted=true,finished_at=now()-interval '5 minutes' WHERE id::text=$1`, r.JobID); err != nil {
		t.Fatal(err)
	}
	if r = lastRun(); r.Status != "failed" || r.Steps[step].Status != "stopped" || !strings.HasPrefix(r.Steps[step].Detail, "Not finished: the run's execution ended") {
		t.Fatalf("reconciled %+v", r)
	}
	// A run whose execution is still running is left alone.
	if _, err = db.Exec(ctx, `UPDATE vuln_runs SET status='running' WHERE id::text=$1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE jobs SET state='running',finished_at=NULL WHERE id::text=$1`, r.JobID); err != nil {
		t.Fatal(err)
	}
	if r = lastRun(); r.Status != "running" {
		t.Fatalf("running %+v", r)
	}
	db.Exec(ctx, `UPDATE jobs SET state='failed',finished_at=now() WHERE id::text=$1`, r.JobID)

	// Core stopped during a step of a run recorded with step markers: reading
	// it leaves it to the watcher, which goes on with it as its requester.
	// The step that was running is not run again but marked for checking, and
	// the run needs a person instead of failing.
	inflight := time.Now()
	r.Steps[step].Status, r.Steps[step].Detail, r.Steps[step].StartedAt = "running", "", &inflight
	steps, _ = json.Marshal(r.Steps)
	if _, err = db.Exec(ctx, `UPDATE vuln_runs SET status='running',finished_at=NULL,steps=$2 WHERE id::text=$1`, r.ID, steps); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE jobs SET state='failed',interrupted=true,cancel_requested=false,finished_at=now() WHERE id::text=$1`, r.JobID); err != nil {
		t.Fatal(err)
	}
	if r = lastRun(); r.Status != "running" {
		t.Fatalf("read resumed %+v", r)
	}
	mu.Lock()
	before := len(calls)
	mu.Unlock()
	if err = app.Vulns.ReconcileRuns(ctx); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline) && (r.Status == "running" || r.Status == "queued"); time.Sleep(100 * time.Millisecond) {
		r = lastRun()
	}
	mu.Lock()
	after := len(calls)
	mu.Unlock()
	if r.Status != "needs-you" || r.Steps[step].Status != "interrupted" || !strings.HasPrefix(r.Steps[step].Detail, "Core stopped while this step ran") || after != before {
		t.Fatalf("resumed %+v, redeploys %d → %d", r, before, after)
	}
	var audited bool
	_ = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM audit WHERE action='vulnerability.remediation.resume' AND resource=$1)`, r.ID).Scan(&audited)
	if !audited {
		t.Fatal("no resume audit entry")
	}

	// A run a person cancelled is not resumed: it fails, the step it was
	// running marked for checking.
	r.Steps[step].Status, r.Steps[step].Detail = "running", ""
	steps, _ = json.Marshal(r.Steps)
	db.Exec(ctx, `UPDATE vuln_runs SET status='running',finished_at=NULL,steps=$2 WHERE id::text=$1`, r.ID, steps)
	db.Exec(ctx, `UPDATE jobs SET state='cancelled',interrupted=true,cancel_requested=true,finished_at=now()-interval '5 minutes' WHERE id::text=$1`, r.JobID)
	if err = app.Vulns.ReconcileRuns(ctx); err != nil {
		t.Fatal(err)
	}
	if r = lastRun(); r.Status != "failed" || r.Steps[step].Status != "interrupted" {
		t.Fatalf("cancelled %+v", r)
	}

	// A step that cannot be recorded as running does not start: a restart
	// would otherwise see it as not started and run it again.
	if _, err = db.Exec(ctx, `CREATE FUNCTION refuse_running() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM jsonb_array_elements(NEW.steps) e WHERE e->>'status'='running') THEN RAISE EXCEPTION 'database unavailable'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER refuse_running BEFORE UPDATE ON vuln_runs FOR EACH ROW EXECUTE FUNCTION refuse_running();`); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	before = len(calls)
	mu.Unlock()
	state, output = wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	mu.Lock()
	after = len(calls)
	mu.Unlock()
	if r = lastRun(); state != "failed" || after != before || r.Steps[step].Status != "pending" || !strings.Contains(output, "could not record it as running") {
		t.Fatalf("unrecorded step %s, redeploys %d → %d, %+v\n%s", state, before, after, r.Steps[step], output)
	}
	if _, err = db.Exec(ctx, `DROP TRIGGER refuse_running ON vuln_runs`); err != nil {
		t.Fatal(err)
	}

	// A stalled step that does not stop when asked is left behind: the run
	// ends with it to check, but its execution (and the plan's lock) lasts
	// until the step has returned, so nothing else changes the server
	// meanwhile.
	engine.mu.Lock()
	engine.containers = []map[string]any{{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "ccc/web:1", "ImageID": vulnerable, "State": "running"}}
	engine.mu.Unlock()
	if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": env}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch netsec01 again", "filter": map[string]any{"environment": env}}, 200), &plan)
	if step = slices.IndexFunc(plan.Items, func(i vulnerabilities.PlanItem) bool {
		return i.Action == "rebuild-image" || i.Action == "use-fixed-image"
	}); step < 0 {
		t.Fatalf("plan %+v", plan.Items)
	}
	call("PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 200)
	release := make(chan struct{})
	mu.Lock()
	ignore = release
	mu.Unlock()
	app.Vulns.StallTime, app.Vulns.StopGrace = time.Second, 200*time.Millisecond
	job := idOf(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if r = lastRun(); r.Status != "running" && r.Status != "queued" {
			break
		}
	}
	var j struct{ State, Output string }
	json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
	if r.Steps[step].Status != "interrupted" || !strings.Contains(r.Steps[step].Detail, "did not stop when asked") || j.State != "running" {
		close(release)
		t.Fatalf("left behind: job %s, %+v", j.State, r.Steps[step])
	}
	close(release)
	if state, output = wait([]byte(`{"id":"` + job + `"}`)); !strings.Contains(output, "Waiting for the stalled step to end") {
		t.Fatalf("after release %s\n%s", state, output)
	}
	app.Vulns.StallTime, app.Vulns.StopGrace = 0, 0
}
