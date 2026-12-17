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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// The host tests that drive a real agent with a fake package manager
// (TestVulnerabilityHostFixes, TestVulnerabilityHostChurn,
// TestRemediationKernelUpgrade, TestRemediationPackagesUnchanged) run many
// jobs one after another, each a round trip through the agent. On a loaded
// CI runner with the race detector one job can take well over a minute, so
// the whole test, each job and the enrolment get generous deadlines, far
// below go test's -timeout but well above what a healthy run needs.
const (
	hostTestTimeout = 15 * time.Minute
	hostJobWait     = 4 * time.Minute
	hostEnrollWait  = time.Minute
)

// fakeHostCommand is a fake host command for the agent's OSCommand: it
// prints out and exits with exit. Both travel in the command's own
// arguments, so host commands the agent runs at the same time cannot see
// each other's output, and a small shell runs them rather than another copy
// of the race-instrumented test binary. The tests that use it need
// PostgreSQL (TEST_DATABASE_URL) and run in CI on Linux, which has sh.
func fakeHostCommand(ctx context.Context, out string, exit int) *exec.Cmd {
	return exec.CommandContext(ctx, "sh", "-c", `printf '%s' "$1"; exit "$2"`, "sh", out, strconv.Itoa(exit))
}

// TestVulnerabilityHostFixes fixes a server's own packages through a real
// agent with a fake package manager, /proc and systemd: candidates the
// package manager offers, compared with the fixes by dpkg's rules; a
// package the repositories cannot fix, explained by OSV; an install of the
// exact versions, a restart of the service still running the old library,
// verification by rescanning, and the kernel fix waiting for a restart
// outside a maintenance window, then verified once the server restarted.
func TestVulnerabilityHostFixes(t *testing.T) {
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
	empty := &http.Server{Handler: &fakeImages{exports: map[string]int{}, images: map[string][]string{}, containers: []map[string]any{}}}
	go empty.Serve(listener)
	defer empty.Close()
	hostRoot := filepath.Join(dir, "host")
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(hostRoot, name)), 0700)
		os.WriteFile(filepath.Join(hostRoot, name), []byte(content), 0600)
	}
	installed := map[string]string{"libssl3": "3.0.11-1~deb12u1", "linux-image-amd64": "6.1.106-3", "zlib1g": "1:1.2.13.dfsg-1", "bash": "5.2"}
	var mu sync.Mutex
	writeStatus := func() {
		status := ""
		for _, name := range []string{"bash", "libssl3", "linux-image-amd64", "zlib1g"} {
			status += "Package: " + name + "\nVersion: " + installed[name] + "\n\n"
		}
		write("var/lib/dpkg/status", status)
	}
	write("etc/os-release", "ID=debian\nVERSION_ID=12\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n")
	writeStatus()
	// The processes: nginx still maps the replaced libssl.
	procRoot := filepath.Join(dir, "procroot")
	proc := func(pid, comm, cgroup, maps string) {
		for name, content := range map[string]string{"comm": comm, "cgroup": cgroup, "maps": maps} {
			os.MkdirAll(filepath.Join(procRoot, "proc", pid), 0700)
			os.WriteFile(filepath.Join(procRoot, "proc", pid, name), []byte(content+"\n"), 0600)
		}
	}
	proc("1", "systemd", "0::/init.scope", "")
	proc("812", "nginx", "0::/system.slice/nginx.service", "7f00-7f10 r-xp 00000000 08:01 1234 /usr/lib/x86_64-linux-gnu/libssl.so.3 (deleted)")

	// The package manager: what it offers, dpkg's comparisons, installs.
	offered := map[string]string{"libssl3": "3.0.15-1~deb12u1", "linux-image-amd64": "6.1.112-1", "zlib1g": "1:1.2.13.dfsg-1"}
	newer := map[[2]string]bool{
		{"3.0.15-1~deb12u1", "3.0.11-1~deb12u1"}: true, {"6.1.112-1", "6.1.106-3"}: true,
	}
	equal := map[[2]string]bool{{"3.0.15-1~deb12u1", "3.0.15-1~deb12u1"}: true, {"6.1.112-1", "6.1.112-1"}: true}
	ran := []string{}
	runner := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		line := strings.TrimPrefix(name+" "+strings.Join(args, " "), "chroot "+hostRoot+" ")
		out, exit := "", 0
		f := strings.Fields(line)
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, line)
		switch {
		case strings.HasPrefix(line, "apt-cache policy "):
			for _, p := range f[2:] {
				out += fmt.Sprintf("%s:\n  Installed: %s\n  Candidate: %s\n  Version table:\n     %s 500\n        500 http://security.debian.org/debian-security bookworm-security/main amd64 Packages\n", p, installed[p], offered[p], offered[p])
			}
		case strings.HasPrefix(line, "dpkg --compare-versions "):
			pair := [2]string{f[2], f[4]}
			if (f[3] == "gt" && !newer[pair]) || (f[3] == "eq" && !equal[pair]) {
				exit = 1
			}
		case strings.HasPrefix(line, "apt-get install "):
			for _, spec := range f[4:] {
				if p, v, ok := strings.Cut(spec, "="); ok {
					installed[p] = v
				}
			}
			writeStatus()
		case line == "dpkg -L libssl3 linux-image-amd64":
			out = "/lib/x86_64-linux-gnu/libssl.so.3\n/boot/vmlinuz-6.1.0-26-amd64\n"
		case strings.HasPrefix(line, "systemctl is-active"):
			out = "active\n"
		}
		return fakeHostCommand(ctx, out, exit)
	}
	// OSV knows where zlib's fix is.
	osv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/vulns/CVE-2023-45853" {
			w.WriteHeader(404)
			return
		}
		fmt.Fprint(w, `{"affected":[{"package":{"ecosystem":"Debian:13","name":"zlib1g"},"ranges":[{"events":[{"introduced":"0"},{"fixed":"1:1.3.dfsg-3"}]}]}]}`)
	}))
	defer osv.Close()

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "hostfixes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
		"libssl3":           {{Advisory: "CVE-2023-5363", Fixed: "3.0.15-1~deb12u1", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"linux-image-amd64": {{Advisory: "CVE-2024-26925", Fixed: "6.1.112-1", Status: "fixed", Severity: "HIGH", Score: 7.8, Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"zlib1g":            {{Advisory: "CVE-2023-45853", Fixed: "1:1.3.dfsg-1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"bash":              {{Advisory: "TEMP-0841856-B18BAF", Status: "affected", Severity: "LOW", Ecosystem: "debian"}},
	}}
	app.Vulns.Dir = filepath.Join(dir, "work")
	app.Vulns.OSVURL = osv.URL
	// The server's boot time; restarting it is outside this test.
	booted := time.Now().Add(-48 * time.Hour)
	app.Vulns.HostBoot = func(context.Context, string) (time.Time, error) {
		mu.Lock()
		defer mu.Unlock()
		return booted, nil
	}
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
	call("POST", "/api/auth/setup", map[string]string{"username": "host-admin", "password": "host-long-password", "setupToken": "setup"}, 200)
	var key struct{ Key string }
	json.Unmarshal(call("POST", "/api/agent-keys", map[string]any{"name": "hosts", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{}}, 201), &key)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "web-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"), Socket: socket,
		CAFile: filepath.Join(dir, "ca.pem"), HostRoot: hostRoot, OSUpdates: true, OSCommand: runner, ProcRoot: procRoot})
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
	policy["patching"] = map[string]any{"osv": true, "reboot": "sometimes"}
	call("PUT", "/api/vulnerabilities/policy", policy, 400)
	policy["patching"] = map[string]any{"osv": true}
	policy["remediation"] = map[string]any{"batchSize": 1, "failureLimit": 5, "healthSeconds": 5}
	call("PUT", "/api/vulnerabilities/policy", policy, 200)
	if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server, "host": true}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	state, output := wait(call("POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": server}, 202))
	if state != "succeeded" {
		t.Fatal(output)
	}
	type finding struct{ ID, Advisory, FixState, Workflow string }
	find := func(advisory string) finding {
		t.Helper()
		var page struct{ Items []finding }
		json.Unmarshal(call("GET", "/api/vulnerabilities/findings?state=all", nil, 200), &page)
		for _, f := range page.Items {
			if f.Advisory == advisory {
				return f
			}
		}
		t.Fatalf("%s not found", advisory)
		return finding{}
	}
	states := map[string]string{}
	for _, a := range []string{"CVE-2023-5363", "CVE-2024-26925", "CVE-2023-45853", "TEMP-0841856-B18BAF"} {
		states[a] = find(a).FixState
	}
	if fmt.Sprint(states) != "map[CVE-2023-45853:no-candidate CVE-2023-5363:available CVE-2024-26925:available TEMP-0841856-B18BAF:no-fix]" {
		t.Fatalf("fix states %v\n%s", states, output)
	}
	var fixes struct {
		Candidates []struct {
			Source   string
			Verdicts []struct{ FindingID, Verdict, Evidence string }
		}
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/findings/"+find("CVE-2023-5363").ID+"/fixes", nil, 200), &fixes)
	if len(fixes.Candidates) != 1 || fixes.Candidates[0].Source != "os-package" || !strings.Contains(fmt.Sprint(fixes.Candidates[0].Verdicts), "apt offers libssl3 3.0.15-1~deb12u1 from bookworm-security/main, at or above the fix 3.0.15-1~deb12u1 (dpkg --compare-versions 3.0.15-1~deb12u1 eq 3.0.15-1~deb12u1)") {
		t.Fatalf("libssl fixes %+v", fixes)
	}
	// Checking changed nothing on the server. systemctl's questions are not
	// changes, and Core asks them on its own schedule (the agent's facts list
	// the enabled units), so only the commands that act count.
	asks := regexp.MustCompile(`^systemctl (list-unit-files|list-units|is-active|is-enabled|show)\b`)
	mu.Lock()
	checked := slices.Clone(ran)
	mu.Unlock()
	for _, r := range checked {
		if strings.HasPrefix(r, "apt-get") || (strings.HasPrefix(r, "systemctl") && !asks.MatchString(r)) {
			t.Fatalf("the check ran %s", r)
		}
	}

	var plan struct {
		ID    string
		Items []struct {
			Action, Detail, Command string
			Packages                []struct{ Name, From, To string }
		}
	}
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch web-01", "filter": map[string]any{"environment": server}}, 200), &plan)
	actions := map[string]string{}
	for _, item := range plan.Items {
		actions[item.Action] = item.Detail
		if item.Action == "install-packages" && (len(item.Packages) != 2 || item.Command != "apt-get update && apt-get install -y --only-upgrade libssl3=3.0.15-1~deb12u1 linux-image-amd64=6.1.112-1") {
			t.Fatalf("install %+v", item)
		}
	}
	if len(actions) != 3 || !strings.Contains(actions["no-candidate"], "zlib1g: no newer package than 1:1.2.13.dfsg-1 (the fix is 1:1.3.dfsg-1)") || !strings.Contains(actions["no-candidate"], "OSV: CVE-2023-45853 is fixed in Debian:13 1:1.3.dfsg-3") ||
		!strings.Contains(actions["install-packages"], "restarts afterwards") || actions["no-fix"] == "" {
		t.Fatalf("plan %+v", actions)
	}
	call("PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{}, 200)
	mu.Lock()
	ran = nil
	mu.Unlock()
	state, output = wait(call("POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	var runs []struct {
		Status string
		Steps  []struct {
			Action, Status, Detail string
			Host                   *struct {
				Restarted []string
				Reboot    string
				Pending   bool
			}
		}
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &runs)
	var step *struct {
		Action, Status, Detail string
		Host                   *struct {
			Restarted []string
			Reboot    string
			Pending   bool
		}
	}
	for i := range runs[0].Steps {
		if runs[0].Steps[i].Action == "install-packages" {
			step = &runs[0].Steps[i]
		}
	}
	if state != "succeeded" || runs[0].Status != "needs-you" || step == nil || step.Status != "restart-needed" || !strings.HasPrefix(step.Detail, "Restart Needed: installed and healthy; 1 findings verified, and 1 wait until the Server restarts") || step.Host == nil || !slices.Equal(step.Host.Restarted, []string{"nginx.service"}) || !step.Host.Pending || !strings.Contains(step.Host.Reboot, "no maintenance window is set") {
		t.Fatalf("%s %+v\n%s", state, runs, output)
	}
	installs := []string{}
	mu.Lock()
	acted := slices.Clone(ran)
	mu.Unlock()
	for _, r := range acted {
		if regexp.MustCompile(`^(apt-get|systemctl try-restart)`).MatchString(r) {
			installs = append(installs, r)
		}
	}
	if !slices.Equal(installs, []string{"apt-get update", "apt-get install -y --only-upgrade libssl3=3.0.15-1~deb12u1 linux-image-amd64=6.1.112-1", "systemctl try-restart nginx.service"}) {
		t.Fatalf("ran %q", installs)
	}
	// libssl is verified now; the kernel waits for a restart.
	if f := find("CVE-2023-5363"); f.Workflow != "verified" {
		t.Fatalf("libssl %+v", f)
	}
	if f := find("CVE-2024-26925"); f.Workflow != "fix_pending" {
		t.Fatalf("kernel %+v", f)
	}
	// After a restart, the next scan verifies the kernel fix.
	mu.Lock()
	booted = time.Now()
	mu.Unlock()
	if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server, "host": true}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	if f := find("CVE-2024-26925"); f.Workflow != "verified" {
		t.Fatalf("kernel after the restart %+v", f)
	}
}
