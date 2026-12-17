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
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestRemediationKernelUpgrade fixes findings on versioned kernel packages
// through a real agent with a fake apt and /proc: the fix check asks about
// the flavour's metapackages, and the plan has one kernel-upgrade step that
// installs them. An install that brings no newer kernel is unchanged; with
// a policy that leaves restarts to a person the restart is a hand step and
// the findings stay fix pending; a restart into the old kernel fails the
// step; a restart into the new kernel leaves only the removal of the old
// kernel, which WeManageIt never runs, and the scan after it verifies the
// findings. A container that was unhealthy before never fails the step.
func TestRemediationKernelUpgrade(t *testing.T) {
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
	// The processes and the running kernel.
	procRoot := filepath.Join(dir, "procroot")
	os.MkdirAll(filepath.Join(procRoot, "proc", "1"), 0700)
	for name, content := range map[string]string{"comm": "systemd", "cgroup": "0::/init.scope", "maps": ""} {
		os.WriteFile(filepath.Join(procRoot, "proc", "1", name), []byte(content+"\n"), 0600)
	}
	running := func(release string) {
		os.MkdirAll(filepath.Join(procRoot, "proc", "sys", "kernel"), 0700)
		os.WriteFile(filepath.Join(procRoot, "proc", "sys", "kernel", "osrelease"), []byte(release+"\n"), 0600)
	}
	oldKernel := []string{"linux-image-6.12.69+deb13-cloud-amd64", "linux-headers-6.12.69+deb13-cloud-amd64", "linux-headers-6.12.69+deb13-common", "linux-kbuild-6.12.69+deb13"}
	newKernel := []string{"linux-image-6.12.73+deb13-cloud-amd64", "linux-headers-6.12.73+deb13-cloud-amd64", "linux-headers-6.12.73+deb13-common", "linux-kbuild-6.12.73+deb13"}
	var mu sync.Mutex
	installed := map[string]string{}
	writeStatus := func() {
		names := []string{}
		for name := range installed {
			names = append(names, name)
		}
		sort.Strings(names)
		status := ""
		for _, name := range names {
			status += "Package: " + name + "\nVersion: " + installed[name] + "\n\n"
		}
		write("var/lib/dpkg/status", status)
	}
	// reset is the server before the kernel upgrade: it runs the old kernel.
	reset := func() {
		mu.Lock()
		defer mu.Unlock()
		installed = map[string]string{"linux-image-cloud-amd64": "6.12.69-1", "linux-headers-cloud-amd64": "6.12.69-1"}
		for _, k := range oldKernel {
			installed[k] = "6.12.69-1"
		}
		writeStatus()
		running("6.12.69+deb13-cloud-amd64")
	}
	write("etc/os-release", "ID=debian\nVERSION_ID=13\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n")
	reset()
	offered := map[string]string{"linux-image-cloud-amd64": "6.12.73-1", "linux-headers-cloud-amd64": "6.12.73-1"}
	rank := map[string]int{"6.12.69-1": 1, "6.12.73-1": 2}
	ran := []string{}
	runner := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		line := strings.TrimPrefix(name+" "+strings.Join(args, " "), "chroot "+hostRoot+" ")
		out, exit := "", 0
		f := strings.Fields(line)
		mu.Lock()
		ran = append(ran, line)
		switch {
		case strings.HasPrefix(line, "apt-cache policy "):
			for _, p := range f[2:] {
				have, candidate := installed[p], installed[p]
				if offered[p] != "" {
					candidate = offered[p]
				}
				if have == "" {
					have = "(none)"
				}
				if candidate == "" {
					candidate = "(none)"
				}
				out += fmt.Sprintf("%s:\n  Installed: %s\n  Candidate: %s\n  Version table:\n     %s 500\n        500 http://deb.debian.org/debian-security trixie-security/main amd64 Packages\n", p, have, candidate, candidate)
			}
		case strings.HasPrefix(line, "dpkg --compare-versions "):
			a, b := rank[f[2]], rank[f[4]]
			if (f[3] == "gt" && a <= b) || (f[3] == "eq" && a != b) {
				exit = 1
			}
		case strings.HasPrefix(line, "apt-get install ") && slices.Contains(f, "-s"):
			for _, spec := range f[5:] {
				p, v, _ := strings.Cut(spec, "=")
				out += "Inst " + p + " [" + installed[p] + "] (" + v + " Debian-Security:13/stable-security [amd64])\n"
			}
		case strings.HasPrefix(line, "apt-get install "):
			for _, spec := range f[4:] {
				p, v, _ := strings.Cut(spec, "=")
				if installed[p] == v {
					out += p + " is already the newest version (" + installed[p] + ").\n"
					continue
				}
				// The metapackages depend on the next kernel's packages.
				installed[p] = v
				for _, k := range newKernel {
					if (p == "linux-image-cloud-amd64") == strings.HasPrefix(k, "linux-image-") {
						installed[k] = v
					}
				}
			}
			writeStatus()
		}
		mu.Unlock()
		return fakeHostCommand(ctx, out, exit)
	}

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "remediation_kernel_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{17}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	advisories := map[string][]vulnscan.Finding{}
	for _, k := range oldKernel {
		advisories[k] = []vulnscan.Finding{{Advisory: "CVE-2026-32001", Fixed: "6.12.73-1", Status: "fixed", Severity: "HIGH", Score: 7.8, Ecosystem: "debian"}}
	}
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: advisories}
	app.Vulns.Dir = filepath.Join(dir, "work")
	// Restarting the server: the fake boots the kernel next says.
	booted := time.Now().Add(-48 * time.Hour)
	next := ""
	restarts := 0
	app.Vulns.HostBoot = func(context.Context, string) (time.Time, error) {
		mu.Lock()
		defer mu.Unlock()
		return booted, nil
	}
	app.Vulns.Restart = func(_ context.Context, _ string, out io.Writer) (time.Time, time.Time, error) {
		mu.Lock()
		defer mu.Unlock()
		restarts++
		before := booted
		booted = time.Now()
		if next != "" {
			running(next)
		}
		fmt.Fprintln(out, "The server is restarting.")
		return before, booted, nil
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
	call("POST", "/api/auth/setup", map[string]string{"username": "kernel-admin", "password": "kernel-long-password", "setupToken": "setup"}, 200)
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
	setReboot := func(reboot string) {
		var policy map[string]any
		json.Unmarshal(call("GET", "/api/vulnerabilities/policy", nil, 200), &policy)
		policy["patching"] = map[string]any{"reboot": reboot}
		policy["remediation"] = map[string]any{"batchSize": 1, "failureLimit": 5, "healthSeconds": 5}
		call("PUT", "/api/vulnerabilities/policy", policy, 200)
	}
	setReboot("never")
	scan := func() {
		t.Helper()
		if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server, "host": true}, 202)); state != "succeeded" {
			t.Fatal(output)
		}
	}
	type item struct {
		Action, Detail, Command string
		Packages                []struct{ Name, From, To string }
		Findings                []struct{ ID, Package string }
	}
	// plan scans and checks the server, and plans and reviews its findings.
	plan := func(name string) (string, []item) {
		t.Helper()
		scan()
		if state, output := wait(call("POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": server}, 202)); state != "succeeded" {
			t.Fatal(output)
		}
		var p struct {
			ID    string
			Items []item
		}
		json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": name, "filter": map[string]any{"environment": server}}, 200), &p)
		call("PUT", "/api/vulnerabilities/plans/"+p.ID+"/review", map[string]any{}, 200)
		return p.ID, p.Items
	}
	type host struct {
		Reboot, Kernel, KernelAfter string
		Pending                     bool
	}
	type step struct {
		Action, Status, Detail string
		Manual, Pending        []string
		Host                   *host
	}
	run := func(planID string) (string, step, string) {
		t.Helper()
		state, output := wait(call("POST", "/api/vulnerabilities/plans/"+planID+"/runs", map[string]any{"when": "now"}, 202))
		var runs []struct{ Steps []step }
		json.Unmarshal(call("GET", "/api/vulnerabilities/runs?plan="+planID, nil, 200), &runs)
		for _, r := range runs {
			for _, s := range r.Steps {
				if s.Action == "kernel-upgrade" {
					return state, s, output
				}
			}
		}
		t.Fatalf("no kernel-upgrade step\n%s", output)
		return "", step{}, ""
	}
	workflows := func() map[string]string {
		t.Helper()
		var page struct {
			Items []struct{ Package, Workflow, FixState string }
		}
		json.Unmarshal(call("GET", "/api/vulnerabilities/findings", nil, 200), &page)
		out := map[string]string{}
		for _, f := range page.Items {
			out[f.Package] = f.Workflow
		}
		return out
	}
	removed := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := []string{}
		for _, r := range ran {
			if strings.Contains(r, "autoremove") || strings.Contains(r, "purge") || strings.Contains(r, "apt-get remove") || strings.Contains(r, "dpkg -r") || strings.Contains(r, "dpkg -P") {
				out = append(out, r)
			}
		}
		return out
	}
	stillOld := func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, k := range oldKernel {
			if installed[k] == "" {
				return false
			}
		}
		return true
	}
	already := "Already unhealthy or stopped before the step, so its health check does not count them: proxy (unhealthy)."

	// The plan: one kernel-upgrade step with every versioned kernel finding,
	// installing the installed metapackages at the versions apt offers.
	planID, items := plan("Kernel")
	var kernel *item
	for i := range items {
		switch items[i].Action {
		case "kernel-upgrade":
			kernel = &items[i]
		case "upgrade-packages", "no-candidate", "install-packages":
			t.Fatalf("kernel findings in %s: %+v", items[i].Action, items[i])
		}
	}
	if kernel == nil || len(kernel.Findings) != 4 || len(kernel.Packages) != 2 || kernel.Packages[0].Name != "linux-image-cloud-amd64" || kernel.Packages[0].From != "6.12.69-1" || kernel.Packages[0].To != "6.12.73-1" || kernel.Packages[1].Name != "linux-headers-cloud-amd64" ||
		kernel.Command != "apt-get update && apt-get install -y --only-upgrade linux-image-cloud-amd64=6.12.73-1 linux-headers-cloud-amd64=6.12.73-1" ||
		!strings.Contains(kernel.Detail, "The server needs a restart to run it, which follows the restart policy") || !strings.Contains(kernel.Detail, "apt-get autoremove --purge") {
		t.Fatalf("plan %+v", items)
	}
	// Checking changed nothing on the server.
	mu.Lock()
	checked := slices.Clone(ran)
	mu.Unlock()
	for _, r := range checked {
		if strings.HasPrefix(r, "apt-get") {
			t.Fatalf("the check ran %s", r)
		}
	}
	// A dry run checks the metapackages, not the old kernel's packages, which
	// nothing newer replaces under their own names.
	wait(call("POST", "/api/vulnerabilities/plans/"+planID+"/dry-run", nil, 202))
	var dry struct {
		DryRun struct {
			Steps []struct {
				Action string
				Reboot bool
				Checks []struct {
					Name, Detail string
					OK           bool
				}
			}
		}
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/plans/"+planID, nil, 200), &dry)
	checks := map[string]string{}
	for _, s := range dry.DryRun.Steps {
		if s.Action != "kernel-upgrade" {
			continue
		}
		for _, c := range s.Checks {
			checks[c.Name] = fmt.Sprint(c.OK, " ", c.Detail)
		}
		if !s.Reboot {
			t.Fatalf("dry run without the restart %+v", s)
		}
	}
	if checks["Versions"] != "true The planned versions are still what the package manager would install" || !strings.HasPrefix(checks["Simulation"], "true") {
		t.Fatalf("dry run %v", checks)
	}
	mu.Lock()
	for _, r := range ran {
		if strings.HasPrefix(r, "apt-get install") && !strings.Contains(r, " -s ") {
			t.Fatalf("the dry run ran %s", r)
		}
	}
	mu.Unlock()

	// apt offers nothing newer by the time it runs: waiting on upstream, nothing is
	// installed and the findings stay open.
	mu.Lock()
	offered = map[string]string{}
	mu.Unlock()
	state, s, output := run(planID)
	if state != "succeeded" || s.Status != "waiting-upstream" || !strings.Contains(s.Detail, "apt offers no newer version of linux-image-cloud-amd64 6.12.69-1 (the plan expected 6.12.73-1)") ||
		strings.Contains(output, "apt-get install") ||
		s.Host == nil || s.Host.Reboot != "not needed" || restarts != 0 || strings.Contains(output, "Unhealthy") {
		t.Fatalf("unchanged %s %+v\n%s", state, s, output)
	}
	for p, w := range workflows() {
		if w == "fix_pending" || w == "verified" {
			t.Fatalf("%s is %s after an unchanged step", p, w)
		}
	}

	// The policy leaves restarts to a person: the step ends Restart Needed,
	// says what is left by hand, and the findings are fix pending.
	mu.Lock()
	offered = map[string]string{"linux-image-cloud-amd64": "6.12.73-1", "linux-headers-cloud-amd64": "6.12.73-1"}
	mu.Unlock()
	planID, _ = plan("Kernel, restart by hand")
	state, s, output = run(planID)
	if state != "succeeded" || s.Status != "restart-needed" || len(s.Pending) != 4 || s.Host == nil || !s.Host.Pending || !strings.Contains(s.Host.Reboot, "the policy leaves restarts to you") || restarts != 0 ||
		!strings.Contains(s.Detail, "Restart Needed: installed the next kernel (linux-image-cloud-amd64 6.12.73-1, linux-headers-cloud-amd64 6.12.73-1). 4 of 4 findings stay open until the Server runs it and a rescan verifies them") ||
		!strings.Contains(s.Detail, "web-01 needs a restart to run the new kernel") || !strings.Contains(s.Detail, "check that uname -r no longer shows 6.12.69+deb13-cloud-amd64, then remove the old kernel packages: apt-get autoremove --purge") ||
		len(s.Manual) != 1 || !strings.Contains(output, already) || strings.Contains(output, "Unhealthy") {
		t.Fatalf("restart by hand %s %+v\n%s", state, s, output)
	}
	for _, k := range oldKernel {
		if w := workflows()[k]; w != "fix_pending" {
			t.Fatalf("%s is %q, not fix pending", k, w)
		}
	}
	// Still running the old kernel: it stays installed and the findings
	// stay fix pending after a scan.
	scan()
	if !stillOld() || len(removed()) > 0 {
		t.Fatalf("old kernel removed: %v", removed())
	}
	for _, k := range oldKernel {
		if w := workflows()[k]; w != "fix_pending" {
			t.Fatalf("%s is %q after a scan without a restart", k, w)
		}
	}

	// The policy restarts, but the server boots the old kernel again: the
	// step fails, and the old kernel is kept.
	reset()
	setReboot("always")
	planID, _ = plan("Kernel, boots the old one")
	state, s, output = run(planID)
	if state != "failed" || s.Status != "failed" || restarts != 1 || !strings.Contains(s.Detail, "web-01 restarted but still runs the kernel 6.12.69+deb13-cloud-amd64, not the one just installed") ||
		!stillOld() || len(removed()) > 0 {
		t.Fatalf("old kernel booted %s %+v\n%s", state, s, output)
	}

	// The policy restarts into the new kernel: only the removal of the old
	// kernel is left, and WeManageIt does not run it.
	reset()
	mu.Lock()
	next = "6.12.73+deb13-cloud-amd64"
	mu.Unlock()
	planID, _ = plan("Kernel, restarted")
	state, s, output = run(planID)
	if state != "succeeded" || s.Status != "manual" || restarts != 2 || s.Host == nil || s.Host.Pending || s.Host.Kernel != "6.12.69+deb13-cloud-amd64" || s.Host.KernelAfter != "6.12.73+deb13-cloud-amd64" ||
		!strings.Contains(s.Detail, "web-01 restarted and runs the kernel 6.12.73+deb13-cloud-amd64 now; remove the old kernel packages: apt-get autoremove --purge (it keeps the running kernel)") ||
		!stillOld() || len(removed()) > 0 || strings.Contains(output, "Unhealthy") {
		t.Fatalf("restarted %s %+v\n%s", state, s, output)
	}
	// The person removes the old kernel; the next scan verifies the findings.
	mu.Lock()
	for _, k := range oldKernel {
		delete(installed, k)
	}
	writeStatus()
	mu.Unlock()
	scan()
	var page struct {
		Items []struct{ Package, Workflow string }
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/findings?state=all", nil, 200), &page)
	verified := []string{}
	for _, f := range page.Items {
		if f.Workflow == "verified" {
			verified = append(verified, f.Package)
		}
	}
	sort.Strings(verified)
	want := slices.Clone(oldKernel)
	sort.Strings(want)
	if !slices.Equal(verified, want) {
		t.Fatalf("verified %v, want %v", verified, want)
	}
}
