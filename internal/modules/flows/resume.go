package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// errSuspended unwinds a run that waits for an approval.
var errSuspended = errors.New("waiting for an approval")

// schemaResume lets runs wait for approvals: a waiting run ends its
// execution and resumes on another (current_job) with its plan.
const schemaResume = `
ALTER TABLE flow_runs ADD COLUMN IF NOT EXISTS state text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS current_job uuid, ADD COLUMN IF NOT EXISTS plan text;
CREATE INDEX IF NOT EXISTS flow_runs_waiting ON flow_runs(updated_at) WHERE state='waiting';
`

// final are the step states a resumed run keeps.
var final = map[string]bool{"succeeded": true, "cached": true, "mocked": true, "skipped": true}

// reload prepares a resumed execution: the run's records so far.
func (m *Module) reload(ctx context.Context, r *run) {
	var steps []byte
	_ = m.DB.QueryRow(ctx, `SELECT steps FROM flow_runs WHERE job_id::text=$1`, r.id).Scan(&steps)
	var records []StepRun
	_ = json.Unmarshal(steps, &records)
	r.seed(records)
}

// seed starts a run from earlier step records, whose finished steps keep
// their results.
func (r *run) seed(records []StepRun) {
	r.records = append([]StepRun(nil), records...)
	r.index, r.prior = map[string]int{}, map[string]StepRun{}
	for i, s := range r.records {
		r.index[s.Path] = i
		r.prior[s.Path] = s
	}
}

// reused returns a step's result from before the run waited, when it
// finished then.
func (r *run) reused(m *Step, path string) (any, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.prior[path]
	if !ok || !(final[st.State] || (st.State == "failed" && st.Note == "continued after the failure")) {
		return nil, false
	}
	if st.State == "skipped" {
		return skipped, true
	}
	var res any
	_ = json.Unmarshal(st.Result, &res)
	if m.Suspend != nil {
		if obj, ok := res.(map[string]any); ok {
			r.resume = obj["payload"]
		}
	}
	return res, true
}

// waitingBefore returns the result of a step that was waiting for its
// approval, so it does not run again.
func (r *run) waitingBefore(m *Step, path string) (any, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.prior[path]
	if !ok || st.State != "waiting" || m.Suspend == nil {
		return nil, false
	}
	var res any
	_ = json.Unmarshal(st.Result, &res)
	return res, true
}

// prepareApprovals finds the approval steps, and their links when there
// are any.
func (r *run) prepareApprovals(ctx context.Context) {
	r.suspend = map[string]bool{}
	var walk func([]Step)
	walk = func(mods []Step) {
		for i := range mods {
			s := &mods[i]
			if s.Suspend != nil {
				r.suspend[s.ID] = true
			}
			walk(s.Value.Modules)
			walk(s.Value.Default)
			for _, b := range s.Value.Branches {
				walk(b.Modules)
			}
		}
	}
	walk(r.p.Root.Value.Modules)
	for _, sub := range r.p.Subflows {
		walk(sub.Value.Modules)
	}
	if len(r.suspend) == 0 || r.m.Approvals == nil {
		return
	}
	secret, err := r.m.Approvals.Secret(ctx, "flow", r.id)
	if err != nil {
		return
	}
	base := ""
	if r.m.Approvals.Base != nil {
		base = strings.TrimRight(r.m.Approvals.Base(ctx), "/")
	}
	r.links = func(key string) map[string]any {
		u := approvals.Links(base, "flow", r.id, key, secret)
		return map[string]any{"page": u.Page, "resume": u.Resume, "cancel": u.Cancel}
	}
}

// vars are a step's expression variables: its scope's, the last approval's
// response (resume), and the links of the approval steps beside it
// (resume_urls).
func (r *run) vars(s *scope, path, id string) map[string]any {
	vars := s.vars()
	r.mu.Lock()
	vars["resume"] = r.resume
	r.mu.Unlock()
	if r.links != nil {
		prefix := strings.TrimSuffix(path, id)
		urls := map[string]any{}
		for sid := range r.suspend {
			urls[sid] = r.links(prefix + sid)
		}
		vars["resume_urls"] = urls
	}
	return vars
}

// approval waits for a step's approval: it opens it, and returns its
// response once given. The step's result becomes the response, with the
// step's own result under result.
func (r *run) approval(ctx context.Context, m *Step, path string, res any, vars map[string]any) (any, error) {
	if r.m.Approvals == nil {
		return nil, errors.New("approvals are unavailable")
	}
	sp := m.Suspend
	groups := []string{}
	if sp.UserGroupsRequired != nil {
		v, err := transform(*sp.UserGroupsRequired, vars)
		if err != nil {
			return nil, fmt.Errorf("approval groups: %w", err)
		}
		switch g := v.(type) {
		case []any:
			for _, x := range g {
				if s, ok := x.(string); ok && s != "" {
					groups = append(groups, s)
				}
			}
		case string:
			for _, s := range strings.Split(g, ",") {
				if s = strings.TrimSpace(s); s != "" {
					groups = append(groups, s)
				}
			}
		case nil:
		default:
			return nil, errors.New("approval groups are a list of group names")
		}
	}
	var form json.RawMessage
	if sp.ResumeForm != nil && sp.ResumeForm.Schema != nil && !sp.ResumeForm.Schema.Empty() {
		form, _ = json.Marshal(sp.ResumeForm.Schema)
	}
	title := m.Summary
	if title == "" {
		title = "Approve " + m.ID
	}
	a, err := r.m.Approvals.Open(ctx, approvals.Request{
		WorkspaceID: r.p.WorkspaceID, Kind: "flow", RunID: r.id, Key: path, SourceID: r.p.FlowID, SourceName: r.p.Name,
		Title: title, Description: sp.Description, Form: form, RequireAuth: sp.UserAuthRequired, DisallowSelf: sp.SelfApprovalDisabled,
		Groups: groups, Timeout: time.Duration(sp.Timeout) * time.Second, StartedBy: r.actor,
	})
	if err != nil {
		return nil, err
	}
	switch a.State {
	case "waiting":
		r.finish(path, "waiting", res, nil)
		r.update(path, func(st *StepRun) { st.Note = "waiting for approval" })
		r.logf("%s: waiting for approval.", m.ID)
		return nil, errSuspended
	case "approved":
		out := a.Result()
		if m.Value.Type != "identity" {
			out["result"] = res
		}
		r.mu.Lock()
		r.resume = out["payload"]
		r.mu.Unlock()
		r.finish(path, "succeeded", out, nil)
		r.update(path, func(st *StepRun) { st.Note = "approved by " + a.Responder })
		r.logf("%s: approved by %s.", m.ID, a.Responder)
		return out, nil
	}
	return nil, errors.New(a.Failure())
}

// suspendRun marks a run waiting, with the plan it resumes with.
func (m *Module) suspendRun(ctx context.Context, r *run) {
	raw, _ := json.Marshal(r.p)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(cleanup, `UPDATE flow_runs SET state='waiting',plan=$2,updated_at=now() WHERE job_id::text=$1 AND state<>'cancelled'`, r.id, m.Vault.Seal(string(raw)))
}

// RunResumes resumes waiting runs once their approvals are answered or
// expire, until ctx ends.
func (m *Module) RunResumes(ctx context.Context) {
	interval := m.Jobs.PollInterval
	if interval <= 0 || interval > time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		m.resumeWaiting(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Module) resumeWaiting(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT job_id::text FROM flow_runs WHERE state='waiting' ORDER BY updated_at LIMIT 200`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if m.Approvals != nil {
			if n, err := m.Approvals.Waiting(ctx, "flow", id); err != nil || n > 0 {
				continue
			}
		}
		if n, err := m.waitsPending(ctx, id); err != nil || n > 0 {
			continue
		}
		if err := m.resume(ctx, id); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Resuming flow run failed", "run_id", id, "error", err)
		}
	}
}

// resume queues the next execution of a waiting run.
func (m *Module) resume(ctx context.Context, id string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var sealed, actorID, actor, grant string
	if err = tx.QueryRow(ctx, `SELECT fr.plan,j.actor_id::text,j.actor,j.delegation FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id WHERE fr.job_id::text=$1 AND fr.state='waiting' FOR UPDATE OF fr SKIP LOCKED`, id).
		Scan(&sealed, &actorID, &actor, &grant); err != nil {
		return nil
	}
	var p plan
	stop := func(why string) error {
		if _, err := tx.Exec(ctx, `UPDATE flow_runs SET state='cancelled',updated_at=now() WHERE job_id::text=$1`, id); err != nil {
			return err
		}
		slog.WarnContext(ctx, "Flow run cannot resume", "run_id", id, "reason", why)
		// The audit entry is written with the cancellation, so nobody sees a
		// cancelled run that has no record of why. It sits behind a savepoint:
		// a failed entry does not keep the run waiting.
		if sp, err := tx.Begin(ctx); err == nil {
			if platform.WriteAudit(ctx, sp, platform.AuditEntry{Actor: actor, ActorID: actorID, Action: "flow.run.blocked", Resource: p.FlowID, Outcome: "denied",
				Details: map[string]any{"run": id, "reason": "cannot resume: " + why}}) == nil {
				err = sp.Commit(ctx)
			} else {
				err = sp.Rollback(ctx)
			}
			if err != nil {
				return err
			}
		}
		slog.WarnContext(ctx, "Flow run blocked", "flow_id", p.FlowID, "run_id", id, "reason", "cannot resume: "+why)
		return tx.Commit(ctx)
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil {
		return stop("its plan could not be read")
	}
	octx, u, err := m.runOwner(ctx, tx, actorID, p.FlowID, grant)
	if err != nil {
		return stop(err.Error())
	}
	if err = m.subFlowsAllowed(ctx, tx, ownRole(octx, u), p); err != nil {
		return stop(err.Error())
	}
	p.RunID = id
	j, err := m.Jobs.EnqueueTx(octx, tx, u, "flow.run", "flow-resume:"+id, "Flow: "+p.Name+" (resumed)", p)
	if errors.Is(err, jobs.ErrBusy) {
		return nil
	}
	var stopped *jobs.StoppedError
	if errors.As(err, &stopped) {
		// It keeps waiting until automations are turned back on.
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE flow_runs SET state='',current_job=$2,updated_at=now() WHERE job_id::text=$1`, id, j.ID); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.started(ctx, m.DB, platform.User{ID: actorID, Username: actor}, p.FlowID, j.ID, "resume")
	return nil
}

// cancelRun cancels a run: a waiting one stops waiting, and a running
// one's current execution is cancelled.
func (m *Module) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("job")
	var state string
	var current *string
	err := m.DB.QueryRow(r.Context(), `SELECT state,COALESCE(current_job,job_id)::text FROM flow_runs WHERE job_id::text=$1`, id).Scan(&state, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Run not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	switch state {
	case "waiting":
		tag, err := m.DB.Exec(r.Context(), `UPDATE flow_runs SET state='cancelled',updated_at=now() WHERE job_id::text=$1 AND state='waiting'`, id)
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The run is no longer waiting")
			return
		}
	case "cancelled":
		platform.Error(w, 409, "The run was already cancelled")
		return
	default:
		if _, err := m.Jobs.Cancel(r.Context(), platform.CurrentUser(r), *current); err != nil {
			platform.Error(w, 409, "The run is not running")
			return
		}
	}
	if m.Approvals != nil {
		m.Approvals.Close(r.Context(), "flow", id)
	}
	platform.Audit(m.DB, r, "flow.run.cancel", id, "success")
	run, err := m.Run(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	platform.JSON(w, 200, run)
}
