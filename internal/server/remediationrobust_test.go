package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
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

// TestRemediationUnmanaged runs a plan on a server whose containers are
// partly managed elsewhere: a Compose project that is not a saved Stack is
// excluded when the plan is made (pangolin), or, when the scan did not
// record its project, left to a person at run time (komodo) without
// failing the run, and the canary moves on to the first step that changes
// something. A person excludes a step with a reason; that keeps the
// review, and undoing it needs a new review, by someone else with four
// eyes.
func TestRemediationUnmanaged(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	id := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	fixed := id("f")
	engine := &fakeImages{exports: map[string]int{},
		names:  map[string]string{id("a"): "aaa/postgres-documentdb:latest", id("b"): "bbb/pangolin:ee-latest", id("c"): "ccc/web:1", id("d"): "ddd/api:1", fixed: "ccc/web:2"},
		images: map[string][]string{id("a"): {"openssl@3.0.9-1"}, id("b"): {"openssl@3.0.9-1"}, id("c"): {"openssl@3.0.9-1"}, id("d"): {"openssl@3.0.9-1"}, fixed: {"openssl@3.0.11-1~deb12u2"}},
		containers: []map[string]any{
			{"Id": strings.Repeat("1", 64), "Names": []string{"/komodo-postgres-1"}, "Image": "aaa/postgres-documentdb:latest", "ImageID": id("a"), "State": "running",
				"Labels": map[string]string{"com.docker.compose.project": "komodo", "com.docker.compose.service": "postgres"}},
			{"Id": strings.Repeat("2", 64), "Names": []string{"/pangolin"}, "Image": "bbb/pangolin:ee-latest", "ImageID": id("b"), "State": "running",
				"Labels": map[string]string{"com.docker.compose.project": "netsec01_pangolin", "com.docker.compose.service": "pangolin"}},
			{"Id": strings.Repeat("3", 64), "Names": []string{"/web"}, "Image": "ccc/web:1", "ImageID": id("c"), "State": "running"},
			{"Id": strings.Repeat("4", 64), "Names": []string{"/api"}, "Image": "ddd/api:1", "ImageID": id("d"), "State": "running"},
		}}
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_unmanaged_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
	}}
	app.Vulns.Dir = filepath.Join(t.TempDir(), "work")
	var mu sync.Mutex
	redeploys := []string{}
	app.Vulns.Redeploy = func(ctx context.Context, env environments.Environment, target vulnerabilities.Target, pull bool, out io.Writer) error {
		mu.Lock()
		redeploys = append(redeploys, target.Kind+" "+target.Name)
		mu.Unlock()
		engine.mu.Lock()
		defer engine.mu.Unlock()
		for _, c := range engine.containers {
			if c["Names"].([]string)[0] == "/"+target.Name && pull {
				c["ImageID"], c["Image"] = fixed, "ccc/web:2"
			}
		}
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

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, second := client(), client()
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
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "robust-admin", "password": "robust-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "robust-second", "password": "robust-second-password", "role": "admin"}, 201)
	call(second, "POST", "/api/auth/login", map[string]string{"username": "robust-second", "password": "robust-second-password"}, 200)
	docker := httptest.NewTLSServer(engine)
	defer docker.Close()
	cert := docker.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	env := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "netsec01", "endpoint": docker.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	if state, output := wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": env}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	// komodo was scanned before Compose projects were recorded.
	if _, err = db.Exec(ctx, `UPDATE vuln_links SET project=NULL WHERE resource='komodo-postgres-1'`); err != nil {
		t.Fatal(err)
	}
	var o struct{ Settings struct{ Version int } }
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities", nil, 200), &o)
	call(admin, "PUT", "/api/vulnerabilities/policy", map[string]any{
		"remediation": map[string]any{"backupMaxAgeHours": 0, "batchSize": 1, "failureLimit": 1, "healthSeconds": 5},
		"patching":    map[string]any{"approval": map[string]any{"mode": "review", "noSelfApproval": true}},
		"version":     o.Settings.Version}, 200)

	type planView struct {
		ID, Status, IncludedBy string
		Items                  []vulnerabilities.PlanItem
		Exclusions             []vulnerabilities.Exclusion
	}
	var plan planView
	json.Unmarshal(call(admin, "POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch netsec01", "filter": map[string]any{"environment": env}}, 200), &plan)
	step := func(target string) int {
		i := slices.IndexFunc(plan.Items, func(i vulnerabilities.PlanItem) bool { return i.Target == target && i.Action == "rebuild-image" })
		if i < 0 {
			t.Fatalf("no step for %s: %+v", target, plan.Items)
		}
		return i
	}
	komodo, pangolin, web, api := step("aaa/postgres-documentdb:latest"), step("bbb/pangolin:ee-latest"), step("ccc/web:1"), step("ddd/api:1")
	// The pangolin project is not a saved Stack: excluded automatically.
	if len(plan.Exclusions) != 1 || plan.Exclusions[0].Step != pangolin || !plan.Exclusions[0].Auto || plan.Exclusions[0].Project != "netsec01_pangolin" ||
		!slices.Equal(plan.Exclusions[0].Containers, []string{"pangolin"}) || plan.Exclusions[0].Reason != "Managed outside WeManageIt (Compose project netsec01_pangolin)" {
		t.Fatalf("automatic exclusions %+v", plan.Exclusions)
	}
	path := "/api/vulnerabilities/plans/" + plan.ID
	call(admin, "PUT", path+"/review", map[string]any{}, 200)
	// Excluding keeps the review; a reason is required, and automatic
	// exclusions are not undone.
	call(admin, "PUT", path+"/exclusions", map[string]any{"container": "api"}, 400)
	json.Unmarshal(call(admin, "PUT", path+"/exclusions", map[string]any{"container": "api", "reason": "Owned by the API team"}, 200), &plan)
	if plan.Status != "reviewed" || len(plan.Exclusions) != 2 || plan.Exclusions[1].Step != api || plan.Exclusions[1].By != "robust-admin" {
		t.Fatalf("excluded %+v", plan)
	}
	call(admin, "DELETE", path+"/exclusions/0", nil, 409)
	var audited int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='vulnerability.plan.exclude' AND resource=$1`, plan.ID).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audit %d", audited)
	}

	// The dry run says WeManageIt does not redeploy komodo, and which steps
	// are excluded.
	if state, output := wait(call(admin, "POST", path+"/dry-run", nil, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	var dry struct{ DryRun vulnerabilities.DryRun }
	json.Unmarshal(call(admin, "GET", path, nil, 200), &dry)
	checks := map[int]string{}
	for _, s := range dry.DryRun.Steps {
		for _, c := range s.Checks {
			if c.Name == "Redeploy" || c.Name == "Excluded" {
				checks[s.Index] += fmt.Sprintf("%s %v: %s. ", c.Name, c.OK, c.Detail)
			}
		}
	}
	if !strings.Contains(checks[komodo], "Redeploy false: WeManageIt does not redeploy komodo-postgres-1: Managed outside WeManageIt (Compose project komodo)") ||
		!strings.Contains(checks[web], "Redeploy true") || !strings.Contains(checks[pangolin], "Excluded true: Not run: pangolin on netsec01: Managed outside WeManageIt") ||
		!strings.Contains(checks[api], "Excluded true: Not run: api on netsec01: Owned by the API team") {
		t.Fatalf("dry run %v", checks)
	}

	// The run: komodo is left to a person and the canary moves on to web;
	// the excluded steps never run; nothing failed.
	state, output := wait(call(admin, "POST", path+"/runs", map[string]any{"when": "now"}, 202))
	type runView struct {
		Status string
		Steps  []vulnerabilities.StepResult
	}
	var runs []runView
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &runs)
	r := runs[0]
	mu.Lock()
	got := slices.Clone(redeploys)
	mu.Unlock()
	// The web fix is verified; komodo is left to a person: it needs you.
	if state != "succeeded" || r.Status != "needs-you" || !slices.Equal(got, []string{"container web"}) ||
		r.Steps[komodo].Status != "manual" || !strings.Contains(r.Steps[komodo].Detail, "komodo-postgres-1: Managed outside WeManageIt (Compose project komodo)") ||
		r.Steps[web].Status != "succeeded" || r.Steps[pangolin].Status != "excluded" || r.Steps[api].Status != "excluded" ||
		!strings.Contains(output, "changed nothing, so the next step is the canary") {
		t.Fatalf("%s %s %q %+v\n%s", state, r.Status, got, r.Steps, output)
	}

	// Undoing the exclusion widens the plan: back to draft, and with four
	// eyes someone else reviews it.
	json.Unmarshal(call(admin, "DELETE", path+"/exclusions/1", nil, 200), &plan)
	if plan.Status != "draft" || len(plan.Exclusions) != 1 || plan.IncludedBy != "robust-admin" {
		t.Fatalf("included %+v", plan)
	}
	call(admin, "PUT", path+"/review", map[string]any{}, 409)
	call(second, "PUT", path+"/review", map[string]any{"note": "api too"}, 200)
}
