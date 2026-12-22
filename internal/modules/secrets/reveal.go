package secrets

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// ApprovalKind is the kind of every approval this module opens. Another
// administrator answers it, never the person who asked, with a recent
// sign-in.
const ApprovalKind = "secret"

// Request is someone asking to reveal a secret, or to delete one that is
// still in use.
type Request struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	Username  string     `json:"username"`
	Reason    string     `json:"reason"`
	State     string     `json:"state"`
	Approver  string     `json:"approver"`
	CreatedAt time.Time  `json:"createdAt"`
	OpenUntil *time.Time `json:"openUntil"`
	DoneAt    *time.Time `json:"doneAt"`
	// CanOpen: the caller asked, it was approved, and it is still open.
	CanOpen bool `json:"canOpen"`
}

func (m *Module) requests(ctx context.Context, id, userID string) ([]Request, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,username,reason,CASE WHEN state='approved' AND open_until<=$2 THEN 'expired' ELSE state END,approver,created_at,open_until,done_at,
 kind='reveal' AND state='approved' AND open_until>$2 AND user_id=$3 FROM secret_requests WHERE secret_id::text=$1 ORDER BY created_at DESC LIMIT 20`, id, m.now(), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Request{}
	for rows.Next() {
		var q Request
		if err = rows.Scan(&q.ID, &q.Kind, &q.Username, &q.Reason, &q.State, &q.Approver, &q.CreatedAt, &q.OpenUntil, &q.DoneAt, &q.CanOpen); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// ReasonInput is why someone reveals a secret.
type ReasonInput struct {
	Reason string `json:"reason"`
}

func checkReason(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) < 5 || len(s) > 500 || strings.ContainsRune(s, 0) {
		return "", errors.New("Give a reason of 5 to 500 characters")
	}
	return s, nil
}

// Revealed answers a reveal: the value, or that another administrator has
// to approve it first.
type Revealed struct {
	State     string `json:"state"` // revealed or waiting
	RequestID string `json:"requestId"`
	Value     string `json:"value,omitempty"`
	// HideSeconds is when the page hides the value again.
	HideSeconds int `json:"hideSeconds"`
}

// reveal shows a Shared Configuration secret to an administrator with a
// recent sign-in and a written reason. The record is written before the
// value is read, and with the second approver on, nothing is shown yet.
func (m *Module) reveal(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	u := platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("secret-reveal:"+u.ID) {
		platform.Error(w, 429, "Too many reveals. Try again in a minute.")
		return
	}
	var in ReasonInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	if !x.CanReveal {
		platform.Error(w, 409, "Only secrets kept in Shared Configuration can be revealed here")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	id := platform.ID()
	resource := SourceShared + "/" + x.Name
	if s.SecondApprover {
		if err := m.ask(ctx, r, x, id, "reveal", reason, "Reveal the secret "+x.Name, "The value is shown once to "+u.Username+".", "secret.reveal.request", resource); err != nil {
			platform.Error(w, 500, "Could not ask for approval")
			return
		}
		platform.JSON(w, 202, Revealed{State: "waiting", RequestID: id, HideSeconds: s.HideSeconds})
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO secret_requests(id,secret_id,kind,user_id,username,reason,state,done_at) VALUES($1,$2::uuid,'reveal',$3,$4,$5,'done',now())`, id, x.ID, u.ID, u.Username, reason); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.reveal", resource, "success", nil, map[string]any{"reason": reason})
	})
	if err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	m.show(w, r, x, id, s)
}

func (m *Module) show(w http.ResponseWriter, r *http.Request, x Secret, id string, s Settings) {
	value, err := m.value(r.Context(), x.Ref)
	if err != nil {
		platform.Error(w, 500, "Could not read the secret")
		return
	}
	platform.JSON(w, 200, Revealed{State: "revealed", RequestID: id, Value: value, HideSeconds: s.HideSeconds})
}

// value opens a Shared Configuration secret.
func (m *Module) value(ctx context.Context, name string) (string, error) {
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT value FROM stack_values WHERE name=$1 AND secret AND NOT reference`, name).Scan(&sealed); err != nil {
		return "", errors.New("the secret is gone")
	}
	return m.Vault.Open(sealed)
}

// ask records a request and opens its approval.
func (m *Module) ask(ctx context.Context, r *http.Request, x Secret, id, kind, reason, title, what, action, resource string) error {
	if m.ApprovalOpen == nil {
		return errors.New("Approvals are unavailable")
	}
	u := platform.CurrentUser(r)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO secret_requests(id,secret_id,kind,user_id,username,reason,state) VALUES($1,$2::uuid,$3,$4,$5,$6,'waiting')`, id, x.ID, kind, u.ID, u.Username, reason); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, resource, "success", nil, map[string]any{"reason": reason})
	})
	if err != nil {
		return err
	}
	_, err = m.ApprovalOpen(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: id, Key: kind, SourceID: x.ID, SourceName: x.Name,
		Title: title, Description: what + "\n\nReason: " + reason, RequireAuth: true, DisallowSelf: true, Roles: []string{"admin"}, Timeout: 24 * time.Hour, StartedBy: u, StepUp: true})
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE secret_requests SET state='expired' WHERE id=$1`, id)
	}
	return err
}

// ApprovalPermit lets only an administrator in their own right answer.
func (m *Module) ApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	if u.Role != "admin" || notOwn(ctx) != "" {
		return false, "Another administrator approves this"
	}
	return true, ""
}

// ApprovalResolved moves a request on when its approval is answered.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	ctx = tenant.AsPlatform(context.WithoutCancel(ctx))
	if a.Kind != ApprovalKind {
		return
	}
	switch a.Key {
	case "rotation":
		m.rotationAnswered(ctx, a)
		return
	case "settings":
		m.settingsAnswered(ctx, a)
		return
	}
	state := "rejected"
	switch a.State {
	case "approved":
		// Whoever answered without an account cannot be told apart from
		// the person who asked.
		if a.ResponderID != "" {
			state = "approved"
		}
	case "expired", "cancelled":
		state = "expired"
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return
	}
	var kind, secret, username string
	err = m.DB.QueryRow(ctx, `UPDATE secret_requests SET state=$2,approver=$3,open_until=CASE WHEN $2='approved' THEN $4::timestamptz END WHERE id::text=$1 AND state='waiting' AND user_id<>$5
 RETURNING kind,secret_id::text,username`, a.RunID, state, a.Responder, m.now().Add(time.Duration(s.RevealMinutes)*time.Minute), a.ResponderID).Scan(&kind, &secret, &username)
	if err != nil || state != "approved" || kind != "delete" {
		return
	}
	outcome := "success"
	if err := m.deleteShared(ctx, secret); err != nil {
		outcome = "failure"
	} else {
		_, _ = m.DB.Exec(ctx, `UPDATE secret_requests SET state='done',done_at=now() WHERE id::text=$1`, a.RunID)
	}
	var name string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM secret_inventory WHERE id::text=$1`, secret).Scan(&name)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: username, Action: "secret.delete.forced", Resource: SourceShared + "/" + name, Outcome: outcome, Category: "change", Details: map[string]any{"approver": a.Responder}})
}

// openReveal shows an approved reveal to the person who asked, once, while
// it is open.
func (m *Module) openReveal(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	x, ok := m.load(w, r)
	if !ok || !m.stepUp(w, r) {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secret")
		return
	}
	id := r.PathValue("request")
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var reason, approver string
		err := tx.QueryRow(ctx, `UPDATE secret_requests SET state='done',done_at=now() WHERE id::text=$1 AND secret_id::text=$2 AND kind='reveal' AND user_id=$3 AND state='approved' AND open_until>$4
 RETURNING reason,approver`, id, x.ID, platform.CurrentUser(r).ID, m.now()).Scan(&reason, &approver)
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.reveal", SourceShared+"/"+x.Name, "success", nil, map[string]any{"reason": reason, "approver": approver})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "This reveal is not approved, was opened already or has expired. Ask again.")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	m.show(w, r, x, id, s)
}

// DeleteInput deletes a Shared Configuration secret. Force asks another
// administrator to approve deleting one that is still in use.
type DeleteInput struct {
	Confirm string `json:"confirm"`
	Reason  string `json:"reason"`
	Force   bool   `json:"force"`
}

// Deleted answers a delete: deleted, or waiting for approval.
type Deleted struct {
	State     string `json:"state"`
	RequestID string `json:"requestId,omitempty"`
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in DeleteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	switch {
	case !x.CanDelete:
		platform.Error(w, 409, "Delete this secret where it is kept")
		return
	case in.Confirm != x.Name:
		platform.Error(w, 400, "Type the secret's name to confirm")
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	ctx := r.Context()
	impact, err := m.Impact(ctx, x.ID)
	if err != nil {
		platform.Error(w, 500, "Could not work out what uses this secret")
		return
	}
	if rotating, err := m.rotating(ctx, m.DB, x.ID); err != nil || rotating {
		platform.Error(w, 409, "This secret is being rotated. Finish or settle the rotation first.")
		return
	}
	resource := SourceShared + "/" + x.Name
	if len(impact.Usages) > 0 {
		if !in.Force {
			platform.Error(w, 409, "This secret is still in use. Remove it from its consumers first, or force the delete, which another administrator approves.")
			return
		}
		names := []string{}
		for _, u := range impact.Usages {
			if len(names) == 20 {
				names = append(names, "and more")
				break
			}
			names = append(names, u.Name+" ("+strings.ReplaceAll(u.Kind, "_", " ")+")")
		}
		id := platform.ID()
		if err := m.ask(ctx, r, x, id, "delete", reason, "Delete the secret "+x.Name+" while it is in use", "These stop working at their next deployment or run: "+strings.Join(names, ", ")+".", "secret.delete.request", resource); err != nil {
			platform.Error(w, 500, "Could not ask for approval")
			return
		}
		platform.JSON(w, 202, Deleted{State: "waiting", RequestID: id})
		return
	}
	if err := m.deleteShared(ctx, x.ID); err != nil {
		platform.Error(w, 500, "Could not delete the secret")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.delete", resource, "success", map[string]any{"reason": reason}))
	platform.JSON(w, 200, Deleted{State: "deleted"})
}

// deleteShared removes a Shared Configuration value and marks its entry
// gone, keeping the history.
func (m *Module) deleteShared(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if rotating, err := m.rotating(ctx, tx, id); err != nil || rotating {
			return errors.Join(err, errActive)
		}
		var name string
		if err := tx.QueryRow(ctx, `UPDATE secret_inventory SET gone_at=now() WHERE id::text=$1 AND source='shared' RETURNING ref`, id).Scan(&name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM secret_fingerprints WHERE secret_id::text=$1`, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM stack_values WHERE name=$1 AND secret`, name)
		if err == nil && tag.RowsAffected() != 1 {
			err = errors.New("the secret is gone")
		}
		return err
	})
}

// alphabet has no characters a shell, a connection string or a YAML file
// treats specially.
const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// generate makes a random value of n characters.
func generate(n int) string {
	b := make([]byte, n)
	for i := range b {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			panic(err)
		}
		b[i] = alphabet[k.Int64()]
	}
	return string(b)
}
