package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// settingsSchema adds requests to stop requiring a second administrator,
// and since when a stuck rotation is stuck.
const settingsSchema = `
CREATE TABLE secret_settings_requests(
 id uuid PRIMARY KEY, user_id text NOT NULL, username text NOT NULL, reason text NOT NULL,
 second_approver boolean NOT NULL, approve_rotations boolean NOT NULL,
 state text NOT NULL CHECK(state IN ('waiting','done','rejected','expired')),
 approver text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), answered_at timestamptz);
CREATE UNIQUE INDEX secret_settings_requests_waiting ON secret_settings_requests((true)) WHERE state='waiting';
ALTER TABLE secret_rotation_runs ADD COLUMN stuck_at timestamptz, ADD COLUMN reminded_at timestamptz;
UPDATE secret_rotation_runs SET stuck_at=now(),reminded_at=now() WHERE state='stuck';
INSERT INTO module_migrations VALUES('secrets',3);`

const (
	settingsWait = 24 * time.Hour
	settingsLink = "#Secrets?tab=settings"
	loosened     = "The rules for revealing secrets were loosened"
)

// SettingsInput saves the settings. Reason is needed to stop requiring a
// second administrator.
type SettingsInput struct {
	Settings
	Reason string `json:"reason"`
}

// SettingsRequest is someone asking to stop requiring a second
// administrator, which another one has to approve.
type SettingsRequest struct {
	Username  string    `json:"username"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"createdAt"`
	// SecondApprover and ApproveRotations are what it turns off.
	SecondApprover   bool `json:"secondApprover"`
	ApproveRotations bool `json:"approveRotations"`
	// ProductionOnly keeps it for production secrets; BreakGlass allows
	// break-glass reveals.
	ProductionOnly bool `json:"productionOnly"`
	BreakGlass     bool `json:"breakGlass"`
	// Bindings lets operators bind any secret; Backends lets one
	// administrator set values in a backend.
	Bindings bool `json:"bindings"`
	Backends bool `json:"backends"`
	// Files lets one administrator release production config files.
	Files bool `json:"files"`
	// Granted lets people who are no administrators ask for values.
	Granted bool `json:"granted"`
	// AIFiles lets AI clients read config files.
	AIFiles bool `json:"aiFiles"`
}

// SettingsView is the settings in force, with the request that waits.
type SettingsView struct {
	Settings
	Pending *SettingsRequest `json:"pending"`
}

func (m *Module) settingsView(ctx context.Context) (SettingsView, error) {
	var out SettingsView
	var err error
	if out.Settings, err = m.settings(ctx, m.DB); err != nil {
		return out, err
	}
	var q SettingsRequest
	err = m.DB.QueryRow(ctx, `SELECT username,reason,created_at,second_approver,approve_rotations,keep_production,break_glass,bind_open,backend_open,files_open,granted_reveals,ai_files FROM secret_settings_requests WHERE state='waiting' AND created_at>$1`, m.now().Add(-settingsWait)).
		Scan(&q.Username, &q.Reason, &q.CreatedAt, &q.SecondApprover, &q.ApproveRotations, &q.ProductionOnly, &q.BreakGlass, &q.Bindings, &q.Backends, &q.Files, &q.Granted, &q.AIFiles)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	out.Pending = &q
	return out, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	s, err := m.settingsView(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	platform.JSON(w, 200, s)
}

// turnedOff is what a change of settings takes away from the rules that
// make two administrators agree.
type turnedOff struct {
	reveals, rotations, breakGlass, bindings, backends, files, granted, aiFiles bool
	// production: reveals of production secrets still need the second one.
	production bool
}

func (t turnedOff) any() bool {
	return t.reveals || t.rotations || t.breakGlass || t.bindings || t.backends || t.files || t.granted || t.aiFiles
}

// what words it, to follow "wants to" or "may".
func (t turnedOff) what() string {
	out := []string{}
	switch {
	case t.reveals && t.production:
		out = append(out, "reveal secrets that are not production without a second administrator")
	case t.reveals:
		out = append(out, "reveal secrets without a second administrator")
	}
	if t.rotations {
		out = append(out, "rotate secrets without a second administrator")
	}
	if t.breakGlass {
		out = append(out, "reveal secrets at once with break-glass")
	}
	if t.bindings {
		out = append(out, "let operators bind any secret without a grant")
	}
	if t.backends {
		out = append(out, "set values in a backend without a second administrator")
	}
	if t.files {
		out = append(out, "release production config files without a second administrator")
	}
	if t.granted {
		out = append(out, "let people who are no administrators ask to see values")
	}
	if t.aiFiles {
		out = append(out, "let AI clients read the text and values of config files")
	}
	return strings.Join(out, ", ")
}

// strictness of reveals: none, production secrets only, or every secret.
func strictness(s Settings) int {
	switch {
	case s.SecondApprover:
		return 2
	case s.ProductionApprover:
		return 1
	}
	return 0
}

func turnsOff(before, after Settings) turnedOff {
	was, is := strictness(before), strictness(after)
	return turnedOff{reveals: is < was, production: is == 1, rotations: before.ApproveRotations && !after.ApproveRotations, breakGlass: was > 0 && after.BreakGlass && !before.BreakGlass,
		bindings: before.BindNeedsGrant && !after.BindNeedsGrant, backends: before.BackendApprover && !after.BackendApprover, files: before.FilesApprover && !after.FilesApprover,
		granted: !before.GrantedReveals && after.GrantedReveals, aiFiles: !before.AIFiles && after.AIFiles}
}

// errAsked ends a request of a person who has too many waiting.
var errAsked = errors.New("too many requests wait")

var errPending = errors.New("Another administrator was already asked about this. Wait for the answer.")

func lockSettings(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secrets.settings'))`)
	return err
}

func storeSettings(ctx context.Context, tx pgx.Tx, s Settings) error {
	raw, _ := json.Marshal(s)
	_, err := tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, settingsKey, raw)
	return err
}

// tellAdmins puts a notice in every administrator's inbox. One whose
// account is not active finds it on coming back, so disabling somebody does
// not hide it from them.
func tellAdmins(ctx context.Context, tx pgx.Tx, title, body, link string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,tenant_id)
 SELECT u.id,0,'event',$1,$2,$3,'warning','Secrets',1 FROM users u WHERE u.role='admin' AND u.kind='person' AND u.status<>'deleted'`, title, body, link); err != nil {
		return err
	}
	return live.Publish(ctx, tx, "/notifications")
}

// saveSettings saves the settings. The second approver constrains whoever
// saves them, so taking one away needs what a reveal needs, a recent
// sign-in and a reason, and the approval of another administrator. The
// other settings are saved at once. With nobody else to ask it is done
// directly, and every administrator is told.
func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	in := SettingsInput{Settings: defaultSettings()}
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	before, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not save the secrets settings")
		return
	}
	reason := ""
	if turnsOff(before, in.Settings).any() {
		if reason, err = checkReason(in.Reason); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if !m.stepUp(w, r) {
			return
		}
	}
	id, waits := platform.ID(), false
	var off turnedOff
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSettings(ctx, tx); err != nil {
			return err
		}
		if before, err = m.settings(ctx, tx); err != nil {
			return err
		}
		next := in.Settings
		off = turnsOff(before, next)
		if before.Version != in.Version || off.any() && reason == "" {
			return errConflict
		}
		if off.any() {
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND kind='person' AND status='active' AND id::text<>$1)`, u.ID).Scan(&waits); err != nil {
				return err
			}
		}
		details := map[string]any{"reason": reason, "turnsOff": off.what()}
		if waits {
			if off.reveals {
				next.SecondApprover, next.ProductionApprover = before.SecondApprover, before.ProductionApprover
			}
			next.ApproveRotations, next.BreakGlass = next.ApproveRotations || off.rotations, next.BreakGlass && !off.breakGlass
			next.BindNeedsGrant, next.BackendApprover = next.BindNeedsGrant || off.bindings, next.BackendApprover || off.backends
			next.FilesApprover, next.GrantedReveals = next.FilesApprover || off.files, next.GrantedReveals && !off.granted
			next.AIFiles = next.AIFiles && !off.aiFiles
			if _, err := tx.Exec(ctx, `UPDATE secret_settings_requests SET state='expired' WHERE state='waiting' AND created_at<=$1`, m.now().Add(-settingsWait)); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `INSERT INTO secret_settings_requests(id,user_id,username,reason,second_approver,approve_rotations,keep_production,break_glass,bind_open,backend_open,files_open,granted_reveals,ai_files,state,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$10,$11,$12,$13,$14,'waiting',$9) ON CONFLICT DO NOTHING`,
				id, u.ID, u.Username, reason, off.reveals, off.rotations, off.production, off.breakGlass, m.now(), off.bindings, off.backends, off.files, off.granted, off.aiFiles)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return errPending
			}
			if err = platform.AuditTx(ctx, tx, r, "secret.settings.request", settingsKey, "success", nil, details); err != nil {
				return err
			}
		}
		if next == before {
			return nil
		}
		next.Version++
		if err := storeSettings(ctx, tx, next); err != nil {
			return err
		}
		if err := platform.AuditTx(ctx, tx, r, "secret.settings", settingsKey, "success", before, next); err != nil {
			return err
		}
		if waits || !off.any() {
			return nil
		}
		if err := platform.AuditTx(ctx, tx, r, "secret.settings.unapproved", settingsKey, "success", nil, details); err != nil {
			return err
		}
		return tellAdmins(ctx, tx, loosened, "One administrator alone may now "+off.what()+". "+u.Username+" changed this without an approval, because there was no other active administrator. Reason: "+reason, settingsLink)
	})
	switch {
	case errors.Is(err, errConflict):
		platform.Error(w, 409, "The secrets settings changed since you opened them; reload and try again")
		return
	case errors.Is(err, errPending):
		platform.Error(w, 409, err.Error())
		return
	case err != nil:
		platform.Error(w, 500, "Could not save the secrets settings")
		return
	}
	status := 200
	if waits {
		status = 202
		if err = m.askSettings(ctx, id, reason, off, u); err != nil {
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE secret_settings_requests SET state='expired' WHERE id::text=$1 AND state='waiting'`, id)
			platform.Error(w, 500, "Could not ask for approval. The second administrator stays on.")
			return
		}
	}
	out, err := m.settingsView(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the secrets settings")
		return
	}
	platform.JSON(w, status, out)
}

func (m *Module) askSettings(ctx context.Context, id, reason string, off turnedOff, u platform.User) error {
	if m.ApprovalOpen == nil {
		return errors.New("Approvals are unavailable")
	}
	_, err := m.ApprovalOpen(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: id, Key: "settings", SourceID: settingsKey, SourceName: "Secrets Settings",
		Title:       "Loosen the rules for revealing secrets",
		Description: "One administrator alone, also " + u.Username + ", may then " + off.what() + ".\n\nReason: " + reason,
		RequireAuth: true, DisallowSelf: true, Roles: []string{"admin"}, Timeout: settingsWait, StartedBy: u, StepUp: true})
	return err
}

// settingsAnswered turns the second administrator off once another one
// agreed, whatever else changed in the settings meanwhile.
func (m *Module) settingsAnswered(ctx context.Context, a approvals.Approval) {
	state := map[string]string{"approved": "done", "rejected": "rejected"}[a.State]
	if state == "" {
		state = "expired"
	}
	if state == "done" {
		if _, err := m.activeAdmin(ctx, a.ResponderID); err != nil {
			state = "rejected"
		}
	}
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSettings(ctx, tx); err != nil {
			return err
		}
		var username, reason string
		var off turnedOff
		if err := tx.QueryRow(ctx, `UPDATE secret_settings_requests SET state=$2,approver=$3,answered_at=now() WHERE id::text=$1 AND state='waiting' AND ($2<>'done' OR user_id<>$4)
 RETURNING username,reason,second_approver,approve_rotations,keep_production,break_glass,bind_open,backend_open,files_open,granted_reveals,ai_files`, a.RunID, state, a.Responder, a.ResponderID).Scan(&username, &reason, &off.reveals, &off.rotations, &off.production, &off.breakGlass, &off.bindings, &off.backends, &off.files, &off.granted, &off.aiFiles); err != nil || state != "done" {
			return err
		}
		before, err := m.settings(ctx, tx)
		if err != nil {
			return err
		}
		next := before
		if off.reveals {
			next.SecondApprover, next.ProductionApprover = false, off.production
		}
		next.ApproveRotations, next.BreakGlass = before.ApproveRotations && !off.rotations, before.BreakGlass || off.breakGlass
		next.BindNeedsGrant, next.BackendApprover = before.BindNeedsGrant && !off.bindings, before.BackendApprover && !off.backends
		next.FilesApprover, next.GrantedReveals = before.FilesApprover && !off.files, before.GrantedReveals || off.granted
		next.AIFiles = before.AIFiles || off.aiFiles
		next.Version++
		if err = storeSettings(ctx, tx, next); err != nil {
			return err
		}
		if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: username, Action: "secret.settings", Resource: settingsKey, Outcome: "success", Category: "change",
			Details: map[string]any{"reason": reason, "approver": a.Responder, "turnsOff": off.what(), "version": next.Version}}); err != nil {
			return err
		}
		return tellAdmins(ctx, tx, loosened, "One administrator alone may now "+off.what()+". "+username+" changed this and "+a.Responder+" approved it. Reason: "+reason, settingsLink)
	})
}
