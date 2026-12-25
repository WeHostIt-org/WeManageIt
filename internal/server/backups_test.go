package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/backup"
	"wemanageit/internal/cli"
	"wemanageit/internal/modules/backups"
	"wemanageit/internal/platform"
)

func TestDatabaseBackups(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// Three restores of every table take minutes on a busy machine; go test's
	// -timeout is the real limit.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	// A plain pool: OpenDatabase would prepare the shared public schema too,
	// and wait for every other test package that does.
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schemaURL := func(prefix string) string {
		schema := prefix + strings.ReplaceAll(platform.ID(), "-", "")
		if _, err := root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
		u, _ := url.Parse(raw)
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()
		return u.String()
	}
	sourceURL, copyURL := schemaURL("backups_test_"), schemaURL("backups_copy_")
	db, err := platform.OpenDatabase(ctx, sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	dir := t.TempDir()
	app.Backups.Dir = dir
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 20 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			stopWorker()
			app.stopLeader() // The rest of Core's background work stops with it.
			if err := <-workerDone; err != nil {
				t.Error(err)
			}
		}
	}
	defer stop()
	// Restore tells a running Core by the dispatcher's lock; wait for it. The
	// dispatcher gives each connection 15 seconds and tries again, so a busy
	// database server takes several tries: only the test's own limit ends it.
	for ; !app.Jobs.Health().Leader; time.Sleep(20 * time.Millisecond) {
		if ctx.Err() != nil {
			t.Fatalf("the jobs dispatcher did not start: %+v", app.Jobs.Health())
		}
	}

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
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
	wait := func(data []byte) {
		t.Helper()
		var j struct{ ID, State, Output string }
		json.Unmarshal(data, &j)
		for ctx.Err() == nil {
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+j.ID, nil, 200), &j)
			if j.State == "succeeded" {
				return
			}
			if j.State == "failed" || j.State == "cancelled" {
				t.Fatalf("job %s: %s", j.State, j.Output)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("job did not finish: %+v", j)
	}
	overview := func() backups.Overview {
		var o backups.Overview
		json.Unmarshal(call(admin, "GET", "/api/backups", nil, 200), &o)
		return o
	}

	// Nobody owns the default procedure before setup, so it waits.
	if err = app.Backups.EnsureDefault(ctx); err != nil {
		t.Fatal(err)
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "backup-admin", "password": "backup-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "backup-viewer", "password": "backup-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "backup-viewer", "password": "backup-viewer-password"}, 200)
	for i := 0; i < 2; i++ {
		if err = app.Backups.EnsureDefault(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var procedure, expression, timezone string
	var count int
	if err = db.QueryRow(ctx, `SELECT p.id,s.expression,s.timezone,(SELECT count(*) FROM procedures) FROM procedures p JOIN schedules s ON s.procedure_id=p.id WHERE p.name=$1`, backups.DefaultName).Scan(&procedure, &expression, &timezone, &count); err != nil {
		t.Fatal(err)
	}
	if expression != "0 3 * * *" || timezone != "UTC" || count != 1 {
		t.Fatalf("default schedule %s %s, %d procedures", expression, timezone, count)
	}
	o := overview()
	if len(o.Snapshots) != 0 || o.Settings.Retention != 14 || len(o.Schedules) != 1 || o.Schedules[0].Name != backups.DefaultName || o.Directory != dir {
		t.Fatalf("overview %+v", o)
	}
	call(viewer, "GET", "/api/backups", nil, 403)
	call(viewer, "POST", "/api/backups", nil, 403)

	// Manual snapshots and the default Procedure both write snapshots.
	wait(call(admin, "POST", "/api/backups", nil, 202))
	wait(call(admin, "POST", "/api/procedures/"+procedure+"/run", map[string]int{"version": 1}, 202))
	o = overview()
	if len(o.Snapshots) != 2 || o.Snapshots[0].Trigger != "procedure" || o.Snapshots[1].Trigger != "manual" || o.Snapshots[1].Actor != "backup-admin" || o.Snapshots[0].Tables < 20 || o.Snapshots[0].Rows == 0 {
		t.Fatalf("snapshots %+v", o.Snapshots)
	}
	// Retention removes the oldest after the next snapshot.
	var settings backups.Settings
	json.Unmarshal(call(admin, "PUT", "/api/backups/settings", map[string]int{"retention": 2, "version": o.Settings.Version}, 200), &settings)
	call(admin, "PUT", "/api/backups/settings", map[string]int{"retention": 2, "version": o.Settings.Version}, 409)
	call(admin, "PUT", "/api/backups/settings", map[string]int{"retention": 0, "version": settings.Version}, 400)
	oldest := o.Snapshots[1].Name
	time.Sleep(1100 * time.Millisecond)
	wait(call(admin, "POST", "/api/backups", nil, 202))
	o = overview()
	if len(o.Snapshots) != 2 || o.Snapshots[1].Name == oldest {
		t.Fatalf("retention kept %+v", o.Snapshots)
	}
	if _, err = os.Stat(filepath.Join(dir, oldest+".json")); !os.IsNotExist(err) {
		t.Fatal("pruning left the metadata file")
	}

	// Download checks the name and serves a complete snapshot.
	call(admin, "GET", "/api/backups/..%2Fmaster.key/download", nil, 400)
	call(admin, "GET", "/api/backups/wemanageit-20000101-000000.sql.gz/download", nil, 404)
	call(viewer, "GET", "/api/backups/"+o.Snapshots[0].Name+"/download", nil, 403)
	file := call(admin, "GET", "/api/backups/"+o.Snapshots[0].Name+"/download", nil, 200)
	if s, err := backup.Inspect(bytes.NewReader(file)); err != nil || s.Tables != o.Snapshots[0].Tables {
		t.Fatalf("downloaded snapshot %+v %v", s, err)
	}
	call(admin, "DELETE", "/api/backups/"+o.Snapshots[1].Name, nil, 200)
	if o = overview(); len(o.Snapshots) != 1 {
		t.Fatalf("delete %+v", o.Snapshots)
	}
	var audits int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('backup.download','backup.remove','backup.settings','backup.default-procedure')`).Scan(&audits); err != nil || audits != 4 {
		t.Fatalf("audit entries %d %v", audits, err)
	}

	// The CLI works remotely through the API with an administrator key.
	var created struct{ Key string }
	json.Unmarshal(call(admin, "POST", "/api/me/api-keys", map[string]any{"name": "backups", "role": "admin", "days": 1}, 201), &created)
	work := t.TempDir()
	env := map[string]string{"WMI_CONFIG": filepath.Join(work, "cli.json"), "WMI_URL": srv.URL, "WMI_API_KEY": created.Key, "DATABASE_URL": sourceURL, "DATA_DIR": filepath.Dir(dir)}
	wmi := func(stdin string, args ...string) (int, string) {
		t.Helper()
		var out bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &out, Getenv: func(k string) string { return env[k] }, PollInterval: 20 * time.Millisecond}
		return c.Run(ctx, args), out.String()
	}
	if code, out := wmi("", "backups", "create"); code != 0 || !strings.Contains(out, "Wrote wemanageit-") {
		t.Fatalf("backups create %d %s", code, out)
	}
	if code, out := wmi("", "backups", "list"); code != 0 || strings.Count(out, "wemanageit-") != 2 {
		t.Fatalf("backups list %d %s", code, out)
	}
	saved := filepath.Join(work, "latest.sql.gz")
	if code, out := wmi("", "backups", "download", "latest", "--out", saved); code != 0 || !strings.Contains(out, "Saved") {
		t.Fatalf("backups download %d %s", code, out)
	}

	// Restore refuses while Core runs, asks first, then reverts the data.
	restoreArgs := []string{"admin", "database", "restore", saved, "--dir", dir}
	if code, out := wmi("yes\n", restoreArgs...); code != 1 || !strings.Contains(out, "Core is running") {
		t.Fatalf("restore under a running Core: %d %s", code, out)
	}
	stop()
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'after-backup','x','viewer')`, platform.ID()); err != nil {
		t.Fatal(err)
	}
	if code, out := wmi("no\n", restoreArgs...); code != 1 || !strings.Contains(out, "cancelled") {
		t.Fatalf("unconfirmed restore %d %s", code, out)
	}
	if code, out := wmi("yes\n", restoreArgs...); code != 0 || !strings.Contains(out, "Restored latest.sql.gz") {
		t.Fatalf("restore %d %s", code, out)
	}
	db.Reset() // Pooled connections cached plans for the replaced tables.
	if err = db.QueryRow(ctx, `SELECT count(*) FROM users WHERE username='after-backup'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("restore kept later rows: %d %v", count, err)
	}
	if code, out := wmi("", "admin", "database", "restore", "--latest", "--dir", dir, "--yes"); code != 0 {
		t.Fatalf("restore latest %d %s", code, out)
	}

	// A direct backup with retention, and a copy that boots as a new Core.
	cliDir := filepath.Join(work, "direct")
	for i := 0; i < 2; i++ {
		if code, out := wmi("", "admin", "database", "backup", "--dir", cliDir, "--keep", "1"); code != 0 {
			t.Fatalf("direct backup %d %s", code, out)
		}
		time.Sleep(1100 * time.Millisecond)
	}
	if list, err := backups.List(cliDir); err != nil || len(list) != 1 || list[0].Trigger != "cli" {
		t.Fatalf("direct backups %+v %v", list, err)
	}
	// Count the audit rows the copy must hold before copying: the running
	// Core may audit more afterwards, which the copy rightly lacks.
	var a, b int
	db.QueryRow(ctx, `SELECT count(*) FROM audit`).Scan(&a)
	if code, out := wmi("", "admin", "database", "copy", "--to", copyURL, "--yes"); code != 0 || !strings.Contains(out, "Copied") {
		t.Fatalf("copy %d %s", code, out)
	}
	copied, err := platform.OpenDatabase(ctx, copyURL)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	again, err := New(copied, vault, "unused", t.TempDir(), false)
	if err != nil {
		t.Fatalf("Core on the copied database: %v", err)
	}
	other := httptest.NewServer(again)
	defer other.Close()
	login, _ := http.NewRequestWithContext(ctx, "POST", other.URL+"/api/auth/login", strings.NewReader(`{"username":"backup-admin","password":"backup-long-password"}`))
	login.Header.Set("X-WMI-Request", "1")
	login.Header.Set("Content-Type", "application/json")
	res, err := client().Do(login)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("sign in on the copy: %v %v", res, err)
	}
	res.Body.Close()
	copied.QueryRow(ctx, `SELECT count(*) FROM audit`).Scan(&b)
	if a == 0 || b < a {
		t.Fatalf("copied audit rows %d of %d", b, a)
	}
}
