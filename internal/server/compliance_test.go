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
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// TestComplianceHelper is a fake host command for TestCompliance: it
// prints COMPLIANCE_OUT.
func TestComplianceHelper(t *testing.T) {
	if os.Getenv("COMPLIANCE_HELPER") != "1" {
		return
	}
	fmt.Print(os.Getenv("COMPLIANCE_OUT"))
	os.Exit(0)
}

// TestCompliance scans a server through a real agent with a fake host
// (files, /proc and commands): findings with evidence, a waiver that
// applies at once and one that waits for an approval, a host baseline and
// the drift a new account causes, a policy holding a privileged Compose
// deploy for an approval of exactly that content, and reports.
func TestCompliance(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// A bound for the whole test, setup included, which takes minutes on a
	// busy runner; go test's -timeout is the real limit.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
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
	var mu sync.Mutex
	write := func(name, content string) {
		mu.Lock()
		defer mu.Unlock()
		os.MkdirAll(filepath.Dir(filepath.Join(hostRoot, name)), 0700)
		os.WriteFile(filepath.Join(hostRoot, name), []byte(content), 0600)
	}
	write("etc/os-release", "ID=debian\nVERSION_ID=12\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n")
	passwd := "root:x:0:0:root:/root:/bin/bash\ntoor:x:0:0::/root:/bin/sh\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\n"
	write("etc/passwd", passwd)
	write("etc/shadow", "root:!:19000::::::\ntoor:$6$salt$secrethash:19000::::::\nwww-data:*:19000::::::\n")
	write("etc/group", "root:x:0:\nsudo:x:27:toor\n")
	write("etc/sudoers", "root ALL=(ALL:ALL) ALL\ndeploy ALL=(ALL) NOPASSWD: ALL\n")
	write("usr/sbin/sshd", "")
	write("var/lib/dpkg/status", "Package: openssh-server\nVersion: 1:9.2p1-2\n\n")
	procRoot := filepath.Join(dir, "procroot")
	for k, v := range map[string]string{"sys/kernel/randomize_va_space": "2", "sys/net/ipv4/tcp_syncookies": "1", "sys/kernel/osrelease": "6.1.0", "modules": "overlay 1 0 - Live\n"} {
		os.MkdirAll(filepath.Dir(filepath.Join(procRoot, "proc", k)), 0700)
		os.WriteFile(filepath.Join(procRoot, "proc", k), []byte(v+"\n"), 0600)
	}
	runner := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		line := strings.TrimPrefix(name+" "+strings.Join(args, " "), "chroot "+hostRoot+" ")
		out := ""
		switch {
		case strings.HasPrefix(line, "/usr/sbin/sshd -T"):
			out = "passwordauthentication yes\npermitrootlogin prohibit-password\npermitemptypasswords no\nmaxauthtries 6\nx11forwarding no\n"
		case strings.HasPrefix(line, "systemctl list-unit-files"):
			out = "ssh.service enabled enabled\ntelnet.socket enabled enabled\n"
		case strings.HasPrefix(line, "timedatectl"):
			out = "yes\nyes\n"
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestComplianceHelper$")
		cmd.Env = append(os.Environ(), "COMPLIANCE_HELPER=1", "COMPLIANCE_OUT="+out)
		return cmd
	}

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "compliance_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	wait := func(b []byte) (string, string) {
		t.Helper()
		var j struct{ ID string }
		json.Unmarshal(b, &j)
		// Bounded by the test's own context, not a fixed time: on a busy
		// runner an execution can take minutes to be started.
		var s struct{ State, Output string }
		for ctx.Err() == nil {
			json.Unmarshal(call("GET", "/api/jobs/"+j.ID, nil, 200), &s)
			if s.State == "succeeded" || s.State == "failed" || s.State == "cancelled" {
				return s.State, s.Output
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("job did not finish: %s %q", s.State, s.Output)
		return "", ""
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "comp-admin", "password": "comp-long-password", "setupToken": "setup"}, 200)
	var me struct{ ID string }
	json.Unmarshal(call("GET", "/api/me", nil, 200), &me)
	var key struct{ Key string }
	json.Unmarshal(call("POST", "/api/agent-keys", map[string]any{"name": "comp", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{"prod"}}, 201), &key)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "web-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"), Socket: socket,
		CAFile: filepath.Join(dir, "ca.pem"), HostRoot: hostRoot, OSCommand: runner, ProcRoot: procRoot})
	if err != nil {
		t.Fatal(err)
	}
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.Run(agentCtx) }()
	defer func() { stopAgent(); <-agentDone }()
	var server string
	for deadline := time.Now().Add(20 * time.Second); server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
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
	var envs []struct{ ID, Endpoint string }
	json.Unmarshal(call("GET", "/api/environments", nil, 200), &envs)
	envID := ""
	for _, e := range envs {
		if e.Endpoint == "agent://"+server {
			envID = e.ID
		}
	}
	if envID == "" {
		t.Fatalf("no environment for agent %s: %+v", server, envs)
	}
	asset := "server:" + envID

	// A scan of the Linux benchmark through the agent.
	state, output := wait(call("POST", "/api/compliance/scans", map[string]any{"asset": asset, "benchmarks": []string{"linux-l1"}}, 202))
	if state != "succeeded" {
		t.Fatalf("scan %s: %s", state, output)
	}
	type finding struct {
		ID, CheckID, State, Severity string
		Evidence                     json.RawMessage
	}
	findings := func(stateFilter string) map[string]finding {
		var page struct{ Items []finding }
		json.Unmarshal(call("GET", "/api/compliance/findings?state="+stateFilter+"&asset="+url.QueryEscape(asset), nil, 200), &page)
		out := map[string]finding{}
		for _, f := range page.Items {
			out[f.CheckID] = f
		}
		return out
	}
	open := findings("open")
	for _, check := range []string{"linux.ssh.password-auth", "linux.users.uid0", "linux.sudo.nopasswd", "linux.services.legacy", "linux.ssh.max-auth-tries"} {
		if _, ok := open[check]; !ok {
			t.Fatalf("%s not found open\n%s\n%s", check, call("GET", "/api/compliance/assets/"+url.PathEscape(asset), nil, 200), output)
		}
	}
	if !strings.Contains(string(open["linux.users.uid0"].Evidence), "toor") {
		t.Fatalf("uid0 evidence %s", open["linux.users.uid0"].Evidence)
	}
	if _, ok := open["linux.ssh.root-login"]; ok {
		t.Fatal("root login is prohibit-password, yet failed")
	}
	// The shadow hash never left the agent.
	var leaked bool
	db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_facts WHERE facts::text LIKE '%secrethash%')`).Scan(&leaked)
	if leaked {
		t.Fatal("the password hash was stored")
	}
	var overview struct {
		Score struct {
			Effective *float64
			Assets    int
		}
		Basis struct {
			Eligible, Assessed, Checks int
			Benchmarks                 []string
			NewestScan                 *time.Time
		}
		Open map[string]int
	}
	json.Unmarshal(call("GET", "/api/compliance/overview", nil, 200), &overview)
	if overview.Score.Effective == nil || overview.Score.Assets != 1 || overview.Open["critical"] == 0 {
		t.Fatalf("overview %+v", overview)
	}
	// The score says what it rests on.
	if b := overview.Basis; b.Eligible < 1 || b.Assessed != 1 || b.Checks == 0 || len(b.Benchmarks) == 0 || b.NewestScan == nil {
		t.Fatalf("basis %+v", b)
	}

	// A low waiver applies at once; a high one waits for someone else.
	expires := time.Now().Add(30 * 24 * time.Hour).UTC().Format(time.RFC3339)
	var low struct{ ID, Status string }
	json.Unmarshal(call("POST", "/api/compliance/waivers", map[string]any{"findings": []string{open["linux.ssh.max-auth-tries"].ID}, "reason": "Fail2ban limits attempts", "kind": "compensating", "ownerId": me.ID, "expiresAt": expires}, 201), &low)
	if low.Status != "active" || findings("waived")["linux.ssh.max-auth-tries"].State != "waived" {
		t.Fatalf("low waiver %+v", low)
	}
	var high struct{ ID, Status string }
	json.Unmarshal(call("POST", "/api/compliance/waivers", map[string]any{"findings": []string{open["linux.ssh.password-auth"].ID}, "reason": "Legacy jump host", "kind": "accept", "ownerId": me.ID, "expiresAt": expires}, 201), &high)
	if high.Status != "pending" {
		t.Fatalf("high waiver %+v", high)
	}
	call("POST", "/api/compliance/waivers/"+high.ID+"/decision", map[string]any{"approve": true}, 403)
	call("POST", "/api/compliance/waivers", map[string]any{"findings": []string{open["linux.users.uid0"].ID}, "reason": "x", "kind": "accept", "ownerId": me.ID,
		"expiresAt": time.Now().Add(200 * 24 * time.Hour).UTC().Format(time.RFC3339)}, 400)

	// A baseline, then a new account is drift.
	var baseline struct{ ID string }
	json.Unmarshal(call("POST", "/api/compliance/baselines", map[string]any{"name": "web-01", "environmentId": envID}, 201), &baseline)
	call("POST", "/api/compliance/baselines/"+baseline.ID+"/approve", nil, 200)
	write("etc/passwd", passwd+"eve:x:1001:1001::/home/eve:/bin/bash\n")
	if state, output = wait(call("POST", "/api/compliance/scans", map[string]any{"asset": asset, "benchmarks": []string{"linux-l1"}}, 202)); state != "succeeded" {
		t.Fatalf("rescan %s: %s", state, output)
	}
	var drift []struct{ Detector, Key, Kind string }
	json.Unmarshal(call("GET", "/api/compliance/drift?asset="+url.QueryEscape(asset), nil, 200), &drift)
	if len(drift) != 1 || drift[0].Key != "users eve" || drift[0].Kind != "extra" {
		t.Fatalf("drift %+v", drift)
	}
	// A scan that reads only the SSH settings says nothing about the accounts,
	// packages and units: they are not missing, and the new account stays.
	if state, output = wait(call("POST", "/api/compliance/scans", map[string]any{"asset": asset, "benchmarks": []string{"linux-l1"}, "checks": []string{"linux.ssh.max-auth-tries"}}, 202)); state != "succeeded" {
		t.Fatalf("partial scan %s: %s", state, output)
	}
	json.Unmarshal(call("GET", "/api/compliance/drift?asset="+url.QueryEscape(asset), nil, 200), &drift)
	if len(drift) != 1 || drift[0].Key != "users eve" || drift[0].Kind != "extra" {
		t.Fatalf("drift after a partial scan %+v", drift)
	}
	var kept bool
	if err := db.QueryRow(ctx, `SELECT facts ?& ARRAY['users','packages','sshd'] FROM compliance_facts WHERE asset=$1`, asset).Scan(&kept); err != nil || !kept {
		t.Fatalf("a partial scan dropped the other facts (%v)", err)
	}

	// A privileged Compose deploy waits for an approval of that content,
	// on that server, then passes; a changed definition waits again.
	call("POST", "/api/compliance/policies", map[string]any{"template": "no-privileged-without-approval"}, 201)
	var policy struct{ ID string }
	json.Unmarshal(call("POST", "/api/compliance/policies", map[string]any{"template": "approved-registries", "admission": "enforce", "params": map[string]any{"registries": []string{"docker.io"}}}, 201), &policy)
	env := environments.Environment{ID: envID, Name: "web-01"}
	user := platform.WithUser(ctx, platform.User{ID: me.ID, Username: "comp-admin", Role: "admin"})
	compose := "services:\n  web:\n    image: nginx:1.27\n    privileged: true\n"
	err = app.Compliance.ComposeAdmission(user, env, "shop", []string{compose}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Waiting for approval") {
		t.Fatalf("privileged deploy: %v", err)
	}
	var admissionID string
	db.QueryRow(ctx, `SELECT id::text FROM compliance_admissions WHERE outcome='approval'`).Scan(&admissionID)
	app.Compliance.ApprovalResolved(ctx, approvals.Approval{Kind: "compliance", RunID: admissionID, Key: "admission", State: "approved", Responder: "reviewer"})
	if err = app.Compliance.ComposeAdmission(user, env, "shop", []string{compose}, io.Discard); err != nil {
		t.Fatalf("approved deploy: %v", err)
	}
	if err = app.Compliance.ComposeAdmission(user, environments.Environment{ID: "00000000-0000-0000-0000-000000000000"}, "shop", []string{compose}, io.Discard); err == nil {
		t.Fatal("an approval let the change through on another server")
	}
	if err = app.Compliance.ComposeAdmission(user, env, "shop", []string{compose + "    restart: always\n"}, io.Discard); err == nil {
		t.Fatal("an approval let changed content through")
	}
	if err = app.Compliance.ComposeAdmission(user, env, "shop", []string{"services:\n  web:\n    image: quay.io/x/web:1\n"}, io.Discard); err == nil || !strings.Contains(err.Error(), "Blocked by compliance policy") {
		t.Fatalf("registry policy: %v", err)
	}
	var outcomes []string
	var adm []struct{ Outcome string }
	json.Unmarshal(call("GET", "/api/compliance/admissions", nil, 200), &adm)
	for _, a := range adm {
		outcomes = append(outcomes, a.Outcome)
	}
	if !strings.Contains(strings.Join(outcomes, ","), "blocked") || !strings.Contains(strings.Join(outcomes, ","), "approved") {
		t.Fatalf("admissions %v", outcomes)
	}

	// Reports: a PDF and a CSV, both recorded with their hashes.
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/compliance/reports/framework?format=pdf&framework=soc2-2017", nil)
	res, err := admin.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pdf, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !bytes.HasPrefix(pdf, []byte("%PDF")) || res.Header.Get("X-WMI-Report-SHA256") == "" {
		t.Fatalf("pdf report %d %.80s", res.StatusCode, pdf)
	}
	csvBody := call("GET", "/api/compliance/reports/waivers?format=csv", nil, 200)
	if !strings.Contains(string(csvBody), "Fail2ban limits attempts") {
		t.Fatalf("waiver report %s", csvBody)
	}
	var reports []struct{ Kind, SHA256 string }
	json.Unmarshal(call("GET", "/api/compliance/reports", nil, 200), &reports)
	if len(reports) != 2 {
		t.Fatalf("reports %+v", reports)
	}
	var audit int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'compliance.%'`).Scan(&audit)
	if audit < 6 {
		t.Fatalf("only %d compliance audit entries", audit)
	}
}
