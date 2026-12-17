package iac

import (
	"context"
	"time"
)

// Reap finishes and cleans up after runs, across tenants:
//
//   - a run whose execution ended without finishing it (Core restarted
//     while it ran, or it was cancelled before it started) is marked
//     failed or cancelled;
//   - a container a run left on its runner is removed, retried every
//     minute until the runner answers;
//   - plan files past their time are deleted.
func (m *Module) Reap(ctx context.Context) {
	if !m.reapMu.TryLock() {
		return
	}
	defer m.reapMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs r SET state=CASE WHEN j.state='cancelled' THEN 'cancelled' ELSE 'failed' END,
 error=CASE WHEN j.state='cancelled' THEN 'Stopped' WHEN j.interrupted THEN 'Interrupted: Core restarted while the plan ran. Nothing was changed; start the plan again.' ELSE 'The run ended without a plan' END,
 finished_at=COALESCE(r.finished_at,now())
 FROM jobs j WHERE j.id::text=r.job_id AND r.state IN ('queued','running') AND j.state NOT IN ('pending','running')`)
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET state='failed',error='The run was never queued',finished_at=now()
 WHERE state='queued' AND job_id='' AND created_at<now()-interval '10 minutes'`)
	_, _ = m.DB.Exec(ctx, `DELETE FROM iac_plan_files WHERE expires_at<=now()`)
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.runner_environment,r.container FROM iac_runs r
 WHERE NOT r.cleaned AND r.container<>'' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=r.job_id AND j.state IN ('pending','running')) LIMIT 50`)
	if err != nil {
		return
	}
	type left struct{ run, env, container string }
	var list []left
	for rows.Next() {
		var l left
		if rows.Scan(&l.run, &l.env, &l.container) == nil {
			list = append(list, l)
		}
	}
	rows.Close()
	// Outside calls happen with no transaction open.
	for _, l := range list {
		if m.Engine == nil {
			return
		}
		e, err := m.Engine(ctx, l.env)
		if err != nil {
			continue
		}
		_, err = e.Call(ctx, "DELETE", "/containers/"+l.container+"?force=true&v=true", nil)
		e.Close()
		if err == nil || isMissing(err) {
			_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET cleaned=true WHERE id=$1`, l.run)
		}
	}
}
