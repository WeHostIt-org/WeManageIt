package tenancy

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Header selects the tenant of one request: a slug, a tenant ID or
// "platform". Only tenants the person may act in are accepted.
const Header = "X-WMI-Tenant"

// Roles a member has in a tenant (tenant_members.role), strongest first.
var Roles = []string{"owner", "admin", "operator", "billing", "viewer"}

func validRole(role string) bool {
	for _, r := range Roles {
		if r == role {
			return true
		}
	}
	return false
}

// asViewer is what support access acts as.
func asViewer(string) string { return "viewer" }

// manages reports whether a tenant role may manage members, invitations
// and the security policy.
func manages(role string) bool { return role == "owner" || role == "admin" }

// Access is the tenant a request acts in and what the person is there.
type Access struct {
	Tenant tenant.ID `json:"id"`
	Slug   string    `json:"slug"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
	// Role is the person's tenant role; "platform" in the platform tenant,
	// where the instance role, rights and permissions apply as always.
	Role string `json:"role"`
	// Support is set when the person is platform staff acting through a
	// support access grant rather than as a member.
	Support *SupportGrant `json:"support,omitempty"`
	// Reseller says the tenant has customers of its own (resellers.go).
	Reseller bool `json:"reseller,omitempty"`
	// RoleName names the person's role when it is one of the tenant's own.
	RoleName string `json:"roleName,omitempty"`
	// grants are the person's own role and their groups' (roles.go). Role is
	// the strongest one for the route a request is for.
	grants []grant
	policy Policy
	// withheld are the sections the platform withheld from the tenant.
	withheld []string
	// apiLimit is the tenant's API requests a minute, -1 for no limit.
	apiLimit int64
	// parent is the reseller whose customer the tenant is, 0 for none, and
	// parentRate its API requests a minute, which they share.
	parent     tenant.ID
	parentRate int64
	// passwordMeets is the tenant's password minimum the person's password
	// was last checked against: 0 when it was not checked since the rule
	// was set, -1 when it is shorter (passwords.go).
	passwordMeets int
}

// SupportGrant is an open support access grant (support.go).
type SupportGrant struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expiresAt"`
	Reason    string    `json:"reason"`
	// Waiting is a request the tenant has not approved yet.
	Waiting bool `json:"waiting,omitempty"`
}

func platformAccess() Access {
	return Access{Tenant: tenant.Platform, Slug: "platform", Name: "Platform", Status: "active", Role: "platform"}
}

type accessKey struct{}

// AccessOf is the request's Access, set by Gate.
func AccessOf(ctx context.Context) (Access, bool) {
	a, ok := ctx.Value(accessKey{}).(Access)
	return a, ok
}

// Readable reports whether a request with ctx (one the gate let through)
// could read the API path path with GET: always on the platform; inside a
// tenant only when the path is a GET route of an opened module that the
// platform has not withheld from the tenant and that the person's tenant
// role reaches. Live events use it, so a tenant's stream never names a
// path its members could not open.
func Readable(ctx context.Context, path string) bool {
	a, ok := AccessOf(ctx)
	if !ok {
		return tenant.Of(ctx) == tenant.Platform
	}
	if a.Tenant == tenant.Platform {
		return true
	}
	// Like auth's CanReadPath, a path that is only written to (…/read) is
	// read through the nearest parent that is a GET route.
	for p := path; strings.Count(p, "/") > 1; p = p[:strings.LastIndex(p, "/")] {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, p, nil)
		if err != nil {
			return false
		}
		if route, open := openRoute(r); open {
			_, _, ok := a.decide(route.section, route.min)
			return ok && !slices.Contains(a.withheld, route.section)
		}
	}
	return false
}

// errStreamEnded closes a long-lived stream whose person's standing in its
// tenant changed.
var errStreamEnded = errors.New("Your access to this tenant changed; open it again if you still may")

// StreamCheck is the re-check of a long-lived stream that r opened inside a
// tenant (live events), for the live sockets' registry to run every pass:
// the gate's decision is made once, when the stream opens, and the person
// may since have been removed from the tenant, lost support access, had
// their role changed, or seen a section withheld. It fails (and the stream
// closes) when the person could no longer open it as they did: the tenant
// is no longer one they may act in, support access no longer entered from
// this session, another role, or other withheld sections. A read error
// fails too, so a stream is never kept on a guess. Nil outside a tenant.
func (m *Module) StreamCheck(r *http.Request) func(context.Context) error {
	was, ok := AccessOf(r.Context())
	if !ok || was.Tenant == tenant.Platform || !was.Tenant.Valid() {
		return nil
	}
	userID := platform.CurrentUser(r).ID
	token := r.Header.Get("Authorization") != ""
	session := ""
	if !token && m.SessionID != nil {
		session = m.SessionID(r.Context())
	}
	key, keyed := tenant.KeyOf(r.Context())
	withheld := slices.Sorted(slices.Values(was.withheld))
	host := m.domainHost(r)
	pinned := Pinned(r.Context())
	return func(ctx context.Context) error {
		st, err := m.load(tenant.AsPlatform(ctx), userID, session, host)
		if err != nil || st.pinned != pinned || st.wrongAddress() {
			return errStreamEnded
		}
		now, found := st.pick(was.Tenant.String())
		if !found || now.Tenant != was.Tenant {
			return errStreamEnded
		}
		if now.Support != nil {
			if st.bound != now.Tenant {
				return errStreamEnded
			}
			now.lower(asViewer)
		}
		if token {
			if !keyed || key.Tenant != was.Tenant {
				return errStreamEnded
			}
			now.lower(func(role string) string { return keyTenantRole(role, key.Role) })
		}
		if !now.sameGrants(was) || !slices.Equal(slices.Sorted(slices.Values(now.withheld)), withheld) {
			return errStreamEnded
		}
		return nil
	}
}

// standing is everything about a person and their session that decides
// their tenant, read in one round trip.
type standing struct {
	// staff people may act in the platform tenant: those with no
	// membership row at all (everyone before tenants) and those with an
	// active row for the platform tenant. A row removed from another
	// tenant still counts as a row, so a person removed from their only
	// tenant never becomes staff.
	staff bool
	// bound is the tenant the browser session chose (tenant_sessions).
	bound tenant.ID
	// signedIn and amr are the session's sign-in time and methods.
	signedIn time.Time
	amr      []string
	// local reports a session begun with an account of WeManageIt's own,
	// not through an identity provider.
	local bool
	// via is the tenant whose own identity provider the session began at.
	via tenant.ID
	// options are the tenants other than the platform the person may act
	// in, as a member or through support access, active or suspended.
	options []Access
	// pinned is the tenant whose verified domain the request came to (TN6,
	// domains.go); 0 on every other host.
	pinned tenant.ID
	// domainSession is the tenant on whose verified domain the browser
	// session was issued (tenant_domain_sessions); 0 for one issued on the
	// shared address.
	domainSession tenant.ID
}

// wrongAddress reports a browser session issued on a tenant's domain that
// is used anywhere but that tenant's domain (TN6). The domain's DNS is the
// tenant's, so whoever controls it can point it elsewhere and receive the
// session's cookie; such a session must then be good for that tenant on
// its domain only, never on the shared address or another tenant's domain,
// where the same person may be staff or in other tenants.
func (st standing) wrongAddress() bool {
	return st.domainSession.Valid() && st.domainSession != st.pinned
}

var uuidShape = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// load reads a person's standing. A principal whose ID is not a UUID (an
// internal caller with no account) has no rows and is staff, as before.
// host is the request's Host (RequestHost); on a tenant's verified domain
// the standing is pinned to that tenant.
func (m *Module) load(ctx context.Context, userID, sessionID, host string) (standing, error) {
	st := standing{staff: true}
	b := &pgx.Batch{}
	if host != "" {
		b.Queue(domainSQL, host).Query(func(rows pgx.Rows) error {
			for rows.Next() {
				var slug, name string
				if err := rows.Scan(&st.pinned, &slug, &name); err != nil {
					return err
				}
			}
			return rows.Err()
		})
	}
	if !uuidShape.MatchString(userID) {
		if host == "" {
			return st, nil
		}
		err := m.DB.SendBatch(ctx, b).Close()
		return st, err
	}
	b.Queue(`SELECT NOT EXISTS(SELECT 1 FROM tenant_members WHERE user_id=$1::uuid)
 OR EXISTS(SELECT 1 FROM tenant_members WHERE user_id=$1::uuid AND tenant_id=1 AND removed_at IS NULL)`, userID).QueryRow(func(row pgx.Row) error {
		return row.Scan(&st.staff)
	})
	b.Queue(`SELECT t.id,t.slug,t.name,t.status,x.role,x.support_id,x.expires_at,x.reason,
 COALESCE(p.mfa_required,false),COALESCE(p.session_hours,0),COALESCE(p.ip_allow::text[],'{}'),
 COALESCE(p.sso_required,false),COALESCE(p.password_min,0),COALESCE(p.key_days,0),COALESCE((SELECT c.meets FROM tenant_password_checks c WHERE c.tenant_id=t.id AND c.user_id=$1::uuid),0),
 COALESCE(wmi_quota_limit(t.id,'api_requests','hard'),-1),COALESCE(t.parent_tenant_id,0),
 CASE WHEN t.parent_tenant_id IS NULL THEN -1 ELSE COALESCE(wmi_quota_limit(t.parent_tenant_id,'api_requests','hard'),-1) END,
 COALESCE((SELECT r.enabled FROM tenant_resellers r WHERE r.tenant_id=t.id),false)
 FROM (SELECT m.tenant_id,m.role,''::text support_id,NULL::timestamptz expires_at,''::text reason FROM tenant_members m WHERE m.user_id=$1::uuid AND m.removed_at IS NULL
  UNION ALL
  SELECT s.tenant_id,s.role,s.id::text,s.expires_at,s.reason FROM tenant_support_access s WHERE s.user_id=$1::uuid AND `+supportOpen+`) x
 JOIN tenants t ON t.id=x.tenant_id LEFT JOIN tenant_policies p ON p.tenant_id=t.id
 WHERE t.id<>1 AND t.status IN ('active','suspended')`, userID).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			var a Access
			var supportID, reason string
			var expires *time.Time
			var ips []string
			if err := rows.Scan(&a.Tenant, &a.Slug, &a.Name, &a.Status, &a.Role, &supportID, &expires, &reason, &a.policy.MFARequired, &a.policy.SessionHours, &ips, &a.policy.SSORequired, &a.policy.PasswordMin, &a.policy.KeyDays, &a.passwordMeets, &a.apiLimit, &a.parent, &a.parentRate, &a.Reseller); err != nil {
				return err
			}
			a.policy.IPAllow = ips
			if supportID != "" && expires != nil {
				a.Support = &SupportGrant{ID: supportID, ExpiresAt: *expires, Reason: reason}
			}
			st.options = append(st.options, a)
		}
		return rows.Err()
	})
	// The sections the platform withheld from the person's tenants
	// (sections.go); their routes answer 404 there.
	withheld := map[tenant.ID][]string{}
	b.Queue(`SELECT t.id,s.section FROM tenants t JOIN tenant_sections s ON s.tenant_id IN (t.id,t.parent_tenant_id) WHERE s.audience='tenant' AND s.hidden AND t.id IN (
 SELECT tenant_id FROM tenant_members WHERE user_id=$1::uuid AND removed_at IS NULL
 UNION SELECT tenant_id FROM tenant_support_access WHERE user_id=$1::uuid AND `+supportOpen+`)`, userID).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			var id tenant.ID
			var section string
			if err := rows.Scan(&id, &section); err != nil {
				return err
			}
			withheld[id] = append(withheld[id], section)
		}
		return rows.Err()
	})
	if uuidShape.MatchString(sessionID) {
		b.Queue(`SELECT COALESCE((SELECT tenant_id FROM tenant_sessions WHERE session_id=$1::uuid),0),created_at,amr,provider_id IS NULL,
 COALESCE((SELECT p.tenant_id FROM tenant_identity_providers p WHERE p.id=sessions.provider_id),0),
 COALESCE((SELECT tenant_id FROM tenant_domain_sessions WHERE session_id=$1::uuid),0) FROM sessions WHERE id=$1::uuid`, sessionID).Query(func(rows pgx.Rows) error {
			for rows.Next() {
				if err := rows.Scan(&st.bound, &st.signedIn, &st.amr, &st.local, &st.via, &st.domainSession); err != nil {
					return err
				}
			}
			return rows.Err()
		})
	}
	settle := readRoles(b, userID)
	if err := m.DB.SendBatch(ctx, b).Close(); err != nil {
		return st, err
	}
	settle(st.options)
	for i := range st.options {
		st.options[i].withheld = withheld[st.options[i].Tenant]
	}
	// Membership comes before support access to the same tenant, then by
	// slug, so choices are stable.
	sort.SliceStable(st.options, func(i, j int) bool {
		if st.options[i].Slug != st.options[j].Slug {
			return st.options[i].Slug < st.options[j].Slug
		}
		return st.options[i].Support == nil && st.options[j].Support != nil
	})
	return st, nil
}

// pick finds the tenant a request names (slug, ID or "platform") among
// those the person may act in.
func (st standing) pick(want string) (Access, bool) {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "platform" || want == tenant.Platform.String() {
		return platformAccess(), st.staff
	}
	id, _ := strconv.ParseInt(want, 10, 64)
	for _, a := range st.options {
		if a.Slug == want || id > 0 && int64(a.Tenant) == id {
			return a, true
		}
	}
	return Access{}, false
}

// home is the tenant of a request that names none: the platform for
// staff, else the person's only tenant as a member. Someone with several
// tenants, or none, must choose.
func (st standing) home() (Access, bool) {
	if st.staff {
		return platformAccess(), true
	}
	var only []Access
	for _, a := range st.options {
		if a.Support == nil {
			only = append(only, a)
		}
	}
	if len(only) == 1 {
		return only[0], true
	}
	return Access{}, false
}

// Messages. A tenant the person may not enter is never named or confirmed:
// an unknown slug, an archived tenant and someone else's all read the same.
const (
	noAccess        = "You do not have access to that tenant"
	tokensPlatform  = "API keys and tokens act in the platform tenant only"
	chooseMessage   = "Choose a tenant to continue"
	suspendedNotice = "This tenant is suspended, so it is read-only. Its servers keep running. Contact your provider to restore it."
	supportEnter    = "Enter the tenant with the switch to use support access"
	wrongAddress    = "This session was started at another address. Sign in here."
	// On a tenant's own domain (stage 8).
	staffOnDomain    = "Platform staff do not sign in at a tenant's own address. Use your provider's main address."
	supportOnDomain  = "Support access is used at your provider's main address, not at a tenant's own address."
	securityOnDomain = "Change your password and second factors at your provider's main address, not at a tenant's own address."
	severalOnDomain  = "You are in several tenants, so signing in at a tenant's own address needs a second factor. Set one up at your provider's main address, then sign in here again."
)

// securityChanges are the requests that change a person's sign-in: their
// password, second factors, passkeys and recovery codes. None is served on
// a tenant's own domain (stage 8): whoever controls the domain's DNS could
// serve a copy of the page that asks for them.
var securityChanges = map[string]bool{
	"POST /api/me/password": true, "POST /api/me/totp/begin": true, "POST /api/me/totp/finish": true, "DELETE /api/me/totp": true,
	"POST /api/me/passkeys/begin": true, "POST /api/me/passkeys/finish": true, "POST /api/me/recovery": true,
}

// securityChange reports such a request.
func securityChange(r *http.Request) bool {
	p := r.URL.EscapedPath()
	return securityChanges[r.Method+" "+p] || r.Method == http.MethodDelete && strings.HasPrefix(p, "/api/me/passkeys/")
}

// manyTenants reports a person who is a member of more than one tenant.
func (st standing) manyTenants() bool {
	n := 0
	for _, a := range st.options {
		if a.Support == nil {
			n++
		}
	}
	return n > 1 || n == 1 && st.staff
}

// Gate decides an authenticated request's tenant (auth.TenantGate). The
// request may name one with the X-WMI-Tenant header; an in-process call
// keeps the tenant its caller carried; a browser session keeps the tenant
// it chose; otherwise the person's home (see home). Whatever is named is
// checked against the person's memberships and support access on every
// request, from the database, so a removal, suspension or archive takes
// effect on the next request of every open session and token.
//
// Outside the platform tenant only the routes in routes.go are served
// (deny by default until each module's queries are scoped, phase TN3),
// writes are refused while the tenant is suspended, and the tenant's
// security policy applies. API keys and other tokens act in the platform
// tenant only.
func (m *Module) Gate(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	token := r.Header.Get("Authorization") != ""
	session := ""
	if !token && m.SessionID != nil {
		session = m.SessionID(ctx)
	}
	st, err := m.load(ctx, u.ID, session, m.domainHost(r))
	if err != nil {
		platform.Error(w, 503, "Could not check your tenant; try again")
		return r, false
	}
	if st.wrongAddress() {
		platform.Error(w, 401, wrongAddress)
		return r, false
	}
	var acc Access
	found := false
	if st.pinned.Valid() {
		// A tenant's verified domain (TN6): the request acts in that tenant
		// or nowhere. Whatever else names a tenant (the header, an in-process
		// caller, a personal API key) must name the same one, and the
		// session's choice and the person's home do not apply.
		//
		// Since stage 8 only the tenant's members act there: platform staff
		// are refused, members or not, and so is support access; a person's
		// sign-in is not changed there; and a member of several tenants needs
		// a second factor.
		if st.staff {
			platform.Error(w, 403, staffOnDomain)
			return r, false
		}
		if securityChange(r) {
			platform.Error(w, 403, securityOnDomain)
			return r, false
		}
		named := []string{st.pinned.String()}
		if h := r.Header.Get(Header); h != "" {
			named = append(named, h)
		}
		if id, ok := tenant.From(ctx); ok && ctx.Value(provisional{}) == nil {
			named = append(named, id.String())
		}
		if key, keyed := tenant.KeyOf(ctx); keyed && key.Tenant.Valid() {
			named = append(named, key.Tenant.String())
		} else if keyed || token {
			// A key made on the platform, or another token: platform only.
			named = append(named, "platform")
		}
		acc, found = st.pick(st.pinned.String())
		for _, n := range named {
			if other, ok := st.pick(n); !ok || other.Tenant != st.pinned {
				found = false
			}
		}
		if found && acc.Support != nil {
			platform.Error(w, 403, supportOnDomain)
			return r, false
		}
		if found && st.manyTenants() {
			secondFactor := m.SecondFactor != nil && m.SecondFactor(st.amr)
			if key, keyed := tenant.KeyOf(ctx); keyed {
				secondFactor = key.SecondFactor
			}
			if !secondFactor && !(m.anyContext(r) && safeMethod(r.Method)) {
				platform.JSON(w, 403, map[string]any{"error": severalOnDomain, "secondFactorRequired": true, "request_id": w.Header().Get(platform.RequestIDHeader)})
				return r, false
			}
		}
		if !found {
			if !m.anyContext(r) {
				platform.Error(w, 403, noAccess)
				return r, false
			}
			// Their own account and the choice (of this tenant only) are
			// served; nothing of the platform's or another tenant's.
			ctx = tenant.WithStaff(ctx, false)
			ctx = context.WithValue(ctx, pinnedKey{}, st.pinned)
			return r.WithContext(context.WithValue(ctx, choosing{}, true)), true
		}
		ctx = context.WithValue(ctx, pinnedKey{}, st.pinned)
	} else if h := r.Header.Get(Header); h != "" {
		if acc, found = st.pick(h); !found {
			platform.Error(w, 403, noAccess)
			return r, false
		}
		// Support access is used only after entering the tenant with the
		// switch, which records the entry where the tenant sees it; the
		// header cannot skip that.
		if acc.Support != nil && st.bound != acc.Tenant {
			platform.Error(w, 403, supportEnter)
			return r, false
		}
	} else if id, ok := tenant.From(ctx); ok && ctx.Value(provisional{}) == nil {
		if acc, found = st.pick(id.String()); !found {
			platform.Error(w, 403, noAccess)
			return r, false
		}
	} else if st.bound.Valid() {
		// A session whose tenant ended (removal, archive, expired support)
		// falls back to the person's home.
		acc, found = st.pick(st.bound.String())
	}
	// A personal API key acts in the tenant it was made in and nowhere else:
	// without the header it is in that tenant; a header naming another is
	// refused like any tenant the person may not enter.
	key, keyed := tenant.KeyOf(ctx)
	if keyed && key.Tenant.Valid() && key.Tenant != tenant.Platform {
		if !found {
			acc, found = st.pick(key.Tenant.String())
		}
		if !found || acc.Tenant != key.Tenant {
			platform.Error(w, 403, noAccess)
			return r, false
		}
	}
	if !found {
		acc, found = st.home()
	}
	own := m.anyContext(r)
	if !found {
		if !own {
			platform.JSON(w, 409, map[string]any{"error": chooseMessage, "chooseTenant": true, "request_id": w.Header().Get(platform.RequestIDHeader)})
			return r, false
		}
		// Only the person's own account and the choice itself are served;
		// nothing of the platform's.
		ctx = tenant.WithStaff(ctx, false)
		return r.WithContext(context.WithValue(ctx, choosing{}, true)), true
	}
	confined := false
	if acc.Tenant != tenant.Platform {
		// Tokens act in the platform tenant, except personal API keys made
		// inside this tenant.
		if token && !(keyed && key.Tenant == acc.Tenant) {
			platform.Error(w, 403, tokensPlatform)
			return r, false
		}
		// Support access sees what a viewer sees, whatever role an older
		// grant names.
		if acc.Support != nil {
			acc.lower(asViewer)
		}
		// A key acts in the tenant with no more than its own role: an
		// owner's viewer key is a viewer there, for the route minimums, the
		// tenancy module's own checks (members, invitations, policy,
		// sections) and the rights the tenant role brings, as well as for
		// the instance role below.
		if token {
			acc.lower(func(role string) string { return keyTenantRole(role, key.Role) })
		}
		if acc.Support == nil && !isRun(ctx) {
			// Reading one's tenants and switching away stay possible from an
			// address the list refuses, so a session chosen for this tenant
			// (platform staff who are also members, people of several
			// tenants) can always leave it; nothing of the tenant is served.
			leaving := matchAny(leaveRoutes, r)
			if !leaving && !acc.policy.allows(platform.ClientIP(r)) {
				platform.Error(w, 403, "Your network address is not allowed by this tenant's security policy")
				return r, false
			}
			if acc.policy.SessionHours > 0 && !st.signedIn.IsZero() && time.Since(st.signedIn) > time.Duration(acc.policy.SessionHours)*time.Hour {
				_, _ = m.DB.Exec(ctx, `DELETE FROM sessions WHERE id::text=$1`, session)
				platform.Error(w, 401, "This tenant's session lifetime has ended. Please sign in.")
				return r, false
			}
			if acc.policy.SSORequired && acc.Role != "owner" && !own && !token && st.via != acc.Tenant {
				platform.JSON(w, 403, map[string]any{"error": "This tenant signs in with its own identity provider. Connect your account to it under Your Account, then sign in with it.", "providerRequired": true, "request_id": w.Header().Get(platform.RequestIDHeader)})
				return r, false
			}
			secondFactor := m.SecondFactor != nil && m.SecondFactor(st.amr)
			if token {
				secondFactor = key.SecondFactor
			}
			if acc.policy.MFARequired && !own && !secondFactor {
				platform.JSON(w, 403, map[string]any{"error": "This tenant requires a second factor. Set one up under Settings, Your Account, then sign in again.", "secondFactorRequired": true, "request_id": w.Header().Get(platform.RequestIDHeader)})
				return r, false
			}
			if token && acc.policy.KeyDays > 0 && !key.Created.IsZero() && time.Since(key.Created) > time.Duration(acc.policy.KeyDays)*24*time.Hour {
				platform.Error(w, 403, "This API key is older than this tenant's security policy allows ("+strconv.Itoa(acc.policy.KeyDays)+" days). Create a new one.")
				return r, false
			}
			if min := acc.policy.PasswordMin; min > 0 && !own && !token && st.local && slices.Contains(st.amr, "pwd") && acc.passwordMeets < min {
				said := "This tenant now has a rule about password length. Sign out and in again so yours can be checked."
				if acc.passwordMeets < 0 {
					said = "This tenant asks for a password of at least " + strconv.Itoa(min) + " characters. Change yours under Your Account, then sign in again."
				}
				platform.JSON(w, 403, map[string]any{"error": said, "passwordRequired": true, "signInAgain": acc.passwordMeets >= 0, "request_id": w.Header().Get(platform.RequestIDHeader)})
				return r, false
			}
		}
		// Only opened modules are served (open.go), and of those only what
		// the platform has not withheld from this tenant (Sections); every
		// other route reads as one that does not exist.
		route, open := openRoute(r)
		if !own && (!open || route.section != "" && slices.Contains(acc.withheld, route.section)) {
			platform.Error(w, 404, "Not found")
			return r, false
		}
		if open && !own {
			role, servers, ok := acc.decide(route.section, route.min)
			if !ok {
				platform.Error(w, 403, "Your role in this tenant does not allow this")
				return r, false
			}
			// The handler sees the role that opened the route, and only the
			// servers it holds for.
			acc.Role = role
			if servers != nil {
				ctx = tenant.WithServers(ctx, servers)
			}
		}
		// Support access only looks: what it could write (an API key, a
		// read mark) would be the support person's own, inside the tenant,
		// and could outlive the grant.
		if open && !own && acc.Support != nil && !safeMethod(r.Method) {
			platform.Error(w, 403, "Support access is read-only")
			return r, false
		}
		if acc.Status == "suspended" && !safeMethod(r.Method) && !own && !matchAny(suspendedWrites, r) {
			platform.JSON(w, 403, map[string]any{"error": suspendedNotice, "suspended": true, "request_id": w.Header().Get(platform.RequestIDHeader)})
			return r, false
		}
		// The tenant's API rate (quota api_requests), counted per Core for
		// the requests the gate lets through, sessions and keys alike. A
		// request the gate refuses (a refused address or second factor, a
		// closed route, a role too low) does not count, so nobody spends the
		// tenant's minute with requests it would refuse anyway; the person's
		// own account, the choice of tenant and the platform's support
		// access (read-only) neither count nor are refused.
		// A customer's requests count towards its reseller's minute too.
		if acc.apiLimit >= 0 && !own && acc.Support == nil && !partOfSearch(ctx) {
			now := time.Now()
			within, wait := true, 0
			if acc.parent != 0 && acc.parentRate >= 0 {
				within, wait = m.rates.take(acc.parent, acc.parentRate, now)
			}
			if within && acc.apiLimit >= 0 {
				within, wait = m.rates.take(acc.Tenant, acc.apiLimit, now)
			}
			if !within {
				w.Header().Set("Retry-After", strconv.Itoa(wait))
				platform.JSON(w, 429, map[string]any{"error": "This tenant has reached its limit of " + strconv.FormatInt(acc.apiLimit, 10) + " API requests a minute. Try again shortly.",
					"quota": platform.QuotaHit{Kind: "api_requests", Limit: acc.apiLimit, Message: "This tenant has reached its limit of " + strconv.FormatInt(acc.apiLimit, 10) + " API requests a minute."}, "request_id": w.Header().Get(platform.RequestIDHeader)})
				return r, false
			}
		}
		if open && !own && route.confined {
			if platform.AppRole() == "" {
				platform.Error(w, 503, "This page is not available yet: the platform's database is not ready for tenants. Contact your provider.")
				return r, false
			}
			confined = true
		}
		// The person acts with the instance role their tenant role maps to,
		// never as an administrator, and a key with no more than its own.
		u.Role = InstanceRole(acc.Role)
		if token && instanceRank(key.Role) < instanceRank(u.Role) {
			u.Role = key.Role
		}
		ctx = platform.WithUser(ctx, u)
		ctx = tenant.WithRole(ctx, acc.Role)
	}
	ctx = tenant.With(ctx, acc.Tenant)
	ctx = tenant.WithStaff(ctx, st.staff)
	if confined {
		ctx = tenant.Confine(ctx)
	} else if acc.Tenant == tenant.Platform && scopedPath(r.URL.Path) {
		ctx = tenant.Scope(ctx)
	}
	ctx = context.WithValue(ctx, accessKey{}, acc)
	return r.WithContext(ctx), true
}

type pinnedKey struct{}

// Pinned is the tenant whose verified domain the request came to, 0 on
// every other host (TN6).
func Pinned(ctx context.Context) tenant.ID {
	id, _ := ctx.Value(pinnedKey{}).(tenant.ID)
	return id
}

type choosing struct{}

// Choosing reports a request by someone who must choose a tenant first.
func Choosing(ctx context.Context) bool { return ctx.Value(choosing{}) == true }

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// SignIn is the check for a password sign-in at a tenant's own address
// (auth.TenantSignIn): the person is an active member of the tenant (or
// has open support access to it) and the tenant is active or suspended.
// It always runs the same query, so an unknown slug or person takes as
// long as a known one.
func (m *Module) SignIn(ctx context.Context, userID, slug string) bool {
	slug = NormalizeSlug(slug)
	if !uuidShape.MatchString(userID) {
		userID = "00000000-0000-0000-0000-000000000000"
	}
	if !slugLike(slug) {
		slug = "-"
	}
	var ok bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenants t WHERE t.slug=$2 AND t.status IN ('active','suspended') AND (
 (t.id<>1 AND EXISTS(SELECT 1 FROM tenant_members x WHERE x.tenant_id=t.id AND x.user_id=$1::uuid AND x.removed_at IS NULL))
 OR (t.id=1 AND (NOT EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=$1::uuid) OR EXISTS(SELECT 1 FROM tenant_members x WHERE x.tenant_id=1 AND x.user_id=$1::uuid AND x.removed_at IS NULL)))))`, userID, slug).Scan(&ok)
	return err == nil && ok
}

// Staff reports whether a person is platform staff (see standing): it is
// the check for sign-ins that never reach the gate, such as File Sharing's
// WebDAV, SFTP and FTP, which serve only the platform's shares until they
// are scoped by tenant. A lookup that fails is false.
func (m *Module) Staff(ctx context.Context, userID string) bool {
	if !uuidShape.MatchString(userID) {
		return false
	}
	var staff bool
	err := m.DB.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM tenant_members WHERE user_id=$1::uuid)
 OR EXISTS(SELECT 1 FROM tenant_members WHERE user_id=$1::uuid AND tenant_id=1 AND removed_at IS NULL)`, userID).Scan(&staff)
	return err == nil && staff
}

// Policy is a tenant's security policy (policy.go).
type Policy struct {
	MFARequired  bool     `json:"mfaRequired"`
	SessionHours int      `json:"sessionHours"`
	IPAllow      []string `json:"ipAllow"`
	// PasswordMin is the shortest password in characters (0 keeps the
	// platform's 12), KeyDays the oldest an API key may be (0 keeps the
	// platform's) and SupportApproval holds back the platform's support
	// access until an Owner or Admin approves it (support.go).
	PasswordMin     int  `json:"passwordMin"`
	KeyDays         int  `json:"keyDays"`
	SupportApproval bool `json:"supportApproval"`
	// SSORequired holds members other than Owners to the tenant's own
	// identity provider; it is set on the Sign-In page (identity.go).
	SSORequired bool `json:"-"`
	Version     int  `json:"version"`
}

// allows reports whether a client address passes the IP allow-list; an
// empty list allows every address.
func (p Policy) allows(address string) bool {
	if len(p.IPAllow) == 0 {
		return true
	}
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	for _, c := range p.IPAllow {
		if prefix, err := netip.ParsePrefix(c); err == nil && prefix.Contains(ip) {
			return true
		}
	}
	return false
}
