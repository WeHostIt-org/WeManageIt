package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Guarded connection fields (API 15, pluginkit/api15.go). A connection
// field can decide what a guarded action does, such as a mapping that
// names the request a platform's terminate sends. Whoever may change the
// field could otherwise point a mild action (suspend, without approval)
// at a destructive request. So a change to such a field needs what the
// strongest action it steers needs: the connection's name typed, a recent
// sign-in, and, when one of those actions needs an approval, the
// strictest of their approvals. Core keeps the change, sealed, until then
// and applies exactly it, if neither the connection nor the plugin has
// changed meanwhile and every check still passes for the requester.
//
// A change to an existing connection's guarded field is saved alone, so
// the approver sees the whole change: other fields, switches or the name
// changed with it are refused. A new connection's other values are listed
// in the approval instead (secrets never are).

// heldConnectionHandler marks a kept connection change among the plugin's
// approval requests.
const heldConnectionHandler = "@connection"

// maxHeldDescription bounds an approval's description of a kept change:
// a change that cannot be shown in full is not kept (approvals.go allows
// 10000 characters for a plugin approval).
const maxHeldDescription = 10000

// heldConnection is a connection change kept for an approval.
type heldConnection struct {
	// Named is a named connection's change (API 3): ID is "" for a new one.
	Named     bool              `json:"named"`
	ID        string            `json:"id,omitempty"`
	Name      string            `json:"name,omitempty"`
	Workspace string            `json:"workspace,omitempty"`
	Revision  int               `json:"revision"`
	Values    map[string]string `json:"values"`
	// Version and Bundle are the plugin's version and bundle digest when
	// the change was asked for: an update meanwhile fails the change.
	Version string `json:"version,omitempty"`
	Bundle  string `json:"bundle,omitempty"`
}

// checkConnectionValues runs every check a connection save runs, for a
// named connection of owner (named) or the plugin's own (not named), and
// returns the values to keep. The same checks run again, as the
// requester, before a kept change is applied.
func (m *Module) checkConnectionValues(ctx context.Context, p *Installed, in, old map[string]string, owner string, named bool) (map[string]string, error) {
	fields := p.Manifest.Connection.Fields
	if err := secretsFollowAddress(fields, in, old); err != nil {
		return nil, err
	}
	values, err := checkValues(fields, in, old)
	if err != nil {
		return nil, err
	}
	if named {
		err = m.checkAgentsFor(ctx, p, values, owner)
	} else {
		err = m.checkAgents(ctx, fields, values)
	}
	if err == nil {
		err = checkRoutes(&p.Manifest, values)
	}
	if err == nil {
		err = p.Manifest.CheckConsolePorts(values)
	}
	if err == nil {
		err = p.Manifest.CheckFolders(values)
	}
	if err == nil && named && owner != "" {
		_, private := m.enabled(ctx, p.ID, owner)
		err = checkWorkspaceHosts(&p.Manifest, values, private)
	}
	if err != nil {
		return nil, err
	}
	return values, nil
}

// heldApproval is who may approve a kept change: the strictest approval
// among the handlers the changed fields steer.
type heldApproval struct {
	Approvers string
	Roles     []string
	Groups    []string
	Timeout   time.Duration
}

// strictestApproval maps the steered handlers' approvals as requestApproval
// does, combined so that the change needs every constraint any of them
// has: Core administrators when one asks for them (or any asks for
// workspace administrators of a connection outside a workspace), the
// groups named, and the shortest wait. Workspace administrators approve
// only when every steered handler allows them.
func strictestApproval(mf *pluginkit.Manifest, handlers []string, workspace string) heldApproval {
	out := heldApproval{}
	admins, wsAdmins, all := false, false, true
	for _, name := range handlers {
		a := mf.Handlers[name].Approval
		if a == nil {
			continue
		}
		switch {
		case a.Approvers == "admins":
			admins, all = true, false
		case a.Approvers == "workspace-admins":
			wsAdmins = true
		case strings.HasPrefix(a.Approvers, "group:"):
			all = false
			if g := strings.TrimPrefix(a.Approvers, "group:"); !slices.Contains(out.Groups, g) {
				out.Groups = append(out.Groups, g)
			}
		}
		if t := a.Timeout(); out.Timeout == 0 || t < out.Timeout {
			out.Timeout = t
		}
	}
	slices.Sort(out.Groups)
	switch {
	case all && wsAdmins && workspace != "":
		out.Approvers = "workspace-admins"
	case len(out.Groups) > 0 && !admins && !wsAdmins:
		out.Approvers = "group:" + strings.Join(out.Groups, ",")
	default:
		out.Approvers, out.Roles = "admins", []string{"admin"}
		if len(out.Groups) > 0 {
			out.Approvers += "+group:" + strings.Join(out.Groups, ",")
		}
	}
	return out
}

// fenced shows a value in a Markdown code fence longer than any run of
// backticks in it, so the value cannot close the fence.
func fenced(v string) string {
	run, longest := 0, 0
	for _, c := range v {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "\n" + v + "\n" + fence
}

// guardFields applies a guarded field change's guards. confirmName is the
// name to type: the stored name of an existing connection. It reports
// whether it answered the request: refused, or kept for an approval.
func (m *Module) guardFields(w http.ResponseWriter, r *http.Request, p *Installed, confirmName, confirmed string, old map[string]string, held heldConnection) bool {
	g := p.Manifest.ChangedFieldGuard(old, held.Values)
	if g == nil {
		return false
	}
	ctx := r.Context()
	what := strings.Join(g.Fields, ", ")
	if strings.TrimSpace(confirmed) != strings.TrimSpace(confirmName) {
		platform.Error(w, 400, fmt.Sprintf("Changing %s steers guarded actions, so type the connection's name, %s, to confirm", what, confirmName))
		return true
	}
	isNew := (held.Named && held.ID == "") || (!held.Named && len(old) == 0)
	if !isNew {
		// Saved alone, so the approver and the audit see the whole change.
		var others []string
		for _, f := range p.Manifest.Connection.Fields {
			// A secret typed again (an address move needs it) goes with the
			// change; the approval says it was set, never its value.
			if len(f.Guards) == 0 && f.Type != "secret" && strings.TrimSpace(old[f.ID]) != strings.TrimSpace(held.Values[f.ID]) {
				others = append(others, f.Label)
			}
		}
		if held.Named && strings.TrimSpace(held.Name) != strings.TrimSpace(confirmName) {
			others = append(others, "the name")
		}
		if len(others) > 0 {
			platform.Error(w, 400, fmt.Sprintf("Save the change to %s on its own: it steers guarded actions. Save %s separately.", what, strings.Join(others, ", ")))
			return true
		}
		// Only the current revision may be changed.
		current := -1
		if held.Named {
			_ = m.DB.QueryRow(ctx, `SELECT revision FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, p.ID, held.ID).Scan(&current)
		} else {
			_ = m.DB.QueryRow(ctx, `SELECT revision FROM plugins WHERE id=$1`, p.ID).Scan(&current)
		}
		if current != held.Revision {
			platform.Error(w, 409, "The connection changed since you opened it; reload and try again")
			return true
		}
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
	u := platform.CurrentUser(r)
	held.Version, held.Bundle = p.Version, p.SHA256
	raw, _ := json.Marshal(held)
	digest := inputDigest(heldConnectionHandler, map[string]any{"change": string(raw)})
	a := strictestApproval(&p.Manifest, g.Approvals, held.Workspace)
	ws := workspaces.DefaultID
	if held.Workspace != "" {
		ws = held.Workspace
	}
	id := platform.ID()
	q := approvals.Request{WorkspaceID: ws, Kind: "plugin", RunID: id, Key: "connection", SourceID: p.ID, SourceName: p.Manifest.Name,
		Title: truncate(p.Manifest.Name+": change "+what+" of "+confirmName, 200), RequireAuth: true, DisallowSelf: true, SoleAdmin: true, StartedBy: u,
		Roles: a.Roles, Groups: a.Groups, Timeout: a.Timeout}
	var desc strings.Builder
	fmt.Fprintf(&desc, "%s asks to change **%s** of the %s connection %s. These settings decide what guarded actions send, so the change waits for an approval.\n\n", u.Username, what, p.Manifest.Name, confirmName)
	for _, f := range p.Manifest.Connection.Fields {
		if len(f.Guards) == 0 || strings.TrimSpace(old[f.ID]) == strings.TrimSpace(held.Values[f.ID]) {
			continue
		}
		fmt.Fprintf(&desc, "%s before:\n%s\n%s after:\n%s\n\n", f.Label, fenced(old[f.ID]), f.Label, fenced(held.Values[f.ID]))
	}
	if !isNew {
		for _, f := range p.Manifest.Connection.Fields {
			if f.Type == "secret" && old[f.ID] != held.Values[f.ID] {
				fmt.Fprintf(&desc, "%s: set again (not shown)\n\n", f.Label)
			}
		}
	}
	if isNew {
		desc.WriteString("This is a new connection. Its other settings:\n\n")
		for _, f := range p.Manifest.Connection.Fields {
			v, ok := held.Values[f.ID]
			if len(f.Guards) > 0 || !ok || v == "" {
				continue
			}
			if f.Type == "secret" {
				fmt.Fprintf(&desc, "%s: set (not shown)\n\n", f.Label)
				continue
			}
			fmt.Fprintf(&desc, "%s:\n%s\n\n", f.Label, fenced(v))
		}
	}
	fmt.Fprintf(&desc, "Approving saves exactly this change (digest %s), if neither the connection nor the plugin has changed meanwhile.", digest[:16])
	if desc.Len() > maxHeldDescription {
		platform.Error(w, 400, "This change is too large to show an approver in full; make it in smaller steps")
		return true
	}
	q.Description = desc.String()
	var wsArg any
	if held.Workspace != "" {
		wsArg = held.Workspace
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO plugin_approval_requests(id,plugin,connection,scope,handler,input,digest,requester,requester_name,workspace_id,approvers)
 VALUES($1,$2,$3,'',$4,$5,$6,$7,$8,$9,$10)`, id, p.ID, held.ID, heldConnectionHandler, m.Vault.Seal(string(raw)), digest, u.ID, u.Username, wsArg, a.Approvers); err != nil {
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
	msg := "Waiting for another administrator's approval"
	if own := m.Approvals.OwnAnswer(ctx, approval); own != "" {
		msg = own
	}
	platform.JSON(w, 202, map[string]any{"approval": map[string]any{"id": approval.ID, "request": id, "state": approval.State, "expiresAt": approval.ExpiresAt},
		"result": map[string]any{"message": msg}})
	return true
}

// applyHeldConnection saves an approved connection change as its
// requester, if they still manage the connection, neither it nor the
// plugin has changed, and every check still passes.
func (m *Module) applyHeldConnection(ctx context.Context, q ApprovalRequest, plugin, sealed, approver string) {
	switches := ""
	finish := func(state, msg string) {
		_, _ = m.DB.Exec(ctx, `UPDATE plugin_approval_requests SET state=$2,error=$3,resolved_at=now() WHERE id=$1`, q.ID, state, truncate(msg, 2000))
		outcome := "success; approved by " + approver + switches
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
	p, current, err := m.Plugin(ctx, plugin)
	if err != nil {
		finish("failed", err.Error())
		return
	}
	if p.Version != held.Version || p.SHA256 != held.Bundle {
		finish("failed", "The plugin was updated while the change waited; make it again")
		return
	}
	// The requester must still manage the connection.
	if held.Named {
		if err := m.manages(ctx, &p, held.Workspace); err != nil {
			finish("failed", err.Error())
			return
		}
		current = map[string]string{}
		if held.ID != "" {
			if current, _, err = m.connectionValues(ctx, &p, held.ID); err != nil {
				finish("failed", err.Error())
				return
			}
		}
	} else if user.Role != "admin" {
		finish("failed", "The requester is no longer an administrator")
		return
	}
	// Every check a save runs, again, as the requester.
	values, err := m.checkConnectionValues(ctx, &p, held.Values, current, held.Workspace, held.Named)
	if err != nil {
		finish("failed", err.Error())
		return
	}
	if !maps.Equal(values, held.Values) {
		finish("failed", "The connection changed while the change waited; make it again")
		return
	}
	switches = switchChanges(p.Manifest.Connection.Fields, current, values)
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
