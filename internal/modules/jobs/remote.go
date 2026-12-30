package jobs

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform/tenant"
)

// Remote executions run on workers that call Core over HTTPS: a worker
// claims an Action execution for its tags, sends its output while it runs,
// and finishes it. Core recovers only its own executions on restart; the
// workers module fails executions of workers that stop responding.

// Claimed is an execution a worker claimed.
type Claimed struct {
	ID      string
	Kind    string
	Payload []byte
	Actor   string
	// Tenant is the tenant the execution was queued for.
	Tenant tenant.ID
}

// ClaimRemote claims the next pending Action execution for a worker's
// tags (and only its dedicated resource, when set), while it runs fewer
// than limit. ok is false when nothing is waiting.
func (m *Module) ClaimRemote(ctx context.Context, worker string, tags []string, dedicated string, limit int) (Claimed, bool, error) {
	var c Claimed
	config, err := m.Configuration(ctx)
	if err != nil || config.Paused {
		return c, false, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return c, false, err
	}
	defer tx.Rollback(ctx)
	var sealed string
	err = tx.QueryRow(ctx, `WITH busy AS (SELECT tenant_id,count(*) AS n FROM jobs WHERE state='running' AND remote GROUP BY 1), next AS (
 SELECT j.id FROM jobs j LEFT JOIN busy b ON b.tenant_id=j.tenant_id WHERE state='pending' AND kind='action.run' AND tag=ANY($2) AND ($3='' OR resource=$3) AND (run_after IS NULL OR run_after<=now())
 AND (parent_id IS NULL OR EXISTS(SELECT 1 FROM jobs p WHERE p.id=j.parent_id AND p.state='running' AND NOT p.cancel_requested))
 AND (SELECT count(*) FROM jobs r WHERE r.state='running' AND r.remote AND r.worker_id::text=$1) < $4
 ORDER BY COALESCE(b.n,0),priority DESC,sequence FOR UPDATE OF j SKIP LOCKED LIMIT 1)
 UPDATE jobs j SET state='running',remote=true,worker_id=$1::uuid,started_at=now() FROM next WHERE j.id=next.id RETURNING j.id,j.kind,j.payload,j.actor,j.tenant_id`,
		worker, tags, dedicated, limit).Scan(&c.ID, &c.Kind, &sealed, &c.Actor, &c.Tenant)
	if err != nil {
		return c, false, nil
	}
	var permitted, admin bool
	var actor, grant string
	if err = tx.QueryRow(ctx, `SELECT u.status='active',u.role='admin',u.id::text,j.delegation FROM jobs j JOIN users u ON u.id=j.actor_id WHERE j.id=$1`, c.ID).Scan(&permitted, &admin, &actor, &grant); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return c, false, err
	}
	// Someone who is not an administrator needs the delegation recorded
	// when they queued it to still hold.
	permitted = permitted && (admin || (grant != "" && m.Delegated != nil && m.Delegated(ctx, actor, grant)))
	if err = audit(ctx, tx, c.Actor, "job.started", c.ID, "running"); err != nil {
		return c, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return c, false, err
	}
	if !permitted {
		_ = m.FinishRemote(ctx, c.ID, worker, "failed", "Execution authorization could not be confirmed; no operation was started", nil)
		return c, false, nil
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		_ = m.FinishRemote(ctx, c.ID, worker, "failed", "Execution payload could not be decrypted", nil)
		return c, false, nil
	}
	c.Payload = []byte(raw)
	return c, true, nil
}

// OutputRemote records a running remote execution's output; cancel
// reports that someone asked to stop it.
func (m *Module) OutputRemote(ctx context.Context, id, worker, output string) (cancel bool, err error) {
	output = tail(m.MaskText(ctx, id, output))
	err = m.DB.QueryRow(ctx, `UPDATE jobs SET output=$1,progress=COALESCE($4::jsonb,progress) WHERE id::text=$2 AND state='running' AND remote AND worker_id::text=$3 RETURNING cancel_requested`,
		m.Vault.Seal(output), id, worker, progressJSON(output)).Scan(&cancel)
	if err != nil {
		return false, errors.New("This execution is not running on this worker")
	}
	return cancel, nil
}

// tail keeps the latest MaxOutput bytes of output.
func tail(output string) string {
	if len(output) > MaxOutput {
		return "[Earlier output truncated; showing the latest 64 KiB]\n" + output[len(output)-MaxOutput:]
	}
	return output
}

// FinishRemote ends a remote execution: succeeded or failed, cancelled when
// someone asked; peak is its peak memory in bytes, when measured.
func (m *Module) FinishRemote(ctx context.Context, id, worker, state, output string, peak *int64) error {
	if state != "succeeded" {
		state = "failed"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var requested bool
	var actor, kind string
	var started *time.Time
	if err = tx.QueryRow(ctx, `SELECT cancel_requested,actor,kind,started_at FROM jobs WHERE id::text=$1 AND state='running' AND remote AND worker_id::text=$2 FOR UPDATE`, id, worker).
		Scan(&requested, &actor, &kind, &started); err != nil {
		return errors.New("This execution is not running on this worker")
	}
	if requested {
		state = "cancelled"
		output += "\nCancellation requested. External changes are not rolled back; verify before retrying."
	}
	output = tail(m.MaskText(ctx, id, strings.TrimRight(output, "\n")+"\n\nExecution "+state+"."))
	defer m.forget(ctx, id)
	if _, err = tx.Exec(ctx, `UPDATE jobs SET state=$2,output=$3,finished_at=now(),progress=COALESCE($4::jsonb,progress),peak_memory=COALESCE($5,peak_memory) WHERE id::text=$1`,
		id, state, m.Vault.Seal(output), progressJSON(output), peak); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM job_leases WHERE job_id::text=$1`, id); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, "job.finished", id, state); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	took := time.Duration(-1)
	if started != nil {
		took = time.Since(*started)
	}
	m.ended(kind, state, took, true)
	m.endedJob(id, kind, state)
	return nil
}

// FailLost fails remote executions of workers not heard from since before,
// and returns how many.
func (m *Module) FailLost(ctx context.Context, lost []string) int {
	n := 0
	for _, worker := range lost {
		rows, err := m.DB.Query(ctx, `SELECT id::text,output FROM jobs WHERE state='running' AND remote AND worker_id::text=$1`, worker)
		if err != nil {
			continue
		}
		type entry struct{ id, output string }
		var list []entry
		for rows.Next() {
			var e entry
			if rows.Scan(&e.id, &e.output) == nil {
				list = append(list, e)
			}
		}
		rows.Close()
		for _, e := range list {
			text, _ := m.Vault.Open(e.output)
			if m.FinishRemote(ctx, e.id, worker, "failed", text+"\nThe worker stopped responding. Inspect what it changed before retrying; this execution will not be retried automatically.", nil) == nil {
				_, _ = m.DB.Exec(ctx, `UPDATE jobs SET interrupted=true WHERE id::text=$1`, e.id)
				n++
			}
		}
	}
	return n
}

// Timeouts asks remote executions running longer than the execution
// timeout to stop.
func (m *Module) Timeouts(ctx context.Context) {
	config, err := m.Configuration(ctx)
	if err != nil {
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE jobs SET cancel_requested=true WHERE state='running' AND remote AND NOT cancel_requested AND started_at<now()-make_interval(mins=>$1)`, config.TimeoutMinutes)
}

// Pending counts pending Action executions for tags, for autoscaling.
func (m *Module) Pending(ctx context.Context, tags []string) (pending, running int) {
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='pending'),count(*) FILTER (WHERE state='running') FROM jobs WHERE kind='action.run' AND tag=ANY($1) AND state IN ('pending','running')`, tags).
		Scan(&pending, &running)
	return
}
