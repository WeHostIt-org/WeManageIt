package secrets

import (
	"context"
	"crypto/rand"
	"encoding/json"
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
	// BreakGlass: revealed at once although it needed a second
	// administrator.
	BreakGlass bool `json:"breakGlass"`
}

// requestColumns need the time as $1 and the caller as $2.
const requestColumns = `q.id::text,q.kind,q.username,q.reason,CASE WHEN q.state='approved' AND q.open_until<=$1 OR q.state='waiting' AND q.created_at<=$1-interval '24 hours' THEN 'expired' ELSE q.state END,
 q.approver,q.created_at,q.open_until,q.done_at,q.kind='reveal' AND q.state='approved' AND q.open_until>$1 AND q.user_id=$2,q.break_glass`

func (q *Request) fields() []any {
	return []any{&q.ID, &q.Kind, &q.Username, &q.Reason, &q.State, &q.Approver, &q.CreatedAt, &q.OpenUntil, &q.DoneAt, &q.CanOpen, &q.BreakGlass}
}

func (m *Module) requests(ctx context.Context, id, userID string) ([]Request, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+requestColumns+` FROM secret_requests q WHERE q.secret_id::text=$3 ORDER BY q.created_at DESC LIMIT 20`, m.now(), userID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Request{}
	for rows.Next() {
		var q Request
		if err = rows.Scan(q.fields()...); err != nil {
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
// Somebody else with the reveal right only asks: an administrator approves
// each of their reveals, whatever the settings say.
func (m *Module) reveal(w http.ResponseWriter, r *http.Request) {
	admin, ok := m.revealer(w, r)
	if !ok {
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
	if !admin || s.needsSecond(x) {
		who := u.Username
		if !admin {
			who += ", who is not an administrator"
		}
		if err := m.ask(ctx, r, x, id, "reveal", reason, "Reveal the secret "+x.Name, "The value is shown once to "+who+".", "secret.reveal.request", resource, ""); err != nil {
			notAsked(w, err)
			return
		}
		platform.JSON(w, 202, Revealed{State: "waiting", RequestID: id, HideSeconds: s.HideSeconds})
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO secret_requests(id,secret_id,kind,user_id,username,reason,state,done_at) VALUES($1,$2::uuid,'reveal',$3,$4,$5,'done',now())`, id, x.ID, u.ID, u.Username, reason); err != nil {
			return err
		}
		if err := platform.AuditTx(ctx, tx, r, "secret.reveal", resource, "success", nil, map[string]any{"reason": reason}); err != nil {
			return err
		}
		return m.tellOwner(ctx, tx, s, x, u, "The secret "+x.Name+" was revealed", false)
	})
	if err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	m.show(w, r, x, id, s)
}

// revealer lets administrators in their own right reveal, and people with
// the reveal right ask, where the settings allow that.
func (m *Module) revealer(w http.ResponseWriter, r *http.Request) (admin, ok bool) {
	if platform.CurrentUser(r).Role != "admin" {
		if s, err := m.settings(r.Context(), m.DB); err != nil || !s.GrantedReveals {
			return false, ownAdmin(w, r)
		}
	}
	return m.holder(w, r, "reveal")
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

// notAsked answers a request whose approval could not be asked for.
func notAsked(w http.ResponseWriter, err error) {
	if errors.Is(err, errNobody) {
		platform.Error(w, 409, "Nobody can approve this: the administrator who gave you your access does not count, and there is no other active one")
		return
	}
	platform.Error(w, 500, "Could not ask for approval")
}

// ask records a request and opens its approval.
// target is what an approved move or delete does at a backend.
func (m *Module) ask(ctx context.Context, r *http.Request, x Secret, id, kind, reason, title, what, action, resource, target string) error {
	if m.ApprovalOpen == nil {
		return errors.New("Approvals are unavailable")
	}
	u, excluded := platform.CurrentUser(r), []string{}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return err
	}
	// Somebody who gives an account a right over the secret and then approves
	// its request is one person, not two.
	if s.needsSecond(x) {
		if excluded, err = grantors(ctx, m.DB, u.ID, []string{x.Ref}); err != nil {
			return err
		}
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if len(excluded) > 0 {
			if others, err := otherAdmin(ctx, tx, u.ID, excluded); err != nil {
				return err
			} else if !others {
				return errNobody
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO secret_requests(id,secret_id,kind,user_id,username,reason,state,target,excluded,value_hash)
 VALUES($1,$2::uuid,$3,$4,$5,$6,'waiting',$7,$8,COALESCE((SELECT `+valueHash+` FROM stack_values WHERE name=$9 AND $3='reveal'),''))`, id, x.ID, kind, u.ID, u.Username, reason, target, excluded, x.Ref); err != nil {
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

// valueHash is of the sealed value, so it says which value a reveal was
// approved for and nothing about it.
const valueHash = "encode(sha256(convert_to(value,'UTF8')),'hex')"

var errValueChanged = errors.New("The value changed after this was asked for, so the approval does not cover it. Ask again.")

// boundSchema is migration 13: the value a reveal was asked for, and a
// request to let AI clients read config files.
const boundSchema = `
ALTER TABLE secret_requests ADD COLUMN value_hash text NOT NULL DEFAULT '';
UPDATE secret_requests SET state='expired' WHERE kind='reveal' AND state IN ('waiting','approved');
ALTER TABLE secret_settings_requests ADD COLUMN ai_files boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('secrets',13);`

// ApprovalPermit lets only an administrator in their own right answer.
func (m *Module) ApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	if u.Role != "admin" || notOwn(ctx) != "" {
		return false, "Another administrator approves this"
	}
	var barred bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM secret_admin_requests WHERE id::text=$1 AND $2=ANY(excluded)) OR EXISTS(SELECT 1 FROM secret_requests WHERE id::text=$1 AND $2=ANY(excluded))`, a.RunID, u.ID).Scan(&barred); err != nil || barred {
		return false, "You gave this person their access or wrote what gets the secret, so another administrator has to approve this"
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
	case "access":
		m.accessAnswered(ctx, a)
		return
	case "admin":
		m.adminAnswered(ctx, a)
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
	var kind, secret, username, userID, asked string
	err = m.DB.QueryRow(ctx, `UPDATE secret_requests SET state=$2,approver=$3,open_until=CASE WHEN $2='approved' THEN $4::timestamptz END WHERE id::text=$1 AND state='waiting' AND user_id<>$5 AND ($2<>'approved' OR NOT $5=ANY(excluded))
 RETURNING kind,secret_id::text,username,user_id,target`, a.RunID, state, a.Responder, m.now().Add(time.Duration(s.RevealMinutes)*time.Minute), a.ResponderID).Scan(&kind, &secret, &username, &userID, &asked)
	if err == nil && state == "approved" && kind == "production" {
		m.unmarkProduction(ctx, a, secret, username)
		return
	}
	if err == nil && state == "approved" && kind == "store" {
		m.storeAnswered(ctx, a, secret, userID, username, asked)
		return
	}
	if err != nil || state != "approved" || kind != "delete" {
		return
	}
	var t target
	if asked != "" && json.Unmarshal([]byte(asked), &t) != nil {
		return
	}
	outcome := "success"
	if err := m.deleteWith(ctx, secret, t); err != nil {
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
	if _, ok := m.revealer(w, r); !ok {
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
	id, sealed := r.PathValue("request"), ""
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var reason, approver, asked, now string
		err := tx.QueryRow(ctx, `UPDATE secret_requests SET state='done',done_at=now() WHERE id::text=$1 AND secret_id::text=$2 AND kind='reveal' AND user_id=$3 AND state='approved' AND open_until>$4
 RETURNING reason,approver,value_hash`, id, x.ID, platform.CurrentUser(r).ID, m.now()).Scan(&reason, &approver, &asked)
		if err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT value,`+valueHash+` FROM stack_values WHERE name=$1 AND secret AND NOT reference`, x.Ref).Scan(&sealed, &now); err != nil || now != asked {
			return errValueChanged
		}
		if err := platform.AuditTx(ctx, tx, r, "secret.reveal", SourceShared+"/"+x.Name, "success", nil, map[string]any{"reason": reason, "approver": approver}); err != nil {
			return err
		}
		return m.tellOwner(ctx, tx, s, x, platform.CurrentUser(r), "The secret "+x.Name+" was revealed", false)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "This reveal is not approved, was opened already or has expired. Ask again.")
		return
	}
	if errors.Is(err, errValueChanged) {
		_, _ = m.DB.Exec(ctx, `UPDATE secret_requests SET state='expired' WHERE id::text=$1 AND state='approved'`, id)
		platform.Error(w, 409, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	value, err := m.Vault.Open(sealed)
	if err != nil {
		platform.Error(w, 500, "Could not read the secret")
		return
	}
	platform.JSON(w, 200, Revealed{State: "revealed", RequestID: id, Value: value, HideSeconds: s.HideSeconds})
}

// DeleteInput deletes a Shared Configuration secret. Force asks another
// administrator to approve deleting one that is still in use.
type DeleteInput struct {
	Confirm string `json:"confirm"`
	Reason  string `json:"reason"`
	Force   bool   `json:"force"`
	// Backend also deletes the value of a secret kept in a backend there.
	Backend bool `json:"backend"`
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
	var t target
	if in.Backend {
		if t, err = m.dropTarget(ctx, x); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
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
		also, asked := "", ""
		if t.Drop {
			also, asked = " The value at "+t.Reference+" in "+t.Name+" is deleted too.", t.text()
		}
		id := platform.ID()
		if err := m.ask(ctx, r, x, id, "delete", reason, "Delete the secret "+x.Name+" while it is in use", "These stop working at their next deployment or run: "+strings.Join(names, ", ")+"."+also, "secret.delete.request", resource, asked); err != nil {
			notAsked(w, err)
			return
		}
		platform.JSON(w, 202, Deleted{State: "waiting", RequestID: id})
		return
	}
	if err := m.deleteWith(ctx, x.ID, t); err != nil {
		if t.Drop {
			platform.Error(w, 409, err.Error())
			return
		}
		platform.Error(w, 500, "Could not delete the secret")
		return
	}
	details := map[string]any{"reason": reason}
	if t.Drop {
		details["store"], details["reference"] = t.Name, t.Reference
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.delete", resource, "success", details))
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
		if err := tx.QueryRow(ctx, `UPDATE secret_inventory SET gone_at=now(),kept='' WHERE id::text=$1 AND source='shared' RETURNING ref`, id).Scan(&name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM secret_fingerprints WHERE secret_id::text=$1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE secret_access_grants SET state='revoked',ended_at=now(),ended_by='system' WHERE secret_id::text=$1 AND state IN ('waiting','active')`, id); err != nil {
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
