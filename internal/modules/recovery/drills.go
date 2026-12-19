package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Drills (phase RO4) rehearse a published plan on a drill target: a
// Server set apart for rehearsals by the drill tag of the Recovery
// settings, on which no service Recovery protects runs and which no step
// of the plan names. A drill never acts on the Servers the plan names: its
// restores restore into a temporary directory on the drill target and
// remove it, its checks check the drill target, and its notifications are
// not sent. Isolation is shown when the drill starts and again before
// every step and every engine pass; when it cannot be shown the drill is
// refused or stops. A drill is always cleaned up when it ends, and what
// could not be removed is reported. Its measured times count only steps
// that succeeded by their own work, and say how they were measured.

// Run kinds.
const (
	kindLive  = "live"
	kindDrill = "drill"
)

// Cleanup states of a drill.
const (
	cleanupPending   = "pending"
	cleanupCleaned   = "cleaned"
	cleanupLeftovers = "leftovers"
)

// cleanupGiveUp is how long after a drill ended cleanup waits for work it
// started to end before it reports that work as left over.
const cleanupGiveUp = time.Hour

// drillTypes are the step types a drill may use: they either change
// nothing outside the run (manual, wait, approval), act on the drill
// target only (restore into a temporary directory, check), or are not
// sent (notify). Actions, Procedures, Flows and Runbooks act on whatever
// their own definitions name, which may be production, so a drill refuses
// them.
var drillTypes = map[string]bool{StepManual: true, StepWait: true, StepApproval: true, StepRestore: true, StepCheck: true, StepNotify: true, StepVerify: true}

// drillExecuted are the drill step types that need a drill executor.
var drillExecuted = map[string]bool{StepRestore: true, StepCheck: true, StepApproval: true, StepVerify: true}

var drillTag = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func drillTagValid(s string) bool { return drillTag.MatchString(s) }

// DrillTarget is a Server set apart for drills.
type DrillTarget struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ServerID string `json:"serverId"`
	// ServerName is shown to those who may see the Server.
	ServerName string `json:"serverName"`
	Enabled    bool   `json:"enabled"`
	// Isolated says isolation is shown now; Problem says why not.
	Isolated bool   `json:"isolated"`
	Problem  string `json:"problem"`
	// ApprovedBy is the administrator who made the Server a drill target,
	// and when; the drill tag alone is not enough.
	ApprovedBy string     `json:"approvedBy"`
	ApprovedAt *time.Time `json:"approvedAt"`
	// CredentialsBy is the administrator who confirmed the Server may
	// receive the credentials of the backup repositories its drills restore
	// from, and when; without it a drill with restore steps is refused.
	CredentialsBy string     `json:"credentialsBy"`
	CredentialsAt *time.Time `json:"credentialsAt"`
	// PolicyEnv lets drill restores on this target run the backup policy's
	// variables and check hooks; off by default.
	PolicyEnv bool `json:"policyEnv"`
	// Kind is server (ServerID set apart), cloud (an ephemeral server from
	// the Cloud connection for each drill) or docker (an internal network
	// and sandbox container from SandboxImage on the host ServerID for each
	// drill). PrepareMinutes is how long a drill waits for them.
	Kind            string `json:"kind"`
	CloudConnection string `json:"cloudConnection"`
	ConnectionName  string `json:"connectionName"`
	CloudType       string `json:"cloudType"`
	CloudLocation   string `json:"cloudLocation"`
	CloudImage      string `json:"cloudImage"`
	SandboxImage    string `json:"sandboxImage"`
	PrepareMinutes  int    `json:"prepareMinutes"`
	// ReachCheck has each drill show, before its first step, that its
	// Server cannot open a connection to production: the plan's Servers
	// on ProductionPorts and the ProductionEndpoints (address:port).
	ReachCheck          bool     `json:"reachCheck"`
	ProductionEndpoints []string `json:"productionEndpoints"`
	ProductionPorts     []int    `json:"productionPorts"`
	// DrillCostCap and MonthlyCostCap bound what drills on a cloud target
	// cost, per drill and per calendar month (UTC), as decimals in
	// Currency; MonthCost is what they cost this month (WMI-1485).
	DrillCostCap   string    `json:"drillCostCap"`
	MonthlyCostCap string    `json:"monthlyCostCap"`
	Currency       string    `json:"currency"`
	MonthCost      string    `json:"monthCost"`
	CreatedBy      string    `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedBy      string    `json:"updatedBy"`
	UpdatedAt      time.Time `json:"updatedAt"`
	Version        int       `json:"version"`
}

// DrillTargetInput creates or changes a drill target. A target is never
// deleted: turn it off instead, so drills keep naming it.
type DrillTargetInput struct {
	Name     string `json:"name"`
	ServerID string `json:"serverId"`
	Enabled  bool   `json:"enabled"`
	// ReceivesCredentials confirms the Server may receive the backup
	// repositories' credentials; PolicyEnv lets drill restores run the
	// policy's variables and check hooks there.
	ReceivesCredentials bool `json:"receivesCredentials"`
	PolicyEnv           bool `json:"policyEnv"`
	Version             int  `json:"version"`
	// Kind and its settings, as on DrillTarget; ServerID is the host of a
	// Docker target and empty for a cloud one.
	Kind            string `json:"kind"`
	CloudConnection string `json:"cloudConnection"`
	CloudType       string `json:"cloudType"`
	CloudLocation   string `json:"cloudLocation"`
	CloudImage      string `json:"cloudImage"`
	SandboxImage    string `json:"sandboxImage"`
	PrepareMinutes  int    `json:"prepareMinutes"`
	// ReachCheck is on unless sent false; ProductionPorts nil keeps the
	// default ports.
	ReachCheck          *bool    `json:"reachCheck"`
	ProductionEndpoints []string `json:"productionEndpoints"`
	ProductionPorts     []int    `json:"productionPorts"`
	// DrillCostCap and MonthlyCostCap are needed for a cloud target, as
	// decimals in the connection's currency, for example 12.50.
	DrillCostCap   string `json:"drillCostCap"`
	MonthlyCostCap string `json:"monthlyCostCap"`
	drillCap       int64
	monthCap       int64
}

// DrillSchedule starts drills of a plan on a target every so many days,
// as the person who saved it last.
type DrillSchedule struct {
	ID           string    `json:"id"`
	PlanID       string    `json:"planId"`
	PlanName     string    `json:"planName"`
	TargetID     string    `json:"targetId"`
	TargetName   string    `json:"targetName"`
	Environment  string    `json:"environment"`
	EveryDays    int       `json:"everyDays"`
	NextAt       time.Time `json:"nextAt"`
	Enabled      bool      `json:"enabled"`
	PausedReason string    `json:"pausedReason"`
	RunAs        string    `json:"runAs"`
	LastRun      string    `json:"lastRun"`
	UpdatedBy    string    `json:"updatedBy"`
	UpdatedAt    time.Time `json:"updatedAt"`
	Version      int       `json:"version"`
}

// DrillScheduleInput creates or changes a schedule; saving it makes it run
// as the person who saves it.
type DrillScheduleInput struct {
	PlanID      string     `json:"planId"`
	TargetID    string     `json:"targetId"`
	Environment string     `json:"environment"`
	EveryDays   int        `json:"everyDays"`
	NextAt      *time.Time `json:"nextAt"`
	Enabled     bool       `json:"enabled"`
	Version     int        `json:"version"`
}

// DrillPreview is what a drill of the plan's published version on a
// target involves.
type DrillPreview struct {
	Version int    `json:"version"`
	Hash    string `json:"hash"`
	// Problems are why it cannot start; empty when it can.
	Problems []string `json:"problems"`
	// Isolation lists what was checked to show the target is set apart.
	Isolation []string `json:"isolation"`
	// Restores are the backups the drill restores, onto the target.
	Restores []RestoreChoice `json:"restores"`
	// NotSent are notify steps a drill does not send.
	NotSent      []StepNote `json:"notSent"`
	Environments []string   `json:"environments"`
	CanDrill     bool       `json:"canDrill"`
	// ActiveDrill is a drill not over on this target's Server, when there
	// is one the person may see.
	ActiveDrill string `json:"activeDrill"`
	// Notes say what the drill target receives and runs: the repositories'
	// credentials, and whether the policies' variables and check hooks.
	Notes []string `json:"notes"`
	// NeedsSignIn says starting it needs a recent sign-in (it restores).
	NeedsSignIn bool `json:"needsSignIn"`
}

// DrillInput starts a drill of the plan's published version on a target.
type DrillInput struct {
	Version     int               `json:"version"`
	Hash        string            `json:"hash"`
	Target      string            `json:"target"`
	Environment string            `json:"environment"`
	Reason      string            `json:"reason"`
	Snapshots   map[string]string `json:"snapshots"`
}

// DrillCleanup is what a finished drill started, for CleanDrill.
type DrillCleanup struct {
	RunID  string
	Server string
	// User is the person the drill ran as, who stops what still runs.
	User  platform.User
	Steps []CleanStep
}

// CleanStep is one step's work: Ref as its executor wrote it.
type CleanStep struct {
	StepID, Title, Type, Ref string
}

// DrillResult is a service's measured times in one drill, against its
// objectives. Counted is false when the drill cannot show the service came
// back (a step skipped, failed or marked done by a person rather than by
// its own work, or nothing verified it); Why says which.
type DrillResult struct {
	RunID      string    `json:"runId"`
	PlanID     string    `json:"planId"`
	PlanName   string    `json:"planName"`
	Target     string    `json:"target"`
	Service    string    `json:"service"`
	Name       string    `json:"name"`
	Counted    bool      `json:"counted"`
	Why        string    `json:"why"`
	RTOMinutes int       `json:"rtoMinutes"`
	RTOSeconds *int64    `json:"rtoSeconds"`
	RTOWithin  *bool     `json:"rtoWithin"`
	RPOMinutes int       `json:"rpoMinutes"`
	RPOSeconds *int64    `json:"rpoSeconds"`
	RPOWithin  *bool     `json:"rpoWithin"`
	Method     string    `json:"method"`
	At         time.Time `json:"at"`
}

func (d *DrillResult) judge() {
	if d.RTOSeconds != nil && d.RTOMinutes > 0 {
		v := *d.RTOSeconds <= int64(d.RTOMinutes)*60
		d.RTOWithin = &v
	}
	if d.RPOSeconds != nil && d.RPOMinutes > 0 {
		v := *d.RPOSeconds <= int64(d.RPOMinutes)*60
		d.RPOWithin = &v
	}
}

// drillStepRefusal says why a step cannot be part of a drill, or "".
func drillStepRefusal(s Step, executors map[string]Executor) string {
	switch {
	case s.Cutover():
		return s.Title + ": it switches production traffic (DNS records, routes or a maintenance page), so it cannot be part of a drill"
	case !drillTypes[s.Type]:
		return s.Title + ": " + s.Type + " steps act on what their own definition names, which may be production, so they cannot be part of a drill"
	case s.IsDestructive():
		return s.Title + ": it overwrites or removes data, and destructive steps cannot be part of a drill"
	case drillExecuted[s.Type] && executors[s.Type] == nil:
		return s.Title + ": this edition cannot run " + s.Type + " steps in a drill"
	}
	return ""
}

// drillRefusals lists every step of the definition a drill cannot run.
func (m *Module) drillRefusals(d Definition) []string {
	out := []string{}
	for _, p := range d.steps() {
		if why := drillStepRefusal(p.Step, m.DrillExecutors); why != "" {
			out = append(out, why)
		}
	}
	return out
}

// drillTargetRow is a drill target as stored.
type drillTargetRow struct {
	ID, Name, ServerID  string
	Version             int
	Enabled             bool
	ApprovedBy          string
	CredentialsBy       string
	PolicyEnv           bool
	Kind                string
	CloudConnection     string
	CloudType           string
	CloudLocation       string
	CloudImage          string
	SandboxImage        string
	PrepareMinutes      int
	ReachCheck          bool
	ProductionEndpoints []string
	ProductionPorts     []int
	DrillCostCap        int64
	MonthlyCostCap      int64
}

func (m *Module) loadDrillTarget(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, t int64, id string) (drillTargetRow, error) {
	var r drillTargetRow
	err := q.QueryRow(ctx, `SELECT id::text,name,server_id,enabled,approved_by,credentials_by,policy_env,kind,cloud_connection,cloud_type,cloud_location,cloud_image,sandbox_image,prepare_minutes,
 reach_check,production_endpoints,production_ports,drill_cost_cap,monthly_cost_cap,version FROM recovery_drill_targets WHERE tenant_id=$1 AND id::text=$2`, t, id).Scan(
		&r.ID, &r.Name, &r.ServerID, &r.Enabled, &r.ApprovedBy, &r.CredentialsBy, &r.PolicyEnv, &r.Kind, &r.CloudConnection, &r.CloudType, &r.CloudLocation, &r.CloudImage, &r.SandboxImage, &r.PrepareMinutes,
		&r.ReachCheck, &r.ProductionEndpoints, &r.ProductionPorts, &r.DrillCostCap, &r.MonthlyCostCap, &r.Version)
	return r, err
}

// isolation shows the target is set apart now, or says why that cannot be
// shown: it lists what it checked. A definition, when given, must not name
// the target's Server either.
func (m *Module) isolation(ctx context.Context, t int64, targetID string, d *Definition) (drillTargetRow, []string, string) {
	checked := []string{}
	if !uuidLike.MatchString(targetID) {
		return drillTargetRow{}, checked, "Choose a drill target"
	}
	tg, err := m.loadDrillTarget(ctx, m.DB, t, targetID)
	if err != nil {
		return tg, checked, "The drill target is not found"
	}
	if !tg.Enabled {
		return tg, checked, "The drill target is turned off"
	}
	// Messages never name the Server: they reach people who may not see it.
	if tg.ApprovedBy == "" {
		return tg, checked, "No administrator has approved the drill target's Server for drills"
	}
	if tg.Kind == TargetCloud {
		// A new server for each drill, made for it alone: nothing else ran
		// there, no backup policy, plan or objective can name it yet.
		checked = append(checked, "An administrator, "+tg.ApprovedBy+", made the drill target")
		if m.Ephemeral == nil {
			return tg, checked, "Ephemeral cloud servers are not available in this edition"
		}
		name, problem, ok := m.Ephemeral.Connection(ctx, tg.CloudConnection)
		if !ok {
			return tg, checked, "The drill target's Cloud connection is gone"
		}
		if problem != "" {
			return tg, checked, problem
		}
		checked = append(checked, "Each drill gets a new server from Cloud connection "+name+", made for that drill alone and destroyed after it")
		return tg, checked, ""
	}
	checked = append(checked, "An administrator, "+tg.ApprovedBy+", made the Server a drill target")
	if m.DrillServer == nil {
		return tg, checked, "Drills are not available in this edition: it cannot show a Server is set apart"
	}
	_, tags, ok := m.DrillServer(ctx, tg.ServerID)
	if !ok {
		return tg, checked, "The drill target's Server is gone"
	}
	s, err := m.settings(ctx, m.DB, t)
	if err != nil {
		return tg, checked, "The Recovery settings could not be read, so isolation cannot be shown"
	}
	if !slices.Contains(tags, s.DrillTag) {
		return tg, checked, "The drill target's Server does not carry the drill tag " + s.DrillTag + ", so it cannot be shown to be set apart"
	}
	checked = append(checked, "The Server carries the drill tag "+s.DrillTag)
	if m.BackupSource != nil && m.BackupSource(ctx, tg.ServerID) {
		return tg, checked, "The drill target's Server is the source of a backup policy, so it holds data that is backed up as production and is not set apart"
	}
	if m.BackupSource != nil {
		checked = append(checked, "No backup policy backs it up")
	}
	// Facts older than two collection intervals cannot show what runs on
	// the Server now.
	f, err := m.facts(ctx, t)
	if err != nil || f.CollectedAt.IsZero() {
		return tg, checked, "Recovery's facts are not collected, so it cannot be shown that no protected service runs on the drill target"
	}
	if m.now().Sub(f.CollectedAt) > time.Duration(2*s.IntervalMinutes+5)*time.Minute {
		return tg, checked, "Recovery's facts are older than two collection intervals, so it cannot be shown what runs on the drill target now; collect them again"
	}
	objs, err := m.objectives(ctx, t)
	if err != nil {
		return tg, checked, "Recovery's objectives could not be read, so isolation cannot be shown"
	}
	keys := []string{"server:" + tg.ServerID}
	for _, sf := range f.Services {
		if sf.ServerID != tg.ServerID {
			continue
		}
		keys = append(keys, "service:"+sf.Key)
		// The Server is itself a service in Recovery's facts: it counts as
		// production once it has objectives. Anything else on it always does.
		if sf.Kind != "server" {
			return tg, checked, "A service Recovery protects runs on the drill target's Server, so it is not set apart"
		}
		if o, ok := objs[sf.Key]; ok && !o.Excluded && (o.RTOMinutes > 0 || o.RPOMinutes > 0) {
			return tg, checked, "The drill target's Server has recovery objectives: Recovery protects it as production, so it is not set apart"
		}
	}
	// No plan may name the Server or what runs on it, whether or not it is
	// the plan being drilled.
	var named bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM recovery_plans WHERE tenant_id=$1 AND archived_at IS NULL AND refs && $2::text[])`, t, keys).Scan(&named); err != nil {
		return tg, checked, "Recovery's plans could not be read, so isolation cannot be shown"
	}
	if named {
		return tg, checked, "A recovery plan names the drill target's Server or something on it, so it counts as production and is not set apart"
	}
	checked = append(checked, "Recovery's facts are fresh, no service Recovery protects runs on it, it has no recovery objectives and no plan names it")
	if d != nil {
		if slices.Contains(targets(*d), tg.ServerID) {
			return tg, checked, "A step of the plan names the drill target's Server as a Server it acts on, so the drill could not tell it apart from production"
		}
		checked = append(checked, "No step of the plan names it")
	}
	if tg.Kind == TargetDocker {
		if m.Sandbox == nil {
			return tg, checked, "Docker drill sandboxes are not available in this edition"
		}
		checked = append(checked, "Each drill also gets its own internal Docker network and sandbox container on the Server, which have no route out. Restore tests and probes still run on the host itself, not in the sandbox, so the host must be set apart as a Server target is")
	}
	return tg, checked, ""
}

// drillProblem is why a drill under way must stop: the person it runs as
// lost the right to run drills, it ran too long, or its target can no
// longer be shown to be set apart.
func (m *Module) drillProblem(ctx context.Context, t int64, run runRow) string {
	if _, ok := m.runner(ctx, run); !ok {
		why := "the person it runs as, " + run.StartedBy + ", can no longer run drills"
		if run.ScheduleID != "" {
			m.pauseSchedule(ctx, t, run.ScheduleID, "Paused: "+run.StartedBy+" can no longer run drills; save the schedule to run it as someone who can")
		}
		return why
	}
	if s, err := m.settings(ctx, m.DB, t); err == nil && run.StartedAt != nil && m.now().Sub(*run.StartedAt) > time.Duration(s.MaxDrillMinutes)*time.Minute {
		return fmt.Sprintf("it ran longer than the %d minutes the Recovery settings allow", s.MaxDrillMinutes)
	}
	tg, _, problem := m.isolation(ctx, t, run.DrillTarget, &run.def)
	if problem != "" {
		return strings.ToLower(problem[:1]) + problem[1:]
	}
	if probs := m.productionProblems(ctx, t, run.def, tg); len(probs) > 0 {
		return lowerFirst(probs[0])
	}
	if tg.Kind == TargetCloud {
		if run.DrillEnvState != envReady {
			return "its ephemeral cloud server is not up"
		}
		if why := m.accrue(ctx, t, &run, tg); why != "" {
			return why
		}
		return m.envProblem(ctx, run, tg)
	}
	if tg.ServerID != run.DrillServer {
		return "the drill target now names another Server than the one the drill started on"
	}
	return ""
}

// drillStepProblem checks, before a step of a drill starts, that the step
// may be part of a drill and the target is still set apart.
func (m *Module) drillStepProblem(ctx context.Context, t int64, run runRow, s Step) string {
	if why := drillStepRefusal(s, m.DrillExecutors); why != "" {
		return why
	}
	if p := m.drillProblem(ctx, t, run); p != "" {
		return s.Title + ": not started, " + p
	}
	if p := m.snapshotProblem(ctx, t, run, s); p != "" {
		return s.Title + ": not started, " + p
	}
	// A Docker drill's sandbox is read through the host's agent before
	// each step, not on every pass.
	if tg, err := m.loadDrillTarget(ctx, m.DB, t, run.DrillTarget); err == nil && tg.Kind == TargetDocker {
		if p := m.envProblem(ctx, run, tg); p != "" {
			return s.Title + ": not started, " + p
		}
	}
	return ""
}

// executorFor is the executor of a step type for the run: a drill uses
// the drill executors only.
func (m *Module) executorFor(run runRow, typ string) Executor {
	if run.Kind == kindDrill {
		return m.DrillExecutors[typ]
	}
	// Cutover and maintenance steps run through Recovery's own executor,
	// on live runs only: a drill never changes production traffic.
	if (typ == StepCutover || typ == StepMaintenance) && m.Cutover != nil {
		return cutoverExec{m}
	}
	return m.Executors[typ]
}

// mayWork reports whether the request's person may work the run: the
// Recovery run right, or for a drill the Recovery drill right.
func (m *Module) mayWork(r *http.Request, kind string) bool {
	if kind == kindDrill {
		return m.may(r, RightRun, RightDrill)
	}
	return m.may(r, RightRun)
}

// contextFor is what one person may see and use, outside a request (a
// scheduled drill).
func (m *Module) contextFor(ctx context.Context, t int64, u platform.User) (planContext, error) {
	f, _, err := m.loadFacts(ctx, t)
	if err != nil {
		return planContext{}, err
	}
	admin := u.Role == "admin"
	see := Seer{Admin: admin, Service: func(ServiceFacts) bool { return admin }, Protector: func(string, string) bool { return admin }}
	if m.Viewer != nil {
		see = m.Viewer(ctx, u)
	}
	return planContext{t: t, u: u, see: see, facts: f, fresh: true, rs: m.resolverFor(ctx, u, see, f)}, nil
}

// drillStartProblems lists why the person cannot drill the definition on
// the target now, and what isolation showed.
func (m *Module) drillStartProblems(ctx context.Context, pc planContext, d Definition, env, target string) ([]string, []string, drillTargetRow) {
	out := []string{}
	if _, err := d.values(env); err != nil {
		return []string{"Environment " + env + " is not in the plan"}, []string{}, drillTargetRow{}
	}
	if n := check(d, env, pc, false).Errors; n > 0 {
		out = append(out, fmt.Sprintf("The dry run finds %d errors in this environment", n))
	}
	if err := pc.rs.mayUseAll(d); err != nil {
		out = append(out, "You may not use everything this plan refers to: "+err.Error())
	}
	out = append(out, m.drillRefusals(d)...)
	tg, checked, problem := m.isolation(ctx, pc.t, target, &d)
	if problem != "" {
		out = append(out, problem)
	}
	out = append(out, m.productionProblems(ctx, pc.t, d, tg)...)
	// A Proxmox verify step does not run on the drill target: it restores
	// to the cluster the step names, which may be production.
	for _, p := range d.steps() {
		if p.Step.Type == StepVerify && p.Step.Probe == ProbeProxmox {
			checked = append(checked, p.Step.Title+": restores the backup on the Proxmox cluster the step names, not on the drill target; that cluster may be production. The temporary guest takes an ID from the drill range on the drill storage, never starts, is kept from starting on boot and from the network, and is removed after. Mark the integration production-only to keep drills off it")
		}
	}
	// A drill restore is a restore test on the target: it hands the target
	// the repository's credentials, so it needs the right to use each
	// backup policy and an administrator's confirmation for the target.
	for _, p := range d.steps() {
		if !p.Step.RestoresBackup() {
			continue
		}
		if st := pc.rs.state(Ref{"backup-policy", p.Step.Backup}); st.Level < 2 {
			out = append(out, p.Step.Title+": restoring it in a drill needs the right to use its backup policy")
		}
	}
	if problem == "" {
		probs, note := m.costStartProblems(ctx, pc.t, tg)
		out = append(out, probs...)
		if note != "" {
			checked = append(checked, note)
		}
	}
	if problem == "" && hasRestore(d) && tg.CredentialsBy == "" {
		out = append(out, "No administrator has confirmed that the drill target's Server may receive the backup repositories' credentials, which its restores need")
	}
	return out, checked, tg
}

// signInFor reports whether drilling the definition on the target needs a
// recent sign-in: it restores (the target receives the repositories'
// credentials), or the target makes a server or sandbox for the drill.
func (m *Module) signInFor(ctx context.Context, t int64, d Definition, target string) bool {
	if hasRestore(d) {
		return true
	}
	if !uuidLike.MatchString(target) {
		return false
	}
	tg, err := m.loadDrillTarget(ctx, m.DB, t, target)
	return err == nil && tg.Kind != TargetServer
}

// hasRestore reports whether a definition restores a backup.
func hasRestore(d Definition) bool {
	for _, p := range d.steps() {
		if p.Step.RestoresBackup() {
			return true
		}
	}
	return false
}

// activeDrill is a drill not over on the target's Server (one drill runs
// on a Server at a time, whichever target names it), when the person may
// see it.
func (m *Module) activeDrill(ctx context.Context, pc planContext, target string) string {
	var id string
	var refs []string
	_ = m.DB.QueryRow(ctx, `SELECT r.id::text,r.refs FROM recovery_runs r JOIN recovery_drill_targets g ON g.tenant_id=r.tenant_id AND g.id::text=$2
 WHERE r.tenant_id=$1 AND r.kind='drill' AND r.drill_server=g.server_id AND r.state=ANY($3) LIMIT 1`, pc.t, target, activeRunStates).Scan(&id, &refs)
	if id != "" && !pc.rs.visibleRefs(refsFrom(refs)) {
		return ""
	}
	return id
}

func notSent(d Definition) []StepNote {
	out := []StepNote{}
	for _, p := range d.steps() {
		if p.Step.Type == StepNotify {
			out = append(out, StepNote{StepID: p.Step.ID, Title: p.Step.Title, Note: "Not sent in a drill"})
		}
	}
	return out
}

func (m *Module) drillPreview(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery drills need the Recovery view right")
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
	q := r.URL.Query()
	out := DrillPreview{Problems: []string{}, Isolation: []string{}, Restores: []RestoreChoice{}, NotSent: []StepNote{}, Environments: []string{}, Notes: []string{}, CanDrill: m.may(r, RightDrill)}
	switch {
	case p.Archived:
		out.Problems = append(out.Problems, "Restore the plan before drilling it")
	case p.PublishedVersion == 0:
		out.Problems = append(out.Problems, "Publish the plan before drilling it")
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
		out.Version, out.Hash = p.PublishedVersion, hash
		out.Environments = envNames(d)
		out.NotSent = notSent(d)
		out.Restores = m.restoreChoices(ctx, pc.u, d)
		out.NeedsSignIn = m.signInFor(ctx, pc.t, d, q.Get("target"))
		for _, c := range out.Restores {
			if c.Problem != "" {
				out.Problems = append(out.Problems, c.Title+": "+c.Problem)
			}
		}
		probs, checked, tg := m.drillStartProblems(ctx, pc, d, q.Get("environment"), q.Get("target"))
		out.Problems = append(out.Problems, probs...)
		out.Isolation = checked
		if tg.ID != "" {
			if !tg.ReachCheck {
				out.Isolation = append(out.Isolation, "Network isolation is not checked: an administrator turned the check off for this target")
			} else if n := len(m.reachEndpoints(ctx, pc.t, tg, d, tg.ServerID)); n > 0 {
				out.Isolation = append(out.Isolation, fmt.Sprintf("Before its first step, the drill's Server must fail to reach %d production endpoints", n))
			} else {
				out.Problems = append(out.Problems, "No production endpoint is known to check network isolation against; list them on the drill target, or an administrator turns the check off")
			}
		}
	}
	if !out.CanDrill {
		out.Problems = append(out.Problems, "Starting drills needs the Recovery drill right")
	}
	if uuidLike.MatchString(q.Get("target")) {
		out.ActiveDrill = m.activeDrill(ctx, pc, q.Get("target"))
		if tg, err := m.loadDrillTarget(ctx, m.DB, pc.t, q.Get("target")); err == nil && len(out.Restores) > 0 {
			who := "No administrator has confirmed it may"
			if tg.CredentialsBy != "" {
				who = "An administrator, " + tg.CredentialsBy + ", confirmed it may"
			}
			out.Notes = append(out.Notes, "The drill target's Server receives the credentials of the backup repositories it restores from, to read them. "+who+".")
			if tg.PolicyEnv {
				out.Notes = append(out.Notes, "Restores there run the backup policies' variables and check hooks, as an administrator allowed for this target.")
			} else {
				out.Notes = append(out.Notes, "Restores there run without the backup policies' variables and check hooks: an administrator has not allowed them for this target.")
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) startDrill(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightDrill) {
		platform.Error(w, 403, "Starting drills needs the Recovery drill right")
		return
	}
	var in DrillInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason, in.Environment = strings.TrimSpace(in.Reason), strings.TrimSpace(in.Environment)
	switch {
	case in.Reason == "" || len(in.Reason) > 1000:
		platform.Error(w, 400, "Say why you run the drill, in up to 1000 characters")
		return
	case secretLike(in.Reason):
		platform.Error(w, 400, "The reason holds what looks like a secret")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not start the drill")
		return
	}
	p, ok := m.readPlan(w, r, pc)
	if !ok {
		return
	}
	// A drill that restores hands a Server the repositories' credentials:
	// that is a recent sign-in's decision.
	if d, _, err := m.published(r.Context(), pc.t, p); err == nil && m.signInFor(r.Context(), pc.t, d, in.Target) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	id, code, msg := m.launchDrill(r.Context(), pc, p, in, "", true)
	if code != 0 {
		platform.Error(w, code, msg)
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "recovery.drill.start", "recovery-run:"+id, "success", nil, map[string]any{"plan": p.ID, "version": p.PublishedVersion, "target": in.Target})
	run, err := m.loadRun(r.Context(), r, pc, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the drill")
		return
	}
	platform.JSON(w, 201, run)
}

// launchDrill starts a drill as pc's person: checked like a run (the
// published version, its signature, the dry run, what the person may use)
// and, for a drill, that every step may be part of one and that the target
// is set apart. review says the input names the version, hash and backups
// the person reviewed; a schedule takes the current ones. It answers the
// run's ID, or an HTTP code and why.
func (m *Module) launchDrill(ctx context.Context, pc planContext, p Plan, in DrillInput, scheduleID string, review bool) (string, int, string) {
	switch {
	case p.Archived:
		return "", 409, "Restore the plan before drilling it"
	case p.PublishedVersion == 0:
		return "", 409, "Publish the plan before drilling it"
	}
	d, hash, err := m.published(ctx, pc.t, p)
	if errors.Is(err, errTampered) {
		return "", 409, "The published version no longer matches what was published: it was changed in the database, so it cannot run"
	}
	if err != nil {
		return "", 500, "Could not start the drill"
	}
	if review && (in.Version != p.PublishedVersion || in.Hash != hash) {
		return "", 409, "The published version changed since you opened it; review it and start again"
	}
	probs, _, tg := m.drillStartProblems(ctx, pc, d, in.Environment, in.Target)
	if len(probs) > 0 {
		return "", 400, probs[0]
	}
	chosen := map[string]RestoreChoice{}
	for _, c := range m.restoreChoices(ctx, pc.u, d) {
		if c.Problem != "" {
			return "", 400, c.Title + ": " + c.Problem
		}
		if review && in.Snapshots[c.StepID] != c.Snapshot {
			return "", 409, "A different backup would be restored than the one you reviewed; review the drill again"
		}
		chosen[c.StepID] = c
	}
	s, err := m.settings(ctx, m.DB, pc.t)
	if err != nil {
		return "", 500, "Could not start the drill"
	}
	values, _ := d.values(in.Environment)
	vals, _ := json.Marshal(values)
	raw, _ := json.Marshal(d)
	id := platform.ID()
	now := m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", 500, "Could not start the drill"
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('recovery_runs:'||$1::bigint,0))`, pc.t); err != nil {
		return "", 500, "Could not start the drill"
	}
	var archived, enabled bool
	var published int
	var server string
	if err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL,published_version FROM recovery_plans WHERE tenant_id=$1 AND id::text=$2 FOR SHARE`, pc.t, p.ID).Scan(&archived, &published); err != nil {
		return "", 500, "Could not start the drill"
	}
	if archived || published != p.PublishedVersion {
		return "", 409, "The plan changed since you opened it; review it and start again"
	}
	// The target row is locked for the start: a second start on it waits,
	// then sees this drill.
	var version int
	if err := tx.QueryRow(ctx, `SELECT enabled,server_id,version FROM recovery_drill_targets WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, pc.t, tg.ID).Scan(&enabled, &server, &version); err != nil || !enabled || server != tg.ServerID || version != tg.Version {
		return "", 409, "The drill target changed since you opened it; review the drill again"
	}
	var active, onTarget int
	// A drill still removing the server or sandbox it made counts too.
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state=ANY($2)),
 count(*) FILTER (WHERE kind='drill' AND drill_target::text=$3 AND (state=ANY($2) OR (cleanup='pending' AND drill_env_state NOT IN ('','removed'))))
 FROM recovery_runs WHERE tenant_id=$1`, pc.t, activeRunStates, tg.ID).Scan(&active, &onTarget); err != nil {
		return "", 500, "Could not start the drill"
	}
	// With the target locked, its cost so far this month is read again.
	if probs, _ := m.costStartProblems(ctx, pc.t, tg); len(probs) > 0 {
		return "", 400, probs[0]
	}
	if onTarget > 0 {
		// One drill at a time on a target, whatever it is: a cloud target
		// would otherwise pay for a server per drill at once.
		return "", 409, "A drill already runs on this drill target; start this one when it ends"
	}
	server, envState, envKind, envConn := tg.ServerID, "", "", ""
	switch tg.Kind {
	case TargetCloud:
		server, envState, envKind, envConn = pendingServer(id), envPreparing, TargetCloud, tg.CloudConnection
	case TargetDocker:
		envState, envKind = envPreparing, TargetDocker
	}
	if active >= s.MaxActiveRuns {
		return "", 409, "As many runs are active as the Recovery settings allow; start the drill when one of them ends"
	}
	var schedule *string
	if scheduleID != "" {
		schedule = &scheduleID
	}
	// A drill never blocks a live run of the same plan: it is not
	// exclusive, and one drill at a time runs on a target.
	_, err = tx.Exec(ctx, `INSERT INTO recovery_runs(id,tenant_id,plan_id,plan_version,plan_name,definition,definition_hash,environment,vals,refs,state,exclusive,reason,break_glass,
 started_by,started_by_id,started_role,created_at,started_at,updated_at,kind,drill_target,drill_server,schedule_id,drill_env_state,drill_env_kind,drill_env_conn) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'running',false,$11,false,$12,$13,$14,$15,$15,$15,'drill',$16,$17,$18,$19,$20,$21)`,
		id, pc.t, p.ID, p.PublishedVersion, p.Name, raw, hash, in.Environment, vals, refKeys(d), in.Reason, pc.u.Username, pc.u.ID, pc.u.Role, now, tg.ID, server, schedule, envState, envKind, envConn)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		if pgErr.ConstraintName == "recovery_runs_one_drill_target" {
			return "", 409, "A drill already runs on this drill target; start this one when it ends"
		}
		return "", 409, "A drill already runs on this Server; start this one when it ends"
	}
	if err != nil {
		return "", 500, "Could not start the drill"
	}
	for i, st := range d.Stages {
		for j, step := range st.Steps {
			c := chosen[step.ID]
			var at *time.Time
			if c.Snapshot != "" && m.SnapshotTime != nil {
				if t, ok := m.SnapshotTime(ctx, c.Snapshot); ok {
					at = &t
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO recovery_run_steps(tenant_id,run_id,step_id,stage_index,step_index,type,rollback,state,snapshot,snapshot_label,snapshot_at) VALUES($1,$2,$3,$4,$5,$6,$7,'pending',$8,$9,$10)`,
				pc.t, id, step.ID, i, j, step.Type, st.Rollback, c.Snapshot, c.Label, at); err != nil {
				return "", 500, "Could not start the drill"
			}
		}
	}
	msg := fmt.Sprintf("%s started a drill of version %d on drill target %s. Reason: %s", pc.u.Username, p.PublishedVersion, tg.Name, in.Reason)
	if scheduleID != "" {
		msg = fmt.Sprintf("A schedule started a drill of version %d on drill target %s, as %s", p.PublishedVersion, tg.Name, pc.u.Username)
	}
	if err := m.event(ctx, tx, pc.t, id, pc.u.Username, pc.u.ID, "drill.started", "", msg); err != nil {
		return "", 500, "Could not start the drill"
	}
	if err := tx.Commit(ctx); err != nil {
		return "", 500, "Could not start the drill"
	}
	m.wakeEngine()
	m.publishRun(ctx)
	return id, 0, ""
}

// drillFinished records a finished drill's measured times and raises or
// resolves its alert.
func (m *Module) drillFinished(ctx context.Context, t int64, runID, to string) {
	var planID, target, server string
	var started *time.Time
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT plan_id::text,COALESCE(drill_target::text,''),drill_server,started_at,definition FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, runID).Scan(
		&planID, &target, &server, &started, &raw); err != nil {
		return
	}
	d, err := decodeDefinition(raw)
	if err != nil {
		return
	}
	byID, _, err := loadSteps(ctx, m.DB, t, runID)
	if err != nil {
		return
	}
	snapAt := map[string]time.Time{}
	rows, err := m.DB.Query(ctx, `SELECT step_id,snapshot_at FROM recovery_run_steps WHERE tenant_id=$1 AND run_id::text=$2 AND snapshot_at IS NOT NULL`, t, runID)
	if err == nil {
		for rows.Next() {
			var id string
			var at time.Time
			if rows.Scan(&id, &at) == nil {
				snapAt[id] = at
			}
		}
		rows.Close()
	}
	objs, _ := m.objectives(ctx, t)
	names := map[string]string{}
	if f, err := m.facts(ctx, t); err == nil {
		for _, s := range f.Services {
			names[s.Key] = s.Name
		}
	}
	// The results name the drill target, never its Server: they reach
	// people who may not see it.
	where := "the drill target"
	var tname string
	if m.DB.QueryRow(ctx, `SELECT name FROM recovery_drill_targets WHERE tenant_id=$1 AND id::text=$2`, t, target).Scan(&tname) == nil {
		where = "drill target " + tname
	}
	if started != nil {
		for _, res := range drillMeasure(d, byID, snapAt, objs, names, *started, where) {
			_, _ = m.DB.Exec(ctx, `INSERT INTO recovery_drill_results(tenant_id,run_id,service,name,counted,why,rto_minutes,rto_seconds,rpo_minutes,rpo_seconds,method,at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT DO NOTHING`, t, runID, res.Service, res.Name, res.Counted, res.Why, res.RTOMinutes, res.RTOSeconds, res.RPOMinutes, res.RPOSeconds, res.Method, m.now())
		}
	}
	key := alerts.RecoveryDrillFailed + ":" + planID
	if to == runSucceeded {
		if m.Resolve != nil {
			_ = m.Resolve(ctx, key, "A later drill of the plan succeeded")
		}
		return
	}
	if m.Raise != nil {
		_ = m.Raise(ctx, alerts.Event{Key: key, Type: alerts.RecoveryDrillFailed, Level: "warning", Title: "A recovery drill did not succeed",
			Message: "The drill ended " + runStateWords(to) + ". Open it to see which steps did not succeed", Details: map[string]string{"link": "#Recovery%20runs?run=" + runID}})
	}
	m.notify(ctx, t, Notice{Type: "recovery.drill.failed", Title: "A recovery drill did not succeed", Body: "Open the drill to see which steps did not succeed", RunID: runID})
}

// drillMeasure works out each service's measured times in a drill. A
// service counts only when every step naming it succeeded by its own work
// (a manual step by its person), and a restore test of it passed on its
// own to verify it (a check step only shows the agent answers); skipped steps, failed ones and steps
// a person marked done never count. RTO is the time from the drill's start
// until the last of its steps finished; RPO is how old the oldest backup
// it restored was when the drill started.
func drillMeasure(d Definition, rows map[string]*stepRow, snapAt map[string]time.Time, objs map[string]Objective, names map[string]string, started time.Time, where string) []DrillResult {
	type acc struct {
		steps    []Step
		why      string
		verified bool
		// checkOnly says a check step succeeded, which alone verifies
		// nothing.
		checkOnly bool
		last      time.Time
		oldest    time.Time
		labels    []string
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
				a = &acc{}
				seen[s.Service] = a
				order = append(order, s.Service)
			}
			a.steps = append(a.steps, s)
			r := rows[s.ID]
			switch {
			case a.why != "":
			case r == nil:
				a.why = s.Title + " has no record in the drill"
			case r.State == stSkipped:
				a.why = s.Title + " was skipped, and skipped steps never count"
			case r.State != stSucceeded:
				a.why = s.Title + " did not succeed (" + runStateWords(r.State) + ")"
			case s.Type != StepManual && r.DoneBy != "":
				a.why = s.Title + " was marked done by " + r.DoneBy + ", not shown done by its own work, so it is not verified"
			}
			if r == nil || r.State != stSucceeded {
				continue
			}
			// Only a restore test that passed shows the data came back: it
			// read every file back and ran the policy's checks on the restored
			// data. A check step in a drill only shows the drill target's
			// agent answers, which says nothing about the service.
			if (s.RestoresBackup() || s.Type == StepVerify) && r.DoneBy == "" {
				a.verified = true
			}
			if s.Type == StepCheck && r.DoneBy == "" {
				a.checkOnly = true
			}
			if r.FinishedAt != nil && r.FinishedAt.After(a.last) {
				a.last = *r.FinishedAt
			}
			if at, ok := snapAt[s.ID]; ok && s.RestoresBackup() {
				if a.oldest.IsZero() || at.Before(a.oldest) {
					a.oldest = at
				}
				a.labels = append(a.labels, r.SnapLabel)
			}
		}
	}
	out := []DrillResult{}
	for _, key := range order {
		a := seen[key]
		res := DrillResult{Service: key, Name: names[key], RTOMinutes: objs[key].RTOMinutes, RPOMinutes: objs[key].RPOMinutes}
		if a.why == "" && !a.verified && a.checkOnly {
			a.why = "Only a check that the drill target's agent answers succeeded; no restore test of the service passed, so nothing showed its data came back"
		}
		if a.why == "" && !a.verified {
			a.why = "No restore test of the service passed by its own work, so nothing showed its data came back"
		}
		if a.why == "" && a.last.IsZero() {
			a.why = "Its steps have no finish time"
		}
		if a.why != "" {
			res.Why = a.why
			res.Method = "Not counted: " + a.why + "."
			out = append(out, res)
			continue
		}
		res.Counted = true
		rto := int64(a.last.Sub(started).Seconds())
		res.RTOSeconds = &rto
		method := fmt.Sprintf("Measured in a drill on %s. RTO: from the drill's start until the last of the service's %d steps finished; every one succeeded by its own work, verified by a restore test that passed (every file read back and the policy's checks run on the restored data).", where, len(a.steps))
		if !a.oldest.IsZero() {
			rpo := int64(started.Sub(a.oldest).Seconds())
			if rpo < 0 {
				rpo = 0
			}
			res.RPOSeconds = &rpo
			method += " RPO: how old the backup restored (" + strings.Join(a.labels, ", ") + ") was when the drill started: the data a disaster at that moment would have lost."
		} else {
			method += " RPO: not measured, as no restore step of the service restored a backup with a known time."
		}
		res.Method = method
		res.judge()
		out = append(out, res)
	}
	return out
}

// cleanDrills cleans up finished drills, a few per pass.
func (m *Module) cleanDrills(ctx context.Context, t int64) error {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM recovery_runs WHERE tenant_id=$1 AND cleanup='pending' AND NOT (state=ANY($2)) ORDER BY updated_at LIMIT 20`, t, activeRunStates)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		m.cleanDrill(ctx, t, id)
	}
	return nil
}

// cleanDrill removes what a finished drill left on its target, once its
// work ended, and records honestly what could not be removed.
func (m *Module) cleanDrill(ctx context.Context, t int64, id string) {
	run, err := scanRunRow(m.DB.QueryRow(ctx, `SELECT `+runRowColumns+` FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, id))
	if err != nil {
		return
	}
	var finished *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT finished_at FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2`, t, id).Scan(&finished)
	_, list, err := loadSteps(ctx, m.DB, t, id)
	if err != nil {
		return
	}
	steps := stepsOf(run.def)
	c := DrillCleanup{RunID: id, Server: run.DrillServer, User: platform.User{ID: run.StartedByID, Username: run.StartedBy, Role: run.StartedRole}}
	for _, r := range list {
		if r.LooseRef != "" {
			m.pollLoose(ctx, t, run, steps[r.StepID], r)
		}
		ref := r.Ref
		if r.LooseRef != "" {
			ref = r.LooseRef
		}
		// Every attempt's work is looked at, not only the last one's.
		refs := slices.Clone(r.PastRefs)
		if ref != "" && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
		for _, x := range refs {
			c.Steps = append(c.Steps, CleanStep{StepID: r.StepID, Title: steps[r.StepID].Title, Type: r.Type, Ref: x})
		}
	}
	leftovers, done := []string{}, true
	if m.CleanDrill != nil && len(c.Steps) > 0 {
		leftovers, done = m.CleanDrill(ctx, c)
	}
	// Once the steps' work is cleaned up, or cleanup gave up on it after
	// the hour, what a cloud or Docker target made for the drill is
	// removed: a paid server is never left behind because a step's work
	// would not end.
	gaveUp := finished != nil && m.now().Sub(*finished) >= cleanupGiveUp
	if !done && !gaveUp {
		_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET updated_at=clock_timestamp() WHERE tenant_id=$1 AND id::text=$2`, t, id)
		return
	}
	if !done {
		leftovers = append(leftovers, "Work the drill started was still running an hour after it ended: check the drill target")
	}
	if run.DrillEnvState != "" && run.DrillEnvState != envRemoved {
		tg, _ := m.loadDrillTarget(ctx, m.DB, t, run.DrillTarget)
		left, envDone := m.removeEnv(ctx, t, run, tg)
		if !envDone {
			if gaveUp {
				// It keeps being removed, every pass, past the hour; the
				// drill stays in cleanup and an alert names the server.
				m.envLeftover(ctx, t, run, left)
			}
			_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET updated_at=clock_timestamp() WHERE tenant_id=$1 AND id::text=$2`, t, id)
			return
		}
		if left != "" {
			leftovers = append(leftovers, left)
		}
		if m.Resolve != nil {
			_ = m.Resolve(ctx, envAlertKey(id), "The drill's server or sandbox is gone")
		}
	}
	state := cleanupCleaned
	if len(leftovers) > 0 {
		state = cleanupLeftovers
	}
	raw, _ := json.Marshal(leftovers)
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_runs SET cleanup=$3,leftovers=$4,version=version+1,updated_at=$5 WHERE tenant_id=$1 AND id::text=$2 AND cleanup='pending'`, t, id, state, raw, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	msg := "Cleaned up: nothing the drill made is left on the drill target"
	if len(leftovers) > 0 {
		msg = "Cleaned up, but some of what the drill made is left: " + strings.Join(leftovers, "; ")
	}
	_ = m.event(ctx, m.DB, t, id, systemActor, "", "drill.cleanup", "", msg)
	key := alerts.RecoveryDrillFailed + ":target:" + run.DrillTarget
	if len(leftovers) > 0 {
		if m.Raise != nil {
			_ = m.Raise(ctx, alerts.Event{Key: key, Type: alerts.RecoveryDrillFailed, Level: "warning", Title: "A recovery drill left something on its drill target",
				Message: "Open the drill to see what was left and remove it", Details: map[string]string{"link": "#Recovery%20runs?run=" + id}})
		}
		m.notify(ctx, t, Notice{Type: "recovery.drill.leftovers", Title: "A recovery drill left something on its drill target", Body: "Open the drill to see what was left", RunID: id})
	} else if m.Resolve != nil {
		_ = m.Resolve(ctx, key, "A later drill on the target was cleaned up completely")
	}
	m.publishRun(ctx)
}

// pauseSchedule turns a schedule off, saying why.
func (m *Module) pauseSchedule(ctx context.Context, t int64, id, why string) {
	tag, err := m.DB.Exec(ctx, `UPDATE recovery_drill_schedules SET enabled=false,paused_reason=$3,version=version+1,updated_at=$4 WHERE tenant_id=$1 AND id::text=$2 AND enabled`, t, id, clip(why, 1000), m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: systemActor, Action: "recovery.drill.schedule.pause", Resource: "recovery-drill-schedule:" + id, Outcome: "success", Category: "change",
		Details: map[string]any{"reason": why}})
	m.notify(ctx, t, Notice{Type: "recovery.drill.paused", Title: "A recovery drill schedule was paused", Body: "Open Recovery Drills to see why"})
	m.publishDrills(ctx)
}

func (m *Module) publishDrills(ctx context.Context) {
	if m.Publish != nil {
		m.Publish(ctx, "/recovery/drills")
	}
}

// dueDrills starts the drills of due schedules, as the person each runs
// as, checked again now: a schedule whose person lost their account or the
// right to run drills, or whose drill cannot start, is paused with why.
func (m *Module) dueDrills(ctx context.Context, t int64) error {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM recovery_drill_schedules WHERE tenant_id=$1 AND enabled AND next_at<=$2 ORDER BY next_at LIMIT 10`, t, m.now())
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		m.dueDrill(ctx, t, id)
	}
	return nil
}

func (m *Module) dueDrill(ctx context.Context, t int64, id string) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	var sc DrillSchedule
	var role, userID string
	err = tx.QueryRow(ctx, `SELECT id::text,plan_id::text,target_id::text,environment,every_days,run_as,run_as_id,run_as_role FROM recovery_drill_schedules
 WHERE tenant_id=$1 AND id::text=$2 AND enabled AND next_at<=$3 FOR UPDATE SKIP LOCKED`, t, id, m.now()).Scan(&sc.ID, &sc.PlanID, &sc.TargetID, &sc.Environment, &sc.EveryDays, &sc.RunAs, &userID, &role)
	if err != nil {
		return
	}
	// The next time is set first, so a Core that stops here never starts
	// the same drill twice.
	if _, err := tx.Exec(ctx, `UPDATE recovery_drill_schedules SET next_at=$3 WHERE tenant_id=$1 AND id::text=$2`, t, id, m.now().Add(time.Duration(sc.EveryDays)*24*time.Hour)); err != nil {
		return
	}
	if err := tx.Commit(ctx); err != nil {
		return
	}
	u := platform.User{ID: userID, Username: sc.RunAs, Role: role}
	if m.UserNow != nil {
		now, ok := m.UserNow(ctx, userID)
		if !ok {
			m.pauseSchedule(ctx, t, id, "Paused: "+sc.RunAs+", the person it runs as, is no longer active; save it to run it as you")
			return
		}
		u.Role = lowerRole(role, now.Role)
	}
	if u.Role != "admin" && (m.HasRight == nil || !m.HasRight(ctx, userID, RightDrill)) {
		m.pauseSchedule(ctx, t, id, "Paused: "+sc.RunAs+", the person it runs as, no longer holds the Recovery drill right; save it to run it as you")
		return
	}
	pc, err := m.contextFor(ctx, t, u)
	if err != nil {
		return
	}
	p, err := loadPlan(ctx, m.DB, t, sc.PlanID, false)
	if err != nil {
		m.pauseSchedule(ctx, t, id, "Paused: its plan is not found")
		return
	}
	m.settle(ctx, t, &p)
	if !pc.rs.visiblePlan(p) {
		m.pauseSchedule(ctx, t, id, "Paused: "+sc.RunAs+" may no longer see its plan")
		return
	}
	run, code, msg := m.launchDrill(ctx, pc, p, DrillInput{Target: sc.TargetID, Environment: sc.Environment, Reason: fmt.Sprintf("Scheduled drill, every %d days", sc.EveryDays)}, id, false)
	switch {
	case code == 409 && strings.HasPrefix(msg, "A drill already runs"), code == 409 && strings.HasPrefix(msg, "As many runs"):
		// Busy now: it waits for its next time.
		return
	case code != 0:
		m.pauseSchedule(ctx, t, id, "Paused: its drill could not start: "+msg)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE recovery_drill_schedules SET last_run=$3 WHERE tenant_id=$1 AND id::text=$2`, t, id, run)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "recovery.drill.start", Resource: "recovery-run:" + run, Outcome: "success",
		Category: "execution", Details: map[string]any{"plan": p.ID, "target": sc.TargetID, "schedule": id}})
	m.publishDrills(ctx)
}

// --- Drill targets ---

func (m *Module) listDrillTargets(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery drills need the Recovery view right")
		return
	}
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,server_id,enabled,approved_by,approved_at,credentials_by,credentials_at,policy_env,created_by,created_at,updated_by,updated_at,version,
 kind,cloud_connection,cloud_type,cloud_location,cloud_image,sandbox_image,prepare_minutes,reach_check,production_endpoints,production_ports,
 drill_cost_cap,monthly_cost_cap FROM recovery_drill_targets WHERE tenant_id=$1 ORDER BY name`, t)
	if err != nil {
		platform.Error(w, 500, "Could not load the drill targets")
		return
	}
	out := []DrillTarget{}
	for rows.Next() {
		var d DrillTarget
		var drillCap, monthCap int64
		if err := rows.Scan(&d.ID, &d.Name, &d.ServerID, &d.Enabled, &d.ApprovedBy, &d.ApprovedAt, &d.CredentialsBy, &d.CredentialsAt, &d.PolicyEnv,
			&d.CreatedBy, &d.CreatedAt, &d.UpdatedBy, &d.UpdatedAt, &d.Version,
			&d.Kind, &d.CloudConnection, &d.CloudType, &d.CloudLocation, &d.CloudImage, &d.SandboxImage, &d.PrepareMinutes, &d.ReachCheck, &d.ProductionEndpoints, &d.ProductionPorts, &drillCap, &monthCap); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load the drill targets")
			return
		}
		if d.Kind == TargetCloud {
			d.DrillCostCap, d.MonthlyCostCap = formatMicros(drillCap), formatMicros(monthCap)
		}
		// Where production listens is for administrators only.
		if !isAdmin(r) {
			d.ProductionEndpoints, d.ProductionPorts = []string{}, []int{}
		}
		out = append(out, d)
	}
	rows.Close()
	u := realUser(r)
	for i := range out {
		if out[i].Kind == TargetCloud && m.Ephemeral != nil {
			out[i].ConnectionName, _, _ = m.Ephemeral.Connection(ctx, out[i].CloudConnection)
			if out[i].Kind == TargetCloud {
				_, out[i].Currency, _ = m.Ephemeral.Price(ctx, out[i].CloudConnection, out[i].CloudType, out[i].CloudLocation)
				out[i].MonthCost = formatMicros(m.monthCost(ctx, t, out[i].ID, ""))
			}
		}
		// A Server the person may not see is not named or identified.
		seen := isAdmin(r)
		switch {
		case out[i].ServerID == "":
			// A cloud target names no Server.
		case m.Items != nil:
			if it, ok := m.Items(ctx, u, "server", out[i].ServerID); ok && it.Level >= 1 {
				out[i].ServerName, seen = it.Name, true
			}
		case isAdmin(r) && m.DrillServer != nil:
			out[i].ServerName, _, _ = m.DrillServer(ctx, out[i].ServerID)
		}
		if !seen {
			out[i].ServerID = ""
		}
		_, _, problem := m.isolation(ctx, t, out[i].ID, nil)
		out[i].Isolated, out[i].Problem = problem == "", problem
	}
	s, _ := m.settings(ctx, m.DB, t)
	kinds := []string{TargetServer}
	connections := []CatalogEntry{}
	if m.Ephemeral != nil {
		kinds = append(kinds, TargetCloud)
		if isAdmin(r) {
			connections = m.Ephemeral.Connections(ctx)
		}
	}
	if m.Sandbox != nil {
		kinds = append(kinds, TargetDocker)
	}
	platform.JSON(w, 200, map[string]any{"targets": out, "drillTag": s.DrillTag, "canManage": isAdmin(r), "canDrill": m.may(r, RightDrill), "kinds": kinds, "connections": connections})
}

// saveDrillTarget makes a Server a drill target, or changes one. Only an
// administrator does: it decides which Server drills may restore backups
// onto, and whether that Server may receive the repositories' credentials
// and run the policies' variables and check hooks. Each is recorded with
// who and when.
func (m *Module) saveDrillTarget(w http.ResponseWriter, r *http.Request) {
	if !isAdmin(r) {
		platform.Error(w, 403, "Only an administrator makes a Server a drill target")
		return
	}
	var in DrillTargetInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.ServerID = strings.TrimSpace(in.Name), strings.TrimSpace(in.ServerID)
	if in.Name == "" || len(in.Name) > 100 {
		platform.Error(w, 400, "Name the drill target in 1 to 100 characters")
		return
	}
	ctx := r.Context()
	t := int64(tenant.Of(ctx))
	u := realUser(r)
	if why := m.checkTargetKind(ctx, &in); why != "" {
		platform.Error(w, 400, why)
		return
	}
	if why := checkReachSettings(&in); why != "" {
		platform.Error(w, 400, why)
		return
	}
	reach := in.ReachCheck == nil || *in.ReachCheck
	if in.Kind != TargetCloud {
		if !uuidLike.MatchString(in.ServerID) || m.DrillServer == nil {
			platform.Error(w, 400, "Choose a Server")
			return
		}
		name, tags, ok := m.DrillServer(ctx, in.ServerID)
		if !ok {
			platform.Error(w, 400, "Choose a Server")
			return
		}
		s, err := m.settings(ctx, m.DB, t)
		if err != nil {
			platform.Error(w, 500, "Could not save the drill target")
			return
		}
		if in.Enabled && !slices.Contains(tags, s.DrillTag) {
			platform.Error(w, 400, "Tag "+name+" with "+s.DrillTag+" first: only a Server with the drill tag can be a drill target")
			return
		}
		if in.Enabled && m.BackupSource != nil && m.BackupSource(ctx, in.ServerID) {
			platform.Error(w, 400, name+" is the source of a backup policy: it holds production data, so it cannot be a drill target")
			return
		}
	}
	// A credential confirmation names the Server it was given for; moving
	// the target to another Server needs it again.
	var oldServer, credBy string
	var credAt *time.Time
	id := r.PathValue("id")
	if id != "" {
		if !uuidLike.MatchString(id) {
			platform.Error(w, 404, "Drill target not found")
			return
		}
		if err := m.DB.QueryRow(ctx, `SELECT server_id,credentials_by,credentials_at FROM recovery_drill_targets WHERE tenant_id=$1 AND id::text=$2`, t, id).Scan(&oldServer, &credBy, &credAt); err != nil {
			platform.Error(w, 404, "Drill target not found")
			return
		}
	}
	// A save that weakens isolation needs a recent sign-in.
	var old *drillTargetRow
	if id != "" {
		if tg, err := m.loadDrillTarget(ctx, m.DB, t, id); err == nil {
			old = &tg
		}
	}
	if weakensIsolation(old, in, reach) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	now := m.now()
	switch {
	case !in.ReceivesCredentials:
		credBy, credAt = "", nil
	case oldServer != in.ServerID || credBy == "":
		credBy, credAt = u.Username, &now
	}
	var err2 error
	if id == "" {
		id = platform.ID()
		_, err2 = m.DB.Exec(ctx, `INSERT INTO recovery_drill_targets(id,tenant_id,name,server_id,enabled,approved_by,approved_at,credentials_by,credentials_at,policy_env,created_by,updated_by,
 kind,cloud_connection,cloud_type,cloud_location,cloud_image,sandbox_image,prepare_minutes,reach_check,production_endpoints,production_ports,drill_cost_cap,monthly_cost_cap)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$6,$6,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`, id, t, in.Name, in.ServerID, in.Enabled, u.Username, now, credBy, credAt, in.PolicyEnv,
			in.Kind, in.CloudConnection, in.CloudType, in.CloudLocation, in.CloudImage, in.SandboxImage, in.PrepareMinutes, reach, in.ProductionEndpoints, in.ProductionPorts, in.drillCap, in.monthCap)
	} else {
		var tag pgconn.CommandTag
		tag, err2 = m.DB.Exec(ctx, `UPDATE recovery_drill_targets SET name=$3,server_id=$4,enabled=$5,approved_by=$6,approved_at=$7,credentials_by=$8,credentials_at=$9,policy_env=$10,
 kind=$12,cloud_connection=$13,cloud_type=$14,cloud_location=$15,cloud_image=$16,sandbox_image=$17,prepare_minutes=$18,
 reach_check=$19,production_endpoints=$20,production_ports=$21,drill_cost_cap=$22,monthly_cost_cap=$23,
 updated_by=$6,updated_at=now(),version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$11`,
			t, id, in.Name, in.ServerID, in.Enabled, u.Username, now, credBy, credAt, in.PolicyEnv, in.Version,
			in.Kind, in.CloudConnection, in.CloudType, in.CloudLocation, in.CloudImage, in.SandboxImage, in.PrepareMinutes, reach, in.ProductionEndpoints, in.ProductionPorts, in.drillCap, in.monthCap)
		if err2 == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone else changed the drill target, or it is gone; reload and try again")
			return
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err2, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "Another drill target has this name")
		return
	}
	if err2 != nil {
		platform.Error(w, 500, "Could not save the drill target")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "recovery.drill.target.save", "recovery-drill-target:"+id, "success", nil,
		map[string]any{"name": in.Name, "server": in.ServerID, "enabled": in.Enabled, "receivesCredentials": credBy != "", "policyEnv": in.PolicyEnv,
			"kind": in.Kind, "cloudConnection": in.CloudConnection, "cloudType": in.CloudType, "cloudLocation": in.CloudLocation, "cloudImage": in.CloudImage, "sandboxImage": in.SandboxImage, "prepareMinutes": in.PrepareMinutes,
			"reachCheck": reach, "productionEndpoints": in.ProductionEndpoints, "productionPorts": in.ProductionPorts,
			"drillCostCap": formatMicros(in.drillCap), "monthlyCostCap": formatMicros(in.monthCap)})
	m.publishDrills(ctx)
	platform.JSON(w, 200, map[string]string{"id": id})
}

// --- Drill schedules ---

func (m *Module) listDrillSchedules(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery drills need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the drill schedules")
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.plan_id::text,s.target_id::text,g.name,s.environment,s.every_days,s.next_at,s.enabled,s.paused_reason,s.run_as,COALESCE(s.last_run::text,''),
 s.updated_by,s.updated_at,s.version FROM recovery_drill_schedules s JOIN recovery_drill_targets g ON g.tenant_id=s.tenant_id AND g.id=s.target_id WHERE s.tenant_id=$1 ORDER BY s.next_at`, pc.t)
	if err != nil {
		platform.Error(w, 500, "Could not load the drill schedules")
		return
	}
	list := []DrillSchedule{}
	for rows.Next() {
		var s DrillSchedule
		if err := rows.Scan(&s.ID, &s.PlanID, &s.TargetID, &s.TargetName, &s.Environment, &s.EveryDays, &s.NextAt, &s.Enabled, &s.PausedReason, &s.RunAs, &s.LastRun,
			&s.UpdatedBy, &s.UpdatedAt, &s.Version); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load the drill schedules")
			return
		}
		list = append(list, s)
	}
	rows.Close()
	out := []DrillSchedule{}
	for _, s := range list {
		p, err := loadPlan(ctx, m.DB, pc.t, s.PlanID, false)
		if err != nil || !pc.rs.visiblePlan(p) {
			continue
		}
		s.PlanName = p.Name
		out = append(out, s)
	}
	platform.JSON(w, 200, map[string]any{"schedules": out, "canSchedule": m.may(r, RightDrill)})
}

func (m *Module) saveDrillSchedule(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightDrill) {
		platform.Error(w, 403, "Drill schedules need the Recovery drill right: a schedule runs as the person who saves it")
		return
	}
	var in DrillScheduleInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Environment = strings.TrimSpace(in.Environment)
	if in.EveryDays < 1 || in.EveryDays > 366 {
		platform.Error(w, 400, "Run the drill every 1 to 366 days")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not save the drill schedule")
		return
	}
	ctx := r.Context()
	if !uuidLike.MatchString(in.PlanID) {
		platform.Error(w, 400, "Choose a plan")
		return
	}
	p, err := loadPlan(ctx, m.DB, pc.t, in.PlanID, false)
	if err != nil || !pc.rs.visiblePlan(p) {
		platform.Error(w, 400, "Choose a plan")
		return
	}
	if in.Enabled {
		// What the drill would refuse now is refused when saving.
		if p.Archived || p.PublishedVersion == 0 {
			platform.Error(w, 400, "Publish the plan before scheduling drills of it")
			return
		}
		d, _, err := m.published(ctx, pc.t, p)
		if err != nil {
			platform.Error(w, 400, "The plan's published version cannot be read")
			return
		}
		if probs, _, _ := m.drillStartProblems(ctx, pc, d, in.Environment, in.TargetID); len(probs) > 0 {
			platform.Error(w, 400, probs[0])
			return
		}
	} else if _, err := m.loadDrillTarget(ctx, m.DB, pc.t, in.TargetID); err != nil {
		platform.Error(w, 400, "Choose a drill target")
		return
	}
	// Changing a schedule needs sight of the plan it drills now, not only
	// of the one it is changed to.
	if id := r.PathValue("id"); id != "" {
		var old string
		if !uuidLike.MatchString(id) || m.DB.QueryRow(ctx, `SELECT plan_id::text FROM recovery_drill_schedules WHERE tenant_id=$1 AND id::text=$2`, pc.t, id).Scan(&old) != nil {
			platform.Error(w, 404, "Drill schedule not found")
			return
		}
		if op, err := loadPlan(ctx, m.DB, pc.t, old, false); err != nil || !pc.rs.visiblePlan(op) {
			platform.Error(w, 404, "Drill schedule not found")
			return
		}
	}
	// A schedule that restores runs restores as its person later, so saving
	// it is a recent sign-in's decision.
	if in.Enabled {
		if d, _, err := m.published(ctx, pc.t, p); err == nil && m.signInFor(ctx, pc.t, d, in.TargetID) && m.StepUp != nil && !m.StepUp(w, r) {
			return
		}
	}
	next := m.now().Add(time.Duration(in.EveryDays) * 24 * time.Hour)
	if in.NextAt != nil {
		if in.NextAt.Before(m.now().Add(-time.Minute)) || in.NextAt.After(m.now().AddDate(1, 0, 0)) {
			platform.Error(w, 400, "Choose a first drill between now and a year from now")
			return
		}
		next = *in.NextAt
	}
	id := r.PathValue("id")
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(ctx, `INSERT INTO recovery_drill_schedules(id,tenant_id,plan_id,target_id,environment,every_days,next_at,enabled,run_as,run_as_id,run_as_role,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$9)`, id, pc.t, in.PlanID, in.TargetID, in.Environment, in.EveryDays, next, in.Enabled, pc.u.Username, pc.u.ID, pc.u.Role)
	} else {
		if !uuidLike.MatchString(id) {
			platform.Error(w, 404, "Drill schedule not found")
			return
		}
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(ctx, `UPDATE recovery_drill_schedules SET plan_id=$3,target_id=$4,environment=$5,every_days=$6,next_at=$7,enabled=$8,paused_reason='',run_as=$9,run_as_id=$10,run_as_role=$11,
 updated_by=$9,updated_at=now(),version=version+1 WHERE tenant_id=$1 AND id::text=$2 AND version=$12`, pc.t, id, in.PlanID, in.TargetID, in.Environment, in.EveryDays, next, in.Enabled,
			pc.u.Username, pc.u.ID, pc.u.Role, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone else changed the drill schedule, or it is gone; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the drill schedule")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "recovery.drill.schedule.save", "recovery-drill-schedule:"+id, "success", nil, map[string]any{"plan": in.PlanID, "target": in.TargetID, "everyDays": in.EveryDays, "enabled": in.Enabled, "runAs": pc.u.Username})
	m.publishDrills(ctx)
	platform.JSON(w, 200, map[string]string{"id": id})
}

// --- Results ---

func (m *Module) drillResults(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery drills need the Recovery view right")
		return
	}
	pc, err := m.planContext(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the drill results")
		return
	}
	q := r.URL.Query()
	plan := q.Get("plan")
	if plan != "" && !uuidLike.MatchString(plan) {
		platform.Error(w, 400, "The plan ID is not valid")
		return
	}
	limit := 200
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n >= 1 && n <= 500 {
		limit = n
	}
	ctx := r.Context()
	hidden, err := m.hiddenRefs(ctx, pc)
	if err != nil {
		platform.Error(w, 500, "Could not load the drill results")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT d.run_id::text,r.plan_id::text,r.plan_name,COALESCE(g.name,''),d.service,d.name,d.counted,d.why,d.rto_minutes,d.rto_seconds,d.rpo_minutes,d.rpo_seconds,d.method,d.at
 FROM recovery_drill_results d JOIN recovery_runs r ON r.tenant_id=d.tenant_id AND r.id=d.run_id LEFT JOIN recovery_drill_targets g ON g.tenant_id=r.tenant_id AND g.id=r.drill_target
 WHERE d.tenant_id=$1 AND ($2='' OR r.plan_id::text=$2) AND NOT (r.refs && $3::text[]) ORDER BY d.at DESC,d.run_id,d.service LIMIT $4`, pc.t, plan, hidden, limit)
	if err != nil {
		platform.Error(w, 500, "Could not load the drill results")
		return
	}
	defer rows.Close()
	out := []DrillResult{}
	for rows.Next() {
		var d DrillResult
		if err := rows.Scan(&d.RunID, &d.PlanID, &d.PlanName, &d.Target, &d.Service, &d.Name, &d.Counted, &d.Why, &d.RTOMinutes, &d.RTOSeconds, &d.RPOMinutes, &d.RPOSeconds, &d.Method, &d.At); err != nil {
			platform.Error(w, 500, "Could not load the drill results")
			return
		}
		d.judge()
		out = append(out, d)
	}
	platform.JSON(w, 200, map[string]any{"results": out})
}

// drillResultsOf reads one drill's results, for its run view.
func (m *Module) drillResultsOf(ctx context.Context, t int64, runID string) []DrillResult {
	out := []DrillResult{}
	rows, err := m.DB.Query(ctx, `SELECT service,name,counted,why,rto_minutes,rto_seconds,rpo_minutes,rpo_seconds,method,at FROM recovery_drill_results WHERE tenant_id=$1 AND run_id::text=$2 ORDER BY service`, t, runID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		d := DrillResult{RunID: runID}
		if rows.Scan(&d.Service, &d.Name, &d.Counted, &d.Why, &d.RTOMinutes, &d.RTOSeconds, &d.RPOMinutes, &d.RPOSeconds, &d.Method, &d.At) == nil {
			d.judge()
			out = append(out, d)
		}
	}
	return out
}

// NoAI is the answer to an AI client or the assistant that tries to start,
// approve or decide a recovery run or drill: only people do that.
const NoAI = "AI clients and the assistant cannot start, approve or decide recovery runs or drills"

// noAI refuses a run or drill route to AI clients and the assistant, whatever
// rights their person holds.
func noAI(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ai := platform.AIPrincipalFrom(r.Context()); ai {
			platform.Error(w, 403, NoAI)
			return
		}
		h(w, r)
	}
}

// weakensIsolation reports whether saving in over old (nil when new)
// takes away from what keeps drills apart from production or bounds their
// cost: the reach check turned off, endpoints or ports taken off, a higher
// cost cap, or another kind.
func weakensIsolation(old *drillTargetRow, in DrillTargetInput, reach bool) bool {
	if old == nil {
		return !reach
	}
	if old.Kind != in.Kind || old.ReachCheck && !reach || in.drillCap > old.DrillCostCap || in.monthCap > old.MonthlyCostCap {
		return true
	}
	for _, e := range old.ProductionEndpoints {
		if !slices.Contains(in.ProductionEndpoints, e) {
			return true
		}
	}
	for _, p := range old.ProductionPorts {
		if !slices.Contains(in.ProductionPorts, p) {
			return true
		}
	}
	return false
}
