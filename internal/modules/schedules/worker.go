package schedules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"log/slog"
	"strings"
	"time"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// maxItems is how many runs one polled occurrence starts.
const maxItems = 20

// Run uses persisted cursors; row locks make concurrent pollers harmless.
func (m *Module) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		tickCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := m.Tick(tickCtx, time.Now().UTC())
		cancel()
		if err == nil {
			m.ticked.Store(time.Now().UnixNano())
		}
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Schedule polling failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (m *Module) Tick(ctx context.Context, now time.Time) error {
	config, err := m.Jobs.Configuration(ctx)
	if err != nil {
		return err
	}
	if config.Paused {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM schedules s JOIN users u ON u.id=s.owner_id WHERE s.enabled AND s.next_run<=$1 ORDER BY s.next_run LIMIT 100`, now)
	if err != nil {
		return err
	}
	candidates := []Schedule{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	owners, err := m.tenants(ctx, candidates)
	if err != nil {
		return err
	}
	for _, s := range candidates {
		// Each Schedule fires as the tenant that owns it, read from its
		// row, never from the poller's own context.
		s.archived = m.archived(ctx, owners[s.ID])
		if err = m.dispatch(tenant.With(ctx, owners[s.ID]), s, now); err != nil {
			return err
		}
	}
	return m.followUp(ctx)
}

// archived reports whether tenant t is archived: its Schedules do not
// fire (each due occurrence is recorded as skipped) and what they started
// is not followed up. A failed read counts as archived.
func (m *Module) archived(ctx context.Context, t tenant.ID) bool {
	return platform.TenantArchived(ctx, m.DB, t)
}

// tenants returns the tenant that owns each Schedule.
func (m *Module) tenants(ctx context.Context, list []Schedule) (map[string]tenant.ID, error) {
	out := map[string]tenant.ID{}
	if len(list) == 0 {
		return out, nil
	}
	ids := make([]string, len(list))
	for i, s := range list {
		ids[i] = s.ID
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,tenant_id FROM schedules WHERE id::text=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var of tenant.ID
		if err := rows.Scan(&id, &of); err != nil {
			return nil, err
		}
		out[id] = of
	}
	return out, rows.Err()
}

// starter prepares a run of a Schedule's target with arguments.
func (m *Module) starter(ctx context.Context, s Schedule, args map[string]any) (Starter, int, error) {
	kind, _, id := s.target()
	switch {
	case s.NodeID != "":
		// A Flow's Schedule node starts the Flow at itself.
		if m.PrepareNode == nil {
			return nil, 0, errors.New("Flows are unavailable")
		}
		due, _ := args["scheduledFor"].(time.Time)
		return m.PrepareNode(ctx, id, s.NodeID, s.Timezone, due)
	case kind == "flow":
		if m.PrepareFlow == nil {
			return nil, 0, errors.New("Flows are unavailable")
		}
		return m.PrepareFlow(ctx, id, args, false)
	case kind == "action":
		if m.PrepareAction == nil {
			return nil, 0, errors.New("Actions are unavailable")
		}
		return m.PrepareAction(ctx, id, args, false)
	case m.PrepareProcedure != nil:
		// Checks unreviewed changes as Flows and Actions do.
		return m.PrepareProcedure(ctx, id, args, false)
	}
	prepared, version, err := m.Prepare(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	return m.enqueuer(prepared), version, nil
}

// enqueuer starts a prepared job; its reference is the job.
func (m *Module) enqueuer(p jobs.Prepared) Starter {
	return func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (string, string, error) {
		resource := p.Resource
		if unique {
			resource = "schedule-run:" + platform.ID()
		}
		j, err := m.Jobs.EnqueueTx(ctx, tx, u, p.Kind, resource, p.Label, p.Payload)
		return j.ID, "job:" + j.ID, err
	}
}

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// unreviewed reports a run refused because someone who is not an
// administrator changed what it runs since an administrator saved it
// (actions.UnreviewedError): the occurrence is blocked rather than
// retried, and the owner sees why.
func unreviewed(err error) bool {
	var u interface{ Unreviewed() bool }
	return errors.As(err, &u) && u.Unreviewed()
}

func (m *Module) dispatch(ctx context.Context, s Schedule, now time.Time) error {
	// Freeze windows that hold automatic changes hold Schedules.
	ctx = platform.WithChangeOrigin(ctx, platform.OriginSchedule)
	next := s.NextRun
	if s.Kind != "once" {
		c, err := parse(s.Expression, s.Timezone)
		if err != nil {
			return err
		}
		next = c.Next(now)
		if next.IsZero() {
			return errors.New("Schedule has no future occurrence")
		}
	}
	if s.EndsAt != nil && s.NextRun.After(*s.EndsAt) {
		// Past its end: the Schedule stops without an occurrence.
		_, err := m.DB.Exec(ctx, `UPDATE schedules SET enabled=false WHERE id=$1 AND version=$2 AND next_run=$3`, s.ID, s.Version, s.NextRun)
		return err
	}
	target, table, targetID := s.target()
	outcome, detail := "queued", "Submitted the current "+target+" definition"
	var start Starter
	var targetVersion int
	var prepErr error
	switch {
	case s.archived:
		outcome, detail = "skipped", "This Schedule's tenant is archived, so it does not run"
	case s.MissedPolicy == "skip" && now.Sub(s.NextRun) >= time.Minute:
		outcome, detail = "skipped", "Missed occurrences skipped; advanced to the next future run"
	case s.CheckActionID != "":
		// The check runs first; followUp starts the target from its result.
		outcome, detail = "checking", "Running the check"
		if m.PrepareAction == nil {
			prepErr = errors.New("Actions are unavailable")
		} else {
			var state any
			if s.PollState != nil {
				_ = json.Unmarshal(s.PollState, &state)
			}
			start, _, prepErr = m.PrepareAction(ctx, s.CheckActionID, map[string]any{"state": state, "scheduledFor": s.NextRun, "schedule": s.Name}, true)
		}
	default:
		start, targetVersion, prepErr = m.starter(ctx, s, withDue(s.Args, s.NextRun))
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var ownerID string
	err = tx.QueryRow(ctx, `SELECT owner_id FROM schedules WHERE id=$1 AND enabled AND version=$2 AND next_run=$3 FOR UPDATE SKIP LOCKED`, s.ID, s.Version, s.NextRun).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Pause can race with candidate preparation; recheck before accepting work.
	var paused bool
	if err = tx.QueryRow(ctx, `SELECT COALESCE((value->>'paused')::boolean,false) FROM settings WHERE key='jobs' FOR SHARE`).Scan(&paused); err != nil {
		return err
	}
	if paused {
		return nil
	}
	// The occurrence runs as the Schedule's owner, raised for what it
	// starts only (see raise).
	var actor platform.User
	err = tx.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now()) FOR SHARE`, ownerID).Scan(&actor.ID, &actor.Username, &actor.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		outcome, detail = "blocked", "Schedule owner is no longer an active user"
	} else if err != nil {
		return err
	}
	runCtx, runAs := ctx, actor
	if outcome == "checking" || outcome == "queued" {
		kind, id := target, targetID
		if outcome == "checking" {
			kind, id = "action", s.CheckActionID
		}
		var raiseErr error
		if runCtx, runAs, raiseErr = m.raise(ctx, tx, actor, kind, id); raiseErr != nil {
			outcome, detail = "blocked", raiseErr.Error()
			m.blockedRun(ctx, tx, s, actor, raiseErr.Error())
		}
	}
	var jobID, checkJob any
	refs := []string{}
	switch {
	case outcome == "checking" && prepErr != nil:
		outcome, detail = "failed", "Check preparation failed; review the check Action"
	case outcome == "checking":
		job, retry, err := m.begin(runCtx, tx, start, runAs, true)
		if unreviewed(err) {
			outcome, detail = "blocked", "The check Action: "+err.Error()
			break
		}
		if retry || err != nil {
			return err
		}
		checkJob = job
	case outcome == "queued" && prepErr != nil:
		outcome, detail = "failed", title(target)+" preparation failed; review its targets and configuration"
	case outcome == "queued":
		var currentVersion int
		// table is procedures, flows or actions, never user input.
		if err = tx.QueryRow(ctx, `SELECT version FROM `+table+` WHERE id=$1 FOR SHARE`, targetID).Scan(&currentVersion); err != nil {
			return err
		}
		if currentVersion != targetVersion {
			return nil
		} // Retry a changed snapshot next poll without consuming the occurrence.
		nested, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		job, ref, enqueueErr := start(runCtx, nested, runAs, false)
		if enqueueErr != nil {
			if err = nested.Rollback(ctx); err != nil {
				return err
			}
			if deferral, _, frozen := platform.FrozenChange(enqueueErr); frozen && deferral != "skip" {
				// The occurrence waits for the freeze to end: it stays due
				// and runs once when the change calendar allows it.
				return nil
			} else if frozen {
				outcome, detail = "skipped", enqueueErr.Error()
			} else if errors.Is(enqueueErr, jobs.ErrBusy) {
				outcome, detail = "skipped", title(target)+" already pending or running; overlapping occurrence skipped"
			} else if unreviewed(enqueueErr) {
				outcome, detail = "blocked", enqueueErr.Error()
			} else {
				return enqueueErr
			}
		} else {
			if err = nested.Commit(ctx); err != nil {
				return err
			}
			refs = []string{ref}
			// A run that waits for an Approval (hostrun:) has no
			// execution yet; its ref is followed instead.
			if job != "" {
				jobID = job
			}
		}
	}
	jobList := []string{}
	if jobID != nil {
		jobList = append(jobList, jobID.(string))
	}
	if _, err = tx.Exec(ctx, `INSERT INTO schedule_occurrences(schedule_id,due,outcome,detail,job_id,jobs,refs,check_job,followed) VALUES($1,$2,$3,$4,$5,$6::uuid[],$7,$8,$9)`,
		s.ID, s.NextRun, outcome, detail, jobID, jobList, refs, checkJob, len(refs) == 0 && outcome != "failed"); err != nil {
		return err
	}
	// A one-time Schedule is done once its occurrence is recorded.
	// It is also done once its next run would come after its end.
	if _, err = tx.Exec(ctx, `UPDATE schedules SET next_run=$2,enabled=enabled AND kind<>'once' AND (ends_at IS NULL OR $2<=ends_at) WHERE id=$1`, s.ID, next); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'schedule.occurrence',$2,$3)`, s.Owner, s.ID, outcome); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// begin starts a run in a nested transaction; retry reports an overlapping
// run, to try again on the next poll.
func (m *Module) begin(ctx context.Context, tx pgx.Tx, start Starter, actor platform.User, unique bool) (string, bool, error) {
	nested, err := tx.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	job, _, err := start(ctx, nested, actor, unique)
	if err != nil {
		_ = nested.Rollback(ctx)
		if errors.Is(err, jobs.ErrBusy) {
			return "", true, nil
		}
		return "", false, err
	}
	return job, false, nested.Commit(ctx)
}

// open is an occurrence still being followed.
type open struct {
	id       int64
	schedule Schedule
	due      time.Time
	outcome  string
	checkJob *string
	refs     []string
	jobs     []string
}

// followUp moves occurrences along: from a finished check to the runs it
// asks for, and from finished runs to the error or recovery handler.
func (m *Module) followUp(ctx context.Context) error {
	if m.Follow == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT o.id,o.due,o.outcome,o.check_job::text,o.refs,o.jobs::text[],`+columns+`
 FROM schedule_occurrences o JOIN schedules s ON s.id=o.schedule_id JOIN users u ON u.id=s.owner_id
 WHERE o.outcome='checking' OR NOT o.followed ORDER BY o.id LIMIT 100`)
	if err != nil {
		return err
	}
	var list []open
	for rows.Next() {
		var o open
		var dest []any
		dest = append(dest, &o.id, &o.due, &o.outcome, &o.checkJob, &o.refs, &o.jobs)
		s, err := scan(scanPrefix{rows, dest})
		if err != nil {
			rows.Close()
			return err
		}
		o.schedule = s
		list = append(list, o)
	}
	rows.Close()
	scheds := make([]Schedule, len(list))
	for i, o := range list {
		scheds[i] = o.schedule
	}
	owners, err := m.tenants(ctx, scheds)
	if err != nil {
		return err
	}
	for _, o := range list {
		// The runs a check starts and the handlers a result starts are the
		// Schedule's tenant's work, like its occurrence; the poller's own
		// context is the platform's.
		octx := tenant.With(ctx, owners[o.schedule.ID])
		var err error
		if m.archived(ctx, owners[o.schedule.ID]) {
			// Nothing more starts for an archived tenant: no run after a
			// check, no error or recovery handler.
			if _, err = m.DB.Exec(ctx, `UPDATE schedule_occurrences SET outcome=CASE WHEN outcome='checking' THEN 'skipped' ELSE outcome END,detail=$2,followed=true WHERE id=$1`, o.id, "This Schedule's tenant is archived, so nothing more runs for it"); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Following schedule occurrence failed", "occurrence_id", o.id, "error", err)
			}
			continue
		}
		if o.outcome == "checking" {
			err = m.afterCheck(octx, o)
		} else {
			err = m.afterRuns(octx, o)
		}
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Following schedule occurrence failed", "occurrence_id", o.id, "error", err)
		}
	}
	return nil
}

// scanPrefix scans leading columns before a Schedule's.
type scanPrefix struct {
	row    pgx.Row
	prefix []any
}

func (p scanPrefix) Scan(dest ...any) error { return p.row.Scan(append(p.prefix, dest...)...) }

// afterCheck reads a finished check and starts what it asks for: false
// skips the occurrence; a list (or {"items": [...], "state": ...}) starts
// one run per item with the item's fields as extra arguments; anything
// else starts one run.
func (m *Module) afterCheck(ctx context.Context, o open) error {
	if o.checkJob == nil {
		return nil
	}
	state, message := m.Follow(ctx, "job:"+*o.checkJob)
	if state == "" {
		return nil
	}
	s := o.schedule
	if state != "succeeded" {
		return m.record(ctx, o, "failed", "The check failed: "+message, nil, true)
	}
	var result any
	if m.Result != nil {
		if raw, err := m.Result(ctx, *o.checkJob); err == nil && len(raw) > 0 {
			_ = json.Unmarshal(raw, &result)
		}
	}
	var items []any
	var pollState any
	polled := false
	switch v := result.(type) {
	case bool:
		if !v {
			return m.record(ctx, o, "skipped", "The check returned false", nil, false)
		}
	case []any:
		items, polled = v, true
	case map[string]any:
		if list, ok := v["items"].([]any); ok {
			items, polled = list, true
			pollState = v["state"]
		}
	}
	if polled && pollState == nil {
		// Without a state of its own, a poll keeps its items as the state.
		pollState = items
	}
	if polled {
		raw, _ := json.Marshal(pollState)
		if _, err := m.DB.Exec(ctx, `UPDATE schedules SET poll_state=$2::jsonb WHERE id=$1`, s.ID, string(raw)); err != nil {
			return err
		}
		if len(items) == 0 {
			return m.record(ctx, o, "skipped", "The check found no new items", nil, false)
		}
	} else {
		items = []any{nil}
	}
	if len(items) > maxItems {
		items = items[:maxItems]
	}
	starts := make([]Starter, 0, len(items))
	for _, item := range items {
		args := map[string]any{}
		for k, v := range s.Args {
			args[k] = v
		}
		if obj, ok := item.(map[string]any); ok {
			for k, v := range obj {
				args[k] = v
			}
		} else if item != nil {
			args["item"] = item
		}
		start, _, err := m.starter(ctx, s, withDue(args, o.due))
		if err != nil {
			kind, _, _ := s.target()
			return m.record(ctx, o, "failed", title(kind)+" preparation failed; review its targets and configuration", nil, true)
		}
		starts = append(starts, start)
	}
	return m.startRuns(ctx, o, starts, polled)
}

// startRuns starts the runs a check asked for and records them.
func (m *Module) startRuns(ctx context.Context, o open, starts []Starter, polled bool) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var outcome string
	if tx.QueryRow(ctx, `SELECT outcome FROM schedule_occurrences WHERE id=$1 FOR UPDATE SKIP LOCKED`, o.id).Scan(&outcome) != nil || outcome != "checking" {
		return nil
	}
	actor, err := m.owner(ctx, tx, o.schedule.ID)
	if err != nil {
		return err
	}
	var jobIDs, refs []string
	blocked := ""
	kind, _, targetID := o.schedule.target()
	runCtx, runAs, raiseErr := m.raise(ctx, tx, actor, kind, targetID)
	if raiseErr != nil {
		blocked, starts = raiseErr.Error(), nil
		m.blockedRun(ctx, tx, o.schedule, actor, raiseErr.Error())
	}
	for _, start := range starts {
		nested, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		job, ref, err := start(runCtx, nested, runAs, polled)
		if err != nil {
			_ = nested.Rollback(ctx)
			if errors.Is(err, jobs.ErrBusy) {
				continue
			}
			if unreviewed(err) {
				blocked = err.Error()
				break
			}
			return err
		}
		if err = nested.Commit(ctx); err != nil {
			return err
		}
		if job != "" {
			jobIDs = append(jobIDs, job)
		}
		refs = append(refs, ref)
	}
	outcome, detail := "queued", "The check passed; submitted the current "+kind+" definition"
	if polled {
		detail = fmt.Sprintf("The check found new items; started %d runs", len(refs))
	}
	switch {
	case blocked != "":
		// Runs already started keep going; the rest wait for a review.
		outcome, detail = "blocked", blocked
	case len(refs) == 0:
		outcome, detail = "skipped", title(kind)+" already pending or running; overlapping occurrence skipped"
	}
	var first any
	if len(jobIDs) > 0 {
		first = jobIDs[0]
	}
	if _, err = tx.Exec(ctx, `UPDATE schedule_occurrences SET outcome=$2,detail=$3,job_id=$4,jobs=$5::uuid[],refs=$6,followed=$7 WHERE id=$1`,
		o.id, outcome, detail, first, jobIDs, refs, len(refs) == 0); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// afterRuns waits for an occurrence's runs, then runs the error handler
// after a failure, or the recovery handler after the first success that
// follows failures.
func (m *Module) afterRuns(ctx context.Context, o open) error {
	state, message := "succeeded", ""
	if o.outcome == "failed" {
		state, message = "failed", "The occurrence failed: "+o.outcomeDetail(ctx, m)
	}
	var summaries []string
	for _, ref := range o.refs {
		st, msg := m.Follow(ctx, ref)
		if strings.HasPrefix(ref, "hostrun:") && msg != "" {
			summaries = append(summaries, msg)
		}
		if st == "" {
			if len(summaries) > 0 {
				// While it waits for its Approval or runs.
				_, _ = m.DB.Exec(ctx, `UPDATE schedule_occurrences SET detail=$2 WHERE id=$1 AND NOT followed`, o.id, strings.Join(summaries, "; "))
			}
			return nil
		}
		if st != "succeeded" && state == "succeeded" {
			state, message = "failed", msg
		}
	}
	if len(summaries) > 0 {
		// A run on Server hosts says how each Server went, on the
		// occurrence ("5 Succeeded, 1 Failed, 1 Offline").
		if _, err := m.DB.Exec(ctx, `UPDATE schedule_occurrences SET detail=$2 WHERE id=$1 AND NOT followed`, o.id, strings.Join(summaries, "; ")); err != nil {
			return err
		}
	}
	return m.record(ctx, o, "", message, &state, false)
}

func (o open) outcomeDetail(ctx context.Context, m *Module) string {
	var detail string
	_ = m.DB.QueryRow(ctx, `SELECT detail FROM schedule_occurrences WHERE id=$1`, o.id).Scan(&detail)
	return detail
}

// owner is a Schedule's owner, who its runs and handlers run as, while
// an active user; each start raises them for what it runs (see raise).
func (m *Module) owner(ctx context.Context, tx pgx.Tx, schedule string) (platform.User, error) {
	var u platform.User
	err := tx.QueryRow(ctx, `SELECT u.id,u.username,u.role FROM schedules s JOIN users u ON u.id=s.owner_id WHERE s.id=$1 AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, schedule).
		Scan(&u.ID, &u.Username, &u.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, errors.New("Schedule owner is no longer an active user")
	}
	return u, err
}

// withDue adds when an occurrence was due to a run's arguments, for
// Schedule nodes; other targets drop it (loose) or ignore it.
func withDue(args map[string]any, due time.Time) map[string]any {
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	out["scheduledFor"] = due
	return out
}

// blockedRun records that an occurrence could not start for its owner;
// for a Flow it is the Flow run audit Flows record.
func (m *Module) blockedRun(ctx context.Context, tx pgx.Tx, s Schedule, owner platform.User, why string) {
	slog.WarnContext(ctx, "Schedule blocked", "schedule", s.Name, "reason", why)
	if s.FlowID == "" {
		return
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), tx, platform.AuditEntry{Actor: owner.Username, ActorID: owner.ID, Action: "flow.run.blocked", Resource: s.FlowID, Outcome: "denied",
		Details: map[string]any{"schedule": s.ID, "reason": why}})
}

// record settles an occurrence. With outcome set it replaces the
// occurrence's outcome (a check's verdict); failed counts as a failure.
// With runState set, its runs ended that way. Either way a failure runs
// the error handler and a success after failures runs the recovery
// handler.
func (m *Module) record(ctx context.Context, o open, outcome, detail string, runState *string, failed bool) error {
	final := ""
	switch {
	case runState != nil:
		final = *runState
	case failed:
		final = "failed"
	}
	s := o.schedule
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var current string
	var followed bool
	if tx.QueryRow(ctx, `SELECT outcome,followed FROM schedule_occurrences WHERE id=$1 FOR UPDATE SKIP LOCKED`, o.id).Scan(&current, &followed) != nil {
		return nil
	}
	if outcome != "" {
		if current != "checking" {
			return nil
		}
		if _, err = tx.Exec(ctx, `UPDATE schedule_occurrences SET outcome=$2,detail=$3,followed=true,run_state=$4 WHERE id=$1`, o.id, outcome, detail, final); err != nil {
			return err
		}
	} else {
		if followed {
			return nil
		}
		if _, err = tx.Exec(ctx, `UPDATE schedule_occurrences SET followed=true,run_state=$2 WHERE id=$1`, o.id, final); err != nil {
			return err
		}
	}
	var failures int
	if err = tx.QueryRow(ctx, `SELECT failures FROM schedules WHERE id=$1 FOR UPDATE`, s.ID).Scan(&failures); err != nil {
		return err
	}
	handler, args := "", map[string]any{"schedule": s.Name, "scheduleId": s.ID, "scheduledFor": o.due, "jobs": o.jobs}
	switch final {
	case "failed":
		failures++
		handler = s.ErrorHandlerID
		args["error"], args["failures"] = detail, failures
		if _, err = tx.Exec(ctx, `UPDATE schedules SET failures=$2 WHERE id=$1`, s.ID, failures); err != nil {
			return err
		}
	case "succeeded":
		if failures > 0 {
			handler = s.RecoveryHandlerID
			args["failures"] = failures
			if _, err = tx.Exec(ctx, `UPDATE schedules SET failures=0 WHERE id=$1`, s.ID); err != nil {
				return err
			}
		}
	}
	if handler != "" && m.PrepareAction != nil {
		if start, _, err := m.PrepareAction(ctx, handler, args, true); err != nil {
			slog.ErrorContext(ctx, "Schedule handler could not be prepared", "schedule", s.Name, "error", err)
		} else if actor, err := m.owner(ctx, tx, s.ID); err == nil {
			hctx, hactor, err := m.raise(ctx, tx, actor, "action", handler)
			if err != nil {
				slog.WarnContext(ctx, "Schedule handler did not run", "schedule", s.Name, "error", err)
			} else if job, _, err := m.begin(hctx, tx, start, hactor, true); unreviewed(err) {
				slog.WarnContext(ctx, "Schedule handler did not run", "schedule", s.Name, "error", err)
			} else if err == nil && job != "" {
				if _, err = tx.Exec(ctx, `UPDATE schedule_occurrences SET handler_job=$2 WHERE id=$1`, o.id, job); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit(ctx)
}
