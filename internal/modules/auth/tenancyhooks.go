package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// TenantGate gives an authenticated request its tenant (docs/TENANCY.md,
// "Request tenant"). It runs after the person is known and before
// permissions are applied; it answers the request itself and returns false
// when the person may not act in any tenant this request could have.
type TenantGate func(w http.ResponseWriter, r *http.Request) (*http.Request, bool)

// TenantSignIn reports whether a person may sign in at the tenant's own
// sign-in address (slug). It must take about the same time whatever the
// answer, and an empty userID or an unknown slug is simply false.
type TenantSignIn func(ctx context.Context, userID, slug string) bool

// TenantStaff reports whether a person is platform staff, for sign-ins
// that never pass the gate (File Sharing's WebDAV, SFTP and FTP).
type TenantStaff func(ctx context.Context, userID string) bool

// SetTenantStaff installs the platform staff check. Until it is set
// everyone counts as staff, as before tenants.
func (m *Module) SetTenantStaff(f TenantStaff) { m.tenantStaff.Store(&f) }

// platformPerson is the TenantStaff check, true when none is installed.
func (m *Module) platformPerson(ctx context.Context, userID string) bool {
	if f := m.tenantStaff.Load(); f != nil && *f != nil {
		return (*f)(ctx, userID)
	}
	return true
}

// SetTenantGate installs the tenancy module's gate. Until it is set every
// request keeps the tenant the request middleware gave it (the platform).
func (m *Module) SetTenantGate(g TenantGate) { m.tenantGate.Store(&g) }

// SetTenantSignIn installs the check for tenant sign-in addresses. Until
// it is set, a sign-in that names a tenant is refused like a wrong
// password.
func (m *Module) SetTenantSignIn(f TenantSignIn) { m.tenantSignIn.Store(&f) }

// tenantGated runs the tenant gate, when there is one, before next.
func (m *Module) tenantGated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g := m.tenantGate.Load(); g != nil && *g != nil {
			var ok bool
			if r, ok = (*g)(w, r); !ok {
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// TenantDomain names the tenant whose verified domain a request came to
// (its slug), "" on every other host (TN6).
type TenantDomain func(r *http.Request) string

// SetTenantDomain installs the domain check: a password sign-in on a
// tenant's domain is a sign-in at that tenant's address, whatever tenant
// the request names.
func (m *Module) SetTenantDomain(f TenantDomain) { m.tenantDomain.Store(&f) }

// TenantSession records, in the transaction that makes a browser session,
// that it was issued on a tenant's verified domain (TN6), so the gate
// accepts it on that domain only. An error fails the sign-in.
type TenantSession func(ctx context.Context, tx pgx.Tx, sessionID string, r *http.Request) error

// SetTenantSession installs the session hook.
func (m *Module) SetTenantSession(f TenantSession) { m.tenantSession.Store(&f) }

// bindSession runs the TenantSession hook, nothing when none is installed.
func (m *Module) bindSession(ctx context.Context, tx pgx.Tx, sessionID string, r *http.Request) error {
	if f := m.tenantSession.Load(); f != nil && *f != nil {
		return (*f)(ctx, tx, sessionID, r)
	}
	return nil
}

// domainTenant is the TenantDomain check, "" when none is installed.
func (m *Module) domainTenant(r *http.Request) string {
	if f := m.tenantDomain.Load(); f != nil && *f != nil {
		return (*f)(r)
	}
	return ""
}

// TenantRules are the sign-in rules people's tenants set beyond the
// platform's (docs/TENANTS.md, "Security policy"). Only a password's length
// is ever passed on.
type TenantRules interface {
	// PasswordUsed notes, at a password sign-in, whether a password of n
	// characters meets each of the person's tenants' rules.
	PasswordUsed(ctx context.Context, userID string, n int)
	// PasswordMinimum is the strictest of them, 0 for none.
	PasswordMinimum(ctx context.Context, userID string) int
	// KeyDays is the longest an API key made in ctx's tenant may last, 0
	// for the platform's.
	KeyDays(ctx context.Context) int
}

// SetTenantRules installs the tenants' rules.
func (m *Module) SetTenantRules(t TenantRules) { m.tenantRules.Store(&t) }

func (m *Module) rules() TenantRules {
	if t := m.tenantRules.Load(); t != nil {
		return *t
	}
	return nil
}

func (m *Module) tenantPasswordUsed(ctx context.Context, userID, password string) {
	if t := m.rules(); t != nil {
		t.PasswordUsed(ctx, userID, utf8.RuneCountInString(password))
	}
}

// tenantPasswordProblem is why a person's new password is too short for one
// of their tenants, "" when it is not.
func (m *Module) tenantPasswordProblem(ctx context.Context, userID, password string) string {
	if t := m.rules(); t != nil {
		if min := t.PasswordMinimum(ctx, userID); utf8.RuneCountInString(password) < min {
			return "A tenant you belong to asks for a password of at least " + strconv.Itoa(min) + " characters"
		}
	}
	return ""
}

func (m *Module) tenantKeyDays(ctx context.Context) int {
	if t := m.rules(); t != nil {
		return t.KeyDays(ctx)
	}
	return 0
}

// tenantMember is the TenantSignIn check, false when none is installed.
func (m *Module) tenantMember(ctx context.Context, userID, slug string) bool {
	if f := m.tenantSignIn.Load(); f != nil && *f != nil {
		return (*f)(ctx, userID, slug)
	}
	return false
}

// SessionID is the ID of the browser session a request signed in with
// (sessions.id), empty for API keys and other tokens.
func SessionID(ctx context.Context) string {
	id, _ := ctx.Value(sessionKey{}).(string)
	return id
}

// Limited counts an attempt at an unauthenticated or sign-in route under
// key and reports whether the key has made more than ten in a minute,
// across every Core when the Valkey add-on is in use.
func (m *Module) Limited(key string) bool { return m.limited(key) }

// LimitKey is the bucket of the request's client address that sign-in
// rate limits count by (behind trusted proxies).
func (m *Module) LimitKey(r *http.Request) string { return m.limitKey(r) }

// ValidAccount reports whether a username and password may make a new
// local account: a username of 3 to 64 characters the username rules
// allow, and a password of 12 to 72 bytes.
func ValidAccount(username, password string) bool {
	return validCredentials(credentials{Username: username, Password: password})
}

// ErrBusy means too many passwords are being hashed for unauthenticated
// requests at once; try again shortly.
var ErrBusy = errHashBusy

// HashNewPassword hashes a password for a new account made by an
// unauthenticated request, at PasswordCost, limited in how many run at
// once so sign-up cannot exhaust the CPU.
func HashNewPassword(ctx context.Context, password string) (string, error) {
	if len(password) < 12 || len(password) > 72 {
		return "", errors.New("use a password of 12 to 72 bytes")
	}
	hash, err := hashPublic(ctx, password)
	return string(hash), err
}

// accountRoute reports whether a request only changes the person's own
// account security (password, factors, sessions) or reads it. Tenancy lets
// these through in every tenant, a suspended one included.
func accountRoute(r *http.Request) bool {
	p := r.URL.EscapedPath()
	if shareExact[r.Method+" "+p] && !strings.Contains(p, "file-access") {
		return true
	}
	return r.Method == http.MethodDelete && (strings.HasPrefix(p, "/api/me/sessions/") || strings.HasPrefix(p, "/api/me/passkeys/"))
}

// HoldsRight reports whether the request's person holds a right: an
// administrator does, unless the right is separated from administration
// while separation of duties is on and they are not a super administrator;
// anyone else only through their permissions. API keys are judged by their
// owner, as everywhere.
func (m *Module) HoldsRight(r *http.Request, right string) bool {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	def, known := rightOf(right)
	if !known {
		return false
	}
	if u.Role == "admin" && (!def.Separated || !m.accessSettings(ctx).SeparateDuties || m.isSuperAdmin(ctx, u.ID)) {
		return true
	}
	e, err := m.effectiveFor(ctx, u.ID)
	if err != nil {
		return false
	}
	_, held := e.Rights[right]
	return held
}

// AccountRoute is accountRoute for the tenancy module.
func AccountRoute(r *http.Request) bool { return accountRoute(r) }

// SecondFactor reports whether a session's methods include a second
// factor or a passkey (assurance mfa or better).
func SecondFactor(amr []string) bool { return assuranceRank[Assurance(amr)] >= assuranceRank["mfa"] }
