package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Trusted JWT issuers let external systems call the API as a service
// account with tokens they sign themselves (WMI-0939), and let CI/CD
// pipelines exchange their short-lived OIDC tokens for a short-lived key
// (WMI-0941). Nothing is trusted by default: each issuer names its exact
// issuer, audience, signing algorithms, key source and maximum token
// lifetime, and rules decide which tokens act as which service account.
// ID tokens meant for signing in to WeManageIt are refused: an issuer's
// audience may not be a sign-in provider's client ID, and tokens carrying
// a nonce (as ID tokens do) are refused.

const federationSchema = `
ALTER TABLE auth_api_keys ADD COLUMN IF NOT EXISTS subject text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS auth_jwt_issuers(id uuid PRIMARY KEY,name text NOT NULL,kind text NOT NULL DEFAULT 'generic',issuer text NOT NULL,audience text NOT NULL,
 jwks_url text NOT NULL DEFAULT '',keys text NOT NULL DEFAULT '',algorithms text[] NOT NULL DEFAULT '{RS256,ES256}',max_minutes integer NOT NULL DEFAULT 60,
 exchange_minutes integer NOT NULL DEFAULT 15,rules jsonb NOT NULL DEFAULT '[]',enabled boolean NOT NULL DEFAULT true,last_used timestamptz,last_error text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS auth_jwt_issuers_name ON auth_jwt_issuers(lower(name));
CREATE TABLE IF NOT EXISTS auth_jwt_revocations(id uuid PRIMARY KEY,issuer_id uuid NOT NULL REFERENCES auth_jwt_issuers(id) ON DELETE CASCADE,jti text NOT NULL DEFAULT '',
 subject text NOT NULL DEFAULT '',until timestamptz NOT NULL,reason text NOT NULL DEFAULT '',revoked_by text NOT NULL,revoked_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS auth_jwt_used(issuer_id uuid NOT NULL REFERENCES auth_jwt_issuers(id) ON DELETE CASCADE,jti text NOT NULL,expires_at timestamptz NOT NULL,PRIMARY KEY(issuer_id,jti));
`

// Algorithms that issuers may use.
var JWTAlgorithms = []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA"}

// JWTIssuer is a trusted token issuer.
type JWTIssuer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is generic, github (GitHub Actions) or gitlab (GitLab CI).
	Kind     string `json:"kind"`
	Issuer   string `json:"issuer"`
	Audience string `json:"audience"`
	// JWKSURL is where keys come from; empty uses the issuer's OpenID
	// discovery document. Keys (a JWKS of public keys) replaces fetching.
	JWKSURL         string     `json:"jwksUrl"`
	Keys            string     `json:"keys"`
	Algorithms      []string   `json:"algorithms"`
	MaxMinutes      int        `json:"maxMinutes"`
	ExchangeMinutes int        `json:"exchangeMinutes"`
	Rules           []JWTRule  `json:"rules"`
	Enabled         bool       `json:"enabled"`
	LastUsed        *time.Time `json:"lastUsed"`
	LastError       string     `json:"lastError"`
	Version         int        `json:"version"`
	CreatedBy       string     `json:"createdBy"`
}

// JWTRule maps matching tokens to a service account. Every condition must
// hold; the first matching rule wins.
type JWTRule struct {
	ServiceAccountID string `json:"serviceAccountId"`
	ServiceAccount   string `json:"serviceAccount"`
	// Subject matches sub exactly, or as a prefix when it ends in *.
	Subject    string      `json:"subject"`
	Conditions []Condition `json:"conditions"`
	// Role caps what the token may do below the account's role.
	Role string `json:"role"`
	// CI conditions (github and gitlab issuers). Repository is the
	// repository (owner/name) or project path; Refs are full refs such as
	// refs/heads/main or refs/tags/v* (* matches within a segment);
	// Environments are deployment environment names.
	Repository string `json:"repository"`
	// Immutable IDs, which survive renames and cannot be taken over by a
	// new repository or namespace of the same name. When set, the token's
	// claim must equal them: repository_id and repository_owner_id
	// (GitHub), project_id and namespace_id (GitLab). With an ID set the
	// repository name may be left empty.
	RepositoryID      string   `json:"repositoryId,omitempty"`
	RepositoryOwnerID string   `json:"repositoryOwnerId,omitempty"`
	ProjectID         string   `json:"projectId,omitempty"`
	NamespaceID       string   `json:"namespaceId,omitempty"`
	Refs              []string `json:"refs"`
	Environments      []string `json:"environments"`
	// AllowPullRequests admits pull-request and merge-request pipelines,
	// which may run code from forks; off by default.
	AllowPullRequests bool `json:"allowPullRequests"`
	// RequireProtectedRef (GitLab) admits only protected branches and tags.
	RequireProtectedRef bool `json:"requireProtectedRef"`
}

func (in *JWTIssuer) validate() error {
	in.Name, in.Issuer, in.Audience, in.JWKSURL = strings.TrimSpace(in.Name), strings.TrimRight(strings.TrimSpace(in.Issuer), "/"), strings.TrimSpace(in.Audience), strings.TrimSpace(in.JWKSURL)
	if in.Kind == "" {
		in.Kind = "generic"
	}
	switch in.Kind {
	case "github":
		if in.Issuer == "" {
			in.Issuer = "https://token.actions.githubusercontent.com"
		}
	case "gitlab":
		if in.Issuer == "" {
			in.Issuer = "https://gitlab.com"
		}
	case "generic":
	default:
		return errors.New("Kind is generic, github or gitlab")
	}
	if len(in.Algorithms) == 0 {
		in.Algorithms = []string{"RS256", "ES256"}
	}
	if in.MaxMinutes == 0 {
		in.MaxMinutes = 60
	}
	if in.ExchangeMinutes == 0 {
		in.ExchangeMinutes = 15
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		return errors.New("Use a name of 1–80 characters")
	case !trustedURL(in.Issuer):
		return errors.New("The issuer must be an https URL")
	case in.JWKSURL != "" && !trustedURL(in.JWKSURL):
		return errors.New("The key set URL must be https")
	case in.Audience == "" || len(in.Audience) > 200:
		return errors.New("Set the audience the tokens must name (1–200 characters), unique to WeManageIt")
	case in.MaxMinutes < 1 || in.MaxMinutes > 1440:
		return errors.New("Tokens may live 1–1440 minutes")
	case in.ExchangeMinutes < 1 || in.ExchangeMinutes > 60:
		return errors.New("Exchanged keys live 1–60 minutes")
	case len(in.Rules) == 0 || len(in.Rules) > 50:
		return errors.New("Add 1–50 rules naming service accounts")
	}
	for _, a := range in.Algorithms {
		if !slices.Contains(JWTAlgorithms, a) {
			return errors.New("Unknown algorithm " + a)
		}
	}
	if in.Keys != "" {
		var set jose.JSONWebKeySet
		if err := json.Unmarshal([]byte(in.Keys), &set); err != nil || len(set.Keys) == 0 {
			return errors.New("Keys must be a JSON Web Key Set")
		}
		for _, k := range set.Keys {
			if !k.IsPublic() {
				return errors.New("Give only public keys")
			}
		}
	}
	for i := range in.Rules {
		rule := &in.Rules[i]
		rule.Subject, rule.Repository = strings.TrimSpace(rule.Subject), strings.TrimSpace(rule.Repository)
		if err := rule.validateIDs(in.Kind); err != nil {
			return fmt.Errorf("Rule %d: %w", i+1, err)
		}
		if rule.Conditions == nil {
			rule.Conditions = []Condition{}
		}
		if rule.Refs == nil {
			rule.Refs = []string{}
		}
		if rule.Environments == nil {
			rule.Environments = []string{}
		}
		switch {
		case !uuidText.MatchString(rule.ServiceAccountID):
			return fmt.Errorf("Rule %d: choose a service account", i+1)
		case rule.Role != "" && roleRank(rule.Role) == 0:
			return fmt.Errorf("Rule %d: the role cap is viewer, operator or admin", i+1)
		case in.Kind == "generic" && rule.Subject == "" && len(rule.Conditions) == 0:
			return fmt.Errorf("Rule %d: name the subject or add a claim condition", i+1)
		case in.Kind == "github" && rule.Repository == "" && rule.RepositoryID == "":
			return fmt.Errorf("Rule %d: name the repository or give its ID", i+1)
		case in.Kind == "gitlab" && rule.Repository == "" && rule.ProjectID == "":
			return fmt.Errorf("Rule %d: name the project or give its ID", i+1)
		case in.Kind == "generic" && (rule.Repository != "" || len(rule.Refs) > 0 || len(rule.Environments) > 0):
			return fmt.Errorf("Rule %d: repository, refs and environments apply to GitHub and GitLab issuers", i+1)
		case len(rule.Conditions) > 5:
			return fmt.Errorf("Rule %d: use at most 5 conditions", i+1)
		}
		for j, c := range rule.Conditions {
			if !claimPath.MatchString(c.Claim) || (c.Op != "equals" && c.Op != "contains" && c.Op != "present") {
				return fmt.Errorf("Rule %d, condition %d: name a claim and use equals, contains or present", i+1, j+1)
			}
		}
	}
	return nil
}

// validateIDs checks a rule's immutable IDs: decimal numbers, and only
// the ones the issuer's kind carries.
func (rule *JWTRule) validateIDs(kind string) error {
	ids := []*string{&rule.RepositoryID, &rule.RepositoryOwnerID, &rule.ProjectID, &rule.NamespaceID}
	for _, id := range ids {
		*id = strings.TrimSpace(*id)
		if *id == "" {
			continue
		}
		if len(*id) > 20 || strings.Trim(*id, "0123456789") != "" {
			return errors.New("IDs are numbers")
		}
	}
	switch {
	case kind != "github" && (rule.RepositoryID != "" || rule.RepositoryOwnerID != ""):
		return errors.New("repository and owner IDs apply to GitHub issuers")
	case kind != "gitlab" && (rule.ProjectID != "" || rule.NamespaceID != ""):
		return errors.New("project and namespace IDs apply to GitLab issuers")
	}
	return nil
}

// trustedURL accepts https URLs, and http on the loopback for testing.
func trustedURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return u.Scheme == "http" && (host == "localhost" || (ip != nil && ip.IsLoopback()))
}

// fetchTransport refuses any request that is not https, except http to
// the loopback (for testing), whatever redirect led to it.
type fetchTransport struct{ base http.RoundTripper }

func (t fetchTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u := *r.URL
	u.RawQuery, u.Fragment = "", ""
	if !trustedURL(u.String()) {
		return nil, errors.New("identity metadata and keys are fetched over https only")
	}
	return t.base.RoundTrip(r)
}

// sameHostRedirect follows a redirect only to the same host, never from
// https down to http.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	first := via[0].URL
	switch {
	case len(via) >= 3:
		return errors.New("too many redirects")
	case !strings.EqualFold(req.URL.Hostname(), first.Hostname()):
		return fmt.Errorf("refused a redirect to another host (%s)", req.URL.Hostname())
	case req.URL.Scheme != "https" && (first.Scheme == "https" || req.URL.Scheme != first.Scheme):
		return errors.New("refused a redirect away from https")
	}
	return nil
}

// metadataClient fetches SAML metadata, discovery documents and JWKS:
// https only, and redirects only within the same host.
func metadataClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: fetchTransport{http.DefaultTransport}, CheckRedirect: sameHostRedirect}
}

const issuerColumns = `id,name,kind,issuer,audience,jwks_url,keys,algorithms,max_minutes,exchange_minutes,rules,enabled,last_used,last_error,version,created_by`

func scanIssuer(row pgx.Row) (JWTIssuer, error) {
	var i JWTIssuer
	var rules []byte
	err := row.Scan(&i.ID, &i.Name, &i.Kind, &i.Issuer, &i.Audience, &i.JWKSURL, &i.Keys, &i.Algorithms, &i.MaxMinutes, &i.ExchangeMinutes, &rules, &i.Enabled, &i.LastUsed, &i.LastError, &i.Version, &i.CreatedBy)
	_ = json.Unmarshal(rules, &i.Rules)
	return i, err
}

func (m *Module) issuers(ctx context.Context) ([]JWTIssuer, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+issuerColumns+` FROM auth_jwt_issuers ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JWTIssuer{}
	for rows.Next() {
		i, err := scanIssuer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	rows.Close()
	names := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,username FROM users WHERE kind='service'`); err == nil {
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				names[id] = name
			}
		}
		rows.Close()
	}
	for i := range out {
		for j := range out[i].Rules {
			out[i].Rules[j].ServiceAccount = names[out[i].Rules[j].ServiceAccountID]
		}
	}
	return out, nil
}

func (m *Module) listIssuers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.issuers(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load trusted issuers")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveIssuer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in JWTIssuer
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	// The audience must not be one WeManageIt's sign-in providers use, so
	// sign-in ID tokens can never be replayed as API credentials.
	var clash bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_providers WHERE client_id=$1)`, in.Audience).Scan(&clash)
	if clash {
		platform.Error(w, 400, "That audience is a sign-in provider's client ID; use a value only these tokens carry")
		return
	}
	for i := range in.Rules {
		rule := &in.Rules[i]
		var role string
		if m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND kind='service'`, rule.ServiceAccountID).Scan(&role) != nil {
			platform.Error(w, 400, fmt.Sprintf("Rule %d: choose a service account", i+1))
			return
		}
		// A rule without a cap is pinned to the account's role now, so
		// raising the account later does not raise what its tokens may do.
		if rule.Role == "" || roleRank(rule.Role) > roleRank(role) {
			rule.Role = role
		}
		// Trusting outside tokens as an administrator account hands out
		// administrator API access: a super administrator decides that.
		if rule.Role == "admin" && (delegated(r) || !m.isSuperAdmin(ctx, platform.CurrentUser(r).ID)) {
			platform.Error(w, 403, fmt.Sprintf("Rule %d: only super administrators trust tokens as an administrator service account; cap the rule's role below administrator", i+1))
			return
		}
	}
	rules, _ := json.Marshal(in.Rules)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the issuer")
		return
	}
	defer tx.Rollback(ctx)
	id := r.PathValue("id")
	var before any
	action := "iam.issuer.update"
	if id == "" {
		id, action = platform.ID(), "iam.issuer.create"
		_, err = tx.Exec(ctx, `INSERT INTO auth_jwt_issuers(id,name,kind,issuer,audience,jwks_url,keys,algorithms,max_minutes,exchange_minutes,rules,enabled,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			id, in.Name, in.Kind, in.Issuer, in.Audience, in.JWKSURL, in.Keys, in.Algorithms, in.MaxMinutes, in.ExchangeMinutes, rules, in.Enabled, platform.CurrentUser(r).Username)
	} else {
		var old JWTIssuer
		old, err = scanIssuer(tx.QueryRow(ctx, `SELECT `+issuerColumns+` FROM auth_jwt_issuers WHERE id::text=$1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "Issuer not found")
			return
		}
		if err == nil && old.Version != in.Version {
			platform.Error(w, 409, "The issuer changed; reload and try again")
			return
		}
		before = old
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE auth_jwt_issuers SET name=$2,kind=$3,issuer=$4,audience=$5,jwks_url=$6,keys=$7,algorithms=$8,max_minutes=$9,exchange_minutes=$10,rules=$11,enabled=$12,version=version+1 WHERE id::text=$1`,
				id, in.Name, in.Kind, in.Issuer, in.Audience, in.JWKSURL, in.Keys, in.Algorithms, in.MaxMinutes, in.ExchangeMinutes, rules, in.Enabled)
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "auth_jwt_issuers_name") {
			platform.Error(w, 409, "Another issuer has that name")
			return
		}
		platform.Error(w, 500, "Could not save the issuer")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, action, id, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the issuer")
		return
	}
	m.forgetKeys(id)
	list, _ := m.issuers(ctx)
	for _, i := range list {
		if i.ID == id {
			platform.JSON(w, 200, i)
			return
		}
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeIssuer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the issuer")
		return
	}
	defer tx.Rollback(ctx)
	var name string
	if err = tx.QueryRow(ctx, `DELETE FROM auth_jwt_issuers WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name); err != nil {
		platform.Error(w, 404, "Issuer not found")
		return
	}
	// Keys exchanged from its tokens end with it.
	if _, err = tx.Exec(ctx, `DELETE FROM auth_api_keys WHERE source='federation:'||$1`, r.PathValue("id")); err == nil {
		err = platform.AuditTx(ctx, tx, r, "iam.issuer.remove", r.PathValue("id"), "success", map[string]string{"name": name}, nil)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the issuer")
		return
	}
	m.forgetKeys(r.PathValue("id"))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Revocation refuses tokens by ID (jti) or subject until a time.
type Revocation struct {
	ID        string    `json:"id"`
	JTI       string    `json:"jti"`
	Subject   string    `json:"subject"`
	Until     time.Time `json:"until"`
	Reason    string    `json:"reason"`
	RevokedBy string    `json:"revokedBy"`
	RevokedAt time.Time `json:"revokedAt"`
}

func (m *Module) revocations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,jti,subject,until,reason,revoked_by,revoked_at FROM auth_jwt_revocations WHERE issuer_id::text=$1 AND until>now() ORDER BY revoked_at DESC`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load revocations")
		return
	}
	defer rows.Close()
	out := []Revocation{}
	for rows.Next() {
		var v Revocation
		if rows.Scan(&v.ID, &v.JTI, &v.Subject, &v.Until, &v.Reason, &v.RevokedBy, &v.RevokedAt) == nil {
			out = append(out, v)
		}
	}
	platform.JSON(w, 200, out)
}

// revoke refuses a token or every token of a subject, and removes keys
// exchanged from them.
func (m *Module) revoke(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in Revocation
	if !platform.Decode(w, r, &in) {
		return
	}
	in.JTI, in.Subject = strings.TrimSpace(in.JTI), strings.TrimSpace(in.Subject)
	if (in.JTI == "") == (in.Subject == "") || len(in.JTI) > 256 || len(in.Subject) > 512 || len(in.Reason) > 300 {
		platform.Error(w, 400, "Revoke one token (jti) or one subject, with a reason of up to 300 characters")
		return
	}
	if in.Until.IsZero() {
		in.Until = time.Now().Add(24 * time.Hour)
	}
	if !in.Until.After(time.Now()) || in.Until.After(time.Now().Add(366*24*time.Hour)) {
		platform.Error(w, 400, "Revoke until a time within a year")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not revoke")
		return
	}
	defer tx.Rollback(ctx)
	issuer := r.PathValue("id")
	in.ID = platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO auth_jwt_revocations(id,issuer_id,jti,subject,until,reason,revoked_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, in.ID, issuer, in.JTI, in.Subject, in.Until, in.Reason, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 404, "Issuer not found")
		return
	}
	var removed int64
	if in.Subject != "" {
		tag, err2 := tx.Exec(ctx, `DELETE FROM auth_api_keys WHERE source='federation:'||$1 AND subject=$2`, issuer, in.Subject)
		err, removed = err2, tag.RowsAffected()
	} else {
		tag, err2 := tx.Exec(ctx, `DELETE FROM auth_api_keys WHERE source='federation:'||$1 AND name=$2`, issuer, "Federated "+in.JTI)
		err, removed = err2, tag.RowsAffected()
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "iam.issuer.revoke", issuer, "success", nil, map[string]any{"jti": in.JTI, "subject": in.Subject, "until": in.Until, "reason": in.Reason, "keysRemoved": removed})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not revoke")
		return
	}
	platform.JSON(w, 200, in)
}

// keyCache holds fetched key sets for an hour.
type keyCache struct {
	mu      sync.Mutex
	sets    map[string]cachedKeys
	fetcher *http.Client
}

type cachedKeys struct {
	set     jose.JSONWebKeySet
	fetched time.Time
	tried   time.Time
	// err is the last failed fetch's, answered until the next try.
	err error
}

func (m *Module) forgetKeys(issuer string) {
	m.jwks.mu.Lock()
	delete(m.jwks.sets, issuer)
	m.jwks.mu.Unlock()
}

// keysFor returns an issuer's keys, fetching them when the cache is old
// or the token names a key it does not have (rotation), at most once a
// minute.
func (m *Module) keysFor(ctx context.Context, i JWTIssuer, kid string) (jose.JSONWebKeySet, error) {
	if i.Keys != "" {
		var set jose.JSONWebKeySet
		err := json.Unmarshal([]byte(i.Keys), &set)
		return set, err
	}
	m.jwks.mu.Lock()
	if m.jwks.sets == nil {
		m.jwks.sets = map[string]cachedKeys{}
	}
	c, ok := m.jwks.sets[i.ID]
	m.jwks.mu.Unlock()
	stale := !ok || time.Since(c.fetched) > time.Hour || (kid != "" && len(c.set.Key(kid)) == 0)
	if !stale {
		return c.set, nil
	}
	// The once-a-minute backoff holds whether or not keys are cached, so
	// a failing issuer or unknown key IDs never fetch for every token.
	if ok && time.Since(c.tried) < time.Minute {
		if len(c.set.Keys) > 0 {
			return c.set, nil
		}
		return c.set, c.err
	}
	// Concurrent misses for one issuer share a single fetch.
	v, err := keyFlights.do(i.ID, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		return m.fetchKeys(fctx, i)
	})
	set, _ := v.(jose.JSONWebKeySet)
	m.jwks.mu.Lock()
	defer m.jwks.mu.Unlock()
	if err != nil {
		c.tried, c.err = time.Now(), err
		m.jwks.sets[i.ID] = c
		if len(c.set.Keys) > 0 {
			return c.set, nil
		}
		return c.set, err
	}
	m.jwks.sets[i.ID] = cachedKeys{set: set, fetched: time.Now(), tried: time.Now()}
	return set, nil
}

func (m *Module) fetchKeys(ctx context.Context, i JWTIssuer) (jose.JSONWebKeySet, error) {
	client := m.jwks.fetcher
	if client == nil {
		client = metadataClient(10 * time.Second)
	}
	get := func(raw string, out any) error {
		req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("%s answered %s", raw, res.Status)
		}
		return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
	}
	jwksURL := i.JWKSURL
	if jwksURL == "" {
		var discovery struct {
			Issuer  string `json:"issuer"`
			JWKSURI string `json:"jwks_uri"`
		}
		if err := get(i.Issuer+"/.well-known/openid-configuration", &discovery); err != nil {
			return jose.JSONWebKeySet{}, err
		}
		if strings.TrimRight(discovery.Issuer, "/") != i.Issuer || !trustedURL(discovery.JWKSURI) {
			return jose.JSONWebKeySet{}, errors.New("the discovery document names another issuer or an untrusted key set")
		}
		jwksURL = discovery.JWKSURI
	}
	var set jose.JSONWebKeySet
	err := get(jwksURL, &set)
	return set, err
}

// Verified is a token accepted for a service account.
type Verified struct {
	Issuer  JWTIssuer
	Rule    int
	User    platform.User
	Subject string
	JTI     string
	Expiry  time.Time
	Claims  map[string]any
}

var errJWT = errors.New("The token is not trusted")

// verifyJWT checks a token against every enabled issuer that names its
// iss, and maps it to a service account.
// Concurrent checks of one token share a single verification.
func (m *Module) verifyJWT(ctx context.Context, token string) (Verified, error) {
	v, err := jwtFlights.do(digest(token), func() (any, error) {
		vctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return m.verifyJWTOnce(vctx, token)
	})
	out, _ := v.(Verified)
	return out, err
}

func (m *Module) verifyJWTOnce(ctx context.Context, token string) (Verified, error) {
	var unverified struct {
		Issuer string `json:"iss"`
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Verified{}, errJWT
	}
	if payload, err := jose.ParseSignedCompact(token, joseAlgorithms(JWTAlgorithms)); err != nil || json.Unmarshal(payload.UnsafePayloadWithoutVerification(), &unverified) != nil {
		return Verified{}, errJWT
	}
	rows, err := m.DB.Query(ctx, `SELECT `+issuerColumns+` FROM auth_jwt_issuers WHERE enabled AND issuer=$1`, strings.TrimRight(unverified.Issuer, "/"))
	if err != nil {
		return Verified{}, err
	}
	list := []JWTIssuer{}
	for rows.Next() {
		if i, err := scanIssuer(rows); err == nil {
			list = append(list, i)
		}
	}
	rows.Close()
	last := errJWT
	for _, i := range list {
		v, err := m.verifyWith(ctx, i, token)
		if err == nil {
			issuerErrors.clear(i.ID)
			_, _ = m.DB.Exec(ctx, `UPDATE auth_jwt_issuers SET last_used=now(),last_error='' WHERE id=$1 AND (last_used IS NULL OR last_used<now()-interval '1 minute' OR last_error<>'')`, i.ID)
			return v, nil
		}
		last = err
		// Written when it changes and at most once a minute, so untrusted
		// tokens cannot turn into a stream of writes.
		if msg := keepWords(err.Error(), 300); issuerErrors.shouldWrite(i.ID, msg) {
			_, _ = m.DB.Exec(ctx, `UPDATE auth_jwt_issuers SET last_error=$2 WHERE id=$1 AND last_error<>$2`, i.ID, msg)
		}
	}
	return Verified{}, last
}

func keepWords(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func joseAlgorithms(names []string) []jose.SignatureAlgorithm {
	out := make([]jose.SignatureAlgorithm, 0, len(names))
	for _, n := range names {
		out = append(out, jose.SignatureAlgorithm(n))
	}
	return out
}

func (m *Module) verifyWith(ctx context.Context, i JWTIssuer, token string) (Verified, error) {
	parsed, err := jwt.ParseSigned(token, joseAlgorithms(i.Algorithms))
	if err != nil {
		return Verified{}, errors.New("the token is malformed or uses an algorithm this issuer does not allow")
	}
	kid := ""
	if len(parsed.Headers) > 0 {
		kid = parsed.Headers[0].KeyID
	}
	set, err := m.keysFor(ctx, i, kid)
	if err != nil {
		return Verified{}, fmt.Errorf("the issuer's keys are unavailable: %w", err)
	}
	keys := set.Keys
	if kid != "" {
		keys = set.Key(kid)
	}
	var std jwt.Claims
	claims := map[string]any{}
	verified := false
	for _, k := range keys {
		if parsed.Claims(k.Public(), &std, &claims) == nil {
			verified = true
			break
		}
	}
	if !verified {
		return Verified{}, errors.New("the signature does not match the issuer's keys")
	}
	now := time.Now()
	if err = std.ValidateWithLeeway(jwt.Expected{Issuer: i.Issuer, AnyAudience: jwt.Audience{i.Audience}, Time: now}, time.Minute); err != nil {
		return Verified{}, fmt.Errorf("the token's claims are not acceptable: %w", err)
	}
	switch {
	case std.Expiry == nil || std.IssuedAt == nil:
		return Verified{}, errors.New("the token needs exp and iat")
	case std.Expiry.Time().Sub(std.IssuedAt.Time()) > time.Duration(i.MaxMinutes)*time.Minute+time.Minute,
		std.Expiry.Time().Sub(now) > time.Duration(i.MaxMinutes)*time.Minute+time.Minute:
		return Verified{}, fmt.Errorf("the token lives longer than %d minutes", i.MaxMinutes)
	case claims["nonce"] != nil:
		return Verified{}, errors.New("sign-in ID tokens are not API credentials")
	}
	var revoked bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_jwt_revocations WHERE issuer_id=$1 AND until>now() AND ((jti<>'' AND jti=$2) OR (subject<>'' AND subject=$3)))`, i.ID, std.ID, std.Subject).Scan(&revoked)
	if revoked {
		return Verified{}, errors.New("the token was revoked")
	}
	for n, rule := range i.Rules {
		if reason := matchRule(i.Kind, rule, std.Subject, claims); reason != "" {
			continue
		}
		var u platform.User
		err := m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id::text=$1 AND kind='service' AND status='active' AND (expires_at IS NULL OR expires_at>now())`, rule.ServiceAccountID).Scan(&u.ID, &u.Username, &u.Role)
		if err != nil {
			return Verified{}, errors.New("the service account is suspended, expired or gone")
		}
		if rule.Role != "" && roleRank(rule.Role) < roleRank(u.Role) {
			u.Role = rule.Role
		}
		return Verified{Issuer: i, Rule: n, User: u, Subject: std.Subject, JTI: std.ID, Expiry: std.Expiry.Time(), Claims: claims}, nil
	}
	return Verified{}, errors.New("no rule admits this token")
}

// matchRule says why a rule does not admit a token, or "" when it does.
func matchRule(kind string, rule JWTRule, subject string, claims map[string]any) string {
	switch {
	case rule.Subject == "":
	case strings.HasSuffix(rule.Subject, "*"):
		if !strings.HasPrefix(subject, strings.TrimSuffix(rule.Subject, "*")) {
			return "subject"
		}
	case rule.Subject != subject:
		return "subject"
	}
	if ok, problem := matchConditions(rule.Conditions, claims); !ok {
		if problem != "" {
			return problem
		}
		return "conditions"
	}
	str := func(name string) string { s, _ := claims[name].(string); return s }
	switch kind {
	case "github":
		switch {
		case rule.Repository == "" && rule.RepositoryID == "":
			return "repository"
		case rule.Repository != "" && str("repository") != rule.Repository:
			return "repository"
		case !idMatches(rule.RepositoryID, claims["repository_id"]):
			return "repository_id"
		case !idMatches(rule.RepositoryOwnerID, claims["repository_owner_id"]):
			return "repository_owner_id"
		}
		if !rule.AllowPullRequests && (str("event_name") == "pull_request" || str("event_name") == "pull_request_target") {
			return "pull requests are not admitted"
		}
		if !refMatches(rule.Refs, str("ref")) {
			return "ref"
		}
	case "gitlab":
		switch {
		case rule.Repository == "" && rule.ProjectID == "":
			return "repository"
		case rule.Repository != "" && str("project_path") != rule.Repository:
			return "repository"
		case !idMatches(rule.ProjectID, claims["project_id"]):
			return "project_id"
		case !idMatches(rule.NamespaceID, claims["namespace_id"]):
			return "namespace_id"
		}
		if !rule.AllowPullRequests && str("pipeline_source") == "merge_request_event" {
			return "merge requests are not admitted"
		}
		if rule.RequireProtectedRef && str("ref_protected") != "true" {
			return "the ref is not protected"
		}
		full := str("ref")
		switch str("ref_type") {
		case "branch":
			full = "refs/heads/" + full
		case "tag":
			full = "refs/tags/" + full
		}
		if !refMatches(rule.Refs, full) {
			return "ref"
		}
	}
	if len(rule.Environments) > 0 && !slices.Contains(rule.Environments, str("environment")) {
		return "environment"
	}
	return ""
}

// idMatches says whether a numeric ID claim (a string, or a JSON number)
// equals want; an empty want admits any.
func idMatches(want string, claim any) bool {
	if want == "" {
		return true
	}
	switch v := claim.(type) {
	case string:
		return v == want
	case float64:
		return v >= 0 && v == float64(int64(v)) && strconv.FormatInt(int64(v), 10) == want
	case json.Number:
		return v.String() == want
	}
	return false
}

// refMatches matches a full ref against patterns where * stays within a
// path segment; no patterns admit any ref.
func refMatches(patterns []string, ref string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, p := range patterns {
		if ok, err := path.Match(p, ref); err == nil && ok {
			return true
		}
	}
	return false
}

// TokenTest is the outcome of checking a token without using it.
type TokenTest struct {
	OK             bool           `json:"ok"`
	Error          string         `json:"error"`
	ServiceAccount string         `json:"serviceAccount"`
	Role           string         `json:"role"`
	Rule           int            `json:"rule"`
	Subject        string         `json:"subject"`
	Claims         map[string]any `json:"claims"`
}

func (m *Module) testIssuer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	i, err := scanIssuer(m.DB.QueryRow(r.Context(), `SELECT `+issuerColumns+` FROM auth_jwt_issuers WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Issuer not found")
		return
	}
	v, err := m.verifyWith(r.Context(), i, strings.TrimSpace(in.Token))
	out := TokenTest{OK: err == nil, Rule: -1}
	if err != nil {
		out.Error = err.Error()
	} else {
		out.ServiceAccount, out.Role, out.Rule, out.Subject = v.User.Username, v.User.Role, v.Rule+1, v.Subject
		out.Claims, _ = platform.Redact(v.Claims).(map[string]any)
	}
	platform.Audit(m.DB, r, "iam.issuer.test", i.ID, map[bool]string{true: "admitted", false: "refused"}[out.OK])
	platform.JSON(w, 200, out)
}

// ExchangeInput trades a CI token for a short-lived key.
type ExchangeInput struct {
	Token   string `json:"token"`
	Minutes int    `json:"minutes"`
}

// exchange trades a trusted CI token, once, for a key that lasts at most
// the issuer's exchange time and the token's own lifetime.
func (m *Module) exchange(w http.ResponseWriter, r *http.Request) {
	if m.limited("federation:" + m.limitKey(r)) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	var in ExchangeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	v, err := m.verifyJWT(ctx, strings.TrimSpace(in.Token))
	if err != nil {
		platform.Audit(m.DB, r, "auth.federation", "token", "refused: "+keepWords(err.Error(), 200))
		platform.Error(w, 401, "The token is not trusted")
		return
	}
	if v.JTI == "" {
		platform.Error(w, 401, "The token needs a jti to be exchanged")
		return
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO auth_jwt_used(issuer_id,jti,expires_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, v.Issuer.ID, v.JTI, v.Expiry)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Audit(m.DB, r, "auth.federation", v.User.ID, "refused: token "+v.JTI+" was already used")
		platform.Error(w, 401, "This token was already exchanged")
		return
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM auth_jwt_used WHERE expires_at<now()-interval '1 hour'`)
	minutes := v.Issuer.ExchangeMinutes
	if in.Minutes > 0 && in.Minutes < minutes {
		minutes = in.Minutes
	}
	expires := time.Now().Add(time.Duration(minutes) * time.Minute)
	if v.Expiry.Before(expires) {
		expires = v.Expiry
	}
	key, err := m.issueKey(ctx, nil, v.User.ID, "Federated "+v.JTI, v.User.Role, "workload", "federation:"+v.Issuer.ID, expires, nil)
	if err == nil {
		_, err = m.DB.Exec(ctx, `UPDATE auth_api_keys SET subject=$2,created_by=$3 WHERE id::text=$1`, key.ID, v.Subject, "federation:"+v.Issuer.Name)
	}
	if err != nil {
		platform.Error(w, 500, "Could not issue a key")
		return
	}
	r = r.WithContext(platform.WithUser(ctx, v.User))
	platform.Audit(m.DB, r, "auth.federation", v.User.ID, "exchanged "+v.Issuer.Name+" token for "+v.Subject+" until "+expires.UTC().Format(time.RFC3339))
	platform.JSON(w, 200, map[string]any{"key": key.Key, "expiresAt": expires, "serviceAccount": v.User.Username, "role": v.User.Role})
}

// protectJWT authenticates a request bearing a trusted JWT.
// Each address may present a bounded number of tokens a minute, and is
// refused for the rest of the minute after repeated untrusted ones.
func (m *Module) protectJWT(next http.Handler, w http.ResponseWriter, r *http.Request, token string) {
	ip := clientAddress(r)
	if jwtFailures.blocked(ip) || !jwtRequests.allow(ip) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many token requests. Try again in a minute.")
		return
	}
	v, err := m.verifyJWT(r.Context(), token)
	if err != nil {
		jwtFailures.allow(ip)
		platform.Error(w, 401, "The token is not trusted")
		return
	}
	ctx := platform.WithUser(r.Context(), v.User)
	// Its role may be capped by the rule: permissions do not raise it.
	ctx = context.WithValue(ctx, keyCapped{}, true)
	_, _ = m.DB.Exec(ctx, `UPDATE users SET last_seen_at=now() WHERE id::text=$1 AND (last_seen_at IS NULL OR last_seen_at<now()-interval '1 minute')`, v.User.ID)
	next.ServeHTTP(w, r.WithContext(ctx))
}
