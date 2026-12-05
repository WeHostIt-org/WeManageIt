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
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestVulnerabilityHostChurn scans a server's packages through a real
// agent with a fake apt. Findings are an advisory for a package: upgrades
// that leave a package affected keep its findings open (changed, not
// resolved and detected again), so only a kernel package replaced by
// another is new and resolved; every kernel binary package carries the
// same advisories of the linux source package, which count once. The dry
// run refreshes the package metadata first and names the repository that
// fails, and says when a planned package was upgraded outside the plan.
func TestVulnerabilityHostChurn(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	empty := &http.Server{Handler: &fakeImages{exports: map[string]int{}, images: map[string][]string{}, containers: []map[string]any{}}}
	go empty.Serve(listener)
	defer empty.Close()
	hostRoot := filepath.Join(dir, "host")
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(hostRoot, name)), 0700)
		os.WriteFile(filepath.Join(hostRoot, name), []byte(content), 0600)
	}
	var mu sync.Mutex
	installed := map[string]string{"libssl3": "3.0.9-1", "linux-image-6.12.38-amd64": "6.12.38-1", "linux-headers-6.12.38-amd64": "6.12.38-1", "linux-libc-dev": "6.12.38-1"}
	writeStatus := func() {
		status := ""
		for name, version := range installed {
			status += "Package: " + name + "\nVersion: " + version + "\n\n"
		}
		write("var/lib/dpkg/status", status)
	}
	write("etc/os-release", "ID=debian\nVERSION_ID=13\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n")
	write("etc/apt/sources.list.d/crowdsec_crowdsec.list", "deb https://packagecloud.io/crowdsec/crowdsec/debian/ trixie main\n")
	writeStatus()
	offered := "3.0.15-1~deb13u1"
	newer := map[[2]string]bool{{offered, "3.0.9-1"}: true, {offered, "3.0.10-1"}: true}
	equal := map[[2]string]bool{{offered, offered}: true}
	brokenRepository := true
	runner := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		line := strings.TrimPrefix(name+" "+strings.Join(args, " "), "chroot "+hostRoot+" ")
		out, exit := "", 0
		f := strings.Fields(line)
		mu.Lock()
		switch {
		case line == "apt-get update" && brokenRepository:
			out, exit = "Hit:1 https://deb.debian.org/debian trixie InRelease\nErr:2 https://packagecloud.io/crowdsec/crowdsec/debian trixie Release\n  404  Not Found\n"+
				"E: The repository 'https://packagecloud.io/crowdsec/crowdsec/debian trixie Release' does not have a Release file.\n"+
				"N: Updating from such a repository can't be done securely, and is therefore disabled by default.\n", 100
		case strings.HasPrefix(line, "apt-cache policy "):
			for _, p := range f[2:] {
				candidate := installed[p]
				if p == "libssl3" {
					candidate = offered
				}
				out += fmt.Sprintf("%s:\n  Installed: %s\n  Candidate: %s\n  Version table:\n     %s 500\n        500 http://security.debian.org/debian-security trixie-security/main amd64 Packages\n", p, installed[p], candidate, candidate)
			}
		case strings.HasPrefix(line, "dpkg --compare-versions "):
			pair := [2]string{f[2], f[4]}
			if (f[3] == "gt" && !newer[pair]) || (f[3] == "eq" && !equal[pair]) {
				exit = 1
			}
		}
		mu.Unlock()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHostFixHelper$")
		os.Setenv("HOSTFIX_HELPER", "1")
		os.Setenv("HOSTFIX_OUT", out)
		os.Setenv("HOSTFIX_EXIT", fmt.Sprint(exit))
		return cmd
	}
	t.Setenv("HOSTFIX_HELPER", "")

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "host_churn_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{14}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	kernel := []vulnscan.Finding{}
	for _, cve := range []string{"CVE-2025-21001", "CVE-2025-21002", "CVE-2025-21003"} {
		kernel = append(kernel, vulnscan.Finding{Advisory: cve, SourcePackage: "linux", Status: "affected", Severity: "MEDIUM", Ecosystem: "debian"})
	}
	advisories := map[string][]vulnscan.Finding{
		"libssl3": {{Advisory: "CVE-2023-5363", SourcePackage: "openssl", Fixed: offered, Status: "fixed", Severity: "HIGH", Score: 7.5, Ecosystem: "debian"}},
	}
	for _, p := range []string{"linux-image-6.12.38-amd64", "linux-headers-6.12.38-amd64", "linux-headers-6.12.41-amd64", "linux-libc-dev"} {
		advisories[p] = kernel
	}
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: advisories}
	app.Vulns.Dir = filepath.Join(dir, "work")
	srv := httptest.NewTLSServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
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
	call("POST", "/api/auth/setup", map[string]string{"username": "churn-admin", "password": "churn-long-password", "setupToken": "setup"}, 200)
	var key struct{ Key string }
	json.Unmarshal(call("POST", "/api/agent-keys", map[string]any{"name": "hosts", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{}}, 201), &key)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "panel01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"), Socket: socket,
		CAFile: filepath.Join(dir, "ca.pem"), HostRoot: hostRoot, OSUpdates: true, OSCommand: runner, ProcRoot: filepath.Join(dir, "procroot")})
	if err != nil {
		t.Fatal(err)
	}
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.Run(agentCtx) }()
	defer func() { stopAgent(); <-agentDone }()
	var server string
	for deadline := time.Now().Add(15 * time.Second); server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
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
	scan := func() (findings, advisories, created, resolved int, output string) {
		t.Helper()
		state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server, "host": true}, 202))
		if state != "succeeded" {
			t.Fatal(output)
		}
		if err := db.QueryRow(ctx, `SELECT s.findings,s.advisories,s.new,s.resolved FROM vuln_scans s JOIN vuln_artifacts a ON a.id=s.artifact_id WHERE a.kind='host' ORDER BY s.at DESC LIMIT 1`).
			Scan(&findings, &advisories, &created, &resolved); err != nil {
			t.Fatal(err)
		}
		return findings, advisories, created, resolved, output
	}
	libssl := func() (id, installed string) {
		t.Helper()
		db.QueryRow(ctx, `SELECT id::text,installed FROM vuln_findings WHERE advisory='CVE-2023-5363' AND resolved_at IS NULL`).Scan(&id, &installed)
		return id, installed
	}
	// Three kernel binary packages carry the same three advisories.
	if f, a, n, r, out := scan(); f != 10 || a != 4 || n != 10 || r != 0 || !strings.Contains(out, "10 findings of 4 advisories (10 new, 0 resolved)") {
		t.Fatalf("first scan %d findings, %d advisories, %d new, %d resolved\n%s", f, a, n, r, out)
	}
	before, _ := libssl()

	// Upgrades that leave packages affected, and a new kernel's headers.
	mu.Lock()
	installed["libssl3"], installed["linux-libc-dev"] = "3.0.10-1", "6.12.41-1"
	delete(installed, "linux-headers-6.12.38-amd64")
	installed["linux-headers-6.12.41-amd64"] = "6.12.41-1"
	writeStatus()
	mu.Unlock()
	if f, a, n, r, out := scan(); f != 10 || a != 4 || n != 3 || r != 3 {
		t.Fatalf("second scan %d findings, %d advisories, %d new, %d resolved\n%s", f, a, n, r, out)
	}
	after, version := libssl()
	var changed string
	db.QueryRow(ctx, `SELECT detail FROM vuln_events WHERE finding_id::text=$1 AND kind='changed' ORDER BY id DESC LIMIT 1`, after).Scan(&changed)
	if after != before || version != "3.0.10-1" || !strings.Contains(changed, "installed 3.0.9-1 → 3.0.10-1, still affected") {
		t.Fatalf("libssl finding %s → %s at %s: %q", before, after, version, changed)
	}

	// A plan to install the fix; the dry run refreshes the metadata first.
	if state, output := wait(call("POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": server}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	var plan struct{ ID string }
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch panel01", "filter": map[string]any{"environment": server}}, 200), &plan)
	dryRun := func() map[string]vulnerabilities.DryCheck {
		t.Helper()
		if state, output := wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/dry-run", nil, 202)); state != "succeeded" {
			t.Fatal(output)
		}
		var p struct{ DryRun vulnerabilities.DryRun }
		json.Unmarshal(call("GET", "/api/vulnerabilities/plans/"+plan.ID, nil, 200), &p)
		checks := map[string]vulnerabilities.DryCheck{}
		for _, s := range p.DryRun.Steps {
			if s.Action == "install-packages" {
				for _, c := range s.Checks {
					checks[c.Name] = c
				}
			}
		}
		return checks
	}
	checks := dryRun()
	if c := checks["Repositories"]; c.OK || !strings.Contains(c.Detail, "crowdsec_crowdsec.list (https://packagecloud.io/crowdsec/crowdsec/debian trixie): The repository 'https://packagecloud.io/crowdsec/crowdsec/debian trixie Release' does not have a Release file") {
		t.Fatalf("broken repository %+v", checks)
	}
	// The repository is fixed, and libssl3 was upgraded outside the plan.
	mu.Lock()
	brokenRepository = false
	installed["libssl3"] = offered
	mu.Unlock()
	checks = dryRun()
	if c := checks["Repositories"]; !c.OK || c.Detail != "Refreshed the package metadata; every repository answered" {
		t.Fatalf("repositories %+v", checks)
	}
	if c := checks["Versions"]; !c.OK || !strings.Contains(c.Detail, "Warns: libssl3 "+offered+" is already the newest version, installed outside the plan") {
		t.Fatalf("versions %+v", checks)
	}
}
