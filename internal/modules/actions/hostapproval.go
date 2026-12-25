package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Host runs wait for an Approval by default: one per run, naming the
// script, its version and SHA-256, the user and every Server. Approving
// queues the run as whoever started it, after checking that the script,
// its Servers and their permissions are what was approved. An instance
// administrator may turn on Run Without Approval for the deployed version
// (bound to its SHA-256, cleared by the next deploy); test runs of drafts
// and runs from Procedure steps and Flow nodes always wait.

// HostApprovalKind is the kind of the Approvals host runs wait for.
const HostApprovalKind = "hostscript"

const hostApprovalKey = "host-run"

// hostApprovalTimeout is how long a host run waits for its Approval.
const hostApprovalTimeout = 24 * time.Hour

const hostWaiverSchema = `
CREATE TABLE IF NOT EXISTS action_host_waivers (
 action_id uuid PRIMARY KEY, version integer NOT NULL, script_sha256 text NOT NULL,
 set_by_id uuid NOT NULL, set_by text NOT NULL, set_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE action_host_waivers ADD COLUMN IF NOT EXISTS servers jsonb NOT NULL DEFAULT '[]';
`

// HostWaiver is Run Without Approval on a script's deployed version.
type HostWaiver struct {
	// Enabled is whether runs of the deployed version skip the Approval.
	Enabled bool `json:"enabled"`
	// Version and ScriptSHA256 are what it applies to; deploying another
	// version turns it off.
	Version      int        `json:"version,omitempty"`
	ScriptSHA256 string     `json:"scriptSha256,omitempty"`
	SetBy        string     `json:"setBy,omitempty"`
	SetAt        *time.Time `json:"setAt,omitempty"`
	// Servers are the Servers it was turned on for: a waived run runs
	// without an Approval on these only. Servers its targets match later
	// are skipped (Not Covered by Run Without Approval) until it is
	// confirmed again.
	Servers []HostTarget `json:"servers,omitempty"`
	// NotCovered are Servers the targets match now, able to run it, that
	// Servers does not include.
	NotCovered []HostTarget `json:"notCovered,omitempty"`
}

// HostWaiverInput turns Run Without Approval on or off; version is the
// deployed version it applies to, and servers the IDs of the Servers the
// administrator confirmed (those its targets match now, able to run it).
type HostWaiverInput struct {
	Enabled bool     `json:"enabled"`
	Version int      `json:"version"`
	Servers []string `json:"servers,omitempty"`
}

// reasonNotCovered skips a Server in a run without Approval that the
// waiver was not confirmed for.
const reasonNotCovered = "Not Covered by Run Without Approval"

// waiverCover splits the Servers of a run without Approval: those the
// waiver was confirmed for run, the others are skipped.
func waiverCover(run, stored []HostTarget) (covered, notCovered []HostTarget) {
	in := map[string]bool{}
	for _, s := range stored {
		in[s.ID] = true
	}
	covered, notCovered = []HostTarget{}, []HostTarget{}
	for _, t := range run {
		if in[t.ID] {
			covered = append(covered, t)
		} else {
			notCovered = append(notCovered, HostTarget{ID: t.ID, Name: t.Name, Reason: reasonNotCovered})
		}
	}
	return covered, notCovered
}

// sameServers reports whether ids name exactly the Servers of ts.
func sameServers(ts []HostTarget, ids []string) bool {
	want := map[string]bool{}
	for _, t := range ts {
		want[t.ID] = true
	}
	got := map[string]bool{}
	for _, id := range ids {
		got[strings.ToLower(strings.TrimSpace(id))] = true
	}
	if len(got) != len(want) {
		return false
	}
	for id := range got {
		if !want[id] {
			return false
		}
	}
	return true
}

// RegisterHostApprovals lets the approvals module decide who answers host
// run Approvals and tell this module when one is answered.
func (m *Module) RegisterHostApprovals(a *approvals.Module) {
	m.Approvals = a
	a.RegisterKind(HostApprovalKind, approvals.Kind{StepUp: true, Permit: m.permitHostApproval, Resolved: m.hostApprovalResolved})
}

// waiverMatches reports whether a waiver covers a run: not a test, from a
// person or a Schedule (never a Procedure step or Flow node), of the
// version and script it was turned on for.
func waiverMatches(w HostWaiver, test bool, trigger string, version int, sha string) bool {
	if !w.Enabled || test || (trigger != "manual" && trigger != "schedule") {
		return false
	}
	return w.Version == version && w.ScriptSHA256 == sha
}

// hostWaiver reads a script's Run Without Approval.
func (m *Module) hostWaiver(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, actionID string) HostWaiver {
	var w HostWaiver
	var at time.Time
	var servers []byte
	if err := q.QueryRow(ctx, `SELECT version,script_sha256,set_by,set_at,servers FROM action_host_waivers WHERE action_id::text=$1`, actionID).Scan(&w.Version, &w.ScriptSHA256, &w.SetBy, &at, &servers); err == nil {
		w.Enabled, w.SetAt = true, &at
		_ = json.Unmarshal(servers, &w.Servers)
		if w.Servers == nil {
			w.Servers = []HostTarget{}
		}
	}
	return w
}

// clearHostWaiver turns Run Without Approval off, when a new version is
// deployed or the Action is saved or deleted.
func clearHostWaiver(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, actionID string) {
	_, _ = q.Exec(ctx, `DELETE FROM action_host_waivers WHERE action_id::text=$1`, actionID)
}

func (m *Module) getHostWaiver(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	hw := m.hostWaiver(r.Context(), m.DB, r.PathValue("id"))
	if hw.Enabled {
		if a, err := m.load(r, r.PathValue("id")); err == nil && a.Settings.Host != nil {
			if run, err := m.waiverServers(r.Context(), platform.CurrentUser(r), *a.Settings.Host); err == nil {
				_, hw.NotCovered = waiverCover(run, hw.Servers)
			}
		}
	}
	platform.JSON(w, 200, hw)
}

// waiverServers are the Servers a deployed script's targets match now that
// can run it, checking that u may manage every Server they match.
func (m *Module) waiverServers(ctx context.Context, u platform.User, h HostSettings) ([]HostTarget, error) {
	h, err := h.normalized()
	if err != nil {
		return nil, err
	}
	servers, err := m.resolveHost(ctx, h.Targets)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(servers))
	for _, s := range servers {
		ids = append(ids, s.ID)
	}
	if err := m.mayManage(ctx, u, ids); err != nil {
		return nil, err
	}
	run, _ := splitTargets(servers)
	return run, nil
}

// putHostWaiver turns Run Without Approval on for the deployed version, or
// off. Turning it on needs a recent sign-in.
func (m *Module) putHostWaiver(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if !instanceAdmin(r.Context()) {
		platform.Error(w, 403, errHostAdmin.Error())
		return
	}
	var in HostWaiverInput
	if !platform.Decode(w, r, &in) {
		return
	}
	a, err := m.load(r, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Action not found")
		return
	}
	if !in.Enabled {
		clearHostWaiver(r.Context(), m.DB, a.ID)
		platform.Audit(m.DB, r, "action.approval.required", a.ID, "success")
		platform.JSON(w, 200, HostWaiver{})
		return
	}
	if !onHosts(a.Runtime, a.Settings) {
		platform.Error(w, 400, "Only scripts deployed on Server hosts wait for an Approval")
		return
	}
	if in.Version != a.Version {
		platform.Error(w, 409, "Version "+fmt.Sprint(a.Version)+" is deployed now. Reload the script before turning this on.")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	run, err := m.waiverServers(r.Context(), u, *a.Settings.Host)
	if err != nil {
		status := 400
		if strings.HasPrefix(err.Error(), "You may not manage") {
			status = 403
		}
		platform.Error(w, status, err.Error())
		return
	}
	if len(run) == 0 {
		platform.Error(w, 400, "Its targets match no Server that can run it")
		return
	}
	if !sameServers(run, in.Servers) {
		platform.Error(w, 409, "The Servers it runs on changed. Review them again before turning this on.")
		return
	}
	servers, _ := json.Marshal(run)
	sha := agentprotocol.HostScriptSHA256(a.Script)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO action_host_waivers(action_id,version,script_sha256,set_by_id,set_by,servers) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT (action_id) DO UPDATE SET version=EXCLUDED.version,script_sha256=EXCLUDED.script_sha256,set_by_id=EXCLUDED.set_by_id,set_by=EXCLUDED.set_by,servers=EXCLUDED.servers,set_at=now()`,
		a.ID, a.Version, sha, u.ID, u.Username, servers); err != nil {
		platform.Error(w, 500, "Could not turn on Run Without Approval")
		return
	}
	names := targetNamesOf(run)
	_ = platform.WriteAudit(r.Context(), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "action.approval.waived", Resource: "action:" + a.ID, Outcome: "success",
		Category: "change", Details: map[string]any{"action": a.ID, "actionName": a.Name, "version": a.Version, "sha256": sha, "state": "on", "servers": names}})
	platform.JSON(w, 200, m.hostWaiver(r.Context(), m.DB, a.ID))
}

// approvalRequest is the Approval a host run waits for.
func approvalRequest(s hostStart, u platform.User, runID, sha string) approvals.Request {
	what := fmt.Sprintf("version %d", s.Version)
	if s.Test {
		what = "a draft (test run)"
	}
	names := make([]string, 0, len(s.Run))
	for _, t := range s.Run {
		names = append(names, t.Name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s wants to run **%s** (%s, %s) as **%s** on %d Servers.\n\n", u.Username, s.Name, what, HostInterpreter(s.Runtime), s.Host.RunAs, len(s.Run))
	fmt.Fprintf(&b, "Script SHA-256: `%s`\n\n", sha)
	if sent := agentprotocol.HostScriptSHA256(s.Script); sent != sha {
		fmt.Fprintf(&b, "SHA-256 of what each host runs (with its inputs as positional arguments): `%s`\n\n", sent)
	}
	fmt.Fprintf(&b, "Inputs:\n%s\n\nServers: ", describeInputs(s.Env))
	list := strings.Join(names, ", ")
	if len(list) > 8000 {
		list = list[:8000] + fmt.Sprintf("… (%d Servers; the run lists them all)", len(names))
	}
	b.WriteString(list)
	if len(s.Skipped) > 0 {
		fmt.Fprintf(&b, "\n\nSkipped: %d Servers that cannot run host scripts.", len(s.Skipped))
	}
	b.WriteString("\n\nApproving runs exactly this script with exactly these inputs on exactly these Servers; if any of them changes first, the run fails.")
	q := approvals.Request{WorkspaceID: s.WorkspaceID, Kind: HostApprovalKind, RunID: runID, Key: hostApprovalKey, SourceID: s.ActionID, SourceName: s.Name,
		Title: truncateTo("Run "+s.Name+" on Server hosts", 200), Description: b.String(), RequireAuth: true, DisallowSelf: !s.Host.AllowStarterApproval,
		Groups: s.Host.Approvers, Timeout: hostApprovalTimeout, StartedBy: u}
	if q.WorkspaceID == "" {
		q.WorkspaceID = workspaces.DefaultID
	}
	return q
}

func targetNamesOf(ts []HostTarget) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Name)
	}
	return out
}

func truncateTo(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// openHostApproval opens the Approval a run waits for, after the run is
// stored; a run whose Approval cannot open fails.
func (m *Module) openHostApproval(ctx context.Context, u platform.User, runID string, s hostStart, sha string) error {
	if m.Approvals == nil {
		m.failHost(ctx, runID, "Approvals are unavailable, so host scripts cannot wait for one")
		return errors.New("Approvals are unavailable, so host scripts cannot wait for one")
	}
	a, err := m.Approvals.Open(ctx, approvalRequest(s, u, runID, sha))
	if err != nil {
		m.failHost(ctx, runID, "Could not open the Approval: "+err.Error())
		return errors.New("Could not open the Approval: " + err.Error())
	}
	_, _ = m.DB.Exec(ctx, `UPDATE action_host_runs SET approval_id=$2 WHERE id=$1`, runID, a.ID)
	return nil
}

// failHost ends a run that never started.
func (m *Module) failHost(ctx context.Context, runID, why string) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(c, `UPDATE action_host_runs SET state='failed',error=$2,finished_at=now() WHERE id::text=$1 AND state IN ('waiting','queued')`, runID, truncateTo(why, 2000))
	_, _ = m.DB.Exec(c, `UPDATE action_host_targets SET status='cancelled',reason='Not Run',finished_at=now() WHERE run_id::text=$1 AND status='pending'`, runID)
}

// closeHostApproval cancels a run's waiting Approval.
func (m *Module) closeHostApproval(ctx context.Context, runID string) {
	if m.Approvals != nil {
		m.Approvals.Close(ctx, HostApprovalKind, runID)
	}
}

// permitHostApproval adds who answers when no approver groups are set: the
// workspace's administrators (instance administrators always, as owners).
func (m *Module) permitHostApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	if len(a.Groups) > 0 {
		return true, ""
	}
	if role := workspaces.Role(ctx, m.DB, a.WorkspaceID, u); role != "owner" && role != "admin" {
		return false, "Only the workspace's administrators may approve this"
	}
	return true, ""
}

// hostSnapshot is what a waiting run was approved for.
type hostSnapshot struct {
	ID, ActionID, Name, Interpreter, RunAs, SHA, Digest, Trigger, Origin, State, ActorID string
	// Inputs is the inputsHash of the script and variables stored with it.
	Inputs  string
	Version int
	Test    bool
	Targets HostTargets
}

func (m *Module) loadSnapshot(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, runID string, lock bool) (hostSnapshot, error) {
	var s hostSnapshot
	var targets []byte
	var sealedScript, sealedEnv string
	query := `SELECT id::text,action_id::text,name,interpreter,run_as,script_sha256,digest,trigger,origin,state,actor_id::text,version,test,targets,script,env FROM action_host_runs WHERE id::text=$1`
	if lock {
		query += ` FOR UPDATE`
	}
	err := q.QueryRow(ctx, query, runID).Scan(&s.ID, &s.ActionID, &s.Name, &s.Interpreter, &s.RunAs, &s.SHA, &s.Digest, &s.Trigger, &s.Origin, &s.State, &s.ActorID, &s.Version, &s.Test, &targets, &sealedScript, &sealedEnv)
	if err == nil && len(targets) > 0 {
		err = json.Unmarshal(targets, &s.Targets)
	}
	if err == nil {
		// What the hosts would be sent, as stored: unreadable is a mismatch.
		script, e1 := m.Vault.Open(sealedScript)
		envText, e2 := m.Vault.Open(sealedEnv)
		var env map[string]string
		if e1 == nil && e2 == nil && json.Unmarshal([]byte(envText), &env) == nil {
			s.Inputs = inputsHash(script, env)
		}
	}
	return s, err
}

// errChanged is a run whose script or Servers changed after it asked for
// approval.
var errHostChanged = errors.New("The script, its inputs or its Servers changed after it asked for approval; nothing was run. Start it again to ask for a new Approval")

// checkResume checks, as the run's starter, that an approved run is what
// was approved: the same deployed version, the same Servers able to run it
// (the digest), and that the starter still may run it on all of them.
func (m *Module) checkResume(ctx context.Context, s hostSnapshot, starter platform.User, deployed int) ([]HostTarget, error) {
	if starter.Role != "admin" {
		return nil, errHostAdmin
	}
	if !s.Test && deployed != s.Version {
		return nil, fmt.Errorf("Version %d was deployed after this run of version %d asked for approval; nothing was run", deployed, s.Version)
	}
	servers, err := m.resolveHost(ctx, s.Targets)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(servers))
	for _, sv := range servers {
		ids = append(ids, sv.ID)
	}
	if err := m.mayManage(ctx, starter, ids); err != nil {
		return nil, err
	}
	run, _ := splitTargets(servers)
	if s.Inputs == "" || targetsDigest(s.SHA, s.Interpreter, s.RunAs, run, s.Inputs) != s.Digest {
		return nil, errHostChanged
	}
	return run, nil
}

// hostApprovalResolved queues an approved run, or ends one that was not
// approved.
func (m *Module) hostApprovalResolved(ctx context.Context, a approvals.Approval) {
	ctx = context.WithoutCancel(ctx)
	if a.Kind != HostApprovalKind {
		return
	}
	if a.State != "approved" {
		state := "rejected"
		switch a.State {
		case "cancelled":
			state = "cancelled"
		case "expired":
			state = "failed"
		}
		_, _ = m.DB.Exec(ctx, `UPDATE action_host_runs SET state=$2,error=$3,approved_by=$4,finished_at=now() WHERE id::text=$1 AND state='waiting'`, a.RunID, state, a.Failure(), a.Responder)
		_, _ = m.DB.Exec(ctx, `UPDATE action_host_targets SET status='cancelled',reason=$2,finished_at=now() WHERE run_id::text=$1 AND status='pending'`, a.RunID, reasonNotApproved)
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	s, err := m.loadSnapshot(ctx, tx, a.RunID, true)
	if err != nil || s.State != "waiting" {
		return
	}
	var starter platform.User
	if err := tx.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, s.ActorID).Scan(&starter.ID, &starter.Username, &starter.Role); err != nil {
		_ = tx.Rollback(ctx)
		m.failHost(ctx, s.ID, "The account that started it is no longer active")
		return
	}
	var deployed int
	_ = tx.QueryRow(ctx, `SELECT version FROM actions WHERE id::text=$1`, s.ActionID).Scan(&deployed)
	run, err := m.checkResume(ctx, s, starter, deployed)
	if err == nil {
		if _, err = tx.Exec(ctx, `UPDATE action_host_runs SET approved_by=$2 WHERE id=$1`, s.ID, a.Responder); err == nil {
			// The starter queues it, as themselves; the change calendar
			// checks it again now (a freeze that began meanwhile applies).
			qctx := platform.WithChangeOrigin(platform.WithUser(platform.WithoutDelegation(ctx), starter), s.Origin)
			_, err = m.queueHost(qctx, tx, starter, s.ID, s.Name, run)
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		if errors.Is(err, jobs.ErrBusy) {
			err = errors.New("This run is already queued")
		}
		m.failHost(ctx, s.ID, err.Error())
	}
}

// syncHostApprovals settles waiting runs whose Approval was answered or
// expired without telling this module (expiry, or a restart in between).
func (m *Module) syncHostApprovals(ctx context.Context) {
	if m.Approvals == nil {
		return
	}
	m.openStoredApprovals(ctx)
	rows, err := m.DB.Query(ctx, `SELECT approval_id::text FROM action_host_runs WHERE state='waiting' AND approval_id IS NOT NULL LIMIT 100`)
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
		if a, err := m.Approvals.ByID(ctx, id); err == nil && a.State != "waiting" {
			m.hostApprovalResolved(ctx, a)
		}
	}
}
