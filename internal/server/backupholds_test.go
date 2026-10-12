package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBackupRetentionHolds keeps a held snapshot through retention with
// the real agent and restic, previews retention without changing anything,
// and lets retention forget the snapshot once the hold is released.
func TestBackupRetentionHolds(t *testing.T) {
	f := newBackupFixture(t)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "primary", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "primary")}, "password": "p"}, 200))
	policy := idFrom(f.call("POST", "/api/backup-policies", map[string]any{"name": "held", "environmentId": f.server, "enabled": true,
		"sources":      []map[string]any{{"name": "files", "kind": "path", "paths": []string{filepath.Join(src, "app")}}},
		"destinations": []map[string]string{{"repositoryId": repo}}, "retention": map[string]any{"last": 1}}, 200))
	backup := func(n int) string {
		t.Helper()
		os.WriteFile(filepath.Join(src, "app", "config.yml"), []byte(strings.Repeat("setting\n", n)), 0600)
		state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
		if state != "succeeded" {
			t.Fatalf("run %d %s:\n%s", n, state, output)
		}
		return output
	}
	type snapshot struct{ ID, Snapshot string }
	snapshots := func() []snapshot {
		t.Helper()
		var page struct{ Items []snapshot }
		json.Unmarshal(f.call("GET", "/api/backup-snapshots?policy="+policy, nil, 200), &page)
		return page.Items
	}
	backup(1)
	first := snapshots()
	if len(first) != 1 {
		t.Fatalf("snapshots %+v", first)
	}
	held := first[0]

	// Holding needs a reason; an expiry must be in the future.
	f.call("PUT", "/api/backup-snapshots/"+held.ID+"/hold", map[string]any{"reason": " "}, 400)
	f.call("PUT", "/api/backup-snapshots/"+held.ID+"/hold", map[string]any{"reason": "Legal hold", "expiresAt": time.Now().Add(-time.Hour)}, 400)
	f.call("PUT", "/api/backup-snapshots/"+held.ID+"/hold", map[string]any{"reason": "Legal hold"}, 200)
	var holds []struct{ Snapshot, Reason, CreatedBy string }
	json.Unmarshal(f.call("GET", "/api/backup-holds", nil, 200), &holds)
	if len(holds) != 1 || holds[0].Snapshot != held.Snapshot || holds[0].Reason != "Legal hold" || holds[0].CreatedBy == "" {
		t.Fatalf("holds %+v", holds)
	}

	backup(2)
	// The preview changes nothing: the newest snapshot and the held one stay.
	type item struct {
		ID   string
		Held bool
	}
	var preview struct {
		Held         int
		Destinations []struct {
			Name         string
			Keep, Remove []item
		}
	}
	json.Unmarshal(f.call("POST", "/api/backup-policies/"+policy+"/retention-preview", nil, 200), &preview)
	if preview.Held != 1 || len(preview.Destinations) != 1 || len(preview.Destinations[0].Keep) != 2 || len(preview.Destinations[0].Remove) != 0 ||
		!(preview.Destinations[0].Keep[0].Held || preview.Destinations[0].Keep[1].Held) {
		t.Fatalf("preview after the second run %+v", preview)
	}
	// Retention ran after the second backup and kept the held snapshot.
	if got := snapshots(); len(got) != 2 {
		t.Fatalf("held snapshot forgotten: %+v", got)
	}
	output := backup(3)
	if !strings.Contains(output, "Keeping held snapshot") || !strings.Contains(output, "retention kept 2 snapshots and forgot 1") {
		t.Fatalf("third run:\n%s", output)
	}
	got := snapshots()
	if len(got) != 2 || (got[0].ID != held.ID && got[1].ID != held.ID) {
		t.Fatalf("after holding %+v", got)
	}

	// A proposed retention is previewed before saving; invalid ones are refused.
	f.call("POST", "/api/backup-policies/"+policy+"/retention-preview", map[string]any{"retention": map[string]any{"last": -1}}, 400)
	json.Unmarshal(f.call("POST", "/api/backup-policies/"+policy+"/retention-preview", map[string]any{"retention": map[string]any{"last": 5}}, 200), &preview)
	if len(preview.Destinations[0].Remove) != 0 {
		t.Fatalf("keeping five %+v", preview)
	}

	// Released, it is forgotten by the next retention.
	f.call("DELETE", "/api/backup-snapshots/"+held.ID+"/hold", nil, 200)
	f.call("DELETE", "/api/backup-snapshots/"+held.ID+"/hold", nil, 404)
	json.Unmarshal(f.call("POST", "/api/backup-policies/"+policy+"/retention-preview", nil, 200), &preview)
	if preview.Held != 0 || len(preview.Destinations[0].Remove) != 1 || !strings.HasPrefix(held.Snapshot, preview.Destinations[0].Remove[0].ID[:8]) {
		t.Fatalf("preview after release %+v", preview)
	}
	backup(4)
	if got = snapshots(); len(got) != 1 || got[0].ID == held.ID {
		t.Fatalf("after release %+v", got)
	}
	var audit []struct{ Action string }
	json.Unmarshal(f.call("GET", "/api/audit", nil, 200), &audit)
	actions := []string{}
	for _, a := range audit {
		actions = append(actions, a.Action)
	}
	if joined := strings.Join(actions, ","); !strings.Contains(joined, "backup.snapshot.hold") || !strings.Contains(joined, "backup.snapshot.release") {
		t.Fatalf("audit %v", actions)
	}
}
