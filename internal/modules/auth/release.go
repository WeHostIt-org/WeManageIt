package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Releasing a linked sign-in: a deleted, offboarded or disabled account
// keeps its provider sign-ins so the subject can never sign in to a fresh
// account. An administrator can release one, so the person can link it to
// the account they actually use. A released subject is remembered until it
// is linked again: it never creates an account at sign-in on its own (only
// an invitation does), so it is linked only where someone chooses.
//
// provisioned_by names the provider whose sign-in created the account, so
// a deleted account is still known to have been created automatically.
const releaseSchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS provisioned_by text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS auth_released_identities(provider_id uuid NOT NULL REFERENCES auth_providers(id) ON DELETE CASCADE,subject_digest text NOT NULL,
 from_user uuid REFERENCES users(id) ON DELETE SET NULL,released_by text NOT NULL,reason text NOT NULL,released_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(provider_id,subject_digest));
`

// ReleaseInput releases one linked sign-in. The administrator types the
// provider's name and the subject to confirm which one.
type ReleaseInput struct {
	Reason          string `json:"reason"`
	ConfirmProvider string `json:"confirmProvider"`
	ConfirmSubject  string `json:"confirmSubject"`
}

// ReleaseResult is what a release did.
type ReleaseResult struct {
	Released bool   `json:"released"`
	Provider string `json:"provider"`
	Username string `json:"username"`
}

// heldBy says whether an account's state lets its sign-ins be released:
// deleted, offboarded or disabled. Active, pending and suspended accounts
// keep theirs (offboarding one sign-in covers active accounts).
func heldBy(status string, offboarded *time.Time) bool {
	return status == "deleted" || status == "disabled" || offboarded != nil
}

// released reports whether an administrator released this subject and it
// has not been linked since.
func released(ctx context.Context, q querier, providerID, subject string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_released_identities WHERE provider_id::text=$1 AND subject_digest=$2)`, providerID, digest(subject)).Scan(&ok)
	return ok
}

// clearRelease forgets a release once the subject is linked again.
func clearRelease(ctx context.Context, tx pgx.Tx, providerID, subject string) error {
	_, err := tx.Exec(ctx, `DELETE FROM auth_released_identities WHERE provider_id::text=$1 AND subject_digest=$2`, providerID, digest(subject))
	return err
}

var errNotReleasable = errors.New("not releasable")

// releaseIdentity removes a deleted, offboarded or disabled account's
// sign-in at a provider so it can be linked to another account.
func (m *Module) releaseIdentity(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in ReleaseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id, providerID := r.PathValue("id"), r.PathValue("provider")
	if !uuidText.MatchString(id) || !uuidText.MatchString(providerID) {
		platform.Error(w, 400, "Choose the account and provider by ID")
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 300 {
		platform.Error(w, 400, "Give a reason of up to 300 characters")
		return
	}
	if !m.guardAdministrators(w, r, id, false) {
		return
	}
	actor := platform.CurrentUser(r)
	res, reason, err := m.release(r.Context(), actor, id, providerID, in)
	switch {
	case errors.Is(err, errNotReleasable):
		platform.Error(w, 409, reason)
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "That account has no sign-in at this provider")
	case err != nil:
		platform.Error(w, 500, "Could not release the sign-in")
	default:
		m.notifyUser(r.Context(), id, "warning", "Sign-in released from {user}",
			actor.Username+" released the "+res.Provider+" sign-in of "+res.Username+" ("+in.Reason+"). It can now be linked to another account.")
		platform.JSON(w, 200, res)
	}
}

func (m *Module) release(ctx context.Context, actor platform.User, id, providerID string, in ReleaseInput) (ReleaseResult, string, error) {
	var res ReleaseResult
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return res, "", err
	}
	defer tx.Rollback(ctx)
	var status string
	var offboarded *time.Time
	if err = tx.QueryRow(ctx, `SELECT username,status,offboarded_at FROM users WHERE id::text=$1 FOR UPDATE`, id).Scan(&res.Username, &status, &offboarded); err != nil {
		return res, "", err
	}
	if !heldBy(status, offboarded) {
		return res, "Only a deleted, offboarded or disabled account's sign-in can be released. To take a sign-in from an active account, offboard that sign-in under Lifecycle", errNotReleasable
	}
	var subject string
	if err = tx.QueryRow(ctx, `SELECT p.name,i.subject FROM auth_identities i JOIN auth_providers p ON p.id=i.provider_id WHERE i.user_id::text=$1 AND i.provider_id::text=$2 FOR UPDATE OF i`, id, providerID).Scan(&res.Provider, &subject); err != nil {
		return res, "", err
	}
	if !strings.EqualFold(strings.TrimSpace(in.ConfirmProvider), res.Provider) || strings.TrimSpace(in.ConfirmSubject) != subject {
		return res, "Type the provider's name and the subject exactly as shown to confirm", errNotReleasable
	}
	// The grants that sign-in gave go with it; the account keeps nothing
	// that signs in through the provider.
	for _, q := range []string{
		`DELETE FROM auth_identities WHERE user_id::text=$1 AND provider_id::text=$2`,
		`DELETE FROM auth_grants WHERE user_id::text=$1 AND provider_id::text=$2`,
	} {
		if _, err = tx.Exec(ctx, q, id, providerID); err != nil {
			return res, "", err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id::text=$1`, id); err != nil {
		return res, "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO auth_released_identities(provider_id,subject_digest,from_user,released_by,reason) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(provider_id,subject_digest) DO UPDATE SET from_user=EXCLUDED.from_user,released_by=EXCLUDED.released_by,reason=EXCLUDED.reason,released_at=now()`,
		providerID, digest(subject), id, actor.Username, in.Reason); err != nil {
		return res, "", err
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "auth.identity.release", Resource: id,
		Outcome: "released the " + res.Provider + " sign-in of " + res.Username + ": " + in.Reason, Category: "identity",
		Details: map[string]any{"providerId": providerID, "subject": subject, "status": status, "reason": in.Reason}}); err != nil {
		return res, "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return res, "", err
	}
	res.Released = true
	return res, "", nil
}
