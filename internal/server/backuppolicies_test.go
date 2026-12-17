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
)

// TestBackupPolicyHelperProcess stands in for a database dump.
func TestBackupPolicyHelperProcess(t *testing.T) {
	if os.Getenv("BACKUP_HELPER") != "1" {
		return
	}
	if d, err := time.ParseDuration(os.Getenv("HELPER_SLEEP")); err == nil {
		time.Sleep(d)
	}
	// A recovery check: HELPER_CHECK is path=content under WMI_RESTORE_DIR.
	if check := os.Getenv("HELPER_CHECK"); check != "" && os.Getenv("WMI_BACKUP_PHASE") == "check" {
		rel, want, _ := strings.Cut(check, "=")
		b, err := os.ReadFile(filepath.Join(os.Getenv("WMI_RESTORE_DIR"), filepath.FromSlash(rel)))
		if err != nil || string(b) != want {
			fmt.Printf("%s holds %q (%v)\n", rel, b, err)
			os.Exit(1)
		}
		fmt.Printf("%s intact\n", rel)
		os.Exit(0)
	}
	fmt.Print("dump-contents\n")
	fmt.Fprintf(os.Stderr, "dumping with %q\n", os.Getenv("DB_PASSWORD"))
	os.Exit(0)
}

// TestBackupPolicies runs backup policies end to end: the full server over
// TLS, a real enrolled agent with backups enabled, real restic and a Docker
// volume list on a Unix socket. It covers repositories with write-only
// secrets, validation, the source preview, a partial run with a repository
// that rejects the password, volumes added since the last run, the managed
// Procedure and Schedule, a scheduled run, and deletion.
func TestBackupPolicies(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	resticName := os.Getenv("WMI_TEST_RESTIC")
	if resticName == "" {
		resticName = "restic"
	}
	restic, err := exec.LookPath(resticName)
	if err != nil {
		t.Skip("restic required (set WMI_TEST_RESTIC)")
	}
	// No fixed budget: the waits below fail when nothing moves for
	// stall, and go test's own timeout bounds the rest.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const stall = 2 * time.Minute
	dir := t.TempDir()
	for name, content := range map[string]string{"app/config.yml": "setting: 1", "app/cache.tmp": "temporary", "volumes/db/_data/table": "rows", "volumes/new/_data/file": "new"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700)
		os.WriteFile(filepath.Join(dir, name), []byte(content), 0600)
	}

	// The Docker socket only answers the volume list.
	var mu sync.Mutex
	volumes := []map[string]string{{"Name": "db", "Driver": "local", "Mountpoint": filepath.Join(dir, "volumes", "db", "_data")}}
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	docker := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"Volumes": volumes})
	})}
	go docker.Serve(listener)
	defer docker.Close()

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "backup_policies_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{6}, 32))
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
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		c := *srv.Client()
		c.Jar = jar
		return &c
	}
	admin, viewer := client(), client()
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "backup-admin", "password": "backup-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "backup-viewer", "password": "backup-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "backup-viewer", "password": "backup-viewer-password"}, 200)

	var key struct{ Key string }
	json.Unmarshal(call(admin, "POST", "/api/agent-keys", map[string]any{"name": "backups", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{"storage"}}, 201), &key)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "storage-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"), Socket: socket, CAFile: filepath.Join(dir, "ca.pem"), Backups: true, BackupCommands: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.Run(agentCtx) }()
	defer func() { stopAgent(); <-agentDone }()
	var server string
	for deadline := time.Now().Add(stall); server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var servers []struct {
			ID     string
			Online bool
		}
		json.Unmarshal(call(admin, "GET", "/api/agents", nil, 200), &servers)
		if len(servers) == 1 && servers[0].Online {
			server = servers[0].ID
		}
	}
	if server == "" {
		t.Fatal("agent did not enroll")
	}
	local := id(call(admin, "POST", "/api/environments", map[string]any{"name": "local", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200))

	// Repositories: secrets are write-only and kept when left empty.
	for _, bad := range []map[string]any{
		{"name": "x", "url": "ftp://backups", "password": "p"},
		{"name": "x", "url": filepath.Join(dir, "x")},
		{"name": "x", "url": filepath.Join(dir, "x"), "password": "p", "env": map[string]string{"RESTIC_PASSWORD": "p"}},
		{"name": "x", "url": filepath.Join(dir, "x"), "password": "p", "env": map[string]string{"AWS_ACCESS_KEY_ID": "k"}},
	} {
		call(admin, "POST", "/api/backup-repositories", bad, 400)
	}
	call(viewer, "GET", "/api/backup-repositories", nil, 403)
	primary := id(call(admin, "POST", "/api/backup-repositories", map[string]any{"name": "primary", "url": filepath.Join(dir, "repo-a"), "password": "repository-password", "env": map[string]string{"HTTPS_PROXY": "http://key-id-value.invalid:1"}}, 200))
	call(admin, "PUT", "/api/backup-repositories/"+primary, map[string]any{"name": "primary", "url": filepath.Join(dir, "repo-a"), "env": map[string]string{"HTTPS_PROXY": ""}, "version": 1}, 200)
	offsiteDir := filepath.Join(dir, "repo-b")
	cmd := exec.Command(restic, "init", "--quiet")
	cmd.Env = append(os.Environ(), "RESTIC_REPOSITORY="+offsiteDir, "RESTIC_PASSWORD=different", "RESTIC_CACHE_DIR="+filepath.Join(dir, "cache"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("restic init: %v %s", err, b)
	}
	offsite := id(call(admin, "POST", "/api/backup-repositories", map[string]any{"name": "offsite", "url": offsiteDir, "password": "different"}, 200))
	listed := string(call(admin, "GET", "/api/backup-repositories", nil, 200))
	if strings.Contains(listed, "repository-password") || strings.Contains(listed, "key-id-value") || !strings.Contains(listed, `"envKeys":["HTTPS_PROXY"]`) {
		t.Fatalf("repositories %s", listed)
	}

	// Validation and the source preview.
	app1 := filepath.Join(dir, "app")
	sources := []map[string]any{
		{"name": "files", "kind": "path", "paths": []string{app1, filepath.Join(dir, "missing")}},
		{"name": "volumes", "kind": "volumes"},
		{"name": "database", "kind": "command", "command": os.Args[0], "args": []string{"-test.run=^TestBackupPolicyHelperProcess$"}, "filename": "database.sql"},
	}
	input := map[string]any{"name": "nightly", "environmentId": server, "enabled": true, "sources": sources, "excludes": []string{"*.tmp"},
		"env": map[string]string{"BACKUP_HELPER": "1", "DB_PASSWORD": "hunter2-secret"}, "destinations": []map[string]string{{"repositoryId": primary}, {"repositoryId": offsite}},
		"schedule": "0 2 * * *", "timezone": "America/Toronto"}
	with := func(changes map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range input {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}
	for _, bad := range []map[string]any{
		with(map[string]any{"environmentId": local}),
		with(map[string]any{"destinations": []map[string]string{}}),
		with(map[string]any{"sources": []map[string]any{{"name": "Files", "kind": "path", "paths": []string{app1}}}}),
		with(map[string]any{"sources": []map[string]any{{"name": "files", "kind": "path", "paths": []string{"relative/path"}}}}),
		with(map[string]any{"env": map[string]string{"WMI_X": "1"}}),
		with(map[string]any{"schedule": "every night"}),
		with(map[string]any{"hooks": []map[string]any{{"name": "stop", "phase": "during", "command": "true"}}}),
	} {
		call(admin, "POST", "/api/backup-policies", bad, 400)
	}
	call(viewer, "POST", "/api/backup-policies", input, 403)
	var items []struct {
		Kind, Target, Reason string
		Protected            bool
	}
	json.Unmarshal(call(admin, "POST", "/api/backup-policies/preview", map[string]any{"environmentId": server, "sources": sources}, 200), &items)
	if len(items) != 4 || !items[0].Protected || items[1].Protected || items[2].Target != "db" || !items[3].Protected {
		t.Fatalf("preview %+v", items)
	}
	call(admin, "POST", "/api/backup-policies/preview", map[string]any{"environmentId": local, "sources": sources}, 400)

	// Saving with a schedule creates its Procedure and Schedule.
	policy := id(call(admin, "POST", "/api/backup-policies", input, 200))
	call(admin, "POST", "/api/backup-policies", input, 409)
	// The offsite password changes after the policy was accepted.
	call(admin, "PUT", "/api/backup-repositories/"+offsite, map[string]any{"name": "offsite", "url": offsiteDir, "password": "wrong-password", "version": 1}, 200)
	type policyView struct {
		Version                 int
		NextRun                 *time.Time
		ProcedureID, ScheduleID string
		EnvKeys                 []string
		LastRun                 *struct{ Status string }
		Runs                    []struct {
			Status, Trigger, Error string
			Added                  []string
			Result                 *struct {
				Destinations []struct{ Name, Status string }
			}
		}
	}
	get := func() policyView {
		var p policyView
		json.Unmarshal(call(admin, "GET", "/api/backup-policies/"+policy, nil, 200), &p)
		return p
	}
	p := get()
	if p.NextRun == nil || p.ProcedureID == "" || p.ScheduleID == "" || !slices.Equal(p.EnvKeys, []string{"BACKUP_HELPER", "DB_PASSWORD"}) {
		t.Fatalf("policy %+v", p)
	}
	if body := string(call(admin, "GET", "/api/backup-policies", nil, 200)); strings.Contains(body, "hunter2-secret") {
		t.Fatal("variables returned")
	}
	if body := string(call(admin, "GET", "/api/schedules", nil, 200)); !strings.Contains(body, `"name":"Backup policy: nightly"`) || !strings.Contains(body, `"expression":"0 2 * * *"`) {
		t.Fatalf("schedules %s", body)
	}
	if body := string(call(admin, "GET", "/api/procedures/targets", nil, 200)); !strings.Contains(body, `"kind":"backup-policy"`) || !strings.Contains(body, "nightly · storage-01") {
		t.Fatalf("targets %s", body)
	}

	// wait waits for an execution while it makes progress: a new state or
	// more output. It fails, with the output so far, only when nothing
	// moved for stall, so a slow runner is not a failure but a stuck
	// execution says where it stopped.
	wait := func(b []byte) (string, string) {
		t.Helper()
		job := id(b)
		var last struct{ State, Output string }
		moved := time.Now()
		for time.Since(moved) < stall {
			var j struct{ State, Output string }
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
			if j != last {
				last, moved = j, time.Now()
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("job %s made no progress for %s; %s with output:\n%s", job, stall, last.State, last.Output)
		return "", ""
	}
	// The offsite repository rejects the password and a path is missing,
	// so the run is partial and the execution fails.
	state, output := wait(call(admin, "POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "failed" || !strings.Contains(output, "only partly saved") || !strings.Contains(output, "offsite: failed") || !strings.Contains(output, `dumping with "[redacted]"`) || strings.Contains(output, "hunter2-secret") {
		t.Fatalf("%s:\n%s", state, output)
	}
	p = get()
	if len(p.Runs) != 1 || p.Runs[0].Status != "partial" || p.Runs[0].Trigger != "manual" || p.Runs[0].Result == nil || p.Runs[0].Result.Destinations[0].Status != "succeeded" || p.LastRun == nil {
		t.Fatalf("runs %+v", p.Runs)
	}

	// Without the failing parts it succeeds; the variables are kept and a
	// new volume is reported.
	mu.Lock()
	volumes = append(volumes, map[string]string{"Name": "new", "Driver": "local", "Mountpoint": filepath.Join(dir, "volumes", "new", "_data")})
	mu.Unlock()
	sources[0]["paths"] = []string{app1}
	call(admin, "PUT", "/api/backup-policies/"+policy, with(map[string]any{"sources": sources, "env": map[string]string{"BACKUP_HELPER": "", "DB_PASSWORD": ""}, "destinations": []map[string]string{{"repositoryId": primary}}, "version": p.Version}), 200)
	state, output = wait(call(admin, "POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" || !strings.Contains(output, "New volumes since the last backup: new.") || !strings.Contains(output, `dumping with "[redacted]"`) {
		t.Fatalf("%s:\n%s", state, output)
	}
	if p = get(); !slices.Equal(p.Runs[0].Added, []string{"new"}) {
		t.Fatalf("runs %+v", p.Runs)
	}
	call(admin, "DELETE", "/api/backup-repositories/"+primary, nil, 409)

	// The schedule runs the policy through its Procedure.
	if err = app.Schedules.Tick(ctx, p.NextRun.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// The scheduled run goes through its Procedure's execution; wait on
	// that execution's progress once it exists.
	for deadline := time.Now().Add(stall); len(p.Runs) < 3; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("scheduled run did not start: %+v", p.Runs)
		}
		p = get()
	}
	var scheduled string
	app.Audit.DB.QueryRow(ctx, `SELECT job_id::text FROM backup_runs WHERE policy_id=$1 ORDER BY started_at DESC LIMIT 1`, policy).Scan(&scheduled)
	if scheduled != "" {
		wait([]byte(`{"id":"` + scheduled + `"}`))
	}
	for deadline := time.Now().Add(stall); p.Runs[0].Status == "running"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("scheduled run did not finish: %+v", p.Runs)
		}
		p = get()
	}
	if p.Runs[0].Trigger != "procedure" || p.Runs[0].Status != "succeeded" {
		t.Fatalf("scheduled run %+v", p.Runs[0])
	}

	// Disabling turns the Schedule off; clearing the schedule removes it.
	call(admin, "PUT", "/api/backup-policies/"+policy, with(map[string]any{"enabled": false, "sources": sources, "destinations": []map[string]string{{"repositoryId": primary}}, "version": p.Version}), 200)
	if p = get(); p.NextRun != nil || p.ScheduleID == "" {
		t.Fatalf("disabled %+v", p)
	}
	call(admin, "PUT", "/api/backup-policies/"+policy, with(map[string]any{"schedule": "", "sources": sources, "destinations": []map[string]string{{"repositoryId": primary}}, "version": p.Version}), 200)
	if p = get(); p.ScheduleID != "" || p.ProcedureID != "" {
		t.Fatalf("unscheduled %+v", p)
	}
	if body := string(call(admin, "GET", "/api/schedules", nil, 200)); strings.Contains(body, "Backup policy") {
		t.Fatalf("schedule kept: %s", body)
	}

	// Deleting the policy frees its repositories; snapshots stay.
	call(admin, "DELETE", "/api/backup-policies/"+policy, nil, 200)
	call(admin, "DELETE", "/api/backup-repositories/"+primary, nil, 200)
	call(admin, "DELETE", "/api/backup-repositories/"+offsite, nil, 200)
	cmd = exec.Command(restic, "snapshots", "--json")
	cmd.Env = append(os.Environ(), "RESTIC_REPOSITORY="+filepath.Join(dir, "repo-a"), "RESTIC_PASSWORD=repository-password", "RESTIC_CACHE_DIR="+filepath.Join(dir, "cache"))
	b, err := cmd.Output()
	var snapshots []any
	if err != nil || json.Unmarshal(b, &snapshots) != nil || len(snapshots) != 3+4+4 {
		t.Fatalf("snapshots: %v %d", err, len(snapshots))
	}
}
