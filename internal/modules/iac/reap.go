package iac

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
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
	// An apply whose container may have started is never "failed": what it
	// changed is unknown, and it is not run again.
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs r SET state='outcome_unknown',
 error='The apply ended while it ran (Core restarted or its execution stopped).'||$1::text,finished_at=COALESCE(r.finished_at,now())
 FROM jobs j WHERE j.id::text=r.job_id AND r.kind='apply' AND r.applying AND r.state IN ('queued','running') AND j.state NOT IN ('pending','running')`, unknownHelp)
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs r SET state=CASE WHEN j.state='cancelled' THEN 'cancelled' ELSE 'failed' END,
 error=CASE WHEN j.state='cancelled' THEN 'Stopped' WHEN j.interrupted THEN 'Interrupted: Core restarted while the plan ran. Nothing was changed; start the plan again.' ELSE 'The run ended without a plan' END,
 finished_at=COALESCE(r.finished_at,now())
 FROM jobs j WHERE j.id::text=r.job_id AND r.state IN ('queued','running') AND j.state NOT IN ('pending','running')`)
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET state='failed',error='The run was never queued',finished_at=now()
 WHERE state='queued' AND job_id='' AND created_at<now()-interval '10 minutes'`)
	_, _ = m.DB.Exec(ctx, `DELETE FROM iac_plan_files WHERE expires_at<=now()`)
	// Applies waiting for an Approval past their plan file's time end.
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs a SET state='failed',error='The plan file expired before the apply was approved; plan again',finished_at=now()
 WHERE a.kind='apply' AND a.state='waiting' AND NOT EXISTS(SELECT 1 FROM iac_plan_files f WHERE f.run_id=a.plan_run_id)`)
	m.syncApprovals(ctx)
	m.runSchedules(ctx)
	_, _ = m.DB.Exec(ctx, `DELETE FROM iac_deliveries WHERE received_at<now()-interval '7 days'`)
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.runner_environment,r.container,r.environment_id::text,r.started_by,r.tenant_id,
 r.kind='apply' AND r.applying AND NOT r.state_rescued AND e.backend='builtin'
 FROM iac_runs r JOIN iac_environments e ON e.id=r.environment_id
 WHERE NOT r.cleaned AND r.container<>'' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=r.job_id AND j.state IN ('pending','running')) LIMIT 50`)
	if err != nil {
		return
	}
	type left struct {
		run, env, container, environment, by string
		tenant                               int64
		rescue                               bool
	}
	var list []left
	for rows.Next() {
		var l left
		if rows.Scan(&l.run, &l.env, &l.container, &l.environment, &l.by, &l.tenant, &l.rescue) == nil {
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
		// An apply that ended without Core reading its state (Core
		// restarted while it ran): the state is read from its stopped
		// container before the container goes. While it cannot be read,
		// the container stays.
		if l.rescue && !m.rescueState(tenant.With(ctx, tenant.ID(l.tenant)), e, l.run, l.environment, l.by, l.container) {
			e.Close()
			continue
		}
		_, err = e.Call(ctx, "DELETE", "/containers/"+l.container+"?force=true&v=true", nil)
		e.Close()
		if err == nil || isMissing(err) {
			_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET cleaned=true WHERE id=$1`, l.run)
		}
	}
	m.reapByLabel(ctx)
}

// rescueState reads the state an interrupted apply left in its stopped
// container and keeps it as a version marked as from an interrupted apply.
// It reports whether the container may go: the state was kept, or the
// container or the file is not there.
func (m *Module) rescueState(ctx context.Context, e *containers.Engine, run, env, by, container string) bool {
	stream := *e.HTTP
	stream.Timeout = 0
	const stateFile = "/work/.wmi-state/terraform.tfstate"
	files, errs := readBack(e, &stream, container, []string{stateFile}, true)
	body, ok := files[stateFile]
	note := ""
	switch {
	case ok:
		if err := m.storeRunState(ctx, env, run, by, body, "interrupted"); err != nil {
			note = " Its state was read back but not stored: " + err.Error() + "."
		} else {
			note = " The state it left is kept as a version marked as from an interrupted apply."
		}
	case errors.Is(errs[stateFile], errNoFile):
		if _, err := e.Call(ctx, "GET", "/containers/"+container+"/json", nil); err != nil && !isMissing(err) {
			return false
		}
		note = " It left no state file, or its container was gone."
	default:
		return false
	}
	_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET state_rescued=true,error=left(error||$2,2000) WHERE id=$1`, run, note)
	return true
}

// reapByLabel removes containers that carry a run's label on the runners
// recent runs used, when that run is not going: one Core created but never
// recorded (it stopped in between) is found this way too.
func (m *Module) reapByLabel(ctx context.Context) {
	if m.Engine == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT runner_environment FROM iac_runs WHERE runner_environment<>'' AND created_at>now()-interval '14 days' LIMIT 20`)
	if err != nil {
		return
	}
	var runners []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			runners = append(runners, id)
		}
	}
	rows.Close()
	filter := url.QueryEscape(`{"label":["` + runLabel + `"]}`)
	for _, runner := range runners {
		e, err := m.Engine(ctx, runner)
		if err != nil {
			continue
		}
		b, err := e.Call(ctx, "GET", "/containers/json?all=true&filters="+filter, nil)
		var list []struct {
			ID     string `json:"Id"`
			Names  []string
			Labels map[string]string
		}
		if err == nil && json.Unmarshal(b, &list) == nil {
			for i, c := range list {
				if i >= 200 {
					break
				}
				// A tenant's container may carry any label: it is never
				// taken for a run's, whatever it says.
				name := ""
				if len(c.Names) > 0 {
					name = strings.TrimPrefix(c.Names[0], "/")
				}
				if workload.LabelsUntrusted(c.Labels, name) {
					continue
				}
				run := c.Labels[runLabel]
				var going bool
				if uuidPattern.MatchString(run) {
					_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_runs r WHERE r.id=$1 AND (r.state IN ('queued','running') OR (r.kind='apply' AND r.applying AND NOT r.state_rescued AND NOT r.cleaned)
 OR EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=r.job_id AND j.state IN ('pending','running'))))`, run).Scan(&going)
				}
				if going {
					continue
				}
				if _, err := e.Call(ctx, "DELETE", "/containers/"+url.PathEscape(c.ID)+"?force=true&v=true", nil); err == nil || isMissing(err) {
					if uuidPattern.MatchString(run) {
						_, _ = m.DB.Exec(ctx, `UPDATE iac_runs SET cleaned=true WHERE id=$1`, run)
					}
				}
			}
		}
		e.Close()
	}
}
