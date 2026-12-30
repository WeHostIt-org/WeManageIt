package auth

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
	"wemanageit/internal/platform"
)

// Provider policy: how a provider is offered at sign-in (order, icon,
// default, email-domain routing), who it may admit (tenants, provisioning,
// approval), whom it must be used by (SSO enforcement), and how far its
// mappings may grant (ceiling, no-access default, entitlement freshness).
// Health records sign-in outcomes and the last test. Domain routing is a
// convenience: it only suggests a provider and is never identity evidence.
const policySchema = `
ALTER TABLE auth_providers ADD COLUMN IF NOT EXISTS policy jsonb NOT NULL DEFAULT '{}';
ALTER TABLE auth_providers ADD COLUMN IF NOT EXISTS health jsonb NOT NULL DEFAULT '{}';
ALTER TABLE users ADD COLUMN IF NOT EXISTS emergency boolean NOT NULL DEFAULT false;
ALTER TABLE auth_identities ADD COLUMN IF NOT EXISTS claims text NOT NULL DEFAULT '';
ALTER TABLE auth_identities ADD COLUMN IF NOT EXISTS groups_state text NOT NULL DEFAULT 'unknown';
CREATE TABLE IF NOT EXISTS auth_invitations(id uuid PRIMARY KEY,digest text UNIQUE NOT NULL,email text NOT NULL DEFAULT '',note text NOT NULL DEFAULT '',
 provider_id uuid REFERENCES auth_providers(id) ON DELETE CASCADE,role text NOT NULL DEFAULT 'viewer' CHECK(role IN ('operator','viewer')),
 created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,
 accepted_at timestamptz,accepted_by uuid,revoked_at timestamptz);
ALTER TABLE auth_invitations ADD COLUMN IF NOT EXISTS workspaces jsonb NOT NULL DEFAULT '[]';
ALTER TABLE auth_invitations ADD COLUMN IF NOT EXISTS account_days integer NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS expires_at timestamptz;
CREATE TABLE IF NOT EXISTS auth_migrations(id uuid PRIMARY KEY,source_id uuid NOT NULL REFERENCES auth_providers(id) ON DELETE CASCADE,
 target_id uuid NOT NULL REFERENCES auth_providers(id) ON DELETE CASCADE,items jsonb NOT NULL,created_by text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),rolled_back_at timestamptz,rolled_back_by text NOT NULL DEFAULT '');
`

// ProviderPolicy is a provider's sign-in, admission and mapping policy.
type ProviderPolicy struct {
	// Icon is one of a fixed set, shown on the sign-in button.
	Icon string `json:"icon"`
	// Order sorts sign-in buttons; lower first.
	Order int `json:"order"`
	// Default marks the provider offered first. At most one is.
	Default bool `json:"default"`
	// Domains are email domains whose users are pointed at this provider.
	Domains []string `json:"domains"`
	// TenantClaim and Tenants restrict sign-in to listed tenants or
	// organizations, such as Entra ID's tid or Google's hd.
	TenantClaim string   `json:"tenantClaim"`
	Tenants     []string `json:"tenants"`
	// Provisioning is how unknown subjects get an account: "" follows the
	// global registration setting, "off" never, "invite" with an
	// invitation, "jit" on first sign-in.
	Provisioning string `json:"provisioning"`
	// Approval is "" (global setting), "required" or "none".
	Approval string `json:"approval"`
	// EnforceRoles and EnforceWorkspaces name people who must sign in
	// with this provider: holders of these roles or members of these
	// automation workspaces. Emergency accounts are exempt.
	EnforceRoles      []string `json:"enforceRoles"`
	EnforceWorkspaces []string `json:"enforceWorkspaces"`
	// MaxRole caps what this provider's mappings can grant; "" allows
	// administrator for rules that confirm it.
	MaxRole string `json:"maxRole"`
	// RequireMapping refuses sign-in when no allow rule matches.
	RequireMapping bool `json:"requireMapping"`
	// EntitlementHours bounds how old group evidence may be before
	// provider-granted access is withdrawn; 0 means 168 (a week).
	EntitlementHours int `json:"entitlementHours"`
	// SecretExpires is when the client secret or bind password expires,
	// as YYYY-MM-DD, when the provider says so; it drives a warning.
	SecretExpires string `json:"secretExpires"`
	// TrustMFA accepts the provider's acr/amr claims as evidence of its
	// own second factor: MFAValues count as MFA, PhishingResistantValues
	// as phishing-resistant, only when auth_time is within
	// MaxAuthAgeMinutes (0: not checked). Untrusted or missing claims
	// never satisfy a factor policy.
	TrustMFA                bool     `json:"trustMfa"`
	MFAValues               []string `json:"mfaValues"`
	PhishingResistantValues []string `json:"phishingResistantValues"`
	MaxAuthAgeMinutes       int      `json:"maxAuthAgeMinutes"`
	// ReauthHours caps sessions from this provider, for providers that
	// cannot send logout signals (0: the session policy alone).
	ReauthHours int `json:"reauthHours"`
	// Guests makes new sign-ins through this provider guest accounts that
	// use only the apps admitting this provider's guests.
	Guests bool `json:"guests"`
	// ShareUsers makes new sign-ins through this provider Share Users
	// (File Sharing): they reach only the shares granted to them.
	ShareUsers bool `json:"shareUsers"`
	// Customers makes new sign-ins through this provider customers of the
	// Work service desk portal: they reach only their own requests.
	Customers bool `json:"customers"`
	// UsernameClaim names new accounts (OIDC, Google and SAML); empty tries
	// preferred_username, email, name and nickname. GitHub uses the login.
	UsernameClaim string `json:"usernameClaim"`
	// EmailClaim fills new accounts' email; empty reads email. Addresses
	// the provider marks unverified (email_verified false) are not used.
	EmailClaim string `json:"emailClaim"`
	// SyncProfile updates the display name and email from the claims at
	// each sign-in. Accounts a directory or SCIM connector manages are not.
	SyncProfile bool `json:"syncProfile"`
}

// ProviderHealth is what sign-ins and tests have shown.
type ProviderHealth struct {
	LastSuccess *time.Time    `json:"lastSuccess"`
	LastFailure *time.Time    `json:"lastFailure"`
	LastError   string        `json:"lastError"`
	Test        *ProviderTest `json:"test"`
}

// ProviderTest is a test sign-in's outcome, with claims redacted. It never
// creates an account or a session.
type ProviderTest struct {
	At             time.Time   `json:"at"`
	By             string      `json:"by"`
	Version        int         `json:"version"`
	Staged         bool        `json:"staged"`
	OK             bool        `json:"ok"`
	Error          string      `json:"error"`
	Subject        string      `json:"subject"`
	Claims         []ClaimInfo `json:"claims"`
	Groups         []string    `json:"groups"`
	GroupsComplete bool        `json:"groupsComplete"`
	Tenant         string      `json:"tenant"`
	TenantAllowed  bool        `json:"tenantAllowed"`
	Mapping        *Evaluation `json:"mapping"`
	// Account is what a new account would be named and given from these
	// claims; UsernameTaken says another account holds the name, so a
	// suffix would be added. Nothing is created.
	Account       *Profile `json:"account"`
	UsernameTaken bool     `json:"usernameTaken"`
}

// ClaimInfo is one claim with its type and a redacted value.
type ClaimInfo struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

var (
	icons      = []string{"key", "building", "cloud", "shield", "users", "globe", "github", "google"}
	domainName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	claimPath  = regexp.MustCompile(`^[A-Za-z0-9_:/-]{1,64}(\.[A-Za-z0-9_:/-]{1,64}){0,4}$`)
)

func (p *ProviderPolicy) normalize(kind string) error {
	p.Icon = strings.TrimSpace(p.Icon)
	if p.Icon != "" && !slices.Contains(icons, p.Icon) {
		return errors.New("Choose an icon from the list")
	}
	if p.Order < 0 || p.Order > 999 {
		return errors.New("Use a sign-in order of 0–999")
	}
	domains := []string{}
	for _, d := range p.Domains {
		d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
		if d == "" {
			continue
		}
		if !domainName.MatchString(d) || len(d) > 253 {
			return fmt.Errorf("%q is not an email domain", d)
		}
		if !slices.Contains(domains, d) {
			domains = append(domains, d)
		}
	}
	if len(domains) > 50 {
		return errors.New("Route at most 50 domains to one provider")
	}
	p.Domains = domains
	sso := kind == "oidc" || kind == "google" || kind == "saml"
	if p.Guests && (kind == "ldap" || kind == "ad") {
		return errors.New("Guests sign in through OIDC, Google, GitHub or SAML providers")
	}
	if p.Guests && p.ShareUsers {
		return errors.New("New sign-ins become guests or Share Users, not both")
	}
	if p.Customers && (p.Guests || p.ShareUsers) {
		return errors.New("New sign-ins become customers, guests or Share Users: choose one")
	}
	if p.Customers && !sso {
		return errors.New("Customers sign in through OIDC, Google, GitHub or SAML providers")
	}
	p.TenantClaim = strings.TrimSpace(p.TenantClaim)
	tenants := []string{}
	for _, t := range p.Tenants {
		if t = strings.TrimSpace(t); t != "" && len(t) <= 256 && !slices.Contains(tenants, t) {
			tenants = append(tenants, t)
		}
	}
	p.Tenants = tenants
	switch {
	case p.TenantClaim != "" && !sso:
		return errors.New("Tenant restrictions need an OIDC or Google provider")
	case p.TenantClaim != "" && !claimPath.MatchString(p.TenantClaim):
		return errors.New("Use the tenant claim's exact name, such as tid or hd")
	case p.TenantClaim != "" && len(p.Tenants) == 0:
		return errors.New("List the allowed tenants, or clear the tenant claim")
	case p.TenantClaim == "" && len(p.Tenants) > 0:
		return errors.New("Name the claim that carries the tenant")
	case len(p.Tenants) > 50:
		return errors.New("Allow at most 50 tenants")
	}
	p.UsernameClaim, p.EmailClaim = strings.TrimSpace(p.UsernameClaim), strings.TrimSpace(p.EmailClaim)
	switch {
	case (p.UsernameClaim != "" || p.EmailClaim != "" || p.SyncProfile) && !sso:
		return errors.New("Username and email claims apply to OIDC, Google and SAML providers; GitHub uses the login and directories their username attribute")
	case p.UsernameClaim != "" && !claimPath.MatchString(p.UsernameClaim):
		return errors.New("Use the username claim's exact name, such as preferred_username")
	case p.EmailClaim != "" && !claimPath.MatchString(p.EmailClaim):
		return errors.New("Use the email claim's exact name, such as email")
	}
	if !slices.Contains([]string{"", "off", "invite", "jit"}, p.Provisioning) {
		return errors.New("Provisioning is off, invite or jit")
	}
	if p.Provisioning != "" && !sso && kind != "github" {
		return errors.New("Directory providers provision through their own setting")
	}
	if !slices.Contains([]string{"", "required", "none"}, p.Approval) {
		return errors.New("Approval is required or none")
	}
	roles := []string{}
	for _, r := range p.EnforceRoles {
		if roleRank(r) == 0 {
			return errors.New("Enforce sign-in for viewer, operator or admin")
		}
		if !slices.Contains(roles, r) {
			roles = append(roles, r)
		}
	}
	p.EnforceRoles = roles
	workspaces := []string{}
	for _, w := range p.EnforceWorkspaces {
		if !uuidText.MatchString(w) {
			return errors.New("Choose workspaces by ID")
		}
		if !slices.Contains(workspaces, w) {
			workspaces = append(workspaces, w)
		}
	}
	p.EnforceWorkspaces = workspaces
	if p.MaxRole != "" && roleRank(p.MaxRole) == 0 {
		return errors.New("The ceiling is viewer, operator or admin")
	}
	if p.EntitlementHours < 0 || p.EntitlementHours > 2160 {
		return errors.New("Keep group evidence fresh for 1–2160 hours (90 days)")
	}
	clean := func(list []string) []string {
		out := []string{}
		for _, v := range list {
			if v = strings.TrimSpace(v); v != "" && len(v) <= 200 && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	p.MFAValues, p.PhishingResistantValues = clean(p.MFAValues), clean(p.PhishingResistantValues)
	switch {
	case p.TrustMFA && !sso:
		return errors.New("Only OIDC and Google providers report how someone signed in")
	case p.TrustMFA && len(p.MFAValues)+len(p.PhishingResistantValues) == 0:
		return errors.New("List the acr or amr values that mean a second factor")
	case p.MaxAuthAgeMinutes < 0 || p.MaxAuthAgeMinutes > 1440:
		return errors.New("Accept provider authentication at most 1440 minutes old")
	case p.ReauthHours < 0 || p.ReauthHours > 720:
		return errors.New("Require reauthentication within 0–720 hours")
	}
	if p.SecretExpires != "" {
		if _, err := time.Parse("2006-01-02", p.SecretExpires); err != nil {
			return errors.New("Give the credential expiry as a date")
		}
	}
	return nil
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// entitlementAge is how long group evidence stays authoritative.
func (p ProviderPolicy) entitlementAge() time.Duration {
	if p.EntitlementHours == 0 {
		return 168 * time.Hour
	}
	return time.Duration(p.EntitlementHours) * time.Hour
}

// warnings lists what an administrator should act on soon.
func providerWarnings(p Provider, s providerSecret, now time.Time) []string {
	out := []string{}
	if p.Policy.SecretExpires != "" {
		if at, err := time.Parse("2006-01-02", p.Policy.SecretExpires); err == nil {
			switch days := int(at.Sub(now).Hours() / 24); {
			case days < 0:
				out = append(out, "The client secret or bind password expired on "+p.Policy.SecretExpires)
			case days <= 30:
				out = append(out, fmt.Sprintf("The client secret or bind password expires in %d days; stage a new one", days))
			}
		}
	}
	if s.CA != "" {
		if at, ok := caExpiry(s.CA); ok {
			switch days := int(at.Sub(now).Hours() / 24); {
			case days < 0:
				out = append(out, "The trusted CA certificate has expired")
			case days <= 30:
				out = append(out, fmt.Sprintf("The trusted CA certificate expires in %d days", days))
			}
		}
	}
	if p.Enabled && (p.Health.Test == nil || !p.Health.Test.OK) && p.Health.LastSuccess == nil {
		out = append(out, "Enabled without a successful test or sign-in")
	}
	if p.Health.LastFailure != nil && (p.Health.LastSuccess == nil || p.Health.LastFailure.After(*p.Health.LastSuccess)) {
		out = append(out, "The latest sign-in failed: "+p.Health.LastError)
	}
	if p.SyncError != "" {
		out = append(out, p.SyncError)
	}
	return out
}

// caExpiry is the earliest expiry among PEM certificates.
func caExpiry(raw string) (time.Time, bool) {
	var first time.Time
	rest := []byte(raw)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if c, err := x509.ParseCertificate(block.Bytes); err == nil && (first.IsZero() || c.NotAfter.Before(first)) {
			first = c.NotAfter
		}
	}
	return first, !first.IsZero()
}

// healthReasons are the failure reasons provider health may show. Sign-in
// callbacks are anonymous, so anything else (a provider's or a browser's
// own words) is cut back to its fixed prefix or a generic reason.
var healthReasons = []string{
	"Discovery failed", "Token exchange failed", "GitHub user lookup failed", "No ID token", "ID token verification failed",
	"Missing subject", "Tenant not allowed", "The provider was turned off during the sign-in", "The provider returned an error",
	"The provider was removed during the sign-in",
	"Link refused: the session that started it ended", "Link refused: the sign-in is linked to another account",
	"Link refused: the account already has a different sign-in at this provider",
	"SAML response without a sign-in this site started (IdP-initiated sign-in is off)", "SAML provider unavailable",
	"The SAML response did not validate", "Could not store the SAML result", "The SAML sign-in finished in another browser",
}

// providerErrors are the standard OAuth and OpenID Connect error codes.
var providerErrors = []string{"access_denied", "invalid_request", "unauthorized_client", "unsupported_response_type", "invalid_scope",
	"server_error", "temporarily_unavailable", "login_required", "consent_required", "interaction_required", "account_selection_required"}

// providerError names an error a provider redirected back with. The code
// comes from the browser's query string, so only standard codes are kept.
func providerError(code string) string {
	if slices.Contains(providerErrors, code) {
		return "The provider returned " + code
	}
	return "The provider returned an error"
}

// healthReason reduces a failure reason to a fixed one.
func healthReason(reason string) string {
	// These prefixes carry only Core's own details (versions, fetch status).
	if slices.Contains(healthReasons, reason) || strings.HasPrefix(reason, "SAML metadata refresh failed: ") || strings.HasPrefix(reason, "The provider's settings changed during the sign-in (version ") {
		return reason
	}
	if code, ok := strings.CutPrefix(reason, "The provider returned "); ok {
		return providerError(code)
	}
	for _, fixed := range healthReasons {
		if strings.HasPrefix(reason, fixed+":") {
			return fixed
		}
	}
	return "Sign-in failed; the audit log has the details"
}

// recordHealth notes a sign-in outcome without failing the caller. Only
// fixed reasons are kept (healthReason).
func (m *Module) recordHealth(ctx context.Context, id string, ok bool, reason string) {
	reason = healthReason(reason)
	field := `jsonb_set(health,'{lastSuccess}',to_jsonb(now()))`
	if !ok {
		field = `jsonb_set(jsonb_set(health,'{lastFailure}',to_jsonb(now())),'{lastError}',to_jsonb($2::text))`
	}
	tag, err := m.DB.Exec(ctx, `UPDATE auth_providers SET health=`+field+` WHERE id::text=$1`, id, reason)
	if o := m.ofTenants(); o != nil && err == nil && tag.RowsAffected() == 0 {
		o.SignInHealth(ctx, id, ok, reason)
	}
}

// enforcement lists the providers a user must sign in with, when policies
// require one; emergency accounts and users nothing names are free.
func (m *Module) enforcement(ctx context.Context, q pgx.Tx, userID string) (ids, names []string, err error) {
	var roles []string
	var emergency bool
	// An active elevation's role counts too: gaining a role through
	// elevation must not slip past the provider that role requires.
	if err = q.QueryRow(ctx, `SELECT ARRAY[role]||COALESCE((SELECT array_agg(e.role) FROM auth_elevations e WHERE e.user_id=users.id AND e.state='active' AND e.expires_at>now()),'{}'),emergency FROM users WHERE id::text=$1`, userID).Scan(&roles, &emergency); err != nil || emergency {
		return nil, nil, err
	}
	workspaces := []string{}
	if hasTable(ctx, q, "workspace_members") {
		rows, err := q.Query(ctx, `SELECT workspace_id::text FROM workspace_members WHERE user_id::text=$1`, userID)
		if err != nil {
			return nil, nil, err
		}
		for rows.Next() {
			var w string
			if rows.Scan(&w) == nil {
				workspaces = append(workspaces, w)
			}
		}
		rows.Close()
	}
	rows, err := q.Query(ctx, `SELECT id,name,policy FROM auth_providers WHERE enabled ORDER BY name`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		var raw []byte
		if err = rows.Scan(&id, &name, &raw); err != nil {
			return nil, nil, err
		}
		var p ProviderPolicy
		_ = json.Unmarshal(raw, &p)
		hit := false
		for _, role := range roles {
			hit = hit || slices.Contains(p.EnforceRoles, role)
		}
		for _, w := range p.EnforceWorkspaces {
			hit = hit || slices.Contains(workspaces, w)
		}
		if hit {
			ids, names = append(ids, id), append(names, name)
		}
	}
	return ids, names, rows.Err()
}

// enforced answers whether a sign-in through via (a provider ID, or
// "password"/"passkey") is allowed; when not, it names the providers to use.
func (m *Module) enforced(ctx context.Context, userID, via string) (string, error) {
	// A tenant's own provider signs in people of that tenant only, whom the
	// platform's rules about its own staff do not name.
	if o := m.ofTenants(); o != nil && via != "" && via != "session" {
		if _, err := o.SignInProvider(ctx, via); err == nil {
			return "", nil
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	ids, names, err := m.enforcement(ctx, tx, userID)
	if err != nil || len(ids) == 0 || slices.Contains(ids, via) {
		return "", err
	}
	return "Sign in with " + strings.Join(names, " or ") + ": your access requires it", nil
}

func hasTable(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, name string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&ok)
	return ok
}

// checkPolicy refuses policies that would lock everyone out, or route one
// domain to two providers.
func (m *Module) checkPolicy(ctx context.Context, tx pgx.Tx, id string, p ProviderPolicy, enabled bool) error {
	if !enabled {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT name,policy FROM auth_providers WHERE enabled AND id::text<>$1`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		var raw []byte
		var other ProviderPolicy
		if rows.Scan(&name, &raw) == nil && json.Unmarshal(raw, &other) == nil {
			for _, d := range p.Domains {
				if slices.Contains(other.Domains, d) {
					rows.Close()
					return fmt.Errorf("%s already routes %s", name, d)
				}
			}
		}
	}
	rows.Close()
	if slices.Contains(p.EnforceRoles, "admin") {
		var ok bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u WHERE u.role='admin' AND u.status='active' AND (u.emergency OR EXISTS(SELECT 1 FROM auth_identities i WHERE i.user_id=u.id AND i.provider_id::text=$1)))`, id).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errors.New("Requiring this provider for administrators would lock every administrator out: link an administrator to it or mark an emergency account first")
		}
	}
	return nil
}

// routeProvider suggests a provider for an email address. It is a
// convenience only: the provider still proves who signs in.
func (m *Module) routeProvider(w http.ResponseWriter, r *http.Request) {
	if m.limited("route:" + m.limitKey(r)) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var in struct {
		Email string `json:"email"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	_, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(in.Email)), "@")
	out := map[string]string{}
	if ok && domainName.MatchString(domain) {
		var id, name, kind string
		if m.DB.QueryRow(r.Context(), `SELECT id,name,kind FROM auth_providers WHERE enabled AND policy->'domains' ? $1 LIMIT 1`, domain).Scan(&id, &name, &kind) == nil {
			out = map[string]string{"id": id, "name": name, "kind": kind}
		} else if o := m.ofTenants(); o != nil {
			// A domain a tenant proved leads to that tenant's own provider.
			if p, found := o.SignInRoute(r.Context(), domain); found {
				out = map[string]string{"id": p.ID, "name": p.Name, "kind": p.Kind}
			}
		}
	}
	platform.JSON(w, 200, out)
}

// CheckResult is one connection check.
type CheckResult struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// checkProvider tests connectivity and trust without signing anyone in.
func (m *Module) checkProvider(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	if r.URL.Query().Get("staged") == "true" {
		if s.Staged == nil {
			platform.Error(w, 409, "No staged credentials to check")
			return
		}
		s = *s.Staged
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	out := []CheckResult{}
	add := func(name string, err error, detail string) {
		c := CheckResult{Name: name, OK: err == nil, Detail: detail}
		if err != nil {
			c.Detail = err.Error()
		}
		out = append(out, c)
	}
	if s.CA != "" {
		if at, ok := caExpiry(s.CA); ok {
			add("Trusted CA", nil, "Valid until "+at.Format("2006-01-02"))
		}
	}
	switch p.Kind {
	case "github":
		add("Endpoints", nil, "GitHub uses fixed HTTPS endpoints; test a sign-in to check the client credentials")
	case "oidc", "google":
		client, err := providerClient(s)
		if err != nil {
			add("TLS trust", err, "")
			break
		}
		defer client.CloseIdleConnections()
		provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), p.Issuer)
		if err != nil {
			add("Discovery", errors.New("Discovery failed: check the issuer URL, network and CA trust"), "")
			break
		}
		add("Discovery", nil, "Issuer "+p.Issuer+" published its configuration")
		ep := provider.Endpoint()
		if !httpsIssuer(ep.AuthURL) || !httpsIssuer(ep.TokenURL) {
			add("Endpoints", errors.New("The provider published non-HTTPS endpoints"), "")
		} else {
			add("Endpoints", nil, "Authorization and token endpoints use HTTPS")
		}
		settings, err := m.settings(ctx)
		if err != nil || !validOrigin(settings.PublicURL) {
			add("Callback", errors.New("Set the public origin in authentication settings first"), "")
		} else {
			add("Callback", nil, "Register "+settings.PublicURL+"/auth/callback/"+p.ID+" with the provider")
		}
		if p.ClientID == "" || s.ClientSecret == "" {
			add("Client credentials", errors.New("Enter the client ID and secret"), "")
		}
	case "ldap", "ad":
		conn, done, err := directoryConn(ctx, p, s)
		if err != nil {
			add("Directory bind", errors.New("Could not connect and bind: check the address, TLS trust and the search account"), "")
			break
		}
		done()
		_ = conn
		add("Directory bind", nil, "Connected over LDAPS and bound as the search account")
	}
	platform.JSON(w, 200, out)
}

// testProvider starts a test sign-in. It works before the provider is
// enabled, and with staged credentials, and never signs anyone in.
func (m *Module) testProvider(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		Staged   bool   `json:"staged"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	if in.Staged {
		if s.Staged == nil {
			platform.Error(w, 409, "No staged credentials to test")
			return
		}
		s = *s.Staged
	}
	if p.Kind == "ldap" || p.Kind == "ad" {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		test := ProviderTest{At: time.Now(), By: platform.CurrentUser(r).Username, Version: p.Version, Staged: in.Staged, GroupsComplete: true}
		entries, err := directorySearch(ctx, p, s, in.Username, in.Password)
		if err != nil || len(entries) == 0 {
			test.Error = "The directory refused these credentials, or the search failed"
		} else {
			test.OK, test.Subject = true, redactValue(entries[0].Subject)
			test.Groups = entries[0].Groups
			rules, _ := m.mappings(ctx, m.DB, p.ID)
			ev := EvaluateSubject(rules, p.ID, Subject{Groups: entries[0].Groups, Complete: true}, p.Policy.MaxRole)
			test.Mapping = &ev
		}
		m.saveTest(r, p.ID, test)
		platform.JSON(w, 200, test)
		return
	}
	if p.Kind == "saml" {
		m.startSAML(w, r, p, s, oauthFlow{ProviderID: p.ID, Version: p.Version, Test: true, Staged: in.Staged, Session: digest(cookieValue(r, "wmi_session"))}, platform.CurrentUser(r).ID)
		return
	}
	cfg, _, client, err := m.oauthConfig(r.Context(), p, s)
	if err != nil {
		platform.Error(w, 400, "Provider discovery failed; run the connection check")
		return
	}
	defer client.CloseIdleConnections()
	flow := oauthFlow{ProviderID: p.ID, Version: p.Version, Verifier: oauth2.GenerateVerifier(), Nonce: randomToken(), Test: true, Staged: in.Staged, Session: digest(cookieValue(r, "wmi_session"))}
	state, err := m.challenge(r.Context(), platform.CurrentUser(r).ID, "oauth", flow)
	if err != nil {
		platform.Error(w, 500, "Could not start the test")
		return
	}
	m.cookie(w, "wmi_oauth", state, 300, true)
	platform.JSON(w, 200, map[string]string{"url": authURL(cfg, state, flow)})
}

func (m *Module) saveTest(r *http.Request, id string, t ProviderTest) {
	raw, _ := json.Marshal(t)
	_, _ = m.DB.Exec(r.Context(), `UPDATE auth_providers SET health=jsonb_set(health,'{test}',$2::jsonb) WHERE id::text=$1`, id, string(raw))
	outcome := "success"
	if !t.OK {
		outcome = "failed: " + t.Error
	}
	platform.Audit(m.DB, r, "auth.provider.test", id, outcome)
}

// finishTest records a test sign-in's verified claims, redacted.
func (m *Module) finishTest(r *http.Request, p Provider, flow oauthFlow, subject string, claims map[string]any, failure string) ProviderTest {
	t := ProviderTest{At: time.Now(), Version: p.Version, Staged: flow.Staged, OK: failure == "", Error: failure}
	var by string
	_ = m.DB.QueryRow(r.Context(), `SELECT u.username FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1`, flow.Session).Scan(&by)
	t.By = by
	if failure == "" {
		subj := subjectFromClaims(p, claims)
		t.Subject = redactValue(subject)
		t.Claims = redactClaims(claims, p.Directory.Groups, p.Policy.TenantClaim)
		t.Groups, t.GroupsComplete = subj.Groups, subj.Complete
		t.Tenant, t.TenantAllowed = tenantOf(p.Policy, claims)
		rules, _ := m.mappings(r.Context(), m.DB, p.ID)
		ev := EvaluateSubject(rules, p.ID, subj, p.Policy.MaxRole)
		t.Mapping = &ev
		if p.Kind != "ldap" && p.Kind != "ad" {
			prof := profileFromClaims(p, claims)
			if prof.Username != "" {
				name, err := uniqueUsername(r.Context(), m.DB, prof.Username, nil)
				t.UsernameTaken = err == nil && name != prof.Username
			}
			// Stored like the claims: redacted, with the claim names in full.
			prof.Username, prof.Email, prof.DisplayName = redactValue(prof.Username), redactValue(prof.Email), redactValue(prof.DisplayName)
			t.Account = &prof
		}
	}
	m.saveTest(r.WithContext(platform.WithUser(r.Context(), platform.User{Username: by})), p.ID, t)
	return t
}

// tenantOf reads the tenant claim and says whether policy allows it.
func tenantOf(p ProviderPolicy, claims map[string]any) (string, bool) {
	if p.TenantClaim == "" {
		return "", true
	}
	v, ok := claimValue(claims, p.TenantClaim).(string)
	return v, ok && slices.Contains(p.Tenants, v)
}

// subjectFromClaims reads groups from verified claims. A configured groups
// claim that is missing, malformed or replaced by an overage pointer (Entra
// ID's _claim_names) is incomplete, never an authoritative empty list.
func subjectFromClaims(p Provider, claims map[string]any) Subject {
	s := Subject{Claims: claims, Complete: true}
	if p.Directory.Groups == "" {
		return s
	}
	if names, ok := claims["_claim_names"].(map[string]any); ok {
		if _, over := names[p.Directory.Groups]; over {
			s.Complete = false
			return s
		}
	}
	s.Groups, s.Complete = claimGroupsChecked(claims, p.Directory.Groups)
	return s
}

// keepClaims drops values that are per-request rather than about the
// person, before claims are stored (sealed) for later simulation.
func keepClaims(claims map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range claims {
		switch k {
		case "nonce", "at_hash", "c_hash", "sid", "jti", "exp", "iat", "nbf", "s_hash":
			continue
		}
		out[k] = v
	}
	return out
}

var shownClaims = []string{"iss", "aud", "azp", "acr", "amr", "auth_time", "tid", "hd", "idp"}

// redactClaims lists claims with their types; identifiers that mappings
// and policy use are shown, personal values are masked.
func redactClaims(claims map[string]any, groupsClaim, tenantClaim string) []ClaimInfo {
	keys := make([]string, 0, len(claims))
	for k := range claims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []ClaimInfo{}
	for _, k := range keys {
		v := claims[k]
		shown := slices.Contains(shownClaims, k) || k == groupsClaim || k == tenantClaim
		c := ClaimInfo{Name: k, Type: claimType(v)}
		switch x := v.(type) {
		case string:
			if shown {
				c.Value = truncate(x, 200)
			} else {
				c.Value = redactValue(x)
			}
		case []any:
			parts := []string{}
			for i, e := range x {
				if i == 5 {
					parts = append(parts, fmt.Sprintf("… %d more", len(x)-5))
					break
				}
				s := fmt.Sprint(e)
				if !shown {
					s = redactValue(s)
				}
				parts = append(parts, truncate(s, 120))
			}
			c.Value = strings.Join(parts, ", ")
		case map[string]any:
			c.Value = fmt.Sprintf("%d fields", len(x))
		case nil:
			c.Value = "null"
		default:
			c.Value = fmt.Sprint(x)
		}
		out = append(out, c)
	}
	return out
}

func claimType(v any) string {
	switch x := v.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, json.Number:
		return "number"
	case []any:
		for _, e := range x {
			if _, ok := e.(string); !ok {
				return "array"
			}
		}
		return "string array"
	case map[string]any:
		return "object"
	case nil:
		return "null"
	}
	return "unknown"
}

// redactValue keeps enough to recognize a value without disclosing it.
func redactValue(s string) string {
	if local, domain, ok := strings.Cut(s, "@"); ok && local != "" && domain != "" {
		return local[:1] + "•••@" + domain
	}
	if len(s) <= 4 {
		return strings.Repeat("•", len(s))
	}
	return s[:2] + "•••" + s[len(s)-2:] + fmt.Sprintf(" (%d chars)", len(s))
}

// claimValue follows a dotted path through nested claim objects.
func claimValue(claims map[string]any, path string) any {
	var cur any = claims
	for _, part := range strings.Split(path, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[part]
	}
	return cur
}

// Credential rotation stages new secrets beside the current ones. A test
// sign-in with the staged secret must pass before it is promoted, and the
// previous secret is kept so a promotion can be rolled back.
func (m *Module) stageSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		ClientSecret string `json:"clientSecret"`
		BindPassword string `json:"bindPassword"`
		CA           string `json:"ca"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.ClientSecret == "" && in.BindPassword == "" && in.CA == "" {
		platform.Error(w, 400, "Enter the new secret, password or CA certificate")
		return
	}
	m.updateSecret(w, r, "auth.provider.secret.stage", func(p Provider, s *providerSecret) error {
		staged := providerSecret{ClientSecret: s.ClientSecret, BindPassword: s.BindPassword, CA: s.CA, StagedAt: time.Now()}
		if in.ClientSecret != "" {
			staged.ClientSecret = in.ClientSecret
		}
		if in.BindPassword != "" {
			staged.BindPassword = in.BindPassword
		}
		if in.CA != "" {
			if _, err := tlsRoots(in.CA); err != nil {
				return err
			}
			staged.CA = in.CA
		}
		s.Staged = &staged
		return nil
	}, false)
}

func (m *Module) promoteSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	m.updateSecret(w, r, "auth.provider.secret.promote", func(p Provider, s *providerSecret) error {
		if s.Staged == nil {
			return errors.New("No staged credentials to promote")
		}
		t := p.Health.Test
		if t == nil || !t.OK || !t.Staged || t.At.Before(s.Staged.StagedAt) {
			return errors.New("Test a sign-in with the staged credentials first")
		}
		previous := providerSecret{ClientSecret: s.ClientSecret, BindPassword: s.BindPassword, CA: s.CA}
		next := *s.Staged
		next.StagedAt = time.Time{}
		*s = next
		s.Previous = &previous
		return nil
	}, true)
}

func (m *Module) rollbackSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	m.updateSecret(w, r, "auth.provider.secret.rollback", func(p Provider, s *providerSecret) error {
		if s.Previous == nil {
			return errors.New("There is no previous secret to restore")
		}
		*s = *s.Previous
		return nil
	}, true)
}

func (m *Module) discardSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	m.updateSecret(w, r, "auth.provider.secret.discard", func(p Provider, s *providerSecret) error {
		if s.Staged == nil {
			return errors.New("No staged credentials")
		}
		s.Staged = nil
		return nil
	}, false)
}

// updateSecret changes a provider's sealed secrets in one transaction.
// Changing the live secret bumps the version, ending sign-ins in flight.
func (m *Module) updateSecret(w http.ResponseWriter, r *http.Request, action string, change func(Provider, *providerSecret) error, live bool) {
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not update credentials")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `SELECT 1 FROM auth_providers WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	if err = change(p, &s); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	raw, _ := json.Marshal(s)
	bump := 0
	if live {
		bump = 1
	}
	if _, err = tx.Exec(r.Context(), `UPDATE auth_providers SET secret=$2,version=version+$3 WHERE id=$1`, p.ID, m.Vault.Seal(string(raw)), bump); err != nil {
		platform.Error(w, 500, "Could not update credentials")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not update credentials")
		return
	}
	platform.Audit(m.DB, r, action, p.ID, "success")
	p, _, _ = m.provider(r.Context(), p.ID)
	platform.JSON(w, 200, p)
}

// Provider migration moves people to another provider with an explicit
// subject for each: never by matching emails or names, and never by
// reinterpreting the old provider's subjects. It adds identities (the old
// ones stay until removed) and can transfer provider-owned grants; it is
// previewed first and can be rolled back.

// MigrationInput lists who moves and their subject at the target.
type MigrationInput struct {
	TargetID      string          `json:"targetId"`
	TransferRoles bool            `json:"transferRoles"`
	Items         []MigrationItem `json:"items"`
}

// MigrationItem is one person's move and its outcome.
type MigrationItem struct {
	UserID     string `json:"userId"`
	Subject    string `json:"subject"`
	Username   string `json:"username"`
	Status     string `json:"status"`
	Ready      bool   `json:"ready"`
	IdentityID string `json:"identityId,omitempty"`
	RoleBefore string `json:"roleBefore,omitempty"`
}

// Migration is an applied move.
type Migration struct {
	ID           string          `json:"id"`
	SourceID     string          `json:"sourceId"`
	TargetID     string          `json:"targetId"`
	Target       string          `json:"target"`
	Items        []MigrationItem `json:"items"`
	CreatedBy    string          `json:"createdBy"`
	CreatedAt    time.Time       `json:"createdAt"`
	RolledBackAt *time.Time      `json:"rolledBackAt"`
	RolledBackBy string          `json:"rolledBackBy"`
}

func (m *Module) planMigration(ctx context.Context, q pgx.Tx, sourceID string, in *MigrationInput) (bool, error) {
	if in.TargetID == sourceID {
		return false, errors.New("Choose a different target provider")
	}
	if len(in.Items) == 0 || len(in.Items) > 1000 {
		return false, errors.New("List 1–1000 people to move")
	}
	var exists bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_providers WHERE id::text=$1)`, in.TargetID).Scan(&exists); err != nil || !exists {
		return false, errors.New("Target provider not found")
	}
	ready := true
	seen := map[string]bool{}
	for i := range in.Items {
		it := &in.Items[i]
		it.Subject = strings.TrimSpace(it.Subject)
		it.Ready, it.Status = false, ""
		var linked bool
		err := q.QueryRow(ctx, `SELECT u.username,EXISTS(SELECT 1 FROM auth_identities i WHERE i.user_id=u.id AND i.provider_id::text=$2) FROM users u WHERE u.id::text=$1`, it.UserID, sourceID).Scan(&it.Username, &linked)
		var other string
		switch {
		case err != nil:
			it.Status = "No such user"
		case !linked:
			it.Status = "Not linked to the source provider"
		case it.Subject == "" || len(it.Subject) > 1024:
			it.Status = "Enter the subject the target provider reports"
		case seen[it.Subject] || seen["user:"+it.UserID]:
			it.Status = "Listed twice"
		case q.QueryRow(ctx, `SELECT u.username FROM auth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider_id::text=$1 AND (i.subject=$2 OR i.user_id::text=$3)`, in.TargetID, it.Subject, it.UserID).Scan(&other) == nil:
			it.Status = "Already linked at the target (" + other + ")"
		default:
			it.Status, it.Ready = "Ready", true
		}
		seen[it.Subject], seen["user:"+it.UserID] = true, true
		ready = ready && it.Ready
	}
	return ready, nil
}

func (m *Module) previewMigration(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MigrationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not preview the migration")
		return
	}
	defer tx.Rollback(r.Context())
	ready, err := m.planMigration(r.Context(), tx, r.PathValue("id"), &in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]any{"ready": ready, "items": in.Items})
}

func (m *Module) applyMigration(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardMigration(w, r) {
		return
	}
	var in MigrationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	source := r.PathValue("id")
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not migrate")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.migration'))`); err != nil {
		platform.Error(w, 500, "Could not migrate")
		return
	}
	ready, err := m.planMigration(r.Context(), tx, source, &in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !ready {
		platform.JSON(w, 409, map[string]any{"error": "Resolve every item before migrating; nothing changed", "items": in.Items})
		return
	}
	for i := range in.Items {
		it := &in.Items[i]
		it.IdentityID = platform.ID()
		if _, err = tx.Exec(r.Context(), `INSERT INTO auth_identities(id,user_id,provider_id,subject) VALUES($1,$2,$3,$4)`, it.IdentityID, it.UserID, in.TargetID, it.Subject); err != nil {
			platform.Error(w, 409, "Could not link "+it.Username+"; nothing changed")
			return
		}
		if in.TransferRoles {
			var before string
			if tx.QueryRow(r.Context(), `UPDATE users u SET role_source='provider:'||$3 FROM (SELECT role_source FROM users WHERE id::text=$1) old WHERE u.id::text=$1 AND u.role_source='provider:'||$2 RETURNING old.role_source`, it.UserID, source, in.TargetID).Scan(&before) == nil {
				it.RoleBefore = before
			}
			if _, err = tx.Exec(r.Context(), `UPDATE auth_grants SET provider_id=$3 WHERE user_id::text=$1 AND provider_id::text=$2`, it.UserID, source, in.TargetID); err != nil {
				platform.Error(w, 500, "Could not transfer grants; nothing changed")
				return
			}
		}
	}
	id := platform.ID()
	raw, _ := json.Marshal(in.Items)
	if _, err = tx.Exec(r.Context(), `INSERT INTO auth_migrations(id,source_id,target_id,items,created_by) VALUES($1,$2,$3,$4,$5)`, id, source, in.TargetID, raw, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not record the migration")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not migrate")
		return
	}
	platform.Audit(m.DB, r, "auth.provider.migrate", id, fmt.Sprintf("%d identities from %s to %s", len(in.Items), source, in.TargetID))
	platform.JSON(w, 200, map[string]any{"id": id, "items": in.Items})
}

func (m *Module) listMigrations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT g.id,g.source_id,g.target_id,p.name,g.items,g.created_by,g.created_at,g.rolled_back_at,g.rolled_back_by FROM auth_migrations g JOIN auth_providers p ON p.id=g.target_id
 WHERE g.source_id::text=$1 OR g.target_id::text=$1 ORDER BY g.created_at DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load migrations")
		return
	}
	defer rows.Close()
	out := []Migration{}
	for rows.Next() {
		var g Migration
		var raw []byte
		if rows.Scan(&g.ID, &g.SourceID, &g.TargetID, &g.Target, &raw, &g.CreatedBy, &g.CreatedAt, &g.RolledBackAt, &g.RolledBackBy) == nil {
			_ = json.Unmarshal(raw, &g.Items)
			out = append(out, g)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) rollbackMigration(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardMigrationRollback(w, r) {
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not roll back")
		return
	}
	defer tx.Rollback(r.Context())
	var g Migration
	var raw []byte
	if err = tx.QueryRow(r.Context(), `SELECT id,source_id,target_id,items,rolled_back_at FROM auth_migrations WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")).Scan(&g.ID, &g.SourceID, &g.TargetID, &raw, &g.RolledBackAt); err != nil {
		platform.Error(w, 404, "Migration not found")
		return
	}
	if g.RolledBackAt != nil {
		platform.Error(w, 409, "Already rolled back")
		return
	}
	_ = json.Unmarshal(raw, &g.Items)
	removed := 0
	for _, it := range g.Items {
		tag, err := tx.Exec(r.Context(), `DELETE FROM auth_identities WHERE id::text=$1`, it.IdentityID)
		if err != nil {
			platform.Error(w, 500, "Could not roll back; nothing changed")
			return
		}
		removed += int(tag.RowsAffected())
		if it.RoleBefore != "" {
			if _, err = tx.Exec(r.Context(), `UPDATE users SET role_source=$2 WHERE id::text=$1 AND role_source='provider:'||$3`, it.UserID, it.RoleBefore, g.TargetID); err != nil {
				platform.Error(w, 500, "Could not roll back; nothing changed")
				return
			}
			if _, err = tx.Exec(r.Context(), `UPDATE auth_grants SET provider_id=$3 WHERE user_id::text=$1 AND provider_id::text=$2`, it.UserID, g.TargetID, g.SourceID); err != nil {
				platform.Error(w, 500, "Could not roll back; nothing changed")
				return
			}
		}
	}
	if _, err = tx.Exec(r.Context(), `UPDATE auth_migrations SET rolled_back_at=now(),rolled_back_by=$2 WHERE id=$1`, g.ID, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not roll back")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not roll back")
		return
	}
	platform.Audit(m.DB, r, "auth.provider.migrate.rollback", g.ID, fmt.Sprintf("%d identities removed", removed))
	platform.JSON(w, 200, map[string]int{"removed": removed})
}
