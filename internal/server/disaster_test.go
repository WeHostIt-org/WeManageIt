package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/backup"
	"wemanageit/internal/platform"
)

// TestDisasterRecoveryDrill rehearses docs/DISASTER-RECOVERY.md: Core is
// lost and rebuilt from its database snapshot and master.key at the same
// address; the server's agent reattaches with its identity; backups
// continue with the stored repository passwords; a replacement server
// restores a lost server's data; and the repository opens with restic
// alone, without Core.
func TestDisasterRecoveryDrill(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: drill\n"})
	repoPath := filepath.Join(f.dir, "drill-repo")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "offsite", "kind": "local", "config": map[string]any{"path": repoPath}, "password": "drill-repository-password"}, 200))
	policy := f.policy("app", []string{filepath.Join(src, "app")}, repo)
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("backup %s:\n%s", state, output)
	}

	// 1. What is kept off Core: a database snapshot and master.key.
	var snapshot bytes.Buffer
	conn, err := f.db.Acquire(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = backup.Dump(f.ctx, conn.Conn(), &snapshot, "drill"); err != nil {
		t.Fatal(err)
	}
	conn.Release()
	keyDir := t.TempDir()
	os.WriteFile(filepath.Join(keyDir, "master.key"), bytes.Repeat([]byte{41}, 32), 0600)

	// 2. Core is lost: its server stops, and its database is gone.
	f.stopAgent()
	address := f.srv.Listener.Addr().String()
	tlsConfig := f.srv.TLS
	f.srv.Close()

	// 3. A new Core: a new database restored from the snapshot, the same
	// master.key, a new data directory, at the same address and certificate.
	raw := os.Getenv("TEST_DATABASE_URL")
	rootDB, err := platform.OpenDatabase(f.ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "drill_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(f.ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(f.ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restoreConn, err := db.Acquire(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = backup.Restore(f.ctx, restoreConn.Conn(), &snapshot); err != nil {
		t.Fatalf("restore: %v", err)
	}
	restoreConn.Release()
	key, err := platform.LoadKey(keyDir)
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(key)
	app, err := NewWithOptions(db, vault, "", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatalf("new Core on the restored database: %v", err)
	}
	defer app.Close()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("the old address: %v", err)
	}
	rebuilt := &httptest.Server{Listener: listener, Config: &http.Server{Handler: app}, TLS: tlsConfig}
	rebuilt.StartTLS()
	defer rebuilt.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	f.srv, f.app, f.db = rebuilt, app, db

	// 4. Sessions and accounts came back; the agent reattaches with its
	// identity, unchanged.
	online := func(name string) string {
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			var servers []struct {
				ID, Name string
				Online   bool
			}
			json.Unmarshal(f.call("GET", "/api/agents", nil, 200), &servers)
			for _, s := range servers {
				if s.Name == name && s.Online {
					return s.ID
				}
			}
		}
		t.Fatalf("%s did not reattach", name)
		return ""
	}
	f.startAgent()
	if id := online("storage-01"); id != f.server {
		t.Fatalf("reattached as %s, not %s", id, f.server)
	}

	// 5. Backups continue: the restored master.key opens the stored
	// repository password.
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" {
		t.Fatalf("backup on the new Core %s:\n%s", state, output)
	}
	f.call("POST", "/api/backup-repositories/"+repo+"/import", map[string]any{"environmentId": f.server}, 200)
	var repos []struct {
		Name      string
		Snapshots int
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if len(repos) != 1 || repos[0].Snapshots != 2 {
		t.Fatalf("catalog %+v", repos)
	}

	// 6. Lost host: a replacement server enrolls and restores the lost
	// server's latest snapshot.
	var enrollment struct{ Key string }
	json.Unmarshal(f.call("POST", "/api/agent-keys", map[string]any{"name": "replacement", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{}}, 201), &enrollment)
	keyFile := filepath.Join(f.dir, "replacement-key")
	os.WriteFile(keyFile, []byte(enrollment.Key), 0600)
	replacementConfig := f.agentConfig
	replacementConfig.Name, replacementConfig.KeyFile, replacementConfig.StateFile = "replacement-01", keyFile, filepath.Join(f.dir, "replacement", "identity.json")
	replacement, err := agent.New(replacementConfig)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan error, 1)
	go func() { done <- replacement.Run(ctx) }()
	defer func() { cancel(); <-done }()
	newServer := online("replacement-01")
	tree := filepath.ToSlash(filepath.Join(src, "app"))
	if vol := filepath.VolumeName(src); vol != "" {
		tree = "/" + strings.TrimSuffix(vol, ":") + tree[len(vol):]
	}
	target := filepath.Join(f.dir, "replacement-restore")
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/restore", map[string]any{"environmentId": newServer, "path": tree, "target": target}, 202))
	if state != "succeeded" {
		t.Fatalf("restore on the replacement %s:\n%s", state, output)
	}
	if b, err := os.ReadFile(filepath.Join(target, "config.yml")); err != nil || string(b) != "setting: drill\n" {
		t.Fatalf("restored %q %v", b, err)
	}

	// 7. Without Core: the repository opens with restic and its password.
	out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + repoPath, "RESTIC_PASSWORD=drill-repository-password"}, "snapshots", "--json", "--no-lock")
	var snaps []struct{ Tags []string }
	if err != nil || json.Unmarshal([]byte(out), &snaps) != nil || len(snaps) != 2 || !strings.Contains(strings.Join(snaps[0].Tags, ","), "wmi:policy:"+policy) {
		t.Fatalf("restic alone: %v %s", err, out)
	}
}
