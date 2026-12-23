package secrets

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/keyring"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// adminSchema holds requests of an administrator that are not about one
// secret and wait for another administrator: replacing the master key, and
// exporting values. target says what exactly was asked, never a value.
const adminSchema = `
CREATE TABLE secret_admin_requests(
 id uuid PRIMARY KEY, kind text NOT NULL, user_id text NOT NULL, username text NOT NULL, reason text NOT NULL, target text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('waiting','approved','done','rejected','expired')), approver text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), open_until timestamptz, answered_at timestamptz);
CREATE UNIQUE INDEX secret_admin_requests_waiting ON secret_admin_requests(kind,target) WHERE state='waiting';
ALTER TABLE secret_settings_requests ADD COLUMN bind_open boolean NOT NULL DEFAULT false, ADD COLUMN backend_open boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('secrets',6);`

const adminWait = 24 * time.Hour

// AdminRequest is a request that waits for another administrator.
type AdminRequest struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Username  string    `json:"username"`
	Reason    string    `json:"reason"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"createdAt"`
	// Mine: the person who reads it asked for it.
	Mine bool `json:"mine"`
}

// askAdmin asks another administrator to agree to something that is not
// about one secret. With nobody to ask it refuses.
func (m *Module) askAdmin(ctx context.Context, r *http.Request, kind, reason, target, title, what, action string) (string, error) {
	return m.askAs(ctx, platform.CurrentUser(r), nil, kind, reason, target, title, what, action, func(tx pgx.Tx, action, resource string) error {
		return platform.AuditTx(ctx, tx, r, action, resource, "success", nil, map[string]any{"reason": reason})
	})
}

// askAs is askAdmin for a person without their request. The excluded are
// people whose agreement does not count, by user ID.
func (m *Module) askAs(ctx context.Context, u platform.User, excluded []string, kind, reason, target, title, what, action string, record func(tx pgx.Tx, action, resource string) error) (string, error) {
	if m.ApprovalOpen == nil {
		return "", errors.New("Approvals are unavailable")
	}
	if excluded == nil {
		excluded = []string{}
	}
	id := platform.ID()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		others, err := otherAdmin(ctx, tx, u.ID, excluded)
		if err != nil {
			return err
		}
		if !others {
			return errNobody
		}
		if _, err := tx.Exec(ctx, `UPDATE secret_admin_requests SET state='expired' WHERE kind=$1 AND state='waiting' AND created_at<=$2`, kind, m.now().Add(-adminWait)); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO secret_admin_requests(id,kind,user_id,username,reason,target,state,created_at,excluded) VALUES($1,$2,$3,$4,$5,$6,'waiting',$7,$8) ON CONFLICT DO NOTHING`, id, kind, u.ID, u.Username, reason, target, m.now(), excluded)
		if err == nil && tag.RowsAffected() != 1 {
			err = errPending
		}
		if err != nil {
			return err
		}
		return record(tx, action+".request", or(target, masterResource))
	})
	if err != nil {
		return "", err
	}
	_, err = m.ApprovalOpen(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: id, Key: "admin", SourceID: kind, SourceName: "Secrets",
		Title: title, Description: what + "\n\nReason: " + reason, RequireAuth: true, DisallowSelf: true, Roles: []string{"admin"}, Timeout: adminWait, StartedBy: u, StepUp: true})
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE secret_admin_requests SET state='expired' WHERE id::text=$1`, id)
	}
	return id, err
}

var errNobody = errors.New("The settings ask for a second administrator, and there is no other active one")

// otherAdmin says whether anybody could approve: an active administrator
// who is not the person asking nor one of the excluded.
func otherAdmin(ctx context.Context, q querier, userID string, excluded []string) (ok bool, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND kind='person' AND status='active' AND id::text<>$1 AND NOT id::text=ANY($2))`, userID, excluded).Scan(&ok)
	return ok, err
}

// adminAnswered moves such a request on when it is answered.
func (m *Module) adminAnswered(ctx context.Context, a approvals.Approval) {
	state := "rejected"
	switch a.State {
	case "approved":
		if _, err := m.activeAdmin(ctx, a.ResponderID); err == nil {
			state = "approved"
		}
	case "expired", "cancelled":
		state = "expired"
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return
	}
	var kind, userID, username, reason, target string
	err = m.DB.QueryRow(ctx, `UPDATE secret_admin_requests SET state=$2,approver=$3,answered_at=now(),open_until=CASE WHEN $2='approved' THEN $5::timestamptz END
 WHERE id::text=$1 AND state='waiting' AND ($2<>'approved' OR user_id<>$4 AND NOT $4=ANY(excluded)) RETURNING kind,user_id,username,reason,target`, a.RunID, state, a.Responder, a.ResponderID, m.now().Add(time.Duration(s.RevealMinutes)*time.Minute)).
		Scan(&kind, &userID, &username, &reason, &target)
	if err == nil && state == "approved" && kind == releaseKind {
		m.releaseAnswered(ctx, a, userID, reason, target)
		return
	}
	if err == nil && state == "approved" && kind == targetsKind {
		m.targetsAnswered(ctx, a, userID, reason, target)
		return
	}
	if err == nil && state == "approved" && kind == handoverKind {
		m.handoverAnswered(ctx, a, username, reason, target)
		return
	}
	if err != nil || state != "approved" || !strings.HasPrefix(kind, masterKind) {
		return // The person who asked uses an approval of another kind.
	}
	_, _ = m.DB.Exec(ctx, `UPDATE secret_admin_requests SET state='done' WHERE id::text=$1`, a.RunID)
	u, err := m.activeAdmin(ctx, userID)
	if err != nil {
		return
	}
	step := strings.TrimPrefix(kind, masterKind)
	record := func(tx pgx.Tx, from, to string) error {
		if to != target {
			return keyring.ErrPhase // Another key than the one approved.
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, Action: "secret.master_key." + step, Resource: masterResource, Outcome: "success", Category: "change",
			Details: map[string]any{"from": from, "to": to, "reason": reason, "approver": a.Responder}})
	}
	if err = m.masterStep(ctx, step, u.Username, reason, a.Responder, record); err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, Action: "secret.master_key." + step, Resource: masterResource, Outcome: "failure", Category: "change",
			Details: map[string]any{"reason": reason, "approver": a.Responder}})
	}
}

// agreed uses up another administrator's approval of exactly this, if the
// person has one that is still open.
func (m *Module) agreed(ctx context.Context, userID, kind, target string) (approver string, ok bool) {
	err := m.DB.QueryRow(ctx, `UPDATE secret_admin_requests SET state='done' WHERE id=(SELECT id FROM secret_admin_requests WHERE kind=$1 AND target=$2 AND user_id=$3 AND state='approved' AND open_until>$4 ORDER BY created_at LIMIT 1 FOR UPDATE) AND state='approved' RETURNING approver`,
		kind, target, userID, m.now()).Scan(&approver)
	return approver, err == nil
}

const backendKind = "backend"

// backendAgreed says whether a value may be set in a backend now. When the
// settings ask for a second administrator it asks for one, without keeping
// the value: the person sends it again once it is approved.
func (m *Module) backendAgreed(w http.ResponseWriter, r *http.Request, target, reason string) (approver string, ok bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return "", false
	}
	if !s.BackendApprover {
		return "", true
	}
	if approver, ok = m.agreed(ctx, u.ID, backendKind, target); ok {
		return approver, true
	}
	if reason == "" {
		reason = "A new secret"
	}
	id, err := m.askAdmin(ctx, r, backendKind, reason, target, "Set "+target, "Core then writes the value "+u.Username+" gives to the secrets backend. The value is not kept until then.", "secret.backend.value")
	switch {
	case errors.Is(err, errPending) || errors.Is(err, errNobody):
		platform.Error(w, 409, err.Error())
	case err != nil:
		platform.Error(w, 500, "Could not ask for approval")
	default:
		platform.JSON(w, 202, StoreResult{State: "waiting", RequestID: id})
	}
	return "", false
}

// Agree says whether something as weighty as a reveal may be done now, for
// another module. Another administrator has to agree to exactly this
// target, whatever the settings say: waiting means one was asked. With
// nobody to ask it may be done, and every administrator is told.
func (m *Module) Agree(ctx context.Context, r *http.Request, kind, target, reason, title, what, action string) (approver string, waiting bool, err error) {
	u := platform.CurrentUser(r)
	if reason, err = checkReason(reason); err != nil {
		return "", false, err
	}
	if approver, ok := m.agreed(ctx, u.ID, kind, target); ok {
		return approver, false, nil
	}
	others, err := otherAdmin(ctx, m.DB, u.ID, []string{})
	if err != nil {
		return "", false, errors.New("Could not ask for approval")
	}
	if !others {
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			if err := platform.AuditTx(ctx, tx, r, action+".unapproved", target, "success", nil, map[string]any{"reason": reason}); err != nil {
				return err
			}
			return tellAdmins(ctx, tx, title, u.Username+" did this without an approval, because there was no other active administrator. Reason: "+reason, "#Secrets")
		})
		return "", false, err
	}
	if _, err = m.askAdmin(ctx, r, kind, reason, target, title, what, action); err != nil && !errors.Is(err, errPending) {
		err = errors.New("Could not ask for approval")
	}
	return "", err == nil, err
}

func (m *Module) pendingAdmin(ctx context.Context, userID, like string) (*AdminRequest, error) {
	var q AdminRequest
	var by string
	err := m.DB.QueryRow(ctx, `SELECT id::text,kind,username,reason,state,created_at,user_id FROM secret_admin_requests
 WHERE kind LIKE $1 AND (state='waiting' AND created_at>$2 OR state='approved' AND open_until>$3) ORDER BY created_at DESC LIMIT 1`, like, m.now().Add(-adminWait), m.now()).
		Scan(&q.ID, &q.Kind, &q.Username, &q.Reason, &q.State, &q.CreatedAt, &by)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	q.Mine = by == userID
	return &q, err
}

const (
	masterKind     = "master_key."
	masterResource = "master-key"
)

func (m *Module) registerMaster(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secrets/master-key", m.masterStatus)
	step := func(step string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { m.masterDo(w, r, step) }
	}
	mux.HandleFunc("POST /api/secrets/master-key/prepare", step("prepare"))
	mux.HandleFunc("POST /api/secrets/master-key/start", step("start"))
	mux.HandleFunc("POST /api/secrets/master-key/commit", step("commit"))
	mux.HandleFunc("POST /api/secrets/master-key/revert", step("revert"))
}

// MasterKey is the master key's state: key IDs, never a key.
type MasterKey struct {
	keyring.Status
	// NeedsApproval: starting and committing wait for another
	// administrator.
	NeedsApproval bool          `json:"needsApproval"`
	Pending       *AdminRequest `json:"pending"`
}

func (m *Module) masterView(ctx context.Context, userID string) (out MasterKey, err error) {
	if m.Keyring == nil {
		return out, errors.New("unavailable")
	}
	if out.Status, err = m.Keyring.Status(ctx); err != nil {
		return out, err
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return out, err
	}
	out.NeedsApproval = strictness(s) > 0
	out.Pending, err = m.pendingAdmin(ctx, userID, masterKind+"%")
	return out, err
}

func (m *Module) masterStatus(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	out, err := m.masterView(r.Context(), platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the master key's state")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) masterStep(ctx context.Context, step, by, reason, approver string, record func(tx pgx.Tx, from, to string) error) error {
	switch step {
	case "prepare":
		_, err := m.Keyring.Prepare(ctx, record)
		return err
	case "start":
		return m.Keyring.Start(ctx, by, reason, approver, record)
	case "commit":
		return m.Keyring.Commit(ctx, record)
	case "revert":
		return m.Keyring.Revert(ctx, record)
	}
	return keyring.ErrPhase
}

// masterDo does one step of a replacement. Each needs an administrator in
// their own right, a recent sign-in and a reason; starting and committing
// also need another administrator when a reveal could.
func (m *Module) masterDo(w http.ResponseWriter, r *http.Request, step string) {
	if !ownAdmin(w, r) {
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
	if !m.stepUp(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if m.Keyring == nil {
		platform.Error(w, 503, "The master key cannot be replaced here")
		return
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	status := 200
	if strictness(s) > 0 && (step == "start" || step == "commit") {
		now, err := m.Keyring.Status(ctx)
		if err != nil || step == "start" && now.Phase != keyring.Prepared || step == "commit" && now.Phase != keyring.Verified {
			platform.Error(w, 409, keyring.ErrPhase.Error())
			return
		}
		title, what := "Start replacing the master key", "New secrets are then sealed with the new key "+now.Next+", and the others are moved to it. This can be reverted until it is committed."
		if step == "commit" {
			title, what = "Commit the new master key", "The key "+now.Next+" replaces "+now.Current+" for good."
		}
		if _, err = m.askAdmin(ctx, r, masterKind+step, reason, now.Next, title, what, "secret.master_key."+step); err != nil {
			if errors.Is(err, errPending) || errors.Is(err, errNobody) {
				platform.Error(w, 409, err.Error())
			} else {
				platform.Error(w, 500, "Could not ask for approval. Nothing was changed.")
			}
			return
		}
		status = 202
	} else {
		record := func(tx pgx.Tx, from, to string) error {
			return platform.AuditTx(ctx, tx, r, "secret.master_key."+step, masterResource, "success", nil, map[string]any{"from": from, "to": to, "reason": reason})
		}
		if err = m.masterStep(ctx, step, u.Username, reason, "", record); err != nil {
			_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.master_key."+step, masterResource, "failure", map[string]any{"reason": reason}))
			platform.Error(w, 409, keyring.Plain(err))
			return
		}
		if step == "revert" {
			_, _ = m.DB.Exec(ctx, `UPDATE secret_admin_requests SET state='expired' WHERE kind LIKE $1 AND state='waiting'`, masterKind+"%")
		}
	}
	out, err := m.masterView(ctx, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the master key's state")
		return
	}
	platform.JSON(w, status, out)
}
