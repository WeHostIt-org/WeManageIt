package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Approval-gated handlers (API 6, item 3). A handler with "approval"
// does not run when someone calls it: Core keeps the exact input, sealed,
// and opens an approval of kind plugin that needs a signed-in person other
// than the requester, who steps up to approve. Core then runs the handler
// as the requester, after checking they still may, with the input the
// approver saw. Rejected, expired and cancelled requests never reach the
// plugin. An optional "when" read handler decides per call whether
// approval is needed.

const approvalsSchema = `CREATE TABLE IF NOT EXISTS plugin_approval_requests(id uuid PRIMARY KEY,plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
 connection text NOT NULL DEFAULT '',scope text NOT NULL DEFAULT '',handler text NOT NULL,input text NOT NULL,digest text NOT NULL,
 requester text NOT NULL,requester_name text NOT NULL,workspace_id uuid,approvers text NOT NULL,approval_id uuid,
 state text NOT NULL DEFAULT 'waiting',approver text NOT NULL DEFAULT '',result jsonb,error text NOT NULL DEFAULT '',job_id uuid,
 created_at timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz);
CREATE INDEX IF NOT EXISTS plugin_approval_requests_plugin ON plugin_approval_requests(plugin,created_at DESC);`

// ApprovalRequest is a gated call waiting for, or past, its approval.
type ApprovalRequest struct {
	ID            string          `json:"id"`
	Handler       string          `json:"handler"`
	Label         string          `json:"label"`
	Connection    string          `json:"connection"`
	Scope         string          `json:"scope,omitempty"`
	Requester     string          `json:"requester"`
	Workspace     string          `json:"workspace,omitempty"`
	Approvers     string          `json:"approvers"`
	ApprovalID    string          `json:"approvalId"`
	State         string          `json:"state"`
	Approver      string          `json:"approver,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         string          `json:"error,omitempty"`
	JobID         string          `json:"jobId,omitempty"`
	Digest        string          `json:"digest"`
	CreatedAt     time.Time       `json:"createdAt"`
	ResolvedAt    *time.Time      `json:"resolvedAt,omitempty"`
	requesterID   string
	workspaceRole string
}

// RegisterApprovals lets the approvals module decide who may answer plugin
// approvals and tell this module when one is answered.
func (m *Module) RegisterApprovals(a *approvals.Module) {
	m.Approvals = a
	a.RegisterKind("plugin", approvals.Kind{StepUp: true, Permit: m.permitApproval, Resolved: m.approvalResolved})
}

// secretish names input keys whose values an approval's description
// hides.
var secretish = regexp.MustCompile(`(?i)(pass|secret|token|key|credential|private)`)

// describeInput lists a call's input for the approver, without values
// that look like secrets.
func describeInput(args map[string]any, hide []string) string {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := "••••"
		if !secretish.MatchString(k) && !slices.Contains(hide, k) {
			raw, _ := json.Marshal(args[k])
			v = string(raw)
			if len(v) > 300 {
				v = v[:300] + "…"
			}
		}
		fmt.Fprintf(&b, "- %s: %s\n", k, v)
	}
	if b.Len() == 0 {
		return "- (no input)\n"
	}
	return b.String()
}

// inputDigest is the SHA-256 of a call's canonical input.
func inputDigest(handler string, args map[string]any) string {
	raw, _ := json.Marshal(map[string]any{"handler": handler, "args": args})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// requestApproval opens the approval a gated call waits for, unless its
// when handler says this call needs none. It reports whether it answered
// the request.
func (m *Module) requestApproval(w http.ResponseWriter, r *http.Request, p *Installed, handler string, h pluginkit.Handler, in CallInput, inv invocation) bool {
	if m.Approvals == nil {
		platform.Error(w, 503, "Approvals are unavailable, so this action cannot run")
		return true
	}
	a := h.Approval
	reason := ""
	if a.When != "" {
		res, err := m.Run(withInvocation(r.Context(), inv), p.ID, a.When, in.Args)
		var answer struct {
			Required *bool  `json:"required"`
			Reason   string `json:"reason"`
		}
		switch {
		case err != nil:
			platform.Error(w, 409, err.Error())
			return true
		case res.Error != "":
			platform.Error(w, 409, "Could not tell whether this needs approval: "+res.Error)
			return true
		case json.Unmarshal(res.Result, &answer) != nil || answer.Required == nil:
			platform.Error(w, 409, "The plugin's approval check must return {required, reason}")
			return true
		case !*answer.Required:
			return false
		}
		reason = answer.Reason
	}
	ctx := r.Context()
	u := workspaces.Caller(ctx)
	if in.Args == nil {
		in.Args = map[string]any{}
	}
	raw, _ := json.Marshal(in.Args)
	if len(raw) > 1<<20 {
		platform.Error(w, 400, "The input is too large to wait for an approval")
		return true
	}
	ws := inv.Workspace
	if ws == "" {
		ws = workspaces.DefaultID
	}
	label := h.Label
	if label == "" {
		label = handler
	}
	id := platform.ID()
	digest := inputDigest(handler, in.Args)
	q := approvals.Request{WorkspaceID: ws, Kind: "plugin", RunID: id, Key: "call", SourceID: p.ID, SourceName: p.Manifest.Name,
		Title: truncate(p.Manifest.Name+": "+label, 200), RequireAuth: true, DisallowSelf: true, SoleAdmin: true, Timeout: a.Timeout(), StartedBy: platform.ContextUser(ctx)}
	q.StartedBy.Role = u.Role
	switch {
	case a.Approvers == "admins":
		q.Roles = []string{"admin"}
	case strings.HasPrefix(a.Approvers, "group:"):
		q.Groups = []string{strings.TrimPrefix(a.Approvers, "group:")}
	}
	var desc strings.Builder
	fmt.Fprintf(&desc, "%s asks to run **%s** on %s (%s).\n\n", u.Username, label, p.Manifest.Name, m.connectionName(ctx, p, inv.Connection))
	if inv.Scope != nil {
		fmt.Fprintf(&desc, "Scope: %s\n\n", inv.Scope.Name)
	}
	if reason != "" {
		fmt.Fprintf(&desc, "Why it needs approval: %s\n\n", truncate(reason, 500))
	}
	fmt.Fprintf(&desc, "Input (digest %s):\n%s\nApproving runs it as %s with exactly this input.", digest[:16], describeInput(in.Args, h.Approval.Hide), u.Username)
	q.Description = desc.String()
	scope := ""
	if inv.Scope != nil {
		scope = inv.Scope.ID
	}
	var wsArg any
	if inv.Workspace != "" {
		wsArg = inv.Workspace
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO plugin_approval_requests(id,plugin,connection,scope,handler,input,digest,requester,requester_name,workspace_id,approvers)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, p.ID, inv.Connection, scope, handler, m.Vault.Seal(string(raw)), digest, u.ID, u.Username, wsArg, a.Approvers); err != nil {
		platform.Error(w, 500, "Could not keep the request")
		return true
	}
	approval, err := m.Approvals.Open(ctx, q)
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM plugin_approval_requests WHERE id=$1`, id)
		platform.Error(w, 400, "Could not open the approval: "+err.Error())
		return true
	}
	_, _ = m.DB.Exec(ctx, `UPDATE plugin_approval_requests SET approval_id=$2 WHERE id=$1`, id, approval.ID)
	platform.Audit(m.DB, r, "plugin.approval.request", auditResource(p.ID, handler, h, in.Args), "waiting; approval "+approval.ID)
	msg := "Waiting for approval by an administrator"
	switch {
	case a.Approvers == "workspace-admins":
		msg = "Waiting for approval by an administrator of the workspace"
	case len(q.Groups) > 0:
		msg = "Waiting for approval by a member of " + q.Groups[0]
	}
	if m.Approvals.BySelf(ctx, approval) {
		msg = soleMessage
	}
	platform.JSON(w, 202, map[string]any{"approval": map[string]any{"id": approval.ID, "request": id, "state": approval.State, "expiresAt": approval.ExpiresAt},
		"result": map[string]any{"message": msg}})
	return true
}

// soleMessage tells the only administrator what comes next.
const soleMessage = "You are the only administrator: approve this yourself under Approvals, with a recent sign-in and a reason"

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// loadRequest reads a gated call by its ID.
func (m *Module) loadRequest(ctx context.Context, id string) (ApprovalRequest, string, string, error) {
	var q ApprovalRequest
	var plugin, sealed string
	var result []byte
	var approvalID, jobID *string
	err := m.DB.QueryRow(ctx, `SELECT id::text,plugin,connection,scope,handler,input,digest,requester,requester_name,COALESCE(workspace_id::text,''),approvers,approval_id::text,
 state,approver,result,error,job_id::text,created_at,resolved_at FROM plugin_approval_requests WHERE id::text=$1`, id).Scan(&q.ID, &plugin, &q.Connection, &q.Scope, &q.Handler, &sealed,
		&q.Digest, &q.requesterID, &q.Requester, &q.Workspace, &q.Approvers, &approvalID, &q.State, &q.Approver, &result, &q.Error, &jobID, &q.CreatedAt, &q.ResolvedAt)
	if approvalID != nil {
		q.ApprovalID = *approvalID
	}
	if jobID != nil {
		q.JobID = *jobID
	}
	if len(result) > 0 {
		q.Result = result
	}
	return q, plugin, sealed, err
}

// permitApproval adds the plugin's rule for who approves: workspace
// administrators for "workspace-admins" (instance administrators always
// may, as owners), on top of the approvals module's roles and groups.
func (m *Module) permitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	q, _, _, err := m.loadRequest(ctx, a.RunID)
	if err != nil {
		return false, "This plugin request no longer exists"
	}
	// a.SoleAdmin: the approvals module found them the only administrator.
	if q.requesterID == u.ID && !a.SoleAdmin {
		return false, "You asked for this; someone else must approve it"
	}
	if q.Approvers == "workspace-admins" {
		if role := workspaces.Role(ctx, m.DB, a.WorkspaceID, u); role != "owner" && role != "admin" {
			return false, "Only the workspace's administrators may approve this"
		}
	}
	return true, ""
}

// approvalResolved runs an approved call as its requester, or closes a
// rejected one.
func (m *Module) approvalResolved(ctx context.Context, a approvals.Approval) {
	q, plugin, sealed, err := m.loadRequest(ctx, a.RunID)
	if err != nil || q.State != "waiting" {
		return
	}
	if a.State != "approved" {
		_, _ = m.DB.Exec(ctx, `UPDATE plugin_approval_requests SET state=$2,approver=$3,resolved_at=now() WHERE id=$1 AND state='waiting'`, q.ID, a.State, a.Responder)
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE plugin_approval_requests SET state='running',approver=$2 WHERE id=$1 AND state='waiting'`, q.ID, a.Responder)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	go m.runApproved(context.WithoutCancel(ctx), q, plugin, sealed, a.Responder)
}

// runApproved runs an approved call as its requester.
func (m *Module) runApproved(ctx context.Context, q ApprovalRequest, plugin, sealed, approver string) {
	if q.Handler == heldConnectionHandler {
		// A guarded connection change (API 15, guardedfields.go).
		m.applyHeldConnection(ctx, q, plugin, sealed, approver)
		return
	}
	var h pluginkit.Handler
	var args map[string]any
	finish := func(state string, result json.RawMessage, msg, job string) {
		var jobArg any
		if job != "" {
			jobArg = job
		}
		_, _ = m.DB.Exec(ctx, `UPDATE plugin_approval_requests SET state=$2,result=$3,error=$4,job_id=$5,resolved_at=now() WHERE id=$1`, q.ID, state, result, truncate(msg, 2000), jobArg)
		outcome := "success; approved by " + approver
		if msg != "" {
			outcome = truncate("failure: "+msg, 260) + "; approved by " + approver
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: q.Requester, ActorID: q.requesterID, Action: "plugin.call", Resource: auditResource(plugin, q.Handler, h, args), Outcome: outcome,
			Details: map[string]any{"approval": q.ApprovalID, "digest": q.Digest, "approver": approver}})
	}
	var user platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, q.requesterID).Scan(&user.ID, &user.Username, &user.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		finish("failed", nil, "The requester's account is no longer active", "")
		return
	}
	if err != nil {
		finish("failed", nil, "Could not load the requester", "")
		return
	}
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &args)
	}
	if err != nil || inputDigest(q.Handler, args) != q.Digest {
		finish("failed", nil, "The approved input could not be read back unchanged", "")
		return
	}
	ctx = platform.WithUser(ctx, user)
	p, own, err := m.Plugin(ctx, plugin)
	if err != nil {
		finish("failed", nil, err.Error(), "")
		return
	}
	h0, ok := p.Manifest.Handlers[q.Handler]
	h = h0
	if !ok || h.Approval == nil {
		finish("failed", nil, "The plugin no longer has this action behind an approval", "")
		return
	}
	// The requester must still be allowed to call it.
	g, err := m.authorize(ctx, &p, q.Connection, q.Scope, neededRole(h))
	if err != nil {
		finish("failed", nil, err.Error(), "")
		return
	}
	// API 11: the switch, the right and the Change Calendar may have
	// changed while the call waited, so they are checked again now.
	if err := m.guard(ctx, &p, q.Handler, h, q.Connection, own, args, user); err != nil {
		finish("failed", nil, err.Error(), "")
		return
	}
	inv := invocation{Connection: q.Connection, Caller: &Caller{ID: user.ID, Username: user.Username, Role: user.Role}, Workspace: g.Workspace, Owner: g.Owner, Private: g.Private, Scope: g.Scope, Guarded: true}
	if !g.Admin {
		inv.WorkspaceRole = g.Role
	}
	if h.Mode == "job" {
		job, err := m.queueFor(ctx, user, &p, q.Handler, args, inv)
		if err != nil {
			finish("failed", nil, err.Error(), "")
			return
		}
		finish("queued", json.RawMessage(`{"message":"Queued as an Execution"}`), "", job)
		return
	}
	res, err := m.Run(withInvocation(ctx, inv), p.ID, q.Handler, args)
	switch {
	case err != nil:
		finish("failed", nil, err.Error(), "")
	case res.Error != "":
		finish("failed", nil, res.Error, "")
	default:
		if res.Secret != "" || res.File != nil {
			// A secret or file is shown to someone; an approved run has no
			// one waiting, so only that it was made is kept.
			finish("done", json.RawMessage(`{"message":"Done; its result was a secret or a file, which is not kept"}`), "", "")
			return
		}
		finish("done", res.Result, "", "")
	}
	if err != nil {
		slog.ErrorContext(ctx, "Plugin: approved call failed", "plugin", plugin, "handler", q.Handler, "error", err)
	}
}

// listApprovals lists a plugin's gated calls: every one for instance
// administrators, otherwise those the caller asked for or that belong to
// workspaces they administer.
func (m *Module) listApprovals(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text FROM plugin_approval_requests WHERE plugin=$1 ORDER BY created_at DESC LIMIT 200`, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the requests")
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
	admin := ownAdmin(r.Context())
	me := workspaces.Caller(r.Context())
	out := []ApprovalRequest{}
	for _, id := range ids {
		q, _, _, err := m.loadRequest(r.Context(), id)
		if err != nil {
			continue
		}
		mine := q.requesterID == me.ID
		if !admin && !mine && (q.Workspace == "" || workspaceRank[m.workspaceRole(r.Context(), q.Workspace)] < workspaceRank["admin"]) {
			continue
		}
		if !admin && !mine {
			q.Result = nil
		}
		if q.State == "waiting" && m.Approvals != nil && q.ApprovalID != "" {
			if a, err := m.Approvals.ByID(r.Context(), q.ApprovalID); err == nil && a.State != "waiting" {
				q.State = a.State
			}
		}
		q.Label = q.Handler
		if h, ok := p.Manifest.Handlers[q.Handler]; ok && h.Label != "" {
			q.Label = h.Label
		}
		out = append(out, q)
	}
	platform.JSON(w, 200, out)
}
