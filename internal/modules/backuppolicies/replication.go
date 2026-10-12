package backuppolicies

import (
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

// Replication keeps a physical copy of one repository's snapshots in
// another with restic copy, run by a server that reaches both. A copy adds
// what the target lacks and never deletes: snapshots forgotten in the
// source stay in the target until its own retention or a person removes
// them. The catalog's sync (WMI-1069) only reads; this moves data.
const schemaReplication = `ALTER TABLE backup_repositories ADD COLUMN replicate_from uuid REFERENCES backup_repositories(id) ON DELETE SET NULL,
 ADD COLUMN replicate_environment uuid REFERENCES environments(id) ON DELETE SET NULL,ADD COLUMN copy_status text NOT NULL DEFAULT '',
 ADD COLUMN copy_message text NOT NULL DEFAULT '',ADD COLUMN copied_at timestamptz;
INSERT INTO module_migrations VALUES('backuppolicies',22);`

// Replication is a target repository's copy source and its last copy.
type Replication struct {
	From          string     `json:"from"`
	FromName      string     `json:"fromName,omitempty"`
	EnvironmentID string     `json:"environmentId"`
	Status        string     `json:"status,omitempty"`
	Message       string     `json:"message,omitempty"`
	CopiedAt      *time.Time `json:"copiedAt,omitempty"`
}

func (m *Module) replication(ctx context.Context, target string) (Replication, error) {
	var r Replication
	var from, env *string
	err := m.DB.QueryRow(ctx, `SELECT t.replicate_from::text,COALESCE(s.name,''),t.replicate_environment::text,t.copy_status,t.copy_message,t.copied_at
 FROM backup_repositories t LEFT JOIN backup_repositories s ON s.id=t.replicate_from WHERE t.id::text=$1`, target).
		Scan(&from, &r.FromName, &env, &r.Status, &r.Message, &r.CopiedAt)
	if from != nil {
		r.From = *from
	}
	if env != nil {
		r.EnvironmentID = *env
	}
	return r, err
}

func (m *Module) getReplication(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rep, err := m.replication(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Repository not found")
		return
	}
	platform.JSON(w, 200, rep)
}

// saveReplication sets or clears the repository a target copies from.
func (m *Module) saveReplication(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Replication
	if !platform.Decode(w, r, &in) {
		return
	}
	target := r.PathValue("id")
	if in.From != "" {
		if err := m.checkCopy(r.Context(), in.From, target, in.EnvironmentID); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	var from, env any
	if in.From != "" {
		from, env = in.From, in.EnvironmentID
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE backup_repositories SET replicate_from=$2,replicate_environment=$3 WHERE id::text=$1`, target, from, env)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Repository not found")
		return
	}
	platform.Audit(m.DB, r, "backup.repository.replication", target, "success")
	rep, _ := m.replication(r.Context(), target)
	platform.JSON(w, 200, rep)
}

// checkCopy validates copying from source into target through a server.
func (m *Module) checkCopy(ctx context.Context, source, target, environmentID string) error {
	if source == target {
		return errors.New("A repository cannot copy from itself")
	}
	var sourceURL, targetURL string
	var sourceEnabled, targetEnabled bool
	if m.DB.QueryRow(ctx, `SELECT url,enabled FROM backup_repositories WHERE id::text=$1`, source).Scan(&sourceURL, &sourceEnabled) != nil {
		return errors.New("The repository to copy from was not found")
	}
	if m.DB.QueryRow(ctx, `SELECT url,enabled FROM backup_repositories WHERE id::text=$1`, target).Scan(&targetURL, &targetEnabled) != nil {
		return errors.New("Repository not found")
	}
	if sourceURL == targetURL {
		return errors.New("Both records point at the same repository; a copy needs two")
	}
	if !sourceEnabled || !targetEnabled {
		return errors.New("Both repositories must be enabled")
	}
	_, err := m.agentServer(ctx, environmentID)
	return err
}

// copyNow queues a copy into a repository from its configured source, or
// from the source in the request.
func (m *Module) copyNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Replication
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	target := r.PathValue("id")
	if in.From == "" {
		rep, err := m.replication(r.Context(), target)
		if err != nil {
			platform.Error(w, 404, "Repository not found")
			return
		}
		if rep.From == "" {
			platform.Error(w, 400, "Choose the repository to copy from, or set this repository's replication first")
			return
		}
		in.From = rep.From
		if in.EnvironmentID == "" {
			in.EnvironmentID = rep.EnvironmentID
		}
	}
	p, err := m.PrepareMaintenance(r.Context(), Maintenance{RepositoryID: target, EnvironmentID: in.EnvironmentID, Action: "copy", From: in.From})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	jobs.Accepted(w, j, err)
}

// PrepareReplicate queues a target repository's configured copy, for a
// Procedure step.
func (m *Module) PrepareReplicate(ctx context.Context, target string) (jobs.Prepared, error) {
	rep, err := m.replication(ctx, target)
	if err != nil {
		return jobs.Prepared{}, errors.New("Repository not found")
	}
	if rep.From == "" {
		return jobs.Prepared{}, errors.New("This repository copies from no other repository; set its replication first")
	}
	return m.PrepareMaintenance(ctx, Maintenance{RepositoryID: target, EnvironmentID: rep.EnvironmentID, Action: "copy", From: rep.From})
}

// copyRepository runs one copy and reads the target's catalog after it.
func (m *Module) copyRepository(ctx context.Context, in Maintenance, target agentprotocol.BackupDestination, server, actor string, out io.Writer) error {
	source, _, err := m.destination(ctx, in.From)
	if err != nil {
		return err
	}
	if err := m.holdRepositories(ctx, []string{in.From}, time.Now(), out); err != nil {
		return err
	}
	fmt.Fprintf(out, "Copying %s into %s from %s.\n", source.Name, target.Name, server)
	catcher := &resultCatcher{w: out}
	agentErr := m.agent(ctx, in.EnvironmentID, "copy", agentprotocol.Backup{Name: "copy", Destinations: []agentprotocol.BackupDestination{target}, Copy: &agentprotocol.BackupCopy{From: source}}, catcher)
	catcher.Flush()
	var res agentprotocol.BackupCopyResult
	if catcher.raw == nil || json.Unmarshal(catcher.raw, &res) != nil {
		res = agentprotocol.BackupCopyResult{Status: "failed", Error: "The server's agent cannot copy between repositories; upgrade it"}
		if agentErr != nil {
			res.Error = agentErr.Error()
		}
	}
	message := fmt.Sprintf("Copied %d snapshots from %s; %d were already there", res.Copied, source.Name, res.Skipped)
	if res.Status != "succeeded" {
		message = res.Error
	}
	if _, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_repositories SET copy_status=$2,copy_message=$3,copied_at=now() WHERE id::text=$1`,
		in.RepositoryID, res.Status, message); err != nil {
		return err
	}
	if res.Status != "succeeded" {
		return errors.New(message)
	}
	// The copies are now in the target; its catalog reads them.
	return m.syncCatalog(ctx, in.EnvironmentID, []agentprotocol.BackupDestination{target}, nil, nil, nil, actor, out)
}
