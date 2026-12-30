package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A tenant's own sign-in (docs/TENANTS.md, "Sign-In"): one identity provider
// of its own (OpenID Connect or SAML), the roles its groups give, and the
// email domains that lead to it. The protocol is the auth module's
// (tenantsso.go there); this file decides who may come in.
//
// Whoever runs the provider can say that anyone signed in, so an account
// tied to it is worth no more than its place in this tenant:
//
//   - It belongs to this tenant only. That is checked at every sign-in, and
//     addMember refuses to add such an account to another tenant or to the
//     platform.
//   - An existing account is never matched by its name or email address,
//     which its holder may have typed in. A member connects their own, signed
//     in to it, and only while they are in this tenant alone.
//   - Only Owners change the settings: an Admin who could, could sign in as
//     an Owner.
//   - Groups never make someone an Owner, and an Owner's role is never
//     changed by them.

const identityTables = `
-- The next provider's ID is chosen beforehand, so that its addresses can be
-- registered at the provider first; it is never one that was removed.
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS next_provider_id uuid NOT NULL DEFAULT gen_random_uuid();
CREATE TABLE IF NOT EXISTS tenant_identity_providers(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL UNIQUE REFERENCES tenants(id) ON DELETE CASCADE,
 name text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('oidc','saml')),
 issuer text NOT NULL,
 client_id text NOT NULL,
 secret text NOT NULL,
 enabled boolean NOT NULL DEFAULT false,
 groups_claim text NOT NULL DEFAULT '',
 join_role text NOT NULL DEFAULT 'none',
 domains_only boolean NOT NULL DEFAULT true,
 trust_mfa boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 health jsonb NOT NULL DEFAULT '{}',
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS tenant_identities(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 provider_id uuid NOT NULL REFERENCES tenant_identity_providers(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 subject text NOT NULL,
 groups text[] NOT NULL DEFAULT '{}',
 mapped_role text NOT NULL DEFAULT '',
 linked_at timestamptz NOT NULL DEFAULT now(),
 last_login timestamptz,
 UNIQUE(provider_id,subject),
 UNIQUE(provider_id,user_id));
CREATE INDEX IF NOT EXISTS tenant_identities_user ON tenant_identities(user_id);
CREATE TABLE IF NOT EXISTS tenant_group_mappings(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 group_name text NOT NULL,
 role text NOT NULL,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(tenant_id,group_name));
CREATE TABLE IF NOT EXISTS tenant_email_domains(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 domain text NOT NULL,
 token text NOT NULL,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 checked_at timestamptz,
 check_error text NOT NULL DEFAULT '',
 verified_at timestamptz,
 failing_since timestamptz,
 UNIQUE(tenant_id,domain));
CREATE UNIQUE INDEX IF NOT EXISTS tenant_email_domains_verified ON tenant_email_domains(domain) WHERE verified_at IS NOT NULL;
CREATE TABLE IF NOT EXISTS tenant_saml_assertions(
 provider_id uuid NOT NULL REFERENCES tenant_identity_providers(id) ON DELETE CASCADE,
 assertion_id text NOT NULL,
 expires_at timestamptz NOT NULL,
 PRIMARY KEY(provider_id,assertion_id));
ALTER TABLE tenant_policies ADD COLUMN IF NOT EXISTS sso_required boolean NOT NULL DEFAULT false`

// joinRoles are what a person the provider names may join as; "none" leaves
// joining to invitations.
var joinRoles = []string{"viewer", "operator", "none"}

// mappedRoles are the roles a group can give, highest first.
var mappedRoles = []string{"admin", "operator", "billing", "viewer"}

const maxMappings = 100

// errElsewhere refuses to add someone who signs in through another tenant's
// own provider: whoever runs it could then sign in here as them.
var errElsewhere = errors.New("This person signs in through another tenant's own identity provider, so they can be a member of that tenant only")

// tiedElsewhere reports such a person.
func tiedElsewhere(ctx context.Context, tx pgx.Tx, id tenant.ID, userID string) error {
	var tied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_identities WHERE user_id=$1::uuid AND tenant_id<>$2)`, userID, int64(id)).Scan(&tied); err != nil {
		return err
	}
	if tied {
		return errElsewhere
	}
	return nil
}

const providerColumns = `p.id::text,p.tenant_id,p.name,p.kind,p.issuer,p.client_id,p.secret,p.enabled,p.version,p.groups_claim,p.trust_mfa,t.private_sign_in AND COALESCE((SELECT x.private_sign_in FROM tenants x WHERE x.id=t.parent_tenant_id),true),t.egress_hosts,COALESCE((SELECT x.egress_hosts FROM tenants x WHERE x.id=t.parent_tenant_id),'{}')`

func scanProvider(row pgx.Row, more ...any) (tenant.Provider, error) {
	var p tenant.Provider
	var limit []string
	err := row.Scan(append([]any{&p.ID, &p.Tenant, &p.Name, &p.Kind, &p.Issuer, &p.ClientID, &p.Sealed, &p.Enabled, &p.Version, &p.GroupsClaim, &p.TrustMFA, &p.Private, &p.Egress, &limit}, more...)...)
	p.Egress = hostsWithin(p.Egress, limit)
	return p, err
}

// signInOpen says a tenant's own sign-in works: the tenant is not archived
// and the platform has not withheld it.
const signInOpen = `t.id<>1 AND t.status IN ('active','suspended')
 AND NOT EXISTS(SELECT 1 FROM tenant_sections s WHERE s.tenant_id IN (t.id,t.parent_tenant_id) AND s.audience='tenant' AND s.section='tenant/sign-in' AND s.hidden)`

// SignInProvider implements auth.TenantProviders.
func (m *Module) SignInProvider(ctx context.Context, id string) (tenant.Provider, error) {
	if !uuidShape.MatchString(id) {
		return tenant.Provider{}, pgx.ErrNoRows
	}
	return scanProvider(m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT `+providerColumns+` FROM tenant_identity_providers p JOIN tenants t ON t.id=p.tenant_id WHERE p.id=$1::uuid AND `+signInOpen, id))
}

// SignInRoute implements auth.TenantProviders.
func (m *Module) SignInRoute(ctx context.Context, domain string) (tenant.Provider, bool) {
	p, err := scanProvider(m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT `+providerColumns+` FROM tenant_email_domains d JOIN tenant_identity_providers p ON p.tenant_id=d.tenant_id AND p.enabled
 JOIN tenants t ON t.id=p.tenant_id WHERE d.domain=$1 AND d.verified_at IS NOT NULL AND `+signInOpen, domain))
	return p, err == nil
}

// SignInRoutes implements auth.TenantProviders.
func (m *Module) SignInRoutes(ctx context.Context) bool {
	var any bool
	return m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT EXISTS(SELECT 1 FROM tenant_email_domains d JOIN tenant_identity_providers p ON p.tenant_id=d.tenant_id AND p.enabled JOIN tenants t ON t.id=p.tenant_id WHERE d.verified_at IS NOT NULL AND `+signInOpen+`)`).Scan(&any) == nil && any
}

// SignInHealth implements auth.TenantProviders.
func (m *Module) SignInHealth(ctx context.Context, id string, ok bool, reason string) {
	if !uuidShape.MatchString(id) {
		return
	}
	add := map[string]any{"lastSuccess": time.Now().UTC()}
	if !ok {
		add = map[string]any{"lastFailure": time.Now().UTC(), "lastError": truncate(reason, 300)}
	}
	raw, _ := json.Marshal(add)
	_, _ = m.DB.Exec(tenant.AsPlatform(ctx), `UPDATE tenant_identity_providers SET health=health||$2::jsonb WHERE id=$1::uuid`, id, string(raw))
}

// SignInSecret implements auth.TenantProviders.
func (m *Module) SignInSecret(ctx context.Context, id, sealed string) error {
	_, err := m.DB.Exec(tenant.AsPlatform(ctx), `UPDATE tenant_identity_providers SET secret=$2 WHERE id=$1::uuid`, id, sealed)
	return err
}

// SignInAssertion implements auth.TenantProviders.
func (m *Module) SignInAssertion(ctx context.Context, id, assertion string, expires time.Time) (bool, error) {
	ctx = tenant.AsPlatform(ctx)
	tag, err := m.DB.Exec(ctx, `INSERT INTO tenant_saml_assertions(provider_id,assertion_id,expires_at) VALUES($1::uuid,$2,$3) ON CONFLICT DO NOTHING`, id, assertion, expires)
	if err != nil {
		return false, err
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM tenant_saml_assertions WHERE expires_at<now()`)
	return tag.RowsAffected() == 1, nil
}

// groupRole is the highest role a tenant's mappings give for groups, "" for
// none. A group matches by its exact name.
func groupRole(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, id tenant.ID, groups []string) (string, error) {
	if len(groups) == 0 {
		return "", nil
	}
	// A role of the tenant's own ranks right under the one it is based on.
	rows, err := q.Query(ctx, `SELECT g.role FROM tenant_group_mappings g LEFT JOIN tenant_roles o ON o.tenant_id=g.tenant_id AND g.role='`+customPrefix+`'||o.id::text
 WHERE g.tenant_id=$1 AND g.group_name=ANY($2) AND (o.id IS NOT NULL OR g.role=ANY($3)) ORDER BY array_position($3,COALESCE(o.base,g.role)),o.id IS NOT NULL,lower(o.name) LIMIT 1`, int64(id), groups, mappedRoles)
	if err != nil {
		return "", err
	}
	role, err := pgx.CollectOneRow(rows, pgx.RowTo[string])
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// emailVerified reports an address in a domain the tenant proved.
func emailVerified(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id tenant.ID, email string) (bool, error) {
	_, domain, ok := strings.Cut(email, "@")
	if !ok || domain == "" {
		return false, nil
	}
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_email_domains WHERE tenant_id=$1 AND domain=$2 AND verified_at IS NOT NULL)`, int64(id), domain).Scan(&ok)
	return ok, err
}

// onlyHere reports an active member of the tenant who is in no other tenant
// and not platform staff.
const onlyHere = `EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.tenant_id=$1 AND x.removed_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.tenant_id<>$1 AND x.removed_at IS NULL)`

// SignInPerson implements auth.TenantProviders.
func (m *Module) SignInPerson(ctx context.Context, tx pgx.Tx, p tenant.Provider, who tenant.Person) (string, string, error) {
	ctx = tenant.AsPlatform(ctx)
	id := int64(p.Tenant)
	// The settings must be those the sign-in began with, and stay so until
	// it is done.
	var version int
	var join string
	var domainsOnly bool
	err := tx.QueryRow(ctx, `SELECT p.version,p.join_role,p.domains_only FROM tenant_identity_providers p JOIN tenants t ON t.id=p.tenant_id WHERE p.id=$1::uuid AND p.tenant_id=$2 AND p.enabled AND `+signInOpen+` FOR SHARE OF p`, p.ID, id).Scan(&version, &join, &domainsOnly)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && version != p.Version {
		return "", "failed", nil
	}
	if err != nil {
		return "", "", err
	}
	proved, err := emailVerified(ctx, tx, p.Tenant, who.Email)
	if err != nil {
		return "", "", err
	}
	if domainsOnly && !proved {
		return "", "email-domain", nil
	}
	mapped := ""
	if who.GroupsKnown {
		if mapped, err = groupRole(ctx, tx, p.Tenant, who.Groups); err != nil {
			return "", "", err
		}
	}
	joinAs := mapped
	if joinAs == "" && join != "none" {
		joinAs = join
	}

	var userID, before string
	action, outcome := "tenancy.sign-in", "success"
	err = tx.QueryRow(ctx, `SELECT user_id::text,mapped_role FROM tenant_identities WHERE provider_id=$1::uuid AND subject=$2`, p.ID, who.Subject).Scan(&userID, &before)
	switch {
	case err == nil && who.Connect != "" && who.Connect != userID:
		return "", "connect-taken", nil
	case err == nil:
		if !lockUser(ctx, tx, userID) {
			return "", "pending", nil
		}
		var here bool
		if err := tx.QueryRow(ctx, `SELECT `+onlyHere+` FROM users u WHERE u.id=$2::uuid`, id, userID).Scan(&here); err != nil {
			return "", "", err
		}
		if !here {
			// Removed from the tenant, or somehow in another one.
			return "", "not-provisioned", nil
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return "", "", err
	case who.Connect != "":
		// Locked before the check, as adding someone to a tenant locks them.
		if !lockUser(ctx, tx, who.Connect) {
			return "", "pending", nil
		}
		var here, taken bool
		if err := tx.QueryRow(ctx, `SELECT `+onlyHere+`,EXISTS(SELECT 1 FROM tenant_identities i WHERE i.user_id=u.id) FROM users u WHERE u.id=$2::uuid`, id, who.Connect).Scan(&here, &taken); err != nil {
			return "", "", err
		}
		if !here || taken {
			return "", "failed", nil
		}
		fallthrough
	default:
		if who.Connect == "" && who.Invitation == "" && proved {
			// Someone with this address is a member already: a second
			// account would not be theirs. They connect the one they have.
			var member bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u JOIN tenant_members x ON x.user_id=u.id AND x.tenant_id=$1 AND x.removed_at IS NULL WHERE lower(u.email)=$2)`, id, who.Email).Scan(&member); err != nil {
				return "", "", err
			}
			if member {
				return "", "connect-first", nil
			}
		}
		userID, outcome, err = m.newIdentity(ctx, tx, p, who, proved, joinAs, join != "none")
		if err != nil {
			if _, full := platform.QuotaError(err); full {
				return "", "members-full", nil
			}
			return "", "", err
		}
		if userID == "" {
			return "", "not-provisioned", nil
		}
		action = "tenancy.sign-in.join"
	}

	// The groups decide the role as they stand now. Without a complete list
	// it stays; a role the groups gave and no longer give falls back.
	var role string
	if err := tx.QueryRow(ctx, `SELECT role FROM tenant_members WHERE tenant_id=$1 AND user_id=$2::uuid AND removed_at IS NULL FOR UPDATE`, id, userID).Scan(&role); err != nil {
		return "", "", err
	}
	next := role
	switch {
	case role == "owner" || !who.GroupsKnown:
		mapped = before
	case mapped != "":
		next = mapped
	case before != "" && before == role:
		if next = join; join == "none" {
			next = "viewer"
		}
	}
	if next != role {
		if _, err := tx.Exec(ctx, `UPDATE tenant_members SET role=$3,updated_at=now() WHERE tenant_id=$1 AND user_id=$2::uuid`, id, userID, next); err != nil {
			return "", "", err
		}
	}
	groups := who.Groups
	if groups == nil {
		groups = []string{}
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_identities SET last_login=now(),groups=CASE WHEN $4 THEN $3::text[] ELSE groups END,mapped_role=$5 WHERE provider_id=$1::uuid AND user_id=$2::uuid`, p.ID, userID, groups, who.GroupsKnown, mapped); err != nil {
		return "", "", err
	}
	var name string
	if err := tx.QueryRow(ctx, `SELECT username FROM users WHERE id=$1::uuid`, userID).Scan(&name); err != nil {
		return "", "", err
	}
	details := map[string]any{"provider": p.Name, "role": next}
	if next != role {
		details["was"] = role
	}
	err = both(ctx, tx, p.Tenant, platform.AuditEntry{Actor: name, ActorID: userID, Action: action, Resource: userID, Outcome: outcome, Address: who.Address, Details: details})
	return userID, "", err
}

// newIdentity ties a person the tenant has not seen before to an account: a
// member's own (see the rules above), or a new one. An empty ID means that
// nobody may join this way.
func (m *Module) newIdentity(ctx context.Context, tx pgx.Tx, p tenant.Provider, who tenant.Person, proved bool, joinAs string, open bool) (string, string, error) {
	id := int64(p.Tenant)
	link := func(userID string) error {
		_, err := tx.Exec(ctx, `INSERT INTO tenant_identities(id,tenant_id,provider_id,user_id,subject) VALUES($1::uuid,$2,$3::uuid,$4::uuid,$5)`, platform.ID(), id, p.ID, userID, who.Subject)
		return err
	}
	if who.Connect != "" {
		return who.Connect, "connected to the member's account", link(who.Connect)
	}
	invitation := ""
	if who.Invitation != "" {
		err := tx.QueryRow(ctx, `SELECT id::text,role FROM tenant_invitations WHERE digest=$1 AND tenant_id=$2 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at>now() FOR UPDATE`, who.Invitation, id).Scan(&invitation, &joinAs)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", nil
		}
		if err != nil {
			return "", "", err
		}
	} else if !open || joinAs == "" {
		return "", "", nil
	}
	// An address is kept on the account only when the tenant proved its
	// domain: it is where a password reset would go, and no two accounts
	// may have the same.
	email := ""
	if proved {
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN EXISTS(SELECT 1 FROM users WHERE lower(email)=$1) THEN '' ELSE $1 END`, who.Email).Scan(&email); err != nil {
			return "", "", err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,email,display_name) VALUES($1::uuid,$2,'','viewer','active','manual',$3,$4)`, who.NewID, who.Username, email, truncate(who.DisplayName, 200)); err != nil {
		return "", "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) VALUES($1,$2::uuid,$3,'identity provider')`, id, who.NewID, joinAs); err != nil {
		return "", "", err
	}
	if invitation != "" {
		if _, err := tx.Exec(ctx, `UPDATE tenant_invitations SET accepted_at=now(),accepted_by=$2::uuid WHERE id=$1::uuid`, invitation, who.NewID); err != nil {
			return "", "", err
		}
	}
	return who.NewID, "new account", link(who.NewID)
}

// ConnectSignIn starts connecting the signed-in member's account to their
// tenant's own provider. It works while the tenant already asks for it.
func (m *Module) ConnectSignIn(w http.ResponseWriter, r *http.Request) {
	if !m.stepUp(w, r, true) {
		return
	}
	ctx, user := tenant.AsPlatform(r.Context()), platform.CurrentUser(r).ID
	if !uuidShape.MatchString(user) || m.StartProvider == nil {
		platform.Error(w, 404, "Not found")
		return
	}
	var id string
	var connected bool
	err := m.DB.QueryRow(ctx, `SELECT p.id::text,EXISTS(SELECT 1 FROM tenant_identities i WHERE i.user_id=x.user_id) FROM tenant_members x JOIN tenants t ON t.id=x.tenant_id JOIN tenant_identity_providers p ON p.tenant_id=t.id AND p.enabled
 WHERE x.user_id=$1::uuid AND x.removed_at IS NULL AND `+signInOpen+`
 AND NOT EXISTS(SELECT 1 FROM tenant_members y WHERE y.user_id=x.user_id AND y.tenant_id<>x.tenant_id AND y.removed_at IS NULL)`, user).Scan(&id, &connected)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 409, "Only someone who is in one tenant, which has its own identity provider, can connect their account")
	case err != nil:
		platform.Error(w, 503, "Could not check your account; try again")
	case connected:
		platform.Error(w, 409, "Your account is already connected")
	default:
		m.StartProvider(w, r.WithContext(ctx), id, SignInStart{Connect: true})
	}
}

// mySignIn is a member's own standing to their tenant's provider, nil
// without one that is on.
func (m *Module) mySignIn(ctx context.Context, a Access, user string) (*MySignIn, error) {
	var s MySignIn
	var alone bool
	err := m.DB.QueryRow(ctx, `SELECT p.name,EXISTS(SELECT 1 FROM tenant_identities i WHERE i.provider_id=p.id AND i.user_id=$2::uuid),
 NOT EXISTS(SELECT 1 FROM tenant_members y WHERE y.user_id=$2::uuid AND y.tenant_id<>p.tenant_id AND y.removed_at IS NULL)
 FROM tenant_identity_providers p WHERE p.tenant_id=$1 AND p.enabled`, int64(a.Tenant), user).Scan(&s.Name, &s.Connected, &alone)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	s.CanConnect = alone && !s.Connected
	s.Required = a.policy.SSORequired && a.Role != "owner"
	return &s, err
}

// SignInTest is an Owner's last test sign-in.
type SignInTest struct {
	At       time.Time `json:"at"`
	By       string    `json:"by"`
	OK       bool      `json:"ok"`
	Error    string    `json:"error,omitempty"`
	Email    string    `json:"email,omitempty"`
	Groups   []string  `json:"groups"`
	Role     string    `json:"role,omitempty"`
	RoleName string    `json:"roleName,omitempty"`
	Allowed  bool      `json:"allowed"`
	Version  int       `json:"version"`
}

// SignInTested implements auth.TenantProviders.
func (m *Module) SignInTested(ctx context.Context, p tenant.Provider, sessionID, userID string, who tenant.Person, failure string) bool {
	ctx = tenant.AsPlatform(ctx)
	t := SignInTest{At: time.Now().UTC(), OK: failure == "", Error: truncate(failure, 300), Email: who.Email, Groups: []string{}, Version: p.Version}
	// Only an Owner's own session records a test.
	var by string
	if err := m.DB.QueryRow(ctx, `SELECT u.username FROM sessions s JOIN users u ON u.id=s.user_id JOIN tenant_members x ON x.user_id=u.id AND x.tenant_id=$3 AND x.role='owner' AND x.removed_at IS NULL WHERE s.id=$1::uuid AND u.id=$2::uuid`, sessionID, userID, int64(p.Tenant)).Scan(&by); err != nil {
		return false
	}
	t.By = by
	if t.OK {
		if len(who.Groups) > 50 {
			who.Groups = who.Groups[:50]
		}
		t.Groups = append(t.Groups, who.Groups...)
		proved, _ := emailVerified(ctx, m.DB, p.Tenant, who.Email)
		var join string
		var domainsOnly bool
		if err := m.DB.QueryRow(ctx, `SELECT join_role,domains_only FROM tenant_identity_providers WHERE id=$1::uuid`, p.ID).Scan(&join, &domainsOnly); err != nil {
			return false
		}
		t.Role, _ = groupRole(ctx, m.DB, p.Tenant, who.Groups)
		if t.Role == "" && join != "none" {
			t.Role = join
		}
		if own, custom := strings.CutPrefix(t.Role, customPrefix); custom {
			_ = m.DB.QueryRow(ctx, `SELECT name FROM tenant_roles WHERE tenant_id=$1 AND id=$2::uuid`, int64(p.Tenant), own).Scan(&t.RoleName)
		}
		t.Allowed = !domainsOnly || proved
	}
	raw, _ := json.Marshal(map[string]any{"test": t})
	tag, err := m.DB.Exec(ctx, `UPDATE tenant_identity_providers SET health=health||$2::jsonb WHERE id=$1::uuid AND version=$3`, p.ID, string(raw), p.Version)
	if err != nil || tag.RowsAffected() != 1 {
		return false
	}
	_ = entry(ctx, m.DB, p.Tenant, platform.AuditEntry{Actor: by, ActorID: userID, Action: "tenancy.sign-in.test", Resource: p.ID, Outcome: map[bool]string{true: "success", false: "failed"}[t.OK]})
	return t.OK
}

// SignInStart is why a sign-in through a tenant's provider begins: an
// Owner's test, accepting the invitation with this digest, or a member
// connecting their account.
type SignInStart struct {
	Test       bool
	Invitation string
	Connect    bool
}

// SignInMapping is a provider group and the role it gives.
type SignInMapping struct {
	ID       string `json:"id"`
	Group    string `json:"group"`
	Role     string `json:"role"`
	RoleName string `json:"roleName,omitempty"`
	Members  int    `json:"members"`
}

// SignInSettings is the tenant's Sign-In page.
type SignInSettings struct {
	// Address is the tenant's own sign-in address.
	Address string `json:"address"`
	// Available is false until the platform's public address is set.
	Available bool            `json:"available"`
	Provider  *SignInProvider `json:"provider"`
	// Next are the addresses to register at a provider before it is added.
	Next     *NextProvider   `json:"next,omitempty"`
	Mappings []SignInMapping `json:"mappings"`
	Domains  []EmailDomain   `json:"domains"`
	// Required holds members other than Owners to the tenant's provider;
	// Others is how many it would keep out (they are in other tenants too).
	Required bool `json:"required"`
	Others   int  `json:"others"`
	CanEdit  bool `json:"canEdit"`
}

// NextProvider is where the tenant's next provider sends people back to.
type NextProvider struct {
	RedirectURL string `json:"redirectUrl"`
	ACSURL      string `json:"acsUrl"`
	MetadataURL string `json:"metadataUrl"`
}

// SignInProvider is the tenant's provider without its secrets.
type SignInProvider struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Issuer      string `json:"issuer"`
	ClientID    string `json:"clientId"`
	Enabled     bool   `json:"enabled"`
	Version     int    `json:"version"`
	GroupsClaim string `json:"groupsClaim"`
	JoinRole    string `json:"joinRole"`
	DomainsOnly bool   `json:"domainsOnly"`
	TrustMFA    bool   `json:"trustMfa"`
	RedirectURL string `json:"redirectUrl"`
	MetadataURL string `json:"metadataUrl,omitempty"`
	People      int    `json:"people"`
	Health      struct {
		LastSuccess *time.Time  `json:"lastSuccess,omitempty"`
		LastFailure *time.Time  `json:"lastFailure,omitempty"`
		LastError   string      `json:"lastError,omitempty"`
		Test        *SignInTest `json:"test,omitempty"`
	} `json:"health"`
}

func (m *Module) signInSettings(ctx context.Context, a Access) (SignInSettings, error) {
	out := SignInSettings{Mappings: []SignInMapping{}, Domains: []EmailDomain{}, CanEdit: a.Role == "owner" && a.Support == nil}
	if m.PublicAddress != nil {
		if at := m.PublicAddress(ctx); at != "" {
			out.Address, out.Available = at+"/t/"+a.Slug, true
		}
	}
	var v SignInProvider
	var health []byte
	p, err := scanProvider(m.DB.QueryRow(ctx, `SELECT `+providerColumns+`,p.join_role,p.domains_only,p.health,(SELECT count(*) FROM tenant_identities i JOIN tenant_members x ON x.user_id=i.user_id AND x.tenant_id=i.tenant_id AND x.removed_at IS NULL WHERE i.provider_id=p.id)
 FROM tenant_identity_providers p JOIN tenants t ON t.id=p.tenant_id WHERE p.tenant_id=$1`, int64(a.Tenant)), &v.JoinRole, &v.DomainsOnly, &health, &v.People)
	switch {
	case err == nil:
		_ = json.Unmarshal(health, &v.Health)
		v.ID, v.Name, v.Kind, v.Issuer, v.ClientID, v.Enabled, v.Version, v.GroupsClaim, v.TrustMFA = p.ID, p.Name, p.Kind, p.Issuer, p.ClientID, p.Enabled, p.Version, p.GroupsClaim, p.TrustMFA
		if m.ProviderAddresses != nil {
			v.RedirectURL, v.MetadataURL = m.ProviderAddresses(ctx, p)
		}
		out.Provider = &v
	case !errors.Is(err, pgx.ErrNoRows):
		return out, err
	case out.Available && m.ProviderAddresses != nil:
		next := tenant.Provider{Tenant: a.Tenant, Kind: "oidc"}
		if err := m.DB.QueryRow(ctx, `SELECT next_provider_id::text FROM tenants WHERE id=$1`, int64(a.Tenant)).Scan(&next.ID); err != nil {
			return out, err
		}
		out.Next = &NextProvider{}
		out.Next.RedirectURL, _ = m.ProviderAddresses(ctx, next)
		next.Kind = "saml"
		out.Next.ACSURL, out.Next.MetadataURL = m.ProviderAddresses(ctx, next)
	}
	rows, err := m.DB.Query(ctx, `SELECT g.id::text,g.group_name,g.role,`+roleNameSQL("g")+`,(SELECT count(*) FROM tenant_identities i JOIN tenant_members x ON x.user_id=i.user_id AND x.tenant_id=i.tenant_id AND x.removed_at IS NULL WHERE i.tenant_id=g.tenant_id AND g.group_name=ANY(i.groups))
 FROM tenant_group_mappings g WHERE g.tenant_id=$1 ORDER BY lower(g.group_name)`, int64(a.Tenant))
	if err != nil {
		return out, err
	}
	if out.Mappings, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SignInMapping]); err != nil {
		return out, err
	}
	if out.Domains, err = m.emailDomains(ctx, a.Tenant); err != nil {
		return out, err
	}
	err = m.DB.QueryRow(ctx, `SELECT COALESCE((SELECT sso_required FROM tenant_policies WHERE tenant_id=$1),false),
 (SELECT count(*) FROM tenant_members x WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.role<>'owner' AND EXISTS(SELECT 1 FROM tenant_members y WHERE y.user_id=x.user_id AND y.tenant_id<>$1 AND y.removed_at IS NULL))`, int64(a.Tenant)).Scan(&out.Required, &out.Others)
	return out, err
}

// GetSignIn is the Sign-In page: the tenant's Owners and Admins.
func (m *Module) GetSignIn(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	out, err := m.signInSettings(r.Context(), a)
	if err != nil {
		platform.Error(w, 500, "Could not load the sign-in settings")
		return
	}
	platform.JSON(w, 200, out)
}

// signInWriter is a change of the sign-in settings: an Owner, with a recent
// sign-in, in a tenant that is not suspended.
func (m *Module) signInWriter(w http.ResponseWriter, r *http.Request) (Access, bool) {
	a, ok := inTenant(w, r)
	if !ok {
		return a, false
	}
	if a.Role != "owner" || a.Support != nil {
		platform.Error(w, 403, "Only a Tenant Owner can change how people sign in")
		return a, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	return a, m.stepUp(w, r, true)
}

// signInChange runs one change with its entry in both trails and answers
// with the page.
func (m *Module) signInChange(w http.ResponseWriter, r *http.Request, a Access, action, resource string, details any, change func(tx pgx.Tx) error) {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if err := change(tx); err != nil {
		var refused refusal
		if errors.As(err, &refused) {
			platform.Error(w, refused.status, refused.text)
			return
		}
		platform.Error(w, 500, "Could not save the sign-in settings")
		return
	}
	if err := both(ctx, tx, a.Tenant, platform.Entry(r, action, resource, "success", details)); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the sign-in settings")
		return
	}
	m.GetSignIn(w, r)
}

// refusal is an answer a change gives instead of saving.
type refusal struct {
	status int
	text   string
}

func (r refusal) Error() string { return r.text }

// SignInInput saves the tenant's provider. An empty secret, certificate or
// metadata keeps the stored one.
type SignInInput struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	CA           string `json:"ca"`
	Metadata     string `json:"metadata"`
	Enabled      bool   `json:"enabled"`
	GroupsClaim  string `json:"groupsClaim"`
	JoinRole     string `json:"joinRole"`
	DomainsOnly  bool   `json:"domainsOnly"`
	TrustMFA     bool   `json:"trustMfa"`
	Version      int    `json:"version"`
}

// PutSignInProvider saves the tenant's provider.
func (m *Module) PutSignInProvider(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	var in SignInInput
	if !platform.Decode(w, r, &in) {
		return
	}
	name, clean := cleanText(in.Name, 60)
	claim, cleanClaim := cleanText(in.GroupsClaim, 200)
	switch {
	case m.PrepareProvider == nil:
		platform.Error(w, 503, "Sign-in is unavailable")
		return
	case !clean || name == "":
		platform.Error(w, 400, "Give the button a text of 1 to 60 characters")
		return
	case !cleanClaim || strings.ContainsAny(claim, " \t"):
		platform.Error(w, 400, "Use the groups claim's exact name, without spaces")
		return
	case !slices.Contains(joinRoles, in.JoinRole):
		platform.Error(w, 400, "Let new people join as viewer or operator, or none for invitations only")
		return
	}
	// Discovery reaches out to an address the tenant chose.
	if m.Limited != nil && m.Limited("tenant-sign-in:"+a.Tenant.String()) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	ctx := r.Context()
	p, err := scanProvider(m.DB.QueryRow(ctx, `SELECT `+providerColumns+` FROM tenant_identity_providers p JOIN tenants t ON t.id=p.tenant_id WHERE p.tenant_id=$1`, int64(a.Tenant)))
	fresh := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !fresh {
		platform.Error(w, 500, "Could not load the sign-in settings")
		return
	}
	if fresh {
		p = tenant.Provider{Tenant: a.Tenant}
		l, err := reach(ctx, m.DB, a.Tenant)
		if err == nil {
			p.Private, p.Egress = l.PrivateSignIn, l.EgressHosts
			err = m.DB.QueryRow(ctx, `SELECT next_provider_id::text FROM tenants WHERE id=$1`, int64(a.Tenant)).Scan(&p.ID)
		}
		if err != nil {
			platform.Error(w, 500, "Could not load the sign-in settings")
			return
		}
	}
	if in.Version != p.Version {
		platform.Error(w, 409, "The sign-in settings changed since you opened them; reload and try again")
		return
	}
	was := p
	if p, err = m.PrepareProvider(ctx, p, in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The people it signed in are known by what this provider calls them;
	// another one could give the same names to other people.
	if !fresh && (was.Kind != p.Kind || was.Issuer != p.Issuer || was.ClientID != p.ClientID) {
		platform.Error(w, 409, "Remove the provider and add it again to change its kind, issuer or client ID")
		return
	}
	details := map[string]any{"name": name, "kind": p.Kind, "issuer": p.Issuer, "clientId": p.ClientID, "enabled": in.Enabled, "groupsClaim": claim, "joinRole": in.JoinRole, "domainsOnly": in.DomainsOnly, "trustMfa": in.TrustMFA}
	by := platform.CurrentUser(r).Username
	// A test still counts when only the button or the switch changed.
	sameTest := in.ClientSecret == "" && in.CA == "" && in.Metadata == ""
	m.signInChange(w, r, a, "tenancy.sign-in.provider", p.ID, details, func(tx pgx.Tx) error {
		if !in.Enabled {
			if err := stillReachable(ctx, tx, a.Tenant); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO tenant_identity_providers(id,tenant_id,name,kind,issuer,client_id,secret,enabled,groups_claim,join_role,domains_only,trust_mfa,updated_by) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
 ON CONFLICT(tenant_id) DO UPDATE SET name=$3,secret=$7,enabled=$8,groups_claim=$9,join_role=$10,domains_only=$11,trust_mfa=$12,updated_by=$13,updated_at=now(),version=tenant_identity_providers.version+1,
  health=CASE WHEN $15 AND tenant_identity_providers.groups_claim=$9 AND tenant_identity_providers.join_role=$10 AND tenant_identity_providers.domains_only=$11 AND (tenant_identity_providers.health->'test'->>'version')::integer=tenant_identity_providers.version
   THEN jsonb_set(tenant_identity_providers.health,'{test,version}',to_jsonb(tenant_identity_providers.version+1)) ELSE tenant_identity_providers.health END
  WHERE tenant_identity_providers.version=$14`,
			p.ID, int64(a.Tenant), name, p.Kind, p.Issuer, p.ClientID, p.Sealed, in.Enabled, claim, in.JoinRole, in.DomainsOnly, in.TrustMFA, by, in.Version, sameTest)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return refusal{409, "The sign-in settings changed since you opened them; reload and try again"}
		}
		if !in.Enabled {
			_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE provider_id=$1::uuid`, p.ID)
		}
		return err
	})
}

// stillReachable refuses to take the provider away while members must use it.
func stillReachable(ctx context.Context, tx pgx.Tx, id tenant.ID) error {
	var required bool
	err := tx.QueryRow(ctx, `SELECT sso_required FROM tenant_policies WHERE tenant_id=$1 FOR UPDATE`, int64(id)).Scan(&required)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err == nil && required {
		return refusal{409, "Members must sign in with this provider; turn platform sign-in on first"}
	}
	return err
}

// DeleteSignInProvider removes the provider: its sessions end, and the
// people it signed in stay members, without a way to sign in until they have
// a password or the tenant has a provider again.
func (m *Module) DeleteSignInProvider(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	m.signInChange(w, r, a, "tenancy.sign-in.remove", a.Slug, nil, func(tx pgx.Tx) error {
		if err := stillReachable(ctx, tx, a.Tenant); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE provider_id IN (SELECT id FROM tenant_identity_providers WHERE tenant_id=$1)`, int64(a.Tenant)); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM tenant_identity_providers WHERE tenant_id=$1`, int64(a.Tenant))
		if err == nil && tag.RowsAffected() == 0 {
			return refusal{404, "There is no identity provider"}
		}
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE tenants SET next_provider_id=gen_random_uuid() WHERE id=$1`, int64(a.Tenant))
		}
		return err
	})
}

// PutSignInRequired holds members other than Owners to the tenant's
// provider, or lets them use the platform's sign-in again.
func (m *Module) PutSignInRequired(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	var in struct {
		Required bool `json:"required"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	m.signInChange(w, r, a, "tenancy.sign-in.required", a.Slug, in, func(tx pgx.Tx) error {
		if in.Required {
			// A provider nobody has signed in through yet could lock
			// everyone but the Owners out.
			var works bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_identity_providers WHERE tenant_id=$1 AND enabled AND (health ? 'lastSuccess' OR (health->'test'->>'ok')::boolean AND (health->'test'->>'version')::integer=version))`, int64(a.Tenant)).Scan(&works); err != nil {
				return err
			}
			if !works {
				return refusal{409, "Turn your identity provider on and test it first"}
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO tenant_policies(tenant_id,mfa_required,session_hours,ip_allow,updated_by,sso_required) VALUES($1,false,0,'{}',$2,$3)
 ON CONFLICT(tenant_id) DO UPDATE SET sso_required=$3,updated_by=$2,updated_at=now(),version=tenant_policies.version+1`, int64(a.Tenant), platform.CurrentUser(r).Username, in.Required)
		return err
	})
}

// TestSignIn begins an Owner's test sign-in.
func (m *Module) TestSignIn(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	var id string
	if err := m.DB.QueryRow(r.Context(), `SELECT id::text FROM tenant_identity_providers WHERE tenant_id=$1`, int64(a.Tenant)).Scan(&id); err != nil || m.StartProvider == nil {
		platform.Error(w, 404, "There is no identity provider")
		return
	}
	m.StartProvider(w, r.WithContext(tenant.AsPlatform(r.Context())), id, SignInStart{Test: true})
}

// PutSignInMapping adds a provider group's role, or changes it.
func (m *Module) PutSignInMapping(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	var in struct {
		Group string `json:"group"`
		Role  string `json:"role"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	group, clean := cleanText(in.Group, 256)
	if !clean || group == "" {
		platform.Error(w, 400, "Give the group's exact name")
		return
	}
	if in.Role == "owner" {
		platform.Error(w, 400, "A group can give the role admin, operator, billing or viewer, or one of the tenant's own")
		return
	}
	ctx := r.Context()
	m.signInChange(w, r, a, "tenancy.sign-in.mapping", group, map[string]any{"group": group, "role": in.Role}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=$1 FOR UPDATE`, int64(a.Tenant)); err != nil {
			return err
		}
		if ok, err := knownRole(ctx, tx, a.Tenant, in.Role); err != nil || !ok {
			if err == nil {
				err = refusal{400, unknownRole}
			}
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_group_mappings WHERE tenant_id=$1 AND group_name<>$2`, int64(a.Tenant), group).Scan(&n); err != nil {
			return err
		}
		if n >= maxMappings {
			return refusal{409, "A tenant has at most 100 group mappings"}
		}
		_, err := tx.Exec(ctx, `INSERT INTO tenant_group_mappings(id,tenant_id,group_name,role,created_by) VALUES($1::uuid,$2,$3,$4,$5) ON CONFLICT(tenant_id,group_name) DO UPDATE SET role=$4`, platform.ID(), int64(a.Tenant), group, in.Role, platform.CurrentUser(r).Username)
		return err
	})
}

// DeleteSignInMapping removes a mapping. People keep the role until their
// next sign-in.
func (m *Module) DeleteSignInMapping(w http.ResponseWriter, r *http.Request) {
	a, ok := m.signInWriter(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !uuidShape.MatchString(id) {
		platform.Error(w, 404, "Mapping not found")
		return
	}
	m.signInChange(w, r, a, "tenancy.sign-in.mapping.remove", id, nil, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM tenant_group_mappings WHERE id=$1::uuid AND tenant_id=$2`, id, int64(a.Tenant))
		if err == nil && tag.RowsAffected() == 0 {
			return refusal{404, "Mapping not found"}
		}
		return err
	})
}

// SignInWays is what a tenant's sign-in page offers beside a password.
type SignInWays struct {
	Provider *SignInWay `json:"provider"`
	// Address is where the provider's button works, when this page is on the
	// tenant's own domain: sign-in through a provider comes back to the
	// platform's address.
	Address string `json:"address,omitempty"`
}

type SignInWay struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PublicSignIn answers GET /api/tenancy/sign-in?tenant=<slug> without
// sign-in. A tenant without a provider and one that does not exist read the
// same.
func (m *Module) PublicSignIn(w http.ResponseWriter, r *http.Request) {
	if !m.limitPublic(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := tenant.AsPlatform(r.Context())
	out := SignInWays{}
	slug := NormalizeSlug(r.URL.Query().Get("tenant"))
	h, own := m.HostTenant(r)
	if own {
		slug = h.Slug
	}
	var way SignInWay
	if slugLike(slug) && m.DB.QueryRow(ctx, `SELECT p.id::text,p.name FROM tenant_identity_providers p JOIN tenants t ON t.id=p.tenant_id WHERE t.slug=$1 AND p.enabled AND `+signInOpen, slug).Scan(&way.ID, &way.Name) == nil {
		out.Provider = &way
		if own && m.PublicAddress != nil {
			out.Address = m.PublicAddress(ctx) + "/t/" + slug
		}
	}
	platform.JSON(w, 200, out)
}

// AcceptWithProvider starts accepting an invitation by signing in through
// the tenant's own provider.
func (m *Module) AcceptWithProvider(w http.ResponseWriter, r *http.Request) {
	if !m.limitPublic(w, r) {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := tenant.AsPlatform(r.Context())
	o, err := openInvitation(ctx, m.DB, in.Token, false)
	if err != nil || !m.hostAllows(r, o.tenant) {
		platform.Error(w, 404, closedInvitation)
		return
	}
	var id string
	if err := m.DB.QueryRow(ctx, `SELECT p.id::text FROM tenant_identity_providers p JOIN tenants t ON t.id=p.tenant_id WHERE t.id=$1 AND p.enabled AND `+signInOpen, int64(o.tenant)).Scan(&id); err != nil || m.StartProvider == nil {
		platform.Error(w, 404, "This tenant has no identity provider of its own")
		return
	}
	m.StartProvider(w, r.WithContext(ctx), id, SignInStart{Invitation: digest(in.Token)})
}
