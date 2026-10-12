package backuppolicies

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// schemaQueue (version 8) keeps the repository queue's deadline and the
// executions waiting for a repository.
const schemaQueue = `CREATE TABLE backup_queue_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),deadline_seconds integer NOT NULL DEFAULT 3600,
 version integer NOT NULL DEFAULT 1);
INSERT INTO backup_queue_settings DEFAULT VALUES;
CREATE TABLE backup_waits(job_id uuid NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,repository_id uuid NOT NULL,holder_id uuid,
 since timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(job_id,repository_id));
INSERT INTO module_migrations VALUES('backuppolicies',8);`

// QueueSettings bound how long an execution waits for a repository that
// other work is using: backups, retention, checks, measurements and
// restores of one repository run one at a time.
type QueueSettings struct {
	DeadlineSeconds int `json:"deadlineSeconds"`
	// SyncHours synchronizes the catalog of every enabled repository this
	// often, as the administrator who set it; 0 turns it off. SyncError is
	// why it could not run.
	SyncHours int    `json:"syncHours"`
	SyncError string `json:"syncError"`
	Version   int    `json:"version"`
}

// pollInterval is how often a waiting execution tries the repository again.
var pollInterval = time.Second

func (m *Module) queueSettings(ctx context.Context) (QueueSettings, error) {
	var s QueueSettings
	err := m.DB.QueryRow(ctx, `SELECT deadline_seconds,sync_hours,sync_error,version FROM backup_queue_settings`).Scan(&s.DeadlineSeconds, &s.SyncHours, &s.SyncError, &s.Version)
	return s, err
}

func (m *Module) getQueueSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.queueSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the repository queue settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveQueueSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in QueueSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.DeadlineSeconds < 5 || in.DeadlineSeconds > 7*24*3600 {
		platform.Error(w, 400, "Wait between 5 seconds and 7 days for a busy repository")
		return
	}
	if in.SyncHours < 0 || in.SyncHours > 168 {
		platform.Error(w, 400, "Synchronize the catalog every 1–168 hours, or 0 for never")
		return
	}
	// Periodic synchronization runs as whoever turned it on.
	var owner any
	if in.SyncHours > 0 {
		owner = platform.CurrentUser(r).ID
	}
	var version int
	err := m.DB.QueryRow(r.Context(), `UPDATE backup_queue_settings SET deadline_seconds=$1,sync_hours=$3,sync_owner=$4,sync_error='',version=version+1 WHERE version=$2 RETURNING version`,
		in.DeadlineSeconds, in.Version, in.SyncHours, owner).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The settings changed; reload them")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the repository queue settings")
		return
	}
	platform.Audit(m.DB, r, "backup.queue.save", "", "success")
	platform.JSON(w, 200, QueueSettings{DeadlineSeconds: in.DeadlineSeconds, SyncHours: in.SyncHours, Version: version})
}

// holdRepositories holds the repositories for the running execution until
// it finishes, in a fixed order so two executions never wait for each
// other. While another execution holds one, it waits, saying which, until
// the queue deadline from start.
func (m *Module) holdRepositories(ctx context.Context, ids []string, start time.Time, out io.Writer) error {
	job := jobs.Current(ctx)
	if job == "" || m.Jobs == nil {
		return nil
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	settings, err := m.queueSettings(ctx)
	if err != nil {
		return err
	}
	deadline := time.Duration(settings.DeadlineSeconds) * time.Second
	for _, id := range ids {
		var name string
		if err := m.DB.QueryRow(ctx, `SELECT name FROM backup_repositories WHERE id::text=$1`, id).Scan(&name); err != nil {
			return errors.New("A repository of this execution was deleted")
		}
		reported := ""
		for {
			err := m.Jobs.Lease(ctx, repositoryResource(id))
			if err == nil {
				break
			}
			if !errors.Is(err, jobs.ErrBusy) {
				return err
			}
			holder := m.holder(ctx, id)
			if holder != nil && holder.ID != reported {
				reported = holder.ID
				fmt.Fprintf(out, "Waiting for %s to finish with the repository %s.\n", holder.Label, name)
				if _, err := m.DB.Exec(ctx, `INSERT INTO backup_waits(job_id,repository_id,holder_id) VALUES($1,$2,$3)
 ON CONFLICT(job_id,repository_id) DO UPDATE SET holder_id=EXCLUDED.holder_id`, job, id, holder.ID); err != nil {
					return err
				}
			}
			if time.Since(start) >= deadline {
				who := "other work"
				if holder != nil {
					who = holder.Label
				}
				return fmt.Errorf("Waited %s for the repository %s, which %s is still using. Run this again later, or raise the queue deadline in the repository settings", deadline.Round(time.Second), name, who)
			}
			select {
			case <-ctx.Done():
				return errors.New("Canceled while waiting for the repository " + name)
			case <-time.After(pollInterval):
			}
		}
		if _, err := m.DB.Exec(ctx, `DELETE FROM backup_waits WHERE job_id=$1 AND repository_id::text=$2`, job, id); err != nil {
			return err
		}
	}
	return nil
}

// holder is the execution holding a repository.
func (m *Module) holder(ctx context.Context, id string) *ActiveJob {
	var j ActiveJob
	if m.DB.QueryRow(ctx, `SELECT j.id::text,j.label,j.state FROM job_leases l JOIN jobs j ON j.id=l.job_id WHERE l.resource=$1`, repositoryResource(id)).
		Scan(&j.ID, &j.Label, &j.State) != nil {
		return nil
	}
	return &j
}

// queue is the work on a repository: the execution holding it, then those
// waiting for it and maintenance or restores not started yet.
func (m *Module) queue(ctx context.Context, id string) (*ActiveJob, []ActiveJob) {
	active := m.holder(ctx, id)
	waiting := []ActiveJob{}
	rows, err := m.DB.Query(ctx, `SELECT j.id::text,j.label,'waiting',COALESCE(h.label,'') FROM backup_waits w JOIN jobs j ON j.id=w.job_id LEFT JOIN jobs h ON h.id=w.holder_id
 WHERE w.repository_id::text=$1 AND j.state='running'
 UNION ALL SELECT id::text,label,state,'' FROM jobs WHERE state='pending' AND (resource LIKE 'backup-maintenance:'||$1||':%' OR resource LIKE 'backup-restore:'||$1||':%')`, id)
	if err != nil {
		return active, waiting
	}
	defer rows.Close()
	for rows.Next() {
		var j ActiveJob
		var behind string
		if rows.Scan(&j.ID, &j.Label, &j.State, &behind) != nil {
			continue
		}
		if behind != "" {
			j.Reason = "Waiting for " + behind
		}
		waiting = append(waiting, j)
	}
	if active == nil && len(waiting) > 0 {
		active, waiting = &waiting[0], waiting[1:]
	}
	return active, waiting
}
