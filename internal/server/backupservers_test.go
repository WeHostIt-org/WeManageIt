package server

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// TestBackupServers rolls a Server's policies up for the Servers page: its
// status, last run and success, policies and recovery points, and backs up
// every enabled policy at once with Back Up Now.
func TestBackupServers(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	type server struct {
		EnvironmentID, Server, Status string
		LastRun                       *struct{ Policy, Status, JobID string }
		LastSuccess                   *time.Time
		Policies                      []struct {
			Name         string
			Enabled      bool
			Sources      []struct{ Kind string }
			Destinations []struct{ Name string }
		}
		RecoveryPoints int
		Points         []struct{ Policy, Repository string }
	}
	read := func() server {
		var list []server
		json.Unmarshal(f.call("GET", "/api/backup-servers", nil, 200), &list)
		if len(list) != 1 || list[0].EnvironmentID != f.server {
			t.Fatalf("servers %+v", list)
		}
		return list[0]
	}
	if s := read(); s.Status != "unprotected" || len(s.Policies) != 0 {
		t.Fatalf("before any policy %+v", s)
	}
	f.call("POST", "/api/backup-servers/"+f.server+"/run", nil, 400)
	good := f.policy("good", []string{filepath.Join(src, "app")}, repo)
	if s := read(); s.Status != "never" || len(s.Policies) != 1 || s.Policies[0].Sources[0].Kind != "path" || s.Policies[0].Destinations[0].Name != "primary" {
		t.Fatalf("never run %+v", s)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-policies/"+good+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	if s := read(); s.Status != "protected" || s.LastSuccess == nil || s.RecoveryPoints != 1 || s.LastRun == nil || s.LastRun.JobID == "" {
		t.Fatalf("protected %+v", s)
	}
	bad := f.policy("bad", []string{filepath.Join(src, "missing")}, repo)
	if state, _ := f.wait(f.call("POST", "/api/backup-policies/"+bad+"/run", nil, 202)); state != "failed" {
		t.Fatalf("bad %s", state)
	}
	if s := read(); s.Status != "failed" || s.LastRun.Policy != "bad" || s.LastSuccess == nil || len(s.Policies) != 2 {
		t.Fatalf("failed %+v", s)
	}
	// Back Up Now queues both enabled policies.
	var queued struct {
		Jobs    []struct{ ID string }
		Running []string
	}
	json.Unmarshal(f.call("POST", "/api/backup-servers/"+f.server+"/run", nil, 202), &queued)
	if len(queued.Jobs)+len(queued.Running) != 2 {
		t.Fatalf("queued %+v", queued)
	}
	for _, j := range queued.Jobs {
		f.wait([]byte(`{"id":"` + j.ID + `"}`))
	}
	var detail server
	json.Unmarshal(f.call("GET", "/api/backup-servers/"+f.server, nil, 200), &detail)
	if len(detail.Points) < 2 || detail.Points[0].Policy != "good" || detail.Points[0].Repository != "primary" {
		t.Fatalf("detail %+v", detail)
	}
	f.call("GET", "/api/backup-servers/00000000-0000-0000-0000-000000000000", nil, 404)
}
