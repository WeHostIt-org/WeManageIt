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

// TestRemediationScope checks that a plan changes only the servers and
// containers it was approved for: two servers run the same image (one
// shared SBOM), and an approved plan for one never touches the other; a
// container that starts using the image after the plan was made makes the
// step stale; an override or Procedure substitution is part of the plan,
// so setting one needs approval again, by someone else with four eyes.
func TestRemediationScope(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	vulnerable, fixed := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("f", 64)
	engines := map[string]*fakeImages{}
	for _, name := range []string{"shop", "blog"} {
		engines[name] = &fakeImages{exports: map[string]int{}, names: map[string]string{fixed: "ghcr.io/team/aaaaaaaa:1"}, images: map[string][]string{
			vulnerable: {"openssl@3.0.9-1"},
			fixed:      {"openssl@3.0.11-1~deb12u2"},
		}, containers: []map[string]any{
			{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "ghcr.io/team/aaaaaaaa:1", "ImageID": vulnerable, "State": "running", "Health": "healthy"},
		}}
	}
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_scope_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
	}}
	app.Vulns.Dir = filepath.Join(t.TempDir(), "work")
	var mu sync.Mutex
	redeploys := []string{}
	app.Vulns.Redeploy = func(ctx context.Context, env environments.Environment, target vulnerabilities.Target, pull bool, out io.Writer) error {
		mu.Lock()
		redeploys = append(redeploys, fmt.Sprintf("%s %s %s", env.Name, target.Kind, target.Name))
		mu.Unlock()
		e := engines[env.Name]
		e.mu.Lock()
		defer e.mu.Unlock()
		for _, c := range e.containers {
			if c["Names"].([]string)[0] == "/"+target.Name && pull {
				c["ImageID"] = fixed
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "scope-admin", "password": "scope-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "scope-second", "password": "scope-second-password", "role": "admin"}, 201)
	call(second, "POST", "/api/auth/login", map[string]string{"username": "scope-second", "password": "scope-second-password"}, 200)
	envs := map[string]string{}
	for _, name := range []string{"shop", "blog"} {
		engine := httptest.NewTLSServer(engines[name])
		defer engine.Close()
		cert := engine.TLS.Certificates[0]
		ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
		keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		envs[name] = id(call(admin, "POST", "/api/environments", map[string]any{"name": name, "endpoint": engine.URL, "tags": []string{},
			"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	}
	scan := func(name string) {
		t.Helper()
		if state, output := wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": envs[name]}, 202)); state != "succeeded" {
			t.Fatal(output)
		}
	}
	scan("shop")
	scan("blog")
	var o struct{ Settings struct{ Version int } }
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities", nil, 200), &o)
	// Windows exclude now; four eyes.
	tomorrow := int(time.Now().UTC().Add(24 * time.Hour).Weekday())
	call(admin, "PUT", "/api/vulnerabilities/policy", map[string]any{
		"windows":     []map[string]any{{"name": "Nightly", "days": []int{tomorrow}, "start": "02:00", "end": "04:00", "timezone": "UTC"}},
		"remediation": map[string]any{"backupMaxAgeHours": 0, "batchSize": 1, "failureLimit": 2, "healthSeconds": 5, "requireWindow": true},
		"patching":    map[string]any{"approval": map[string]any{"mode": "review", "noSelfApproval": true}},
		"version":     o.Settings.Version}, 200)

	type planView struct {
		ID, Status, Override, AmendedBy string
		Items                           []vulnerabilities.PlanItem
	}
	var plan planView
	json.Unmarshal(call(admin, "POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch shop", "filter": map[string]any{"environment": envs["shop"]}}, 200), &plan)
	step := slices.IndexFunc(plan.Items, func(i vulnerabilities.PlanItem) bool { return i.Action == "rebuild-image" })
	if step < 0 {
		t.Fatalf("plan %+v", plan.Items)
	}
	if p := plan.Items[step].Places; len(p) != 1 || p[0].EnvironmentID != envs["shop"] || !slices.Equal(p[0].Containers, []string{"web"}) {
		t.Fatalf("pinned places %+v", p)
	}
	runs := "/api/vulnerabilities/plans/" + plan.ID + "/runs"
	// Nothing amended: the creator may review it.
	call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 200)
	// An override or substitution given to a run instead of the plan is
	// refused.
	call(admin, "POST", runs, map[string]any{"when": "now", "override": "urgent"}, 409)
	call(admin, "POST", runs, map[string]any{"when": "now", "procedures": map[string]string{"0": platform.ID()}}, 409)
	call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/amendment", map[string]any{"procedures": map[string]string{"0": platform.ID()}}, 400)
	// Setting the override after approval returns the plan to draft.
	json.Unmarshal(call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/amendment", map[string]any{"override": "urgent: CVE in production"}, 200), &plan)
	if plan.Status != "draft" || plan.Override != "urgent: CVE in production" || plan.AmendedBy != "scope-admin" {
		t.Fatalf("amended %+v", plan)
	}
	call(admin, "POST", runs, map[string]any{"when": "now"}, 409)
	// Four eyes: whoever set the override does not approve it.
	call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 409)
	call(second, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{"note": "ok"}, 200)

	// The approved run changes shop's web only, though blog runs the same
	// image.
	state, output := wait(call(admin, "POST", runs, map[string]any{"when": "now"}, 202))
	mu.Lock()
	got := slices.Clone(redeploys)
	mu.Unlock()
	if !slices.Equal(got, []string{"shop container web"}) {
		t.Fatalf("redeploys %q (%s)\n%s", got, state, output)
	}
	engines["blog"].mu.Lock()
	blogImage := engines["blog"].containers[0]["ImageID"]
	engines["blog"].mu.Unlock()
	if blogImage != vulnerable {
		t.Fatal("blog was changed")
	}
	type runView struct {
		Override string
		Steps    []vulnerabilities.StepResult
	}
	lastRun := func() runView {
		var list []runView
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &list)
		return list[0]
	}
	if r := lastRun(); r.Override != "urgent: CVE in production" || r.Steps[step].Environment != "shop" {
		t.Fatalf("run %+v", r)
	}

	// A container that starts using the image on shop after the plan was
	// approved makes the step stale; nothing is redeployed.
	engines["shop"].mu.Lock()
	engines["shop"].containers[0]["ImageID"] = vulnerable
	engines["shop"].containers = append(engines["shop"].containers, map[string]any{"Id": strings.Repeat("2", 64), "Names": []string{"/web2"}, "Image": "ghcr.io/team/aaaaaaaa:1", "ImageID": vulnerable, "State": "running"})
	engines["shop"].mu.Unlock()
	scan("shop")
	wait(call(admin, "POST", runs, map[string]any{"when": "now"}, 202))
	if s := lastRun().Steps[step]; s.Status != "stale" || !strings.Contains(s.Detail, "web2 on shop") {
		t.Fatalf("new container %+v", s)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(redeploys) != 1 {
		t.Fatalf("redeployed a stale step: %q", redeploys)
	}
}
