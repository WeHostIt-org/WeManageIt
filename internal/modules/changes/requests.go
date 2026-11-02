package changes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// ApprovalKind is the approvals kind of change requests.
const ApprovalKind = "change"

// RequestInput asks for approval of a change a freeze holds: the change a
// refusal described (decision.change), and why it cannot wait.
type RequestInput struct {
	Kind     string   `json:"kind"`
	Resource string   `json:"resource"`
	Label    string   `json:"label"`
	Class    string   `json:"class"`
	Servers  []string `json:"servers"`
	Stacks   []string `json:"stacks"`
	Origin   string   `json:"origin,omitempty"`
	Reason   string   `json:"reason"`
}

const requestColumns = `r.id::text,r.number,r.freeze_ids::text[],ARRAY(SELECT f.title FROM change_freezes f WHERE f.id=ANY(r.freeze_ids) ORDER BY f.title),COALESCE(r.approval_id::text,''),
 r.kind,r.resource,r.label,r.class,r.servers::text[],r.stacks::text[],r.origin,r.requested_by::text,r.requested_by_name,r.reason,r.state,r.responder,r.pass_until,COALESCE(r.job_id::text,''),r.created_at,r.resolved_at`

func scanRequest(row pgx.Row) (ChangeRequest, error) {
	var c ChangeRequest
	err := row.Scan(&c.ID, &c.Number, &c.FreezeIDs, &c.Freezes, &c.ApprovalID, &c.Kind, &c.Resource, &c.Label, &c.Class, &c.Servers, &c.Stacks, &c.Origin,
		&c.requesterID, &c.RequestedBy, &c.Reason, &c.State, &c.Responder, &c.PassUntil, &c.JobID, &c.CreatedAt, &c.ResolvedAt)
	return c, err
}

// openRequest records a change request and opens its approval with the
// strictest approval freeze's policy. An open request for the same change
// by the same person is returned as it is.
func (m *Module) openRequest(ctx context.Context, req Request, d Decision, reason string, u platform.User) (ChangeRequest, error) {
	fp := req.Fingerprint()
	if c, err := scanRequest(m.DB.QueryRow(ctx, `SELECT `+requestColumns+` FROM change_requests r WHERE fingerprint=$1 AND requested_by::text=$2 AND (state='waiting' OR (state='approved' AND pass_until>$3)) ORDER BY created_at DESC LIMIT 1`, fp, u.ID, m.now())); err == nil {
		return c, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	ids := freezeIDs(d)
	var policy ApprovalPolicy
	titles := []string{}
	for _, ref := range d.Freezes {
		if ref.Mode != "approval" {
			continue
		}
		titles = append(titles, ref.Title)
		f, err := scanFreeze(m.DB.QueryRow(ctx, `SELECT `+freezeColumns+` FROM change_freezes WHERE id::text=$1`, ref.ID))
		if err == nil && policy.Workspace == "" && len(policy.Groups) == 0 {
			policy = f.Approval
		}
	}
	if len(titles) == 0 {
		return ChangeRequest{}, errors.New("No freeze holds this change for approval")
	}
	if policy.ExpiresHours <= 0 {
		policy.ExpiresHours = 24
	}
	if policy.PassMinutes <= 0 {
		policy.PassMinutes = 60
	}
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return ChangeRequest{}, err
	}
	defer tx.Rollback(ctx)
	label := req.Label
	if label == "" {
		label = req.Kind
	}
	servers, stacks := uuids(req.Servers), uuids(req.Stacks)
	if _, err = tx.Exec(ctx, `INSERT INTO change_requests(id,freeze_ids,kind,resource,label,class,servers,stacks,fingerprint,origin,requested_by,requested_by_name,reason)
 VALUES($1,$2::uuid[],$3,$4,$5,$6,$7::uuid[],$8::uuid[],$9,$10,$11,$12,$13)`,
		id, ids, req.Kind, req.Resource, label, d.Class, servers, stacks, fp, req.Origin, u.ID, actorName(u), reason); err != nil {
		return ChangeRequest{}, err
	}
	var number int64
	_ = tx.QueryRow(ctx, `SELECT number FROM change_requests WHERE id=$1`, id).Scan(&number)
	if m.Approvals != nil {
		where := fmt.Sprintf("%d Servers", len(servers))
		if len(servers) == 1 {
			var name string
			if tx.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, servers[0]).Scan(&name) == nil {
				where = name
			}
		}
		desc := fmt.Sprintf("%s asks to make a change during change freeze %s: %s on %s.", actorName(u), strings.Join(titles, ", "), label, where)
		if reason != "" {
			desc += "\n\nReason: " + reason
		}
		desc += fmt.Sprintf("\n\nOnce approved, it may be started within %d minutes.", policy.PassMinutes)
		a, err := m.Approvals.Open(ctx, approvals.Request{WorkspaceID: firstNonEmpty(policy.Workspace, workspaces.DefaultID), Kind: ApprovalKind, RunID: id, Key: "request",
			SourceID: id, SourceName: fmt.Sprintf("CHG-%d", number), Title: truncate("Change During Freeze: "+label, 200), Description: desc,
			DisallowSelf: !policy.AllowSelf, Groups: policy.Groups, Roles: policy.Roles, Timeout: time.Duration(policy.ExpiresHours) * time.Hour, StartedBy: u})
		if err != nil {
			return ChangeRequest{}, err
		}
		if _, err = tx.Exec(ctx, `UPDATE change_requests SET approval_id=$2 WHERE id=$1`, id, a.ID); err != nil {
			return ChangeRequest{}, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'change.request.create',$2,'success')`, actorName(u), id); err != nil {
		return ChangeRequest{}, err
	}
	if err = live.Publish(ctx, tx, "/changes"); err != nil {
		return ChangeRequest{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ChangeRequest{}, err
	}
	return scanRequest(m.DB.QueryRow(ctx, `SELECT `+requestColumns+` FROM change_requests r WHERE id=$1`, id))
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// ApprovalResolved records the answer to a change request's approval.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	var minutes int
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(MAX(NULLIF((f.approval->>'passMinutes')::int,0)),60) FROM change_requests r JOIN change_freezes f ON f.id=ANY(r.freeze_ids) WHERE r.id::text=$1`, a.RunID).Scan(&minutes)
	state := map[string]string{"approved": "approved", "rejected": "rejected", "cancelled": "cancelled"}[a.State]
	if state == "" {
		state = "expired"
	}
	var pass any
	if state == "approved" {
		pass = m.now().Add(time.Duration(minutes) * time.Minute)
	}
	tag, err := m.DB.Exec(ctx, `UPDATE change_requests SET state=$2,responder=$3,pass_until=$4,resolved_at=now() WHERE id::text=$1 AND state='waiting'`, a.RunID, state, a.Responder, pass)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'change.request.'||$2,$3,'success')`, firstNonEmpty(a.Responder, "system"), state, a.RunID)
	_ = live.Publish(ctx, m.DB, "/changes")
}

func (m *Module) listRequests(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	state := r.URL.Query().Get("state")
	rows, err := m.DB.Query(r.Context(), `SELECT `+requestColumns+` FROM change_requests r WHERE ($1='' OR r.state=$1) ORDER BY r.created_at DESC LIMIT 500`, state)
	if err != nil {
		platform.Error(w, 500, "Could not load change requests")
		return
	}
	defer rows.Close()
	out := []ChangeRequest{}
	for rows.Next() {
		c, err := scanRequest(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load change requests")
			return
		}
		if u.Role == "admin" || c.requesterID == u.ID || m.readsAll(r.Context(), u, c.Servers, c.Stacks) {
			out = append(out, c)
		}
	}
	platform.JSON(w, 200, out)
}

// readsAll reports whether u may read every Server and Stack listed (and
// at least one is listed).
func (m *Module) readsAll(ctx context.Context, u platform.User, servers, stacks []string) bool {
	if u.Role == "admin" {
		return true
	}
	if m.CanRead == nil || len(servers)+len(stacks) == 0 {
		return false
	}
	for _, id := range servers {
		if !m.CanRead(ctx, u.ID, "server", id) {
			return false
		}
	}
	for _, id := range stacks {
		if !m.CanRead(ctx, u.ID, "stack", id) {
			return false
		}
	}
	return true
}

func (m *Module) createRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var in RequestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = search.RedactText(strings.TrimSpace(in.Reason))
	if in.Kind == "" || len(in.Kind) > 100 || len(in.Resource) > 600 || len(in.Label) > 300 {
		platform.Error(w, 400, "Name the change: kind, resource and label, as the refusal gave them")
		return
	}
	if len([]rune(in.Reason)) < 10 || len(in.Reason) > 2000 {
		platform.Error(w, 400, "Say why the change cannot wait (10 to 2000 characters)")
		return
	}
	servers, stacks := uuids(in.Servers), uuids(in.Stacks)
	if !m.readsAll(ctx, u, servers, stacks) && u.Role != "admin" {
		platform.Error(w, 403, "You cannot see everything this change touches")
		return
	}
	req := Request{Kind: in.Kind, Resource: in.Resource, Label: in.Label, Class: in.Class, Servers: servers, Stacks: stacks, Actor: u, Origin: platform.OriginManual}
	if req.Class == "" || !validClass(req.Class) {
		req.Class = Classify(in.Kind)
	}
	d, err := m.evaluate(ctx, m.DB, req, m.now())
	if err != nil {
		platform.Error(w, 500, "Could not check the change calendar")
		return
	}
	if d.Outcome != Approval {
		platform.Error(w, 409, "No freeze holds this change for approval now")
		return
	}
	c, err := m.openRequest(ctx, req, d, in.Reason, u)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 201, c)
}

func validClass(c string) bool {
	for _, k := range Classes {
		if c == k {
			return true
		}
	}
	return false
}

func (m *Module) cancelRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	c, err := scanRequest(m.DB.QueryRow(ctx, `SELECT `+requestColumns+` FROM change_requests r WHERE r.id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Change request not found")
		return
	}
	if c.requesterID != u.ID && u.Role != "admin" {
		platform.Error(w, 403, "Only the requester or an administrator can cancel it")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE change_requests SET state='cancelled',resolved_at=now() WHERE id=$1 AND state IN ('waiting','approved')`, c.ID)
	if err != nil {
		platform.Error(w, 500, "Could not cancel the change request")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The change request is no longer open")
		return
	}
	if m.Approvals != nil {
		m.Approvals.Close(ctx, ApprovalKind, c.ID)
	}
	platform.Audit(m.DB, r, "change.request.cancel", c.ID, "success")
	c.State = "cancelled"
	platform.JSON(w, 200, c)
}
