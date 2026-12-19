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

// TestRemediationNoOpCanary covers a step that changes nothing, as when
// the registry has no newer image for a mutable tag: it is no canary and no
// failure, the run goes on to the next step as the canary, and the step's
// findings wait on upstream in the next plan instead of being a step again.
func TestRemediationNoOpCanary(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	pangolin, api, apiFixed := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("f", 64)
	engine := &fakeImages{exports: map[string]int{}, names: map[string]string{pangolin: "aaa/pangolin:ee-latest", api: "bbb/api:1", apiFixed: "bbb/api:1"},
		images: map[string][]string{pangolin: {"openssl@3.0.9-1"}, api: {"openssl@3.0.9-1"}, apiFixed: {"openssl@3.0.11-1~deb12u2"}},
		containers: []map[string]any{
			{"Id": strings.Repeat("1", 64), "Names": []string{"/pangolin"}, "Image": "aaa/pangolin:ee-latest", "ImageID": pangolin, "State": "running"},
			{"Id": strings.Repeat("2", 64), "Names": []string{"/api"}, "Image": "bbb/api:1", "ImageID": api, "State": "running"},
		}}
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_noop_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	var mu sync.Mutex
	deployed := []string{}
	app.Vulns.Redeploy = func(ctx context.Context, env environments.Environment, target vulnerabilities.Target, pull bool, out io.Writer) error {
		mu.Lock()
		deployed = append(deployed, target.Name)
		mu.Unlock()
		if target.Name == "pangolin" {
			// The pull finds the digest that already runs: Compose leaves
			// the container running.
			io.WriteString(out, "Container pangolin Running\n")
			return nil
		}
		engine.mu.Lock()
		defer engine.mu.Unlock()
		for _, c := range engine.containers {
			if c["Names"].([]string)[0] == "/"+target.Name {
				c["Id"], c["ImageID"] = strings.Repeat("3", 64), apiFixed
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
	call("POST", "/api/auth/setup", map[string]string{"username": "noop-admin", "password": "noop-long-password", "setupToken": "setup"}, 200)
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
		"remediation": map[string]any{"backupMaxAgeHours": 0, "batchSize": 5, "failureLimit": 1, "healthSeconds": 5},
		"version":     o.Settings.Version}, 200)
	type planView struct {
		ID    string
		Items []vulnerabilities.PlanItem
	}
	var plan planView
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch netsec01", "filter": map[string]any{"environment": env}}, 200), &plan)
	of := func(p planView, target string) int {
		return slices.IndexFunc(p.Items, func(i vulnerabilities.PlanItem) bool { return strings.HasPrefix(i.Target, target) })
	}
	noop, fix := of(plan, "aaa/pangolin"), of(plan, "bbb/api")
	if noop < 0 || fix < 0 || noop > fix || plan.Items[noop].Action != "rebuild-image" || plan.Items[fix].Action != "rebuild-image" {
		t.Fatalf("plan %+v", plan.Items)
	}
	call("PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 200)

	// The first step changes nothing: it is reported, not failed, and the
	// next step is the canary.
	state, output := wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	var runs []struct {
		Status  string
		Steps   []vulnerabilities.StepResult
		Summary vulnerabilities.RunSummary
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &runs)
	r := runs[0]
	mu.Lock()
	got := slices.Clone(deployed)
	mu.Unlock()
	// One finding verified, the other waits on upstream: the run waits on
	// upstream, and the step that pulled nothing newer says so too.
	if state != "succeeded" || r.Status != "waiting-upstream" || r.Summary.Verified != 1 || r.Summary.Targeted != 2 || r.Summary.WaitingUpstream != 1 || r.Steps[noop].Status != "waiting-upstream" ||
		!strings.Contains(r.Steps[noop].Detail, "No fixed image published yet: aaa/pangolin:ee-latest (aaaaaaaaaaaa) is still the newest image for its tag and still has openssl 3.0.9-1 (fixed in 3.0.11-1~deb12u2)") ||
		r.Steps[noop].Rollback.Attempted || r.Steps[fix].Status != "succeeded" || r.Steps[fix].Batch != 2 ||
		!strings.Contains(output, "changed nothing, so the next step is the canary") || !slices.Equal(got, []string{"pangolin", "api"}) {
		t.Fatalf("%s %s %+v %q\n%s", state, r.Status, r.Steps, got, output)
	}

	// The next plan waits on upstream for Pangolin rather than pulling it
	// again.
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch netsec01 again", "filter": map[string]any{"environment": env}}, 200), &plan)
	if i := of(plan, "aaa/pangolin"); i < 0 || plan.Items[i].Action != "waiting-upstream" || len(plan.Items) != 1 ||
		!strings.HasPrefix(plan.Items[i].Detail, "Waiting on upstream: no newer image of aaa/pangolin:ee-latest with the fix is published yet") {
		t.Fatalf("next plan %+v", plan.Items)
	}
}
