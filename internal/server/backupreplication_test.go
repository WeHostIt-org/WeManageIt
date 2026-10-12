package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBackupReplication copies a repository's snapshots into another with
// the real agent and restic copy, records the copy, reads the target's
// catalog, and copies only what is missing the next time.
func TestBackupReplication(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	primary := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	offsite := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "offsite", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "offsite")}, "password": "q"}, 200))
	policy := f.policy("nightly", []string{filepath.Join(src, "app")}, primary)
	for i := range 2 {
		os.WriteFile(filepath.Join(src, "app", "config.yml"), []byte(strings.Repeat("x\n", i+1)), 0600)
		if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
			t.Fatalf("backup %s:\n%s", state, output)
		}
	}
	// Invalid replications are refused.
	f.call("PUT", "/api/backup-repositories/"+offsite+"/replication", map[string]any{"from": offsite, "environmentId": f.server}, 400)
	f.call("PUT", "/api/backup-repositories/"+offsite+"/replication", map[string]any{"from": primary, "environmentId": "nope"}, 400)
	f.call("POST", "/api/backup-repositories/"+offsite+"/copy", nil, 400)
	var rep struct {
		From, FromName, EnvironmentID, Status, Message string
	}
	json.Unmarshal(f.call("PUT", "/api/backup-repositories/"+offsite+"/replication", map[string]any{"from": primary, "environmentId": f.server}, 200), &rep)
	if rep.From != primary || rep.FromName != "primary" {
		t.Fatalf("replication %+v", rep)
	}

	state, output := f.wait(f.call("POST", "/api/backup-repositories/"+offsite+"/copy", nil, 202))
	if state != "succeeded" || !strings.Contains(output, "Copied 2 snapshots; 0 were already in offsite") {
		t.Fatalf("copy %s:\n%s", state, output)
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories/"+offsite+"/replication", nil, 200), &rep)
	if rep.Status != "succeeded" || !strings.Contains(rep.Message, "Copied 2 snapshots from primary") {
		t.Fatalf("after copy %+v", rep)
	}
	var page struct {
		Items []struct{ RepositoryName string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-snapshots?repository="+offsite, nil, 200), &page)
	if len(page.Items) != 2 {
		t.Fatalf("offsite catalog %+v", page)
	}
	// The next copy only adds what is missing.
	state, output = f.wait(f.call("POST", "/api/backup-repositories/"+offsite+"/copy", nil, 202))
	if state != "succeeded" || !strings.Contains(output, "Copied 0 snapshots; 2 were already in offsite") {
		t.Fatalf("second copy %s:\n%s", state, output)
	}
	// Stopping replication leaves the copies.
	f.call("PUT", "/api/backup-repositories/"+offsite+"/replication", map[string]any{"from": ""}, 200)
	json.Unmarshal(f.call("GET", "/api/backup-snapshots?repository="+offsite, nil, 200), &page)
	if len(page.Items) != 2 {
		t.Fatalf("after stopping %+v", page)
	}
}
