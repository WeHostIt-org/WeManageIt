package backuppolicies

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// RestoreInput restores a snapshot from a repository through a server's
// agent into Target, an empty or new directory on that server. Snapshot is
// an ID or latest; Path restores only that directory of the snapshot (as
// restic names it, such as /srv/app); Include limits the restore to these
// paths.
type RestoreInput struct {
	EnvironmentID string   `json:"environmentId"`
	Snapshot      string   `json:"snapshot"`
	Path          string   `json:"path"`
	Target        string   `json:"target"`
	Include       []string `json:"include"`
}

// Restore is the backup.restore payload.
type Restore struct {
	RepositoryID string `json:"repositoryId"`
	RestoreInput
}

var snapshotPattern = regexp.MustCompile(`^([0-9a-f]{8,64}|latest)$`)

// PrepareRestore checks a restore and prepares its execution.
func (m *Module) PrepareRestore(ctx context.Context, repositoryID string, in RestoreInput) (jobs.Prepared, error) {
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM backup_repositories WHERE id::text=$1`, repositoryID).Scan(&name) != nil {
		return jobs.Prepared{}, errors.New("Repository not found")
	}
	in.Snapshot, in.Target = strings.TrimSpace(in.Snapshot), strings.TrimSpace(in.Target)
	if in.Snapshot == "" {
		in.Snapshot = "latest"
	}
	if !snapshotPattern.MatchString(in.Snapshot) {
		return jobs.Prepared{}, errors.New("Choose a snapshot by its ID (8 or more hexadecimal characters), or latest")
	}
	if len(in.Target) > 4096 || !clean(in.Target) || !absolute(in.Target) {
		return jobs.Prepared{}, errors.New("Restore into an absolute directory on the server, such as /srv/restore")
	}
	if in.Path != "" && (len(in.Path) > 4096 || !clean(in.Path) || !strings.HasPrefix(in.Path, "/") || path.Clean(in.Path) != in.Path) {
		return jobs.Prepared{}, errors.New("Choose the directory in the snapshot as an absolute path, such as /srv/app")
	}
	if len(in.Include) > 32 {
		return jobs.Prepared{}, errors.New("Restore up to 32 paths")
	}
	for _, p := range in.Include {
		if p == "" || len(p) > 4096 || !clean(p) {
			return jobs.Prepared{}, errors.New("Name each path to restore on one line")
		}
	}
	server, err := m.agentServer(ctx, in.EnvironmentID)
	if err != nil {
		return jobs.Prepared{}, err
	}
	label := fmt.Sprintf("Restore %s from %s to %s:%s", in.Snapshot, name, server, in.Target)
	return jobs.Prepare("backup.restore", "backup-restore:"+repositoryID+":"+platform.ID(), label, Restore{RepositoryID: repositoryID, RestoreInput: in})
}

func (m *Module) startRestore(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RestoreInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := m.PrepareRestore(r.Context(), r.PathValue("id"), in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	if err == nil {
		platform.Audit(m.DB, r, "backup.restore", r.PathValue("id"), "queued")
	}
	jobs.Accepted(w, j, err)
}

// restore runs backup.restore executions. A disabled repository can still
// be restored from.
func (m *Module) restore(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in Restore
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid restore")
	}
	if err := m.holdRepositories(ctx, []string{in.RepositoryID}, time.Now(), out); err != nil {
		return err
	}
	dest, _, err := m.destination(ctx, in.RepositoryID)
	if err != nil {
		return err
	}
	server, err := m.agentServer(ctx, in.EnvironmentID)
	if err != nil {
		return err
	}
	if m.Agent == nil {
		return errors.New("Server agents are unavailable")
	}
	fmt.Fprintf(out, "Restoring %s from %s on %s.\n", in.Snapshot, dest.Name, server)
	catcher := &resultCatcher{w: out}
	agentErr := m.Agent(ctx, in.EnvironmentID, "restore", agentprotocol.Backup{Name: "restore", Destinations: []agentprotocol.BackupDestination{dest},
		Restore: &agentprotocol.BackupRestore{Snapshot: in.Snapshot, Path: in.Path, Target: in.Target, Include: in.Include}}, catcher)
	catcher.Flush()
	var res agentprotocol.BackupRestoreResult
	if catcher.raw == nil || json.Unmarshal(catcher.raw, &res) != nil {
		if agentErr != nil {
			return agentErr
		}
		return errors.New("The server's agent cannot restore; upgrade it")
	}
	switch res.Status {
	case "restored":
		fmt.Fprintf(out, "Restored %d files (%s) into %s on %s.\n", res.Files, size(res.Bytes), res.Target, server)
		return nil
	case "incomplete":
		return fmt.Errorf("Restored %d files (%s) into %s, but %s", res.Files, size(res.Bytes), res.Target, res.Error)
	}
	return errors.New("Not restored: " + res.Error)
}
