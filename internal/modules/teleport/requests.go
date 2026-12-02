package teleport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	tp "wemanageit/internal/teleport"
)

// approvalKind is the kind of the Approvals mirroring access requests;
// their RunID is <connection>:<request>.
const approvalKind = "teleport"

// Rule says who approves access requests whose roles or resources fit
// Match (a glob such as prod-* or node/db-*): members of Groups in the
// approval workspace, and with SuggestedOnly only the request's
// suggested reviewers among them.
type Rule struct {
	Match         string   `json:"match"`
	Groups        []string `json:"groups"`
	SuggestedOnly bool     `json:"suggestedOnly"`
}

func (m *Module) rules(ctx context.Context, conn string) ([]Rule, error) {
	rows, err := m.DB.Query(ctx, `SELECT match,groups,suggested_only FROM teleport_rules WHERE connection::text=$1 ORDER BY position`, conn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		var r Rule
		if err := rows.Scan(&r.Match, &r.Groups, &r.SuggestedOnly); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ruleFor is the first rule that fits a request, if any.
func ruleFor(rules []Rule, req tp.AccessRequest) (Rule, bool) {
	names := append(slices.Clone(req.Roles), req.Resources...)
	for _, r := range rules {
		for _, n := range names {
			if ok, _ := path.Match(r.Match, n); ok {
				return r, true
			}
		}
	}
	return Rule{}, false
}

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.rules(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not list approval rules")
		return
	}
	platform.JSON(w, 200, list)
}

// saveRules replaces a connection's approval rules, in order.
func (m *Module) saveRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Teleport connection not found")
		return
	}
	var in []Rule
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in) > 100 {
		platform.Error(w, 400, "Use at most 100 approval rules")
		return
	}
	for i := range in {
		in[i].Match = strings.TrimSpace(in[i].Match)
		if _, err := path.Match(in[i].Match, ""); err != nil || in[i].Match == "" || len(in[i].Match) > 200 {
			platform.Error(w, 400, "Use a match such as prod-* or node/db-*")
			return
		}
		if len(in[i].Groups) == 0 {
			platform.Error(w, 400, "Name at least one group for "+in[i].Match)
			return
		}
		if missing := m.missingGroups(r.Context(), c.ApprovalWorkspace, in[i].Groups); len(missing) > 0 {
			platform.Error(w, 400, "No group named "+strings.Join(missing, ", ")+" in the approval workspace")
			return
		}
	}
	if !m.stepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the approval rules")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `DELETE FROM teleport_rules WHERE connection::text=$1`, c.ID); err == nil {
		for i, rule := range in {
			if _, err = tx.Exec(r.Context(), `INSERT INTO teleport_rules(id,connection,position,match,groups,suggested_only) VALUES($1,$2,$3,$4,$5,$6)`,
				platform.ID(), c.ID, i, rule.Match, rule.Groups, rule.SuggestedOnly); err != nil {
				break
			}
		}
	}
	if err == nil {
		err = platform.WriteAudit(r.Context(), tx, platform.Entry(r, "teleport.rules.update", c.ID, "success", map[string]any{"rules": in}))
	}
	if err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save the approval rules")
		return
	}
	platform.JSON(w, 200, in)
}

func (m *Module) missingGroups(ctx context.Context, workspace string, groups []string) []string {
	var missing []string
	for _, g := range groups {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_groups WHERE workspace_id::text=$1 AND lower(name)=lower($2))`, workspace, g).Scan(&ok)
		if !ok {
			missing = append(missing, g)
		}
	}
	return missing
}

// describe is an access request for its approver.
func describe(c Connection, req tp.AccessRequest, servers map[string]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s asks Teleport %s for access.\n\n", req.User, c.Name)
	if len(req.Roles) > 0 {
		fmt.Fprintf(&b, "Roles: %s\n", strings.Join(req.Roles, ", "))
	}
	if len(req.Resources) > 0 {
		names := make([]string, 0, len(req.Resources))
		for _, r := range req.Resources {
			if s := servers[r]; s != "" {
				names = append(names, r+" (Server "+s+")")
			} else {
				names = append(names, r)
			}
		}
		fmt.Fprintf(&b, "Resources: %s\n", strings.Join(names, ", "))
	}
	if req.Reason != "" {
		fmt.Fprintf(&b, "Reason: %s\n", req.Reason)
	}
	if !req.AccessUntil.IsZero() {
		fmt.Fprintf(&b, "Access until: %s\n", req.AccessUntil.UTC().Format("2006-01-02 15:04 MST"))
	}
	if len(req.SuggestedReviewers) > 0 {
		fmt.Fprintf(&b, "Suggested reviewers: %s\n", strings.Join(req.SuggestedReviewers, ", "))
	}
	fmt.Fprintf(&b, "\nApproving or rejecting here approves or denies the request in Teleport. Open it in Teleport: %s/web/requests/%s", webBase(c.ProxyAddress), req.ID)
	return b.String()
}

func title(req tp.AccessRequest) string {
	what := strings.Join(req.Roles, ", ")
	if len(req.Resources) > 0 {
		what = fmt.Sprintf("%d resources", len(req.Resources))
		if len(req.Resources) == 1 {
			what = req.Resources[0]
		}
	}
	t := "Teleport Access Request: " + req.User + " wants " + what
	if len([]rune(t)) > 200 {
		t = string([]rune(t)[:199]) + "…"
	}
	return t
}

// syncRequests opens an Approval for each new pending request and closes
// the Approvals of requests resolved in Teleport.
func (m *Module) syncRequests(ctx context.Context, c Connection) {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cl, err := m.cluster(cctx, c)
	if err != nil {
		return
	}
	list, err := cl.AccessRequests(cctx)
	if err != nil {
		slog.ErrorContext(ctx, "Teleport: could not read access requests", "connection", c.Name, "error", errorText(err))
		return
	}
	rules, err := m.rules(cctx, c.ID)
	if err != nil {
		return
	}
	servers := m.resourceServers(cctx, c.ID)
	listed := map[string]tp.AccessRequest{}
	changed := false
	for _, req := range list {
		listed[req.ID] = req
		if req.State != "pending" {
			continue
		}
		var known bool
		_ = m.DB.QueryRow(cctx, `SELECT approval_id IS NOT NULL FROM teleport_requests WHERE connection::text=$1 AND request_id=$2`, c.ID, req.ID).Scan(&known)
		if known {
			continue
		}
		if err := m.openApproval(cctx, c, req, rules, servers); err != nil {
			slog.ErrorContext(ctx, "Teleport: could not open an Approval for an access request", "connection", c.Name, "request", req.ID, "error", err)
			continue
		}
		changed = true
	}
	rows, err := m.DB.Query(cctx, `SELECT request_id,apply_state,apply_approve FROM teleport_requests WHERE connection::text=$1 AND state='pending'`, c.ID)
	if err != nil {
		return
	}
	type waiting struct {
		id, apply string
		approve   bool
	}
	var open []waiting
	for rows.Next() {
		var w waiting
		if rows.Scan(&w.id, &w.apply, &w.approve) == nil {
			open = append(open, w)
		}
	}
	rows.Close()
	for _, w := range open {
		req, ok := listed[w.id]
		if ok && req.State == "pending" {
			continue
		}
		state, approval := "expired", "cancelled"
		if ok {
			state = req.State
			if req.State == "approved" || req.State == "promoted" {
				approval = "approved"
			} else if req.State == "denied" {
				approval = "rejected"
			}
		}
		reviewer := "Teleport"
		if req.Reviewer != "" {
			reviewer = "Teleport: " + req.Reviewer
		}
		// An answer from WeManageIt that Teleport applied before the reply
		// was seen, or that lost to an answer given in Teleport.
		apply := w.apply
		if w.apply == "pending" {
			apply = "applied"
			if (approval == "approved") != w.approve || approval == "cancelled" {
				apply = "conflict"
				_ = platform.WriteAudit(cctx, m.DB, platform.AuditEntry{Actor: "teleport", Action: "teleport.approval.conflict", Resource: c.ID + ":" + w.id, Outcome: "failure",
					Category: "authorization", Details: map[string]any{"teleportState": state, "approved": w.approve}})
			}
		}
		_, _ = m.DB.Exec(cctx, `UPDATE teleport_requests SET state=$3,apply_state=$4,updated_at=now() WHERE connection::text=$1 AND request_id=$2`, c.ID, w.id, state, apply)
		settled, err := m.Approvals.Settle(cctx, approvalKind, c.ID+":"+w.id, "request", approval, reviewer, req.ResolveReason)
		if err == nil && settled {
			changed = true
		}
	}
	if changed {
		m.publish(ctx, "/approvals", "/teleport/connections/"+c.ID)
	}
}

// resourceServers maps node/<id> to Server names, for descriptions.
func (m *Module) resourceServers(ctx context.Context, conn string) map[string]string {
	out := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT 'node/'||n.node_id,e.name FROM teleport_nodes n JOIN environments e ON e.id::text=n.server_id WHERE n.connection::text=$1`, conn)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out
}

func (m *Module) openApproval(ctx context.Context, c Connection, req tp.AccessRequest, rules []Rule, servers map[string]string) error {
	if m.Approvals == nil {
		return errors.New("approvals are unavailable")
	}
	rule, matched := ruleFor(rules, req)
	q := approvals.Request{WorkspaceID: c.ApprovalWorkspace, Kind: approvalKind, RunID: c.ID + ":" + req.ID, Key: "request", SourceID: c.ID, SourceName: "Teleport " + c.Name,
		Title: title(req), Description: describe(c, req, servers), RequireAuth: true, DisallowSelf: true}
	switch {
	case matched:
		q.Groups = rule.Groups
	case len(c.DefaultApprovers) > 0:
		q.Groups = c.DefaultApprovers
	default:
		q.Roles = []string{"admin"}
	}
	q.Timeout = approvals.MaxTimeout
	if !req.Expires.IsZero() {
		q.Timeout = min(time.Until(req.Expires), approvals.MaxTimeout)
	}
	if q.Timeout < time.Minute {
		q.Timeout = time.Minute
	}
	a, err := m.Approvals.Open(ctx, q)
	if err != nil && len(q.Groups) > 0 {
		// A group renamed or removed since the rule was saved: admins
		// approve instead, and the description says why.
		q.Groups, q.Roles = nil, []string{"admin"}
		q.Description += "\n\nThe approval rule's groups (" + strings.Join(rule.Groups, ", ") + ") no longer exist, so administrators approve it."
		a, err = m.Approvals.Open(ctx, q)
	}
	if err != nil {
		return err
	}
	var expires any
	if !req.Expires.IsZero() {
		expires = req.Expires
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO teleport_requests(connection,request_id,user_name,state,suggested,suggested_only,approval_id,expires_at)
 VALUES($1,$2,$3,'pending',$4,$5,$6,$7) ON CONFLICT(connection,request_id) DO UPDATE SET approval_id=$6,state='pending',updated_at=now()`,
		c.ID, req.ID, req.User, nonNil(req.SuggestedReviewers), matched && rule.SuggestedOnly, a.ID, expires)
	return err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// splitRun is an Approval's connection and request.
func splitRun(run string) (string, string, bool) {
	return strings.Cut(run, ":")
}

// permitApproval stops someone approving their own request through a
// WeManageIt account that maps to the requester, and applies a rule's
// Suggested Reviewers Only.
func (m *Module) permitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	conn, req, ok := splitRun(a.RunID)
	if !ok {
		return false, "This Teleport approval is invalid"
	}
	c, err := m.load(ctx, conn)
	if err != nil {
		return false, "The Teleport connection is gone"
	}
	var requester string
	var suggested []string
	var suggestedOnly bool
	if err := m.DB.QueryRow(ctx, `SELECT user_name,suggested,suggested_only FROM teleport_requests WHERE connection::text=$1 AND request_id=$2`, conn, req).Scan(&requester, &suggested, &suggestedOnly); err != nil {
		return false, "The Teleport access request is unknown"
	}
	mapped := m.teleportUser(ctx, c, u.ID)
	if mapped != "" && strings.EqualFold(mapped, requester) {
		return false, "You asked for this access in Teleport; someone else must approve it"
	}
	if suggestedOnly && !slices.ContainsFunc(suggested, func(s string) bool { return strings.EqualFold(s, mapped) }) {
		return false, "Only the request's suggested reviewers may answer it"
	}
	return true, ""
}

// approvalResolved queues an answer given in WeManageIt and applies it in
// Teleport at once when it can; otherwise the loop retries it.
func (m *Module) approvalResolved(ctx context.Context, a approvals.Approval) {
	conn, req, ok := splitRun(a.RunID)
	if !ok {
		return
	}
	approve := a.State == "approved"
	verb := "Rejected"
	if approve {
		verb = "Approved"
	}
	reason := verb + " in WeManageIt by " + a.Responder
	if a.Message != "" {
		reason += ": " + a.Message
	}
	if _, err := m.DB.Exec(ctx, `UPDATE teleport_requests SET apply_state='pending',apply_approve=$3,apply_reason=$4,applied_by=$5,attempts=0,next_at=now(),last_error='',updated_at=now()
 WHERE connection::text=$1 AND request_id=$2`, conn, req, approve, reason, a.Responder); err != nil {
		slog.ErrorContext(ctx, "Teleport: could not queue the answer to an access request", "request", req, "error", err)
		return
	}
	c, err := m.load(ctx, conn)
	if err != nil {
		return
	}
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	m.apply(actx, c, req)
}

// applyDue applies queued answers whose retry time has come.
func (m *Module) applyDue(ctx context.Context, c Connection) {
	rows, err := m.DB.Query(ctx, `SELECT request_id FROM teleport_requests WHERE connection::text=$1 AND apply_state='pending' AND (next_at IS NULL OR next_at<=now()) LIMIT 50`, c.ID)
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
		m.apply(ctx, c, id)
	}
}

// apply sets a request's state in Teleport from the queued answer.
func (m *Module) apply(ctx context.Context, c Connection, req string) {
	var approve bool
	var reason, by string
	var attempts int
	var expires *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT apply_approve,apply_reason,applied_by,attempts,expires_at FROM teleport_requests WHERE connection::text=$1 AND request_id=$2 AND apply_state='pending'`,
		c.ID, req).Scan(&approve, &reason, &by, &attempts, &expires); err != nil {
		return
	}
	cl, err := m.cluster(ctx, c)
	if err == nil {
		err = cl.SetRequestState(ctx, req, approve, reason, map[string][]string{"wemanageit/approver": {by}})
	}
	entry := platform.AuditEntry{Actor: by, ActorID: "", Action: "teleport.approval.apply", Resource: c.ID + ":" + req, Outcome: "success", Category: "authorization",
		Details: map[string]any{"approved": approve, "cluster": c.Cluster}}
	if err == nil {
		state := "denied"
		if approve {
			state = "approved"
		}
		_, _ = m.DB.Exec(ctx, `UPDATE teleport_requests SET apply_state='applied',state=$3,last_error='',updated_at=now() WHERE connection::text=$1 AND request_id=$2`, c.ID, req, state)
		_ = platform.WriteAudit(ctx, m.DB, entry)
		m.publish(ctx, "/approvals", "/teleport/connections/"+c.ID)
		return
	}
	msg := errorText(err)
	low := strings.ToLower(msg)
	final := strings.Contains(low, "already") || strings.Contains(low, "not found") || expires != nil && time.Now().After(*expires)
	next := time.Duration(min(attempts+1, 20)) * 30 * time.Second
	if final {
		_, _ = m.DB.Exec(ctx, `UPDATE teleport_requests SET apply_state='failed',attempts=attempts+1,last_error=$3,updated_at=now() WHERE connection::text=$1 AND request_id=$2`, c.ID, req, msg)
		entry.Action, entry.Outcome = "teleport.approval.apply.failed", "failure"
		entry.Details = map[string]any{"approved": approve, "error": msg}
		_ = platform.WriteAudit(ctx, m.DB, entry)
	} else {
		_, _ = m.DB.Exec(ctx, `UPDATE teleport_requests SET attempts=attempts+1,next_at=now()+make_interval(secs => $3),last_error=$4,updated_at=now() WHERE connection::text=$1 AND request_id=$2`,
			c.ID, req, next.Seconds(), msg)
	}
	m.publish(ctx, "/approvals", "/teleport/connections/"+c.ID)
}

// ApprovalStatus is what the Approval dialog shows for a Teleport
// access request: whether the answer given here is applied in Teleport.
type ApprovalStatus struct {
	Connection string `json:"connection"`
	Name       string `json:"name"`
	Request    string `json:"request"`
	State      string `json:"state"`
	// ApplyState is "", pending (not yet applied, retried), applied,
	// failed or conflict (Teleport was answered differently).
	ApplyState string `json:"applyState"`
	Error      string `json:"error,omitempty"`
	WebURL     string `json:"webUrl"`
}

func (m *Module) approvalStatus(w http.ResponseWriter, r *http.Request) {
	a, err := m.Approvals.ByID(r.Context(), r.PathValue("id"))
	// Seen by those who see the Approval: administrators and members of
	// its workspace.
	if u := platform.CurrentUser(r); err == nil && u.Role != "admin" {
		var member bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2)`, a.WorkspaceID, u.ID).Scan(&member)
		if !member {
			err = errors.New("not a member")
		}
	}
	if err != nil || a.Kind != approvalKind {
		platform.Error(w, 404, "Teleport approval not found")
		return
	}
	conn, req, _ := splitRun(a.RunID)
	c, err := m.load(r.Context(), conn)
	if err != nil {
		platform.Error(w, 404, "Teleport connection not found")
		return
	}
	out := ApprovalStatus{Connection: c.ID, Name: c.Name, Request: req, WebURL: webBase(c.ProxyAddress) + "/web/requests/" + req}
	if err := m.DB.QueryRow(r.Context(), `SELECT state,apply_state,last_error FROM teleport_requests WHERE connection::text=$1 AND request_id=$2`, conn, req).Scan(&out.State, &out.ApplyState, &out.Error); err != nil {
		platform.Error(w, 404, "Teleport access request not found")
		return
	}
	platform.JSON(w, 200, out)
}
