package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// ApprovalKind is the kind of the Approvals that answer access requests.
const ApprovalKind = "remote-access"

// AccessSettings are Remote Access's just-in-time access settings.
type AccessSettings struct {
	// ApprovalWorkspace is the workspace whose Approvals answer access
	// requests; requests cannot be made without one.
	ApprovalWorkspace     string     `json:"approvalWorkspace"`
	ApprovalWorkspaceName string     `json:"approvalWorkspaceName,omitempty"`
	RequestMaxMinutes     int        `json:"requestMaxMinutes"`
	RequestWaitHours      int        `json:"requestWaitHours"`
	BreakGlassMinutes     int        `json:"breakGlassMinutes"`
	ReviewDays            int        `json:"reviewDays"`
	UpdatedBy             string     `json:"updatedBy,omitempty"`
	UpdatedAt             *time.Time `json:"updatedAt,omitempty"`
}

var defaultAccessSettings = AccessSettings{RequestMaxMinutes: 240, RequestWaitHours: 24, BreakGlassMinutes: 60, ReviewDays: 90}

func (m *Module) accessSettings(ctx context.Context) (AccessSettings, error) {
	s := defaultAccessSettings
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT approval_workspace,request_max_minutes,request_wait_hours,break_glass_minutes,review_days,updated_by,updated_at
 FROM remote_access_settings WHERE tenant_id=$1`, int64(tenant.Of(ctx))).Scan(&s.ApprovalWorkspace, &s.RequestMaxMinutes, &s.RequestWaitHours,
		&s.BreakGlassMinutes, &s.ReviewDays, &s.UpdatedBy, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err == nil {
		s.UpdatedAt = &at
	}
	return s, err
}

func (m *Module) readAccessSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.accessSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the access settings")
		return
	}
	if s.ApprovalWorkspace != "" {
		_ = m.DB.QueryRow(r.Context(), `SELECT name FROM workspaces WHERE id::text=$1`+m.ownedBy(r.Context(), "workspaces", "", 2), s.ApprovalWorkspace, int64(tenant.Of(r.Context()))).Scan(&s.ApprovalWorkspaceName)
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveAccessSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AccessSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.ApprovalWorkspace = strings.ToLower(strings.TrimSpace(in.ApprovalWorkspace))
	switch {
	case in.RequestMaxMinutes < 5 || in.RequestMaxMinutes > maxSessionMinutes:
		platform.Error(w, 400, fmt.Sprintf("Let requests ask for between 5 and %d minutes", maxSessionMinutes))
		return
	case in.RequestWaitHours < 1 || in.RequestWaitHours > 168:
		platform.Error(w, 400, "Let requests wait between 1 and 168 hours for an answer")
		return
	case in.BreakGlassMinutes < 5 || in.BreakGlassMinutes > 480:
		platform.Error(w, 400, "Let break-glass access last between 5 and 480 minutes")
		return
	case in.ReviewDays < 7 || in.ReviewDays > 365:
		platform.Error(w, 400, "Review standing access every 7 to 365 days")
		return
	}
	if in.ApprovalWorkspace != "" {
		var one int
		if !anyUUID.MatchString(in.ApprovalWorkspace) || m.DB.QueryRow(ctx, `SELECT 1 FROM workspaces WHERE id::text=$1`+m.ownedBy(ctx, "workspaces", "", 2), in.ApprovalWorkspace, int64(tenant.Of(ctx))).Scan(&one) != nil {
			platform.Error(w, 400, "Choose a workspace that exists")
			return
		}
	}
	before, err := m.accessSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the access settings")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the access settings")
		return
	}
	defer tx.Rollback(ctx)
	in.UpdatedBy = platform.CurrentUser(r).Username
	if _, err = tx.Exec(ctx, `INSERT INTO remote_access_settings(approval_workspace,request_max_minutes,request_wait_hours,break_glass_minutes,review_days,updated_by,updated_at,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,now(),$7) ON CONFLICT(tenant_id) DO UPDATE SET approval_workspace=$1,request_max_minutes=$2,request_wait_hours=$3,break_glass_minutes=$4,
 review_days=$5,updated_by=$6,updated_at=now()`, in.ApprovalWorkspace, in.RequestMaxMinutes, in.RequestWaitHours, in.BreakGlassMinutes, in.ReviewDays, in.UpdatedBy,
		int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not save the access settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.access.settings", "remote-access-settings", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the access settings")
		return
	}
	out, _ := m.accessSettings(ctx)
	platform.JSON(w, 200, out)
}

// AccessRequest is someone's request for time-boxed access to one
// connection, or a break-glass use.
type AccessRequest struct {
	ID             string     `json:"id"`
	UserID         string     `json:"userId"`
	Username       string     `json:"username"`
	ConnectionID   string     `json:"connectionId"`
	ConnectionName string     `json:"connectionName"`
	Minutes        int        `json:"minutes"`
	Reason         string     `json:"reason"`
	BreakGlass     bool       `json:"breakGlass"`
	State          string     `json:"state"`
	ApprovalID     string     `json:"approvalId,omitempty"`
	Responder      string     `json:"responder,omitempty"`
	Response       string     `json:"response,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	WaitUntil      time.Time  `json:"waitUntil"`
	ResolvedAt     *time.Time `json:"resolvedAt,omitempty"`
	// ExpiresAt is when the access it gave ends; Active says it still
	// lets the person in.
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Active      bool       `json:"active"`
	RevokedBy   string     `json:"revokedBy,omitempty"`
	ReviewState string     `json:"reviewState,omitempty"`
	ReviewedBy  string     `json:"reviewedBy,omitempty"`
	ReviewNote  string     `json:"reviewNote,omitempty"`
	CanCancel   bool       `json:"canCancel"`
	CanRevoke   bool       `json:"canRevoke"`
	CanReview   bool       `json:"canReview"`
	// Fingerprint is what was asked for (fingerprint): a grant counts
	// only while the connection is still that.
	Fingerprint string `json:"-"`
}

// EndInput ends a request or its access, with an optional reason.
type EndInput struct {
	Reason string `json:"reason"`
}

// ReviewInput records the review of a break-glass use.
type ReviewInput struct {
	Note string `json:"note"`
}

// RequestInput asks for access.
type RequestInput struct {
	ConnectionID string `json:"connectionId"`
	Minutes      int    `json:"minutes"`
	Reason       string `json:"reason"`
	BreakGlass   bool   `json:"breakGlass"`
}

// Request limits.
const (
	maxOpenRequests     = 5
	maxBreakGlassPerDay = 3
	minReason           = 10
	minBreakGlassReason = 20
	maxReason           = 500
	maxRequestList      = 500
)

const requestColumns = `q.id::text,q.user_id,q.username,q.connection_id,q.connection_name,q.minutes,q.reason,q.break_glass,
 CASE WHEN q.state='pending' AND q.wait_until<now() THEN 'expired' ELSE q.state END,q.approval_id,q.responder,q.response,q.created_at,q.wait_until,q.resolved_at,
 q.expires_at,q.revoked_at IS NULL AND q.expires_at>now() AND q.state='approved',q.revoked_by,q.review_state,q.reviewed_by,q.review_note,q.fingerprint`

func scanRequest(row pgx.Row) (AccessRequest, error) {
	var q AccessRequest
	err := row.Scan(&q.ID, &q.UserID, &q.Username, &q.ConnectionID, &q.ConnectionName, &q.Minutes, &q.Reason, &q.BreakGlass, &q.State, &q.ApprovalID,
		&q.Responder, &q.Response, &q.CreatedAt, &q.WaitUntil, &q.ResolvedAt, &q.ExpiresAt, &q.Active, &q.RevokedBy, &q.ReviewState, &q.ReviewedBy, &q.ReviewNote, &q.Fingerprint)
	return q, err
}

// activeGrants are a person's approved, unexpired and unrevoked requests,
// by connection (the one that ends last).
func (m *Module) activeGrants(ctx context.Context, userID string) (map[string]AccessRequest, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+requestColumns+` FROM remote_access_requests q WHERE q.tenant_id=$1 AND q.user_id=$2 AND q.state='approved'
 AND q.revoked_at IS NULL AND q.expires_at>$3 ORDER BY q.expires_at LIMIT 200`, int64(tenant.Of(ctx)), userID, m.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]AccessRequest{}
	for rows.Next() {
		q, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out[q.ConnectionID] = q
	}
	return out, rows.Err()
}

func (m *Module) listRequests(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := person(r)
	all := r.URL.Query().Get("scope") == "all"
	if all && u.Role != "admin" {
		platform.Error(w, 403, "Only administrators see everyone's access requests")
		return
	}
	q := `SELECT ` + requestColumns + ` FROM remote_access_requests q WHERE q.tenant_id=$1`
	args := []any{int64(tenant.Of(ctx))}
	if !all {
		q += ` AND q.user_id=$2`
		args = append(args, u.ID)
	}
	rows, err := m.DB.Query(ctx, q+` ORDER BY q.created_at DESC LIMIT `+fmt.Sprint(maxRequestList), args...)
	if err != nil {
		platform.Error(w, 500, "Could not load access requests")
		return
	}
	defer rows.Close()
	out := []AccessRequest{}
	for rows.Next() {
		x, err := scanRequest(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load access requests")
			return
		}
		mine := x.UserID == u.ID
		x.CanCancel = mine && (x.State == "pending" || x.Active)
		x.CanRevoke = u.Role == "admin" && x.Active
		x.CanReview = u.Role == "admin" && x.ReviewState == "pending" && !mine
		out = append(out, x)
	}
	platform.JSON(w, 200, out)
}

// createRequest asks for access to a connection for a while, or uses
// break-glass. The connection must be one a policy lets the person ask
// for (or break glass on); anything else answers as if it did not exist.
func (m *Module) createRequest(w http.ResponseWriter, r *http.Request) {
	var in RequestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u := person(r)
	// Break-glass needs a recent sign-in in a browser or desktop session:
	// never an API key or an AI client.
	if in.BreakGlass && (m.StepUp == nil || !m.StepUp(w, r)) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Break-glass needs a recent sign-in in a browser or desktop session")
		}
		return
	}
	c, err := m.one(ctx, strings.TrimSpace(in.ConnectionID))
	if err != nil {
		platform.Error(w, 404, "Connection not found")
		return
	}
	g, err := m.gateFor(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not check access")
		return
	}
	v := g.judge(ctx, m, c)
	ok := v.Visible && (in.BreakGlass && v.BreakGlass || !in.BreakGlass && v.Request)
	if !ok && !in.BreakGlass && isInventory(c.ID) && g.reaches(ctx, m, c.EnvironmentID) {
		// A Server's own connection, asked for by someone who opens
		// terminals there and whom a policy asks for approval.
		if sv := g.judgeServer(c); sv.Request {
			ok, v.Controls = true, sv.Controls
		}
	}
	if !ok {
		platform.Error(w, 404, "Connection not found")
		return
	}
	need := minReason
	if in.BreakGlass {
		need = minBreakGlassReason
	}
	reason, valid := cleanText(in.Reason, maxReason)
	if !valid || len([]rune(reason)) < need {
		platform.Error(w, 400, fmt.Sprintf("Give a reason of %d to %d characters, without control characters", need, maxReason))
		return
	}
	set, err := m.accessSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the access settings")
		return
	}
	if in.BreakGlass {
		in.Minutes = set.BreakGlassMinutes
	} else if in.Minutes < 5 || in.Minutes > set.RequestMaxMinutes {
		platform.Error(w, 400, fmt.Sprintf("Ask for between 5 and %d minutes", set.RequestMaxMinutes))
		return
	}
	var asks []approverSet
	if !in.BreakGlass {
		if set.ApprovalWorkspace == "" {
			platform.Error(w, 409, "Access requests are not set up yet: an administrator must choose the approval workspace in Access Settings")
			return
		}
		if asks, err = m.approverSets(ctx, set.ApprovalWorkspace, v.Controls.approvals); err != nil {
			if errors.Is(err, errApproversMissing) {
				platform.Error(w, 409, err.Error())
			} else {
				platform.Error(w, 500, "Could not check the approver groups")
			}
			return
		}
	}
	who := platform.CurrentUser(r).Username
	t := int64(tenant.Of(ctx))
	// The limits are counted and the request saved in one transaction,
	// under a lock per person, so requests sent at once cannot pass them.
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the access request")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.remote.request:'||$1::bigint||':'||$2::text))`, t, u.ID); err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not lock the person's requests", "error", err)
		platform.Error(w, 500, "Could not save the access request")
		return
	}
	var open, glass int
	if err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='pending' AND wait_until>now()),count(*) FILTER (WHERE break_glass AND created_at>now()-interval '24 hours')
 FROM remote_access_requests WHERE tenant_id=$1 AND user_id=$2`, t, u.ID).Scan(&open, &glass); err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not count requests", "error", err)
		platform.Error(w, 500, "Could not save the access request")
		return
	}
	switch {
	case !in.BreakGlass && open >= maxOpenRequests:
		platform.Error(w, 429, fmt.Sprintf("You have %d requests waiting; cancel one or wait for an answer", open))
		return
	case in.BreakGlass && glass >= maxBreakGlassPerDay:
		platform.Error(w, 429, fmt.Sprintf("Break-glass access may be used %d times a day; ask an administrator", maxBreakGlassPerDay))
		return
	}
	fp := fingerprint(c, in.Minutes)
	if in.BreakGlass {
		m.breakGlass(ctx, w, r, tx, c, u, who, in.Minutes, reason, fp, v)
		return
	}
	keys := make([]string, len(asks))
	for i := range asks {
		keys[i] = fmt.Sprintf("approvers-%d", i+1)
	}
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO remote_access_requests(user_id,username,connection_id,connection_name,minutes,reason,state,wait_until,fingerprint,approval_keys,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,'pending',now()+make_interval(hours=>$7),$8,$9,$10) RETURNING id::text`, u.ID, who, c.ID, c.Name, in.Minutes, reason, set.RequestWaitHours,
		fp, keys, t).Scan(&id); err != nil || tx.Commit(ctx) != nil {
		slog.ErrorContext(ctx, "Remote Access: could not save a request", "error", err)
		platform.Error(w, 500, "Could not save the access request")
		return
	}
	// One Approval per distinct set of approvers; every one must approve.
	ids := []string{}
	for i, a := range asks {
		opened, err := m.openApproval(ctx, set, id, keys[i], c, u, who, in.Minutes, reason, a)
		if err != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE remote_access_requests SET state='failed',response=$3,resolved_at=now() WHERE id::text=$1 AND tenant_id=$2 AND state='pending'`, id, t, "The approval could not open")
			if m.Approvals != nil {
				m.Approvals.Close(context.WithoutCancel(ctx), ApprovalKind, id)
			}
			slog.ErrorContext(ctx, "Remote Access: could not open an approval", "request", id, "error", err)
			platform.Audit(m.DB, r, "remote.request.create", "remote-request:"+id, "failure")
			platform.Error(w, 500, "Could not ask for approval")
			return
		}
		ids = append(ids, opened.ID)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE remote_access_requests SET approval_id=$3 WHERE id::text=$1 AND tenant_id=$2`, id, t, ids[0])
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "remote.request.create", "remote-request:"+id, "success",
		map[string]any{"connection": c.ID, "name": c.Name, "minutes": in.Minutes, "reason": reason, "approvals": ids}))
	platform.JSON(w, 201, map[string]any{"id": id, "approvalId": ids[0], "approvalIds": ids})
}

// approverSet is who answers one of a request's approvals: the named
// groups of the approval workspace, or administrators when none.
type approverSet struct {
	groups []string
}

var errApproversMissing = errors.New("An approver group of a policy that covers this connection no longer exists. Ask an administrator to fix the policy.")

// approverSets turns the policies' approver group IDs into the groups'
// names. A group that no longer exists refuses the request: it never
// falls back to anyone else.
func (m *Module) approverSets(ctx context.Context, workspace string, sets [][]string) ([]approverSet, error) {
	if len(sets) == 0 {
		sets = [][]string{nil}
	}
	out := []approverSet{}
	for _, ids := range sets {
		names, err := m.approverGroups(ctx, workspace, ids)
		if err != nil {
			return nil, err
		}
		if len(names) != len(ids) {
			return nil, errApproversMissing
		}
		a := approverSet{groups: []string{}}
		for _, id := range ids {
			a.groups = append(a.groups, names[id])
		}
		out = append(out, a)
	}
	return out, nil
}

// openApproval opens one Approval that answers a request: in the approval
// workspace, answered by one set of approvers (groups, or administrators),
// never by the person asking, after a recent sign-in.
func (m *Module) openApproval(ctx context.Context, set AccessSettings, id, key string, c Connection, u platform.User, who string, minutes int, reason string, a approverSet) (approvals.Approval, error) {
	if m.Approvals == nil {
		return approvals.Approval{}, errors.New("approvals are unavailable")
	}
	target := c.Environment
	if c.Host != "" {
		target = c.Host + " through " + c.Environment
	}
	q := approvals.Request{WorkspaceID: set.ApprovalWorkspace, Kind: ApprovalKind, RunID: id, Key: key, SourceID: c.ID, SourceName: "Remote Access",
		Title: "Access to " + c.Name + " for " + who, RequireAuth: true, DisallowSelf: true, StartedBy: u,
		Description: fmt.Sprintf("%s asks to open %s (%s, %s) for %d minutes.\n\nReason: %s", who, c.Name, strings.ToUpper(c.Protocol), target, minutes, reason),
		Timeout:     time.Duration(set.RequestWaitHours) * time.Hour}
	q.StartedBy.Username = who
	if len(a.groups) > 0 {
		q.Groups = a.groups
	} else {
		q.Roles = []string{"admin"}
	}
	return m.Approvals.Open(ctx, q)
}

// RegisterApprovals adds the access request kind to Approvals.
func (m *Module) RegisterApprovals(a *approvals.Module) {
	m.Approvals = a
	a.RegisterKind(ApprovalKind, approvals.Kind{StepUp: true, Permit: m.permitApproval, Resolved: m.approvalResolved})
}

// permitApproval: the person asking never answers their own request, also
// not through another account's delegation, and a request no longer
// waiting cannot be answered.
func (m *Module) permitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	var user, state string
	if err := m.DB.QueryRow(ctx, `SELECT user_id,state FROM remote_access_requests WHERE id::text=$1 AND tenant_id=$2`, a.RunID, int64(tenant.Of(ctx))).Scan(&user, &state); err != nil {
		return false, "The access request is gone"
	}
	if user == u.ID || user == personOf(ctx).ID {
		return false, "You asked for this access; someone else must answer it"
	}
	if state != "pending" {
		return false, "This access request is " + state
	}
	return true, ""
}

// approvalResolved turns an answered Approval into access. A request
// with several Approvals (one per set of approvers) is approved once all
// are; any rejection rejects it. An answer that could not be applied is
// tried again, and the access sweep applies any left over.
func (m *Module) approvalResolved(ctx context.Context, a approvals.Approval) {
	if err := m.applyAnswer(ctx, a); err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not apply an answer; trying again", "request", a.RunID, "error", err)
		go func() {
			bg := context.WithoutCancel(ctx)
			for i, wait := range []time.Duration{time.Second, 5 * time.Second, 30 * time.Second} {
				time.Sleep(wait)
				if err := m.applyAnswer(bg, a); err == nil {
					return
				} else if i == 2 {
					slog.ErrorContext(bg, "Remote Access: could not apply an answer; the access sweep will", "request", a.RunID, "error", err)
				}
			}
		}()
	}
}

// applyAnswer applies one answered Approval to its request. It is safe to
// run more than once for the same answer.
func (m *Module) applyAnswer(ctx context.Context, a approvals.Approval) error {
	t := int64(tenant.Of(ctx))
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var q struct {
		user, conn, username, state, fp string
		minutes                            int
		keys, approved                     []string
	}
	err = tx.QueryRow(ctx, `SELECT user_id,connection_id,username,state,fingerprint,minutes,approval_keys,approved_keys FROM remote_access_requests
 WHERE id::text=$1 AND tenant_id=$2 FOR UPDATE`, a.RunID, t).Scan(&q.user, &q.conn, &q.username, &q.state, &q.fp, &q.minutes, &q.keys, &q.approved)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if q.state != "pending" {
		return nil
	}
	audit := func(action string, details map[string]any) error {
		details["connection"], details["for"], details["approval"], details["message"] = q.conn, q.username, a.ID, a.Message
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: a.Responder, Action: action, Resource: "remote-request:" + a.RunID, Outcome: "success", Details: details})
	}
	closeOthers := false
	switch {
	case a.State != "approved":
		if _, err = tx.Exec(ctx, `UPDATE remote_access_requests SET state='rejected',responder=$3,response=$4,resolved_at=now() WHERE id::text=$1 AND tenant_id=$2`,
			a.RunID, t, a.Responder, a.Message); err != nil {
			return err
		}
		if err = audit("remote.request.reject", map[string]any{}); err != nil {
			return err
		}
		closeOthers = true
	default:
		approved := q.approved
		if !slices.Contains(approved, a.Key) {
			approved = append(approved, a.Key)
		}
		all := true
		for _, k := range q.keys {
			all = all && slices.Contains(approved, k)
		}
		if !all {
			if _, err = tx.Exec(ctx, `UPDATE remote_access_requests SET approved_keys=$3 WHERE id::text=$1 AND tenant_id=$2`, a.RunID, t, approved); err != nil {
				return err
			}
			if err = audit("remote.request.approval", map[string]any{"approved": len(approved), "needed": len(q.keys)}); err != nil {
				return err
			}
			break
		}
		// Every set of approvers said yes: what they approved must still
		// be what the connection is, and a policy must still ask for it.
		if why := m.stillRequestable(ctx, q.user, q.conn, q.fp, q.minutes); why != "" {
			if _, err = tx.Exec(ctx, `UPDATE remote_access_requests SET state='failed',approved_keys=$3,responder=$4,response=$5,resolved_at=now() WHERE id::text=$1 AND tenant_id=$2`,
				a.RunID, t, approved, a.Responder, why); err != nil {
				return err
			}
			if err = audit("remote.request.fail", map[string]any{"reason": why}); err != nil {
				return err
			}
			break
		}
		if _, err = tx.Exec(ctx, `UPDATE remote_access_requests SET state='approved',approved_keys=$3,responder=$4,response=$5,resolved_at=now(),
 expires_at=now()+make_interval(mins=>minutes) WHERE id::text=$1 AND tenant_id=$2`, a.RunID, t, approved, a.Responder, a.Message); err != nil {
			return err
		}
		if err = audit("remote.request.approve", map[string]any{}); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	m.forgetGates()
	if closeOthers && m.Approvals != nil {
		m.Approvals.Close(context.WithoutCancel(ctx), ApprovalKind, a.RunID)
	}
	return nil
}

// stillRequestable says why approved access can no longer be given, or
// "": the connection changed since it was asked for, or no policy asks
// for approval of it for that person any more.
func (m *Module) stillRequestable(ctx context.Context, userID, connection, fp string, minutes int) string {
	c, err := m.one(ctx, connection)
	if err != nil {
		return "The connection is gone"
	}
	if fp != fingerprint(c, minutes) {
		return "The connection changed after access was asked for; ask again"
	}
	u := platform.User{ID: userID}
	if err := m.DB.QueryRow(ctx, `SELECT username,role FROM users WHERE id::text=$1`, userID).Scan(&u.Username, &u.Role); err != nil {
		return "The person who asked is gone"
	}
	g, err := m.gateFor(ctx, u)
	if err != nil {
		return "Access could not be checked; ask again"
	}
	if g.judge(ctx, m, c).Request {
		return ""
	}
	if isInventory(c.ID) && g.reaches(ctx, m, c.EnvironmentID) && g.judgeServer(c).Request {
		return ""
	}
	return "No access policy asks for approval of this connection any more"
}

// breakGlass gives emergency access at once: a reason is required, the
// use is audited loudly, an alert is raised and it waits for a review.
// Recording rules and Connect access to the server still apply. It runs
// in createRequest's transaction, after the limits were counted; the
// request row is the alert's outbox entry, so an alert that could not be
// sent at once is sent by the access sweep.
func (m *Module) breakGlass(ctx context.Context, w http.ResponseWriter, r *http.Request, tx pgx.Tx, c Connection, u platform.User, who string, minutes int, reason, fp string, v verdict) {
	var id string
	var expires time.Time
	if err := tx.QueryRow(ctx, `INSERT INTO remote_access_requests(user_id,username,connection_id,connection_name,minutes,reason,break_glass,state,responder,
 resolved_at,expires_at,wait_until,review_state,fingerprint,tenant_id) VALUES($1,$2,$3,$4,$5,$6,true,'approved','break-glass',now(),now()+make_interval(mins=>$5),now(),'pending',$7,$8)
 RETURNING id::text,expires_at`, u.ID, who, c.ID, c.Name, minutes, reason, fp, int64(tenant.Of(ctx))).Scan(&id, &expires); err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not save break-glass access", "error", err)
		platform.Error(w, 500, "Could not record break-glass access")
		return
	}
	details := map[string]any{"connection": c.ID, "name": c.Name, "minutes": minutes, "reason": reason, "expiresAt": expires, "policies": v.Controls.Policies}
	if err := platform.AuditTx(ctx, tx, r, "remote.breakglass", "remote-request:"+id, "success", nil, details); err != nil || tx.Commit(ctx) != nil {
		// Break-glass that cannot be audited is not given.
		platform.Error(w, 500, "Could not record break-glass access")
		return
	}
	m.forgetGates()
	// Sent after the transaction: delivery may reach outside services.
	go func() {
		nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		m.sendBreakGlassAlert(nctx, id)
	}()
	platform.JSON(w, 201, map[string]any{"id": id, "expiresAt": expires})
}

// sendBreakGlassAlert raises the critical alert of a break-glass use and
// marks it sent; a use whose alert was not sent stays in the outbox.
func (m *Module) sendBreakGlassAlert(ctx context.Context, id string) {
	if m.Notify == nil {
		return
	}
	t := int64(tenant.Of(ctx))
	var who, conn, name, reason string
	var minutes int
	if err := m.DB.QueryRow(ctx, `SELECT username,connection_id,connection_name,reason,minutes FROM remote_access_requests
 WHERE id::text=$1 AND tenant_id=$2 AND break_glass AND alert_sent_at IS NULL`, id, t).Scan(&who, &conn, &name, &reason, &minutes); err != nil {
		return
	}
	env := strings.TrimPrefix(conn, inventoryPrefix)
	if c, err := m.one(ctx, conn); err == nil {
		env = c.EnvironmentID
	}
	e := alerts.Event{Key: "remote_break_glass:" + id, Type: alerts.RemoteBreakGlass, Level: "critical", EnvironmentID: env,
		ResourceKind: "environment", ResourceID: env, ResourceName: name,
		Title:   "Break-glass access to " + name + " by " + who,
		Message: fmt.Sprintf("%s used break-glass access to %s for %d minutes. Reason: %s", who, name, minutes, reason),
		Details: map[string]string{"connection": name, "person": who, "minutes": fmt.Sprint(minutes)}}
	if err := m.Notify(ctx, e); err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not send the break-glass alert; it stays in the outbox", "request", id, "error", err)
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE remote_access_requests SET alert_sent_at=now() WHERE id::text=$1 AND tenant_id=$2`, id, t); err != nil {
		slog.WarnContext(ctx, "Remote Access: could not mark a break-glass alert sent", "request", id, "error", err)
	}
}

// SweepAccess is the access sweep: it sends break-glass alerts left in
// the outbox and applies answers to access requests that could not be
// applied when they were given. Each pass does a bounded amount of work.
func (m *Module) SweepAccess(ctx context.Context) {
	t := int64(tenant.Of(ctx))
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM remote_access_requests WHERE tenant_id=$1 AND break_glass AND alert_sent_at IS NULL
 AND created_at>now()-interval '7 days' ORDER BY created_at LIMIT 50`, t)
	if err == nil {
		ids := []string{}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			m.sendBreakGlassAlert(ctx, id)
		}
	}
	rows, err = m.DB.Query(ctx, `SELECT a.id,a.run_id,a.key,a.state,a.responder,a.message FROM approvals a JOIN remote_access_requests q ON a.kind=$1 AND a.run_id=q.id::text
 WHERE q.tenant_id=$2 AND q.state='pending' AND a.state IN ('approved','rejected') AND NOT a.key=ANY(q.approved_keys) ORDER BY a.resolved_at LIMIT 100`, ApprovalKind, t)
	if err != nil {
		return
	}
	answers := []approvals.Approval{}
	for rows.Next() {
		var a approvals.Approval
		if rows.Scan(&a.ID, &a.RunID, &a.Key, &a.State, &a.Responder, &a.Message) == nil {
			answers = append(answers, a)
		}
	}
	rows.Close()
	for _, a := range answers {
		if err := m.applyAnswer(ctx, a); err != nil {
			slog.WarnContext(ctx, "Remote Access: could not apply an answer", "request", a.RunID, "error", err)
		}
	}
}

// cancelRequest withdraws a waiting request, or ends access it gave early.
func (m *Module) cancelRequest(w http.ResponseWriter, r *http.Request) {
	m.endRequest(w, r, false)
}

// revokeRequest ends the access a request gave, or withdraws a waiting
// one (administrators).
func (m *Module) revokeRequest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.endRequest(w, r, true)
}

func (m *Module) endRequest(w http.ResponseWriter, r *http.Request, admin bool) {
	var in EndInput
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	reason, ok := cleanText(in.Reason, maxReason)
	if !ok {
		platform.Error(w, 400, "Use a reason of up to 500 characters, without control characters")
		return
	}
	ctx := r.Context()
	u := person(r)
	t := int64(tenant.Of(ctx))
	q, err := scanRequest(m.DB.QueryRow(ctx, `SELECT `+requestColumns+` FROM remote_access_requests q WHERE q.id::text=$1 AND q.tenant_id=$2`, r.PathValue("id"), t))
	// Administrators may end anyone's request, through either route.
	if err != nil || !admin && q.UserID != u.ID && u.Role != "admin" {
		platform.Error(w, 404, "Access request not found")
		return
	}
	who := platform.CurrentUser(r).Username
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not end the access")
		return
	}
	defer tx.Rollback(ctx)
	action := "remote.request.revoke"
	var tag int64
	switch {
	case q.State == "pending":
		res, e := tx.Exec(ctx, `UPDATE remote_access_requests SET state='cancelled',resolved_at=now(),response=$3,revoked_by=$4 WHERE id::text=$1 AND tenant_id=$2 AND state='pending'`, q.ID, t, reason, who)
		err, tag, action = e, res.RowsAffected(), "remote.request.cancel"
	case q.Active:
		res, e := tx.Exec(ctx, `UPDATE remote_access_requests SET revoked_at=now(),revoked_by=$3,revoke_reason=$4 WHERE id::text=$1 AND tenant_id=$2 AND revoked_at IS NULL`, q.ID, t, who, reason)
		err, tag = e, res.RowsAffected()
	default:
		platform.Error(w, 409, "This access request is not waiting or active")
		return
	}
	if err != nil || tag == 0 {
		platform.Error(w, 409, "This access request changed; refresh and try again")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, action, "remote-request:"+q.ID, "success", nil, map[string]any{"connection": q.ConnectionID, "for": q.Username, "reason": reason}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not end the access")
		return
	}
	m.forgetGates()
	if action == "remote.request.cancel" && m.Approvals != nil {
		m.Approvals.Close(context.WithoutCancel(ctx), ApprovalKind, q.ID)
	}
	// Sessions this access opened end now on this Core; the live check ends
	// them on any other within its interval.
	m.endSessions(context.WithoutCancel(ctx), q.UserID, q.ConnectionID, "The access request for this connection ended")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// endSessions ends a person's live sessions on a connection that this Core
// runs once the access that opened them is gone, unless they may still
// open it another way (standing access). Terminals opened another way on
// a Server whose own connection's request ended are judged again too.
// Other Cores end theirs at their next live check.
func (m *Module) endSessions(ctx context.Context, userID, connection, reason string) {
	envID, server := strings.CutPrefix(connection, inventoryPrefix)
	m.liveMu.Lock()
	recs := []*recording{}
	for _, r := range m.live {
		if r.userID != userID || r.tenant != tenant.Of(ctx) {
			continue
		}
		if r.launch && r.conn == connection || !r.launch && server && r.envID == envID {
			recs = append(recs, r)
		}
	}
	m.liveMu.Unlock()
	if len(recs) == 0 {
		return
	}
	u := platform.User{ID: userID}
	var c Connection
	var g *gate
	err := m.DB.QueryRow(ctx, `SELECT username,role FROM users WHERE id::text=$1`, userID).Scan(&u.Username, &u.Role)
	if err == nil {
		c, err = m.one(ctx, connection)
	}
	if err == nil {
		g, err = m.gateFor(ctx, u)
	}
	for _, r := range recs {
		if err == nil {
			if r.launch && g.judge(ctx, m, c).Open || !r.launch && g.judgeServer(c).Open {
				continue
			}
		}
		if r.stop != nil {
			r.stop(reason)
		}
	}
}

// reviewRequest records the review of a break-glass use (administrators,
// never the person who used it).
func (m *Module) reviewRequest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ReviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	note, ok := cleanText(in.Note, maxReason)
	if !ok || note == "" {
		platform.Error(w, 400, "Write a review note of up to 500 characters")
		return
	}
	ctx := r.Context()
	u := person(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the review")
		return
	}
	defer tx.Rollback(ctx)
	var user, conn string
	err = tx.QueryRow(ctx, `UPDATE remote_access_requests SET review_state='reviewed',reviewed_by=$3,reviewed_at=now(),review_note=$4
 WHERE id::text=$1 AND tenant_id=$2 AND review_state='pending' AND user_id<>$5 RETURNING user_id,connection_id`, r.PathValue("id"), int64(tenant.Of(ctx)),
		platform.CurrentUser(r).Username, note, u.ID).Scan(&user, &conn)
	if err != nil {
		platform.Error(w, 404, "No break-glass use waits for your review here")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.breakglass.review", "remote-request:"+r.PathValue("id"), "success", nil, map[string]any{"note": note, "connection": conn}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the review")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
