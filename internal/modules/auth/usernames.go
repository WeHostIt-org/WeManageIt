package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// Accounts a provider creates are named from its claims: the provider's
// username claim, or preferred_username, the email address (its local part
// first), name and nickname, in that order; SAML adds the usual attribute
// names (uid, mail, cn) and GitHub uses the login. A name another account
// holds gets a suffix (kyle, kyle-2). Claims never link or adopt an
// existing account: identities are linked only by exact subject.

var (
	defaultUsernameClaims = []string{"preferred_username", "email", "name", "nickname"}
	samlUsernameClaims    = []string{"preferred_username", "uid", "email", "mail", "name", "displayName", "cn", "nickname"}
)

// Profile is what a provider's claims say about a new or returning account.
type Profile struct {
	// Username is the sanitized name the claims give, before any suffix;
	// empty when no claim gives a usable one.
	Username string `json:"username"`
	// UsernameClaim names the claim it came from.
	UsernameClaim string `json:"usernameClaim"`
	// Email is a verified address from the email claim, or empty.
	Email      string `json:"email"`
	EmailClaim string `json:"emailClaim"`
	// EmailUnverified is set when the provider marked the address unverified.
	EmailUnverified bool   `json:"emailUnverified"`
	DisplayName     string `json:"displayName"`
}

// usernameClaimsFor lists the claims tried for a username, in order: the
// configured claim, then the defaults.
func usernameClaimsFor(p Provider) []string {
	if p.Kind == "github" {
		return []string{"login"}
	}
	defaults := defaultUsernameClaims
	if p.Kind == "saml" {
		defaults = samlUsernameClaims
	}
	c := p.Policy.UsernameClaim
	if c == "" {
		return defaults
	}
	out := []string{c}
	for _, d := range defaults {
		if d != c {
			out = append(out, d)
		}
	}
	return out
}

// emailClaimsFor lists the claims read for an email address, in order.
func emailClaimsFor(p Provider) []string {
	switch {
	case p.Kind == "github":
		return nil
	case p.Policy.EmailClaim != "":
		return []string{p.Policy.EmailClaim}
	case p.Kind == "saml":
		return []string{"email", "mail"}
	}
	return []string{"email"}
}

// profileFromClaims reads a username, email and display name from verified
// claims. It never consults existing accounts.
func profileFromClaims(p Provider, claims map[string]any) Profile {
	var out Profile
	emailClaims := emailClaimsFor(p)
	for _, name := range usernameClaimsFor(p) {
		v, _ := claimValue(claims, name).(string)
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		// An address names the account by its local part when that is
		// long enough, and otherwise in full.
		if local, _, ok := strings.Cut(v, "@"); ok && (name == "email" || name == "mail" || slices.Contains(emailClaims, name)) {
			if u := sanitizeUsername(local); u != "" {
				out.Username, out.UsernameClaim = u, name
				break
			}
		}
		if u := sanitizeUsername(v); u != "" {
			out.Username, out.UsernameClaim = u, name
			break
		}
	}
	for _, c := range emailClaims {
		v, _ := claimValue(claims, c).(string)
		if strings.TrimSpace(v) == "" {
			continue
		}
		out.EmailClaim = c
		if unverified(claims["email_verified"]) {
			out.EmailUnverified = true
		} else if e, err := validEmail(v); err == nil {
			out.Email = e
		}
		break
	}
	name := ""
	text := func(key string) string { v, _ := claims[key].(string); return strings.TrimSpace(v) }
	for _, n := range []string{text("name"), text("given_name") + " " + text("family_name"), text("displayName"), text("cn"), text("givenName") + " " + text("sn")} {
		if n = strings.TrimSpace(n); n != "" {
			name = n
			break
		}
	}
	// Display names follow the profile rule: one line, at most 80 characters.
	if d := []rune(cleanName(name, 4*80)); len(d) > 80 {
		name = strings.TrimSpace(string(d[:80]))
	} else {
		name = string(d)
	}
	out.DisplayName = name
	return out
}

// unverified is true only when the provider says the address is not
// verified; a missing email_verified claim is not a refusal.
func unverified(v any) bool {
	switch x := v.(type) {
	case bool:
		return !x
	case string:
		return strings.EqualFold(x, "false")
	}
	return false
}

// cleanName drops control characters, collapses whitespace and keeps at
// most max bytes without splitting a character.
func cleanName(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	for len(s) > max {
		_, size := utf8.DecodeLastRuneInString(s)
		s = strings.TrimSpace(s[:len(s)-size])
	}
	return s
}

// sanitizeUsername fits a claim to the username rules (3–64 characters, no
// control, direction or invisible characters, no reserved prefix), or
// returns "" when it cannot.
func sanitizeUsername(s string) string {
	s = strings.Map(func(r rune) rune {
		if hiddenRune(r) {
			return -1
		}
		return r
	}, s)
	s = cleanName(s, 64)
	if len(s) < 3 || usernameProblem(s) != "" {
		return ""
	}
	return s
}

// Usernames are unique regardless of case: a trigger refuses a name
// another account holds in any case, and a unique index backs it where
// existing names allow one. Older case-only duplicates keep working.
const usernameSchema = `
CREATE OR REPLACE FUNCTION wmi_username_unique() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' OR NEW.username IS DISTINCT FROM OLD.username THEN
  IF EXISTS(SELECT 1 FROM users WHERE lower(username)=lower(NEW.username) AND id<>NEW.id) THEN
   RAISE EXCEPTION 'username % is taken', NEW.username USING ERRCODE='unique_violation';
  END IF;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS users_username_unique ON users;
CREATE TRIGGER users_username_unique BEFORE INSERT OR UPDATE OF username ON users FOR EACH ROW EXECUTE FUNCTION wmi_username_unique();
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM users GROUP BY lower(username) HAVING count(*)>1) THEN
  CREATE UNIQUE INDEX IF NOT EXISTS users_username_ci ON users(lower(username));
 ELSE
  CREATE INDEX IF NOT EXISTS users_username_lower ON users(lower(username));
 END IF;
END $$;
`

// reservedUsernamePrefixes are how Core names actors that are not
// accounts in the audit trail and approvals; no account may look like one.
var reservedUsernamePrefixes = []string{"scim:", "provider:", "federation", "elevation", "linked-user:"}

// hiddenRune reports characters that change how text displays without
// showing: format characters (bidi overrides and isolates, zero-width
// joiners and spaces) and line or paragraph separators.
func hiddenRune(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

// usernameProblem says why a name cannot be a username, or "".
func usernameProblem(name string) string {
	if !utf8.ValidString(name) {
		return "Usernames must be valid text"
	}
	for _, r := range name {
		if unicode.IsControl(r) || hiddenRune(r) {
			return "Usernames cannot contain control, text-direction or invisible characters"
		}
	}
	lower := strings.ToLower(name)
	for _, p := range reservedUsernamePrefixes {
		if strings.HasPrefix(lower, p) {
			return fmt.Sprintf("Usernames cannot start with %q", p)
		}
	}
	return ""
}

// generatedUsername is the name accounts were given before claims were
// used, and still are when no claim gives one: <kind>-<16 hex>.
func generatedUsername(kind, id string) string {
	return kind + "-" + strings.ReplaceAll(id, "-", "")[:16]
}

// uniqueUsername returns base, or base with the first free suffix (-2,
// -3, …), comparing names case-insensitively. Names in reserved count as
// taken too.
func uniqueUsername(ctx context.Context, q querier, base string, reserved map[string]bool) (string, error) {
	taken := func(name string) (bool, error) {
		if reserved[strings.ToLower(name)] {
			return true, nil
		}
		var exists bool
		err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(username)=lower($1))`, name).Scan(&exists)
		return exists, err
	}
	for n := 1; n <= 100; n++ {
		name := base
		if n > 1 {
			suffix := fmt.Sprintf("-%d", n)
			name = cleanName(base, 64-len(suffix)) + suffix
		}
		t, err := taken(name)
		if err != nil {
			return "", err
		}
		if !t {
			return name, nil
		}
	}
	name := cleanName(base, 55) + "-" + strings.ReplaceAll(platform.ID(), "-", "")[:8]
	if t, err := taken(name); err != nil || t {
		return "", errors.New("no free username")
	}
	return name, nil
}

// freeEmail returns email when no other account uses it, and "" otherwise:
// an address another account holds stays with that account.
func freeEmail(ctx context.Context, q querier, email, self string) (string, error) {
	if email == "" {
		return "", nil
	}
	var used bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(email)=lower($1) AND id::text<>$2)`, email, self).Scan(&used); err != nil {
		return "", err
	}
	if used {
		return "", nil
	}
	return email, nil
}

// newAccountName picks a new account's username from its profile, or the
// generated name when no claim gives one.
func newAccountName(ctx context.Context, q querier, p Provider, prof Profile, id string) (string, error) {
	if prof.Username == "" {
		return generatedUsername(p.Kind, id), nil
	}
	return uniqueUsername(ctx, q, prof.Username, nil)
}

type execQuerier interface {
	querier
	platform.Execer
}

// syncProfile updates a returning account's display name and email from
// its claims, for providers that ask for it. Addresses another account
// uses, unverified addresses, and accounts a directory or SCIM connector
// manages are left alone.
func syncProfile(ctx context.Context, tx execQuerier, p Provider, id string, prof Profile) error {
	var managed bool
	var display, email string
	if err := tx.QueryRow(ctx, `SELECT display_name,email,EXISTS(SELECT 1 FROM auth_directory_users WHERE user_id=$1) OR EXISTS(SELECT 1 FROM auth_scim_users WHERE user_id=$1) FROM users WHERE id=$1`, id).Scan(&display, &email, &managed); err != nil || managed {
		return err
	}
	changed := []string{}
	if prof.DisplayName != "" && prof.DisplayName != display {
		if _, err := tx.Exec(ctx, `UPDATE users SET display_name=$2 WHERE id=$1`, id, prof.DisplayName); err != nil {
			return err
		}
		changed = append(changed, "display name")
	}
	if prof.Email != "" && !strings.EqualFold(prof.Email, email) {
		free, err := freeEmail(ctx, tx, prof.Email, id)
		if err != nil {
			return err
		}
		if free != "" {
			if _, err = tx.Exec(ctx, `UPDATE users SET email=$2 WHERE id=$1`, id, free); err != nil {
				return err
			}
			// A changed address voids reset links sent to the old one.
			if _, err = tx.Exec(ctx, `UPDATE auth_password_resets SET used_at=now() WHERE user_id=$1 AND used_at IS NULL`, id); err != nil {
				return err
			}
			changed = append(changed, "email")
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "sso", Action: "user.profile.sync", Resource: id, Outcome: "updated " + strings.Join(changed, " and ") + " from " + p.Name, Category: "identity"})
}

// Rename is one account a provider's claims would rename.
type Rename struct {
	UserID string `json:"userId"`
	From   string `json:"from"`
	// To is the new username; empty when the account is skipped.
	To    string `json:"to"`
	Claim string `json:"claim"`
	// Reason says why an account is skipped.
	Reason string `json:"reason"`
}

// RenamePlan lists a provider's linked accounts that still carry a
// generated name (<kind>-<16 hex>) and the names their last sign-in's
// claims give them. Usernames set any other way are never listed.
type RenamePlan struct {
	Renames []Rename `json:"renames"`
	Skipped []Rename `json:"skipped"`
	Applied bool     `json:"applied"`
}

type renameTarget struct {
	Rename
	email, display string
	prof           Profile
}

// planRenames works out new names, reserving each so two accounts in one
// plan never get the same one.
func (m *Module) planRenames(ctx context.Context, q querier, p Provider, lock bool) ([]renameTarget, []Rename, error) {
	query := `SELECT u.id::text,u.username,u.email,u.display_name,i.claims FROM auth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider_id::text=$1 ORDER BY u.created_at,u.id`
	if lock {
		query += ` FOR UPDATE OF u`
	}
	rows, err := q.Query(ctx, query, p.ID)
	if err != nil {
		return nil, nil, err
	}
	type row struct{ id, username, email, display, claims string }
	all := []row{}
	for rows.Next() {
		var x row
		if err = rows.Scan(&x.id, &x.username, &x.email, &x.display, &x.claims); err != nil {
			rows.Close()
			return nil, nil, err
		}
		all = append(all, x)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	reserved := map[string]bool{}
	renames, skipped := []renameTarget{}, []Rename{}
	for _, x := range all {
		if x.username != generatedUsername(p.Kind, x.id) {
			continue
		}
		r := Rename{UserID: x.id, From: x.username}
		claims := m.openClaims(x.claims)
		if len(claims) == 0 {
			r.Reason = "No claims recorded yet: the next sign-in records them"
			skipped = append(skipped, r)
			continue
		}
		prof := profileFromClaims(p, claims)
		if prof.Username == "" {
			r.Reason = "No usable username claim"
			skipped = append(skipped, r)
			continue
		}
		name, err := uniqueUsername(ctx, q, prof.Username, reserved)
		if err != nil {
			return nil, nil, err
		}
		reserved[strings.ToLower(name)] = true
		r.To, r.Claim = name, prof.UsernameClaim
		renames = append(renames, renameTarget{Rename: r, email: x.email, display: x.display, prof: prof})
	}
	return renames, skipped, nil
}

func (m *Module) renamePreview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	targets, skipped, err := m.planRenames(r.Context(), m.DB, p, false)
	if err != nil {
		platform.Error(w, 500, "Could not plan renames")
		return
	}
	plan := RenamePlan{Renames: []Rename{}, Skipped: skipped}
	for _, t := range targets {
		plan.Renames = append(plan.Renames, t.Rename)
	}
	platform.JSON(w, 200, plan)
}

// applyRenames renames accounts with generated names from their last
// sign-in's claims, in one transaction. Each rename is audited with the
// old name; an empty email or display name is filled from the claims too.
func (m *Module) applyRenames(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardProvider(w, r, r.PathValue("id")) {
		return
	}
	p, _, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	plan, err := m.renameAccounts(r.Context(), p, platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not rename accounts")
		return
	}
	platform.Audit(m.DB, r, "auth.provider.rename", p.ID, fmt.Sprintf("renamed %d accounts, skipped %d", len(plan.Renames), len(plan.Skipped)))
	platform.JSON(w, 200, plan)
}

func (m *Module) renameAccounts(ctx context.Context, p Provider, actor platform.User) (RenamePlan, error) {
	plan := RenamePlan{Renames: []Rename{}, Applied: true}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return plan, err
	}
	defer tx.Rollback(ctx)
	targets, skipped, err := m.planRenames(ctx, tx, p, true)
	if err != nil {
		return plan, err
	}
	plan.Skipped = skipped
	for _, t := range targets {
		if _, err = tx.Exec(ctx, `UPDATE users SET username=$2 WHERE id::text=$1 AND username=$3`, t.UserID, t.To, t.From); err != nil {
			return plan, err
		}
		if err = carryUsername(ctx, tx, t.From, t.To); err != nil {
			return plan, err
		}
		if t.display == "" && t.prof.DisplayName != "" {
			if _, err = tx.Exec(ctx, `UPDATE users SET display_name=$2 WHERE id::text=$1`, t.UserID, t.prof.DisplayName); err != nil {
				return plan, err
			}
		}
		if t.email == "" && t.prof.Email != "" {
			free, err := freeEmail(ctx, tx, t.prof.Email, t.UserID)
			if err != nil {
				return plan, err
			}
			if free != "" {
				if _, err = tx.Exec(ctx, `UPDATE users SET email=$2 WHERE id::text=$1`, t.UserID, free); err != nil {
					return plan, err
				}
			}
		}
		if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "user.rename", Resource: t.UserID,
			Outcome:  "renamed " + t.From + " to " + t.To + " from the " + t.Claim + " claim of the last sign-in through " + p.Name,
			Category: "identity", Details: map[string]string{"from": t.From, "to": t.To, "claim": t.Claim, "providerId": p.ID}}); err != nil {
			return plan, err
		}
		plan.Renames = append(plan.Renames, t.Rename)
	}
	return plan, tx.Commit(ctx)
}
