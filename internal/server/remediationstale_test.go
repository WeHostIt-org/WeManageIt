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

// TestRemediationStaleInventory covers steps planned from inventory that no
// longer matches the server:
//   - a standalone container whose pull gets the image it already runs is not
//     replaced (no stopped backup is left), and the step is unchanged;
//   - a Compose container recreated under another name is found again by its
//     project and service, and redeployed;
//   - a container that is gone, with nothing running its image, is not in use
//     now: skipped, not a failure;
//   - a tag that runs as two images is one step, and the stopped originals
//     its replacements keep are removed once it is healthy.
func TestRemediationStaleInventory(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	id := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	tools, novu, novuFixed, pangolin1, pangolin2, pangolinFixed, rac := id("1"), id("2"), id("3"), id("4"), id("5"), id("6"), id("7")
	vulnerable, clean := []string{"openssl@3.0.9-1"}, []string{"openssl@3.0.11-1~deb12u2"}
	engine := &fakeImages{exports: map[string]int{},
		names: map[string]string{tools: "aaa/a-tools:1", novu: "aaa/novu/worker:latest", novuFixed: "aaa/novu/worker:latest",
			pangolin1: "fosrl/pangolin:ee-latest", pangolin2: "fosrl/pangolin:ee-latest", pangolinFixed: "fosrl/pangolin:ee-latest", rac: "ghcr.io/goauthentik/rac:2026.2.0"},
		images: map[string][]string{tools: vulnerable, novu: vulnerable, novuFixed: clean, pangolin1: vulnerable, pangolin2: vulnerable, pangolinFixed: clean, rac: vulnerable},
		// The registry: Pangolin's tag has a newer image, the RAC outpost's
		// does not.
		pulls: map[string]string{"fosrl/pangolin:ee-latest": pangolinFixed, "ghcr.io/goauthentik/rac:2026.2.0": rac},
		containers: []map[string]any{
			{"Id": fmt.Sprintf("%064d", 1), "Names": []string{"/a-tools"}, "Image": "aaa/a-tools:1", "ImageID": tools, "State": "running"},
			{"Id": fmt.Sprintf("%064d", 2), "Names": []string{"/mon_novu-worker-1"}, "Image": "aaa/novu/worker:latest", "ImageID": novu, "State": "running",
				"Labels": map[string]string{"com.docker.compose.project": "mon", "com.docker.compose.service": "novu-worker"}},
			{"Id": fmt.Sprintf("%064d", 3), "Names": []string{"/pangolin"}, "Image": "fosrl/pangolin:ee-latest", "ImageID": pangolin1, "State": "running"},
			{"Id": fmt.Sprintf("%064d", 4), "Names": []string{"/pangolin-2"}, "Image": "fosrl/pangolin:ee-latest", "ImageID": pangolin2, "State": "running"},
			{"Id": fmt.Sprintf("%064d", 5), "Names": []string{"/ak-outpost-rac"}, "Image": "ghcr.io/goauthentik/rac:2026.2.0", "ImageID": rac, "State": "running"},
		}}
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_stale_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{13}, 32))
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
	deployed, removed := []string{}, []string{}
	app.Vulns.Redeploy = func(ctx context.Context, env environments.Environment, target vulnerabilities.Target, pull bool, out io.Writer) error {
		mu.Lock()
		deployed = append(deployed, target.Kind+" "+target.Name)
		n := len(deployed)
		mu.Unlock()
		engine.mu.Lock()
		defer engine.mu.Unlock()
		if target.Kind == "stack" {
			for _, c := range engine.containers {
				if labels, _ := c["Labels"].(map[string]string); labels["com.docker.compose.project"] == target.Name {
					c["Id"], c["ImageID"] = fmt.Sprintf("%064d", 100+n), novuFixed
				}
			}
			return nil
		}
		// container.replace: the original is kept stopped as a backup.
		for _, c := range engine.containers {
			if c["Names"].([]string)[0] == "/"+target.Name {
				c["Names"], c["State"] = []string{fmt.Sprintf("/wmi-backup-%012d", n)}, "exited"
			}
		}
		engine.containers = append(engine.containers, map[string]any{"Id": fmt.Sprintf("%064d", 100+n), "Names": []string{"/" + target.Name},
			"Image": "fosrl/pangolin:ee-latest", "ImageID": pangolinFixed, "State": "running"})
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
	call("POST", "/api/auth/setup", map[string]string{"username": "stale-admin", "password": "stale-long-password", "setupToken": "setup"}, 200)
	docker := httptest.NewTLSServer(engine)
	defer docker.Close()
	cert := docker.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	env := idOf(call("POST", "/api/environments", map[string]any{"name": "staff01", "endpoint": docker.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	// The Compose project is a saved Stack, so WeManageIt redeploys it.
	call("POST", "/api/stacks", map[string]any{"environmentId": env, "name": "mon", "definition": "services: {}\n"}, 200)
	if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": env}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	var o struct{ Settings struct{ Version int } }
	json.Unmarshal(call("GET", "/api/vulnerabilities", nil, 200), &o)
	call("PUT", "/api/vulnerabilities/policy", map[string]any{
		"remediation": map[string]any{"backupMaxAgeHours": 0, "batchSize": 5, "failureLimit": 1, "healthSeconds": 5},
		"version":     o.Settings.Version}, 200)
	var plan struct {
		ID    string
		Items []vulnerabilities.PlanItem
	}
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Remediation 11/1/2026", "filter": map[string]any{"environment": env}}, 200), &plan)
	of := func(target string) int {
		return slices.IndexFunc(plan.Items, func(i vulnerabilities.PlanItem) bool { return i.Target == target })
	}
	gone, renamed, tag, same := of("aaa/a-tools:1"), of("aaa/novu/worker:latest"), of("fosrl/pangolin:ee-latest"), of("ghcr.io/goauthentik/rac:2026.2.0")
	// Pangolin's two images are one step.
	pangolinSteps := 0
	for _, i := range plan.Items {
		if i.Target == "fosrl/pangolin:ee-latest" {
			pangolinSteps++
		}
	}
	if len(plan.Items) != 4 || gone != 0 || renamed != 1 || tag != 2 || same != 3 || pangolinSteps != 1 || len(plan.Items[tag].Artifacts) != 2 ||
		!strings.Contains(plan.Items[tag].Detail, "fosrl/pangolin:ee-latest runs as 2 images (444444444444, 555555555555)") || len(plan.Items[tag].Findings) != 2 {
		t.Fatalf("plan %+v", plan.Items)
	}
	call("PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 200)

	// Before the run, Compose recreated the worker under its v2 name, and the
	// tools container was removed.
	engine.mu.Lock()
	engine.containers = slices.DeleteFunc(engine.containers, func(c map[string]any) bool { return c["Names"].([]string)[0] == "/a-tools" })
	for _, c := range engine.containers {
		if c["Names"].([]string)[0] == "/mon_novu-worker-1" {
			c["Names"], c["Id"] = []string{"/mon-novu-worker-1"}, fmt.Sprintf("%064d", 9)
		}
	}
	engine.mu.Unlock()

	state, output := wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	var runs []struct {
		Status string
		Steps  []vulnerabilities.StepResult
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &runs)
	r := runs[0]
	mu.Lock()
	gotDeployed, gotRemoved := slices.Clone(deployed), slices.Clone(removed)
	mu.Unlock()
	slices.Sort(gotRemoved)
	// The rac image has no fix published yet, so not every finding is
	// verified: it waits on upstream, and the execution still succeeds.
	if state != "succeeded" || r.Status != "waiting-upstream" {
		t.Fatalf("%s %s %+v\n%s", state, r.Status, r.Steps, output)
	}
	// Gone, with nothing running its image: not in use now, not a failure.
	if s := r.Steps[gone]; s.Status != "skipped" || s.Detail != "Not in use now: a-tools on staff01 no longer exists, and no container that replaced it runs the image" {
		t.Fatalf("gone %+v\n%s", s, output)
	}
	// Recreated by Compose under another name: found by project and service.
	if s := r.Steps[renamed]; s.Status != "succeeded" || s.Batch != 2 || len(s.Before) != 1 || s.Before[0].Name != "mon-novu-worker-1" ||
		!strings.Contains(output, "mon_novu-worker-1 is gone; mon-novu-worker-1 of the same Compose project runs the image now, so the step uses it") {
		t.Fatalf("renamed %+v\n%s", s, output)
	}
	// Both of Pangolin's containers are replaced, and their backups removed.
	if s := r.Steps[tag]; s.Status != "succeeded" || len(s.Before) != 2 || !slices.Equal(gotRemoved, []string{"wmi-backup-000000000002", "wmi-backup-000000000003"}) ||
		!strings.Contains(output, "Removed wmi-backup-000000000002, the stopped previous pangolin.") {
		t.Fatalf("tag %+v %q\n%s", s, gotRemoved, output)
	}
	// The RAC outpost's pull gets the image it runs: not replaced at all.
	if s := r.Steps[same]; s.Status != "waiting-upstream" || s.Rollback.Attempted ||
		!strings.Contains(s.Detail, "No fixed image published yet: ghcr.io/goauthentik/rac:2026.2.0 (777777777777) is still the newest image for its tag") ||
		!strings.Contains(s.Detail, "Nothing was recreated, so the step changed nothing") ||
		!strings.Contains(output, "ak-outpost-rac: the pull got ghcr.io/goauthentik/rac:2026.2.0 (777777777777), the image it already runs, so it is not recreated.") {
		t.Fatalf("same image %+v\n%s", s, output)
	}
	if !slices.Equal(gotDeployed, []string{"stack mon", "container pangolin", "container pangolin-2"}) {
		t.Fatalf("deployed %q\n%s", gotDeployed, output)
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	for _, c := range engine.containers {
		if name := c["Names"].([]string)[0]; strings.HasPrefix(name, "/wmi-backup-") {
			t.Fatalf("%s left behind", name)
		}
	}
}
