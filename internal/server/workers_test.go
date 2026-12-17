package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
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
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
	"wemanageit/internal/worker"
)

// TestWorkers runs Actions on a worker that connects over HTTPS: Deno,
// Python and PowerShell natively on this host, routed by tag, with
// progress, results and peak memory; priorities, debouncing and
// cancellation; the init script, autoscaling and a worker that stops
// responding; service logs; run history filters, search, resolution,
// details and scrubbing; retention; and the SSH runtime.
func TestWorkers(t *testing.T) {
	raw, deno, python := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN"), os.Getenv("WMI_TEST_PYTHON")
	if raw == "" || deno == "" || python == "" {
		t.Skip("TEST_DATABASE_URL, DENO_BIN and WMI_TEST_PYTHON required")
	}
	// The worker finds interpreters on its PATH.
	path := []string{filepath.Dir(deno), filepath.Dir(python)}
	if pwsh := os.Getenv("WMI_TEST_PWSH"); pwsh != "" {
		path = append(path, filepath.Dir(pwsh))
	}
	t.Setenv("PATH", strings.Join(append(path, os.Getenv("PATH")), string(os.PathListSeparator)))
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "workers_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{21}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	app.Workers.Liveness = 2 * time.Second
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone, logsDone := make(chan error, 1), make(chan struct{})
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	go func() { defer close(logsDone); app.ServiceLogs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
		<-logsDone
	}()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	type job struct {
		ID, State, Tag, Output, ResolvedBy string
		Remote                             bool
		PeakMemory                         *int64
		Priority                           int
		StartedAt                          *time.Time
		Progress                           *struct {
			Percent *float64
			Message string
		}
	}
	get := func(jobID string) job {
		var j job
		json.Unmarshal(call("GET", "/api/jobs/"+jobID, nil, 200), &j)
		return j
	}
	wait := func(jobID string) job {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if j := get(jobID); j.State != "pending" && j.State != "running" {
				return j
			}
		}
		t.Fatalf("execution %s did not finish: %+v", jobID, get(jobID))
		return job{}
	}
	action := func(name, runtime, script string, settings map[string]any) (string, int) {
		t.Helper()
		var a struct {
			ID      string
			Version int
		}
		json.Unmarshal(call("POST", "/api/actions", map[string]any{"name": name, "runtime": runtime, "script": script, "settings": settings}, 200), &a)
		return a.ID, a.Version
	}
	run := func(actionID string, version int, args map[string]any) string {
		t.Helper()
		return id(call("POST", "/api/actions/"+actionID+"/run", map[string]any{"version": version, "arguments": args}, 202))
	}

	call("POST", "/api/auth/setup", map[string]string{"username": "workers-admin", "password": "workers-admin-password", "setupToken": "setup"}, 200)
	scaler, _ := action("scaler", "deno", "export function main(group: string, desired: number, current: number) { return { group, desired, current }; }\n", nil)
	call("POST", "/api/worker-groups", map[string]any{"name": "GPU", "tags": []string{"gpu"}}, 400)
	call("POST", "/api/worker-groups", map[string]any{"name": "gpu", "tags": []string{"gpu"}, "concurrency": 1, "initScript": "echo init-ran",
		"autoscale": map[string]any{"enabled": true, "min": 0, "max": 3, "actionId": scaler, "cooldownSeconds": 30}}, 200)
	var tok struct{ Token string }
	json.Unmarshal(call("POST", "/api/worker-groups/gpu/token", nil, 200), &tok)
	if !strings.HasPrefix(tok.Token, "wmw_") {
		t.Fatalf("token %q", tok.Token)
	}
	// Workers keep their own secrets here, not in the user's configuration.
	secrets := t.TempDir()
	t.Setenv("WMI_WORKER_SECRET_FILE", filepath.Join(secrets, "default.secret"))
	wctx, stopW := context.WithCancel(ctx)
	wdone := make(chan error, 1)
	var wlog bytes.Buffer
	go func() {
		wdone <- worker.New(worker.Options{URL: srv.URL, Token: tok.Token, Name: "w1", Heartbeat: 200 * time.Millisecond, Poll: 100 * time.Millisecond, Log: &wlog,
			SecretFile: filepath.Join(secrets, "w1.secret")}).Run(wctx)
	}()
	defer func() {
		stopW()
		<-wdone
	}()

	// Deno on the worker, routed by tag, with progress and peak memory.
	call("POST", "/api/actions", map[string]any{"name": "bad tag", "runtime": "sql", "script": "select 1", "settings": map[string]any{"tag": "gpu"}}, 400)
	denoID, denoV := action("render", "deno", "export function main(n: number) {\n  console.log('WMI_PROGRESS {\"percent\": 50, \"message\": \"halfway\"}');\n  return { doubled: n * 2, where: Deno.build.os };\n}\n", map[string]any{"tag": "gpu"})
	j := wait(run(denoID, denoV, map[string]any{"n": 21}))
	if j.State != "succeeded" || !j.Remote || j.Tag != "gpu" || !strings.Contains(j.Output, "on worker w1") || j.Progress == nil || j.Progress.Message != "halfway" || *j.Progress.Percent != 50 {
		t.Fatalf("deno on the worker %+v", j)
	}
	if j.PeakMemory == nil || *j.PeakMemory <= 0 {
		t.Fatalf("peak memory %+v", j.PeakMemory)
	}
	var details struct {
		Inputs struct{ Arguments map[string]any }
		Result json.RawMessage
	}
	json.Unmarshal(call("GET", "/api/jobs/"+j.ID+"/details", nil, 200), &details)
	if !strings.Contains(string(details.Result), `"doubled":42`) || details.Inputs.Arguments["n"] != 21.0 {
		t.Fatalf("details %+v %s", details.Inputs, details.Result)
	}
	// An untagged Action still runs on Core.
	coreID, coreV := action("local", "deno", "export function main() { return 'core'; }\n", nil)
	if j := wait(run(coreID, coreV, nil)); j.State != "succeeded" || j.Remote {
		t.Fatalf("untagged run %+v", j)
	}
	// Python and PowerShell natively on the worker's host.
	pyID, pyV := action("py", "python", "def main(name: str):\n    print('WMI_PROGRESS {\"percent\": 100}')\n    return {'hello': name}\n", map[string]any{"tag": "gpu"})
	if j := wait(run(pyID, pyV, map[string]any{"name": "worker"})); j.State != "succeeded" || !j.Remote {
		t.Fatalf("python on the worker %+v", j)
	}
	if os.Getenv("WMI_TEST_PWSH") != "" {
		psID, psV := action("ps", "powershell", "param([string]$who = 'host')\nWrite-Output \"hi $who\"\n", map[string]any{"tag": "gpu"})
		if j := wait(run(psID, psV, map[string]any{"who": "pwsh"})); j.State != "succeeded" || !strings.Contains(j.Output, "hi pwsh") {
			t.Fatalf("powershell on the worker %+v", j)
		}
	}

	// The bundled runner: Core enrolls it from the shared token, a script
	// set to run on WeManageIt goes to it when it offers the language, and
	// it never runs one unsandboxed.
	runnerToken := "wmw_" + strings.Repeat("5e", 24)
	if err := app.Workers.EnsureRunner(ctx, runnerToken); err != nil {
		t.Fatal(err)
	}
	if err := app.Workers.EnsureRunner(ctx, runnerToken); err != nil {
		t.Fatal("enrolling twice:", err)
	}
	rctx, stopR := context.WithCancel(ctx)
	rdone := make(chan error, 1)
	go func() {
		rdone <- worker.New(worker.Options{URL: srv.URL, Token: runnerToken, Name: "runner-1", Heartbeat: 200 * time.Millisecond, Poll: 100 * time.Millisecond, Log: io.Discard,
			SecretFile: filepath.Join(secrets, "runner.secret"), Sandbox: worker.RunnerSandbox()}).Run(rctx)
	}()
	var placement struct{ Runner struct{ Workers int } }
	for deadline := time.Now().Add(10 * time.Second); placement.Runner.Workers == 0 && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		json.Unmarshal(call("GET", "/api/actions/placement", nil, 200), &placement)
	}
	if placement.Runner.Workers != 1 {
		t.Fatalf("the runner did not report in: %+v", placement)
	}
	onCoreID, onCoreV := action("on core", "python", "def main():\n    return {'where': 'runner'}\n", nil)
	j = wait(run(onCoreID, onCoreV, nil))
	if j.Tag != "wmi-runner" || !j.Remote || !strings.Contains(j.Output, "on worker runner-1") {
		t.Fatalf("python on WeManageIt did not go to the runner: %+v", j)
	}
	if sandbox.Available() == nil {
		if j.State != "succeeded" || !strings.Contains(j.Output, "process sandbox") {
			t.Fatalf("runner run %+v", j)
		}
	} else if j.State != "failed" || !strings.Contains(j.Output, "must run in a process sandbox") {
		t.Fatalf("the runner ran a script without a sandbox: %+v", j)
	}
	stopR()
	<-rdone

	// Priorities: with the queue paused, the higher-priority run starts
	// first on a worker that runs one at a time.
	call("PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 30, "paused": true}, 200)
	lowID, lowV := action("low", "deno", "export function main() { return 'low'; }\n", map[string]any{"tag": "gpu", "priority": -5})
	highID, highV := action("high", "deno", "export function main() { return 'high'; }\n", map[string]any{"tag": "gpu", "priority": 50})
	low, high := run(lowID, lowV, nil), run(highID, highV, nil)
	call("PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 30, "paused": false}, 200)
	jl, jh := wait(low), wait(high)
	if jh.Priority != 50 || !jh.StartedAt.Before(*jl.StartedAt) {
		t.Fatalf("priority order: high %v low %v", jh.StartedAt, jl.StartedAt)
	}

	// Debouncing: a newer run replaces the pending one.
	debID, debV := action("debounced", "deno", "export function main(n: number) { return n; }\n", map[string]any{"debounceSeconds": 2})
	first := run(debID, debV, map[string]any{"n": 1})
	second := run(debID, debV, map[string]any{"n": 2})
	if j := get(first); j.State != "cancelled" {
		t.Fatalf("debounced run %+v", j)
	}
	if j := wait(second); j.State != "succeeded" || time.Since(*j.StartedAt) > time.Minute {
		t.Fatalf("debounced second %+v", j)
	}

	// Cancelling a run on the worker stops it.
	slowID, slowV := action("slow", "deno", "export async function main() { console.log('sleeping'); await new Promise((r) => setTimeout(r, 60000)); return 'late'; }\n", map[string]any{"tag": "gpu"})
	slow := run(slowID, slowV, nil)
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && !strings.Contains(get(slow).Output, "sleeping"); time.Sleep(100 * time.Millisecond) {
	}
	call("POST", "/api/jobs/"+slow+"/cancel", nil, 200)
	if j := wait(slow); j.State != "cancelled" || strings.Contains(j.Output, "late") {
		t.Fatalf("cancelled on the worker %+v", j)
	}

	// The worker's own logs, and its init script, reach Core.
	var groups []struct {
		Name    string
		Workers []struct {
			Name     string
			Alive    bool
			OS       string
			Runtimes []string
		}
	}
	json.Unmarshal(call("GET", "/api/worker-groups", nil, 200), &groups)
	if len(groups) != 1 || len(groups[0].Workers) != 1 || !groups[0].Workers[0].Alive || groups[0].Workers[0].OS == "" {
		t.Fatalf("groups %+v", groups)
	}
	var lines []struct{ Source, Message string }
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		json.Unmarshal(call("GET", "/api/service-logs?source=worker:gpu/w1&q=init", nil, 200), &lines)
		if len(lines) > 0 {
			break
		}
	}
	if len(lines) == 0 || !strings.Contains(lines[0].Message, "init") {
		t.Fatalf("worker logs %+v\n%s", lines, wlog.String())
	}

	// Autoscaling runs the scaling Action when the queue needs a different
	// number of workers.
	app.Workers.Supervise(ctx, map[string]time.Time{})
	var events []struct{ Kind, Message string }
	json.Unmarshal(call("GET", "/api/worker-groups/gpu/events", nil, 200), &events)
	scaled := false
	for _, e := range events {
		scaled = scaled || (e.Kind == "autoscale" && strings.Contains(e.Message, "Scaling from 1 to 0"))
	}
	if !scaled {
		t.Fatalf("events %+v", events)
	}

	// A worker that stops responding fails what it ran.
	stopW()
	<-wdone
	wdone <- nil
	call("PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 30, "paused": false}, 200)
	ghost := worker.New(worker.Options{URL: srv.URL, Token: tok.Token, Name: "ghost", Heartbeat: time.Hour, Poll: 50 * time.Millisecond, Log: io.Discard,
		SecretFile: filepath.Join(secrets, "ghost.secret")})
	gctx, stopGhost := context.WithCancel(ctx)
	go ghost.Run(gctx)
	lost := run(slowID, slowV, nil)
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && get(lost).State != "running"; time.Sleep(100 * time.Millisecond) {
	}
	stopGhost()
	db.Exec(ctx, `UPDATE workers SET last_seen=now()-interval '1 minute' WHERE name='ghost'`)
	app.Workers.Supervise(ctx, map[string]time.Time{"gpu": time.Now()})
	if j := get(lost); j.State != "failed" || !strings.Contains(j.Output, "stopped responding") {
		t.Fatalf("lost worker's run %+v", j)
	}

	// Run history: by runnable and date, by content, and resolving.
	var page struct {
		Items []job
	}
	from := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	json.Unmarshal(call("GET", "/api/jobs?resource=action:"+denoID+"&from="+url.QueryEscape(from), nil, 200), &page)
	if len(page.Items) != 1 || page.Items[0].ID != j.ID && page.Items[0].Tag != "gpu" {
		t.Fatalf("by runnable %+v", page.Items)
	}
	json.Unmarshal(call("GET", "/api/jobs?q=stopped+responding", nil, 200), &page)
	if len(page.Items) != 1 || page.Items[0].ID != lost {
		t.Fatalf("search %+v", page.Items)
	}
	call("POST", "/api/jobs/"+high+"/resolve", map[string]any{"resolved": true}, 409)
	call("POST", "/api/jobs/"+lost+"/resolve", map[string]any{"resolved": true, "note": "worker rebooted"}, 200)
	json.Unmarshal(call("GET", "/api/jobs?state=failed&resolved=false", nil, 200), &page)
	for _, it := range page.Items {
		if it.ID == lost {
			t.Fatal("resolved runs are filtered out")
		}
	}
	if j := get(lost); j.ResolvedBy != "workers-admin" {
		t.Fatalf("resolved %+v", j)
	}
	// Scrubbing deletes arguments, output and result.
	if err = app.Jobs.Scrub(ctx, high); err != nil {
		t.Fatal(err)
	}
	if j := get(high); !strings.Contains(j.Output, "deleted after use") {
		t.Fatalf("scrubbed %+v", j)
	}

	// SSH: a script runs with bash on a host over SSH.
	bash := os.Getenv("WMI_TEST_BASH")
	if bash != "" {
		addr, fingerprint := sshServer(t, ctx, bash)
		call("PUT", "/api/stack-values/BUILD_HOST", map[string]any{"value": fmt.Sprintf("host: %s\nuser: deploy\npassword: hunter2\nfingerprint: %s\n", addr, fingerprint), "secret": true}, 200)
		sshID, sshV := action("remote shell", "ssh", "echo \"args: $WMI_ARGS\"\necho 'WMI_RESULT {\"ok\": true}'\n", map[string]any{"ssh": "BUILD_HOST"})
		j := wait(run(sshID, sshV, map[string]any{"target": "web"}))
		if j.State != "succeeded" || !strings.Contains(j.Output, `args: {"target":"web"}`) {
			t.Fatalf("ssh run %+v", j)
		}
		json.Unmarshal(call("GET", "/api/jobs/"+j.ID+"/details", nil, 200), &details)
		if string(details.Result) != `{"ok": true}` && string(details.Result) != `{"ok":true}` {
			t.Fatalf("ssh result %s", details.Result)
		}
		call("PUT", "/api/stack-values/WRONG_HOST", map[string]any{"value": fmt.Sprintf("host: %s\nuser: deploy\npassword: hunter2\nfingerprint: SHA256:nope\n", addr), "secret": true}, 200)
		badID, badV := action("wrong host", "ssh", "echo hi\n", map[string]any{"ssh": "WRONG_HOST"})
		if j := wait(run(badID, badV, nil)); j.State != "failed" || !strings.Contains(j.Output, "does not match") {
			t.Fatalf("pinned host key %+v", j)
		}
	}

	// Retention deletes old finished runs.
	call("PUT", "/api/jobs/settings", map[string]any{"concurrency": 2, "timeoutMinutes": 30, "retentionDays": 1}, 200)
	db.Exec(ctx, `UPDATE jobs SET finished_at=now()-interval '3 days' WHERE id::text=$1`, low)
	if n, err := app.Jobs.Prune(ctx); err != nil || n != 1 {
		t.Fatalf("prune %d %v", n, err)
	}
	call("GET", "/api/jobs/"+low, nil, 404)
}

// sshServer serves SSH with a password, running exec requests with bash.
func sshServer(t *testing.T, ctx context.Context, bash string) (string, string) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(key)
	config := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if c.User() == "deploy" && string(p) == "hunter2" {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	config.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, requests, err := nc.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range requests {
							if req.Type != "exec" {
								req.Reply(false, nil)
								continue
							}
							req.Reply(true, nil)
							cmd := exec.CommandContext(ctx, bash, "-s")
							cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
							status := 0
							if err := cmd.Run(); err != nil {
								status = 1
							}
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status)}))
							return
						}
					}()
				}
			}()
		}
	}()
	return l.Addr().String(), ssh.FingerprintSHA256(signer.PublicKey())
}
