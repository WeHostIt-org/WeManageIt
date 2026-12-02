package backuppolicies

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// schemaSync (version 9) keeps when each repository's catalog was last
// synchronized, and the periodic synchronization's interval and owner.
const schemaSync = `ALTER TABLE backup_repositories ADD COLUMN synced_at timestamptz,ADD COLUMN sync_error text NOT NULL DEFAULT '';
ALTER TABLE backup_queue_settings ADD COLUMN sync_hours integer NOT NULL DEFAULT 0,ADD COLUMN sync_owner uuid REFERENCES users(id) ON DELETE SET NULL,
 ADD COLUMN sync_error text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('backuppolicies',9);`

// SyncResult is what synchronizing the catalog of all enabled repositories
// queued, and the repositories it could not.
type SyncResult struct {
	Queued  []string      `json:"queued"`
	Skipped []SyncSkipped `json:"skipped"`
}

// SyncSkipped is a repository not synchronized, and why.
type SyncSkipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// syncCatalog makes the catalog match each destination's snapshots, as a
// server lists them: snapshots not in the catalog are added (made by this
// run when ours lists them, imported otherwise) and records of snapshots no
// longer there are removed. Nothing in the repositories changes.
func (m *Module) syncCatalog(ctx context.Context, environmentID string, dests []agentprotocol.BackupDestination, ours []string, run, job *string, actor string, out io.Writer) error {
	lists, err := m.listSnapshots(ctx, environmentID, dests)
	if err != nil {
		return err
	}
	failed := []string{}
	for _, l := range lists {
		if l.Error != "" {
			fmt.Fprintf(out, "Catalog of %s not synchronized: %s\n", l.Name, l.Error)
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_repositories SET sync_error=$2 WHERE id::text=$1`, l.ID, l.Error)
			failed = append(failed, l.Name+": "+l.Error)
			continue
		}
		mine, others := []agentprotocol.BackupSnapshotInfo{}, []agentprotocol.BackupSnapshotInfo{}
		ids := []string{}
		for _, s := range l.Snapshots {
			ids = append(ids, s.ID)
			if slices.Contains(ours, s.ID) {
				mine = append(mine, s)
			} else {
				others = append(others, s)
			}
		}
		added, err := m.recordSnapshots(ctx, l.ID, l.Name, mine, "backup", "", run, job)
		if err != nil {
			return err
		}
		imported, err := m.recordSnapshots(ctx, l.ID, l.Name, others, "imported", actor, nil, nil)
		if err != nil {
			return err
		}
		tag, err := m.DB.Exec(ctx, `DELETE FROM backup_snapshots WHERE repository_id::text=$1 AND NOT (snapshot=ANY($2))`, l.ID, ids)
		if err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE backup_repositories SET synced_at=now(),sync_error='' WHERE id::text=$1`, l.ID); err != nil {
			return err
		}
		line := fmt.Sprintf("Catalog of %s: %d snapshots", l.Name, len(l.Snapshots))
		if added > 0 {
			line += fmt.Sprintf(", %d from this run", added)
		}
		if imported > 0 {
			line += fmt.Sprintf(", %d made elsewhere added", imported)
		}
		if tag.RowsAffected() > 0 {
			line += fmt.Sprintf(", %d no longer there removed", tag.RowsAffected())
		}
		fmt.Fprintln(out, line+".")
	}
	if len(failed) > 0 {
		return errors.New("Could not synchronize the catalog of " + failed[0])
	}
	return nil
}

// syncServer picks the server to synchronize a repository's catalog from:
// that of a policy saving to it, else the one its last test ran on.
func (m *Module) syncServer(ctx context.Context, id string) (string, error) {
	var env string
	err := m.DB.QueryRow(ctx, `SELECT COALESCE((SELECT p.environment_id::text FROM backup_policy_repositories l JOIN backup_policies p ON p.id=l.policy_id
 WHERE l.repository_id=r.id ORDER BY p.name LIMIT 1),(SELECT e.id::text FROM environments e WHERE e.name=r.check_server AND r.check_server<>'' LIMIT 1),'')
 FROM backup_repositories r WHERE r.id::text=$1`, id).Scan(&env)
	if err != nil {
		return "", errors.New("Repository not found")
	}
	if env == "" {
		return "", errors.New("No server to read it from: use it in a policy, or test it from a server")
	}
	return env, nil
}

// queueSyncs queues synchronizing the catalog of every enabled repository
// (only those due, when due is set) as u.
func (m *Module) queueSyncs(ctx context.Context, u platform.User, due time.Duration) (SyncResult, error) {
	res := SyncResult{Queued: []string{}, Skipped: []SyncSkipped{}}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM backup_repositories WHERE enabled AND ($1=0 OR synced_at IS NULL OR synced_at<now()-make_interval(secs => $1))
 AND NOT EXISTS(SELECT 1 FROM jobs WHERE resource='backup-maintenance:'||backup_repositories.id::text||':sync' AND state IN ('pending','running')) ORDER BY name`, due.Seconds())
	if err != nil {
		return res, err
	}
	type repo struct{ id, name string }
	repos := []repo{}
	for rows.Next() {
		var r repo
		if err = rows.Scan(&r.id, &r.name); err != nil {
			rows.Close()
			return res, err
		}
		repos = append(repos, r)
	}
	rows.Close()
	for _, r := range repos {
		env, err := m.syncServer(ctx, r.id)
		var p jobs.Prepared
		if err == nil {
			p, err = m.PrepareMaintenance(ctx, Maintenance{RepositoryID: r.id, EnvironmentID: env, Action: "sync"})
		}
		if err == nil {
			_, err = m.Jobs.Enqueue(ctx, u, p.Kind, p.Resource, p.Label, p.Payload)
		}
		if err != nil {
			res.Skipped = append(res.Skipped, SyncSkipped{Name: r.name, Reason: err.Error()})
			_, _ = m.DB.Exec(ctx, `UPDATE backup_repositories SET sync_error=$2 WHERE id::text=$1`, r.id, err.Error())
			continue
		}
		res.Queued = append(res.Queued, r.name)
	}
	return res, nil
}

func (m *Module) syncAll(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	res, err := m.queueSyncs(r.Context(), platform.CurrentUser(r), 0)
	if err != nil {
		platform.Error(w, 500, "Could not queue the synchronization")
		return
	}
	platform.Audit(m.DB, r, "backup.catalog.sync", "", "queued")
	platform.JSON(w, 202, res)
}

// Run synchronizes the catalogs of enabled repositories every sync_hours,
// as the administrator who turned it on, until ctx ends.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := m.periodicSync(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Backup catalog sync failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Module) periodicSync(ctx context.Context) error {
	var hours int
	var owner platform.User
	err := m.DB.QueryRow(ctx, `SELECT s.sync_hours,COALESCE(u.id::text,''),COALESCE(u.username,''),COALESCE(u.role,'') FROM backup_queue_settings s
 LEFT JOIN users u ON u.id=s.sync_owner AND u.role='admin' AND u.status='active'`).Scan(&hours, &owner.ID, &owner.Username, &owner.Role)
	if err != nil || hours == 0 {
		return err
	}
	if owner.ID == "" {
		_, err = m.DB.Exec(ctx, `UPDATE backup_queue_settings SET sync_error='The administrator who turned on periodic synchronization is no longer an active administrator; save the setting again'`)
		return err
	}
	if _, err = m.queueSyncs(ctx, owner, time.Duration(hours)*time.Hour); err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `UPDATE backup_queue_settings SET sync_error=''`)
	return err
}
