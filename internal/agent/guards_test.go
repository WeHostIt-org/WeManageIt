package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// fakeContainers serves Docker's running container list on a Unix socket.
func fakeContainers(t *testing.T, socket string, containers *[]map[string]any) {
	t.Helper()
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(*containers)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
}

// TestBackupRestoreGuards skips in-place restores of paths running
// containers use, restores the rest, and reports each path.
func TestBackupRestoreGuards(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	for name, content := range map[string]string{"app/a.txt": "app", "data/d.txt": "data"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700)
		os.WriteFile(filepath.Join(dir, name), []byte(content), 0600)
	}
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	app, data := filepath.Join(dir, "app"), filepath.Join(dir, "data")
	tree := func(p string) string { return filepath.ToSlash(p) }
	var mounts []BackupMount
	if vol := filepath.VolumeName(dir); vol != "" {
		letter := strings.TrimSuffix(vol, ":")
		tree = func(p string) string { return "/" + letter + filepath.ToSlash(p[len(vol):]) }
		mounts = []BackupMount{{Host: vol + `\`, Agent: vol + `\`}, {Host: "/" + letter, Agent: vol + `\`}}
	}
	socket := filepath.Join(dir, "docker.sock")
	containers := []map[string]any{}
	fakeContainers(t, socket, &containers)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: socket, Backups: true, Restic: restic, BackupMounts: mounts})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dest := agentprotocol.BackupDestination{ID: "a", Name: "primary", Repository: filepath.Join(dir, "repo"), Password: "p"}
	call := func(spec agentprotocol.Backup, action string) []byte {
		t.Helper()
		body, _ := json.Marshal(spec)
		var out bytes.Buffer
		if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &out, http.Header{}); err != nil {
			t.Fatal(err)
		}
		_, line, _ := strings.Cut(out.String(), agentprotocol.BackupResultMarker)
		return []byte(line)
	}
	var run agentprotocol.BackupResult
	json.Unmarshal(call(agentprotocol.Backup{Policy: "p", Name: "app", Host: "server-01", Sources: []agentprotocol.BackupSource{{Name: "files", Kind: "path", Paths: []string{app, data}}},
		Destinations: []agentprotocol.BackupDestination{dest}}, "run"), &run)
	if run.Status != "succeeded" {
		t.Fatalf("backup %+v", run)
	}
	restore := func(dryRun bool) agentprotocol.BackupRestoreResult {
		t.Helper()
		var res agentprotocol.BackupRestoreResult
		json.Unmarshal(call(agentprotocol.Backup{Name: "restore", Destinations: []agentprotocol.BackupDestination{dest}, Restore: &agentprotocol.BackupRestore{
			Snapshot: run.Destinations[0].Snapshots[0].ID, Paths: []string{tree(app), tree(data)}, InPlace: true, Overwrite: "always", DryRun: dryRun}}, "restore"), &res)
		return res
	}
	os.WriteFile(filepath.Join(app, "a.txt"), []byte("app changed"), 0600)
	os.WriteFile(filepath.Join(data, "d.txt"), []byte("data changed"), 0600)
	// A running container bind-mounts the app directory, as Docker names it.
	containers = []map[string]any{{"Names": []string{"/web"}, "Mounts": []map[string]string{{"Type": "bind", "Source": app, "Destination": "/srv"}}}}

	plan := restore(true)
	if plan.Status != "planned" || len(plan.Sources) != 2 || plan.Sources[0].Status != "skipped" || !strings.Contains(plan.Sources[0].Reason, "running containers: web") ||
		plan.Sources[1].Status != "planned" || read("data/d.txt") != "data changed" {
		t.Fatalf("plan %+v", plan)
	}
	res := restore(false)
	if res.Status != "partial" || res.Sources[0].Status != "skipped" || res.Sources[1].Status != "restored" || !strings.Contains(res.Error, "1 of 2 paths") ||
		read("app/a.txt") != "app changed" || read("data/d.txt") != "data" {
		t.Fatalf("partial %+v: %q %q", res, read("app/a.txt"), read("data/d.txt"))
	}
	// A container mounting a directory above the path guards it too.
	containers[0]["Mounts"] = []map[string]string{{"Type": "volume", "Name": "all", "Source": dir, "Destination": "/data"}}
	if res := restore(false); res.Status != "failed" || !strings.Contains(res.Error, "Nothing was restored") {
		t.Fatalf("above %+v", res)
	}
	// Once the container stops, the path is restored.
	containers = []map[string]any{}
	if res := restore(false); res.Status != "restored" || read("app/a.txt") != "app" {
		t.Fatalf("stopped %+v: %q", res, read("app/a.txt"))
	}
}
