package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestRemediationPackagesUnchanged runs upgrade-packages steps through a
// real agent with a fake apt, on a server where a container was unhealthy
// before any step. Versioned kernel packages, whose fix ships under the
// next kernel's name, are left to a person with the metapackages to
// install; an upgrade that changes no package is unchanged, without a
// health check, and the next step is the canary. An upgrade that changes a
// package succeeds although the container that was already unhealthy still
// is, and fails when it makes a healthy container unhealthy.
func TestRemediationPackagesUnchanged(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostTestTimeout)
	defer cancel()
	dir := t.TempDir()
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	proxyImage, webImage := "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("c", 64)
	docker := &fakeImages{exports: map[string]int{}, images: map[string][]string{proxyImage: {"busybox@1.36.0"}, webImage: {"nginx@1.27.0"}}, containers: []map[string]any{
		{"Id": strings.Repeat("3", 64), "Names": []string{"/proxy"}, "Image": "busybox:1", "ImageID": proxyImage, "State": "running", "Health": "unhealthy"},
		{"Id": strings.Repeat("4", 64), "Names": []string{"/web"}, "Image": "nginx:1", "ImageID": webImage, "State": "running", "Health": "healthy"},
	}}
	engine := &http.Server{Handler: docker}
	go engine.Serve(listener)
	defer engine.Close()
	hostRoot := filepath.Join(dir, "host")
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(hostRoot, name)), 0700)
		os.WriteFile(filepath.Join(hostRoot, name), []byte(content), 0600)
	}
	kernel := []string{"linux-headers-6.12.69+deb13-common", "linux-kbuild-6.12.69+deb13", "linux-headers-6.12.69+deb13-cloud-amd64"}
	var mu sync.Mutex
	installed := map[string]string{"zlib1g": "1:1.3.dfsg-3", "libexpat1": "2.7.1-2"}
	for _, k := range kernel {
		installed[k] = "6.12.69-1"
	}
	offered := map[string]string{}
	writeStatus := func() {
		status := ""
		for name, version := range installed {
			status += "Package: " + name + "\nVersion: " + version + "\n\n"
		}
		write("var/lib/dpkg/status", status)
	}
	write("etc/os-release", "ID=debian\nVERSION_ID=13\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n")
	writeStatus()
	rank := map[string]int{"6.12.69-1": 1, "6.12.73-1": 2, "1:1.3.dfsg-3": 1, "1:1.3.dfsg-4": 2, "2.7.1-2": 1, "2.7.3-1": 2, "2.7.4-1": 3}
	breakWeb := false
	installs := 0
	runner := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		line := strings.TrimPrefix(name+" "+strings.Join(args, " "), "chroot "+hostRoot+" ")
		out, exit := "", 0
		f := strings.Fields(line)
		mu.Lock()
		switch {
		case strings.HasPrefix(line, "apt-cache policy "):
			for _, p := range f[2:] {
				candidate := installed[p]
				if offered[p] != "" {
					candidate = offered[p]
				}
				out += fmt.Sprintf("%s:\n  Installed: %s\n  Candidate: %s\n  Version table:\n     %s 500\n        500 http://deb.debian.org/debian trixie/main amd64 Packages\n", p, installed[p], candidate, candidate)
			}
		case strings.HasPrefix(line, "dpkg --compare-versions "):
			a, b := rank[f[2]], rank[f[4]]
			if (f[3] == "gt" && a <= b) || (f[3] == "eq" && a != b) {
				exit = 1
			}
		case strings.HasPrefix(line, "apt-get install "):
			installs++
			for _, p := range f[4:] {
				if offered[p] != "" && installed[p] != offered[p] {
					installed[p] = offered[p]
				} else {
					out += p + " is already the newest version (" + installed[p] + ").\n"
				}
			}
			writeStatus()
			if breakWeb {
				docker.mu.Lock()
				docker.containers[1]["Health"] = "unhealthy"
				docker.mu.Unlock()
			}
		}
		mu.Unlock()
		return fakeHostCommand(ctx, out, exit)
	}

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_packages_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	scanner := &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{}}
	advise := func(advisories map[string][]vulnscan.Finding) {
		scanner.mu.Lock()
		scanner.advisories = advisories
		scanner.mu.Unlock()
	}
	app.Vulns.Scanner = scanner
	app.Vulns.Dir = filepath.Join(dir, "work")
	// Plans upgrade the packages: no fix check runs after the scans.
	app.Vulns.RemoteDigest = nil
	srv := httptest.NewTLSServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar, Transport: srv.Client().Transport}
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
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(b []byte) (string, string) {
		t.Helper()
		job := id(b)
		for deadline := time.Now().Add(hostJobWait); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "packages-admin", "password": "packages-long-password", "setupToken": "setup"}, 200)
	var key struct{ Key string }
	json.Unmarshal(call("POST", "/api/agent-keys", map[string]any{"name": "hosts", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{}}, 201), &key)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "web-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"), Socket: socket,
		CAFile: filepath.Join(dir, "ca.pem"), HostRoot: hostRoot, OSUpdates: true, OSCommand: runner, ProcRoot: filepath.Join(dir, "procroot")})
	if err != nil {
		t.Fatal(err)
	}
	// The agent lives until the test ends, not until the test's deadline:
	// the deferred stop below ends it.
	agentCtx, stopAgent := context.WithCancel(context.Background())
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.Run(agentCtx) }()
	defer func() { stopAgent(); <-agentDone }()
	var server string
	for deadline := time.Now().Add(hostEnrollWait); server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var servers []struct {
			ID     string
			Online bool
		}
		json.Unmarshal(call("GET", "/api/agents", nil, 200), &servers)
		if len(servers) == 1 && servers[0].Online {
			server = servers[0].ID
		}
	}
	if server == "" {
		t.Fatal("agent did not enroll")
	}
	var policy map[string]any
	json.Unmarshal(call("GET", "/api/vulnerabilities/policy", nil, 200), &policy)
	policy["remediation"] = map[string]any{"batchSize": 1, "failureLimit": 5, "healthSeconds": 5}
	call("PUT", "/api/vulnerabilities/policy", policy, 200)

	type step struct{ Action, Status, Detail string }
	// remediate scans the server, plans and reviews its findings, and runs
	// the plan's upgrade-packages step.
	remediate := func(name string) (string, step, string) {
		t.Helper()
		if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server, "host": true}, 202)); state != "succeeded" {
			t.Fatal(output)
		}
		var plan struct {
			ID    string
			Items []struct{ Action, Detail string }
		}
		json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": name, "filter": map[string]any{"environment": server}}, 200), &plan)
		call("PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 200)
		state, output := wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
		var runs []struct{ Steps []step }
		json.Unmarshal(call("GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &runs)
		for _, r := range runs {
			for _, s := range r.Steps {
				if s.Action == "upgrade-packages" || s.Action == "kernel-upgrade" {
					return state, s, output
				}
			}
		}
		t.Fatalf("no upgrade step in %+v\n%s", plan, output)
		return "", step{}, ""
	}
	already := "Already unhealthy or stopped before the step, so its health check does not count them: proxy (unhealthy)."

	// Versioned kernel packages: their fix is the next kernel. The plan has a
	// kernel step, which asks apt for the installed metapackages; with none
	// installed it chooses none and leaves the kernel to a person.
	advisories := map[string][]vulnscan.Finding{}
	for _, k := range kernel {
		advisories[k] = []vulnscan.Finding{{Advisory: "CVE-2026-31001", Fixed: "6.12.73-1", Status: "fixed", Severity: "HIGH", Score: 7.8, Ecosystem: "debian"}}
	}
	advise(advisories)
	state, s, output := remediate("Kernel")
	if state != "succeeded" || s.Action != "kernel-upgrade" || s.Status != "manual" ||
		!strings.Contains(s.Detail, "No kernel metapackage of this kernel is installed (linux-headers-cloud-amd64, linux-image-cloud-amd64), so WeManageIt does not choose one") ||
		!strings.Contains(s.Detail, "The fix ships as a newer kernel package under a new name, so upgrading linux-headers-6.12.69+deb13-cloud-amd64 6.12.69-1 (fixed in 6.12.73-1), linux-headers-6.12.69+deb13-common 6.12.69-1 (fixed in 6.12.73-1), linux-kbuild-6.12.69+deb13 6.12.69-1 (fixed in 6.12.73-1) cannot install it") ||
		!strings.Contains(s.Detail, "upgrade the kernel metapackage (apt-get dist-upgrade, or apt-get install linux-image-cloud-amd64 linux-headers-cloud-amd64), restart the server, then remove the old kernel packages") ||
		!strings.Contains(output, "Step 1 changed nothing, so the next step is the canary.") ||
		strings.Contains(output, "Unhealthy") || strings.Contains(output, "restore the server from its backup") || installs != 0 {
		t.Fatalf("kernel %s %+v (%d installs)\n%s", state, s, installs, output)
	}

	// A plan an older version made for the same findings upgraded the
	// kernel packages: its run is refused, and its dry run says to make the
	// plan again.
	var old struct {
		ID    string
		Items []map[string]any
	}
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Before the upgrade", "filter": map[string]any{"environment": server}}, 200), &old)
	actions := []string{}
	for _, item := range old.Items {
		actions = append(actions, fmt.Sprint(item["action"]))
		if item["action"] == "kernel-upgrade" {
			item["action"] = "upgrade-packages"
		}
	}
	if !slices.Contains(actions, "kernel-upgrade") || slices.Contains(actions, "upgrade-packages") {
		t.Fatalf("Debian 13 kernel findings planned as %v", actions)
	}
	rawItems, _ := json.Marshal(old.Items)
	if _, err = db.Exec(ctx, `UPDATE vuln_plans SET items=$2 WHERE id::text=$1`, old.ID, rawItems); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/api/vulnerabilities/plans/"+old.ID+"/review", map[string]any{}, 200)
	refused := string(call("POST", "/api/vulnerabilities/plans/"+old.ID+"/runs", map[string]any{"when": "now"}, 409))
	if !strings.Contains(refused, "Make the plan again: step 1: an older version of WeManageIt planned the kernel packages") ||
		!strings.Contains(refused, "linux-kbuild-6.12.69+deb13") {
		t.Fatalf("old plan: %s", refused)
	}
	if state, output := wait(call("POST", "/api/vulnerabilities/plans/"+old.ID+"/dry-run", nil, 202)); !strings.Contains(output, "The plan is out of date: an older version of WeManageIt planned the kernel packages") {
		t.Fatalf("dry run %s\n%s", state, output)
	}

	// Nothing newer in the repositories: waiting on upstream, without a health check.
	advise(map[string][]vulnscan.Finding{"zlib1g": {{Advisory: "CVE-2026-31002", Fixed: "1:1.3.dfsg-4", Status: "fixed", Severity: "MEDIUM", Score: 5.3, Ecosystem: "debian"}}})
	state, s, output = remediate("Zlib")
	if state != "succeeded" || s.Status != "waiting-upstream" || !strings.Contains(s.Detail, "The package manager upgraded and installed nothing, so there was nothing to check the health of or roll back") ||
		!strings.Contains(s.Detail, "no newer version of zlib1g 1:1.3.dfsg-3 (fixed in 1:1.3.dfsg-4)") || !strings.Contains(output, "web-01: nothing changed; every package is at the version it was before.") ||
		!strings.Contains(output, "Step 1 changed nothing, so the next step is the canary.") || strings.Contains(output, "Unhealthy") ||
		!strings.Contains(output, "0 steps succeeded, 0 failed, were rolled back or stopped, and 1 changed nothing (no fix to install, left to do by hand, excluded or not in use).") {
		t.Fatalf("zlib %s %+v\n%s", state, s, output)
	}

	// An upgrade: proxy was unhealthy before, which is not the step's doing.
	mu.Lock()
	offered["libexpat1"] = "2.7.3-1"
	mu.Unlock()
	advise(map[string][]vulnscan.Finding{"libexpat1": {{Advisory: "CVE-2026-31003", Fixed: "2.7.3-1", Status: "fixed", Severity: "HIGH", Score: 7.5, Ecosystem: "debian"}}})
	state, s, output = remediate("Expat")
	if state != "succeeded" || s.Status != "succeeded" || !strings.Contains(output, already) || strings.Contains(output, "Unhealthy") {
		t.Fatalf("expat %s %+v\n%s", state, s, output)
	}

	// An upgrade that leaves web unhealthy still fails.
	mu.Lock()
	offered["libexpat1"], breakWeb = "2.7.4-1", true
	mu.Unlock()
	advise(map[string][]vulnscan.Finding{"libexpat1": {{Advisory: "CVE-2026-31004", Fixed: "2.7.4-1", Status: "fixed", Severity: "HIGH", Score: 7.5, Ecosystem: "debian"}}})
	state, s, output = remediate("Expat again")
	if state != "failed" || s.Status != "failed" || !strings.HasPrefix(s.Detail, "Unhealthy afterwards: web is unhealthy.") {
		t.Fatalf("broken web %s %+v\n%s", state, s, output)
	}
}
