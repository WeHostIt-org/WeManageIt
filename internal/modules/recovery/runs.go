package recovery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// RunApprovalRequest opens the Approval to start a run. It carries no
// plan name or reason: the Approval shows only RunApprovalTitle and
// ApprovalDescription, and the approver reads the run once Recovery
// checked they may see it.
type RunApprovalRequest struct {
	RunID     string
	Groups    []string
	StartedBy platform.User
}

// RunPreview is what starting a plan's published version involves, for
// the person about to start it.
type RunPreview struct {
	Version int    `json:"version"`
	Hash    string `json:"hash"`
	// Destructive lists the steps that overwrite or remove something.
	Destructive []DestructiveStep `json:"destructive"`
	// Confirm is what to type to start it: the plan's name when a step is
	// destructive, else empty.
	Confirm string `json:"confirm"`
	// NeedsApproval says the run waits for an Approval unless it is started
	// with break-glass; CanBreakGlass says the person may.
	NeedsApproval bool `json:"needsApproval"`
	CanBreakGlass bool `json:"canBreakGlass"`
	// Frozen says the Change Calendar freezes the run now.
	Frozen       bool   `json:"frozen"`
	FrozenReason string `json:"frozenReason"`
	// Problems are why it cannot start now; empty when it can.
	Problems []string `json:"problems"`
	// ActiveRun is the plan's run that is not over, when there is one.
	ActiveRun    string   `json:"activeRun"`
	Environments []string `json:"environments"`
	CanRun       bool     `json:"canRun"`
	// Restores names the backup each restore step will restore, chosen now
	// and kept for every attempt; starting must name the same ones.
	Restores []RestoreChoice `json:"restores"`
	// Cutovers are the records each cutover and maintenance step changes,
	// with the values they hold now and the time caches may keep them.
	Cutovers []CutoverPreview `json:"cutovers"`
}

// RestoreChoice is the backup a restore step restores.
type RestoreChoice struct {
	StepID   string `json:"stepId"`
	Title    string `json:"title"`
	Snapshot string `json:"snapshot"`
	Label    string `json:"label"`
	// Problem says why no backup can be chosen.
	Problem string `json:"problem,omitempty"`
}

// DestructiveStep is a step that replaces something.
type DestructiveStep struct {
	StepID   string `json:"stepId"`
	Title    string `json:"title"`
	Replaces string `json:"replaces"`
	Rollback bool   `json:"rollback"`
}

// StartInput starts a run of the plan's published version.
type StartInput struct {
	// Version and Hash are the published version the person reviewed; a
	// newer one answers 409.
	Version     int    `json:"version"`
	Hash        string `json:"hash"`
	Environment string `json:"environment"`
	// Reason says why: it is the first entry of the run's record.
	Reason string `json:"reason"`
	// Confirm is the plan's name, typed back, when a step is destructive.
	Confirm string `json:"confirm"`
	// BreakGlass starts the run during a Change Calendar freeze and
	// without its Approval.
	BreakGlass bool `json:"breakGlass"`
	// Snapshots are the backups the preview chose, by restore step; a
	// newer choice answers 409.
	Snapshots map[string]string `json:"snapshots"`
	// Cutovers are the keys of the cutovers the preview showed, by step;
	// records that changed since answer 409.
	Cutovers map[string]string `json:"cutovers"`
}

// RunSummary is a run in the list.
type RunSummary struct {
	ID          string     `json:"id"`
	PlanID      string     `json:"planId"`
	PlanName    string     `json:"planName"`
	PlanVersion int        `json:"planVersion"`
	State       string     `json:"state"`
	Mode        string     `json:"mode"`
	Environment string     `json:"environment"`
	Reason      string     `json:"reason"`
	BreakGlass  bool       `json:"breakGlass"`
	StartedBy   string     `json:"startedBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	Steps       int        `json:"steps"`
	// Kind is live (a real recovery) or drill (a rehearsal on a drill
	// target).
	Kind string `json:"kind"`
	Done int    `json:"done"`
}

// RunStep is one step of a run as the run view shows it.
type RunStep struct {
	StepID      string     `json:"stepId"`
	Title       string     `json:"title"`
	Type        string     `json:"type"`
	Stage       string     `json:"stage"`
	StageIndex  int        `json:"stageIndex"`
	Rollback    bool       `json:"rollback"`
	State       string     `json:"state"`
	Attempt     int        `json:"attempt"`
	Tries       int        `json:"tries"`
	Owner       string     `json:"owner"`
	Optional    bool       `json:"optional"`
	Destructive bool       `json:"destructive"`
	Replaces    string     `json:"replaces"`
	Message     string     `json:"message"`
	Link        string     `json:"link"`
	DoneBy      string     `json:"doneBy"`
	StartedAt   *time.Time `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	Deadline    *time.Time `json:"deadline"`
	NotBefore   *time.Time `json:"notBefore"`
	DependsOn   []string   `json:"dependsOn"`
	Evidence    []Evidence `json:"evidence"`
	// Instructions are the manual or approval step's text with the run's
	// values.
	Instructions string `json:"instructions"`
	// CanComplete says the person may complete this manual step.
	CanComplete bool `json:"canComplete"`
	// SkipBy says who skipped it: engine (something it waits for did not
	// succeed), condition or person.
	SkipBy string `json:"skipBy"`
	// Snapshot names the backup a restore step restores.
	Snapshot string `json:"snapshot"`
	// StillRunning says work the step started could not be stopped and may
	// still run.
	StillRunning bool `json:"stillRunning"`
	// Cutover is a cutover or maintenance step's saved records: each with
	// the value it held when the run started and the one it gets.
	Cutover *CutoverState `json:"cutover,omitempty"`
	// RetriedBy is who last chose to run the step again; it is not who did
	// it.
	RetriedBy string `json:"retriedBy"`
}

// RunEvent is one entry of a run's record.
type RunEvent struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	Kind    string    `json:"kind"`
	StepID  string    `json:"stepId"`
	Message string    `json:"message"`
}

// NextAction is the one thing to do next on a run.
type NextAction struct {
	// Kind is wait, resume, decide, retry, complete, approval, rollback or
	// none.
	Kind   string `json:"kind"`
	StepID string `json:"stepId"`
	Text   string `json:"text"`
}

// ServiceTime is how long a service took to come back in a run, against
// its RTO.
type ServiceTime struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	RTOMinutes int    `json:"rtoMinutes"`
	// Seconds from the start of the run until the last step naming the
	// service finished; nil while it has not.
	Seconds *int64 `json:"seconds"`
	// Within says it came back within its RTO; nil when either is unknown.
	Within *bool `json:"within"`
}

// Measured are a run's times against the objectives.
type Measured struct {
	ElapsedSeconds int64 `json:"elapsedSeconds"`
	// RTOMinutes is the tightest RTO of the services the plan names (0
	// when none has one).
	RTOMinutes int           `json:"rtoMinutes"`
	Services   []ServiceTime `json:"services"`
}

// Run is one run of a plan, as the live run view shows it.
type Run struct {
	RunSummary
	Outcome    string             `json:"outcome"`
	ApprovalID string             `json:"approvalId"`
	Version    int                `json:"version"`
	Steps      []RunStep          `json:"steps"`
	Events     []RunEvent         `json:"events"`
	Next       NextAction         `json:"next"`
	Measured   Measured           `json:"measured"`
	Refs       map[string]RefView `json:"refs"`
	// HasRollback says the plan has rollback stages.
	HasRollback bool `json:"hasRollback"`
	// CanAct says the person may pause, resume, cancel, skip, retry,
	// decide and roll back.
	CanAct bool `json:"canAct"`
	// Drills only: the drill target, where its cleanup stands (pending,
	// cleaned or leftovers), what was left, and the measured results.
	DrillTarget string `json:"drillTarget,omitempty"`
	// DrillCost is what a cloud drill's server cost (every started hour),
	// a decimal in DrillCurrency; empty for other runs (WMI-1485).
	DrillCost     string        `json:"drillCost,omitempty"`
	DrillCurrency string        `json:"drillCurrency,omitempty"`
	Cleanup       string        `json:"cleanup,omitempty"`
	Leftovers     []string      `json:"leftovers,omitempty"`
	Results       []DrillResult `json:"results,omitempty"`
	// RecordProblem says the run's record was changed outside Core (an
	// event changed, removed or added in the database); empty when it is
	// as Core wrote it.
	RecordProblem string `json:"recordProblem"`
}

// CancelReport says honestly what a cancel left behind.
type CancelReport struct {
	State string `json:"state"`
	// Done finished before the cancel; what changed outside WeManageIt is
	// not undone by cancelling.
	Done []StepNote `json:"done"`
	// Stopped were running: asked to stop, they may have partly run.
	Stopped []StepNote `json:"stopped"`
	// NotStarted never ran.
	NotStarted []StepNote `json:"notStarted"`
	// Rollback says the plan has rollback steps to run next.
	Rollback bool `json:"rollback"`
}

// StepNote names a step and what is known about it.
type StepNote struct {
	StepID string `json:"stepId"`
	Title  string `json:"title"`
	Note   string `json:"note"`
}

// StepChoice is a person's choice about one step.
type StepChoice struct {
	// Note or reason, recorded in the run's record.
	Note string `json:"note"`
	// Outcome completes a manual step: done or failed. Decision decides
	// about an interrupted step: done, failed or again.
	Outcome  string `json:"outcome"`
	Decision string `json:"decision"`
	// Confirm is the step's title, typed back, to run a destructive step
	// again.
	Confirm string `json:"confirm"`
}

// RunAction is a person's choice about a run.
type RunAction struct {
	Reason  string `json:"reason"`
	Confirm string `json:"confirm"`
}

const runNotFound = "Run not found"

// runnable are the step types this Core can run.
func (m *Module) runnable() map[string]bool {
	out := map[string]bool{StepManual: true, StepWait: true}
	for k, ex := range m.Executors {
		if ex != nil {
			out[k] = true
		}
	}
	if m.Cutover != nil {
		out[StepCutover], out[StepMaintenance] = true, true
	}
	return out
}

// mayBreakGlass reports whether the request's person may start a run
// during a freeze and without its Approval.
// Break-glass needs an administrator, or both the Change Calendar override
// and the Recovery approval right.
func (m *Module) mayBreakGlass(r *http.Request) bool {
	if isAdmin(r) {
		return true
	}
	id := platform.CurrentUser(r).ID
	return m.HasRight != nil && m.HasRight(r.Context(), id, RightBreakGlass) && m.HasRight(r.Context(), id, RightApprove)
}

// errTampered is a published version whose stored definition no longer
// matches the hash Core signed when it was published.
var errTampered = errors.New("tampered")

// published reads a plan's published version and its hash, checked
// against the hash Core signed when it was published. A version published
// before versions were signed is signed the first time it is read.
func (m *Module) published(ctx context.Context, t int64, p Plan) (Definition, string, error) {
	d, ok, err := m.definitionOf(ctx, t, p, strconv.Itoa(p.PublishedVersion))
	if err != nil {
		return d, "", err
	}
	if !ok {
		return d, "", errors.New("missing version")
	}
	hash := definitionHash(d)
	var stored, sig string
	if err := m.DB.QueryRow(ctx, `SELECT definition_hash,signature FROM recovery_plan_versions WHERE tenant_id=$1 AND plan_id::text=$2 AND version=$3`,
		t, p.ID, p.PublishedVersion).Scan(&stored, &sig); err != nil {
		return d, "", err
	}
	if stored == "" {
		if _, err := m.DB.Exec(ctx, `UPDATE recovery_plan_versions SET definition_hash=$4,signature=$5 WHERE tenant_id=$1 AND plan_id::text=$2 AND version=$3 AND definition_hash=''`,
			t, p.ID, p.PublishedVersion, hash, m.signVersion(p.ID, p.PublishedVersion, hash)); err != nil {
			return d, "", err
		}
		return d, hash, nil
	}
	if stored != hash || !m.verifyVersion(p.ID, p.PublishedVersion, stored, sig) {
		return d, "", errTampered
	}
	return d, hash, nil
}

// sealVersion is the hash and signature a version gets when published.
func (m *Module) sealVersion(planID string, version int, raw []byte) (string, string) {
	d, err := decodeDefinition(raw)
	if err != nil {
		return "", ""
	}
	hash := definitionHash(d)
	return hash, m.signVersion(planID, version, hash)
}

// restoreChoices chooses, as the person, the backup each restore step of
// the definition restores.
func (m *Module) restoreChoices(ctx context.Context, u platform.User, d Definition) []RestoreChoice {
	out := []RestoreChoice{}
	for _, p := range d.steps() {
		s := p.Step
		if !s.RestoresBackup() {
			continue
		}
		c := RestoreChoice{StepID: s.ID, Title: s.Title}
		switch {
		case m.Snapshot == nil:
			c.Problem = "Backups are not available in this edition"
		default:
			id, label, err := m.Snapshot(ctx, u, s.Backup)
			if err != nil || id == "" {
				c.Problem = "The backup policy has no snapshot to restore"
			} else {
				c.Snapshot, c.Label = id, label
			}
		}
		out = append(out, c)
	}
	return out
}

// targets are the Servers a definition acts on.
func targets(d Definition) []string {
	out := []string{}
	for _, p := range d.steps() {
		if p.Step.Target != "" && !slices.Contains(out, p.Step.Target) {
			out = append(out, p.Step.Target)
		}
	}
	return out
}

func destructiveSteps(d Definition) []DestructiveStep {
	out := []DestructiveStep{}
	for _, st := range d.Stages {
		for _, s := range st.Steps {
			if !s.IsDestructive() {
				continue
			}
			what := s.Replaces
			if what == "" && s.Type == StepCutover {
				what = "Production traffic: the DNS records or routes it names get new values. The run saves the old values, so one revert puts them back"
			}
			if what == "" && s.Type == StepMaintenance {
				what = "Production traffic: visitors see or stop seeing a maintenance page"
			}
			if what == "" && s.Type == StepRestore {
				what = "The data of the service on the target Server, overwritten with the backup; a safety backup is taken first"
			}
			if what == "" {
				what = "Not described in the plan"
			}
			out = append(out, DestructiveStep{StepID: s.ID, Title: s.Title, Replaces: what, Rollback: st.Rollback})
		}
	}
	return out
}

// startProblems lists why the person cannot start the definition now.
func (m *Module) startProblems(d Definition, env string, pc planContext) []string {
	out := []string{}
	if _, err := d.values(env); err != nil {
		return []string{"Environment " + env + " is not in the plan"}
	}
	if n := check(d, env, pc, false).Errors; n > 0 {
		out = append(out, fmt.Sprintf("The dry run finds %d errors in this environment", n))
	}
	if err := pc.rs.mayUseAll(d); err != nil {
		out = append(out, "You may not use everything this plan refers to: "+err.Error())
	}
	can := m.runnable()
	seen := map[string]bool{}
	for _, p := range d.steps() {
		if !can[p.Step.Type] && !seen[p.Step.Type] {
			seen[p.Step.Type] = true
			out = append(out, "This edition cannot run "+p.Step.Type+" steps")
		}
	}
	return out
}

func (m *Module) activeRun(ctx context.Context, t int64, planID string) string {
	var id string
	_ = m.DB.QueryRow(ctx, `SELECT id::text FROM recovery_runs WHERE tenant_id=$1 AND plan_id::text=$2 AND state=ANY($3) AND kind='live' ORDER BY created_at DESC LIMIT 1`, t, planID, activeRunStates).Scan(&id)
	return id
}

func (m *Module) runPreview(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun) {
		platform.Error(w, 403, "Recovery plans need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	ctx := r.Context()
	cut := false
	out := RunPreview{Destructive: []DestructiveStep{}, Problems: []string{}, Environments: []string{}, Restores: []RestoreChoice{}, Cutovers: []CutoverPreview{}, CanRun: m.may(r, RightRun), CanBreakGlass: m.mayBreakGlass(r)}
	switch {
	case p.Archived:
		out.Problems = append(out.Problems, "Restore the plan before running it")
	case p.PublishedVersion == 0:
		out.Problems = append(out.Problems, "Publish the plan before running it")
	}
	if p.PublishedVersion > 0 {
		d, hash, err := m.published(ctx, pc.t, p)
		if errors.Is(err, errTampered) {
			out.Problems = append(out.Problems, "The published version no longer matches what was published: it was changed in the database, so it cannot run")
			platform.JSON(w, 200, out)
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not load the plan")
			return
		}
		out.Restores = m.restoreChoices(ctx, pc.u, d)
		for _, c := range out.Restores {
			if c.Problem != "" {
				out.Problems = append(out.Problems, c.Title+": "+c.Problem)
			}
		}
		cut = hasCutover(d)
		// Where production traffic goes, and the providers' answers, are for
		// administrators: others, and AI, see only which steps switch it.
		_, ai := platform.AIPrincipalFrom(ctx)
		switch {
		case !cut:
		case !isAdmin(r) || ai:
			out.Cutovers = cutoverTitles(d)
		default:
			if values, err := d.values(r.URL.Query().Get("environment")); err == nil {
				out.Cutovers = m.cutoverChoices(ctx, pc.t, d, values, false)
			}
			for _, c := range out.Cutovers {
				if c.Problem != "" {
					out.Problems = append(out.Problems, c.Title+": "+c.Problem)
				}
			}
		}
		out.Problems = append(out.Problems, m.cutoverProblems(r, d)...)
		out.Version, out.Hash = p.PublishedVersion, hash
		out.Destructive = destructiveSteps(d)
		for i, ds := range out.Destructive {
			for _, c := range out.Restores {
				if c.StepID == ds.StepID && c.Label != "" {
					out.Destructive[i].Replaces += ". It restores the backup " + c.Label
				}
			}
		}
		if len(out.Destructive) > 0 {
			out.Confirm = p.Name
		}
		out.Environments = envNames(d)
		out.Problems = append(out.Problems, m.startProblems(d, r.URL.Query().Get("environment"), pc)...)
		if m.Freeze != nil {
			if frozen, why, err := m.Freeze(ctx, pc.u, targets(d)); err == nil {
				out.Frozen, out.FrozenReason = frozen, why
			}
		}
	}
	if s, err := m.settings(ctx, m.DB, pc.t); err == nil {
		// A run that switches traffic always waits for its Approval.
		out.NeedsApproval = (s.RunApproval || cut) && m.OpenRunApproval != nil
	}
	if !out.CanRun {
		out.Problems = append(out.Problems, "Starting runs needs the Recovery run right")
	}
	out.ActiveRun = m.activeRun(ctx, pc.t, p.ID)
	platform.JSON(w, 200, out)
}

func (m *Module) startRun(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightRun) {
		platform.Error(w, 403, "Starting recovery runs needs the Recovery run right")
		return
	}
	var in StartInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason, in.Environment = strings.TrimSpace(in.Reason), strings.TrimSpace(in.Environment)
	switch {
	case in.Reason == "" || len(in.Reason) > 1000:
		platform.Error(w, 400, "Say why you start the run, in up to 1000 characters")
		return
	case secretLike(in.Reason):
		platform.Error(w, 400, "The reason holds what looks like a secret")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	ctx := r.Context()
	switch {
	case p.Archived:
		platform.Error(w, 409, "Restore the plan before running it")
		return
	case p.PublishedVersion == 0:
		platform.Error(w, 409, "Publish the plan before running it")
		return
	}
	d, hash, err := m.published(ctx, pc.t, p)
	if errors.Is(err, errTampered) {
		platform.Error(w, 409, "The published version no longer matches what was published: it was changed in the database, so it cannot run")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	// The run uses exactly the version the person reviewed, and that
	// version is still the one published (an approved one where publishing
	// needs an Approval).
	if in.Version != p.PublishedVersion || in.Hash != hash {
		platform.Error(w, 409, "The published version changed since you opened it; review it and start again")
		return
	}
	if probs := m.startProblems(d, in.Environment, pc); len(probs) > 0 {
		platform.Error(w, 400, probs[0])
		return
	}
	if len(destructiveSteps(d)) > 0 && strings.TrimSpace(in.Confirm) != p.Name {
		platform.Error(w, 400, "Type the plan's name to confirm: it has steps that replace data")
		return
	}
	if in.BreakGlass && !m.mayBreakGlass(r) {
		platform.Error(w, 403, "Break-glass needs an administrator, or the Change Calendar override right with the Recovery approval right")
		return
	}
	// Each restore restores the backup the person saw, the same for every
	// attempt.
	snapshots := map[string]RestoreChoice{}
	for _, c := range m.restoreChoices(ctx, pc.u, d) {
		if c.Problem != "" {
			platform.Error(w, 400, c.Title+": "+c.Problem)
			return
		}
		if in.Snapshots[c.StepID] != c.Snapshot {
			platform.Error(w, 409, "A different backup would be restored than the one you reviewed; review the run again")
			return
		}
		snapshots[c.StepID] = c
	}
	// Each cutover changes exactly the records the person saw, from the
	// values they saw.
	cut := hasCutover(d)
	if probs := m.cutoverProblems(r, d); len(probs) > 0 {
		platform.Error(w, 403, probs[0])
		return
	}
	cutovers := map[string][]byte{}
	if cut {
		values, _ := d.values(in.Environment)
		for _, c := range m.cutoverChoices(ctx, pc.t, d, values, true) {
			if c.Problem != "" {
				platform.Error(w, 400, c.Title+": "+c.Problem)
				return
			}
			if in.Cutovers[c.StepID] != c.Key {
				platform.Error(w, 409, "The records a cutover changes are not what you reviewed; review the run again")
				return
			}
			cutovers[c.StepID], _ = json.Marshal(c.CutoverState)
		}
	}
	s, err := m.settings(ctx, m.DB, pc.t)
	if err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	if m.Freeze != nil {
		frozen, why, err := m.Freeze(ctx, pc.u, targets(d))
		if err != nil {
			platform.Error(w, 500, "Could not check the Change Calendar")
			return
		}
		if frozen && !in.BreakGlass {
			platform.JSON(w, 423, map[string]any{"error": "The Change Calendar freezes this run: " + why + ". Start it with break-glass if you may.", "code": "frozen"})
			return
		}
	}
	// Declaring a disaster is a recent sign-in's decision.
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	values, _ := d.values(in.Environment)
	vals, _ := json.Marshal(values)
	raw, _ := json.Marshal(d)
	// Break-glass skips a freeze, never the Approval of a run that switches
	// traffic.
	approval := (s.RunApproval && !in.BreakGlass || cut) && m.OpenRunApproval != nil
	state := runRunning
	if approval {
		state = runApproval
	}
	id := platform.ID()
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('recovery_runs:'||$1::bigint,0))`, pc.t); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	// The plan is locked until the run is recorded: archiving it or
	// publishing a newer version waits, and what was read is checked again.
	var archived bool
	var published int
	if err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL,published_version FROM recovery_plans WHERE tenant_id=$1 AND id::text=$2 FOR SHARE`, pc.t, p.ID).Scan(&archived, &published); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	if archived || published != p.PublishedVersion {
		platform.Error(w, 409, "The plan changed since you opened it; review it and start again")
		return
	}
	var active int
	// Drills never hold back a real recovery: only live runs count here.
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM recovery_runs WHERE tenant_id=$1 AND state=ANY($2) AND kind='live'`, pc.t, activeRunStates).Scan(&active); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	if active >= s.MaxActiveRuns {
		// The count covers runs the person may not see, so it is not told.
		platform.Error(w, 409, "As many runs are active as the Recovery settings allow; start this one when one of them ends")
		return
	}
	var started *time.Time
	if !approval {
		started = &now
	}
	_, err = tx.Exec(ctx, `INSERT INTO recovery_runs(id,tenant_id,plan_id,plan_version,plan_name,definition,definition_hash,environment,vals,refs,state,exclusive,reason,break_glass,
 started_by,started_by_id,started_role,created_at,started_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$18)`,
		id, pc.t, p.ID, p.PublishedVersion, p.Name, raw, hash, in.Environment, vals, refKeys(d), state, !d.ParallelRuns, in.Reason, in.BreakGlass,
		pc.u.Username, pc.u.ID, pc.u.Role, now, started)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "This plan is already running; open its run")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	for i, st := range d.Stages {
		for j, step := range st.Steps {
			c := snapshots[step.ID]
			saved := cutovers[step.ID]
			if saved == nil {
				saved = []byte("{}")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO recovery_run_steps(tenant_id,run_id,step_id,stage_index,step_index,type,rollback,state,snapshot,snapshot_label,cutover) VALUES($1,$2,$3,$4,$5,$6,$7,'pending',$8,$9,$10)`,
				pc.t, id, step.ID, i, j, step.Type, st.Rollback, c.Snapshot, c.Label, saved); err != nil {
				platform.Error(w, 500, "Could not start the run")
				return
			}
		}
	}
	msg := fmt.Sprintf("%s started version %d. Reason: %s", pc.u.Username, p.PublishedVersion, in.Reason)
	if in.BreakGlass {
		msg += ". Break-glass: no Approval and no Change Calendar freeze held it"
	}
	if approval {
		msg = fmt.Sprintf("%s asked to start version %d. Reason: %s", pc.u.Username, p.PublishedVersion, in.Reason)
		if in.BreakGlass {
			msg += ". Break-glass: no Change Calendar freeze held it; a run that switches traffic still waits for its Approval"
		}
	}
	if err := m.event(ctx, tx, pc.t, id, pc.u.Username, pc.u.ID, "run.started", "", msg); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	// The key of what each cutover saved goes into the run's signed record:
	// a start or revert checks the saved records against it.
	for _, p := range d.steps() {
		raw := cutovers[p.Step.ID]
		if raw == nil {
			continue
		}
		var st CutoverState
		_ = json.Unmarshal(raw, &st)
		if err := m.event(ctx, tx, pc.t, id, pc.u.Username, pc.u.ID, kindCutoverSaved, p.Step.ID,
			fmt.Sprintf("%s: saved the values of %d records, as reviewed. Key %s", p.Step.Title, len(st.Records), cutoverKey(st))); err != nil {
			platform.Error(w, 500, "Could not start the run")
			return
		}
	}
	if err := platform.AuditTx(ctx, tx, r, "recovery.run.start", "recovery-run:"+id, "success", nil,
		map[string]any{"plan": p.ID, "version": p.PublishedVersion, "environment": in.Environment, "breakGlass": in.BreakGlass, "approval": approval}); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	code := 201
	if approval {
		code = 202
		// The run is recorded first: if asking fails or Core stops here, the
		// engine asks again for a run that waits without an Approval.
		if aid, err := m.OpenRunApproval(ctx, RunApprovalRequest{RunID: id, Groups: s.ApprovalGroups, StartedBy: pc.u}); err == nil {
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET approval_id=$3 WHERE tenant_id=$1 AND id::text=$2 AND approval_id IS NULL`, pc.t, id, aid)
		}
	} else {
		m.notify(ctx, pc.t, Notice{Type: "recovery.run.started", Title: "A recovery run started", Body: "Open the run to follow it", RunID: id})
	}
	m.wakeEngine()
	m.publishRun(ctx)
	run, err := m.loadRun(ctx, r, pc, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	platform.JSON(w, code, run)
}

func (m *Module) listRuns(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery runs need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the runs")
		return
	}
	q := r.URL.Query()
	limit := 50
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n >= 1 && n <= 200 {
		limit = n
	}
	plan := q.Get("plan")
	if plan != "" && !uuidLike.MatchString(plan) {
		platform.Error(w, 400, "The plan ID is not valid")
		return
	}
	afterAt, afterID := time.Now().Add(100*365*24*time.Hour), "~"
	if c := q.Get("after"); c != "" {
		raw, err := base64.RawURLEncoding.DecodeString(c)
		at, id, ok := strings.Cut(string(raw), "|")
		ts, perr := time.Parse(time.RFC3339Nano, at)
		if err != nil || !ok || perr != nil {
			platform.Error(w, 400, "The page cursor is not valid")
			return
		}
		afterAt, afterID = ts, id
	}
	active := q.Get("active") == "true"
	kind := q.Get("kind")
	if kind != "" && kind != kindLive && kind != kindDrill {
		platform.Error(w, 400, "kind is live or drill")
		return
	}
	// Holders of only the drill right see drills, never live runs.
	if !m.may(r, RightView, RightManage, RightRun) {
		if kind == kindLive {
			platform.JSON(w, 200, map[string]any{"runs": []RunSummary{}, "next": ""})
			return
		}
		kind = kindDrill
	}
	ctx := r.Context()
	hidden, err := m.hiddenRefs(ctx, pc)
	if err != nil {
		platform.Error(w, 500, "Could not load the runs")
		return
	}
	// Runs the person may not see are left out by the query itself, so
	// pages and counts never include them.
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.plan_id::text,r.plan_name,r.plan_version,r.state,r.mode,r.environment,r.reason,r.break_glass,r.started_by,r.created_at,r.started_at,r.finished_at,r.kind,
 (SELECT count(*) FROM recovery_run_steps s WHERE s.tenant_id=r.tenant_id AND s.run_id=r.id AND NOT s.rollback),
 (SELECT count(*) FROM recovery_run_steps s WHERE s.tenant_id=r.tenant_id AND s.run_id=r.id AND NOT s.rollback AND s.state='succeeded')
 FROM recovery_runs r WHERE r.tenant_id=$1 AND ($2='' OR r.plan_id::text=$2) AND (NOT $3 OR r.state=ANY($4)) AND (r.created_at,r.id::text)<($5,$6)
 AND NOT (r.refs && $7::text[]) AND ($9='' OR r.kind=$9)
 ORDER BY r.created_at DESC,r.id::text DESC LIMIT $8`, pc.t, plan, active, activeRunStates, afterAt, afterID, hidden, limit+1, kind)
	if err != nil {
		platform.Error(w, 500, "Could not load the runs")
		return
	}
	defer rows.Close()
	out := []RunSummary{}
	next := ""
	for rows.Next() {
		var s RunSummary
		if err := rows.Scan(&s.ID, &s.PlanID, &s.PlanName, &s.PlanVersion, &s.State, &s.Mode, &s.Environment, &s.Reason, &s.BreakGlass, &s.StartedBy, &s.CreatedAt, &s.StartedAt,
			&s.FinishedAt, &s.Kind, &s.Steps, &s.Done); err != nil {
			platform.Error(w, 500, "Could not load the runs")
			return
		}
		if len(out) == limit {
			last := out[len(out)-1]
			next = base64.RawURLEncoding.EncodeToString([]byte(last.CreatedAt.Format(time.RFC3339Nano) + "|" + last.ID))
			break
		}
		out = append(out, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load the runs")
		return
	}
	platform.JSON(w, 200, map[string]any{"runs": out, "next": next, "canRun": m.may(r, RightRun), "canDrill": m.may(r, RightDrill)})
}

// hiddenRefs are the references of the tenant's runs the person may not
// see: a run naming any of them is hidden from them.
func (m *Module) hiddenRefs(ctx context.Context, pc planContext) ([]string, error) {
	hidden := []string{}
	if pc.rs.see.Admin {
		return hidden, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT unnest(refs) FROM recovery_runs WHERE tenant_id=$1`, pc.t)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if !pc.rs.visibleRefs(refsFrom([]string{k})) {
			hidden = append(hidden, k)
		}
	}
	return hidden, nil
}

// errHidden is a run the person may not see: it answers as not found.
var errHidden = errors.New("hidden")

// loadRun reads a run the person may see, with its steps, its last 500
// events, where it stands and its times against the objectives.
func (m *Module) loadRun(ctx context.Context, r *http.Request, pc planContext, id string) (Run, error) {
	var run Run
	var raw, vals, leftovers []byte
	var refs []string
	var cost int64
	err := m.DB.QueryRow(ctx, `SELECT id::text,plan_id::text,plan_name,plan_version,state,mode,environment,reason,break_glass,started_by,created_at,started_at,finished_at,
 definition,vals,refs,outcome,COALESCE(approval_id::text,''),version,kind,cleanup,leftovers,
 COALESCE((SELECT g.name FROM recovery_drill_targets g WHERE g.tenant_id=recovery_runs.tenant_id AND g.id=recovery_runs.drill_target),''),drill_cost,drill_currency
 FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, pc.t, id).Scan(
		&run.ID, &run.PlanID, &run.PlanName, &run.PlanVersion, &run.State, &run.Mode, &run.Environment, &run.Reason, &run.BreakGlass, &run.StartedBy, &run.CreatedAt,
		&run.StartedAt, &run.FinishedAt, &raw, &vals, &refs, &run.Outcome, &run.ApprovalID, &run.Version, &run.Kind, &run.Cleanup, &leftovers, &run.DrillTarget, &cost, &run.DrillCurrency)
	if err != nil {
		return run, err
	}
	if cost > 0 {
		run.DrillCost = formatMicros(cost)
	}
	if !pc.rs.visibleRefs(refsFrom(refs)) {
		return run, errHidden
	}
	d, err := decodeDefinition(raw)
	if err != nil {
		return run, err
	}
	values := map[string]string{}
	_ = json.Unmarshal(vals, &values)
	byID, list, err := loadSteps(ctx, m.DB, pc.t, id)
	if err != nil {
		return run, err
	}
	run.CanAct = m.mayWork(r, run.Kind)
	if run.Kind == kindDrill {
		_ = json.Unmarshal(leftovers, &run.Leftovers)
		run.Results = m.drillResultsOf(ctx, pc.t, id)
	}
	steps := map[string]placed{}
	for _, p := range d.steps() {
		steps[p.Step.ID] = p
		if d.Stages[p.Stage].Rollback {
			run.HasRollback = true
		}
	}
	u := realUser(r)
	run.Steps = []RunStep{}
	cutoverSteps := map[string]bool{}
	for _, row := range list {
		p, ok := steps[row.StepID]
		if !ok {
			continue
		}
		s := p.Step
		owner := stageOwner(d, s.ID)
		rs := RunStep{StepID: s.ID, Title: s.Title, Type: s.Type, Stage: d.Stages[p.Stage].Name, StageIndex: p.Stage, Rollback: row.Rollback, State: row.State,
			Attempt: row.Attempt, Tries: 1 + s.Retries, Owner: owner, Optional: s.Optional, Destructive: s.IsDestructive(), Replaces: s.Replaces, Message: row.Message,
			Link: row.Link, DoneBy: row.DoneBy, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt, Deadline: row.Deadline, NotBefore: row.NotBefore,
			DependsOn: s.DependsOn, Evidence: row.Evidence, SkipBy: row.SkipBy, Snapshot: row.SnapLabel, StillRunning: row.LooseRef != "", RetriedBy: row.RetriedBy}
		if rs.DependsOn == nil {
			rs.DependsOn = []string{}
		}
		if s.Type == StepManual || s.Type == StepApproval {
			rs.Instructions = clip(fill(s, values).Instructions, 10000)
		}
		if s.Cutover() {
			var st CutoverState
			if json.Unmarshal(row.Cutover, &st) == nil && st.Records != nil {
				st.Switched = st.switched()
				st.CanRevert = run.Kind == kindLive && run.CanAct && isAdmin(r) && st.Switched && row.State != stStarting
				// AI clients learn where traffic stands, not the records and values.
				if isAI(ctx) {
					st = CutoverState{Minutes: st.Minutes, AppliedAt: st.AppliedAt, RevertedAt: st.RevertedAt, History: st.History, Switched: st.Switched, Records: []SavedRecord{}}
				}
				rs.Cutover = &st
			}
			if isAI(ctx) {
				rs.Message, rs.Evidence, rs.Link = cutoverStepWords(row.State), []Evidence{}, ""
				cutoverSteps[s.ID] = true
			}
		}
		if s.Type == StepManual && row.State == stWaiting {
			rs.CanComplete = mayComplete(isAdmin(r), run.CanAct, u.Username, owner)
		}
		run.Steps = append(run.Steps, rs)
		if !row.Rollback {
			run.RunSummary.Steps++
			if row.State == stSucceeded {
				run.Done++
			}
		}
	}
	evRows, err := m.DB.Query(ctx, `SELECT id,at,actor,kind,step_id,message FROM recovery_run_events WHERE tenant_id=$1 AND run_id::text=$2 ORDER BY id DESC LIMIT 500`, pc.t, id)
	if err != nil {
		return run, err
	}
	run.RecordProblem = m.verifyEvents(ctx, pc.t, id)
	run.Events = []RunEvent{}
	for evRows.Next() {
		var e RunEvent
		if err := evRows.Scan(&e.ID, &e.At, &e.Actor, &e.Kind, &e.StepID, &e.Message); err != nil {
			evRows.Close()
			return run, err
		}
		if isAI(ctx) && (cutoverSteps[e.StepID] || strings.HasPrefix(e.Kind, "cutover.")) {
			e.Message = cutoverEventWords(e.Kind)
		}
		run.Events = append(run.Events, e)
	}
	evRows.Close()
	slices.Reverse(run.Events)
	run.Next = nextAction(run.State, run.Mode, d, byID, run.HasRollback)
	objs, err := m.objectives(ctx, pc.t)
	if err != nil {
		return run, err
	}
	run.Measured = measure(d, byID, objs, pc.rs.services, run.StartedAt, run.FinishedAt, m.now())
	run.Refs = pc.rs.views(d)
	return run, nil
}

// mayComplete decides who completes a manual step: its owner, or anyone
// who may work the run when it has none; administrators always.
func mayComplete(admin, canAct bool, username, owner string) bool {
	if admin {
		return true
	}
	if owner != "" {
		return strings.EqualFold(username, owner)
	}
	return canAct
}

// nextAction is the one clear next thing to do on a run.
func nextAction(state, mode string, d Definition, rows map[string]*stepRow, hasRollback bool) NextAction {
	rollback := mode == modeRollback
	title := map[string]string{}
	owner := map[string]string{}
	optional := map[string]bool{}
	order := []string{}
	for _, p := range d.steps() {
		title[p.Step.ID] = p.Step.Title
		owner[p.Step.ID] = stageOwner(d, p.Step.ID)
		optional[p.Step.ID] = p.Step.Optional
		order = append(order, p.Step.ID)
	}
	find := func(match func(r *stepRow) bool) string {
		for _, id := range order {
			if r := rows[id]; r != nil && match(r) {
				return id
			}
		}
		return ""
	}
	loose := find(func(r *stepRow) bool { return r.LooseRef != "" })
	canRollBack := hasRollback && !rollback && loose == "" && find(func(r *stepRow) bool { return slices.Contains(activeStepStates, r.State) }) == ""
	switch state {
	case runApproval:
		return NextAction{Kind: "approval", Text: "Waiting for the Approval to start the run"}
	case runPaused:
		if rollback {
			return NextAction{Kind: "resume", Text: "The rollback is paused: resume it to start the next rollback steps"}
		}
		return NextAction{Kind: "resume", Text: "The run is paused: resume it to start the next steps"}
	case runSucceeded:
		return NextAction{Kind: "none", Text: "Nothing to do: every step succeeded or was skipped on purpose. Review the timeline"}
	case runSkipped:
		if canRollBack {
			return NextAction{Kind: "rollback", Text: "The run finished, but not every step ran: review the skipped steps, then roll back if needed"}
		}
		return NextAction{Kind: "none", Text: "The run finished, but not every step ran: review the skipped steps"}
	case runRolledBack:
		return NextAction{Kind: "none", Text: "Nothing to do: the rollback finished. Review the timeline"}
	case runRejected:
		return NextAction{Kind: "none", Text: "The run did not start: its Approval was not given"}
	case runCancelled, runFailed:
		if loose != "" {
			return NextAction{Kind: "wait", StepID: loose, Text: "Wait: " + title[loose] + " started work that could not be stopped and may still be running"}
		}
		if canRollBack && find(func(r *stepRow) bool { return r.Rollback && r.State != stPending }) == "" {
			return NextAction{Kind: "rollback", Text: "Review what already ran, then roll back if needed"}
		}
		return NextAction{Kind: "none", Text: "The run is over. Review the timeline"}
	}
	ofMode := func(match func(r *stepRow) bool) func(r *stepRow) bool {
		return func(r *stepRow) bool { return r.Rollback == rollback && match(r) }
	}
	if id := find(ofMode(func(r *stepRow) bool { return r.State == stDecision })); id != "" {
		return NextAction{Kind: "decide", StepID: id, Text: "Check whether " + title[id] + " ran, then mark it done, run it again or mark it failed"}
	}
	if id := find(ofMode(func(r *stepRow) bool { return (r.State == stFailed || r.State == stCancelled) && !optional[r.StepID] })); id != "" {
		if rollback {
			return NextAction{Kind: "retry", StepID: id, Text: "Rollback step " + title[id] + " failed: retry it, skip it with a reason, or cancel the run"}
		}
		return NextAction{Kind: "retry", StepID: id, Text: title[id] + " failed: retry it, skip it with a reason, or cancel the run"}
	}
	if id := find(ofMode(func(r *stepRow) bool { return r.State == stWaiting && r.RefKind == "person" })); id != "" {
		who := owner[id]
		if who == "" {
			who = "Someone who runs the plan"
		}
		return NextAction{Kind: "complete", StepID: id, Text: who + " completes " + title[id]}
	}
	if id := find(func(r *stepRow) bool { return slices.Contains(activeStepStates, r.State) }); id != "" {
		return NextAction{Kind: "wait", StepID: id, Text: "Wait: " + title[id] + " is under way"}
	}
	if rollback {
		return NextAction{Kind: "wait", Text: "Wait: the next rollback steps start shortly"}
	}
	return NextAction{Kind: "wait", Text: "Wait: the next steps start shortly"}
}

// measure works out a run's times against the services' RTOs: a service
// is back when the last step naming it finished, if every such step
// succeeded. A skipped step never counts as the service being back.
func measure(d Definition, rows map[string]*stepRow, objs map[string]Objective, services map[string]ServiceFacts, started, finished *time.Time, now time.Time) Measured {
	out := Measured{Services: []ServiceTime{}}
	if started == nil {
		return out
	}
	end := now
	if finished != nil {
		end = *finished
	}
	out.ElapsedSeconds = int64(end.Sub(*started).Seconds())
	type acc struct {
		last time.Time
		done bool
	}
	seen := map[string]*acc{}
	order := []string{}
	for _, st := range d.Stages {
		if st.Rollback {
			continue
		}
		for _, s := range st.Steps {
			if s.Service == "" {
				continue
			}
			a, ok := seen[s.Service]
			if !ok {
				a = &acc{done: true}
				seen[s.Service] = a
				order = append(order, s.Service)
			}
			r := rows[s.ID]
			if r == nil || r.State != stSucceeded {
				a.done = false
				continue
			}
			if r.FinishedAt != nil && r.FinishedAt.After(a.last) {
				a.last = *r.FinishedAt
			}
		}
	}
	for _, key := range order {
		a := seen[key]
		st := ServiceTime{Key: key, Name: services[key].Name, RTOMinutes: objs[key].RTOMinutes}
		if st.RTOMinutes > 0 && (out.RTOMinutes == 0 || st.RTOMinutes < out.RTOMinutes) {
			out.RTOMinutes = st.RTOMinutes
		}
		if a.done && !a.last.IsZero() {
			secs := int64(a.last.Sub(*started).Seconds())
			st.Seconds = &secs
			if st.RTOMinutes > 0 {
				within := secs <= int64(st.RTOMinutes)*60
				st.Within = &within
			}
		}
		out.Services = append(out.Services, st)
	}
	return out
}

func (m *Module) getRun(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery runs need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	run, err := m.loadRun(r.Context(), r, pc, r.PathValue("id"))
	switch {
	case errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errHidden) || err == nil && run.Kind != kindDrill && !m.may(r, RightView, RightManage, RightRun):
		platform.Error(w, 404, runNotFound)
	case err != nil:
		platform.Error(w, 500, "Could not load the run")
	default:
		platform.JSON(w, 200, run)
	}
}

// lockRun opens a transaction on a run the person may see and work.
func (m *Module) lockRun(w http.ResponseWriter, r *http.Request, pc planContext, needAct bool) (pgx.Tx, runRow, bool) {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the run")
		return nil, runRow{}, false
	}
	run, err := scanRunRow(tx.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, pc.t, r.PathValue("id")))
	fail := func(code int, msg string) (pgx.Tx, runRow, bool) {
		tx.Rollback(ctx)
		platform.Error(w, code, msg)
		return nil, runRow{}, false
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fail(404, runNotFound)
	case err != nil:
		return fail(500, "Could not change the run")
	case !pc.rs.visibleRefs(refsFrom(run.Refs)):
		return fail(404, runNotFound)
	case needAct && !m.mayWork(r, run.Kind):
		return fail(403, "Working recovery runs needs the Recovery run right; drills need the Recovery drill right")
	}
	return tx, run, true
}

// finishAction records a person's action, commits it and wakes the
// engine.
func (m *Module) finishAction(w http.ResponseWriter, r *http.Request, tx pgx.Tx, pc planContext, run runRow, action, stepID, message string, details map[string]any) bool {
	ctx := r.Context()
	if err := m.event(ctx, tx, pc.t, run.ID, pc.u.Username, pc.u.ID, action, stepID, message); err != nil {
		platform.Error(w, 500, "Could not change the run")
		return false
	}
	if details == nil {
		details = map[string]any{}
	}
	if stepID != "" {
		details["step"] = stepID
	}
	if err := platform.AuditTx(ctx, tx, r, "recovery."+action, "recovery-run:"+run.ID, "success", nil, details); err != nil {
		platform.Error(w, 500, "Could not change the run")
		return false
	}
	if err := m.seal(ctx, tx, pc.t, run.ID); err != nil {
		platform.Error(w, 500, "Could not change the run")
		return false
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_runs SET version=version+1,updated_at=$3 WHERE tenant_id=$1 AND id::text=$2`, pc.t, run.ID, m.now()); err != nil {
		platform.Error(w, 500, "Could not change the run")
		return false
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not change the run")
		return false
	}
	m.wakeEngine()
	m.publishRun(ctx)
	return true
}

func (m *Module) respondRun(w http.ResponseWriter, r *http.Request, pc planContext, id string) {
	run, err := m.loadRun(r.Context(), r, pc, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	platform.JSON(w, 200, run)
}

func (m *Module) pauseRun(w http.ResponseWriter, r *http.Request) {
	m.runTransition(w, r, []string{runRunning, runAttention}, runPaused, "run.paused", "Paused: no new step starts; running steps finish")
}

func (m *Module) resumeRun(w http.ResponseWriter, r *http.Request) {
	m.runTransition(w, r, []string{runPaused}, runRunning, "run.resumed", "Resumed")
}

// runTransition pauses or resumes a run. The run's mode (forward or
// rollback) is stored on it, so resuming goes on in the same mode.
func (m *Module) runTransition(w http.ResponseWriter, r *http.Request, from []string, to, action, message string) {
	if !m.may(r, RightRun, RightDrill) {
		platform.Error(w, 403, "Working recovery runs needs the Recovery run right")
		return
	}
	var in RunAction
	if !platform.Decode(w, r, &in) {
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not change the run")
		return
	}
	tx, run, ok := m.lockRun(w, r, pc, true)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	if !slices.Contains(from, run.State) {
		platform.Error(w, 409, "The run is "+runStateWords(run.State)+"; it cannot be "+strings.TrimPrefix(action, "run."))
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_runs SET state=$3 WHERE tenant_id=$1 AND id::text=$2`, pc.t, run.ID, to); err != nil {
		platform.Error(w, 500, "Could not change the run")
		return
	}
	if run.rollback() {
		message = strings.Replace(message, "Paused", "Rollback paused", 1)
		message = strings.Replace(message, "Resumed", "Rollback resumed", 1)
	}
	if note := strings.TrimSpace(in.Reason); note != "" && !secretLike(note) {
		message += ". " + note
	}
	if m.finishAction(w, r, tx, pc, run, action, "", message, map[string]any{"mode": run.Mode}) {
		m.respondRun(w, r, pc, run.ID)
	}
}

// busySteps lists the steps of a run whose work may still be under way:
// running now, or started and could not be stopped.
func busySteps(list []*stepRow) []string {
	out := []string{}
	for _, row := range list {
		if slices.Contains(activeStepStates, row.State) || row.LooseRef != "" {
			out = append(out, row.StepID)
		}
	}
	return out
}

func (m *Module) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightRun, RightDrill) {
		platform.Error(w, 403, "Working recovery runs needs the Recovery run right")
		return
	}
	var in RunAction
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 1000 || secretLike(in.Reason) {
		platform.Error(w, 400, "Say why you cancel the run, in up to 1000 characters and without secrets")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not cancel the run")
		return
	}
	tx, run, ok := m.lockRun(w, r, pc, true)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	if !slices.Contains(activeRunStates, run.State) {
		platform.Error(w, 409, "The run is already over")
		return
	}
	_, list, err := loadSteps(ctx, tx, pc.t, run.ID)
	if err != nil {
		platform.Error(w, 500, "Could not cancel the run")
		return
	}
	steps := stepsOf(run.def)
	report := CancelReport{State: runCancelled, Done: []StepNote{}, Stopped: []StepNote{}, NotStarted: []StepNote{}}
	for _, p := range run.def.steps() {
		if run.def.Stages[p.Stage].Rollback && !run.rollback() {
			report.Rollback = true
		}
	}
	now := m.now()
	// Every step whose work may be under way is stopped, in either mode;
	// a new fence keeps a start that is still in flight from writing.
	stops, err := stopActive(ctx, tx, pc.t, run, now, "Not started: the run was cancelled")
	if err != nil {
		platform.Error(w, 500, "Could not cancel the run")
		return
	}
	stoppedNow := map[string]string{}
	for _, s := range stops {
		stoppedNow[s.Step] = s.State
	}
	for _, row := range list {
		s := steps[row.StepID]
		switch state, hit := stoppedNow[row.StepID]; {
		case hit && state == stStarting:
			report.Stopped = append(report.Stopped, StepNote{s.ID, s.Title, "Was starting: it may have started; if it did, it is asked to stop"})
		case hit && state == stRunning:
			report.Stopped = append(report.Stopped, StepNote{s.ID, s.Title, "Asked to stop; it may have partly run"})
		case hit && state == stWaiting:
			report.Stopped = append(report.Stopped, StepNote{s.ID, s.Title, "Was waiting; stopped"})
		case hit:
			report.NotStarted = append(report.NotStarted, StepNote{s.ID, s.Title, "Not started"})
		case row.State == stSucceeded:
			note := "Finished; cancelling does not undo it"
			if s.IsDestructive() {
				note = "Finished and replaced data; cancelling cannot undo it"
			}
			report.Done = append(report.Done, StepNote{s.ID, s.Title, note})
		case row.LooseRef != "":
			report.Stopped = append(report.Stopped, StepNote{s.ID, s.Title, "Started work earlier that could not be stopped; it may still be running"})
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_runs SET state=$3,finished_at=$4,outcome=$5,cleanup=CASE WHEN kind='drill' THEN 'pending' ELSE cleanup END WHERE tenant_id=$1 AND id::text=$2`, pc.t, run.ID, runCancelled, now, "Cancelled by "+pc.u.Username+": "+in.Reason); err != nil {
		platform.Error(w, 500, "Could not cancel the run")
		return
	}
	msg := fmt.Sprintf("Cancelled: %s. %d steps had finished, %d were stopped, %d never started", in.Reason, len(report.Done), len(report.Stopped), len(report.NotStarted))
	if !m.finishAction(w, r, tx, pc, run, "run.cancelled", "", msg, map[string]any{"done": len(report.Done), "stopped": len(report.Stopped)}) {
		return
	}
	// Stopping the work is asked for after the cancel is recorded, outside
	// the transaction, and the report says what it achieved.
	results := m.stopWork(ctx, pc.t, run, stops)
	for i, n := range report.Stopped {
		if res, ok := results[n.StepID]; ok && !res.Stopped {
			report.Stopped[i].Note = "Asked to stop, but it could not be stopped (" + res.Message + "); it may still be running"
		}
	}
	if run.State == runApproval && m.CancelRunApproval != nil {
		m.CancelRunApproval(ctx, run.ID)
	}
	m.notify(ctx, pc.t, Notice{Type: "recovery.run.finished", Title: "A recovery run was cancelled", Body: "Open the run to see what finished", RunID: run.ID})
	if run.Kind == kindDrill {
		m.drillFinished(ctx, pc.t, run.ID, runCancelled)
		m.wakeEngine()
	}
	platform.JSON(w, 200, report)
}

func (m *Module) rollbackRun(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightRun, RightDrill) {
		platform.Error(w, 403, "Working recovery runs needs the Recovery run right")
		return
	}
	var in RunAction
	if !platform.Decode(w, r, &in) {
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not roll back the run")
		return
	}
	tx, run, ok := m.lockRun(w, r, pc, true)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	has, destructive := false, false
	for _, st := range run.def.Stages {
		if !st.Rollback {
			continue
		}
		for _, s := range st.Steps {
			has = true
			destructive = destructive || s.IsDestructive()
		}
	}
	_, list, err := loadSteps(ctx, tx, pc.t, run.ID)
	if err != nil {
		platform.Error(w, 500, "Could not roll back the run")
		return
	}
	switch {
	case !has:
		platform.Error(w, 400, "The plan has no rollback steps")
		return
	case run.rollback():
		platform.Error(w, 409, "The rollback already began")
		return
	case run.State != runCancelled && run.State != runFailed && run.State != runAttention && run.State != runSkipped:
		platform.Error(w, 409, "Roll back a run that failed, needs someone, finished with skipped steps or was cancelled")
		return
	case len(busySteps(list)) > 0:
		// Rollback steps never run beside forward work that still runs.
		platform.Error(w, 409, "A step of the run is still under way or could not be stopped; wait for it, or cancel the run, before rolling back")
		return
	case destructive && strings.TrimSpace(in.Confirm) != run.PlanName:
		platform.Error(w, 400, "Type the plan's name to confirm: its rollback steps replace data")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	now := m.now()
	if _, err := tx.Exec(ctx, `UPDATE recovery_run_steps SET state='cancelled',fence=fence+1,finished_at=$3,message='Not started: the run was rolled back'
 WHERE tenant_id=$1 AND run_id::text=$2 AND NOT rollback AND state IN ('pending','decision')`, pc.t, run.ID, now); err != nil {
		platform.Error(w, 500, "Could not roll back the run")
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_runs SET state='running',mode='rollback',finished_at=NULL,cleanup=CASE WHEN kind='drill' THEN '' ELSE cleanup END WHERE tenant_id=$1 AND id::text=$2`, pc.t, run.ID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			platform.Error(w, 409, "Another run of this plan is active; it must end before this one rolls back")
			return
		}
		platform.Error(w, 500, "Could not roll back the run")
		return
	}
	msg := "Rollback started"
	if note := strings.TrimSpace(in.Reason); note != "" && !secretLike(note) {
		msg += ": " + note
	}
	if m.finishAction(w, r, tx, pc, run, "run.rollback", "", msg, nil) {
		m.respondRun(w, r, pc, run.ID)
	}
}

// stepFor finds a run's step and its row inside the run's transaction.
func stepFor(ctx context.Context, tx pgx.Tx, pc planContext, run runRow, stepID string) (Step, *stepRow, []*stepRow, bool) {
	byID, list, err := loadSteps(ctx, tx, pc.t, run.ID)
	if err != nil {
		return Step{}, nil, nil, false
	}
	for _, p := range run.def.steps() {
		if p.Step.ID == stepID {
			if row := byID[stepID]; row != nil {
				return p.Step, row, list, true
			}
		}
	}
	return Step{}, nil, nil, false
}

func (m *Module) completeStep(w http.ResponseWriter, r *http.Request) {
	// Drill holders complete the manual steps of their drills.
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery runs need the Recovery view right")
		return
	}
	var in StepChoice
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 2000 || secretLike(in.Note) {
		platform.Error(w, 400, "A note is up to 2000 characters, without secrets")
		return
	}
	if in.Outcome != "done" && in.Outcome != "failed" {
		platform.Error(w, 400, "Say whether the step is done or failed")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not complete the step")
		return
	}
	tx, run, ok := m.lockRun(w, r, pc, false)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	s, row, _, ok := stepFor(ctx, tx, pc, run, r.PathValue("step"))
	if !ok {
		platform.Error(w, 404, "Step not found")
		return
	}
	owner := stageOwner(run.def, s.ID)
	switch {
	case s.Type != StepManual || row.State != stWaiting:
		platform.Error(w, 409, "This step does not wait for a person")
		return
	case !mayComplete(isAdmin(r), m.mayWork(r, run.Kind), pc.u.Username, owner):
		if owner != "" {
			platform.Error(w, 403, "Only "+owner+" or an administrator completes this step")
		} else {
			platform.Error(w, 403, "Completing steps needs the Recovery run right")
		}
		return
	case !slices.Contains(activeRunStates, run.State):
		platform.Error(w, 409, "The run is over")
		return
	}
	state := stSucceeded
	if in.Outcome == "failed" {
		state = stFailed
	}
	msg := "Done"
	if state == stFailed {
		msg = "Could not be done"
	}
	if in.Note != "" {
		msg += ": " + in.Note
	}
	tag, err := tx.Exec(ctx, `UPDATE recovery_run_steps SET state=$4,finished_at=$5,message=$6,done_by=$7,fence=fence+1 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND state='waiting'`,
		pc.t, run.ID, s.ID, state, m.now(), clip(msg, 2000), pc.u.Username)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 409, "The step changed; reload the run")
		return
	}
	if m.finishAction(w, r, tx, pc, run, "step.completed", s.ID, s.Title+": "+msg+" ("+pc.u.Username+")", map[string]any{"outcome": in.Outcome}) {
		m.respondRun(w, r, pc, run.ID)
	}
}

func (m *Module) skipStep(w http.ResponseWriter, r *http.Request) {
	m.stepChoice(w, r, "skip")
}

func (m *Module) retryStep(w http.ResponseWriter, r *http.Request) {
	m.stepChoice(w, r, "retry")
}

func (m *Module) decideStep(w http.ResponseWriter, r *http.Request) {
	m.stepChoice(w, r, "decide")
}

// mayPassGate decides who may skip an approval step or mark it done: never
// the person who started the run, and only an administrator or a holder of
// recovery.approve.
func (m *Module) mayPassGate(r *http.Request, run runRow) (bool, string) {
	u := realUser(r)
	if u.ID == run.StartedByID {
		return false, "The person who started the run cannot skip or pass its approval steps"
	}
	if !isAdmin(r) && (m.HasRight == nil || !m.HasRight(r.Context(), u.ID, RightApprove)) {
		return false, "Skipping or passing an approval step needs the Recovery approval right"
	}
	return true, ""
}

// stepChoice skips, retries or decides about one step.
func (m *Module) stepChoice(w http.ResponseWriter, r *http.Request, kind string) {
	if !m.may(r, RightRun, RightDrill) {
		platform.Error(w, 403, "Working recovery runs needs the Recovery run right")
		return
	}
	var in StepChoice
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 2000 || secretLike(in.Note) {
		platform.Error(w, 400, "A note is up to 2000 characters, without secrets")
		return
	}
	if kind == "skip" && in.Note == "" {
		platform.Error(w, 400, "Say why the step is skipped")
		return
	}
	if kind == "decide" && in.Decision != "done" && in.Decision != "failed" && in.Decision != "again" {
		platform.Error(w, 400, "Decide done, failed or again")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not change the step")
		return
	}
	tx, run, ok := m.lockRun(w, r, pc, true)
	if !ok {
		return
	}
	ctx := r.Context()
	defer tx.Rollback(ctx)
	s, row, list, ok := stepFor(ctx, tx, pc, run, r.PathValue("step"))
	if !ok {
		platform.Error(w, 404, "Step not found")
		return
	}
	if !slices.Contains(activeRunStates, run.State) || run.State == runApproval {
		platform.Error(w, 409, "The run is not under way")
		return
	}
	if row.Rollback != run.rollback() {
		platform.Error(w, 409, "This step belongs to the part of the plan the run is not in")
		return
	}
	again := kind == "retry" || kind == "decide" && in.Decision == "again"
	allowed := map[string][]string{"skip": {stPending, stFailed, stDecision, stCancelled}, "retry": {stFailed, stCancelled}, "decide": {stDecision}}[kind]
	if !slices.Contains(allowed, row.State) {
		platform.Error(w, 409, "The step is "+row.State+"; it cannot be changed that way")
		return
	}
	// An approval step is a gate: skipping it or marking it done needs
	// someone other than the starter who may approve, a recent sign-in and
	// a reason, recorded in the audit log.
	passGate := s.Type == StepApproval && (kind == "skip" || kind == "decide" && in.Decision == "done")
	if passGate {
		if ok, why := m.mayPassGate(r, run); !ok {
			platform.Error(w, 403, why)
			return
		}
		if in.Note == "" {
			platform.Error(w, 400, "Say why the approval step is passed without its Approval")
			return
		}
	}
	// A cutover or maintenance step switches production traffic: running it
	// again, deciding about it or skipping it is an administrator's choice,
	// with a recent sign-in.
	if s.Cutover() && !isAdmin(r) {
		m.auditCutover(ctx, pc.u, run.ID, s.ID, "recovery.cutover."+kind, "refused", map[string]any{"reason": "not an administrator"})
		platform.Error(w, 403, "Running a cutover or maintenance step again, deciding about it or skipping it needs an administrator")
		return
	}
	// A manual step with a named owner is skipped only by that owner, an
	// approver or an administrator.
	if owner := stageOwner(run.def, s.ID); kind == "skip" && s.Type == StepManual && owner != "" && !strings.EqualFold(owner, pc.u.Username) && !isAdmin(r) &&
		(m.HasRight == nil || !m.HasRight(ctx, pc.u.ID, RightApprove)) {
		platform.Error(w, 403, "Only "+owner+", an approver or an administrator skips this step")
		return
	}
	if again {
		// No more work starts beside work of the run that still runs.
		if slices.ContainsFunc(list, func(x *stepRow) bool { return x.LooseRef != "" }) {
			platform.Error(w, 409, "Work this run started could not be stopped and may still be running; wait until it ends")
			return
		}
	}
	if again && s.IsDestructive() && strings.TrimSpace(in.Confirm) != s.Title {
		platform.Error(w, 400, "Type the step's title to confirm: running it again replaces data")
		return
	}
	if (again && s.IsDestructive() || passGate || s.Cutover()) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	now := m.now()
	var state, msg, action, skipBy string
	var finished *time.Time
	switch {
	case kind == "skip":
		state, msg, action, finished, skipBy = stSkipped, "Skipped by "+pc.u.Username+": "+in.Note, "step.skipped", &now, skipPerson
	case again:
		state, msg, action = stPending, "To run again, as "+pc.u.Username+" chose", "step.retried"
	case in.Decision == "done":
		state, msg, action, finished = stSucceeded, "Marked done by "+pc.u.Username, "step.decided", &now
	default:
		state, msg, action, finished = stFailed, "Marked failed by "+pc.u.Username, "step.decided", &now
	}
	if in.Note != "" && kind != "skip" {
		msg += ": " + in.Note
	}
	// Where traffic goes is said plainly: skipping or deciding does not
	// put records back.
	if s.Cutover() && !again {
		var st CutoverState
		if json.Unmarshal(row.Cutover, &st) == nil && st.switched() {
			msg += ". Its records stay switched: Revert puts the saved values back"
		}
	}
	// Running a step again is not doing it: who chose that is kept apart,
	// so the step still counts when it then succeeds by its own work.
	doneBy, retriedBy := pc.u.Username, ""
	if again {
		doneBy, retriedBy = "", pc.u.Username
	}
	tag, err := tx.Exec(ctx, `UPDATE recovery_run_steps SET state=$5,finished_at=$6,message=$7,done_by=$8,skip_by=$9,not_before=NULL,fence=fence+1,
 retried_by=CASE WHEN $10<>'' THEN $10 ELSE retried_by END
 WHERE tenant_id=$1 AND run_id::text=$2 AND step_id=$3 AND state=$4`,
		pc.t, run.ID, s.ID, row.State, state, finished, clip(msg, 2000), doneBy, skipBy, retriedBy)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 409, "The step changed; reload the run")
		return
	}
	// Steps the engine skipped because something they wait for did not
	// succeed are looked at again: the cause may have changed.
	if state != stFailed {
		if _, err := tx.Exec(ctx, `UPDATE recovery_run_steps SET state='pending',skip_by='',finished_at=NULL,message='Looked at again: what it waits for changed',fence=fence+1
 WHERE tenant_id=$1 AND run_id::text=$2 AND rollback=$3 AND state='skipped' AND skip_by='engine'`, pc.t, run.ID, row.Rollback); err != nil {
			platform.Error(w, 500, "Could not change the step")
			return
		}
	}
	// A run that waited for someone goes on.
	if run.State == runAttention {
		if _, err := tx.Exec(ctx, `UPDATE recovery_runs SET state='running' WHERE tenant_id=$1 AND id::text=$2`, pc.t, run.ID); err != nil {
			platform.Error(w, 500, "Could not change the step")
			return
		}
	}
	if m.finishAction(w, r, tx, pc, run, action, s.ID, s.Title+": "+msg, map[string]any{"decision": in.Decision, "kind": kind, "gate": passGate}) {
		m.respondRun(w, r, pc, run.ID)
	}
}

// PermitRunApproval decides who answers the Approval to start a run, or
// one an approval step asks for: an administrator or a holder of
// recovery.approve who may see the whole run, never the person who
// started it.
func (m *Module) PermitRunApproval(ctx context.Context, runID string, u platform.User) (bool, string) {
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		return false, NoAI
	}
	t := int64(tenant.Of(ctx))
	run, err := scanRunRow(m.DB.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, runID))
	if err != nil {
		return false, "Run not found"
	}
	if u.ID == run.StartedByID {
		return false, "The person who started the run cannot approve it"
	}
	if u.Role != "admin" && (m.HasRight == nil || !m.HasRight(ctx, u.ID, RightApprove)) {
		return false, "Approving recovery runs needs the Recovery approval right"
	}
	f, _, err := m.loadFacts(ctx, t)
	if err != nil {
		return false, "Could not check the run"
	}
	see := Seer{Admin: u.Role == "admin", Service: func(ServiceFacts) bool { return u.Role == "admin" }, Protector: func(string, string) bool { return u.Role == "admin" }}
	if m.Viewer != nil {
		see = m.Viewer(ctx, u)
	}
	if !m.resolverFor(ctx, u, see, f).visibleRefs(refsFrom(run.Refs)) {
		return false, "Run not found"
	}
	return true, ""
}

// Wake makes the engine take a pass now, such as when an Approval is
// answered.
func (m *Module) Wake() { m.wakeEngine() }
