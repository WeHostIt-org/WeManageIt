package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// User lifecycle: accounts are pending, active, suspended (a temporary
// hold that keeps grants and keys), disabled or deleted (a tombstone that
// keeps linked identities, so no provider can quietly recreate the
// account). Each account can have an accountable owner, who sees it and
// reviews its access. Offboarding is previewed and applied in bulk, and an
// offboarded account is only reactivated on purpose.
const lifecycleSchema = `
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check;
ALTER TABLE users ADD CONSTRAINT users_status_check CHECK(status IN ('active','pending','disabled','suspended','deleted'));
ALTER TABLE users ADD COLUMN IF NOT EXISTS owner_id uuid REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS offboarded_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_reason text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_changed_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_seen_at timestamptz;
CREATE TABLE IF NOT EXISTS auth_reviews(id uuid PRIMARY KEY,name text NOT NULL,scope jsonb NOT NULL DEFAULT '{}',created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),
 due_at timestamptz NOT NULL,repeat_days integer NOT NULL DEFAULT 0,closed_at timestamptz,closed_by text NOT NULL DEFAULT '',next_id uuid);
CREATE TABLE IF NOT EXISTS auth_review_items(review_id uuid NOT NULL REFERENCES auth_reviews(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 reviewer_id uuid REFERENCES users(id) ON DELETE SET NULL,snapshot jsonb NOT NULL DEFAULT '{}',decision text NOT NULL DEFAULT '' CHECK(decision IN ('','retain','revoke')),
 note text NOT NULL DEFAULT '',decided_by text NOT NULL DEFAULT '',decided_at timestamptz,applied_at timestamptz,PRIMARY KEY(review_id,user_id));
CREATE TABLE IF NOT EXISTS auth_offboardings(id uuid PRIMARY KEY,reason text NOT NULL,transfer_to uuid,results jsonb NOT NULL,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
`

// status sets an account's state. Suspension is a reversible hold: grants
// and API keys stay, but nothing signs in or calls the API. Disabling also
// removes API keys. Reactivating an offboarded or deleted account needs
// reactivate, so it never happens by accident.
func (m *Module) userStatus(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		Status     string `json:"status"`
		Reason     string `json:"reason"`
		Reactivate bool   `json:"reactivate"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Status != "active" && in.Status != "disabled" && in.Status != "suspended" {
		platform.Error(w, 400, "Choose active, suspended or disabled")
		return
	}
	if len(in.Reason) > 300 {
		platform.Error(w, 400, "Keep the reason to 300 characters")
		return
	}
	id := r.PathValue("id")
	if !m.guardAdministrators(w, r, id, false) {
		return
	}
	if code, err := m.SetUserStatus(r.Context(), platform.CurrentUser(r).ID, id, in.Status, in.Reason, in.Reactivate); err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	outcome := "success"
	if in.Reason != "" {
		outcome = in.Reason
	}
	platform.Audit(m.DB, r, "user."+in.Status, id, outcome)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// MayChangeAccount says whether a person may change an account's state:
// an administrator with that role of their own, and another
// administrator's only as a super administrator.
func (m *Module) MayChangeAccount(ctx context.Context, actor platform.User, id string) bool {
	var own, target string
	if m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active'`, actor.ID).Scan(&own) != nil || own != "admin" ||
		m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1`, id).Scan(&target) != nil {
		return false
	}
	return target != "admin" || m.isSuperAdmin(ctx, actor.ID)
}

// SetUserStatus changes an account's state for actor, whose right to do so
// the caller has checked, and signs the account out everywhere. It answers
// the status of a refusal. The caller writes the audit entry.
func (m *Module) SetUserStatus(ctx context.Context, actor, id, to, reason string, reactivate bool) (int, error) {
	failed := errors.New("Could not update user")
	if id == actor && to != "active" {
		return 409, errors.New("You cannot disable your own account")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 500, failed
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.users'))`); err != nil {
		return 500, failed
	}
	var name, role, status string
	var offboarded *time.Time
	if err = tx.QueryRow(ctx, `SELECT username,role,status,offboarded_at FROM users WHERE id::text=$1 FOR UPDATE`, id).Scan(&name, &role, &status, &offboarded); err != nil {
		return 404, errors.New("User not found")
	}
	if to == "active" && (status == "deleted" || offboarded != nil) && !reactivate {
		return 409, errors.New("This account was offboarded. Reactivate it explicitly (reactivate) if that is intended")
	}
	if role == "admin" && to != "active" {
		var others int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND status='active' AND id::text<>$1`, id).Scan(&others); err != nil || others == 0 {
			return 409, errors.New("Keep at least one active administrator")
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE users SET status=$2,auth_epoch=auth_epoch+1,status_reason=$3,status_changed_at=now(),offboarded_at=CASE WHEN $2='active' THEN NULL ELSE offboarded_at END WHERE id::text=$1`, id, to, strings.TrimSpace(reason)); err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=$1`, id)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id::text=$1`, id)
	}
	if err == nil && to == "disabled" {
		_, err = tx.Exec(ctx, `DELETE FROM auth_api_keys WHERE user_id::text=$1`, id)
	}
	if err == nil && to == "disabled" {
		_, err = tx.Exec(ctx, `DELETE FROM auth_app_grants WHERE user_id::text=$1`, id)
	}
	if err != nil || tx.Commit(ctx) != nil {
		return 500, failed
	}
	if to != "active" && m.Terminals != nil {
		m.Terminals(name, true)
	}
	return 200, nil
}

// setOwner names the person accountable for an account: they see its
// access and review it.
func (m *Module) setOwner(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardAdministrators(w, r, r.PathValue("id"), false) {
		return
	}
	var in struct {
		OwnerID string `json:"ownerId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	var owner any
	if in.OwnerID != "" {
		if in.OwnerID == id {
			platform.Error(w, 400, "An account cannot own itself")
			return
		}
		var ok bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND status='active')`, in.OwnerID).Scan(&ok); !ok {
			platform.Error(w, 400, "Choose an active owner")
			return
		}
		owner = in.OwnerID
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE users SET owner_id=$2 WHERE id::text=$1`, id, owner)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "User not found")
		return
	}
	platform.Audit(m.DB, r, "user.owner", id, fmt.Sprint("owner ", in.OwnerID))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// deleteUser leaves a tombstone: the username, identities and history
// stay, so the same provider subject can never sign in to a new account,
// while personal data, credentials and memberships go.
func (m *Module) deleteUser(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	id := r.PathValue("id")
	if !m.guardAdministrators(w, r, id, false) {
		return
	}
	if id == platform.CurrentUser(r).ID {
		platform.Error(w, 409, "You cannot delete your own account")
		return
	}
	var in OffboardInput
	in.UserIDs, in.Reason = []string{id}, "Account deleted"
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not delete the account")
		return
	}
	defer tx.Rollback(r.Context())
	var owned int
	impact, err := m.impact(r.Context(), tx, id, in)
	if err != nil {
		platform.Error(w, 404, "User not found")
		return
	}
	for _, o := range impact.Owned {
		owned += o.Count
	}
	if owned > 0 {
		platform.Error(w, 409, "Offboard this account and transfer what it owns first")
		return
	}
	if impact.Blocked != "" {
		platform.Error(w, 409, impact.Blocked)
		return
	}
	if err = m.offboardOne(r.Context(), tx, id, in, platform.CurrentUser(r).Username); err == nil {
		_, err = tx.Exec(r.Context(), `UPDATE users SET status='deleted',email='',display_name='',password_hash='',owner_id=NULL WHERE id::text=$1`, id)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_totp WHERE user_id::text=$1`, id)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_passkeys WHERE user_id::text=$1`, id)
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_recovery WHERE user_id::text=$1`, id)
	}
	for _, hook := range m.OnDelete {
		if err == nil {
			err = hook(r.Context(), tx, id)
		}
	}
	if err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not delete the account")
		return
	}
	if m.Terminals != nil {
		m.Terminals(impact.Username, true)
	}
	platform.Audit(m.DB, r, "user.delete", id, "tombstone kept")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// OffboardInput is a bulk offboarding request. ProviderID limits it to one
// linked sign-in: that identity is removed and its sessions end, and the
// account otherwise stays.
type OffboardInput struct {
	UserIDs    []string `json:"userIds"`
	TransferTo string   `json:"transferTo"`
	ProviderID string   `json:"providerId"`
	// Jobs is "cancel" to cancel the person's queued and running jobs, or
	// "keep" to let them finish.
	Jobs   string `json:"jobs"`
	Reason string `json:"reason"`
}

// Owned counts one kind of thing an account owns.
type Owned struct {
	Table string `json:"table"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// Impact is what offboarding one account changes.
type Impact struct {
	UserID      string  `json:"userId"`
	Username    string  `json:"username"`
	Role        string  `json:"role"`
	Status      string  `json:"status"`
	Sessions    int     `json:"sessions"`
	APIKeys     int     `json:"apiKeys"`
	Challenges  int     `json:"challenges"`
	Terminals   int     `json:"terminals"`
	Jobs        int     `json:"jobs"`
	Workspaces  int     `json:"workspaces"`
	Invitations int     `json:"invitations"`
	Identities  int     `json:"identities"`
	Elevations  int     `json:"elevations"`
	Owned       []Owned `json:"owned"`
	// Blocked says why this account cannot be offboarded as asked.
	Blocked string `json:"blocked"`
	Applied bool   `json:"applied"`
}

var ownedLabels = map[string]string{
	"schedules": "schedules", "git_repositories": "Git repositories", "procedures": "procedures", "webhook_triggers": "webhooks",
	"gitops_syncs": "GitOps syncs", "triggers": "event triggers", "builds": "builds", "checkouts": "checkouts", "routes": "HTTP routes",
	"backup_policies": "backup policies", "automations": "automations", "workers": "workers", "delivery_targets": "delivery targets",
}

// ownedTables finds every column that records an account as owner, so
// offboarding transfers everything without a list to keep in step.
func ownedTables(ctx context.Context, q querier) ([][2]string, error) {
	rows, err := q.Query(ctx, `SELECT k.table_name,k.column_name FROM information_schema.table_constraints c
 JOIN information_schema.key_column_usage k ON k.constraint_name=c.constraint_name AND k.table_schema=c.table_schema
 JOIN information_schema.constraint_column_usage u ON u.constraint_name=c.constraint_name AND u.table_schema=c.table_schema
 WHERE c.constraint_type='FOREIGN KEY' AND c.table_schema=current_schema() AND u.table_name='users' AND k.column_name IN ('owner_id','owner') AND k.table_name<>'users'
 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := [][2]string{}
	for rows.Next() {
		var t, c string
		if rows.Scan(&t, &c) == nil {
			out = append(out, [2]string{t, c})
		}
	}
	return out, rows.Err()
}

func countRows(ctx context.Context, q querier, query string, args ...any) int {
	var n int
	_ = q.QueryRow(ctx, query, args...).Scan(&n)
	return n
}

// impact previews what offboarding changes for one account.
func (m *Module) impact(ctx context.Context, q querier, id string, in OffboardInput) (Impact, error) {
	var i Impact
	if err := q.QueryRow(ctx, `SELECT id,username,role,status FROM users WHERE id::text=$1`, id).Scan(&i.UserID, &i.Username, &i.Role, &i.Status); err != nil {
		return i, err
	}
	i.Owned = []Owned{}
	i.Sessions = countRows(ctx, q, `SELECT count(*) FROM sessions WHERE user_id::text=$1 AND expires_at>now()`, id)
	i.APIKeys = countRows(ctx, q, `SELECT count(*) FROM auth_api_keys WHERE user_id::text=$1 AND expires_at>now()`, id)
	i.Challenges = countRows(ctx, q, `SELECT count(*) FROM auth_challenges WHERE user_id::text=$1 AND expires_at>now()`, id)
	i.Identities = countRows(ctx, q, `SELECT count(*) FROM auth_identities WHERE user_id::text=$1`, id)
	i.Invitations = countRows(ctx, q, `SELECT count(*) FROM auth_invitations WHERE created_by=$1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at>now()`, i.Username)
	if hasTable(ctx, q, "workspace_members") {
		i.Workspaces = countRows(ctx, q, `SELECT count(*) FROM workspace_members WHERE user_id::text=$1`, id)
	}
	if hasTable(ctx, q, "jobs") {
		i.Jobs = countRows(ctx, q, `SELECT count(*) FROM jobs WHERE actor_id::text=$1 AND state IN ('pending','running')`, id)
	}
	if hasTable(ctx, q, "auth_elevations") {
		i.Elevations = countRows(ctx, q, `SELECT count(*) FROM auth_elevations WHERE user_id::text=$1 AND state IN ('pending','approved','active')`, id)
	}
	if m.Terminals != nil {
		i.Terminals = m.Terminals(i.Username, false)
	}
	tables, err := ownedTables(ctx, q)
	if err != nil {
		return i, err
	}
	for _, t := range tables {
		if n := countRows(ctx, q, `SELECT count(*) FROM `+pgx.Identifier{t[0]}.Sanitize()+` WHERE `+pgx.Identifier{t[1]}.Sanitize()+`::text=$1`, id); n > 0 {
			label := ownedLabels[t[0]]
			if label == "" {
				label = strings.ReplaceAll(t[0], "_", " ")
			}
			i.Owned = append(i.Owned, Owned{Table: t[0], Label: label, Count: n})
		}
	}
	switch {
	case in.ProviderID != "":
		if countRows(ctx, q, `SELECT count(*) FROM auth_identities WHERE user_id::text=$1 AND provider_id::text=$2`, id, in.ProviderID) == 0 {
			i.Blocked = "Not linked to that provider"
		}
	case i.Status == "deleted":
		i.Blocked = "Already deleted"
	case len(i.Owned) > 0 && in.TransferTo == "":
		i.Blocked = "Owns automation or configuration: choose who takes it over"
	case in.TransferTo == id:
		i.Blocked = "Cannot transfer to the person being offboarded"
	}
	return i, nil
}

func (m *Module) checkOffboard(ctx context.Context, q querier, in *OffboardInput, actor string) ([]Impact, error) {
	if len(in.UserIDs) == 0 || len(in.UserIDs) > 200 {
		return nil, errors.New("Choose 1–200 accounts")
	}
	if in.Jobs == "" {
		in.Jobs = "keep"
	}
	if in.Jobs != "keep" && in.Jobs != "cancel" {
		return nil, errors.New("Jobs are kept or cancelled")
	}
	if in.TransferTo != "" && countRows(ctx, q, `SELECT count(*) FROM users WHERE id::text=$1 AND status='active'`, in.TransferTo) == 0 {
		return nil, errors.New("Transfer to an active account")
	}
	out := []Impact{}
	admins := []string{}
	for _, id := range in.UserIDs {
		i, err := m.impact(ctx, q, id, *in)
		if err != nil {
			return nil, errors.New("No such account")
		}
		if id == actor {
			i.Blocked = "You cannot offboard yourself"
		}
		if in.TransferTo != "" && sliceHas(in.UserIDs, in.TransferTo) {
			i.Blocked = "The new owner is also being offboarded"
		}
		if i.Role == "admin" && i.Status == "active" && in.ProviderID == "" {
			admins = append(admins, id)
		}
		out = append(out, i)
	}
	if len(admins) > 0 {
		var remaining int
		_ = q.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND status='active' AND NOT(id::text=ANY($1))`, admins).Scan(&remaining)
		if remaining == 0 {
			for k := range out {
				if out[k].Role == "admin" {
					out[k].Blocked = "This would leave no active administrator"
				}
			}
		}
	}
	return out, nil
}

func sliceHas(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (m *Module) previewOffboarding(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in OffboardInput
	if !platform.Decode(w, r, &in) {
		return
	}
	impacts, err := m.checkOffboard(r.Context(), m.DB, &in, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, impacts)
}

// offboardOne removes one account's access inside tx. Terminals are ended
// by the caller after commit.
func (m *Module) offboardOne(ctx context.Context, tx pgx.Tx, id string, in OffboardInput, actor string) error {
	if in.ProviderID != "" {
		if _, err := tx.Exec(ctx, `DELETE FROM auth_identities WHERE user_id::text=$1 AND provider_id::text=$2`, id, in.ProviderID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET role='viewer',role_source='default' WHERE id::text=$1 AND role_source='provider:'||$2`, id, in.ProviderID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM auth_grants WHERE user_id::text=$1 AND provider_id::text=$2`, id, in.ProviderID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET auth_epoch=auth_epoch+1 WHERE id::text=$1`, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=$1`, id)
		return err
	}
	stmts := []string{
		`UPDATE users SET status=CASE WHEN status='deleted' THEN status ELSE 'disabled' END,offboarded_at=now(),status_reason=$2,status_changed_at=now(),auth_epoch=auth_epoch+1 WHERE id::text=$1`,
		`DELETE FROM sessions WHERE user_id::text=$1`,
		`DELETE FROM auth_api_keys WHERE user_id::text=$1`,
		`DELETE FROM auth_app_grants WHERE user_id::text=$1`,
		`DELETE FROM auth_challenges WHERE user_id::text=$1`,
		`DELETE FROM auth_grants WHERE user_id::text=$1`,
		`UPDATE auth_invitations SET revoked_at=now() WHERE created_by=(SELECT username FROM users WHERE id::text=$1) AND accepted_at IS NULL AND revoked_at IS NULL`,
	}
	for _, s := range stmts {
		args := []any{id}
		if strings.Contains(s, "$2") {
			args = append(args, in.Reason)
		}
		if _, err := tx.Exec(ctx, s, args...); err != nil {
			return err
		}
	}
	if hasTable(ctx, tx, "workspace_members") {
		if _, err := tx.Exec(ctx, `DELETE FROM workspace_members WHERE user_id::text=$1`, id); err != nil {
			return err
		}
	}
	if hasTable(ctx, tx, "auth_elevations") {
		if _, err := tx.Exec(ctx, `UPDATE auth_elevations SET state='revoked',ended_at=now(),ended_by=$2 WHERE user_id::text=$1 AND state IN ('pending','approved','active')`, id, actor); err != nil {
			return err
		}
	}
	if in.Jobs == "cancel" && hasTable(ctx, tx, "jobs") {
		if _, err := tx.Exec(ctx, `UPDATE jobs SET cancel_requested=true,state=CASE WHEN state='pending' THEN 'cancelled' ELSE state END,finished_at=CASE WHEN state='pending' THEN now() ELSE finished_at END WHERE actor_id::text=$1 AND state IN ('pending','running')`, id); err != nil {
			return err
		}
	}
	if in.TransferTo != "" {
		tables, err := ownedTables(ctx, tx)
		if err != nil {
			return err
		}
		for _, t := range tables {
			if _, err = tx.Exec(ctx, `UPDATE `+pgx.Identifier{t[0]}.Sanitize()+` SET `+pgx.Identifier{t[1]}.Sanitize()+`=$2 WHERE `+pgx.Identifier{t[1]}.Sanitize()+`::text=$1`, id, in.TransferTo); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE users SET owner_id=$2 WHERE owner_id::text=$1`, id, in.TransferTo); err != nil {
			return err
		}
	}
	return nil
}

// offboard applies a reviewed offboarding: all accounts or none.
func (m *Module) offboard(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in OffboardInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 300 {
		platform.Error(w, 400, "Give a reason (up to 300 characters); it is kept with the record")
		return
	}
	for _, id := range in.UserIDs {
		if !m.guardAdministrators(w, r, id, false) {
			return
		}
	}
	id, impacts, code, err := m.EndAccounts(r.Context(), platform.CurrentUser(r), in)
	switch {
	case err != nil && impacts != nil:
		platform.JSON(w, code, map[string]any{"error": err.Error(), "impacts": impacts})
	case err != nil:
		platform.Error(w, code, err.Error())
	default:
		platform.JSON(w, 200, map[string]any{"id": id, "impacts": impacts})
	}
}

// EndAccounts applies an offboarding for actor, whose right to do so the
// caller has checked: all accounts or none. A refusal comes with its
// status, and with the impacts when one of them is in the way.
func (m *Module) EndAccounts(ctx context.Context, actor platform.User, in OffboardInput) (string, []Impact, int, error) {
	defer m.accessChanged(ctx)
	failed := errors.New("Could not offboard; nothing changed")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", nil, 500, failed
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.users'))`); err != nil {
		return "", nil, 500, failed
	}
	impacts, err := m.checkOffboard(ctx, tx, &in, actor.ID)
	if err != nil {
		return "", nil, 400, err
	}
	for _, i := range impacts {
		if i.Blocked != "" {
			return "", impacts, 409, errors.New(i.Username + ": " + i.Blocked + ". Nothing changed.")
		}
	}
	for k := range impacts {
		if err = m.offboardOne(ctx, tx, impacts[k].UserID, in, actor.Username); err != nil {
			return "", nil, 500, errors.New("Could not offboard " + impacts[k].Username + "; nothing changed")
		}
		impacts[k].Applied = true
		if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'user.offboard',$2,$3)`, actor.Username, impacts[k].UserID, offboardSummary(impacts[k], in)); err != nil {
			return "", nil, 500, failed
		}
	}
	raw, _ := json.Marshal(impacts)
	var transfer any
	if in.TransferTo != "" {
		transfer = in.TransferTo
	}
	id := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO auth_offboardings(id,reason,transfer_to,results,created_by) VALUES($1,$2,$3,$4,$5)`, id, in.Reason, transfer, raw, actor.Username); err != nil {
		return "", nil, 500, failed
	}
	if err = tx.Commit(ctx); err != nil {
		return "", nil, 500, failed
	}
	// Live terminals end now; the queued and running jobs follow the
	// chosen policy above. Requests in flight fail at their next check,
	// since every request re-reads the account.
	if in.ProviderID == "" && m.Terminals != nil {
		for k := range impacts {
			m.Terminals(impacts[k].Username, true)
		}
	}
	return id, impacts, 200, nil
}

func offboardSummary(i Impact, in OffboardInput) string {
	if in.ProviderID != "" {
		return "unlinked provider " + in.ProviderID + ": " + in.Reason
	}
	parts := []string{in.Reason, fmt.Sprintf("%d sessions, %d API keys, %d workspace memberships removed", i.Sessions, i.APIKeys, i.Workspaces)}
	for _, o := range i.Owned {
		parts = append(parts, fmt.Sprintf("%d %s transferred", o.Count, o.Label))
	}
	if i.Jobs > 0 {
		parts = append(parts, fmt.Sprintf("%d jobs %s", i.Jobs, map[string]string{"cancel": "cancelled", "keep": "left to finish"}[in.Jobs]))
	}
	return strings.Join(parts, "; ")
}

// Lifecycle is the account report: dormant, expiring, pending and
// ownerless accounts.
type Lifecycle struct {
	DormantDays int           `json:"dormantDays"`
	Dormant     []AccountLine `json:"dormant"`
	Expiring    []AccountLine `json:"expiring"`
	Pending     []AccountLine `json:"pending"`
	Unowned     []AccountLine `json:"unowned"`
	Suspended   []AccountLine `json:"suspended"`
}

// AccountLine is one account in a report.
type AccountLine struct {
	ID        string     `json:"id"`
	Username  string     `json:"username"`
	Role      string     `json:"role"`
	Status    string     `json:"status"`
	LastSeen  *time.Time `json:"lastSeen"`
	ExpiresAt *time.Time `json:"expiresAt"`
	Owner     string     `json:"owner"`
	CreatedAt time.Time  `json:"createdAt"`
	Reason    string     `json:"reason"`
}

func (m *Module) lifecycle(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("dormantDays"))
	if days < 1 || days > 730 {
		days = 90
	}
	rows, err := m.DB.Query(r.Context(), `SELECT u.id,u.username,u.role,u.status,u.last_seen_at,u.expires_at,COALESCE(o.username,''),u.created_at,u.status_reason FROM users u LEFT JOIN users o ON o.id=u.owner_id WHERE u.status<>'deleted' ORDER BY u.username`)
	if err != nil {
		platform.Error(w, 500, "Could not load accounts")
		return
	}
	defer rows.Close()
	out := Lifecycle{DormantDays: days, Dormant: []AccountLine{}, Expiring: []AccountLine{}, Pending: []AccountLine{}, Unowned: []AccountLine{}, Suspended: []AccountLine{}}
	cut, soon := time.Now().Add(-time.Duration(days)*24*time.Hour), time.Now().Add(14*24*time.Hour)
	for rows.Next() {
		var a AccountLine
		if rows.Scan(&a.ID, &a.Username, &a.Role, &a.Status, &a.LastSeen, &a.ExpiresAt, &a.Owner, &a.CreatedAt, &a.Reason) != nil {
			continue
		}
		seen := a.CreatedAt
		if a.LastSeen != nil {
			seen = *a.LastSeen
		}
		switch a.Status {
		case "pending":
			out.Pending = append(out.Pending, a)
		case "suspended":
			out.Suspended = append(out.Suspended, a)
		case "active":
			if seen.Before(cut) {
				out.Dormant = append(out.Dormant, a)
			}
			if a.ExpiresAt != nil && a.ExpiresAt.Before(soon) {
				out.Expiring = append(out.Expiring, a)
			}
			if a.Owner == "" && a.Role != "admin" {
				out.Unowned = append(out.Unowned, a)
			}
		}
	}
	platform.JSON(w, 200, out)
}

// Access reviews ask each account's owner (or the administrator who
// starts the review) to retain or revoke it. Revoked accounts are
// suspended when the review closes, never silently; recurring reviews
// start their next round when they close.

// ReviewInput starts a review.
type ReviewInput struct {
	Name       string `json:"name"`
	Role       string `json:"role"`
	Workspace  string `json:"workspace"`
	ProviderID string `json:"providerId"`
	DueDays    int    `json:"dueDays"`
	RepeatDays int    `json:"repeatDays"`
}

// Review is a review with its progress.
type Review struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Scope      ReviewInput  `json:"scope"`
	CreatedBy  string       `json:"createdBy"`
	CreatedAt  time.Time    `json:"createdAt"`
	DueAt      time.Time    `json:"dueAt"`
	RepeatDays int          `json:"repeatDays"`
	ClosedAt   *time.Time   `json:"closedAt"`
	ClosedBy   string       `json:"closedBy"`
	Total      int          `json:"total"`
	Decided    int          `json:"decided"`
	Revoked    int          `json:"revoked"`
	Items      []ReviewItem `json:"items,omitempty"`
}

// ReviewItem is one account under review.
type ReviewItem struct {
	ReviewID  string         `json:"reviewId"`
	Review    string         `json:"review"`
	UserID    string         `json:"userId"`
	Username  string         `json:"username"`
	Reviewer  string         `json:"reviewer"`
	Snapshot  map[string]any `json:"snapshot"`
	Decision  string         `json:"decision"`
	Note      string         `json:"note"`
	DecidedBy string         `json:"decidedBy"`
	DecidedAt *time.Time     `json:"decidedAt"`
	AppliedAt *time.Time     `json:"appliedAt"`
	DueAt     time.Time      `json:"dueAt"`
}

func (m *Module) createReview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in ReviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case in.Name == "" || len(in.Name) > 120:
		platform.Error(w, 400, "Name the review (up to 120 characters)")
		return
	case in.DueDays < 1 || in.DueDays > 90:
		platform.Error(w, 400, "Allow 1–90 days for the review")
		return
	case in.RepeatDays != 0 && (in.RepeatDays < 7 || in.RepeatDays > 366):
		platform.Error(w, 400, "Repeat every 7–366 days, or not at all")
		return
	case in.Role != "" && roleRank(in.Role) == 0:
		platform.Error(w, 400, "Limit to viewer, operator or admin")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not start the review")
		return
	}
	defer tx.Rollback(r.Context())
	id, n, err := m.startReview(r.Context(), tx, in, platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not start the review")
		return
	}
	platform.Audit(m.DB, r, "auth.review.start", id, fmt.Sprintf("%s: %d accounts", in.Name, n))
	platform.JSON(w, 201, map[string]any{"id": id, "accounts": n})
}

func (m *Module) startReview(ctx context.Context, tx pgx.Tx, in ReviewInput, by platform.User) (string, int, error) {
	if in.Workspace != "" && (!uuidText.MatchString(in.Workspace) || !hasTable(ctx, tx, "workspace_members")) {
		return "", 0, errors.New("Workspace not found")
	}
	id := platform.ID()
	scope, _ := json.Marshal(in)
	if _, err := tx.Exec(ctx, `INSERT INTO auth_reviews(id,name,scope,created_by,due_at,repeat_days) VALUES($1,$2,$3,$4,now()+make_interval(days=>$5),$6)`, id, in.Name, scope, by.Username, in.DueDays, in.RepeatDays); err != nil {
		return "", 0, err
	}
	query := `SELECT u.id,COALESCE(u.owner_id::text,''),u.role,u.role_source,u.last_seen_at,EXISTS(SELECT 1 FROM auth_totp t WHERE t.user_id=u.id) OR EXISTS(SELECT 1 FROM auth_passkeys p WHERE p.user_id=u.id)
 FROM users u WHERE u.status IN ('active','suspended') AND ($1='' OR u.role=$1) AND ($2='' OR EXISTS(SELECT 1 FROM auth_identities i WHERE i.user_id=u.id AND i.provider_id::text=$2))`
	if in.Workspace != "" {
		query += ` AND EXISTS(SELECT 1 FROM workspace_members wm WHERE wm.user_id=u.id AND wm.workspace_id::text=$3)`
	} else {
		query += ` AND $3=''`
	}
	rows, err := tx.Query(ctx, query, in.Role, in.ProviderID, in.Workspace)
	if err != nil {
		return "", 0, err
	}
	type item struct {
		id, owner string
		snap      map[string]any
	}
	items := []item{}
	for rows.Next() {
		var it item
		var role, source string
		var seen *time.Time
		var mfa bool
		if rows.Scan(&it.id, &it.owner, &role, &source, &seen, &mfa) == nil {
			it.snap = map[string]any{"role": role, "roleSource": source, "lastSeen": seen, "mfa": mfa}
			items = append(items, it)
		}
	}
	rows.Close()
	if len(items) == 0 {
		return "", 0, errors.New("No accounts match this scope")
	}
	for _, it := range items {
		reviewer := it.owner
		// Nobody reviews themselves: their own account goes to the
		// administrator who started the review, or stays unassigned.
		if reviewer == "" || reviewer == it.id {
			reviewer = by.ID
		}
		if reviewer == it.id {
			reviewer = ""
		}
		var rv any
		if reviewer != "" {
			rv = reviewer
		}
		if _, err = tx.Exec(ctx, `INSERT INTO auth_review_items(review_id,user_id,reviewer_id,snapshot) VALUES($1,$2,$3,$4)`, id, it.id, rv, it.snap); err != nil {
			return "", 0, err
		}
	}
	return id, len(items), nil
}

func (m *Module) reviews(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT r.id,r.name,r.scope,r.created_by,r.created_at,r.due_at,r.repeat_days,r.closed_at,r.closed_by,
 count(i.user_id),count(i.user_id) FILTER (WHERE i.decision<>''),count(i.user_id) FILTER (WHERE i.decision='revoke')
 FROM auth_reviews r LEFT JOIN auth_review_items i ON i.review_id=r.id GROUP BY r.id ORDER BY r.closed_at IS NOT NULL,r.created_at DESC LIMIT 100`)
	if err != nil {
		platform.Error(w, 500, "Could not load reviews")
		return
	}
	defer rows.Close()
	out := []Review{}
	for rows.Next() {
		var v Review
		if rows.Scan(&v.ID, &v.Name, &v.Scope, &v.CreatedBy, &v.CreatedAt, &v.DueAt, &v.RepeatDays, &v.ClosedAt, &v.ClosedBy, &v.Total, &v.Decided, &v.Revoked) == nil {
			out = append(out, v)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) reviewItems(ctx context.Context, where string, args ...any) ([]ReviewItem, error) {
	rows, err := m.DB.Query(ctx, `SELECT i.review_id,r.name,i.user_id,u.username,COALESCE(v.username,''),i.snapshot,i.decision,i.note,i.decided_by,i.decided_at,i.applied_at,r.due_at
 FROM auth_review_items i JOIN auth_reviews r ON r.id=i.review_id JOIN users u ON u.id=i.user_id LEFT JOIN users v ON v.id=i.reviewer_id WHERE `+where+` ORDER BY u.username`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewItem{}
	for rows.Next() {
		var it ReviewItem
		if err = rows.Scan(&it.ReviewID, &it.Review, &it.UserID, &it.Username, &it.Reviewer, &it.Snapshot, &it.Decision, &it.Note, &it.DecidedBy, &it.DecidedAt, &it.AppliedAt, &it.DueAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var v Review
	if err := m.DB.QueryRow(r.Context(), `SELECT id,name,scope,created_by,created_at,due_at,repeat_days,closed_at,closed_by FROM auth_reviews WHERE id::text=$1`, r.PathValue("id")).
		Scan(&v.ID, &v.Name, &v.Scope, &v.CreatedBy, &v.CreatedAt, &v.DueAt, &v.RepeatDays, &v.ClosedAt, &v.ClosedBy); err != nil {
		platform.Error(w, 404, "Review not found")
		return
	}
	items, err := m.reviewItems(r.Context(), `i.review_id::text=$1`, v.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the review")
		return
	}
	v.Items, v.Total = items, len(items)
	for _, it := range items {
		if it.Decision != "" {
			v.Decided++
		}
		if it.Decision == "revoke" {
			v.Revoked++
		}
	}
	platform.JSON(w, 200, v)
}

// myReviews lists open review items assigned to the caller, and the
// accounts the caller owns: the delegated part of administration.
func (m *Module) myReviews(w http.ResponseWriter, r *http.Request) {
	me := platform.CurrentUser(r)
	items, err := m.reviewItems(r.Context(), `i.reviewer_id::text=$1 AND r.closed_at IS NULL`, me.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load reviews")
		return
	}
	people := []AccountLine{}
	rows, err := m.DB.Query(r.Context(), `SELECT id,username,role,status,last_seen_at,expires_at,created_at FROM users WHERE owner_id::text=$1 AND status<>'deleted' ORDER BY username`, me.ID)
	if err == nil {
		for rows.Next() {
			var a AccountLine
			if rows.Scan(&a.ID, &a.Username, &a.Role, &a.Status, &a.LastSeen, &a.ExpiresAt, &a.CreatedAt) == nil {
				people = append(people, a)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, map[string]any{"items": items, "people": people})
}

// decideReview records a reviewer's decision. The assigned reviewer, or
// any administrator, decides; nobody decides about their own account.
func (m *Module) decideReview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Decision != "retain" && in.Decision != "revoke" {
		platform.Error(w, 400, "Retain or revoke")
		return
	}
	if len(in.Note) > 500 {
		platform.Error(w, 400, "Keep the note to 500 characters")
		return
	}
	me := platform.CurrentUser(r)
	if r.PathValue("user") == me.ID {
		platform.Error(w, 403, "Someone else reviews your own access")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE auth_review_items i SET decision=$3,note=$4,decided_by=$5,decided_at=now() FROM auth_reviews r
 WHERE r.id=i.review_id AND r.closed_at IS NULL AND i.review_id::text=$1 AND i.user_id::text=$2 AND (i.reviewer_id::text=$6 OR $7)`,
		r.PathValue("id"), r.PathValue("user"), in.Decision, strings.TrimSpace(in.Note), me.Username, me.ID, me.Role == "admin")
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "No open review item of yours for that account")
		return
	}
	platform.Audit(m.DB, r, "auth.review.decide", r.PathValue("user"), in.Decision+" in review "+r.PathValue("id"))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// closeReview applies revoke decisions (suspending those accounts),
// records the outcome and starts the next round of a recurring review.
func (m *Module) closeReview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardReviewClose(w, r) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not close the review")
		return
	}
	defer tx.Rollback(r.Context())
	var v Review
	var scope []byte
	if err = tx.QueryRow(r.Context(), `SELECT id,name,scope,repeat_days,closed_at FROM auth_reviews WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")).Scan(&v.ID, &v.Name, &scope, &v.RepeatDays, &v.ClosedAt); err != nil {
		platform.Error(w, 404, "Review not found")
		return
	}
	if v.ClosedAt != nil {
		platform.Error(w, 409, "Already closed")
		return
	}
	me := platform.CurrentUser(r)
	rows, err := tx.Query(r.Context(), `SELECT i.user_id::text,u.role FROM auth_review_items i JOIN users u ON u.id=i.user_id WHERE i.review_id=$1 AND i.decision='revoke' AND u.status IN ('active','suspended')`, v.ID)
	if err != nil {
		platform.Error(w, 500, "Could not close the review")
		return
	}
	revoke := map[string]string{}
	for rows.Next() {
		var id, role string
		if rows.Scan(&id, &role) == nil {
			revoke[id] = role
		}
	}
	rows.Close()
	ids := make([]string, 0, len(revoke))
	for id := range revoke {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var admins int
	_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE role='admin' AND status='active' AND NOT(id::text=ANY($1))`, ids).Scan(&admins)
	if admins == 0 {
		platform.Error(w, 409, "Revoking these accounts would leave no active administrator; change a decision first")
		return
	}
	for _, id := range ids {
		for _, s := range []string{
			`UPDATE users SET status='suspended',status_reason='Revoked in access review: '||$2,status_changed_at=now(),auth_epoch=auth_epoch+1 WHERE id::text=$1`,
			`DELETE FROM sessions WHERE user_id::text=$1`,
			`DELETE FROM auth_challenges WHERE user_id::text=$1`,
		} {
			args := []any{id}
			if strings.Contains(s, "$2") {
				args = append(args, v.Name)
			}
			if _, err = tx.Exec(r.Context(), s, args...); err != nil {
				platform.Error(w, 500, "Could not close the review; nothing changed")
				return
			}
		}
	}
	if _, err = tx.Exec(r.Context(), `UPDATE auth_review_items SET applied_at=now() WHERE review_id=$1 AND decision='revoke'`, v.ID); err != nil {
		platform.Error(w, 500, "Could not close the review")
		return
	}
	var next string
	if v.RepeatDays > 0 {
		var in ReviewInput
		_ = json.Unmarshal(scope, &in)
		in.DueDays = min(max(in.DueDays, 1), 90)
		if id, _, err := m.startReview(r.Context(), tx, in, me); err == nil {
			next = id
			_, _ = tx.Exec(r.Context(), `UPDATE auth_reviews SET due_at=now()+make_interval(days=>$2) WHERE id::text=$1`, id, v.RepeatDays)
		}
	}
	var nextArg any
	if next != "" {
		nextArg = next
	}
	if _, err = tx.Exec(r.Context(), `UPDATE auth_reviews SET closed_at=now(),closed_by=$2,next_id=$3 WHERE id=$1`, v.ID, me.Username, nextArg); err != nil {
		platform.Error(w, 500, "Could not close the review")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not close the review")
		return
	}
	var names []string
	for _, id := range ids {
		var n string
		if m.DB.QueryRow(r.Context(), `SELECT username FROM users WHERE id::text=$1`, id).Scan(&n) == nil {
			names = append(names, n)
			if m.Terminals != nil {
				m.Terminals(n, true)
			}
		}
	}
	platform.Audit(m.DB, r, "auth.review.close", v.ID, fmt.Sprintf("%d accounts suspended", len(ids)))
	platform.JSON(w, 200, map[string]any{"suspended": names, "next": next})
}
