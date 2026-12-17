package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretscan"
)

// Executor runs one step type through the code that already does that
// work. Start begins the work and returns at once: a step that takes time
// answers running with a Ref (an execution, an Approval) that Poll reads
// later. Poll and Cancel must be safe to call more than once. Executors
// are called outside any database transaction.
type Executor interface {
	Start(ctx context.Context, w Work) (Outcome, error)
	Poll(ctx context.Context, w Work, ref string) (Outcome, error)
	Cancel(ctx context.Context, w Work, ref string)
}

// Work is one step to run, as the person who runs the plan.
type Work struct {
	RunID  string
	StepID string
	// Step is the step with the run's variable values filled in.
	Step Step
	// User is the person who runs the plan, with their role as it is now
	// and never more than when they started the run.
	User    platform.User
	Attempt int
	// Server is the Server the step acts on: its target, else the Server
	// of its service.
	Server string
	// PlanName names the plan, for the work's own records.
	PlanName string
	// Groups are the approver groups of the Recovery settings, for
	// approval steps.
	Groups []string
}

// Outcome is where a step's work stands.
type Outcome struct {
	// State is running, succeeded or failed.
	State string
	// Ref finds the work again (an execution ID); Link opens it.
	Ref, Link string
	// Message says what happened, without secrets.
	Message  string
	Evidence []Evidence
}

// Evidence is one thing a step left to look at later: a log, a check
// result.
type Evidence struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	Link string    `json:"link,omitempty"`
}

// Step states of a run.
const (
	stPending   = "pending"
	stStarting  = "starting"
	stRunning   = "running"
	stWaiting   = "waiting"
	stSucceeded = "succeeded"
	stFailed    = "failed"
	stSkipped   = "skipped"
	stCancelled = "cancelled"
	stDecision  = "decision"
)

// Run states.
const (
	runApproval   = "approval"
	runRunning    = "running"
	runPaused     = "paused"
	runAttention  = "attention"
	runRollback   = "rollback"
	runSucceeded  = "succeeded"
	runCancelled  = "cancelled"
	runRolledBack = "rolled_back"
	runFailed     = "failed"
	runRejected   = "rejected"
)

// activeRunStates are the states of a run that is not over.
var activeRunStates = []string{runApproval, runRunning, runPaused, runAttention, runRollback}

func terminal(state string) bool {
	return state == stSucceeded || state == stFailed || state == stSkipped || state == stCancelled
}

// safeToRepeat are the step types that change nothing outside the run,
// so one interrupted while starting can simply start again. Any other
// goes to a person to decide.
var safeToRepeat = map[string]bool{StepWait: true, StepManual: true, StepCheck: true}

// Engine limits: what one pass does, so its cost stays bounded.
const (
	runsPerTick    = 50
	startsPerRun   = 10
	pollsPerRun    = 25
	leaseFor       = 2 * time.Minute
	retryBackoff   = 30 * time.Second
	engineInterval = 3 * time.Second
	systemActor    = "WeManageIt"
)

// stepRow is one step of a run as stored.
type stepRow struct {
	StepID     string
	Stage      int
	Index      int
	Type       string
	Rollback   bool
	State      string
	Attempt    int
	NotBefore  *time.Time
	LeaseUntil *time.Time
	Fence      int64
	RefKind    string
	Ref        string
	Link       string
	StartedAt  *time.Time
	FinishedAt *time.Time
	Deadline   *time.Time
	Message    string
	DoneBy     string
	Evidence   []Evidence
}

// plannedSkip is a pending step a pass skips, and why.
type plannedSkip struct{ Step, Reason string }

// schedule decides, for one pass, which pending steps start and which are
// skipped. Stages of the mode (the plan's stages, or its rollback stages)
// run in order: a stage starts once every earlier one is clear (each step
// finished, any failure in an optional step). In a stage a step starts
// once every step it waits for has finished, if its condition holds:
// by default all of them succeeded or were skipped; always; failed (one
// of them failed); or a test on a variable. A failed stage stops every
// later one. It costs a few passes over the steps and their waits.
func schedule(d Definition, rows map[string]*stepRow, values map[string]string, rollback bool, now time.Time) ([]string, []plannedSkip) {
	state := map[string]string{}
	for id, r := range rows {
		state[id] = r.State
	}
	var starts []string
	var skips []plannedSkip
	planned := map[string]bool{}
	for changed := true; changed; {
		changed = false
		clear := true
		for _, st := range d.Stages {
			if st.Rollback != rollback {
				continue
			}
			gate := clear
			for _, s := range st.Steps {
				r := rows[s.ID]
				if !gate || r == nil || state[s.ID] != stPending || planned[s.ID] {
					continue
				}
				if r.NotBefore != nil && r.NotBefore.After(now) {
					continue
				}
				ready, failed := true, false
				for _, dep := range s.DependsOn {
					ds := state[dep]
					if !terminal(ds) {
						ready = false
						break
					}
					if ds == stFailed || ds == stCancelled {
						failed = true
					}
				}
				if !ready {
					continue
				}
				c, _ := parseWhen(s.When)
				reason := ""
				switch {
				case c.Kind == "" && failed:
					reason = "A step it waits for did not succeed"
				case c.Kind == "failed" && !failed:
					reason = "Nothing it waits for failed"
				case c.Kind == "test" && !c.holds(values):
					reason = "Its condition " + s.When + " does not hold"
				}
				planned[s.ID] = true
				if reason != "" {
					skips = append(skips, plannedSkip{s.ID, reason})
					state[s.ID] = stSkipped
					changed = true
				} else {
					starts = append(starts, s.ID)
				}
			}
			for _, s := range st.Steps {
				ss := state[s.ID]
				if planned[s.ID] && ss == stPending {
					ss = stRunning
				}
				if !terminal(ss) || (ss == stFailed || ss == stCancelled) && !s.Optional {
					clear = false
				}
			}
		}
	}
	return starts, skips
}

// outcome says where the steps of a mode stand after a pass: "" while
// something can still move, done when every step finished and none
// blocks, blocked when a failure or a decision stops what is left.
func outcome(d Definition, rows map[string]*stepRow, rollback bool, now time.Time) string {
	blocking, moving, finished := false, false, true
	for _, st := range d.Stages {
		if st.Rollback != rollback {
			continue
		}
		for _, s := range st.Steps {
			r := rows[s.ID]
			if r == nil {
				continue
			}
			switch r.State {
			case stStarting, stRunning, stWaiting:
				moving, finished = true, false
			case stDecision:
				blocking, finished = true, false
			case stPending:
				finished = false
				if r.NotBefore != nil && r.NotBefore.After(now) {
					moving = true
				}
			case stFailed, stCancelled:
				if !s.Optional {
					blocking = true
				}
			}
		}
	}
	switch {
	case moving:
		return ""
	case blocking:
		return "blocked"
	case finished:
		return "done"
	}
	return ""
}

// runRow is a run as the engine reads it.
type runRow struct {
	ID          string
	PlanID      string
	PlanName    string
	PlanVersion int
	State       string
	Raw         []byte
	Hash        string
	Values      map[string]string
	Refs        []string
	StartedBy   string
	StartedByID string
	StartedRole string
	ApprovalID  string
	def         Definition
}

const runRowColumns = `id::text,plan_id::text,plan_name,plan_version,state,definition,definition_hash,vals,refs,started_by,started_by_id,started_role,COALESCE(approval_id::text,'')`

func scanRunRow(row pgx.Row) (runRow, error) {
	var r runRow
	var vals []byte
	if err := row.Scan(&r.ID, &r.PlanID, &r.PlanName, &r.PlanVersion, &r.State, &r.Raw, &r.Hash, &vals, &r.Refs, &r.StartedBy, &r.StartedByID, &r.StartedRole, &r.ApprovalID); err != nil {
		return r, err
	}
	_ = json.Unmarshal(vals, &r.Values)
	if r.Values == nil {
		r.Values = map[string]string{}
	}
	d, err := decodeDefinition(r.Raw)
	if err != nil {
		return r, err
	}
	r.def = d
	return r, nil
}

// definitionHash is the hash a published version is known by: of the
// definition as Core encodes it, so a copy read back from the database
// hashes the same.
func definitionHash(d Definition) string {
	raw, _ := json.Marshal(d)
	return hashOf(raw)
}

const stepColumns = `step_id,stage_index,step_index,type,rollback,state,attempt,not_before,lease_until,fence,ref_kind,ref,link,started_at,finished_at,deadline,message,done_by,evidence`

func loadSteps(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, t int64, runID string) (map[string]*stepRow, []*stepRow, error) {
	rows, err := q.Query(ctx, `SELECT `+stepColumns+` FROM recovery_run_steps WHERE tenant_id=$1 AND run_id::text=$2 ORDER BY rollback,stage_index,step_index`, t, runID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	byID := map[string]*stepRow{}
	list := []*stepRow{}
	for rows.Next() {
		r := &stepRow{}
		var ev []byte
		if err := rows.Scan(&r.StepID, &r.Stage, &r.Index, &r.Type, &r.Rollback, &r.State, &r.Attempt, &r.NotBefore, &r.LeaseUntil, &r.Fence, &r.RefKind, &r.Ref,
			&r.Link, &r.StartedAt, &r.FinishedAt, &r.Deadline, &r.Message, &r.DoneBy, &ev); err != nil {
			return nil, nil, err
		}
		_ = json.Unmarshal(ev, &r.Evidence)
		if r.Evidence == nil {
			r.Evidence = []Evidence{}
		}
		byID[r.StepID] = r
		list = append(list, r)
	}
	return byID, list, rows.Err()
}

// clip masks what looks like a secret and keeps a text short.
func clip(s string, n int) string {
	s = secretscan.Mask(strings.TrimSpace(s), true)
	if len(s) > n {
		s = s[:n]
	}
	return s
}

// event adds one entry to a run's record.
func (m *Module) event(ctx context.Context, q platform.Execer, t int64, runID, actor, actorID, kind, stepID, message string) error {
	_, err := q.Exec(ctx, `INSERT INTO recovery_run_events(tenant_id,run_id,at,actor,actor_id,kind,step_id,message) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		t, runID, m.now(), actor, actorID, kind, stepID, clip(message, 4000))
	return err
}

// StartEngine runs plans on this Core. Every Core may run it: steps are
// claimed with a fenced lease, so each is acted on once.
func (m *Module) StartEngine(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(engineInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-m.engineWake:
			}
			tickCtx, cancel := context.WithTimeout(tenant.With(ctx, tenant.Platform), time.Minute)
			if err := m.Tick(tickCtx); err != nil && ctx.Err() == nil {
				slog.Warn("Recovery: a run pass failed", "error", err)
			}
			cancel()
		}
	}()
}

func (m *Module) wakeEngine() {
	select {
	case m.engineWake <- struct{}{}:
	default:
	}
}

// Tick moves the active runs of the platform tenant one pass on, at most
// runsPerTick of them, those changed longest ago first. Recovery is closed
// inside tenants.
func (m *Module) Tick(ctx context.Context) error {
	t := int64(tenant.Platform)
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM recovery_runs WHERE tenant_id=$1 AND state = ANY($2) ORDER BY updated_at LIMIT $3`, t, activeRunStates, runsPerTick)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		if err := m.advance(ctx, t, id); err != nil && first == nil {
			first = err
		}
		// The next pass takes the runs it has not reached first.
		_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET updated_at=clock_timestamp() WHERE tenant_id=$1 AND id::text=$2`, t, id)
	}
	return first
}

// advance moves one run on: settles its Approval, recovers steps whose
// claim lapsed, reads the work of running steps, starts what is ready and
// records where the run stands.
func (m *Module) advance(ctx context.Context, t int64, id string) error {
	run, err := scanRunRow(m.DB.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, id))
	if err != nil {
		return err
	}
	if run.State == runApproval {
		return m.settleRunApproval(ctx, t, run)
	}
	// The run keeps the version it was started with; a copy that no longer
	// matches its hash is not run.
	if definitionHash(run.def) != run.Hash {
		return m.finishRun(ctx, t, run, []string{run.State}, runFailed, "The run's copy of the plan no longer matches the published version it started with, so it was stopped")
	}
	byID, list, err := loadSteps(ctx, m.DB, t, id)
	if err != nil {
		return err
	}
	steps := map[string]Step{}
	for _, p := range run.def.steps() {
		steps[p.Step.ID] = p.Step
	}
	now := m.now()
	// Claims that lapsed while starting: the step may or may not have had
	// its effect, so only one known to be safe starts again.
	for _, r := range list {
		if r.State == stStarting && r.LeaseUntil != nil && r.LeaseUntil.Before(now) {
			m.recoverStarting(ctx, t, run, r)
		}
	}
	polls := 0
	for _, r := range list {
		if polls >= pollsPerRun {
			break
		}
		if r.State == stRunning || r.State == stWaiting {
			polls++
			m.poll(ctx, t, run, steps[r.StepID], r)
		}
	}
	if run.State == runRunning || run.State == runRollback {
		// Read again: polls and recovery changed states.
		if byID, _, err = loadSteps(ctx, m.DB, t, id); err != nil {
			return err
		}
		rollback := run.State == runRollback
		starts, skips := schedule(run.def, byID, run.Values, rollback, now)
		for _, sk := range skips {
			if tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='skipped',message=$4,finished_at=$5 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND state='pending'`,
				t, id, sk.Step, sk.Reason, now); err == nil && tag.RowsAffected() == 1 {
				_ = m.event(ctx, m.DB, t, id, systemActor, "", "step.skipped", sk.Step, steps[sk.Step].Title+": skipped. "+sk.Reason)
			}
		}
		for i, sid := range starts {
			if i >= startsPerRun {
				break
			}
			m.begin(ctx, t, run, steps[sid], stageOwner(run.def, sid))
		}
	}
	return m.settleRun(ctx, t, id)
}

// settleRun records where a run stands once a pass is done.
func (m *Module) settleRun(ctx context.Context, t int64, id string) error {
	run, err := scanRunRow(m.DB.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, id))
	if err != nil {
		return err
	}
	byID, _, err := loadSteps(ctx, m.DB, t, id)
	if err != nil {
		return err
	}
	now := m.now()
	// The rollback is under way once any of its steps left pending.
	rollback := false
	for _, r := range byID {
		if r.Rollback && r.State != stPending {
			rollback = true
		}
	}
	if run.State == runRollback {
		rollback = true
	}
	if run.State != runRunning && run.State != runRollback && run.State != runAttention {
		return nil
	}
	mode, done := runRunning, runSucceeded
	if rollback {
		mode, done = runRollback, runRolledBack
	}
	switch outcome(run.def, byID, rollback, now) {
	case "done":
		msg := "Every step finished"
		if rollback {
			msg = "Every rollback step finished"
		}
		return m.finishRun(ctx, t, run, []string{mode, runAttention}, done, msg)
	case "blocked":
		if run.State != runAttention {
			return m.setRunState(ctx, t, run, run.State, runAttention, "The run needs someone: a step failed or needs a decision")
		}
	default:
		if run.State == runAttention {
			return m.setRunState(ctx, t, run, runAttention, mode, "The run continues")
		}
	}
	return nil
}

func (m *Module) setRunState(ctx context.Context, t int64, run runRow, from, to, message string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET state=$4,version=version+1,updated_at=$5 WHERE tenant_id=$1 AND id::text=$2 AND state=$3`, t, run.ID, from, to, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "run."+to, "", message)
	if to == runAttention {
		m.notify(ctx, t, Notice{Type: "recovery.run.attention", Title: "A recovery run needs someone", Body: message, RunID: run.ID})
	}
	m.publishRun(ctx)
	return nil
}

// finishRun ends a run in a final state.
func (m *Module) finishRun(ctx context.Context, t int64, run runRow, from []string, to, message string) error {
	now := m.now()
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET state=$4,finished_at=$5,outcome=$6,version=version+1,updated_at=$5 WHERE tenant_id=$1 AND id::text=$2 AND state=ANY($3)`,
		t, run.ID, from, to, now, message)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "run."+to, "", message)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: run.StartedBy, ActorID: run.StartedByID, Action: "recovery.run.finish", Resource: "recovery-run:" + run.ID,
		Outcome: to, Category: "execution"})
	m.notify(ctx, t, Notice{Type: "recovery.run.finished", Title: "A recovery run ended: " + strings.ReplaceAll(to, "_", " "), Body: message, RunID: run.ID})
	m.publishRun(ctx)
	return nil
}

// settleRunApproval starts a run once its Approval is approved, and ends
// it when it is rejected or expires.
func (m *Module) settleRunApproval(ctx context.Context, t int64, run runRow) error {
	if run.ApprovalID == "" || m.ApprovalState == nil {
		return nil
	}
	state, responder, err := m.ApprovalState(ctx, run.ApprovalID)
	if err != nil || state == "waiting" || state == "" {
		return err
	}
	if state != "approved" {
		return m.finishRun(ctx, t, run, []string{runApproval}, runRejected, "The Approval to start the run was "+state)
	}
	now := m.now()
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET state='running',started_at=$3,version=version+1,updated_at=$3 WHERE tenant_id=$1 AND id::text=$2 AND state='approval'`, t, run.ID, now)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_ = m.event(ctx, m.DB, t, run.ID, responder, "", "run.approved", "", "Approved by "+responder+"; the run started")
	m.notify(ctx, t, Notice{Type: "recovery.run.started", Title: "A recovery run started", Body: "Its Approval was approved", RunID: run.ID})
	m.publishRun(ctx)
	return nil
}

func stageOwner(d Definition, stepID string) string {
	for _, st := range d.Stages {
		for _, s := range st.Steps {
			if s.ID == stepID {
				if s.Owner != "" {
					return s.Owner
				}
				return st.Owner
			}
		}
	}
	return ""
}

// runner is the person who runs the plan, as they are now: never with
// more than the role they started the run with, and not at all once they
// lost the right to run plans or their account.
func (m *Module) runner(ctx context.Context, run runRow) (platform.User, bool) {
	u := platform.User{ID: run.StartedByID, Username: run.StartedBy, Role: run.StartedRole}
	if m.UserNow != nil {
		now, ok := m.UserNow(ctx, run.StartedByID)
		if !ok {
			return u, false
		}
		u.Role = lowerRole(run.StartedRole, now.Role)
	}
	if u.Role != "admin" && (m.HasRight == nil || !m.HasRight(ctx, u.ID, RightRun)) {
		return u, false
	}
	return u, true
}

// roleRank orders roles; an unknown role ranks lowest.
var roleRank = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

func lowerRole(a, b string) string {
	if roleRank[a] <= roleRank[b] {
		return a
	}
	return b
}

// mayStill checks, as the runner now, that they may see the run's plan and
// use what the step refers to.
func (m *Module) mayStill(ctx context.Context, t int64, run runRow, u platform.User, s Step) error {
	f, _, err := m.loadFacts(ctx, t)
	if err != nil {
		return err
	}
	see := Seer{Admin: u.Role == "admin", Service: func(ServiceFacts) bool { return u.Role == "admin" }, Protector: func(string, string) bool { return u.Role == "admin" }}
	if m.Viewer != nil {
		see = m.Viewer(ctx, u)
	}
	rs := m.resolverFor(ctx, u, see, f)
	if !rs.visibleRefs(refsFrom(run.Refs)) {
		return errors.New("hidden")
	}
	return rs.mayUseStep(s)
}

// work is what an executor needs for one step.
func (m *Module) work(ctx context.Context, t int64, run runRow, s Step, u platform.User, attempt int) Work {
	w := Work{RunID: run.ID, StepID: s.ID, Step: fill(s, run.Values), User: u, Attempt: attempt, Server: s.Target, PlanName: run.PlanName}
	if w.Server == "" && s.Service != "" {
		if f, _, err := m.loadFacts(ctx, t); err == nil {
			for _, sf := range f.Services {
				if sf.Key == s.Service {
					w.Server = sf.ServerID
				}
			}
		}
	}
	if s.Type == StepApproval {
		if st, err := m.settings(ctx, m.DB, t); err == nil {
			w.Groups = st.ApprovalGroups
		}
	}
	return w
}

// fill puts the run's values into a step's arguments and text.
func fill(s Step, values map[string]string) Step {
	sub := func(v string) string {
		return varUse.ReplaceAllStringFunc(v, func(m string) string {
			name := strings.ToLower(varUse.FindStringSubmatch(m)[1])
			return values[name]
		})
	}
	if len(s.Arguments) > 0 {
		args := make(map[string]string, len(s.Arguments))
		for k, v := range s.Arguments {
			args[k] = sub(v)
		}
		s.Arguments = args
	}
	s.Instructions = sub(s.Instructions)
	return s
}

// claim takes a pending step for this Core: it raises the fence, so any
// later write about an older claim changes nothing.
func (m *Module) claim(ctx context.Context, t int64, runID, stepID string, states []string) (int64, int, bool) {
	now := m.now()
	var fence int64
	var attempt int
	err := m.DB.QueryRow(ctx, `UPDATE recovery_run_steps s SET state='starting',lease_owner=$4,lease_until=$5,fence=fence+1,attempt=attempt+1,started_at=$6,finished_at=NULL,deadline=NULL,ref_kind='',ref='',link=''
 WHERE s.tenant_id=$1 AND s.run_id::text=$2 AND s.step_id=$3 AND s.state='pending' AND (s.not_before IS NULL OR s.not_before<=$6)
 AND EXISTS(SELECT 1 FROM recovery_runs r WHERE r.tenant_id=s.tenant_id AND r.id=s.run_id AND r.state=ANY($7)) RETURNING fence,attempt`,
		t, runID, stepID, m.Replica, now.Add(leaseFor), now, states).Scan(&fence, &attempt)
	if err != nil {
		return 0, 0, false
	}
	return fence, attempt, true
}

// begin starts one step the schedule found ready.
func (m *Module) begin(ctx context.Context, t int64, run runRow, s Step, owner string) {
	states := []string{runRunning}
	if run.State == runRollback {
		states = []string{runRollback}
	}
	fence, attempt, ok := m.claim(ctx, t, run.ID, s.ID, states)
	if !ok {
		return
	}
	_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.started", s.ID, fmt.Sprintf("%s: started (attempt %d)", s.Title, attempt))
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: run.StartedBy, ActorID: run.StartedByID, Action: "recovery.run.step.start", Resource: "recovery-run:" + run.ID,
		Outcome: "started", Category: "execution", Details: map[string]any{"step": s.ID, "type": s.Type, "attempt": attempt}})
	// Rights are checked again now, as the person who runs the plan.
	u, ok := m.runner(ctx, run)
	if !ok {
		m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "The person who started the run can no longer run recovery plans, so the step did not start"}, false)
		return
	}
	if err := m.mayStill(ctx, t, run, u, s); err != nil {
		m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "The person who started the run may no longer use what this step refers to, so it did not start"}, false)
		return
	}
	w := m.work(ctx, t, run, s, u, attempt)
	now := m.now()
	switch s.Type {
	case StepWait:
		until := now.Add(time.Duration(s.Minutes) * time.Minute)
		m.toWaiting(ctx, t, run, s, fence, "timer", &until, fmt.Sprintf("Waiting %d minutes", s.Minutes))
		return
	case StepManual:
		var deadline *time.Time
		if s.TimeoutMinutes > 0 {
			d := now.Add(time.Duration(s.TimeoutMinutes) * time.Minute)
			deadline = &d
		}
		who := owner
		if who == "" {
			who = "someone who runs the plan"
		}
		m.toWaiting(ctx, t, run, s, fence, "person", deadline, "Waiting for "+who)
		m.notify(ctx, t, Notice{Type: "recovery.step.waiting", Title: "A recovery step waits for you", Body: "Open the run to complete it", RunID: run.ID, Owner: owner})
		return
	}
	ex := m.Executors[s.Type]
	if ex == nil {
		m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "This edition cannot run " + s.Type + " steps"}, false)
		return
	}
	out, err := ex.Start(ctx, w)
	if err != nil {
		out = Outcome{State: stFailed, Message: err.Error()}
	}
	m.record(ctx, t, run, s, fence, attempt, out, true)
}

func (m *Module) toWaiting(ctx context.Context, t int64, run runRow, s Step, fence int64, kind string, until *time.Time, message string) {
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='waiting',ref_kind=$5,deadline=$6,message=$7,lease_until=NULL WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='starting'`,
		t, run.ID, s.ID, fence, kind, until, message)
	if err == nil && tag.RowsAffected() == 1 {
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.waiting", s.ID, s.Title+": "+message)
		m.publishRun(ctx)
	}
}

// record writes what a step's work answered, only for the claim it was
// started under (fence) and only while it is still that step's state.
func (m *Module) record(ctx context.Context, t int64, run runRow, s Step, fence int64, attempt int, out Outcome, started bool) {
	now := m.now()
	from := stStarting
	msg := clip(out.Message, 2000)
	ev, _ := json.Marshal(cleanEvidence(out.Evidence, now))
	switch out.State {
	case stRunning:
		var deadline *time.Time
		if s.TimeoutMinutes > 0 {
			d := now.Add(time.Duration(s.TimeoutMinutes) * time.Minute)
			deadline = &d
		}
		tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='running',ref_kind='work',ref=$5,link=$6,message=$7,deadline=$8,lease_until=NULL,evidence=evidence||$9::jsonb
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state=$10`, t, run.ID, s.ID, fence, out.Ref, safeLink(out.Link), msg, deadline, string(ev), from)
		if err == nil && tag.RowsAffected() == 1 {
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.running", s.ID, s.Title+": running. "+msg)
		} else if err == nil {
			// The claim lapsed while the work started: say so, so whoever
			// decides about the step knows it began.
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.late", s.ID, s.Title+": its work started after its claim lapsed ("+out.Ref+")")
		}
	default:
		m.finishStep(ctx, t, run, s, fence, from, attempt, out.State == stSucceeded, msg, out.Link, string(ev), false)
	}
	m.publishRun(ctx)
}

// finishStep ends a step that succeeded or failed; a failure whose cause
// is known is tried again while the step has retries left.
func (m *Module) finishStep(ctx context.Context, t int64, run runRow, s Step, fence int64, from string, attempt int, ok bool, msg, link, evidence string, timedOut bool) {
	now := m.now()
	state, kind := stSucceeded, "step.succeeded"
	if !ok {
		state, kind = stFailed, "step.failed"
	}
	if !ok && !timedOut && attempt <= s.Retries && retryable[s.Type] {
		next := now.Add(retryBackoff * time.Duration(attempt))
		tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='pending',not_before=$6,message=$7,lease_until=NULL,evidence=evidence||$8::jsonb,link=COALESCE(NULLIF($9,''),link)
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state=$5`, t, run.ID, s.ID, fence, from, next, "Failed: "+msg+"; trying again", evidence, safeLink(link))
		if err == nil && tag.RowsAffected() == 1 {
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.retry", s.ID, fmt.Sprintf("%s: failed (%s); trying again (%d of %d)", s.Title, msg, attempt, s.Retries))
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state=$6,finished_at=$7,message=$8,lease_until=NULL,evidence=evidence||$9::jsonb,link=COALESCE(NULLIF($10,''),link)
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state=$5`, t, run.ID, s.ID, fence, from, state, now, msg, evidence, safeLink(link))
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	text := s.Title + ": " + state
	if msg != "" {
		text += ". " + msg
	}
	_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", kind, s.ID, text)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: run.StartedBy, ActorID: run.StartedByID, Action: "recovery.run.step.finish", Resource: "recovery-run:" + run.ID,
		Outcome: state, Category: "execution", Details: map[string]any{"step": s.ID, "type": s.Type}})
	if !ok && !s.Optional {
		m.notify(ctx, t, Notice{Type: "recovery.run.attention", Title: "A recovery step failed", Body: "Open the run to retry, skip or cancel", RunID: run.ID})
	}
}

// poll reads the work of a running or waiting step.
func (m *Module) poll(ctx context.Context, t int64, run runRow, s Step, r *stepRow) {
	now := m.now()
	timedOut := r.Deadline != nil && r.Deadline.Before(now)
	switch {
	case r.State == stWaiting && r.RefKind == "timer":
		if timedOut {
			m.finishStep(ctx, t, run, s, r.Fence, stWaiting, r.Attempt, true, fmt.Sprintf("Waited %d minutes", s.Minutes), "", "[]", false)
		}
		return
	case r.State == stWaiting:
		if timedOut {
			m.finishStep(ctx, t, run, s, r.Fence, stWaiting, r.Attempt, false, fmt.Sprintf("Nobody completed it within %d minutes", s.TimeoutMinutes), "", "[]", true)
		}
		return
	}
	ex := m.Executors[s.Type]
	if ex == nil || r.Ref == "" {
		return
	}
	u, _ := m.runner(ctx, run)
	w := m.work(ctx, t, run, s, u, r.Attempt)
	if timedOut {
		ex.Cancel(ctx, w, r.Ref)
		m.finishStep(ctx, t, run, s, r.Fence, stRunning, r.Attempt, false, fmt.Sprintf("Timed out after %d minutes and was stopped; it may have partly run", s.TimeoutMinutes), r.Link, "[]", true)
		return
	}
	out, err := ex.Poll(ctx, w, r.Ref)
	if err != nil {
		return // read again next pass
	}
	ev, _ := json.Marshal(cleanEvidence(out.Evidence, now))
	switch out.State {
	case stRunning:
		if out.Ref != "" && out.Ref != r.Ref || out.Message != "" && clip(out.Message, 2000) != r.Message {
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_run_steps SET ref=COALESCE(NULLIF($5,''),ref),message=$6,link=COALESCE(NULLIF($7,''),link),evidence=evidence||$8::jsonb
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='running'`, t, run.ID, s.ID, r.Fence, out.Ref, clip(out.Message, 2000), safeLink(out.Link), string(ev))
			m.publishRun(ctx)
		}
	case stSucceeded, stFailed:
		m.finishStep(ctx, t, run, s, r.Fence, stRunning, r.Attempt, out.State == stSucceeded, clip(out.Message, 2000), out.Link, string(ev), false)
		m.publishRun(ctx)
	}
}

// recoverStarting handles a step whose claim lapsed while it started
// (its Core stopped): a step safe to repeat starts again; any other waits
// for a person, since its work may or may not have begun.
func (m *Module) recoverStarting(ctx context.Context, t int64, run runRow, r *stepRow) {
	title := r.StepID
	for _, p := range run.def.steps() {
		if p.Step.ID == r.StepID {
			title = p.Step.Title
		}
	}
	if safeToRepeat[r.Type] {
		tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='pending',fence=fence+1,lease_until=NULL,message='Started again after an interruption'
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='starting'`, t, run.ID, r.StepID, r.Fence)
		if err == nil && tag.RowsAffected() == 1 {
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.recovered", r.StepID, title+": interrupted while starting; it changes nothing outside the run, so it starts again")
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='decision',fence=fence+1,lease_until=NULL,
 message='Core stopped while this step was starting, so it may or may not have run. Check, then choose Mark Done, Run Again or Mark Failed'
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='starting'`, t, run.ID, r.StepID, r.Fence)
	if err == nil && tag.RowsAffected() == 1 {
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.decision", r.StepID, title+": interrupted while starting; it may have had an effect, so it waits for a decision instead of running again")
		m.notify(ctx, t, Notice{Type: "recovery.run.attention", Title: "A recovery step needs a decision", Body: "Open the run to decide what happened", RunID: run.ID})
	}
}

// cleanEvidence masks secrets in evidence and keeps at most 20 items.
func cleanEvidence(list []Evidence, now time.Time) []Evidence {
	out := []Evidence{}
	for i, e := range list {
		if i >= 20 {
			break
		}
		if e.At.IsZero() {
			e.At = now
		}
		e.Kind, e.Text, e.Link = clip(e.Kind, 40), clip(e.Text, 2000), safeLink(e.Link)
		out = append(out, e)
	}
	return out
}

// safeLink keeps only links into the app (#Page...), never to another
// site.
func safeLink(l string) string {
	if strings.HasPrefix(l, "#") && len(l) <= 500 {
		return l
	}
	return ""
}

// Notice is one notification about a run. It names no plan, step or
// service: whoever opens the run sees what they may see.
type Notice struct {
	Type, Title, Body, RunID string
	// Owner is the person a step waits for, by user name.
	Owner string
}

func (m *Module) notify(ctx context.Context, t int64, n Notice) {
	if m.Notify == nil {
		return
	}
	if s, err := m.settings(ctx, m.DB, t); err != nil || !s.NotifyRuns && n.Type != "recovery.notify" {
		return
	}
	n.Title, n.Body = clip(n.Title, 300), clip(n.Body, 2000)
	m.Notify(ctx, n)
}

func (m *Module) publishRun(ctx context.Context) {
	if m.Publish != nil {
		m.Publish(ctx, "/recovery/runs")
	}
}
