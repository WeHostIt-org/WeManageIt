package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Guarded connection fields (API 13, pluginkit/api13.go). A connection
// field can decide what a guarded action does, such as a mapping that
// names the request a platform's terminate sends. Whoever may change the
// field could otherwise point a mild action (suspend, without approval)
// at a destructive request. So a change to such a field needs what the
// strongest action it steers needs: the connection's name typed, a recent
// sign-in, and, when one of those actions needs an approval, another
// administrator's approval. Core keeps the change, sealed, until then and
// applies exactly it, if the connection has not changed meanwhile.

// heldConnectionHandler marks a kept connection change among the plugin's
// approval requests.
const heldConnectionHandler = "@connection"

// heldConnection is a connection change kept for an approval.
type heldConnection struct {
	// Named is a named connection's change (API 3): ID is "" for a new one.
	Named     bool              `json:"named"`
	ID        string            `json:"id,omitempty"`
	Name      string            `json:"name,omitempty"`
	Workspace string            `json:"workspace,omitempty"`
	Revision  int               `json:"revision"`
	Values    map[string]string `json:"values"`
}

// guardFields applies a guarded field change's guards. It reports whether
// it answered the request: refused, or kept for an approval.
func (m *Module) guardFields(w http.ResponseWriter, r *http.Request, p *Installed, name, confirmed string, old map[string]string, held heldConnection) bool {
	g := p.Manifest.ChangedFieldGuard(old, held.Values)
	if g == nil {
		return false
	}
	what := strings.Join(g.Fields, ", ")
	if strings.TrimSpace(confirmed) != strings.TrimSpace(name) {
		platform.Error(w, 400, fmt.Sprintf("Changing %s steers guarded actions, so type the connection's name, %s, to confirm", what, name))
		return true
	}
	if m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return true
	}
	if !g.Approval {
		return false
	}
	if m.Approvals == nil {
		platform.Error(w, 503, "Approvals are unavailable, so this change cannot be made")
		return true
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	raw, _ := json.Marshal(held)
	digest := inputDigest(heldConnectionHandler, map[string]any{"change": string(raw)})
	approvers := "admins"
	ws := workspaces.DefaultID
	if held.Workspace != "" {
		approvers, ws = "workspace-admins", held.Workspace
	}
	id := platform.ID()
	q := approvals.Request{WorkspaceID: ws, Kind: "plugin", RunID: id, Key: "connection", SourceID: p.ID, SourceName: p.Manifest.Name,
		Title: truncate(p.Manifest.Name+": change "+what+" of "+name, 200), RequireAuth: true, DisallowSelf: true, StartedBy: u}
	if approvers == "admins" {
		q.Roles = []string{"admin"}
	}
	var desc strings.Builder
	fmt.Fprintf(&desc, "%s asks to change **%s** of the %s connection %s. These settings decide what guarded actions send, so the change waits for another administrator.\n\n", u.Username, what, p.Manifest.Name, name)
	for _, f := range p.Manifest.Connection.Fields {
		if len(f.Guards) == 0 || strings.TrimSpace(old[f.ID]) == strings.TrimSpace(held.Values[f.ID]) {
			continue
		}
		fmt.Fprintf(&desc, "%s before:\n```\n%s\n```\n%s after:\n```\n%s\n```\n\n", f.Label, truncate(old[f.ID], 1500), f.Label, truncate(held.Values[f.ID], 1500))
	}
	fmt.Fprintf(&desc, "Approving saves exactly this change (digest %s), if the connection has not changed meanwhile.", digest[:16])
	q.Description = desc.String()
	var wsArg any
	if held.Workspace != "" {
		wsArg = held.Workspace
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO plugin_approval_requests(id,plugin,connection,scope,handler,input,digest,requester,requester_name,workspace_id,approvers)
 VALUES($1,$2,$3,'',$4,$5,$6,$7,$8,$9,$10)`, id, p.ID, held.ID, heldConnectionHandler, m.Vault.Seal(string(raw)), digest, u.ID, u.Username, wsArg, approvers); err != nil {
		platform.Error(w, 500, "Could not keep the change")
		return true
	}
	approval, err := m.Approvals.Open(ctx, q)
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM plugin_approval_requests WHERE id=$1`, id)
		platform.Error(w, 400, "Could not open the approval: "+err.Error())
		return true
	}
	_, _ = m.DB.Exec(ctx, `UPDATE plugin_approval_requests SET approval_id=$2 WHERE id=$1`, id, approval.ID)
	platform.Audit(m.DB, r, "plugin.connection.request", p.ID+"/"+held.ID, "waiting; approval "+approval.ID+"; fields "+what)
	platform.JSON(w, 202, map[string]any{"approval": map[string]any{"id": approval.ID, "request": id, "state": approval.State, "expiresAt": approval.ExpiresAt},
		"result": map[string]any{"message": "Waiting for another administrator's approval"}})
	return true
}

// applyHeldConnection saves an approved connection change as its
// requester, if they still manage the connection and it has not changed.
func (m *Module) applyHeldConnection(ctx context.Context, q ApprovalRequest, plugin, sealed, approver string) {
	finish := func(state, msg string) {
		_, _ = m.DB.Exec(ctx, `UPDATE plugin_approval_requests SET state=$2,error=$3,resolved_at=now() WHERE id=$1`, q.ID, state, truncate(msg, 2000))
		outcome := "success; approved by " + approver
		if msg != "" {
			outcome = truncate("failure: "+msg, 260) + "; approved by " + approver
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: q.Requester, ActorID: q.requesterID, Action: "plugin.connection", Resource: plugin + "/" + q.Connection, Outcome: outcome,
			Details: map[string]any{"approval": q.ApprovalID, "digest": q.Digest, "approver": approver}})
	}
	var held heldConnection
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &held)
	}
	if err != nil || inputDigest(heldConnectionHandler, map[string]any{"change": raw}) != q.Digest {
		finish("failed", "The approved change could not be read back unchanged")
		return
	}
	var user platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, q.requesterID).Scan(&user.ID, &user.Username, &user.Role); err != nil {
		finish("failed", "The requester's account is no longer active")
		return
	}
	ctx = platform.WithUser(ctx, user)
	p, _, err := m.Plugin(ctx, plugin)
	if err != nil {
		finish("failed", err.Error())
		return
	}
	// The requester must still manage the connection.
	if held.Named {
		if err := m.manages(ctx, &p, held.Workspace); err != nil {
			finish("failed", err.Error())
			return
		}
	} else if user.Role != "admin" {
		finish("failed", "The requester is no longer an administrator")
		return
	}
	enc, _ := json.Marshal(held.Values)
	sealedValues := m.Vault.Seal(string(enc))
	switch {
	case !held.Named:
		tag, err := m.DB.Exec(ctx, `UPDATE plugins SET connection=$3,revision=revision+1,tested_at=NULL,test_ok=NULL,test_error='' WHERE id=$1 AND revision=$2`, p.ID, held.Revision, sealedValues)
		if err != nil || tag.RowsAffected() == 0 {
			finish("failed", "The connection changed while the change waited; make it again")
			return
		}
	case held.ID == "":
		var ws any
		if held.Workspace != "" {
			ws = held.Workspace
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO plugin_connections(id,plugin,name,connection,workspace_id) VALUES($1,$2,$3,$4,$5)`, platform.ID(), p.ID, held.Name, sealedValues, ws); err != nil {
			finish("failed", "Could not add the connection")
			return
		}
	default:
		tag, err := m.DB.Exec(ctx, `UPDATE plugin_connections SET name=$4,connection=$5,revision=revision+1,tested_at=NULL,test_ok=NULL,test_error=''
 WHERE plugin=$1 AND id::text=$2 AND revision=$3`, p.ID, held.ID, held.Revision, held.Name, sealedValues)
		if err != nil || tag.RowsAffected() == 0 {
			finish("failed", "The connection changed while the change waited; make it again")
			return
		}
		m.dropSessions(ctx, p.ID, held.ID)
	}
	finish("done", "")
}
