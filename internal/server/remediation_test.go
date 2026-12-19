package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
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

// TestRemediationLifecycle validates discovery to remediation against a
// fixture whose image has a vulnerable package and a fixed version:
// mitigations with residual risk, a denied approval, a review gate, the
// maintenance window gate and its override, a failed backup gate, a
// verified fix with before and after evidence and the backup it relied on,
// recurrence, a failed health check with rollback, a failed rollback, a
// scheduled run, reports (formats, scope, Alerters), AI drafts without
// secrets, server scoping and retention.
func TestRemediationLifecycle(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	vulnerable, fixed, proxy := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("f", 64), "sha256:"+strings.Repeat("b", 64)
	web := &fakeImages{exports: map[string]int{}, names: map[string]string{fixed: "ghcr.io/team/aaaaaaaa:1"}, images: map[string][]string{
		vulnerable: {"openssl@3.0.9-1", "bash@5.2"},
		fixed:      {"openssl@3.0.11-1~deb12u2", "bash@5.2"},
		proxy:      {"busybox@1.36.0"},
	}}
	web.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "ghcr.io/team/aaaaaaaa:1", "ImageID": vulnerable, "State": "running", "Health": "healthy",
			"Ports": []map[string]any{{"PublicPort": 443, "PrivatePort": 443, "Type": "tcp"}}},
		{"Id": strings.Repeat("3", 64), "Names": []string{"/proxy"}, "Image": "busybox:1", "ImageID": proxy, "State": "running"},
	}
	container := func(name string) map[string]any {
		for _, c := range web.containers {
			if c["Names"].([]string)[0] == "/"+name {
				return c
			}
		}
		return nil
	}
	engine := httptest.NewTLSServer(web)
	defer engine.Close()

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{10}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	scanner := &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"bash":    {{Advisory: "TEMP-0841856-B18BAF", Status: "affected", Severity: "LOW", Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"busybox": {{Advisory: "CVE-2022-48174", Fixed: "1.36.1-r1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Ecosystem: "alpine"}},
	}}
	app.Vulns.Scanner = scanner
	app.Vulns.Dir = filepath.Join(dir, "work")
	// Redeploys are the containers and stacks modules' own executions, tested
	// elsewhere; here they change the fixture: a pull brings the fixed image,
	// a redeploy without pulling uses what the reference is tagged as.
	var mu sync.Mutex
	unhealthy, brokenRollback := false, false
	redeploys := []string{}
	app.Vulns.Redeploy = func(ctx context.Context, env environments.Environment, target vulnerabilities.Target, pull bool, out io.Writer) error {
		mu.Lock()
		defer mu.Unlock()
		redeploys = append(redeploys, fmt.Sprintf("%s %s pull=%v", target.Kind, target.Name, pull))
		web.mu.Lock()
		defer web.mu.Unlock()
		c := container(target.Name)
		if pull {
			c["ImageID"] = fixed
			if unhealthy {
				c["Health"] = "unhealthy"
			}
			return nil
		}
		if brokenRollback {
			return errors.New("engine refused")
		}
		c["ImageID"], c["Health"] = web.tags[c["Image"].(string)], "healthy"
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
	// A Claude API stand-in that keeps what it was sent.
	var claudeBodies []string
	var claudeKey string
	claude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		claudeBodies, claudeKey = append(claudeBodies, string(b)), r.Header.Get("x-api-key")
		mu.Unlock()
		if r.URL.Path != "/v1/messages" || r.Header.Get("anthropic-version") != "2023-06-01" {
			w.WriteHeader(400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"content": []map[string]string{{"type": "text", "text": "## Triage\nUpgrade openssl to 3.0.11-1~deb12u2."}}})
	}))
	defer claude.Close()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator, viewer := client(), client(), client()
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
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(b []byte) (string, string) {
		t.Helper()
		job := id(b)
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "fix-admin", "password": "fix-long-password", "setupToken": "setup"}, 200)
	for name, role := range map[string]string{"fix-operator": "operator", "fix-viewer": "viewer"} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": role}, 201)
	}
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "fix-operator", "password": "fix-operator-password"}, 200)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "fix-viewer", "password": "fix-viewer-password"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	shop := id(call(admin, "POST", "/api/environments", map[string]any{"name": "shop", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))

	var o struct {
		Settings  struct{ Version int }
		Mitigated int
		Buckets   map[string]int
		People    []struct{ ID, Username string }
	}
	read := func(c *http.Client) {
		t.Helper()
		o.Buckets = nil
		json.Unmarshal(call(c, "GET", "/api/vulnerabilities", nil, 200), &o)
	}
	read(admin)
	// The windows exclude now: tomorrow only.
	tomorrow := int(time.Now().UTC().Add(24 * time.Hour).Weekday())
	policy := map[string]any{"windows": []map[string]any{{"name": "Nightly", "days": []int{tomorrow}, "start": "02:00", "end": "04:00", "timezone": "UTC"}},
		"remediation": map[string]any{"backupMaxAgeHours": 24, "batchSize": 1, "failureLimit": 2, "healthSeconds": 5, "requireWindow": true},
		"reports":     map[string]any{"weekly": false, "day": 1, "hour": 8, "timezone": "UTC"},
		"ai":          map[string]any{"enabled": true, "model": "claude-opus-5-5", "baseUrl": claude.URL, "apiKey": "sk-ant-test-key-that-must-not-leak"},
		"retention":   map[string]any{"resolvedDays": 30, "scanDays": 30, "decisionDays": 30, "runDays": 30, "draftDays": 30, "reportDays": 30},
		"version":     o.Settings.Version}
	call(admin, "PUT", "/api/vulnerabilities/policy", map[string]any{"windows": []map[string]any{{"name": "x", "days": []int{9}, "start": "02:00", "end": "04:00", "timezone": "UTC"}}, "version": o.Settings.Version}, 400)
	saved := call(admin, "PUT", "/api/vulnerabilities/policy", policy, 200)
	if strings.Contains(string(saved), "sk-ant-test") || !strings.Contains(string(saved), `"hasKey":true`) {
		t.Fatalf("API key returned: %s", saved)
	}
	state, output := wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	if state != "succeeded" {
		t.Fatal(output)
	}
	type finding struct {
		ID, Advisory, Workflow string
		Exception              *struct{ Kind string }
	}
	list := func(c *http.Client, query string) []finding {
		t.Helper()
		var page struct{ Items []finding }
		json.Unmarshal(call(c, "GET", "/api/vulnerabilities/findings"+query, nil, 200), &page)
		return page.Items
	}
	find := func(advisory string) finding {
		for _, f := range list(admin, "?state=all") {
			if f.Advisory == advisory {
				return f
			}
		}
		t.Fatalf("%s not found", advisory)
		return finding{}
	}
	openssl, busybox, temp := find("CVE-2023-5363"), find("CVE-2022-48174"), find("TEMP-0841856-B18BAF")
	events := func(id string) []struct{ Kind, Detail, Actor string } {
		var d struct {
			Events []struct{ Kind, Detail, Actor string }
		}
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/findings/"+id, nil, 200), &d)
		return d.Events
	}

	// A compensating mitigation records residual risk and is not a fix; a
	// denied acceptance changes nothing.
	expires := time.Now().Add(30 * 24 * time.Hour)
	mit := id(call(operator, "POST", "/api/vulnerabilities/exceptions", map[string]any{"kind": "mitigate", "advisory": busybox.Advisory, "scope": "all", "mitigation": "restrict-network",
		"residualRisk": "medium", "justification": "proxy only accepts traffic from the load balancer", "expiresAt": expires}, 200))
	call(admin, "PUT", "/api/vulnerabilities/exceptions/"+mit+"/decision", map[string]any{"approve": true}, 200)
	denied := id(call(operator, "POST", "/api/vulnerabilities/exceptions", map[string]any{"kind": "accept", "advisory": temp.Advisory, "scope": "all", "justification": "low risk", "expiresAt": expires}, 200))
	call(admin, "PUT", "/api/vulnerabilities/exceptions/"+denied+"/decision", map[string]any{"approve": false, "note": "fix it instead"}, 200)
	if f := find(busybox.Advisory); f.Workflow != "mitigated" || f.Exception == nil || f.Exception.Kind != "mitigate" {
		t.Fatalf("mitigation %+v", f)
	}
	if f := find(temp.Advisory); f.Exception != nil || f.Workflow != "new" {
		t.Fatalf("denied approval covered it: %+v", f)
	}
	call(operator, "PUT", "/api/vulnerabilities/findings/"+openssl.ID+"/workflow", map[string]any{"state": "mitigated", "note": "x"}, 400)

	// A plan: rebuild the image, the no-fix finding, the mitigation.
	var plan struct {
		ID    string
		Items []struct{ Action, Target, Detail string }
	}
	json.Unmarshal(call(operator, "POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch shop", "filter": map[string]any{"environment": shop}}, 200), &plan)
	actions := []string{}
	for _, item := range plan.Items {
		actions = append(actions, item.Action+" "+item.Target)
	}
	slices.Sort(actions)
	if !slices.Equal(actions, []string{"mitigated ghcr.io/team/bbbbbbbb:1", "no-fix ghcr.io/team/aaaaaaaa:1", "rebuild-image ghcr.io/team/aaaaaaaa:1"}) {
		t.Fatalf("plan %q", actions)
	}
	runs := "/api/vulnerabilities/plans/" + plan.ID + "/runs"
	call(admin, "POST", runs, map[string]any{"when": "now"}, 409)
	call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{"note": "ok"}, 200)
	call(operator, "POST", runs, map[string]any{"when": "now", "override": "x"}, 403)
	// Outside the maintenance window.
	if msg := string(call(admin, "POST", runs, map[string]any{"when": "now"}, 409)); !strings.Contains(msg, "Outside the maintenance windows; the next starts") {
		t.Fatal(msg)
	}
	type step struct {
		Action, Status, Detail string
		Backup                 *struct{ Policy, RunID string }
		Before, After          []struct{ Name, ImageID, Health string }
		Resolved, Remaining    []string
		Rollback               struct {
			Condition, Result string
			Attempted         bool
		}
	}
	type runView struct {
		Status, Override string
		Steps            []step
		Summary          vulnerabilities.RunSummary
	}
	lastRun := func() runView {
		var list []runView
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &list)
		return list[0]
	}
	executed := func(r runView) step {
		for _, s := range r.Steps {
			if s.Action == "rebuild-image" {
				return s
			}
		}
		t.Fatalf("no executed step: %+v", r)
		return step{}
	}
	// The reason to run outside the windows is part of the plan: setting it
	// returns the plan to draft, to be reviewed again.
	call(admin, "POST", runs, map[string]any{"when": "now", "override": "urgent: CVE in production"}, 409)
	call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/amendment", map[string]any{"override": "urgent: CVE in production"}, 200)
	call(admin, "POST", runs, map[string]any{"when": "now"}, 409)
	call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{"note": "ok"}, 200)
	// The backup gate fails: no backup of shop.
	state, output = wait(call(admin, "POST", runs, map[string]any{"when": "now", "override": "urgent: CVE in production"}, 202))
	if r := lastRun(); state != "failed" || r.Status != "failed" || r.Override != "urgent: CVE in production" || !strings.Contains(executed(r).Detail, "Backup gate on shop: no successful backup") {
		t.Fatalf("%s %+v\n%s", state, r, output)
	}
	if len(redeploys) != 0 {
		t.Fatal("redeployed without a backup")
	}
	// A recent backup of shop; the fix is verified with its evidence.
	owner := o.People[0].ID
	read(admin)
	owner = o.People[slices.IndexFunc(o.People, func(p struct{ ID, Username string }) bool { return p.Username == "fix-admin" })].ID
	policyID, runID := platform.ID(), platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO backup_policies(id,name,environment_id,enabled,definition,owner_id) VALUES($1,'shop nightly',$2,true,'{}',$3)`, policyID, shop, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO backup_runs(id,policy_id,trigger,status,started_at,finished_at) VALUES($1,$2,'manual','succeeded',now()-interval '1 hour',now()-interval '50 minutes')`, runID, policyID); err != nil {
		t.Fatal(err)
	}
	state, output = wait(call(admin, "POST", runs, map[string]any{"when": "now"}, 202))
	r := lastRun()
	s := executed(r)
	if state != "succeeded" || r.Status != "succeeded" || s.Status != "succeeded" || s.Backup == nil || s.Backup.RunID != runID || len(s.Resolved) != 1 || s.Resolved[0] != openssl.ID ||
		s.Before[0].ImageID != vulnerable || s.After[0].ImageID != fixed || !strings.Contains(s.Rollback.Condition, "previous image") {
		t.Fatalf("%s %+v\n%s", state, r, output)
	}
	// Steps with nothing to run say what they wait for: no fix yet, or
	// nothing to run (mitigated).
	skipped, nofix := 0, 0
	for _, x := range r.Steps {
		if x.Status == "skipped" && strings.HasPrefix(x.Detail, "Nothing to run") {
			skipped++
		}
		if x.Status == "no-fix" && x.Action == "no-fix" {
			nofix++
		}
	}
	if skipped != 1 || nofix != 1 || r.Summary.NoFix != 1 || len(r.Summary.NoFixTargets) != 1 {
		t.Fatalf("documented steps %+v %+v", r.Steps, r.Summary)
	}
	if f := find(openssl.Advisory); f.Workflow != "verified" {
		t.Fatalf("not verified: %+v", f)
	}
	if e := events(openssl.ID); e[len(e)-1].Kind != "verified" || !strings.Contains(e[len(e)-1].Detail, "backup shop nightly run "+runID[:8]) || !strings.Contains(e[len(e)-1].Detail, "web "+vulnerable[7:19]+" → "+fixed[7:19]) {
		t.Fatalf("verification evidence %+v", e)
	}
	// Recurrence: the old image comes back and the finding reopens.
	web.mu.Lock()
	container("web")["ImageID"] = vulnerable
	web.mu.Unlock()
	wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	if f := find(openssl.Advisory); f.Workflow != "investigating" {
		t.Fatalf("recurrence %+v", f)
	}
	if e := events(openssl.ID); e[len(e)-1].Kind != "reopened" {
		t.Fatalf("recurrence events %+v", e)
	}
	// An update that leaves the workload unhealthy is rolled back to the
	// previous image, past the gate.
	unhealthy = true
	state, _ = wait(call(admin, "POST", runs, map[string]any{"when": "now"}, 202))
	s = executed(lastRun())
	web.mu.Lock()
	restored := container("web")["ImageID"]
	web.mu.Unlock()
	if state != "failed" || s.Status != "rolled-back" || !s.Rollback.Attempted || s.Rollback.Result != "Restored the previous images" || restored != vulnerable || find(openssl.Advisory).Workflow == "verified" {
		t.Fatalf("rollback %s %+v (web runs %v)", state, s, restored)
	}
	// A rollback that fails is reported as such.
	brokenRollback = true
	wait(call(admin, "POST", runs, map[string]any{"when": "now"}, 202))
	if s = executed(lastRun()); s.Status != "rollback-failed" || !strings.Contains(s.Rollback.Result, "engine refused") {
		t.Fatalf("failed rollback %+v", s)
	}
	unhealthy, brokenRollback = false, false
	web.mu.Lock()
	container("web")["ImageID"], container("web")["Health"] = vulnerable, "healthy"
	web.mu.Unlock()
	// Scheduled for the window: it starts when the window opens.
	read(admin)
	policy["windows"] = []map[string]any{{"name": "Now", "days": []int{0, 1, 2, 3, 4, 5, 6}, "start": "00:00", "end": "23:59", "timezone": "UTC"}}
	policy["version"] = o.Settings.Version
	delete(policy["ai"].(map[string]any), "apiKey")
	call(admin, "PUT", "/api/vulnerabilities/policy", policy, 200)
	var scheduled struct{ ID string }
	json.Unmarshal(call(admin, "POST", runs, map[string]any{"when": "window"}, 200), &scheduled)
	if err = app.Vulns.Check(ctx); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		var run runView
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/runs/"+scheduled.ID, nil, 200), &run)
		if run.Status == "succeeded" {
			break
		}
		if time.Now().After(deadline) || run.Status == "failed" {
			t.Fatalf("scheduled run %+v", run)
		}
	}

	// Reports.
	report := func(c *http.Client, kind, format string, want int) string {
		t.Helper()
		return string(call(c, "GET", "/api/vulnerabilities/reports/"+kind+"?format="+format, nil, want))
	}
	md := report(viewer, "summary", "md", 200)
	for _, want := range []string{"# Weekly summary", "## Evidence freshness", "- shop: scanned", "mitigated, not fixed: 1 (residual risk high 0, medium 1, low 0)", "## Recovery readiness", "- shop: ok"} {
		if !strings.Contains(md, want) {
			t.Fatalf("summary lacks %q:\n%s", want, md)
		}
	}
	if csv := report(viewer, "vulnerabilities", "csv", 200); !strings.HasPrefix(csv, "Priority,Score,Advisory") || !strings.Contains(csv, "TEMP-0841856-B18BAF") || !strings.Contains(csv, busybox.Advisory) || !strings.Contains(csv, ",mitigated,") {
		t.Fatalf("csv:\n%s", csv)
	}
	report(viewer, "backups", "json", 403)
	var backups struct{ Rows [][]string }
	json.Unmarshal([]byte(report(operator, "backups", "json", 200)), &backups)
	if len(backups.Rows) != 1 || backups.Rows[0][1] != "ok" {
		t.Fatalf("backups report %+v", backups)
	}
	var remediation struct{ Rows [][]string }
	json.Unmarshal([]byte(report(viewer, "remediation", "json", 200)), &remediation)
	if len(remediation.Rows) < 5 {
		t.Fatalf("remediation report %+v", remediation)
	}
	report(viewer, "nope", "json", 400)
	call(operator, "POST", "/api/vulnerabilities/reports/summary/send", nil, 403)
	call(admin, "POST", "/api/vulnerabilities/reports/summary/send", nil, 200)
	var alerts []struct{ Type, Title string }
	json.Unmarshal(call(admin, "GET", "/api/alerts?state=all", nil, 200), &alerts)
	if len(alerts) == 0 || alerts[0].Type != "vulnerability_report" || !strings.HasPrefix(alerts[0].Title, "Weekly summary: P1") {
		t.Fatalf("alerts %+v", alerts)
	}

	// AI drafts: grounded in evidence without secrets, reviewed by a person.
	if _, err = db.Exec(ctx, `INSERT INTO backup_repositories(id,name,url,password) VALUES($1,'offsite','/srv/backups',$2)`, platform.ID(), vault.Seal("super-secret-repository-password")); err != nil {
		t.Fatal(err)
	}
	state, output = wait(call(operator, "POST", "/api/vulnerabilities/drafts", map[string]any{"kind": "triage", "subject": openssl.ID}, 202))
	if state != "succeeded" {
		t.Fatal(output)
	}
	wait(call(operator, "POST", "/api/vulnerabilities/drafts", map[string]any{"kind": "runbook", "subject": plan.ID}, 202))
	wait(call(operator, "POST", "/api/vulnerabilities/drafts", map[string]any{"kind": "weekly"}, 202))
	mu.Lock()
	sent := strings.Join(claudeBodies, "\n")
	key := claudeKey
	mu.Unlock()
	if key != "sk-ant-test-key-that-must-not-leak" || len(claudeBodies) != 3 || !strings.Contains(sent, "CVE-2023-5363") || !strings.Contains(sent, `\"model\":\"claude-opus-5-5\"`) && !strings.Contains(sent, `"model":"claude-opus-5-5"`) {
		t.Fatalf("Claude requests (%d) key %q", len(claudeBodies), key)
	}
	for _, secret := range []string{"super-secret-repository-password", "sk-ant-test-key", "fix-long-password"} {
		if strings.Contains(sent, secret) {
			t.Fatalf("%q sent to the AI", secret)
		}
	}
	var drafts []struct{ ID, Kind, Status, Content string }
	json.Unmarshal(call(operator, "GET", "/api/vulnerabilities/drafts", nil, 200), &drafts)
	if len(drafts) != 3 || drafts[2].Status != "draft" || !strings.Contains(drafts[2].Content, "Upgrade openssl") {
		t.Fatalf("drafts %+v", drafts)
	}
	call(viewer, "GET", "/api/vulnerabilities/drafts", nil, 403)
	call(operator, "PUT", "/api/vulnerabilities/drafts/"+drafts[0].ID+"/review", map[string]any{"approve": true}, 403)
	call(admin, "PUT", "/api/vulnerabilities/drafts/"+drafts[0].ID+"/review", map[string]any{"approve": true, "note": "matches what we saw"}, 200)
	call(admin, "PUT", "/api/vulnerabilities/drafts/"+drafts[0].ID+"/review", map[string]any{"approve": true}, 409)

	// Server scoping: a viewer limited to no servers sees nothing.
	read(admin)
	viewerID := o.People[slices.IndexFunc(o.People, func(p struct{ ID, Username string }) bool { return p.Username == "fix-viewer" })].ID
	policy["access"] = map[string][]string{viewerID: {}}
	policy["version"] = o.Settings.Version
	call(admin, "PUT", "/api/vulnerabilities/policy", policy, 200)
	if got := list(viewer, "?state=all"); len(got) != 0 {
		t.Fatalf("scoped viewer sees %+v", got)
	}
	call(viewer, "GET", "/api/vulnerabilities/findings/"+openssl.ID, nil, 404)
	read(viewer)
	if len(o.Buckets) != 0 || o.Mitigated != 0 {
		t.Fatalf("scoped overview %+v", o)
	}
	if md = report(viewer, "summary", "md", 200); strings.Contains(md, "shop") {
		t.Fatalf("scoped report shows shop:\n%s", md)
	}
	if len(list(admin, "?state=all")) == 0 {
		t.Fatal("administrators are never limited")
	}

	// Retention: old resolved findings and gate decisions go.
	if _, err = db.Exec(ctx, `UPDATE vuln_findings SET resolved_at=now()-interval '60 days' WHERE id=$1`, temp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO vuln_gate_decisions(id,at,kind,environment,subject,outcome) VALUES($1,now()-interval '60 days','deployment','shop','old','passed')`, platform.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE vuln_settings SET pruned_at=NULL`); err != nil {
		t.Fatal(err)
	}
	if err = app.Vulns.Check(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM vuln_findings WHERE id=$1)+(SELECT count(*) FROM vuln_gate_decisions WHERE subject='old')`, temp.ID).Scan(&left)
	if left != 0 {
		t.Fatalf("%d old records kept", left)
	}
}
