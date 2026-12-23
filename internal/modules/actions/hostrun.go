package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// A host run is one run of a script placed on Server hosts: it resolves
// the Action's targets to agent-managed Servers when it starts, and one
// coordinator execution (action.host) reaches at most hostParallel of them
// at once, holding the lease action-host:<action>:<server> on each, so an
// Action runs once at a time on a Server. A Server whose agent does not
// report host-scripts is skipped; one that is offline is waited for up to
// hostWait, then recorded as offline. Nothing is caught up or replayed:
// a run Core loses (a restart) is marked interrupted.

const hostSchema = `
CREATE TABLE IF NOT EXISTS action_host_runs (
 id uuid PRIMARY KEY, action_id uuid NOT NULL, workspace_id uuid NOT NULL, name text NOT NULL, version integer NOT NULL, test boolean NOT NULL DEFAULT false,
 runtime text NOT NULL, interpreter text NOT NULL, run_as text NOT NULL, timeout_seconds integer NOT NULL,
 script text NOT NULL, env text NOT NULL, script_sha256 text NOT NULL, digest text NOT NULL,
 trigger text NOT NULL, origin text NOT NULL DEFAULT 'manual', state text NOT NULL, waived boolean NOT NULL DEFAULT false,
 targets jsonb NOT NULL DEFAULT '{}', approvers jsonb NOT NULL DEFAULT '[]', allow_starter boolean NOT NULL DEFAULT false, approval_id uuid, approved_by text NOT NULL DEFAULT '',
 job_id uuid, error text NOT NULL DEFAULT '', actor_id uuid NOT NULL, actor text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz, finished_at timestamptz
);
CREATE INDEX IF NOT EXISTS action_host_runs_action ON action_host_runs(action_id, created_at DESC);
CREATE TABLE IF NOT EXISTS action_host_targets (
 run_id uuid NOT NULL REFERENCES action_host_runs(id) ON DELETE CASCADE, environment_id uuid NOT NULL, server text NOT NULL, position integer NOT NULL,
 status text NOT NULL, reason text NOT NULL DEFAULT '', exit_code integer, timed_out boolean NOT NULL DEFAULT false, duration_ms bigint,
 output text NOT NULL DEFAULT '', truncated boolean NOT NULL DEFAULT false, bytes bigint NOT NULL DEFAULT 0, runner text NOT NULL DEFAULT '',
 started_at timestamptz, finished_at timestamptz, PRIMARY KEY(run_id, environment_id)
);
` + hostWaiverSchema

// HostAgentState is what Core knows about a Server's agent.
type HostAgentState struct {
	Agent, Online, Enabled, Container, Personal bool
}

// HostAgents reaches Servers' agents for host runs.
type HostAgents struct {
	State func(ctx context.Context, serverID string) HostAgentState
	Run   func(ctx context.Context, serverID string, spec agentprotocol.HostScript, event func(agentprotocol.HostScriptEvent)) error
}

// HostMember is a Server a Fleet group or an ID resolves to.
type HostMember struct {
	ID, Name, Kind string
}

// HostRun is one run of a script on Server hosts.
type HostRun struct {
	ID          string `json:"id"`
	ActionID    string `json:"actionId"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	Test        bool   `json:"test"`
	Interpreter string `json:"interpreter"`
	RunAs       string `json:"runAs"`
	// ScriptSHA256 is the SHA-256 of the script's source, as deployed.
	ScriptSHA256   string `json:"scriptSha256"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
	// Trigger is manual, test, schedule, step (a Procedure step or Flow
	// node) or automation (an HTTP route, trigger or handler).
	Trigger string `json:"trigger"`
	// State is waiting (for its Approval), queued, running, succeeded,
	// failed, rejected, cancelled or interrupted.
	State string `json:"state"`
	// Waived is set when it ran without an Approval (Run Without Approval).
	Waived     bool   `json:"waived"`
	ApprovalID string `json:"approvalId,omitempty"`
	// ApprovedBy is who approved it.
	ApprovedBy string          `json:"approvedBy,omitempty"`
	JobID      string          `json:"jobId,omitempty"`
	Error      string          `json:"error,omitempty"`
	Actor      string          `json:"actor"`
	CreatedAt  time.Time       `json:"createdAt"`
	StartedAt  *time.Time      `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
	Targets    []HostRunTarget `json:"targets"`
	// Summary counts the Servers by status; SummaryText says it in words
	// ("5 Succeeded, 1 Failed, 1 Offline").
	Summary     map[string]int `json:"summary"`
	SummaryText string         `json:"summaryText"`
}

// HostRunTarget is the run on one Server.
type HostRunTarget struct {
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	// Status is pending, waiting (for the Server to connect), running,
	// succeeded, failed, offline, skipped, cancelled or interrupted.
	Status string `json:"status"`
	// Reason says why it was skipped or failed (Host Scripts Not Enabled,
	// Server Offline, the agent's refusal …).
	Reason     string `json:"reason,omitempty"`
	ExitCode   *int   `json:"exitCode"`
	TimedOut   bool   `json:"timedOut"`
	DurationMs *int64 `json:"durationMs"`
	// Output is the last 1 MiB the script wrote (stdout and stderr); only
	// when the run is read on its own.
	Output     string     `json:"output,omitempty"`
	Truncated  bool       `json:"truncated"`
	Bytes      int64      `json:"bytes"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// HostTargetsPreview answers POST /api/actions/host-targets.
type HostTargetsPreview struct {
	// Run are the Servers it would run on; Skipped those it would skip,
	// with why.
	Run     []HostTarget `json:"run"`
	Skipped []HostTarget `json:"skipped"`
	// Hidden counts matched Servers the caller may not manage, which are
	// not listed; saving or running the script refuses them.
	Hidden int `json:"hidden"`
}

// hostExec is an action.host execution's payload.
type hostExec struct {
	RunID string `json:"runId"`
	// ServerIDs are the Servers it reaches, for the change calendar.
	ServerIDs []string `json:"serverIds"`
}

var errHostAdmin = errors.New("Scripts that run on Server hosts can be edited and run by instance administrators only")

// instanceAdmin reports an instance administrator acting as themselves,
// not someone raised to administrator by a workspace role or a right.
func instanceAdmin(ctx context.Context) bool {
	return platform.ContextUser(ctx).Role == "admin" && !workspaces.Delegated(ctx)
}

func (m *Module) registerHost(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/actions/host-targets", m.previewHostTargets)
	mux.HandleFunc("GET /api/actions/{id}/host-runs", m.hostRuns)
	mux.HandleFunc("GET /api/host-runs/{id}", m.getHostRun)
	mux.HandleFunc("POST /api/host-runs/{id}/cancel", m.cancelHostRun)
	mux.HandleFunc("GET /api/actions/{id}/host-waiver", m.getHostWaiver)
	mux.HandleFunc("PUT /api/actions/{id}/host-waiver", m.putHostWaiver)
}

// hostLimit bounds an action.host execution: the longest run that fits
// (hostFits), batches of Servers each waiting for offline agents and running
// to their timeout.
func hostLimit() time.Duration { return hostRunLimit }

func (m *Module) hostWait() time.Duration {
	if m.HostWait > 0 {
		return m.HostWait
	}
	return hostAgentWait
}

func (m *Module) hostPoll() time.Duration {
	if m.HostPoll > 0 {
		return m.HostPoll
	}
	return 5 * time.Second
}

// validateHost checks the settings of a script placed on Server hosts.
func (m *Module) validateHost(ctx context.Context, in *Input, rt Runtime, s Settings) error {
	if !HostCapable(rt.ID) {
		return errors.New("Server Hosts run POSIX Shell, Bash, Python, Perl and PowerShell scripts; choose WeManageIt or Container on a Server for " + rt.Label)
	}
	if !instanceAdmin(ctx) {
		return errHostAdmin
	}
	if in.Codebase != "" {
		return errors.New("Codebases are not sent to Server hosts; remove it, or choose WeManageIt or Container on a Server")
	}
	if s.Host == nil {
		s.Host = &HostSettings{}
	}
	h, err := s.Host.normalized()
	if err != nil {
		return err
	}
	if len(h.Targets.Servers) > 0 {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id::text=ANY($1)`, h.Targets.Servers).Scan(&n); err != nil || n != len(h.Targets.Servers) {
			return errors.New("One of the chosen Servers no longer exists")
		}
		if err := m.mayManage(ctx, platform.ContextUser(ctx), h.Targets.Servers); err != nil {
			return err
		}
	}
	if len(h.Targets.Fleets) > 0 {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM fleet_groups WHERE id::text=ANY($1)`, h.Targets.Fleets).Scan(&n); err != nil || n != len(h.Targets.Fleets) {
			return errors.New("One of the chosen Fleets no longer exists")
		}
	}
	if len(h.Approvers) > 0 && m.Approvals != nil {
		workspace := in.workspace
		if workspace == "" {
			workspace = workspaces.DefaultID
		}
		if err := m.Approvals.Check(ctx, workspace, h.Approvers, 0); err != nil {
			return errors.New("Approvers: " + err.Error())
		}
	}
	// Refuse at save what could not finish within an execution's limit, as
	// its targets resolve now (a run checks again when it starts).
	if m.DB != nil {
		if servers, err := m.resolveHost(ctx, h.Targets); err == nil {
			run, _ := splitTargets(servers)
			if err := hostFits(len(run), h.TimeoutSeconds); err != nil {
				return err
			}
		}
	}
	in.Settings = Settings{Placement: PlacementHost, Host: &h}
	return nil
}

// mayManage checks that u may manage each Server.
func (m *Module) mayManage(ctx context.Context, u platform.User, ids []string) error {
	for _, id := range ids {
		ok := u.Role == "admin"
		if m.Permits != nil {
			ok = m.Permits(ctx, u.ID, "server:"+id+":write")
		}
		if !ok {
			var name string
			if m.DB != nil {
				_ = m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, id).Scan(&name)
			}
			if name == "" {
				name = id
			}
			return errors.New("You may not manage Server " + name + ", which this script targets")
		}
	}
	return nil
}

// hostPlaced reports whether an Action or its draft is placed on Server
// hosts, so editing it needs an instance administrator.
func (m *Module) hostPlaced(ctx context.Context, id string) bool {
	var placed bool
	_ = m.DB.QueryRow(ctx, `SELECT settings->>'placement'='host' OR COALESCE(draft->'settings'->>'placement','')='host' FROM actions WHERE id::text=$1`, id).Scan(&placed)
	return placed
}

// resolveHost resolves targets to Servers, with what their agents report.
func (m *Module) resolveHost(ctx context.Context, t HostTargets) ([]hostServer, error) {
	ids := append([]string{}, t.Servers...)
	if len(t.Tags) > 0 {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments WHERE EXISTS(SELECT 1 FROM unnest(tags) x WHERE lower(x)=ANY($1))`, t.Tags)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	var members []HostMember
	switch {
	case m.Members != nil:
		var err error
		if members, err = m.Members(ctx, t.Fleets, ids); err != nil {
			return nil, err
		}
	case len(t.Fleets) > 0:
		return nil, errors.New("Fleets are unavailable")
	default:
		rows, err := m.DB.Query(ctx, `SELECT id::text,name,kind FROM environments WHERE id::text=ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var mb HostMember
			if err = rows.Scan(&mb.ID, &mb.Name, &mb.Kind); err != nil {
				rows.Close()
				return nil, err
			}
			members = append(members, mb)
		}
		rows.Close()
	}
	out := make([]hostServer, 0, len(members))
	for _, mb := range members {
		s := hostServer{ID: mb.ID, Name: mb.Name, Kind: mb.Kind}
		if m.HostAgents.State != nil {
			st := m.HostAgents.State(ctx, mb.ID)
			s.Agent, s.Enabled, s.Container, s.Personal = st.Agent, st.Enabled, st.Container, st.Personal
		}
		out = append(out, s)
	}
	return out, nil
}

func (m *Module) previewHostTargets(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	var in HostTargets
	if !platform.Decode(w, r, &in) {
		return
	}
	h, err := HostSettings{Targets: in}.normalized()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	servers, err := m.resolveHost(r.Context(), h.Targets)
	if err != nil {
		platform.Error(w, 500, "Could not resolve the Servers")
		return
	}
	// Only Servers the caller may manage are listed; the others are
	// counted, and saving or running refuses them.
	u := platform.CurrentUser(r)
	shown, hidden := manageable(r.Context(), m, u, servers)
	run, skipped := splitTargets(shown)
	platform.JSON(w, 200, HostTargetsPreview{Run: run, Skipped: skipped, Hidden: hidden})
}

// manageable keeps the Servers u may manage and counts the others.
func manageable(ctx context.Context, m *Module, u platform.User, servers []hostServer) ([]hostServer, int) {
	out := make([]hostServer, 0, len(servers))
	hidden := 0
	for _, s := range servers {
		if m.mayManage(ctx, u, []string{s.ID}) == nil {
			out = append(out, s)
		} else {
			hidden++
		}
	}
	return out, hidden
}

// hostStart is a host run about to start.
type hostStart struct {
	ActionID, WorkspaceID, Name, Runtime string
	Version                              int
	Test                                 bool
	Host                                 HostSettings
	// Source is the script as saved; Script and Env are what each host
	// runs (hostScript).
	Source, Script string
	Env            map[string]string
	Trigger        string
	Run, Skipped   []HostTarget
}

// prepareHost checks that u may run a script on its hosts now and resolves
// its targets.
func (m *Module) prepareHost(ctx context.Context, u platform.User, p payload, workspaceID, trigger string) (hostStart, error) {
	if m.HostAgents.Run == nil {
		return hostStart{}, errors.New("Host Scripts are unavailable")
	}
	if u.Role != "admin" || workspaces.Delegated(ctx) {
		return hostStart{}, errHostAdmin
	}
	if p.Settings.Host == nil {
		return hostStart{}, errors.New("Choose the Servers it runs on")
	}
	h, err := p.Settings.Host.normalized()
	if err != nil {
		return hostStart{}, err
	}
	if !HostCapable(p.Runtime) {
		return hostStart{}, errors.New("This language does not run on Server hosts")
	}
	if p.Schema != nil && len(p.Schema.Secrets()) > 0 {
		return hostStart{}, errors.New("Secret inputs are not sent to Server hosts; remove them from the inputs")
	}
	servers, err := m.resolveHost(ctx, h.Targets)
	if err != nil {
		return hostStart{}, err
	}
	if len(servers) == 0 {
		return hostStart{}, errors.New("Its Servers, tags and Fleets match no Servers")
	}
	ids := make([]string, 0, len(servers))
	for _, s := range servers {
		ids = append(ids, s.ID)
	}
	if err := m.mayManage(ctx, u, ids); err != nil {
		return hostStart{}, err
	}
	run, skipped := splitTargets(servers)
	if err := hostFits(len(run), h.TimeoutSeconds); err != nil {
		return hostStart{}, err
	}
	script, env := hostScript(p.Runtime, p.Script, p.Schema, p.Arguments)
	return hostStart{ActionID: p.ActionID, WorkspaceID: workspaceID, Name: p.Name, Runtime: p.Runtime, Version: p.Version, Test: p.Test, Host: h,
		Source: p.Script, Script: script, Env: env, Trigger: trigger, Run: run, Skipped: skipped}, nil
}

// beginHost records a host run in tx and queues its execution. It returns
// the run and its execution ("" when none was queued).
func (m *Module) beginHost(ctx context.Context, tx pgx.Tx, u platform.User, s hostStart) (string, string, error) {
	id := platform.ID()
	sha := agentprotocol.HostScriptSHA256(s.Source)
	interpreter := HostInterpreter(s.Runtime)
	env, _ := json.Marshal(s.Env)
	targets, _ := json.Marshal(s.Host.Targets)
	approvers, _ := json.Marshal(append([]string{}, s.Host.Approvers...))
	waiver := m.hostWaiver(ctx, tx, s.ActionID)
	waived := waiverMatches(waiver, s.Test, s.Trigger, s.Version, sha)
	if waived {
		// Without an Approval it runs only on the Servers the waiver was
		// confirmed for; Servers matched since are skipped.
		var notCovered []HostTarget
		s.Run, notCovered = waiverCover(s.Run, waiver.Servers)
		s.Skipped = append(notCovered, s.Skipped...)
	}
	digest := targetsDigest(sha, interpreter, s.Host.RunAs, s.Run, inputsHash(s.Script, s.Env))
	state, failure := "waiting", ""
	switch {
	case len(s.Run) == 0 && waived && countReason(s.Skipped, reasonNotCovered) > 0:
		state, failure = "failed", "No Server it runs on now is covered by Run Without Approval; an instance administrator confirms it again to cover them"
	case len(s.Run) == 0:
		state, failure = "failed", "No Server could run it"
	case waived:
		state = "queued"
	}
	if _, err := tx.Exec(ctx, `INSERT INTO action_host_runs(id,action_id,workspace_id,name,version,test,runtime,interpreter,run_as,timeout_seconds,script,env,script_sha256,digest,trigger,origin,state,error,actor_id,actor,targets,waived,approvers,allow_starter,finished_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,CASE WHEN $17='failed' THEN now() END)`,
		id, s.ActionID, s.WorkspaceID, s.Name, s.Version, s.Test, s.Runtime, interpreter, s.Host.RunAs, s.Host.TimeoutSeconds,
		m.Vault.Seal(s.Script), m.Vault.Seal(string(env)), sha, digest, s.Trigger,
		platform.ChangeOrigin(ctx), state, failure, u.ID, u.Username, targets, waived, approvers, s.Host.AllowStarterApproval); err != nil {
		return "", "", err
	}
	position := 0
	for _, t := range s.Run {
		if _, err := tx.Exec(ctx, `INSERT INTO action_host_targets(run_id,environment_id,server,position,status) VALUES($1,$2,$3,$4,'pending')`, id, t.ID, t.Name, position); err != nil {
			return "", "", err
		}
		position++
	}
	for _, t := range s.Skipped {
		if _, err := tx.Exec(ctx, `INSERT INTO action_host_targets(run_id,environment_id,server,position,status,reason,finished_at) VALUES($1,$2,$3,$4,'skipped',$5,now())`, id, t.ID, t.Name, position, t.Reason); err != nil {
			return "", "", err
		}
		position++
	}
	switch state {
	case "failed":
		return id, "", nil
	case "waiting":
		// The change calendar is asked now, so a freeze refuses the run
		// before anyone is asked to approve it, and again when approved.
		if m.Jobs != nil && m.Jobs.Gate != nil && !platform.ChangeChecked(ctx) {
			b, _ := json.Marshal(hostExec{RunID: id, ServerIDs: targetIDs(s.Run)})
			if _, err := m.Jobs.Gate(ctx, tx, jobs.Change{Kind: "action.host", Resource: "action-host-run:" + id, Label: "Host Script: " + s.Name, Payload: b, Actor: u}); err != nil {
				return "", "", err
			}
		}
		return id, "", nil
	}
	job, err := m.queueHost(ctx, tx, u, id, s.Name, s.Run)
	if err == nil {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "action.approval.waived", Resource: "action:" + s.ActionID, Outcome: "success",
			Category: "execution", Details: map[string]any{"action": s.ActionID, "actionName": s.Name, "run": id, "version": s.Version, "sha256": sha, "agentSha256": agentprotocol.HostScriptSHA256(s.Script),
				"trigger": s.Trigger, "servers": len(s.Run), "notCovered": countReason(s.Skipped, reasonNotCovered)}})
	}
	return id, job, err
}

func countReason(ts []HostTarget, reason string) int {
	n := 0
	for _, t := range ts {
		if t.Reason == reason {
			n++
		}
	}
	return n
}

func targetIDs(ts []HostTarget) []string {
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID)
	}
	return ids
}

// afterHostBegin asks for the Approval of a run that waits for one, once
// the run is stored.
func (m *Module) afterHostBegin(ctx context.Context, u platform.User, id string, s hostStart) error {
	var state string
	if err := m.DB.QueryRow(ctx, `SELECT state FROM action_host_runs WHERE id::text=$1`, id).Scan(&state); err != nil || state != "waiting" {
		return err
	}
	return m.openHostApproval(ctx, u, id, s, agentprotocol.HostScriptSHA256(s.Source))
}

// queueHost queues a run's coordinator execution in tx. The change
// calendar checks it there, with every Server it reaches.
func (m *Module) queueHost(ctx context.Context, tx pgx.Tx, u platform.User, runID, name string, servers []HostTarget) (string, error) {
	ids := targetIDs(servers)
	j, err := m.Jobs.EnqueueTx(ctx, tx, u, "action.host", "action-host-run:"+runID, "Host Script: "+name, hostExec{RunID: runID, ServerIDs: ids})
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE action_host_runs SET job_id=$2,state='queued' WHERE id=$1`, runID, j.ID); err != nil {
		return "", err
	}
	return j.ID, nil
}

// startHost prepares and begins a host run for a request, answering it.
func (m *Module) startHost(w http.ResponseWriter, r *http.Request, workspaceID string, p payload, trigger string) {
	u := platform.CurrentUser(r)
	s, err := m.prepareHost(r.Context(), u, p, workspaceID, trigger)
	if err != nil {
		status := 400
		if errors.Is(err, errHostAdmin) || strings.HasPrefix(err.Error(), "You may not manage") {
			status = 403
		}
		platform.Error(w, status, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Action storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	id, _, err := m.beginHost(r.Context(), tx, u, s)
	if err != nil {
		if errors.Is(err, jobs.ErrBusy) {
			platform.Error(w, 409, "This run is already queued")
			return
		}
		if _, _, frozen := platform.FrozenChange(err); frozen {
			platform.Error(w, 423, err.Error())
			return
		}
		platform.Error(w, 400, err.Error())
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	platform.Audit(m.DB, r, "action.host.start", id, "success")
	if err := m.afterHostBegin(r.Context(), u, id, s); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	run, err := m.hostRun(r.Context(), id, false)
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	w.Header().Set("X-WMI-Host-Run", id)
	platform.JSON(w, 202, run)
}

// runHostStep runs a Procedure step or Flow node placed on Server hosts: a
// host run as the step's actor, which the step waits for within its own
// execution timeout. Stopping the step cancels the run.
func (m *Module) runHostStep(ctx context.Context, p payload, out io.Writer) error {
	var u platform.User
	var delegation string
	if err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role,j.delegation FROM jobs j JOIN users u ON u.id=j.actor_id WHERE j.id::text=$1 AND u.status='active'`, p.Job).
		Scan(&u.ID, &u.Username, &u.Role, &delegation); err != nil {
		return errors.New("The step's user is no longer active")
	}
	if delegation != "" {
		// Raised to administrator by a right or a workspace role.
		return errHostAdmin
	}
	s, err := m.prepareHost(ctx, u, p, m.WorkspaceOf(ctx, p.ActionID), "step")
	if err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	id, _, err := m.beginHost(ctx, tx, u, s)
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if err = m.afterHostBegin(ctx, u, id, s); err != nil {
		return err
	}
	fmt.Fprintf(out, "Started host run %s of %s on %d Servers (%d skipped).\n", id, p.Name, len(s.Run), len(s.Skipped))
	said := ""
	for {
		h, err := m.hostRun(context.WithoutCancel(ctx), id, false)
		if err != nil {
			return err
		}
		if h.State == "waiting" && said != "waiting" {
			fmt.Fprintln(out, "Waiting for the run's Approval.")
		}
		said = h.State
		switch h.State {
		case "succeeded":
			fmt.Fprintf(out, "%s.\n", h.SummaryText)
			return nil
		case "failed", "rejected", "cancelled", "interrupted":
			for _, t := range h.Targets {
				fmt.Fprintf(out, "%s: %s\n", t.Server, orName(t.Reason, summaryLabels[t.Status]))
			}
			return fmt.Errorf("The host run %s: %s", h.State, orName(h.Error, h.SummaryText))
		}
		select {
		case <-ctx.Done():
			m.stopHostRun(context.WithoutCancel(ctx), u, h)
			return errors.New("Step stopped; its host run was cancelled")
		case <-time.After(2 * time.Second):
		}
	}
}

// stopHostRun cancels a run that has not ended.
func (m *Module) stopHostRun(ctx context.Context, u platform.User, h HostRun) {
	switch h.State {
	case "waiting":
		_, _ = m.DB.Exec(ctx, `UPDATE action_host_runs SET state='cancelled',finished_at=now() WHERE id=$1 AND state='waiting'`, h.ID)
		_, _ = m.DB.Exec(ctx, `UPDATE action_host_targets SET status='cancelled',reason='Cancelled',finished_at=now() WHERE run_id=$1 AND status='pending'`, h.ID)
		m.closeHostApproval(ctx, h.ID)
	case "queued", "running":
		_, _ = m.Jobs.Cancel(ctx, u, h.JobID)
	}
}

// settleHostRuns marks runs whose execution ended without finishing them
// (Core restarted, or it was cancelled before it started): never replayed.
func (m *Module) settleHostRuns(ctx context.Context) {
	m.syncHostApprovals(ctx)
	_, _ = m.DB.Exec(ctx, `WITH lost AS (
 SELECT r.id,j.state AS job FROM action_host_runs r JOIN jobs j ON j.id=r.job_id WHERE r.state IN ('queued','running') AND j.state NOT IN ('pending','running'))
 , t AS (UPDATE action_host_targets x SET status=CASE WHEN lost.job='cancelled' THEN 'cancelled' ELSE 'interrupted' END,
   reason=CASE WHEN lost.job='cancelled' THEN 'Cancelled' ELSE 'Interrupted: Core restarted; it is not run again' END,finished_at=now()
   FROM lost WHERE x.run_id=lost.id AND x.status IN ('pending','waiting','running') RETURNING x.run_id)
 UPDATE action_host_runs r SET state=CASE WHEN lost.job='cancelled' THEN 'cancelled' ELSE 'interrupted' END,finished_at=now() FROM lost WHERE r.id=lost.id`)
}

const hostRunColumns = `id::text,action_id::text,name,version,test,interpreter,run_as,script_sha256,timeout_seconds,trigger,state,waived,COALESCE(approval_id::text,''),approved_by,COALESCE(job_id::text,''),error,actor,created_at,started_at,finished_at`

func scanHostRun(row pgx.Row) (HostRun, error) {
	var h HostRun
	err := row.Scan(&h.ID, &h.ActionID, &h.Name, &h.Version, &h.Test, &h.Interpreter, &h.RunAs, &h.ScriptSHA256, &h.TimeoutSeconds, &h.Trigger, &h.State, &h.Waived, &h.ApprovalID, &h.ApprovedBy, &h.JobID, &h.Error, &h.Actor, &h.CreatedAt, &h.StartedAt, &h.FinishedAt)
	return h, err
}

// hostRun reads a run and its Servers; output only when asked.
func (m *Module) hostRun(ctx context.Context, id string, output bool) (HostRun, error) {
	m.settleHostRuns(ctx)
	h, err := scanHostRun(m.DB.QueryRow(ctx, `SELECT `+hostRunColumns+` FROM action_host_runs WHERE id::text=$1`, id))
	if err != nil {
		return h, err
	}
	return h, m.hostTargets(ctx, &h, output)
}

func (m *Module) hostTargets(ctx context.Context, h *HostRun, output bool) error {
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,server,status,reason,exit_code,timed_out,duration_ms,CASE WHEN $2 THEN output ELSE '' END,truncated,bytes,started_at,finished_at
 FROM action_host_targets WHERE run_id::text=$1 ORDER BY position`, h.ID, output)
	if err != nil {
		return err
	}
	defer rows.Close()
	h.Targets = []HostRunTarget{}
	for rows.Next() {
		var t HostRunTarget
		var sealed string
		if err = rows.Scan(&t.ServerID, &t.Server, &t.Status, &t.Reason, &t.ExitCode, &t.TimedOut, &t.DurationMs, &sealed, &t.Truncated, &t.Bytes, &t.StartedAt, &t.FinishedAt); err != nil {
			return err
		}
		if sealed != "" {
			if t.Output, err = m.Vault.Open(sealed); err != nil {
				t.Output = "The output could not be decrypted."
			}
		}
		h.Targets = append(h.Targets, t)
	}
	h.Summary, h.SummaryText = summarize(h.Targets)
	return rows.Err()
}

// summaryOrder and summaryLabels put a run's Servers in words.
var (
	summaryOrder  = []string{"succeeded", "failed", "offline", "skipped", "interrupted", "cancelled", "running", "waiting", "pending"}
	summaryLabels = map[string]string{"succeeded": "Succeeded", "failed": "Failed", "offline": "Offline", "skipped": "Skipped", "interrupted": "Interrupted",
		"cancelled": "Cancelled", "running": "Running", "waiting": "Waiting", "pending": "Pending"}
)

// summarize counts Servers by status: "5 Succeeded, 1 Failed, 1 Offline".
func summarize(targets []HostRunTarget) (map[string]int, string) {
	counts := map[string]int{}
	for _, t := range targets {
		counts[t.Status]++
	}
	parts := []string{}
	for _, s := range summaryOrder {
		if n := counts[s]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, summaryLabels[s]))
		}
	}
	if len(parts) == 0 {
		return counts, "No Servers"
	}
	return counts, strings.Join(parts, ", ")
}

func (m *Module) hostRuns(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	m.settleHostRuns(r.Context())
	rows, err := m.DB.Query(r.Context(), `SELECT `+hostRunColumns+` FROM action_host_runs WHERE action_id::text=$1 ORDER BY created_at DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load host runs")
		return
	}
	out := []HostRun{}
	for rows.Next() {
		h, err := scanHostRun(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read host runs")
			return
		}
		out = append(out, h)
	}
	rows.Close()
	for i := range out {
		if err := m.hostTargets(r.Context(), &out[i], false); err != nil {
			platform.Error(w, 500, "Could not read host runs")
			return
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getHostRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	h, err := m.hostRun(r.Context(), r.PathValue("id"), true)
	if err != nil {
		platform.Error(w, 404, "Host run not found")
		return
	}
	platform.JSON(w, 200, h)
}

func (m *Module) cancelHostRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	h, err := m.hostRun(r.Context(), r.PathValue("id"), false)
	if err != nil {
		platform.Error(w, 404, "Host run not found")
		return
	}
	switch h.State {
	case "waiting", "queued", "running":
		m.stopHostRun(r.Context(), platform.CurrentUser(r), h)
	default:
		platform.Error(w, 409, "This run already ended")
		return
	}
	platform.Audit(m.DB, r, "action.host.cancel", h.ID, "success")
	h, _ = m.hostRun(r.Context(), h.ID, false)
	platform.JSON(w, 200, h)
}

// executeHost is an action.host execution: the run on each of its Servers.
func (m *Module) executeHost(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in hostExec
	if err := json.Unmarshal(raw, &in); err != nil || in.RunID == "" {
		return errors.New("Invalid host run")
	}
	var run struct {
		actionID, name, interpreter, runAs, script, env, actor, actorID, sha string
		version, timeout                                                     int
		test, waived                                                         bool
	}
	tag, err := m.DB.Exec(ctx, `UPDATE action_host_runs SET state='running',started_at=now() WHERE id::text=$1 AND state='queued'`, in.RunID)
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("This host run is not waiting to start")
	}
	if err = m.DB.QueryRow(ctx, `SELECT action_id::text,name,interpreter,run_as,script,env,actor,actor_id::text,script_sha256,version,timeout_seconds,test,waived FROM action_host_runs WHERE id::text=$1`, in.RunID).
		Scan(&run.actionID, &run.name, &run.interpreter, &run.runAs, &run.script, &run.env, &run.actor, &run.actorID, &run.sha, &run.version, &run.timeout, &run.test, &run.waived); err != nil {
		return err
	}
	script, err := m.Vault.Open(run.script)
	if err != nil {
		return errors.New("Could not read the script")
	}
	envText, err := m.Vault.Open(run.env)
	if err != nil {
		return errors.New("Could not read the script's variables")
	}
	var env map[string]string
	_ = json.Unmarshal([]byte(envText), &env)
	spec := agentprotocol.HostScript{Interpreter: run.interpreter, Script: script, SHA256: agentprotocol.HostScriptSHA256(script), RunAs: run.runAs,
		TimeoutSeconds: run.timeout, Env: env, MaxOutput: hostKeptOutput}
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,server FROM action_host_targets WHERE run_id::text=$1 AND status='pending' ORDER BY position`, in.RunID)
	if err != nil {
		return err
	}
	var targets []HostTarget
	for rows.Next() {
		var t HostTarget
		if err = rows.Scan(&t.ID, &t.Name); err != nil {
			rows.Close()
			return err
		}
		targets = append(targets, t)
	}
	rows.Close()
	kind := "Run"
	if run.test {
		kind = "Test run of the draft"
	}
	fmt.Fprintf(out, "%s of %s (version %d, SHA-256 %s) on %d Servers as %s, at most %d at once.\n", kind, run.name, run.version, run.sha, len(targets), run.runAs, hostParallel)
	w := &syncWriter{w: out}
	slots := make(chan struct{}, hostParallel)
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			m.runOnHost(ctx, in.RunID, run.actionID, run.name, run.version, run.sha, run.waived, platform.User{ID: run.actorID, Username: run.actor}, t, spec, w)
		}()
	}
	wg.Wait()
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	h, err := m.hostRun(cleanup, in.RunID, false)
	if err != nil {
		return err
	}
	state := hostOutcome(h.Targets)
	if ctx.Err() != nil {
		state = "cancelled"
	}
	_, _ = m.DB.Exec(cleanup, `UPDATE action_host_runs SET state=$2,finished_at=now() WHERE id::text=$1 AND state='running'`, in.RunID, state)
	fmt.Fprintf(out, "%s.\n", h.SummaryText)
	if state != "succeeded" {
		return errors.New("Not every Server succeeded: " + h.SummaryText)
	}
	return nil
}

// hostOutcome is how a run ended: succeeded when every Server that ran
// succeeded (skipped Servers do not fail it) and at least one did.
func hostOutcome(targets []HostRunTarget) string {
	ran := 0
	for _, t := range targets {
		switch t.Status {
		case "skipped":
			continue
		case "succeeded":
			ran++
		default:
			return "failed"
		}
	}
	if ran == 0 {
		return "failed"
	}
	return "succeeded"
}

// runOnHost runs the script on one Server and records how it went.
func (m *Module) runOnHost(ctx context.Context, runID, actionID, name string, version int, sha string, waived bool, actor platform.User, t HostTarget, spec agentprotocol.HostScript, out io.Writer) {
	set := func(status, reason string, extra string, args ...any) {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(c, `UPDATE action_host_targets SET status=$3,reason=$4`+extra+` WHERE run_id::text=$1 AND environment_id::text=$2`, append([]any{runID, t.ID, status, reason}, args...)...)
	}
	finish := func(status, reason string) {
		set(status, reason, ",finished_at=now()")
		fmt.Fprintf(out, "[%s] %s.\n", t.Name, orName(reason, summaryLabels[status]))
	}
	key := hostKey(actionID, t.ID)
	if err := m.Jobs.Lease(ctx, key); err != nil {
		if errors.Is(err, jobs.ErrBusy) {
			finish("skipped", reasonOverlap)
		} else {
			finish("failed", err.Error())
		}
		return
	}
	defer m.Jobs.Release(ctx, key)
	deadline := time.Now().Add(m.hostWait())
	state := m.HostAgents.State(ctx, t.ID)
	if !state.Online {
		set("waiting", "Waiting for the Server to Connect", "")
		fmt.Fprintf(out, "[%s] Offline; waiting up to %s for it to connect.\n", t.Name, m.hostWait())
	}
	for !state.Online {
		if time.Now().After(deadline) {
			finish("offline", reasonOffline)
			return
		}
		select {
		case <-ctx.Done():
			finish("cancelled", "Cancelled")
			return
		case <-time.After(m.hostPoll()):
		}
		state = m.HostAgents.State(ctx, t.ID)
	}
	if why := skipReason(hostServer{Kind: "docker", Agent: state.Agent, Enabled: state.Enabled, Container: state.Container, Personal: state.Personal}); why != "" {
		finish("skipped", why)
		return
	}
	set("running", "", ",started_at=now()")
	var kept tail
	var exit *agentprotocol.HostScriptEvent
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(spec.TimeoutSeconds)*time.Second+2*time.Minute)
	err := m.HostAgents.Run(runCtx, t.ID, spec, hostEvents(out, t.Name, &kept, &exit))
	cancel()
	status, reason := "failed", ""
	var code *int
	switch {
	case exit != nil:
		if exit.Truncated && len(exit.Tail) > 0 {
			kept = tail{b: append([]byte(nil), exit.Tail...)}
		}
		c := exit.ExitCode
		code = &c
		switch {
		case exit.TimedOut:
			reason = fmt.Sprintf("Timed Out after %d Seconds", spec.TimeoutSeconds)
		case exit.ExitCode != 0:
			reason = fmt.Sprintf("Exit Code %d", exit.ExitCode)
		default:
			status = "succeeded"
		}
	case ctx.Err() != nil:
		status, reason = "cancelled", "Cancelled"
	case err != nil:
		reason = err.Error()
	default:
		reason = "The agent did not report how the script ended"
	}
	var duration, bytes int64
	truncated, runner, timedOut := false, "", false
	if exit != nil {
		duration, bytes, truncated, runner, timedOut = exit.DurationMs, exit.Bytes, exit.Truncated, exit.Runner, exit.TimedOut
	}
	sealed := ""
	if len(kept.b) > 0 {
		sealed = m.Vault.Seal(string(kept.b))
	}
	set(status, reason, ",exit_code=$5,timed_out=$6,duration_ms=$7,output=$8,truncated=$9,bytes=$10,runner=$11,finished_at=now()", code, timedOut, nullDuration(exit, duration), sealed, truncated, bytes, runner)
	fmt.Fprintf(out, "[%s] %s.\n", t.Name, orName(reason, "Succeeded"))
	c, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	outcome := "success"
	if status != "succeeded" {
		outcome = "failure"
	}
	_ = platform.WriteAudit(c, m.DB, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "action.host.run", Resource: "server:" + t.ID, Outcome: outcome, Category: "execution",
		Details: map[string]any{"action": actionID, "actionName": name, "run": runID, "version": version, "sha256": sha, "agentSha256": spec.SHA256, "server": t.Name, "status": status, "exitCode": code, "runAs": spec.RunAs, "waived": waived}})
}

// hostEvents handles what an agent reports of a script on one Server. Its
// output is kept with the Server's result only, never written to the run's
// execution, whose output and events more people may read: out gets status
// lines.
func hostEvents(out io.Writer, server string, kept *tail, exit **agentprotocol.HostScriptEvent) func(agentprotocol.HostScriptEvent) {
	return func(e agentprotocol.HostScriptEvent) {
		switch e.Event {
		case "output":
			kept.write(e.Output)
		case "truncated":
			fmt.Fprintf(out, "[%s] More than %d bytes of output; the last %d are kept.\n", server, hostKeptOutput, hostKeptOutput)
		case "exit":
			ev := e
			*exit = &ev
		}
	}
}

func nullDuration(exit *agentprotocol.HostScriptEvent, d int64) any {
	if exit == nil {
		return nil
	}
	return d
}

func orName(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// tail keeps the last hostKeptOutput bytes written to it.
type tail struct{ b []byte }

func (t *tail) write(p []byte) {
	t.b = append(t.b, p...)
	if over := len(t.b) - hostKeptOutput; over > 0 {
		t.b = append([]byte(nil), t.b[over:]...)
	}
}

// syncWriter serializes writes from the Servers of a run.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
