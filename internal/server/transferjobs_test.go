package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/flows"
)

// TestTransferJobs covers F7: a Transfer Job saved as a Flow (Start,
// Schedule, File Transfer), checked against the saver's grants; dry run;
// Run Now through the jobs worker into a real agent's folders, with
// filters, verification and Activity; skipping unchanged files; Sync with
// Mirror Deletions into .wmi-trash; Move refused without Modify; folders
// confined to the share; and the form going read-only once the Flow is
// edited in the Flow Builder.
func TestTransferJobs(t *testing.T) {
	f := newFileChannelFixture(t)
	in := filepath.Join(f.root, "srv", "inbox")
	out := filepath.Join(f.root, "srv", "outbox")
	os.MkdirAll(filepath.Join(in, "sub"), 0o755)
	os.MkdirAll(out, 0o755)
	os.WriteFile(filepath.Join(in, "a.txt"), []byte("alpha"), 0o644)
	os.WriteFile(filepath.Join(in, "sub", "b.csv"), []byte("1,2,3"), 0o644)
	os.WriteFile(filepath.Join(in, "skip.tmp"), []byte("temp"), 0o644)
	os.WriteFile(filepath.Join(in, "skip-me.txt"), []byte("excluded"), 0o644)
	os.WriteFile(filepath.Join(f.root, "srv", "outside.txt"), []byte("outside"), 0o644)
	symlinked := os.Symlink(filepath.Join(f.root, "srv", "outside.txt"), filepath.Join(in, "link.txt")) == nil

	var inbox, outbox struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Inbox", "slug": "inbox", "source": "folder", "environmentId": f.server, "path": "/srv/inbox", "protocols": []string{"web"}}, 201), &inbox)
	json.Unmarshal(f.call("POST", "/api/file-shares", map[string]any{"name": "Outbox", "slug": "outbox", "source": "folder", "environmentId": f.server, "path": "/srv/outbox", "protocols": []string{"web"}}, 201), &outbox)
	moverID, mover := f.person("mover", "admin")
	_, viewer := f.person("watcher", "viewer")
	viewer.call("GET", "/api/transfer-jobs", nil, 403)

	job := map[string]any{"name": "Nightly Pull", "mode": "copy",
		"source":   map[string]any{"kind": "share", "id": inbox.ID, "path": "/"},
		"target":   map[string]any{"kind": "share", "id": outbox.ID, "path": "/in"},
		"options":  map[string]any{"include": []string{"*.txt, *.csv"}, "exclude": []string{"skip*"}, "overwrite": "ifNewer", "verify": "sha256"},
		"schedule": map[string]any{"kind": "daily", "time": "06:00", "timezone": "UTC"}}
	// The saver needs grants on both ends.
	if b := mover.call("POST", "/api/transfer-jobs", job, 403); !strings.Contains(string(b), "Source") {
		t.Fatalf("no grant: %s", b)
	}
	f.call("POST", "/api/file-shares/"+inbox.ID+"/grants", map[string]any{"principal": "user", "userId": moverID, "level": "read"}, 201)
	mover.call("POST", "/api/transfer-jobs", job, 403)
	f.call("POST", "/api/file-shares/"+outbox.ID+"/grants", map[string]any{"principal": "user", "userId": moverID, "level": "write"}, 201)
	// Checks.
	bad := func(change func(map[string]any)) {
		t.Helper()
		b, _ := json.Marshal(job)
		var j map[string]any
		json.Unmarshal(b, &j)
		change(j)
		mover.call("POST", "/api/transfer-jobs", j, 400)
	}
	bad(func(j map[string]any) { j["mode"] = "delete" })
	bad(func(j map[string]any) { j["schedule"] = map[string]any{"kind": "daily", "time": "25:00"} })
	bad(func(j map[string]any) { j["schedule"] = map[string]any{"kind": "minutes", "every": 0} })
	bad(func(j map[string]any) { j["options"] = map[string]any{"mirrorDeletions": true} })
	bad(func(j map[string]any) { j["options"] = map[string]any{"include": []string{"[unclosed"}} })
	bad(func(j map[string]any) { j["source"] = map[string]any{"kind": "storage", "id": inbox.ID} })

	os.MkdirAll(filepath.Join(out, "in"), 0o755)
	type run struct {
		RunID, State                     string
		Copied, Skipped, Failed, Trashed int
	}
	type tj struct {
		ID, FlowID, Owner   string
		Version             int
		EditedInFlowBuilder bool
		NextRun             *time.Time
		Runs                []run
	}
	var saved tj
	json.Unmarshal(mover.call("POST", "/api/transfer-jobs", job, 200), &saved)
	if saved.FlowID == "" || saved.EditedInFlowBuilder || saved.NextRun == nil || saved.Owner != "mover" {
		t.Fatalf("saved %+v", saved)
	}
	mover.call("POST", "/api/transfer-jobs", job, 409)
	var flow struct {
		Name    string
		Version int
		Graph   flows.Graph
	}
	json.Unmarshal(f.call("GET", "/api/flows/"+saved.FlowID, nil, 200), &flow)
	types := map[string]bool{}
	for _, n := range flow.Graph.Nodes {
		types[n.Type] = true
	}
	if flow.Name != "Transfer: Nightly Pull" || !types["trigger.schedule"] || !types[flows.FileTransferType] {
		t.Fatalf("flow %+v", flow)
	}

	// Dry run lists without changing anything.
	var dry flows.TransferResult
	json.Unmarshal(mover.call("POST", "/api/transfer-jobs/"+saved.ID+"/run", map[string]any{"dryRun": true}, 200), &dry)
	if !dry.DryRun || dry.Copied != 2 || len(dry.Actions) != 2 {
		t.Fatalf("dry run %+v", dry)
	}
	if _, err := os.Stat(filepath.Join(out, "in", "a.txt")); err == nil {
		t.Fatal("dry run copied")
	}

	// Run Now, through the jobs worker.
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	go f.app.Jobs.Run(f.ctx)
	var queued struct{ RunID string }
	json.Unmarshal(mover.call("POST", "/api/transfer-jobs/"+saved.ID+"/run", nil, 202), &queued)
	var got tj
	waitUntil(t, 60*time.Second, "the run", func() bool {
		json.Unmarshal(mover.call("GET", "/api/transfer-jobs/"+saved.ID, nil, 200), &got)
		return len(got.Runs) > 0 && got.Runs[0].RunID == queued.RunID && got.Runs[0].State != "pending" && got.Runs[0].State != "running"
	})
	if got.Runs[0].State != "succeeded" || got.Runs[0].Copied != 2 {
		t.Fatalf("run %+v", got.Runs[0])
	}
	if b, _ := os.ReadFile(filepath.Join(out, "in", "a.txt")); string(b) != "alpha" {
		t.Fatalf("a.txt %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "in", "sub", "b.csv")); string(b) != "1,2,3" {
		t.Fatalf("b.csv %q", b)
	}
	for _, name := range []string{"skip.tmp", "skip-me.txt", "link.txt"} {
		if _, err := os.Stat(filepath.Join(out, "in", name)); err == nil {
			t.Fatalf("%s was transferred", name)
		}
	}
	_ = symlinked
	var uploads int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM file_transfers WHERE protocol='job' AND action='upload' AND share_id=$1 AND outcome='success' AND session=$2`, outbox.ID, "job:"+queued.RunID).Scan(&uploads)
	if uploads != 2 {
		t.Fatalf("activity: %d uploads", uploads)
	}

	// Direct runs as mover: nothing changed is skipped.
	spec := flows.TransferSpec{UserID: moverID, Mode: "copy", Source: flows.TransferEnd{Kind: "share", ID: inbox.ID, Path: "/"},
		Target: flows.TransferEnd{Kind: "share", ID: outbox.ID, Path: "/in"}, Include: []string{"*.txt", "*.csv"}, Exclude: []string{"skip*"},
		Overwrite: "ifNewer", Verify: "size"}
	res, err := f.app.FileShare.Transfer(f.ctx, spec)
	if err != nil || res.Copied != 0 || res.Skipped != 2 {
		t.Fatalf("second run %+v %v", res, err)
	}
	// Sync with Mirror Deletions trashes, never removes.
	os.WriteFile(filepath.Join(out, "in", "stale.txt"), []byte("stale"), 0o644)
	spec.Mode, spec.MirrorDeletions = "sync", true
	if res, err = f.app.FileShare.Transfer(f.ctx, spec); err != nil || res.Trashed != 1 || res.Failed != 0 {
		t.Fatalf("sync %+v %v", res, err)
	}
	day := time.Now().UTC().Format("2006-01-02")
	if b, _ := os.ReadFile(filepath.Join(out, "in", ".wmi-trash", day, "stale.txt")); string(b) != "stale" {
		t.Fatal("stale.txt not in the trash")
	}
	if _, err := os.Stat(filepath.Join(out, "in", "stale.txt")); err == nil {
		t.Fatal("stale.txt still there")
	}
	// Again: the trash is not mirrored or listed.
	if res, err = f.app.FileShare.Transfer(f.ctx, spec); err != nil || res.Trashed != 0 || res.Copied != 0 {
		t.Fatalf("sync again %+v %v", res, err)
	}
	// Move needs Modify on the source.
	spec.Mode, spec.MirrorDeletions = "move", false
	if _, err = f.app.FileShare.Transfer(f.ctx, spec); err == nil || !strings.Contains(err.Error(), "remove") {
		t.Fatalf("move with read only: %v", err)
	}
	// Folders stay inside the shares; overlapping ends are refused.
	spec.Mode = "copy"
	spec.Source.Path, spec.Target.Path = "/../../..", "/../../in2"
	os.MkdirAll(filepath.Join(out, "in2"), 0o755)
	if res, err = f.app.FileShare.Transfer(f.ctx, spec); err != nil || res.Copied != 2 {
		t.Fatalf("clamped %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(out, "in2", "a.txt")); err != nil {
		t.Fatal("clamped target not inside the share")
	}
	spec.Source, spec.Target = flows.TransferEnd{Kind: "share", ID: outbox.ID, Path: "/"}, flows.TransferEnd{Kind: "share", ID: outbox.ID, Path: "/in"}
	if _, err = f.app.FileShare.Transfer(f.ctx, spec); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("overlap: %v", err)
	}
	// Someone without File sharing management cannot use a connection end.
	watcherID := ""
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='watcher'`).Scan(&watcherID)
	if _, err = f.app.FileShare.Transfer(f.ctx, flows.TransferSpec{UserID: watcherID, Mode: "copy", Overwrite: "never", Verify: "size",
		Source: flows.TransferEnd{Kind: "connection", ID: inbox.ID, Path: "/"}, Target: flows.TransferEnd{Kind: "share", ID: outbox.ID, Path: "/"}}); err == nil {
		t.Fatal("a viewer used a connection")
	}

	// Changing needs the version; once the Flow is edited in the Flow
	// Builder the form is read-only.
	job["name"] = "Nightly Pull 2"
	job["version"] = 99
	mover.call("PUT", "/api/transfer-jobs/"+saved.ID, job, 409)
	job["version"] = saved.Version
	json.Unmarshal(mover.call("PUT", "/api/transfer-jobs/"+saved.ID, job, 200), &saved)
	json.Unmarshal(f.call("GET", "/api/flows/"+saved.FlowID, nil, 200), &flow)
	f.call("PUT", "/api/flows/"+saved.FlowID, map[string]any{"name": flow.Name, "kind": "graph", "graph": flow.Graph, "version": flow.Version, "description": "edited"}, 200)
	json.Unmarshal(mover.call("GET", "/api/transfer-jobs/"+saved.ID, nil, 200), &got)
	if !got.EditedInFlowBuilder {
		t.Fatal("not marked edited")
	}
	job["version"] = saved.Version
	if b := mover.call("PUT", "/api/transfer-jobs/"+saved.ID, job, 409); !strings.Contains(string(b), "Flow Builder") {
		t.Fatalf("edited: %s", b)
	}

	var n int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('fileshare.transferjob.create','fileshare.transferjob.update','fileshare.transferjob.run','fileshare.transfer.run')`).Scan(&n)
	if n < 4 {
		t.Fatalf("audits: %d", n)
	}
}
