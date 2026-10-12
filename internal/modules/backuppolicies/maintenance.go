package backuppolicies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// schemaMeasure (version 6) keeps repositories' measured sizes.
const schemaMeasure = `ALTER TABLE backup_repositories ADD COLUMN size_bytes bigint,ADD COLUMN uncompressed_bytes bigint,
 ADD COLUMN measured_snapshots integer,ADD COLUMN measured_at timestamptz,ADD COLUMN measured_from text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('backuppolicies',6);`

// Maintenance is a backup.maintenance execution: work on one repository
// from a server, such as measuring it. It holds the repository's resource,
// so maintenance of a repository runs one at a time.
type Maintenance struct {
	RepositoryID  string `json:"repositoryId"`
	EnvironmentID string `json:"environmentId"`
	Action        string `json:"action"`
	// Mode and Sample say how deeply verify checks (see checkMode).
	Mode   string `json:"mode,omitempty"`
	Sample int    `json:"sample,omitempty"`
	// From is the repository a copy reads.
	From string `json:"from,omitempty"`
}

// Measurement is a repository's last measured size.
type Measurement struct {
	Bytes        int64     `json:"bytes"`
	Uncompressed int64     `json:"uncompressed"`
	Snapshots    int       `json:"snapshots"`
	At           time.Time `json:"at"`
	Server       string    `json:"server"`
}

// ActiveJob is an execution using a repository, waiting for it (Reason
// says for what) or queued for it.
type ActiveJob struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// MaintenanceInput starts maintenance from a server.
type MaintenanceInput struct {
	EnvironmentID string `json:"environmentId"`
	// Mode (metadata, sampled or full) and Sample (percent read when
	// sampled) apply to integrity checks.
	Mode   string `json:"mode,omitempty"`
	Sample int    `json:"sample,omitempty"`
}

func repositoryResource(id string) string { return "backup-repository:" + id }

var maintenanceLabels = map[string]string{"copy": "Copy snapshots into", "measure": "Measure", "verify": "Check integrity of", "sync": "Sync catalog of"}

// PrepareMaintenance prepares maintenance of a repository.
func (m *Module) PrepareMaintenance(ctx context.Context, in Maintenance) (jobs.Prepared, error) {
	repositoryID, environmentID, action := in.RepositoryID, in.EnvironmentID, in.Action
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM backup_repositories WHERE id::text=$1`, repositoryID).Scan(&name) != nil {
		return jobs.Prepared{}, errors.New("Repository not found")
	}
	if agentprotocol.Deletes(action) {
		if err := m.deletable(ctx, repositoryID); err != nil {
			return jobs.Prepared{}, err
		}
	}
	label, ok := maintenanceLabels[action]
	if !ok {
		return jobs.Prepared{}, errors.New("Unknown repository maintenance")
	}
	if _, err := m.agentServer(ctx, environmentID); err != nil {
		return jobs.Prepared{}, err
	}
	label += " " + name
	if action == "verify" {
		var err error
		if in.Mode, in.Sample, err = checkMode(in.Mode, in.Sample); err != nil {
			return jobs.Prepared{}, err
		}
		label += " (" + modeLabel(in.Mode, in.Sample) + ")"
	} else {
		in.Mode, in.Sample = "", 0
	}
	if action == "copy" {
		if err := m.checkCopy(ctx, in.From, repositoryID, environmentID); err != nil {
			return jobs.Prepared{}, err
		}
		var from string
		_ = m.DB.QueryRow(ctx, `SELECT name FROM backup_repositories WHERE id::text=$1`, in.From).Scan(&from)
		label += " from " + from
	} else {
		in.From = ""
	}
	// One of each kind of maintenance per repository is queued at a time;
	// the execution holds the repository while it runs.
	return jobs.Prepare("backup.maintenance", "backup-maintenance:"+repositoryID+":"+action, label, in)
}

// startMaintenance queues maintenance from an API request.
func (m *Module) startMaintenance(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !platform.RequireRole(w, r, "admin") {
			return
		}
		var in MaintenanceInput
		if !platform.Decode(w, r, &in) {
			return
		}
		p, err := m.PrepareMaintenance(r.Context(), Maintenance{RepositoryID: r.PathValue("id"), EnvironmentID: in.EnvironmentID, Action: action, Mode: in.Mode, Sample: in.Sample})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
		jobs.Accepted(w, j, err)
	}
}

// maintain runs backup.maintenance executions.
func (m *Module) maintain(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in Maintenance
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid repository maintenance")
	}
	err := m.maintainOnce(ctx, in, out)
	var repository, server, verifyStatus string
	_ = m.DB.QueryRow(ctx, `SELECT name,verify_status FROM backup_repositories WHERE id::text=$1`, in.RepositoryID).Scan(&repository, &verifyStatus)
	server, _ = m.agentServer(ctx, in.EnvironmentID)
	if in.Action != "verify" {
		verifyStatus = ""
	}
	m.notifyMaintenance(ctx, in, repository, server, verifyStatus, err)
	return err
}

// maintainOnce measures, syncs or checks a repository.
func (m *Module) maintainOnce(ctx context.Context, in Maintenance, out io.Writer) error {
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
	switch in.Action {
	case "measure":
		fmt.Fprintf(out, "Measuring %s from %s.\n", dest.Name, server)
		var buf bytes.Buffer
		if err := m.agent(ctx, in.EnvironmentID, "stats", agentprotocol.Backup{Name: "stats", Destinations: []agentprotocol.BackupDestination{dest}}, &buf); err != nil {
			return err
		}
		stats := []agentprotocol.BackupStats{}
		if json.Unmarshal(buf.Bytes(), &stats) != nil || len(stats) != 1 {
			return errors.New("The server's agent cannot measure repositories; upgrade it")
		}
		if stats[0].Error != "" {
			return errors.New("Could not measure the repository: " + stats[0].Error)
		}
		s := stats[0]
		if _, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_repositories SET size_bytes=$2,uncompressed_bytes=$3,measured_snapshots=$4,measured_at=now(),measured_from=$5 WHERE id::text=$1`,
			in.RepositoryID, s.Bytes, s.Uncompressed, s.Snapshots, server); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s stores %s (%s before compression) in %d snapshots.\n", dest.Name, size(s.Bytes), size(s.Uncompressed), s.Snapshots)
		return nil
	case "sync":
		var actor string
		_ = m.DB.QueryRow(ctx, `SELECT actor FROM jobs WHERE id::text=$1`, jobs.Current(ctx)).Scan(&actor)
		fmt.Fprintf(out, "Synchronizing the catalog of %s from %s.\n", dest.Name, server)
		return m.syncCatalog(ctx, in.EnvironmentID, []agentprotocol.BackupDestination{dest}, nil, nil, nil, actor, out)
	case "verify":
		return m.verifyRepository(ctx, in, dest, server, out)
	case "copy":
		var actor string
		_ = m.DB.QueryRow(ctx, `SELECT actor FROM jobs WHERE id::text=$1`, jobs.Current(ctx)).Scan(&actor)
		return m.copyRepository(ctx, in, dest, server, actor, out)
	}
	return errors.New("Unknown repository maintenance")
}
