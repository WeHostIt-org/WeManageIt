package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// resetMFA removes another person's second factors (authenticator,
// passkeys and recovery codes), for someone who lost them, and signs them
// out everywhere. It needs an administrator who signed in within five
// minutes and a reason, which is recorded.
func (m *Module) resetMFA(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Reason = strings.TrimSpace(in.Reason); len(in.Reason) < 5 || len(in.Reason) > 500 {
		platform.Error(w, 400, "Say why (5–500 characters), such as how you confirmed who asked")
		return
	}
	id := r.PathValue("id")
	if !m.guardAdministrators(w, r, id, false) {
		return
	}
	if id == platform.CurrentUser(r).ID {
		platform.Error(w, 400, "Change your own second factors under Settings, Your Account")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not reset second factors")
		return
	}
	defer tx.Rollback(ctx)
	var username string
	if err = tx.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1 FOR UPDATE`, id).Scan(&username); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "User not found")
		} else {
			platform.Error(w, 500, "Could not reset second factors")
		}
		return
	}
	removed := 0
	for _, table := range []string{"auth_totp", "auth_passkeys", "auth_recovery"} {
		tag, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id::text=$1`, id)
		if err != nil {
			platform.Error(w, 500, "Could not reset second factors")
			return
		}
		removed += int(tag.RowsAffected())
	}
	// Everything signed in with the old factors ends.
	for _, q := range []string{`UPDATE users SET auth_epoch=auth_epoch+1 WHERE id::text=$1`, `DELETE FROM sessions WHERE user_id::text=$1`, `DELETE FROM auth_challenges WHERE user_id::text=$1`, revokeKeysSQL} {
		if _, err = tx.Exec(ctx, q, id); err != nil {
			platform.Error(w, 500, "Could not reset second factors")
			return
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'user.mfa.reset',$2,$3)`, platform.CurrentUser(r).Username, id, "success: "+in.Reason); err != nil {
		platform.Error(w, 500, "Could not record the reset")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not reset second factors")
		return
	}
	platform.JSON(w, 200, map[string]any{"username": username, "removed": removed})
}
