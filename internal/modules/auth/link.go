package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Linking a provider from Account & security ends in one of these
// outcomes, sent back as ?auth=<code>&provider=<id>#Security so the page
// can say what happened:
//
//	linked         the sign-in is now linked
//	link-same      it was already linked to this account
//	link-other     it is linked to another account (see linkConflict)
//	link-held      it is held by a deleted, offboarded or disabled
//	               account: an administrator can release it, or, from an
//	               empty account created at a sign-in, the person can move it
//	link-replace   this account already has a different sign-in there
//	link-expired   the session ended or the attempt took too long
//	link-changed   the provider's settings changed meanwhile
//	link-disabled  the provider was turned off meanwhile
//	link-tenant    the provider's tenant is not allowed
//	link-failed    the provider did not complete the sign-in
//
// Nothing is ever linked by username or email: only the subject the
// provider proved, to the account that started the link.

// authRedirect is where a provider callback sends the browser.
func authRedirect(outcome, providerID string) string {
	if outcome == "linked" || strings.HasPrefix(outcome, "link-") {
		return "/?auth=" + outcome + "&provider=" + providerID + "#Security"
	}
	return "/?auth=" + outcome
}

// linkOutcome maps a sign-in outcome to its link outcome.
func linkOutcome(outcome string) string {
	switch {
	case outcome == "tenant":
		return "link-tenant"
	case outcome == "connect-taken":
		return "link-other"
	case outcome == "email-domain":
		return "link-email"
	case outcome == "" || outcome == "failed" || !strings.HasPrefix(outcome, "link"):
		return "link-failed"
	}
	return outcome
}

// linkConflict is kept for the account that tried to link a sign-in
// another account holds, so it can see which account and move the sign-in
// if that account is an empty one created at an earlier sign-in. The
// person proved control of the sign-in moments ago.
type linkConflict struct {
	ProviderID string `json:"providerId"`
	Subject    string `json:"subject"`
	OwnerID    string `json:"ownerId"`
	// Fresh is set when the provider reported a login during this link
	// (auth_time after it started), not a browser that was still signed
	// in to the provider, possibly as someone else.
	Fresh bool `json:"fresh"`
}

const conflictPurpose = "link-conflict"

func (m *Module) saveConflict(ctx context.Context, user string, c linkConflict) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id=$1 AND purpose=$2`, user, conflictPurpose); err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO auth_challenges VALUES($1,$2,$3,$4,now()+interval '15 minutes')`, digest(randomToken()), user, conflictPurpose, m.Vault.Seal(string(raw)))
	return err
}

func (m *Module) readConflict(ctx context.Context, q querier, user string) (linkConflict, error) {
	var c linkConflict
	var sealed string
	if err := q.QueryRow(ctx, `SELECT data FROM auth_challenges WHERE user_id::text=$1 AND purpose=$2 AND expires_at>now() ORDER BY expires_at DESC LIMIT 1`, user, conflictPurpose).Scan(&sealed); err != nil {
		return c, err
	}
	plain, err := m.Vault.Open(sealed)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal([]byte(plain), &c)
}

// LinkConflict tells the person which account holds the sign-in, and
// whether it can be moved to them.
type LinkConflict struct {
	ProviderID string `json:"providerId"`
	Provider   string `json:"provider"`
	// Username is the account that holds the sign-in.
	Username string `json:"username"`
	// Movable is set when that account was created at an earlier sign-in
	// and holds nothing else (no password, no other sign-in, nothing
	// owned), and the provider confirmed a fresh login during the link.
	Movable bool `json:"movable"`
	// Reason says why it cannot be moved.
	Reason string `json:"reason"`
	// State is the holding account's state: active, pending, suspended,
	// disabled, offboarded or deleted.
	State string `json:"state"`
	// Releasable is set when the holding account is deleted, offboarded or
	// disabled, so an administrator can release the sign-in.
	Releasable bool `json:"releasable"`
	// AutoCreated is set when a sign-in through this provider created the
	// holding account.
	AutoCreated bool `json:"autoCreated"`
	// OwnerID is the holding account, given to administrators only so they
	// can open it.
	OwnerID string `json:"ownerId,omitempty"`
}

// emptyAutoAccount explains why an account is not an empty, automatically
// created SSO account the sign-in can be taken from; "" when it is one.
func (m *Module) emptyAutoAccount(ctx context.Context, q querier, id, providerID string) (string, error) {
	var kind, hash, role, status, provisionedBy string
	var emergency, superAdmin bool
	err := q.QueryRow(ctx, `SELECT kind,password_hash,role,emergency,super_admin,status,provisioned_by FROM users WHERE id::text=$1`, id).Scan(&kind, &hash, &role, &emergency, &superAdmin, &status, &provisionedBy)
	if err != nil {
		return "", err
	}
	i, err := m.impact(ctx, q, id, OffboardInput{})
	if err != nil {
		return "", err
	}
	var factors bool
	if err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_totp WHERE user_id::text=$1) OR EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id::text=$1)`, id).Scan(&factors); err != nil {
		return "", err
	}
	managed := countRows(ctx, q, `SELECT count(*) FROM auth_directory_users WHERE user_id::text=$1`, id)+countRows(ctx, q, `SELECT count(*) FROM auth_scim_users WHERE user_id::text=$1`, id) > 0
	switch {
	// Deleting clears the password, so a deleted account counts as empty
	// only when a sign-in through this provider created it.
	case status == "deleted" && provisionedBy != providerID:
		return "It was deleted, and was not created at a sign-in through this provider", nil
	case kind != "person":
		return "It is a " + kind + " account", nil
	case hash != "":
		return "It has its own password", nil
	case emergency || superAdmin || role == "admin":
		return "It is an administrator account", nil
	case managed:
		return "A directory or SCIM connector manages it", nil
	case i.Identities != 1 || countRows(ctx, q, `SELECT count(*) FROM auth_identities WHERE user_id::text=$1 AND provider_id::text=$2`, id, providerID) != 1:
		return "It has other sign-in methods", nil
	case factors:
		return "It has its own second factors", nil
	case i.APIKeys > 0:
		return "It has API keys", nil
	case len(i.Owned) > 0 || i.Workspaces > 0 || i.Jobs > 0 || i.Invitations > 0:
		return "It owns work or belongs to workspaces", nil
	}
	return "", nil
}

func (m *Module) myLinkConflict(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Use a browser session")
		return
	}
	u := platform.CurrentUser(r)
	c, err := m.readConflict(r.Context(), m.DB, u.ID)
	if err != nil {
		platform.Error(w, 404, "No sign-in is waiting to be moved")
		return
	}
	out := LinkConflict{ProviderID: c.ProviderID}
	_ = m.DB.QueryRow(r.Context(), `SELECT name FROM auth_providers WHERE id::text=$1`, c.ProviderID).Scan(&out.Provider)
	var owner string
	var offboarded *time.Time
	if err = m.DB.QueryRow(r.Context(), `SELECT u.username,u.id::text,u.status,u.offboarded_at,u.provisioned_by=$1 FROM auth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider_id::text=$1 AND i.subject=$2`, c.ProviderID, c.Subject).
		Scan(&out.Username, &owner, &out.State, &offboarded, &out.AutoCreated); err != nil || owner != c.OwnerID {
		platform.Error(w, 404, "That sign-in is no longer linked to another account")
		return
	}
	out.Releasable = heldBy(out.State, offboarded)
	if offboarded != nil && out.State != "deleted" {
		out.State = "offboarded"
	}
	if u.Role == "admin" {
		out.OwnerID = owner
	}
	reason, err := m.emptyAutoAccount(r.Context(), m.DB, owner, c.ProviderID)
	if err != nil {
		platform.Error(w, 500, "Could not check the other account")
		return
	}
	if reason == "" && !c.Fresh {
		reason = out.Provider + " did not confirm that you signed in again just now"
	}
	out.Movable, out.Reason = reason == "", reason
	platform.JSON(w, 200, out)
}

// MoveInput moves a provider sign-in from an empty automatically created
// account. Retire disables that account afterwards.
type MoveInput struct {
	Retire bool `json:"retire"`
}

// AdminMoveInput is an administrator moving a sign-in between accounts.
type AdminMoveInput struct {
	ProviderID string `json:"providerId"`
	FromUserID string `json:"fromUserId"`
	ToUserID   string `json:"toUserId"`
	Retire     bool   `json:"retire"`
}

// MoveResult is what a move did.
type MoveResult struct {
	Moved    bool   `json:"moved"`
	Retired  bool   `json:"retired"`
	From     string `json:"from"`
	To       string `json:"to"`
	Provider string `json:"provider"`
}

var errNotMovable = errors.New("not movable")

// moveIdentity moves the from-account's sign-in at a provider to the
// to-account, ends the from-account's sessions and optionally retires it,
// all in one transaction after checking again that it holds nothing else.
func (m *Module) moveIdentity(ctx context.Context, actor platform.User, providerID, subject, from, to string, retire bool) (MoveResult, string, error) {
	var res MoveResult
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return res, "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT 1 FROM users WHERE id::text IN ($1,$2) ORDER BY id FOR UPDATE`, from, to); err != nil {
		return res, "", err
	}
	if err = tx.QueryRow(ctx, `SELECT name FROM auth_providers WHERE id::text=$1`, providerID).Scan(&res.Provider); err != nil {
		return res, "", err
	}
	if err = tx.QueryRow(ctx, `SELECT (SELECT username FROM users WHERE id::text=$1),(SELECT username FROM users WHERE id::text=$2 AND status='active')`, from, to).Scan(&res.From, &res.To); err != nil {
		return res, "That account is not active", errNotMovable
	}
	if subject == "" {
		if err = tx.QueryRow(ctx, `SELECT subject FROM auth_identities WHERE user_id::text=$1 AND provider_id::text=$2`, from, providerID).Scan(&subject); err != nil {
			return res, "That account has no sign-in at this provider", errNotMovable
		}
	}
	if from == to {
		return res, "Choose two different accounts", errNotMovable
	}
	if reason, err := m.emptyAutoAccount(ctx, tx, from, providerID); err != nil || reason != "" {
		if err != nil {
			return res, "", err
		}
		return res, reason + ", so its sign-in cannot be moved", errNotMovable
	}
	if countRows(ctx, tx, `SELECT count(*) FROM auth_identities WHERE user_id::text=$1 AND provider_id::text=$2`, to, providerID) > 0 {
		return res, "The account already has a sign-in at this provider; unlink it first", errNotMovable
	}
	tag, err := tx.Exec(ctx, `UPDATE auth_identities SET user_id=$3::uuid WHERE provider_id::text=$1 AND subject=$2 AND user_id::text=$4`, providerID, subject, to, from)
	if err != nil {
		return res, "", err
	}
	if tag.RowsAffected() != 1 {
		return res, "That sign-in is no longer linked to the other account", errNotMovable
	}
	// The emptied account keeps nothing that signs in; grants the provider
	// gave it are withdrawn (the next sign-in grants them where they belong).
	for _, q := range []string{
		`DELETE FROM sessions WHERE user_id::text=$1`,
		`DELETE FROM auth_challenges WHERE user_id::text=$1`,
		`DELETE FROM auth_grants WHERE user_id::text=$1`,
		`UPDATE users SET auth_epoch=auth_epoch+1 WHERE id::text=$1`,
	} {
		if _, err = tx.Exec(ctx, q, from); err != nil {
			return res, "", err
		}
	}
	var fromStatus string
	if err = tx.QueryRow(ctx, `SELECT status FROM users WHERE id::text=$1`, from).Scan(&fromStatus); err != nil {
		return res, "", err
	}
	// A deleted account is already retired.
	retire = retire && fromStatus != "deleted"
	if retire {
		if _, err = tx.Exec(ctx, `UPDATE users SET status='disabled',status_reason=$2,status_changed_at=now() WHERE id::text=$1`, from, "Retired: its "+res.Provider+" sign-in moved to "+res.To); err != nil {
			return res, "", err
		}
		res.Retired = true
	}
	if _, err = tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id::text=$1 AND purpose=$2`, to, conflictPurpose); err != nil {
		return res, "", err
	}
	outcome := "moved the " + res.Provider + " sign-in from " + res.From + " to " + res.To
	if retire {
		outcome += " and retired " + res.From
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "auth.identity.move", Resource: to, Outcome: outcome, Category: "identity",
		Details: map[string]any{"providerId": providerID, "from": from, "fromStatus": fromStatus, "to": to, "retired": retire}}); err != nil {
		return res, "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return res, "", err
	}
	res.Moved = true
	m.notifyUser(ctx, to, "warning", "Sign-in moved to {user}", "The "+res.Provider+" sign-in of "+res.From+" now signs in to this account. If it was not you, unlink it under Settings, Your Account, Sign-In and Security.")
	return res, "", nil
}

// moveMyConflict moves the sign-in the person just proved control of
// from the empty account that holds it to their own account.
func (m *Module) moveMyConflict(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var in MoveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	c, err := m.readConflict(r.Context(), m.DB, u.ID)
	if err != nil {
		platform.Error(w, 404, "No sign-in is waiting to be moved; link it again")
		return
	}
	if !c.Fresh {
		platform.Error(w, 409, "The provider did not confirm a fresh sign-in; sign out of it and link again")
		return
	}
	m.respondMove(w, r, u, c.ProviderID, c.Subject, c.OwnerID, u.ID, in.Retire)
}

// adminMoveIdentity is the same move done by an administrator, from an
// empty automatically created account to another active account.
func (m *Module) adminMoveIdentity(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in AdminMoveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !uuidText.MatchString(in.ProviderID) || !uuidText.MatchString(in.FromUserID) || !uuidText.MatchString(in.ToUserID) {
		platform.Error(w, 400, "Choose the provider and both accounts by ID")
		return
	}
	// Moving a sign-in into an account signs whoever holds it in as that
	// account: moving one into or out of an administrator changes them.
	if !m.guardAdministrators(w, r, in.ToUserID, false) || !m.guardAdministrators(w, r, in.FromUserID, false) {
		return
	}
	m.respondMove(w, r, platform.CurrentUser(r), in.ProviderID, "", in.FromUserID, in.ToUserID, in.Retire)
}

func (m *Module) respondMove(w http.ResponseWriter, r *http.Request, actor platform.User, providerID, subject, from, to string, retire bool) {
	res, reason, err := m.moveIdentity(r.Context(), actor, providerID, subject, from, to, retire)
	switch {
	case errors.Is(err, errNotMovable):
		platform.Error(w, 409, reason)
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Account or provider not found")
	case err != nil:
		platform.Error(w, 500, "Could not move the sign-in")
	default:
		platform.JSON(w, 200, res)
	}
}

// linkFailures gives a callback's failures their link outcome when the
// flow links a sign-in to a signed-in account; ordinary sign-ins keep
// the sign-in page's outcomes.
func (m *Module) linkFailures(fail func(string, string), linkedUser string, flow oauthFlow) func(string, string) {
	linking := linkedUser != "" && !flow.Test
	return func(reason, outcome string) {
		switch {
		case linking:
			outcome = linkOutcome(outcome)
			if reason == "" {
				reason = "Link refused"
			}
		case outcome == "linked" || strings.HasPrefix(outcome, "link-"):
			outcome = "failed"
		}
		fail(reason, outcome)
	}
}

// completeLink links the subject a provider proved to the account that
// started the link, or says exactly why it did not.
func (m *Module) completeLink(w http.ResponseWriter, r *http.Request, ctx context.Context, tx pgx.Tx, p Provider, flow oauthFlow, user, subject string, claims map[string]any, refuse func(string, string)) {
	// The transaction holds the provider row; end it before a refusal
	// records the provider's health.
	fail := func(reason, outcome string) {
		_ = tx.Rollback(ctx)
		refuse(reason, outcome)
	}
	var valid bool
	// The session that started the link, found by its ID so a token
	// rotation during the round trip does not end the link.
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id WHERE (s.token_hash=$1 OR ($3<>'' AND s.id::text=$3)) AND s.user_id=$2 AND s.expires_at>now() AND u.status='active')`, flow.Session, user, flow.SessionID).Scan(&valid); err != nil || !valid {
		fail("Link refused: the session that started it ended", "link-expired")
		return
	}
	var owner string
	err := tx.QueryRow(ctx, `SELECT user_id::text FROM auth_identities WHERE provider_id=$1 AND subject=$2`, p.ID, subject).Scan(&owner)
	switch {
	case err == nil && owner == user:
		_ = tx.Rollback(ctx)
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: user, Username: "linked-user:" + user}))
		platform.Audit(m.DB, r, "auth.identity.link", p.ID, "already linked")
		http.Redirect(w, r, authRedirect("link-same", p.ID), 303)
		return
	case err == nil:
		var status string
		var offboarded *time.Time
		_ = tx.QueryRow(ctx, `SELECT status,offboarded_at FROM users WHERE id::text=$1`, owner).Scan(&status, &offboarded)
		_ = tx.Rollback(ctx)
		if err = m.saveConflict(ctx, user, linkConflict{ProviderID: p.ID, Subject: subject, OwnerID: owner, Fresh: freshLogin(flow, claims)}); err != nil {
			fail("", "link-failed")
			return
		}
		if heldBy(status, offboarded) {
			fail("Link refused: the sign-in is held by a deleted, offboarded or disabled account", "link-held")
			return
		}
		fail("Link refused: the sign-in is linked to another account", "link-other")
		return
	case !errors.Is(err, pgx.ErrNoRows):
		fail("", "link-failed")
		return
	}
	var has bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_identities WHERE user_id=$1 AND provider_id=$2)`, user, p.ID).Scan(&has); err != nil || has {
		fail("Link refused: the account already has a different sign-in at this provider", "link-replace")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject) VALUES($1,$2,$3,$4)`, platform.ID(), user, p.ID, subject); err != nil {
		fail("", "link-failed")
		return
	}
	if err = clearRelease(ctx, tx, p.ID, subject); err != nil {
		fail("", "link-failed")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail("", "link-failed")
		return
	}
	m.recordHealth(r.Context(), p.ID, true, "")
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: user, Username: "linked-user:" + user}))
	platform.Audit(m.DB, r, "auth.identity.link", p.ID, "success")
	m.notifyUser(r.Context(), user, "warning", "Sign-in linked for {user}", "A sign-in from "+p.Name+" was linked to the account. If it was not you, unlink it under Settings, Your Account, Sign-In and Security.")
	http.Redirect(w, r, authRedirect("linked", p.ID), 303)
}

// providerChanged says why a callback's provider no longer matches the
// flow that started it: gone, turned off, or with other settings.
func providerChanged(p Provider, err error, flow oauthFlow) (string, string) {
	switch {
	case err != nil:
		return "The provider was removed during the sign-in", "link-disabled"
	case !p.Enabled && !flow.Test:
		return "The provider was turned off during the sign-in", "link-disabled"
	case p.Version != flow.Version:
		return fmt.Sprintf("The provider's settings changed during the sign-in (version %d, now %d)", flow.Version, p.Version), "link-changed"
	}
	return "", ""
}

// freshLogin reports whether the provider says the person logged in after
// the link started (auth_time, or SAML's AuthnInstant), which linking asks
// for with prompt=login and max_age=0 (ForceAuthn for SAML).
func freshLogin(flow oauthFlow, claims map[string]any) bool {
	at, ok := claims["auth_time"].(float64)
	if !ok {
		if n, isNumber := claims["auth_time"].(json.Number); isNumber {
			at, _ = n.Float64()
			ok = true
		}
	}
	return flow.Link && flow.Started > 0 && ok && int64(at) >= flow.Started-5
}
