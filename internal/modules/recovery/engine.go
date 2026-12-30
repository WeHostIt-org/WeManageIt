package recovery

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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
//
// Start returns an error wrapped with NotStarted only when it is sure no
// work began; any other error may hide work that did begin, so the step
// waits for a person's decision. Cancel asks the work to stop, as the
// person who started it, and says whether it is known to have stopped.
type Executor interface {
	Start(ctx context.Context, w Work) (Outcome, error)
	Poll(ctx context.Context, w Work, ref string) (Outcome, error)
	Cancel(ctx context.Context, w Work, ref string) Stop
}

// Continuer is an executor whose work has a second outside effect after
// the first finished (a restore over the original after its safety
// backup). Poll answers continue when it is time; the engine then checks
// the run, the claim and the rights again, takes the step's unique key for
// that effect and calls Continue, exactly as for a new start.
type Continuer interface {
	Continue(ctx context.Context, w Work, ref string) (Outcome, error)
}

// Stop is what asking work to stop achieved.
type Stop struct {
	// Stopped is true when the work is known to have stopped or finished.
	Stopped bool
	// Message says what happened, such as why it could not be stopped.
	Message string
}

// errNotStarted marks a start error after which no work began.
type errNotStarted struct{ err error }

func (e errNotStarted) Error() string { return e.err.Error() }
func (e errNotStarted) Unwrap() error { return e.err }

// NotStarted wraps an error an executor returns before any work began.
func NotStarted(err error) error {
	if err == nil {
		return nil
	}
	return errNotStarted{err}
}

func isNotStarted(err error) bool {
	var e errNotStarted
	return errors.As(err, &e)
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
	// Snapshot is the backup a restore step restores, chosen once when the
	// run started and the same for every attempt (never one a safety
	// backup made); SnapshotLabel names it for people.
	Snapshot, SnapshotLabel string
	// Drill says the step runs in a drill: Server is then the drill
	// target's Server, and the work must stay on it and change nothing it
	// does not remove again.
	Drill bool
	// tenant and approval are the run's tenant and the Approval it started
	// with, for Recovery's own executors (cutover).
	tenant   int64
	approval string
	// fence is the step's claim the work runs under: Recovery's own
	// executors save state only while it holds (a revert takes it away).
	fence int64
	// DrillPolicyEnv says an administrator let restores on this drill
	// target run the backup policy's variables and check hooks.
	DrillPolicyEnv bool
}

// stContinue is what Poll answers when a Continuer's next effect is due.
const stContinue = "continue"

// StUnknown is what Poll answers when the work ended without an outcome:
// Core lost track of it (its Server dropped, its agent stopped reporting,
// or Core restarted under it), so it may have run partly, fully or not at
// all. It is never retried on its own: a person decides, except in a drill,
// whose work only ever touches its drill target and may run again.
const StUnknown = "unknown"

// workGiveUp bounds execution work started without a timeout of its own:
// a step whose work has not ended after this long is stopped and failed like a
// timeout, so nothing waits on lost work forever.
const workGiveUp = 24 * time.Hour

// executionWork are the step types whose work is an execution or agent
// task; Runbook runs and Approvals wait on people, who have no such bound.
var executionWork = map[string]bool{StepAction: true, StepProcedure: true, StepFlow: true, StepRestore: true, StepVerify: true}

// Outcome is where a step's work stands.
type Outcome struct {
	// State is running, succeeded, failed or StUnknown.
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
	// Picture is the ID of a picture kept with the run (runPicture).
	Picture string `json:"picture,omitempty"`
	// Image is a JPEG an executor hands over; the engine keeps it sealed
	// and sets Picture. Monitor is the uptime monitor that took it, and
	// Private says that only people who may change the monitor see it.
	Image   []byte `json:"-"`
	Monitor string `json:"-"`
	Private bool   `json:"-"`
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
	runSucceeded  = "succeeded"
	runSkipped    = "finished_skipped"
	runCancelled  = "cancelled"
	runRolledBack = "rolled_back"
	runFailed     = "failed"
	runRejected   = "rejected"
)

// Run modes: a run goes forward through the plan's stages, or back
// through its rollback stages once someone rolls it back. The mode is
// stored on the run, so pausing and resuming never changes it.
const (
	modeForward  = "forward"
	modeRollback = "rollback"
)

// Why a step was skipped: the engine (something it waits for did not
// succeed, undone when that changes), its condition (the plan says so) or
// a person on purpose.
const (
	skipEngine    = "engine"
	skipCondition = "condition"
	skipPerson    = "person"
)

// activeRunStates are the states of a run that is not over.
var activeRunStates = []string{runApproval, runRunning, runPaused, runAttention}

// activeStepStates are the states of a step whose work may be under way.
var activeStepStates = []string{stStarting, stRunning, stWaiting}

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
	SkipBy     string
	Snapshot   string
	SnapLabel  string
	LooseRef   string
	Evidence   []Evidence
	// Cutover is a cutover or maintenance step's saved records (cutover
	// column), as stored.
	Cutover []byte
	// RetriedBy is the person who last chose to run the step again;
	// PastRefs are the work of its earlier attempts, for a drill's cleanup.
	RetriedBy string
	PastRefs  []string
}

// plannedSkip is a pending step a pass skips, why, and whether the cause
// is the plan's condition or a step it waits for.
type plannedSkip struct{ Step, Reason, Kind string }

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
	// A step skipped because something it waits for did not succeed passes
	// that on: what waits for it is skipped too, never started.
	broken := map[string]bool{}
	for id, r := range rows {
		state[id] = r.State
		broken[id] = r.State == stSkipped && r.SkipBy == skipEngine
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
					if ds == stFailed || ds == stCancelled || broken[dep] {
						failed = true
					}
				}
				if !ready {
					continue
				}
				c, _ := parseWhen(s.When)
				reason, kind := "", skipCondition
				switch {
				case c.Kind == "" && failed:
					reason, kind = "A step it waits for did not succeed", skipEngine
				case c.Kind == "failed" && !failed:
					reason = "Nothing it waits for failed"
				case c.Kind == "test" && !c.holds(values):
					reason = "Its condition " + s.When + " does not hold"
				}
				planned[s.ID] = true
				if reason != "" {
					skips = append(skips, plannedSkip{s.ID, reason, kind})
					state[s.ID] = stSkipped
					broken[s.ID] = kind == skipEngine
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

// clean says every step of the mode succeeded or was skipped on purpose
// (by a person, or because the plan's condition said so). A step skipped
// because something it waits for failed, or an optional step that failed,
// keeps a finished run from counting as succeeded.
func clean(d Definition, rows map[string]*stepRow, rollback bool) bool {
	for _, st := range d.Stages {
		if st.Rollback != rollback {
			continue
		}
		for _, s := range st.Steps {
			r := rows[s.ID]
			if r == nil {
				return false
			}
			if r.State == stSucceeded || r.State == stSkipped && (r.SkipBy == skipPerson || r.SkipBy == skipCondition) {
				continue
			}
			return false
		}
	}
	return true
}

// runRow is a run as the engine reads it.
type runRow struct {
	ID          string
	PlanID      string
	PlanName    string
	PlanVersion int
	State       string
	Mode        string
	Raw         []byte
	Hash        string
	Values      map[string]string
	Refs        []string
	StartedBy   string
	StartedByID string
	StartedRole string
	ApprovalID  string
	// Kind is live or drill; a drill runs on DrillServer, the Server of its
	// drill target, started under ScheduleID when a schedule started it.
	Kind        string
	DrillTarget string
	DrillServer string
	ScheduleID  string
	StartedAt   *time.Time
	// DrillEnv is what a cloud or Docker drill target made for the drill
	// (the ephemeral server's Cloud ID, or the sandbox's name), and
	// DrillEnvState where it stands.
	DrillEnv      string
	DrillEnvState string
	// DrillReach is what the drill's network isolation check showed: ok,
	// off (not checked, as the target says), or empty before it ran.
	DrillReach string
	// DrillCost is what a cloud drill's server cost so far, in micros of
	// DrillCurrency.
	DrillCost     int64
	DrillCurrency string
	// DrillEnvKind and DrillEnvConn are what the drill made for itself
	// (cloud or docker) and on which Cloud connection, as it started.
	DrillEnvKind string
	DrillEnvConn string
	def          Definition
}

const runRowColumns = `id::text,plan_id::text,plan_name,plan_version,state,mode,definition,definition_hash,vals,refs,started_by,started_by_id,started_role,COALESCE(approval_id::text,''),
 kind,COALESCE(drill_target::text,''),drill_server,COALESCE(schedule_id::text,''),started_at,drill_env,drill_env_state,drill_reach,drill_cost,drill_currency,drill_env_kind,drill_env_conn`

func (r runRow) rollback() bool { return r.Mode == modeRollback }

func scanRunRow(row pgx.Row) (runRow, error) {
	var r runRow
	var vals []byte
	if err := row.Scan(&r.ID, &r.PlanID, &r.PlanName, &r.PlanVersion, &r.State, &r.Mode, &r.Raw, &r.Hash, &vals, &r.Refs, &r.StartedBy, &r.StartedByID, &r.StartedRole, &r.ApprovalID,
		&r.Kind, &r.DrillTarget, &r.DrillServer, &r.ScheduleID, &r.StartedAt, &r.DrillEnv, &r.DrillEnvState, &r.DrillReach, &r.DrillCost, &r.DrillCurrency, &r.DrillEnvKind, &r.DrillEnvConn); err != nil {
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

const stepColumns = `step_id,stage_index,step_index,type,rollback,state,attempt,not_before,lease_until,fence,ref_kind,ref,link,started_at,finished_at,deadline,message,done_by,
 skip_by,snapshot,snapshot_label,loose_ref,evidence,cutover,retried_by,past_refs`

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
			&r.Link, &r.StartedAt, &r.FinishedAt, &r.Deadline, &r.Message, &r.DoneBy, &r.SkipBy, &r.Snapshot, &r.SnapLabel, &r.LooseRef, &ev, &r.Cutover, &r.RetriedBy, &r.PastRefs); err != nil {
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
// The run counts its events (event_seq) in the same statement, and the
// event's keyed hash covers its number: one changed, removed or added
// outside Core no longer matches (verifyEvents).
func (m *Module) event(ctx context.Context, q platform.Execer, t int64, runID, actor, actorID, kind, stepID, message string) error {
	at := m.now().UTC().Truncate(time.Microsecond)
	message = clip(message, 4000)
	body := eventBody(t, runID, at, actor, actorID, kind, stepID, message)
	_, err := q.Exec(ctx, `WITH s AS (UPDATE recovery_runs SET event_seq=event_seq+1 WHERE tenant_id=$1 AND id::text=$2 RETURNING id,event_seq)
 INSERT INTO recovery_run_events(tenant_id,run_id,seq,at,actor,actor_id,kind,step_id,message,mac)
 SELECT $1,s.id,s.event_seq,$3,$4,$5,$6,$7,$8,encode(sha256($9::bytea||convert_to(s.event_seq::text||chr(10)||$10::text,'UTF8')),'hex') FROM s`,
		t, runID, at, actor, actorID, kind, stepID, message, m.eventKey(), body)
	return err
}

// eventKey keys the hash of run events: derived from Core's signing key,
// so only Core makes a hash that matches.
func (m *Module) eventKey() []byte { return eventKeyOf(m.signKeys()[0]) }

func eventKeyOf(sign []byte) []byte {
	h := hmac.New(sha256.New, sign)
	h.Write([]byte("wemanageit recovery run events v1"))
	return h.Sum(nil)
}

// eventKeys are the keys an event's hash may be under: two while the master
// key is being replaced.
func (m *Module) eventKeys() [][]byte {
	out := [][]byte{}
	for _, k := range m.signKeys() {
		out = append(out, eventKeyOf(k))
	}
	return out
}

func anyKey(keys [][]byte, mac string, of func(key []byte) string) bool {
	for _, k := range keys {
		if hmac.Equal([]byte(mac), []byte(of(k))) {
			return true
		}
	}
	return false
}

// eventBody is what an event's hash covers besides its number.
func eventBody(t int64, runID string, at time.Time, actor, actorID, kind, stepID, message string) string {
	raw, _ := json.Marshal([]any{t, runID, at.UnixMicro(), actor, actorID, kind, stepID, message})
	return string(raw)
}

func eventMAC(key []byte, seq int64, body string) string {
	sum := sha256.Sum256(append(append([]byte{}, key...), []byte(fmt.Sprintf("%d\n%s", seq, body))...))
	return hex.EncodeToString(sum[:])
}

// sealAction is the audit entry that copies a run's seal into the audit
// trail, which is a chain of its own and may be forwarded out of Core.
const sealAction = "recovery.run.seal"

// sealMAC keys a run's seal: the run, the number of its events and the hash
// of the last one, under the event key, so only Core makes a seal that
// matches.
func sealMAC(key []byte, t int64, runID string, n int64, last string) string {
	h := hmac.New(sha256.New, key)
	fmt.Fprintf(h, "wemanageit recovery run seal v1\n%d\n%s\n%d\n%s", t, runID, n, last)
	return hex.EncodeToString(h.Sum(nil))
}

// seal anchors the run's record, in the transaction that wrote its latest
// event (docs/RECOVERY.md#the-run-view): the run keeps the sealed count and
// its keyed seal, and the audit trail gets a copy. The copy on the run
// survives audit retention; the one in the audit trail shows a seal that
// was put back to an older one.
func (m *Module) seal(ctx context.Context, tx pgx.Tx, t int64, runID string) error {
	var n int64
	var mac string
	err := tx.QueryRow(ctx, `SELECT r.event_seq,COALESCE(e.mac,'') FROM recovery_runs r LEFT JOIN recovery_run_events e ON e.tenant_id=r.tenant_id AND e.run_id=r.id AND e.seq=r.event_seq
 WHERE r.tenant_id=$1 AND r.id::text=$2 FOR UPDATE OF r`, t, runID).Scan(&n, &mac)
	if err != nil {
		return err
	}
	s := sealMAC(m.eventKey(), t, runID, n, mac)
	if _, err := tx.Exec(ctx, `UPDATE recovery_runs SET sealed_seq=$3,seal_mac=$4 WHERE tenant_id=$1 AND id::text=$2`, t, runID, n, s); err != nil {
		return err
	}
	return m.sealAudit(ctx, tx, runID, n, mac, s)
}

func (m *Module) sealAudit(ctx context.Context, tx pgx.Tx, runID string, events int64, last, seal string) error {
	return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: systemActor, Action: sealAction, Resource: "recovery-run:" + runID, Outcome: "success",
		Category: "execution", Details: map[string]any{"events": events, "last": last, "seal": seal}})
}

// verifyEvents checks a run's record: every event numbered 1 to the run's
// count, each with the hash Core gave it, the run's keyed seal matching its
// sealed event, and the newest seal in the audit trail no newer than the
// run's. The three are read in one snapshot. It says what is wrong, or "".
func (m *Module) verifyEvents(ctx context.Context, t int64, runID string) string {
	const unread = "The run's record could not be read"
	tx, err := m.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return unread
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return m.verifyIn(ctx, tx, t, runID)
}

// verifyIn is verifyEvents in a transaction.
func (m *Module) verifyIn(ctx context.Context, tx pgx.Tx, t int64, runID string) string {
	const unread = "The run's record could not be read"
	var count, sealed int64
	var sealMac string
	if err := tx.QueryRow(ctx, `SELECT event_seq,sealed_seq,seal_mac FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, runID).Scan(&count, &sealed, &sealMac); err != nil {
		return unread
	}
	rows, err := tx.Query(ctx, `SELECT seq,at,actor,actor_id,kind,step_id,message,mac FROM recovery_run_events WHERE tenant_id=$1 AND run_id::text=$2 ORDER BY seq,id`, t, runID)
	if err != nil {
		return unread
	}
	keys := m.eventKeys()
	macs := []string{""}
	problem := ""
	for rows.Next() {
		var seq int64
		var at time.Time
		var actor, actorID, kind, step, message, mac string
		if err := rows.Scan(&seq, &at, &actor, &actorID, &kind, &step, &message, &mac); err != nil {
			rows.Close()
			return unread
		}
		want := int64(len(macs))
		switch {
		case problem != "":
		case seq < want:
			problem = fmt.Sprintf("The run's record has event %d twice: it was changed in the database", seq)
		case seq > want:
			problem = fmt.Sprintf("Event %d of the run's record is missing: it was removed in the database", want)
		case !anyKey(keys, mac, func(key []byte) string {
			return eventMAC(key, seq, eventBody(t, runID, at, actor, actorID, kind, step, message))
		}):
			problem = fmt.Sprintf("Event %d of the run's record was changed in the database", seq)
		}
		macs = append(macs, mac)
	}
	rows.Close()
	if rows.Err() != nil {
		return unread
	}
	if problem != "" {
		return problem
	}
	held := int64(len(macs) - 1)
	if held < count {
		return fmt.Sprintf("Event %d of the run's record is missing: it was removed in the database", held+1)
	}
	if held != count {
		return fmt.Sprintf("The run's record holds %d events where Core wrote %d: it was changed in the database", held, count)
	}
	// The run's own seal.
	if sealed > count {
		return fmt.Sprintf("The run's record ends at event %d, but it was sealed at event %d: events were removed in the database", count, sealed)
	}
	if sealed > 0 && !anyKey(keys, sealMac, func(key []byte) string { return sealMAC(key, t, runID, sealed, macs[sealed]) }) {
		return "The run's seal does not match its record: the run or its seal was changed in the database"
	}
	// The audit trail's copy of the newest seal, while retention keeps it.
	var raw []byte
	if tx.QueryRow(ctx, `SELECT details FROM audit WHERE action=$1 AND resource=$2 ORDER BY id DESC LIMIT 1`, sealAction, "recovery-run:"+runID).Scan(&raw) != nil {
		return ""
	}
	var a struct {
		Events int64  `json:"events"`
		Last   string `json:"last"`
	}
	if json.Unmarshal(raw, &a) != nil || a.Events == 0 {
		return ""
	}
	switch {
	case a.Events > count:
		return fmt.Sprintf("The run's record ends at event %d, but the audit trail sealed it at event %d: events were removed in the database", count, a.Events)
	case a.Events > sealed && sealed > 0:
		return "The run's seal is older than the one in the audit trail: it was put back in the database"
	case macs[a.Events] != a.Last:
		return fmt.Sprintf("Event %d of the run's record is not the one the audit trail sealed: it was changed in the database", a.Events)
	}
	return ""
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

// pass holds what one engine pass reads once: the coverage facts and, per
// run, the person who runs it as they are now.
type pass struct {
	facts    Facts
	factsErr error
	factsOK  bool
	runners  map[string]runnerNow
}

type runnerNow struct {
	u  platform.User
	ok bool
}

type passKey struct{}

func passOf(ctx context.Context) *pass {
	p, _ := ctx.Value(passKey{}).(*pass)
	return p
}

// facts reads the coverage facts, once per engine pass.
func (m *Module) facts(ctx context.Context, t int64) (Facts, error) {
	p := passOf(ctx)
	if p == nil {
		f, _, err := m.loadFacts(ctx, t)
		return f, err
	}
	if !p.factsOK {
		p.facts, _, p.factsErr = m.loadFacts(ctx, t)
		p.factsOK = true
	}
	return p.facts, p.factsErr
}

// Tick moves the active runs of the platform tenant one pass on, at most
// runsPerTick of them, those changed longest ago first. Recovery is closed
// inside tenants.
func (m *Module) Tick(ctx context.Context) error {
	t := int64(tenant.Platform)
	// Recovery is closed inside tenants, so the engine runs the platform's
	// runs only; an archived tenant's runs and drills would never advance
	// (stage 8), should the engine run tenants' runs.
	if platform.TenantArchived(ctx, m.DB, tenant.ID(t)) {
		return nil
	}
	ctx = context.WithValue(ctx, passKey{}, &pass{runners: map[string]runnerNow{}})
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
	// Finished drills are cleaned up, and due drill schedules start theirs.
	if err := m.cleanDrills(ctx, t); err != nil && first == nil {
		first = err
	}
	if err := m.dueDrills(ctx, t); err != nil && first == nil {
		first = err
	}
	return first
}

func stepsOf(d Definition) map[string]Step {
	out := map[string]Step{}
	for _, p := range d.steps() {
		out[p.Step.ID] = p.Step
	}
	return out
}

// advance moves one run on: settles its Approval, recovers steps whose
// claim lapsed, reads the work of running steps (and of earlier work that
// could not be stopped), starts what is ready and records where the run
// stands.
func (m *Module) advance(ctx context.Context, t int64, id string) error {
	run, err := scanRunRow(m.DB.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, id))
	if err != nil {
		return err
	}
	if run.State == runApproval {
		return m.settleRunApproval(ctx, t, run)
	}
	// The run keeps the version it was started with: its copy must match
	// its hash, and the hash must be the one Core signed when the version
	// was published.
	if problem := m.versionProblem(ctx, t, run); problem != "" {
		return m.finishRun(ctx, t, run, activeRunStates, runFailed, problem)
	}
	if run.Kind == kindDrill {
		// A cloud or Docker drill first makes what it runs on, and waits.
		done, problem := m.prepareDrill(ctx, t, &run)
		if problem != "" {
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_env_state=CASE WHEN drill_env='' AND drill_env_state='preparing' THEN 'failed' ELSE drill_env_state END WHERE tenant_id=$1 AND id::text=$2`, t, run.ID)
			return m.finishRun(ctx, t, run, activeRunStates, runFailed, "The drill stopped: "+problem)
		}
		if !done {
			return nil
		}
		if problem := m.drillProblem(ctx, t, run); problem != "" {
			return m.finishRun(ctx, t, run, activeRunStates, runFailed, "The drill stopped: "+problem)
		}
		// Before its first step, the drill shows its Server cannot reach
		// production.
		if problem := m.checkReach(ctx, t, &run); problem != "" {
			return m.finishRun(ctx, t, run, activeRunStates, runFailed, "The drill stopped: "+problem)
		}
	}
	_, list, err := loadSteps(ctx, m.DB, t, id)
	if err != nil {
		return err
	}
	steps := stepsOf(run.def)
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
		switch {
		case r.State == stRunning || r.State == stWaiting:
			polls++
			m.poll(ctx, t, run, steps[r.StepID], r)
		case r.LooseRef != "":
			polls++
			m.pollLoose(ctx, t, run, steps[r.StepID], r)
		}
	}
	if run.State == runRunning {
		// Read again: polls and recovery changed states.
		byID, _, err := loadSteps(ctx, m.DB, t, id)
		if err != nil {
			return err
		}
		starts, skips := schedule(run.def, byID, run.Values, run.rollback(), now)
		for _, sk := range skips {
			if tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='skipped',skip_by=$6,message=$4,finished_at=$5 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND state='pending'`,
				t, id, sk.Step, sk.Reason, now, sk.Kind); err == nil && tag.RowsAffected() == 1 {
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

// versionProblem says why a run may not go on with its copy of the plan:
// the copy no longer matches the hash it started with, or that hash is not
// the one Core signed for the published version.
func (m *Module) versionProblem(ctx context.Context, t int64, run runRow) string {
	if definitionHash(run.def) != run.Hash {
		return "The run's copy of the plan no longer matches the published version it started with, so it was stopped"
	}
	var hash, sig string
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT definition,definition_hash,signature FROM recovery_plan_versions WHERE tenant_id=$1 AND plan_id::text=$2 AND version=$3`,
		t, run.PlanID, run.PlanVersion).Scan(&raw, &hash, &sig); err != nil {
		return "The published version the run started with is missing, so it was stopped"
	}
	stored, err := decodeDefinition(raw)
	if err != nil || definitionHash(stored) != hash || hash != run.Hash || !m.verifyVersion(run.PlanID, run.PlanVersion, hash, sig) {
		return "The published version the run started with no longer carries Core's signature, so it was stopped"
	}
	return ""
}

// settleRun records where a run stands once a pass is done. A run
// succeeds only when every step succeeded or was skipped on purpose;
// otherwise it finishes with skipped steps.
func (m *Module) settleRun(ctx context.Context, t int64, id string) error {
	run, err := scanRunRow(m.DB.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, id))
	if err != nil {
		return err
	}
	if run.State != runRunning && run.State != runAttention {
		return nil
	}
	byID, _, err := loadSteps(ctx, m.DB, t, id)
	if err != nil {
		return err
	}
	rollback := run.rollback()
	switch outcome(run.def, byID, rollback, m.now()) {
	case "done":
		to, msg := runSucceeded, "Every step succeeded or was skipped on purpose"
		switch {
		case rollback:
			to, msg = runRolledBack, "Every rollback step finished"
		case !clean(run.def, byID, false):
			to, msg = runSkipped, "Finished with skipped steps: not every step succeeded, so the run does not count as succeeded"
		}
		return m.finishRun(ctx, t, run, []string{runRunning, runAttention}, to, msg)
	case "blocked":
		if run.State != runAttention {
			return m.setRunState(ctx, t, run, run.State, runAttention, "The run needs someone: a step failed or needs a decision")
		}
	default:
		if run.State == runAttention {
			return m.setRunState(ctx, t, run, runAttention, runRunning, "The run continues")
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

// stopped is a step whose work a run's end asked to stop.
type stopped struct {
	Step  string
	Type  string
	Ref   string
	State string
}

// stopActive ends, inside the run's transaction, every step of the run
// whose work may be under way (whatever its mode), and the steps of the
// run's mode that never started. Each gets a new fence, so a claim taken
// before cannot write about it. It returns the work to ask to stop once
// the transaction committed.
func stopActive(ctx context.Context, tx pgx.Tx, t int64, run runRow, now time.Time, note string) ([]stopped, error) {
	rows, err := tx.Query(ctx, `UPDATE recovery_run_steps s SET state='cancelled',fence=s.fence+1,lease_until=NULL,finished_at=$3,
 message=CASE WHEN o.type IN ('cutover','maintenance') AND o.cutover ? 'appliedAt' AND NOT o.cutover ? 'revertedAt' THEN 'The run ended. Its records stay switched: Revert puts the saved values back'
  WHEN o.state='starting' THEN 'Was starting when the run ended: it may have started; asked to stop'
  WHEN o.state='running' THEN 'Asked to stop when the run ended; it may have partly run'
  WHEN o.state='waiting' THEN 'Was waiting; stopped when the run ended' ELSE $4 END
 FROM recovery_run_steps o WHERE o.tenant_id=s.tenant_id AND o.run_id=s.run_id AND o.step_id=s.step_id
 AND s.tenant_id=$1 AND s.run_id::text=$2 AND (o.state=ANY($5) OR o.state IN ('pending','decision') AND o.rollback=$6)
 RETURNING s.step_id,s.type,o.ref,o.state`,
		t, run.ID, now, note, activeStepStates, run.rollback())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []stopped{}
	for rows.Next() {
		var s stopped
		if err := rows.Scan(&s.Step, &s.Type, &s.Ref, &s.State); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// stopWork asks the work of stopped steps to stop, as the person who
// started it, and records honestly what it achieved: work that could not
// be stopped stays known to the run until it ends.
func (m *Module) stopWork(ctx context.Context, t int64, run runRow, list []stopped) map[string]Stop {
	out := map[string]Stop{}
	steps := stepsOf(run.def)
	for _, s := range list {
		if s.Ref == "" {
			continue
		}
		stop := m.cancelWork(ctx, t, run, steps[s.Step], s.Ref)
		out[s.Step] = stop
		msg := steps[s.Step].Title + ": asked to stop, and it stopped"
		if !stop.Stopped {
			msg = steps[s.Step].Title + ": asked to stop, but it could not be stopped: " + stop.Message + ". It may still be running"
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_run_steps SET loose_ref=$4,message=$5 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3`,
				t, run.ID, s.Step, s.Ref, clip("Could not be stopped: "+stop.Message+"; it may still be running", 2000))
		}
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.stop", s.Step, msg)
	}
	return out
}

// cancelWork asks one step's work to stop, as the person who started the
// run (with the delegation it started under).
func (m *Module) cancelWork(ctx context.Context, t int64, run runRow, s Step, ref string) Stop {
	ex := m.executorFor(run, s.Type)
	if ex == nil || ref == "" {
		return Stop{Stopped: true}
	}
	u, _ := m.runner(ctx, run)
	return ex.Cancel(ctx, m.work(ctx, t, run, s, u, 0), ref)
}

// finishRun ends a run in a final state and stops whatever of it still
// runs.
func (m *Module) finishRun(ctx context.Context, t int64, run runRow, from []string, to, message string) error {
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// A drill is cleaned up once it ends, whatever its end.
	tag, err := tx.Exec(ctx, `UPDATE recovery_runs SET state=$4,finished_at=$5,outcome=$6,version=version+1,updated_at=$5,
 cleanup=CASE WHEN kind='drill' THEN 'pending' ELSE cleanup END WHERE tenant_id=$1 AND id::text=$2 AND state=ANY($3)`,
		t, run.ID, from, to, now, message)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	stops, err := stopActive(ctx, tx, t, run, now, "Not started: the run ended")
	if err != nil {
		return err
	}
	if err := m.event(ctx, tx, t, run.ID, systemActor, "", "run."+to, "", message); err != nil {
		return err
	}
	if err := m.seal(ctx, tx, t, run.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	m.stopWork(ctx, t, run, stops)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: run.StartedBy, ActorID: run.StartedByID, Action: "recovery.run.finish", Resource: "recovery-run:" + run.ID,
		Outcome: to, Category: "execution"})
	m.notify(ctx, t, Notice{Type: "recovery.run.finished", Title: "A recovery run ended: " + runStateWords(to), Body: message, RunID: run.ID})
	if run.Kind == kindDrill {
		m.drillFinished(ctx, t, run.ID, to)
		m.wakeEngine()
	}
	m.publishRun(ctx)
	return nil
}

func runStateWords(state string) string {
	if state == runSkipped {
		return "finished with skipped steps"
	}
	return strings.ReplaceAll(state, "_", " ")
}

// settleRunApproval starts a run once its Approval is approved, and ends
// it when the Approval is rejected, cancelled, expired, missing or in any
// state Recovery does not know. A run that waits without an Approval (Core
// stopped before asking) asks again.
func (m *Module) settleRunApproval(ctx context.Context, t int64, run runRow) error {
	if run.ApprovalID == "" {
		return m.repairRunApproval(ctx, t, run)
	}
	if m.ApprovalState == nil {
		return nil
	}
	state, responder, err := m.ApprovalState(ctx, run.ApprovalID)
	if err != nil {
		return err
	}
	switch state {
	case "waiting":
		return nil
	case "approved":
	default:
		if state == "" {
			state = "missing"
		}
		return m.finishRun(ctx, t, run, []string{runApproval}, runRejected, "The Approval to start the run was "+state+", so the run did not start")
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

// repairRunApproval asks again for the Approval of a run that waits
// without one; where Approvals are not served it ends the run.
func (m *Module) repairRunApproval(ctx context.Context, t int64, run runRow) error {
	if m.OpenRunApproval == nil {
		return m.finishRun(ctx, t, run, []string{runApproval}, runRejected, "The run waits for an Approval, but Approvals are not available, so it did not start")
	}
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		return err
	}
	id, err := m.OpenRunApproval(ctx, RunApprovalRequest{RunID: run.ID, Groups: s.ApprovalGroups,
		StartedBy: platform.User{ID: run.StartedByID, Username: run.StartedBy, Role: run.StartedRole}})
	if err != nil {
		return err
	}
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET approval_id=$3,version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND state='approval' AND approval_id IS NULL`, t, run.ID, id)
	if err == nil && tag.RowsAffected() == 1 {
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "run.approval", "", "The run waited without an Approval; it was asked for again")
		m.publishRun(ctx)
	}
	return err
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
// lost the right to run plans or their account. One engine pass reads it
// once per run.
func (m *Module) runner(ctx context.Context, run runRow) (platform.User, bool) {
	p := passOf(ctx)
	if p != nil {
		if r, ok := p.runners[run.ID]; ok {
			return r.u, r.ok
		}
	}
	u, ok := m.runnerNow(ctx, run)
	if p != nil {
		p.runners[run.ID] = runnerNow{u, ok}
	}
	return u, ok
}

func (m *Module) runnerNow(ctx context.Context, run runRow) (platform.User, bool) {
	u := platform.User{ID: run.StartedByID, Username: run.StartedBy, Role: run.StartedRole}
	if m.UserNow != nil {
		now, ok := m.UserNow(ctx, run.StartedByID)
		if !ok {
			return u, false
		}
		u.Role = lowerRole(run.StartedRole, now.Role)
	}
	right := RightRun
	if run.Kind == kindDrill {
		right = RightDrill
	}
	if u.Role != "admin" && (m.HasRight == nil || !m.HasRight(ctx, u.ID, right)) {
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
	f, err := m.facts(ctx, t)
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
	w := Work{RunID: run.ID, StepID: s.ID, Step: fill(s, run.Values), User: u, Attempt: attempt, Server: s.Target, PlanName: run.PlanName, tenant: t, approval: run.ApprovalID}
	if run.Kind == kindDrill {
		// A drill acts on its isolated target only, never on the Servers the
		// plan names.
		w.Drill, w.Server = true, run.DrillServer
		if tg, err := m.loadDrillTarget(ctx, m.DB, t, run.DrillTarget); err == nil && (tg.ServerID == run.DrillServer || tg.Kind == TargetCloud) {
			w.DrillPolicyEnv = tg.PolicyEnv
		}
	} else if w.Server == "" && s.Service != "" {
		if f, err := m.facts(ctx, t); err == nil {
			for _, sf := range f.Services {
				if sf.Key == s.Service {
					w.Server = sf.ServerID
				}
			}
		}
	}
	switch s.Type {
	case StepApproval:
		if st, err := m.settings(ctx, m.DB, t); err == nil {
			w.Groups = st.ApprovalGroups
		}
	}
	if s.RestoresBackup() {
		_ = m.DB.QueryRow(ctx, `SELECT snapshot,snapshot_label FROM recovery_run_steps WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3`, t, run.ID, s.ID).Scan(&w.Snapshot, &w.SnapshotLabel)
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
	if len(s.Records) > 0 {
		recs := slices.Clone(s.Records)
		for i := range recs {
			recs[i].To = sub(recs[i].To)
		}
		s.Records = recs
	}
	return s
}

// claim takes a pending step for this Core while the run goes on in the
// given mode: it raises the fence, so any later write about an older
// claim changes nothing.
func (m *Module) claim(ctx context.Context, t int64, runID, stepID, mode string) (int64, int, bool) {
	now := m.now()
	var fence int64
	var attempt int
	err := m.DB.QueryRow(ctx, `UPDATE recovery_run_steps s SET state='starting',lease_owner=$4,lease_until=$5,fence=fence+1,attempt=attempt+1,started_at=$6,finished_at=NULL,deadline=NULL,ref_kind='',ref='',link='',skip_by='',
 done_by='',past_refs=CASE WHEN s.ref<>'' AND NOT s.ref=ANY(s.past_refs) THEN array_append(s.past_refs,s.ref) ELSE s.past_refs END
 WHERE s.tenant_id=$1 AND s.run_id::text=$2 AND s.step_id=$3 AND s.state='pending' AND (s.not_before IS NULL OR s.not_before<=$6)
 AND EXISTS(SELECT 1 FROM recovery_runs r WHERE r.tenant_id=s.tenant_id AND r.id=s.run_id AND r.state='running' AND r.mode=$7) RETURNING fence,attempt`,
		t, runID, stepID, m.Replica, now.Add(leaseFor), now, mode).Scan(&fence, &attempt)
	if err != nil {
		return 0, 0, false
	}
	return fence, attempt, true
}

// begin starts one step the schedule found ready.
func (m *Module) begin(ctx context.Context, t int64, run runRow, s Step, owner string) {
	fence, attempt, ok := m.claim(ctx, t, run.ID, s.ID, run.Mode)
	if !ok {
		return
	}
	_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.started", s.ID, fmt.Sprintf("%s: started (attempt %d)", s.Title, attempt))
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: run.StartedBy, ActorID: run.StartedByID, Action: "recovery.run.step.start", Resource: "recovery-run:" + run.ID,
		Outcome: "started", Category: "execution", Details: map[string]any{"step": s.ID, "type": s.Type, "attempt": attempt}})
	// Rights are checked again now, as the person who runs the plan.
	u, ok := m.runner(ctx, run)
	if !ok {
		m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "The person who started the run can no longer run recovery plans, so the step did not start"}, stStarting)
		return
	}
	if err := m.mayStill(ctx, t, run, u, s); err != nil {
		m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "The person who started the run may no longer use what this step refers to, so it did not start"}, stStarting)
		return
	}
	w := m.work(ctx, t, run, s, u, attempt)
	w.fence = fence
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
		} else if executionWork[s.Type] {
			d := now.Add(workGiveUp)
			deadline = &d
		}
		who := owner
		if who == "" {
			who = "someone who runs the plan"
		}
		m.toWaiting(ctx, t, run, s, fence, "person", deadline, "Waiting for "+who)
		m.notify(ctx, t, Notice{Type: "recovery.step.waiting", Title: "A recovery step waits for you", Body: "Open the run to complete it", RunID: run.ID, Owner: owner})
		return
	case StepCheck:
		if w.Server == "" && s.Monitor == "" {
			m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "Nothing to check: the step names no Server, and no service with a Server"}, stStarting)
			return
		}
	case StepRestore, StepVerify:
		if s.RestoresBackup() && w.Snapshot == "" {
			m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "No backup was chosen for this step when the run started, so nothing was restored"}, stStarting)
			return
		}
	}
	if run.Kind == kindDrill {
		// A drill checks again, before each step, that its target is still
		// set apart and the step may be part of a drill; a notification is
		// never sent.
		if problem := m.drillStepProblem(ctx, t, run, s); problem != "" {
			m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: problem}, stStarting)
			_ = m.finishRun(ctx, t, run, activeRunStates, runFailed, "The drill stopped: "+problem)
			return
		}
		if s.Type == StepNotify {
			m.record(ctx, t, run, s, fence, attempt, Outcome{State: stSucceeded, Message: "Not sent: a drill sends no notifications. In a real run it goes to the notification routes"}, stStarting)
			return
		}
	}
	ex := m.executorFor(run, s.Type)
	if ex == nil {
		m.record(ctx, t, run, s, fence, attempt, Outcome{State: stFailed, Message: "This edition cannot run " + s.Type + " steps"}, stStarting)
		return
	}
	out, err := ex.Start(ctx, w)
	if err != nil {
		// Only an error known to come before any work ends the step; any
		// other may hide work that began, so a person decides.
		if !isNotStarted(err) && !safeToRepeat[s.Type] {
			m.toDecision(ctx, t, run, s, fence, stStarting, "Its start ended with an error that does not show whether work began ("+clip(err.Error(), 500)+"). Check, then choose Mark Done, Run Again or Mark Failed")
			return
		}
		out = Outcome{State: stFailed, Message: err.Error()}
	}
	m.record(ctx, t, run, s, fence, attempt, out, stStarting)
}

func (m *Module) toWaiting(ctx context.Context, t int64, run runRow, s Step, fence int64, kind string, until *time.Time, message string) {
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='waiting',ref_kind=$5,deadline=$6,message=$7,lease_until=NULL WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='starting'`,
		t, run.ID, s.ID, fence, kind, until, message)
	if err == nil && tag.RowsAffected() == 1 {
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.waiting", s.ID, s.Title+": "+message)
		m.publishRun(ctx)
	}
}

// toDecision hands a step to a person: whether its work began is not
// known.
func (m *Module) toDecision(ctx context.Context, t int64, run runRow, s Step, fence int64, from, message string) {
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='decision',fence=fence+1,lease_until=NULL,message=$6 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state=$5`,
		t, run.ID, s.ID, fence, from, clip(message, 2000))
	if err == nil && tag.RowsAffected() == 1 {
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.decision", s.ID, s.Title+": "+message)
		m.notify(ctx, t, Notice{Type: "recovery.run.attention", Title: "A recovery step needs a decision", Body: "Open the run to decide what happened", RunID: run.ID})
		m.publishRun(ctx)
	}
}

// record writes what a step's work answered, only for the claim it was
// started under (fence) and only while the step is still in state from.
// Work that started although its claim was lost (the run was cancelled or
// ended meanwhile) is asked to stop at once, and the run says so.
func (m *Module) record(ctx context.Context, t int64, run runRow, s Step, fence int64, attempt int, out Outcome, from string) {
	now := m.now()
	msg := clip(out.Message, 2000)
	ev, _ := json.Marshal(cleanEvidence(m.keepPictures(ctx, t, run.ID, out.Evidence), now))
	applied := false
	switch out.State {
	case stRunning:
		var deadline *time.Time
		if s.TimeoutMinutes > 0 {
			d := now.Add(time.Duration(s.TimeoutMinutes) * time.Minute)
			deadline = &d
		} else if executionWork[s.Type] {
			d := now.Add(workGiveUp)
			deadline = &d
		}
		tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state='running',ref_kind='work',ref=$5,link=COALESCE(NULLIF($6,''),link),message=$7,
 deadline=COALESCE(deadline,$8),lease_until=NULL,evidence=evidence||$9::jsonb
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state=$10`, t, run.ID, s.ID, fence, out.Ref, safeLink(out.Link), msg, deadline, string(ev), from)
		applied = err == nil && tag.RowsAffected() == 1
		if applied {
			_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.running", s.ID, s.Title+": running. "+msg)
		}
	default:
		applied = m.finishStep(ctx, t, run, s, fence, from, attempt, out.State == stSucceeded, msg, out.Link, string(ev), false)
	}
	if !applied && out.Ref != "" {
		m.late(ctx, t, run, s, out)
	}
	m.publishRun(ctx)
}

// late handles work that began after its step's claim was lost: it is
// asked to stop, and the step says it may have started.
func (m *Module) late(ctx context.Context, t int64, run runRow, s Step, out Outcome) {
	stop := Stop{Stopped: true}
	if out.State == stRunning {
		stop = m.cancelWork(ctx, t, run, s, out.Ref)
	}
	note := "May have started: its work began after the run was cancelled or ended"
	switch {
	case out.State != stRunning:
		note += ", and it already " + out.State
	case stop.Stopped:
		note += "; it was asked to stop and stopped"
	default:
		note += "; it could not be stopped (" + stop.Message + ") and may still be running"
	}
	loose := ""
	if out.State == stRunning && !stop.Stopped {
		loose = out.Ref
	}
	_, _ = m.DB.Exec(ctx, `UPDATE recovery_run_steps SET message=$4,loose_ref=COALESCE(NULLIF($5,''),loose_ref),link=COALESCE(NULLIF($6,''),link)
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND state IN ('cancelled','decision','failed')`, t, run.ID, s.ID, clip(note, 2000), loose, safeLink(out.Link))
	_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.late", s.ID, s.Title+": "+note)
}

// finishStep ends a step that succeeded or failed; a failure whose cause
// is known is tried again while the step has retries left. It reports
// whether the step was still under the claim.
func (m *Module) finishStep(ctx context.Context, t int64, run runRow, s Step, fence int64, from string, attempt int, ok bool, msg, link, evidence string, timedOut bool) bool {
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
			return true
		}
		return false
	}
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET state=$6,finished_at=$7,message=$8,lease_until=NULL,evidence=evidence||$9::jsonb,link=COALESCE(NULLIF($10,''),link)
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state=$5`, t, run.ID, s.ID, fence, from, state, now, msg, evidence, safeLink(link))
	if err != nil || tag.RowsAffected() == 0 {
		return false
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
	return true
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
	ex := m.executorFor(run, s.Type)
	if ex == nil || r.Ref == "" {
		return
	}
	u, _ := m.runner(ctx, run)
	w := m.work(ctx, t, run, s, u, r.Attempt)
	w.fence = r.Fence
	if timedOut {
		// A timeout really stops the work, with the delegation it started
		// under; work that cannot be stopped stays known to the run.
		stop := ex.Cancel(ctx, w, r.Ref)
		limit := fmt.Sprintf("%d minutes", s.TimeoutMinutes)
		if s.TimeoutMinutes == 0 {
			limit = fmt.Sprintf("%d hours, the longest work without a timeout may run", int(workGiveUp.Hours()))
		}
		msg := "Timed out after " + limit + " and was stopped; it may have partly run"
		switch {
		case s.Cutover():
			msg = "Timed out after " + limit + ". Its records stay switched: Revert puts the saved values back"
		case !stop.Stopped:
			msg = "Timed out after " + limit + " and could not be stopped (" + stop.Message + "); it may still be running"
		}
		if m.finishStep(ctx, t, run, s, r.Fence, stRunning, r.Attempt, false, clip(msg, 2000), r.Link, "[]", true) && !stop.Stopped {
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_run_steps SET loose_ref=$4 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3`, t, run.ID, s.ID, r.Ref)
		}
		return
	}
	out, err := ex.Poll(ctx, w, r.Ref)
	if err != nil {
		return // read again next pass
	}
	ev, _ := json.Marshal(cleanEvidence(m.keepPictures(ctx, t, run.ID, out.Evidence), now))
	switch out.State {
	case stRunning:
		if out.Ref != "" && out.Ref != r.Ref || out.Message != "" && clip(out.Message, 2000) != r.Message {
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_run_steps SET ref=COALESCE(NULLIF($5,''),ref),message=$6,link=COALESCE(NULLIF($7,''),link),evidence=evidence||$8::jsonb
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='running'`, t, run.ID, s.ID, r.Fence, out.Ref, clip(out.Message, 2000), safeLink(out.Link), string(ev))
			m.publishRun(ctx)
		}
	case stContinue:
		if out.Ref != "" && out.Ref != r.Ref {
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_run_steps SET ref=$5,message=$6,evidence=evidence||$7::jsonb WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='running'`,
				t, run.ID, s.ID, r.Fence, out.Ref, clip(out.Message, 2000), string(ev))
			r.Ref = out.Ref
		}
		m.continueStep(ctx, t, run, s, r)
	case stSucceeded, stFailed:
		m.finishStep(ctx, t, run, s, r.Fence, stRunning, r.Attempt, out.State == stSucceeded, clip(out.Message, 2000), out.Link, string(ev), false)
		m.publishRun(ctx)
	case StUnknown:
		msg := clip(out.Message, 1500)
		if run.Kind == kindDrill {
			// A drill's work runs on its drill target only, so running it
			// again changes nothing anyone relies on.
			m.finishStep(ctx, t, run, s, r.Fence, stRunning, r.Attempt, false, "Interrupted, its outcome unknown: "+msg, out.Link, string(ev), false)
			m.publishRun(ctx)
			return
		}
		if len(out.Evidence) > 0 {
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_run_steps SET evidence=evidence||$5::jsonb,link=COALESCE(NULLIF($6,''),link) WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND fence=$4 AND state='running'`,
				t, run.ID, s.ID, r.Fence, string(ev), safeLink(out.Link))
		}
		m.toDecision(ctx, t, run, s, r.Fence, stRunning, "Its work ended without an outcome ("+msg+"), so it may have run partly, fully or not at all. Check, then choose Mark Done, Run Again or Mark Failed")
	}
}

// continueStep starts a step's next outside effect (a restore over the
// original once its safety backup is done) exactly as a new start: the run
// must still go on in its mode, the claim is taken again with a new fence,
// the rights are checked again as the runner, and the effect's unique key
// is taken first, so it never starts twice without a person's decision.
func (m *Module) continueStep(ctx context.Context, t int64, run runRow, s Step, r *stepRow) {
	cont, ok := m.executorFor(run, s.Type).(Continuer)
	if !ok {
		m.finishStep(ctx, t, run, s, r.Fence, stRunning, r.Attempt, false, "This step has no next part to start", r.Link, "[]", false)
		return
	}
	var fence int64
	if err := m.DB.QueryRow(ctx, `UPDATE recovery_run_steps s SET fence=s.fence+1 WHERE s.tenant_id=$1 AND s.run_id::text=$2 AND s.step_id=$3 AND s.fence=$4 AND s.state='running'
 AND EXISTS(SELECT 1 FROM recovery_runs x WHERE x.tenant_id=s.tenant_id AND x.id=s.run_id AND x.state='running' AND x.mode=$5) RETURNING s.fence`,
		t, run.ID, s.ID, r.Fence, run.Mode).Scan(&fence); err != nil {
		return // paused, cancelled or taken: nothing starts now
	}
	u, ok := m.runner(ctx, run)
	if !ok {
		m.finishStep(ctx, t, run, s, fence, stRunning, r.Attempt, false, "The person who started the run can no longer run recovery plans, so the step's next part did not start", r.Link, "[]", true)
		return
	}
	if err := m.mayStill(ctx, t, run, u, s); err != nil {
		m.finishStep(ctx, t, run, s, fence, stRunning, r.Attempt, false, "The person who started the run may no longer use what this step refers to, so its next part did not start", r.Link, "[]", true)
		return
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO recovery_run_starts(tenant_id,run_id,step_id,attempt,phase,ref,at) VALUES($1,$2,$3,$4,'continue',$5,$6) ON CONFLICT DO NOTHING`,
		t, run.ID, s.ID, r.Attempt, r.Ref, m.now())
	if err != nil {
		return
	}
	if tag.RowsAffected() == 0 {
		m.toDecision(ctx, t, run, s, fence, stRunning, "Its next part may already have started once. Check, then choose Mark Done, Run Again or Mark Failed")
		return
	}
	out, err := cont.Continue(ctx, m.work(ctx, t, run, s, u, r.Attempt), r.Ref)
	if err != nil {
		if !isNotStarted(err) {
			m.toDecision(ctx, t, run, s, fence, stRunning, "Starting its next part ended with an error that does not show whether work began ("+clip(err.Error(), 500)+")")
			return
		}
		out = Outcome{State: stFailed, Message: err.Error()}
	}
	m.record(ctx, t, run, s, fence, r.Attempt, out, stRunning)
}

// pollLoose reads work a step started that could not be stopped, until it
// ends; until then no retry or rollback starts more work beside it.
func (m *Module) pollLoose(ctx context.Context, t int64, run runRow, s Step, r *stepRow) {
	ex := m.executorFor(run, s.Type)
	if ex == nil {
		return
	}
	u, _ := m.runner(ctx, run)
	out, err := ex.Poll(ctx, m.work(ctx, t, run, s, u, r.Attempt), r.LooseRef)
	if err != nil || out.State == stRunning || out.State == stContinue {
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_run_steps SET loose_ref='' WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND loose_ref=$4`, t, run.ID, s.ID, r.LooseRef)
	if err == nil && tag.RowsAffected() == 1 {
		_ = m.event(ctx, m.DB, t, run.ID, systemActor, "", "step.loose.ended", s.ID, s.Title+": the work that could not be stopped has ended ("+out.State+")")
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

// signVersion signs a published version's hash with Core's key, so a
// version changed in the database is refused.
func (m *Module) signVersion(planID string, version int, hash string) string {
	return signVersionWith(m.signKeys()[0], planID, version, hash)
}

func signVersionWith(key []byte, planID string, version int, hash string) string {
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "recovery-plan-version|%s|%d|%s", planID, version, hash)
	return hex.EncodeToString(mac.Sum(nil))
}

func (m *Module) verifyVersion(planID string, version int, hash, sig string) bool {
	return sig != "" && anyKey(m.signKeys(), sig, func(key []byte) string { return signVersionWith(key, planID, version, hash) })
}

// signKeys are the keys signatures may be made with, the one to sign with
// first.
func (m *Module) signKeys() [][]byte {
	if m.Vault != nil {
		return m.Vault.DeriveAccepted("recovery-plan-versions")
	}
	return [][]byte{[]byte("wemanageit-recovery-versions-unkeyed")}
}

// ApprovalOutcome is where an approval step stands for the state of its
// Approval: only approved succeeds, waiting goes on, and rejected,
// cancelled, expired, missing or any state Recovery does not know ends the
// step as failed; retrying it asks for a new Approval.
func ApprovalOutcome(state, responder string) Outcome {
	switch state {
	case "waiting":
		return Outcome{State: stRunning}
	case "approved":
		return Outcome{State: stSucceeded, Message: "Approved by " + responder}
	case "rejected":
		return Outcome{State: stFailed, Message: "Rejected by " + responder + "; retry the step to ask for a new Approval"}
	case "":
		state = "missing"
	}
	return Outcome{State: stFailed, Message: "The Approval is " + state + "; retry the step to ask for a new Approval"}
}

// Approval texts name no plan, step, service or reason: whoever lists
// Approvals may not see the plan. The approver opens the run, which shows
// them its details once Recovery checked they may see it.
const (
	RunApprovalTitle  = "Start a recovery run"
	StepApprovalTitle = "Approve a step of a recovery run"
)

// ApprovalDescription points the approver at the run.
func ApprovalDescription(runID string) string {
	return "Open the recovery run to review it before answering: #Recovery%20runs?run=" + runID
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
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		return
	}
	// A drill's notices are drill notices: their own types (never the live
	// run types people route to on-call), "Drill" in the title and text,
	// and the Send Drill Notifications setting.
	if n.RunID != "" && !strings.HasPrefix(n.Type, "recovery.drill.") {
		var kind string
		if m.DB.QueryRow(ctx, `SELECT kind FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, n.RunID).Scan(&kind) == nil && kind == kindDrill {
			n = drillNotice(n)
		}
	}
	if strings.HasPrefix(n.Type, "recovery.drill.") {
		if !s.NotifyDrills {
			return
		}
	} else if !s.NotifyRuns && n.Type != "recovery.notify" {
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

// drillNotice turns a run notice into the drill's own.
func drillNotice(n Notice) Notice {
	switch n.Type {
	case "recovery.step.waiting":
		n.Type = "recovery.drill.waiting"
	default:
		n.Type = "recovery.drill." + strings.TrimPrefix(n.Type, "recovery.run.")
	}
	n.Title = strings.NewReplacer("A recovery run", "A recovery drill", "A recovery step", "A drill step").Replace(n.Title)
	if !strings.Contains(strings.ToLower(n.Title), "drill") {
		n.Title = "Drill: " + n.Title
	}
	n.Body = "Drill: " + strings.NewReplacer("the run", "the drill").Replace(n.Body)
	return n
}
