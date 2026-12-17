package ai

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// AI clients (AI2, docs/MCP.md): scoped AI keys and OAuth grants that let
// an AI tool reach the MCP endpoint as one person. A client never holds
// more than its person: it acts with their own rights, the permission
// engine decides each tool, and its tier (read, propose, act) and scopes
// narrow it further. Keys and tokens are stored as SHA-256 digests only;
// a key is shown once, when it is made.

// RightConnect lets a person make AI keys and approve OAuth clients for
// themselves.
const RightConnect = "ai.connect"

// Tiers, in order.
var tierOrder = []string{"read", "propose", "act"}

// TierRank orders tiers: read 1, propose 2, act 3, anything else 0.
func TierRank(t string) int { return slices.Index(tierOrder, t) + 1 }

// schemaV3 is AI2: access settings, AI keys, OAuth clients, requests,
// codes, grants and tokens, and the propose and act requests that wait for
// a person's Approval.
const schemaV3 = `
CREATE TABLE ai_access_settings(
 tenant_id bigint PRIMARY KEY DEFAULT ` + tenantDefault + `,
 oauth_enabled boolean NOT NULL DEFAULT true, registration boolean NOT NULL DEFAULT true, metadata_clients boolean NOT NULL DEFAULT true,
 access_minutes integer NOT NULL DEFAULT 15 CHECK(access_minutes BETWEEN 5 AND 60),
 grant_days integer NOT NULL DEFAULT 90 CHECK(grant_days BETWEEN 1 AND 365),
 key_max_days integer NOT NULL DEFAULT 90 CHECK(key_max_days BETWEEN 1 AND 365),
 client_rate integer NOT NULL DEFAULT 60 CHECK(client_rate BETWEEN 1 AND 6000),
 user_rate integer NOT NULL DEFAULT 120 CHECK(user_rate BETWEEN 1 AND 6000),
 max_results integer NOT NULL DEFAULT 100 CHECK(max_results BETWEEN 10 AND 500),
 version integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz);
CREATE TABLE ai_access_keys(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 name text NOT NULL, client text NOT NULL DEFAULT '', digest text NOT NULL, hint text NOT NULL DEFAULT '',
 tier text NOT NULL CHECK(tier IN ('read','propose','act')),
 workspaces text[] NOT NULL DEFAULT '{}', domains text[] NOT NULL DEFAULT '{}', ip_allow text[] NOT NULL DEFAULT '{}',
 expires_at timestamptz NOT NULL, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 last_used_at timestamptz, last_ip text NOT NULL DEFAULT '', last_client text NOT NULL DEFAULT '',
 revoked_at timestamptz, revoked_by text NOT NULL DEFAULT '', revoke_reason text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX ai_access_keys_digest ON ai_access_keys(digest);
CREATE TABLE ai_oauth_clients(
 id text PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `,
 kind text NOT NULL CHECK(kind IN ('registered','metadata')), name text NOT NULL, uri text NOT NULL DEFAULT '',
 redirect_uris text[] NOT NULL DEFAULT '{}', software text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), fetched_at timestamptz, last_used_at timestamptz);
CREATE TABLE ai_oauth_requests(
 id text PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, client_id text NOT NULL,
 redirect_uri text NOT NULL, state text NOT NULL DEFAULT '', challenge text NOT NULL, scope text NOT NULL DEFAULT '',
 resource text NOT NULL, expires_at timestamptz NOT NULL, decided_by text NOT NULL DEFAULT '', decided_at timestamptz);
CREATE TABLE ai_oauth_grants(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL, client_id text NOT NULL,
 client_name text NOT NULL, tier text NOT NULL CHECK(tier IN ('read','propose','act')),
 workspaces text[] NOT NULL DEFAULT '{}', domains text[] NOT NULL DEFAULT '{}', resource text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL,
 last_used_at timestamptz, last_ip text NOT NULL DEFAULT '',
 revoked_at timestamptz, revoked_by text NOT NULL DEFAULT '', revoke_reason text NOT NULL DEFAULT '');
CREATE TABLE ai_oauth_codes(
 digest text PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, grant_id uuid NOT NULL,
 client_id text NOT NULL, redirect_uri text NOT NULL, challenge text NOT NULL, resource text NOT NULL,
 expires_at timestamptz NOT NULL, used_at timestamptz);
CREATE TABLE ai_oauth_tokens(
 digest text PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, grant_id uuid NOT NULL,
 kind text NOT NULL CHECK(kind IN ('access','refresh')), expires_at timestamptz NOT NULL, used_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX ai_oauth_tokens_grant ON ai_oauth_tokens(grant_id);
CREATE TABLE ai_requests(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT ` + tenantDefault + `, user_id text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('propose','act')), principal_kind text NOT NULL DEFAULT '', principal_id text NOT NULL DEFAULT '',
 client text NOT NULL DEFAULT '', tool text NOT NULL, node text NOT NULL, title text NOT NULL, summary text NOT NULL DEFAULT '',
 arguments jsonb NOT NULL DEFAULT '{}', approval_id text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'waiting' CHECK(state IN ('waiting','running','done','failed','rejected','expired','cancelled')),
 result jsonb, error text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz);
INSERT INTO module_migrations VALUES('ai',3);`

// schemaV4 hardens AI2 after its security review: a request keeps a
// digest of exactly what the approver was shown and what it was pinned to
// (an item's ID, workspace and version); keys and grants say whether a
// client limited to workspaces may use the tools outside them (Other
// Areas); OAuth clients and pending requests remember the address that
// made them, for per-address caps.
const schemaV4 = `
ALTER TABLE ai_requests ADD COLUMN shown_hash text NOT NULL DEFAULT '', ADD COLUMN pin jsonb NOT NULL DEFAULT '{}';
ALTER TABLE ai_access_keys ADD COLUMN other_areas boolean NOT NULL DEFAULT false;
ALTER TABLE ai_oauth_grants ADD COLUMN other_areas boolean NOT NULL DEFAULT false;
ALTER TABLE ai_oauth_clients ADD COLUMN address text NOT NULL DEFAULT '';
ALTER TABLE ai_oauth_requests ADD COLUMN address text NOT NULL DEFAULT '', ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX ai_oauth_clients_address ON ai_oauth_clients(tenant_id,kind,address);
CREATE INDEX ai_oauth_requests_open ON ai_oauth_requests(tenant_id,address) WHERE decided_at IS NULL;
INSERT INTO module_migrations VALUES('ai',4);`

// AccessSettings are how AI clients may connect.
type AccessSettings struct {
	// OAuthEnabled lets hosted clients connect with OAuth.
	OAuthEnabled bool `json:"oauthEnabled"`
	// Registration allows dynamic client registration (RFC 7591).
	Registration bool `json:"registration"`
	// MetadataClients accepts clients identified by a client metadata
	// document URL.
	MetadataClients bool `json:"metadataClients"`
	// AccessMinutes is an OAuth access token's life (5 to 60).
	AccessMinutes int `json:"accessMinutes"`
	// GrantDays is how long an OAuth grant lasts before the person approves
	// the client again (1 to 365).
	GrantDays int `json:"grantDays"`
	// KeyMaxDays is the longest an AI key may last (1 to 365).
	KeyMaxDays int `json:"keyMaxDays"`
	// ClientRate and UserRate are MCP requests per minute for one key or
	// grant and for one person across their clients.
	ClientRate int `json:"clientRate"`
	UserRate   int `json:"userRate"`
	// MaxResults caps the items one tool result returns.
	MaxResults int    `json:"maxResults"`
	Version    int    `json:"version"`
	UpdatedBy  string `json:"updatedBy"`
}

var defaultAccess = AccessSettings{OAuthEnabled: true, Registration: true, MetadataClients: true, AccessMinutes: 15, GrantDays: 90, KeyMaxDays: 90,
	ClientRate: 60, UserRate: 120, MaxResults: 100, Version: 1}

// Access reads the tenant's access settings; defaults when none were saved.
func (m *Module) Access(ctx context.Context) (AccessSettings, error) {
	s := AccessSettings{}
	err := m.DB.QueryRow(ctx, `SELECT oauth_enabled,registration,metadata_clients,access_minutes,grant_days,key_max_days,client_rate,user_rate,max_results,version,updated_by
 FROM ai_access_settings WHERE tenant_id=$1`, tid(ctx)).Scan(&s.OAuthEnabled, &s.Registration, &s.MetadataClients, &s.AccessMinutes, &s.GrantDays, &s.KeyMaxDays,
		&s.ClientRate, &s.UserRate, &s.MaxResults, &s.Version, &s.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultAccess, nil
	}
	return s, err
}

// secretToken is a new random token with a prefix: 32 random bytes,
// base64url.
func secretToken(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// digestOf is how keys, tokens and codes are stored.
func digestOf(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// closedInTenants refuses the AI client routes inside tenants: the AI area
// stays closed there for now.
func closedInTenants(w http.ResponseWriter, r *http.Request) bool {
	if tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, 403, "The Artificial Intelligence area is not available inside tenants yet")
		return true
	}
	return false
}

// --- Verifying keys and tokens ---

// VerifyToken checks an AI key or OAuth access token for auth (AITokens):
// the person is active, the key or grant live and unexpired, the address
// allowed and, for a token, issued for this server. It never says which
// check failed beyond expired or revoked.
func (m *Module) VerifyToken(r *http.Request, token string) (platform.User, platform.AIPrincipal, int, string) {
	ctx := r.Context()
	var none platform.User
	if tenant.Of(ctx) != tenant.Platform {
		return none, platform.AIPrincipal{}, 403, "AI clients are not available inside tenants yet"
	}
	var u platform.User
	p := platform.AIPrincipal{}
	var ips []string
	var lastUsed *time.Time
	var keyName string
	switch {
	case strings.HasPrefix(token, "wmik_"):
		p.Kind = "key"
		err := m.DB.QueryRow(ctx, `SELECT k.id::text,k.user_id,k.name,k.client,k.tier,k.workspaces,k.domains,k.other_areas,k.ip_allow,k.last_used_at,u.username,u.role
 FROM ai_access_keys k JOIN users u ON u.id::text=k.user_id
 WHERE k.digest=$1 AND k.tenant_id=$2 AND k.revoked_at IS NULL AND k.expires_at>now() AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`,
			digestOf(token), tid(ctx)).Scan(&p.ID, &p.UserID, &keyName, &p.Client, &p.Tier, &p.Workspaces, &p.Domains, &p.OtherAreas, &ips, &lastUsed, &u.Username, &u.Role)
		if err != nil {
			return none, p, 401, "The AI key is expired or revoked"
		}
		if p.Client == "" {
			p.Client = keyName
		}
	case strings.HasPrefix(token, "wmio_"):
		p.Kind = "oauth"
		var resource string
		var clientKind string
		err := m.DB.QueryRow(ctx, `SELECT g.id::text,g.user_id,g.client_name,COALESCE(c.kind,'registered'),g.tier,g.workspaces,g.domains,g.other_areas,g.resource,g.last_used_at,u.username,u.role
 FROM ai_oauth_tokens t JOIN ai_oauth_grants g ON g.id=t.grant_id JOIN users u ON u.id::text=g.user_id LEFT JOIN ai_oauth_clients c ON c.id=g.client_id
 WHERE t.digest=$1 AND t.kind='access' AND t.tenant_id=$2 AND t.expires_at>now() AND g.revoked_at IS NULL AND g.expires_at>now()
 AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`,
			digestOf(token), tid(ctx)).Scan(&p.ID, &p.UserID, &p.Client, &clientKind, &p.Tier, &p.Workspaces, &p.Domains, &p.OtherAreas, &resource, &lastUsed, &u.Username, &u.Role)
		if err != nil {
			return none, p, 401, "The access token is expired or revoked"
		}
		// A client names itself: wherever its name appears (approvals,
		// audit, lists) it says so.
		p.Client = ClientLabel(p.Client, clientKind)
		// A token is good for this server only (RFC 8707 audience).
		if !sameResource(resource, m.Resource(ctx)) {
			return none, p, 401, "The access token was issued for another server"
		}
	default:
		return none, p, 401, "Invalid AI key"
	}
	u.ID = p.UserID
	if p.Workspaces == nil {
		p.Workspaces = []string{}
	}
	if p.Domains == nil {
		p.Domains = []string{}
	}
	ip := platform.ClientIP(r)
	if len(ips) > 0 && !ipAllowed(ip, ips) {
		return none, p, 403, "This AI key is not allowed from this address"
	}
	// Without Use AI and Connect AI Clients the person's clients stop at
	// the next call; nothing is deleted, and they work again once the
	// rights return.
	if msg := m.connectRights(ctx, p.UserID); msg != "" {
		return none, p, 403, "This AI client is paused: " + msg
	}
	// Last use is kept to the minute, with the client and address.
	if lastUsed == nil || time.Since(*lastUsed) > time.Minute {
		if p.Kind == "key" {
			_, _ = m.DB.Exec(ctx, `UPDATE ai_access_keys SET last_used_at=now(),last_ip=$2,last_client=$3 WHERE id::text=$1`, p.ID, clip(ip, 64), clip(r.UserAgent(), 120))
		} else {
			_, _ = m.DB.Exec(ctx, `UPDATE ai_oauth_grants SET last_used_at=now(),last_ip=$2 WHERE id::text=$1`, p.ID, clip(ip, 64))
		}
	}
	return u, p, 0, ""
}

// ipAllowed says an address is inside one of the allowed addresses or
// ranges.
func ipAllowed(ip string, allowed []string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, a := range allowed {
		if pfx, err := netip.ParsePrefix(a); err == nil && pfx.Contains(addr) {
			return true
		}
		if one, err := netip.ParseAddr(a); err == nil && one.Unmap() == addr {
			return true
		}
	}
	return false
}

// cleanIPs validates an allow-list: addresses or CIDR ranges, at most 20.
func cleanIPs(in []string) ([]string, bool) {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, err := netip.ParsePrefix(s); err != nil {
			if _, err := netip.ParseAddr(s); err != nil {
				return nil, false
			}
		}
		out = append(out, s)
	}
	return out, len(out) <= 20
}

// --- Rate limits ---

// limiter keeps a token bucket per key, grant, person and address, in
// memory: a replica that restarts starts with full buckets. A bucket idle
// for a minute is full again, so it is dropped; the map never holds more
// than maxBuckets, dropping the longest idle first.
type limiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

// maxBuckets bounds the limiter's memory.
const maxBuckets = 50000

func (l *limiter) allow(key string, perMinute int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = map[string]*bucket{}
	}
	b, ok := l.buckets[key]
	if !ok {
		if now.Sub(l.swept) > time.Minute || len(l.buckets) >= maxBuckets {
			l.sweep(now)
		}
		b = &bucket{tokens: float64(perMinute), at: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.at).Minutes() * float64(perMinute)
	if b.tokens > float64(perMinute) {
		b.tokens = float64(perMinute)
	}
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweep drops buckets idle for a minute (full again, so nothing is lost)
// and, while the map is still too big, the longest idle ones.
func (l *limiter) sweep(now time.Time) {
	l.swept = now
	for k, b := range l.buckets {
		if now.Sub(b.at) >= time.Minute {
			delete(l.buckets, k)
		}
	}
	if len(l.buckets) < maxBuckets {
		return
	}
	type idle struct {
		key string
		at  time.Time
	}
	all := make([]idle, 0, len(l.buckets))
	for k, b := range l.buckets {
		all = append(all, idle{k, b.at})
	}
	slices.SortFunc(all, func(a, b idle) int { return a.at.Compare(b.at) })
	for _, x := range all[:len(all)-maxBuckets*9/10] {
		delete(l.buckets, x.key)
	}
}

// size is how many buckets the limiter holds.
func (l *limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// addressKey is a rate limit key for an address: its /64 for IPv6, so one
// subscriber cannot spread over its whole network.
func addressKey(prefix string, r *http.Request) string {
	return prefix + ":" + platform.AddressBucket(platform.ClientIP(r))
}

// ErrRateLimited is a client or person over their rate.
var ErrRateLimited = errors.New("too many MCP requests: wait a minute and try again")

// AllowCall counts one MCP request against the client (when it is an AI
// client) and the person; ErrRateLimited when either is over its rate.
func (m *Module) AllowCall(ctx context.Context, p *platform.AIPrincipal, userID string) error {
	s, err := m.Access(ctx)
	if err != nil {
		return errors.New("the AI access settings could not be read")
	}
	now := m.now()
	if p != nil && !m.calls.allow(p.Kind+":"+p.ID, s.ClientRate, now) {
		return ErrRateLimited
	}
	if userID != "" && !m.calls.allow("user:"+userID, s.UserRate, now) {
		return ErrRateLimited
	}
	return nil
}

// AuditCall records one MCP tool call by an AI client, or a refused one:
// the tool, the client, its tier and the outcome, never arguments or what
// the tool returned.
func (m *Module) AuditCall(r *http.Request, p platform.AIPrincipal, tool, outcome, reason string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()
	// The tool is the resource: details redact values that start "wmi_".
	_ = platform.AuditTx(ctx, m.DB, r, "ai.mcp.call", "ai/mcp/"+tool, outcome, nil,
		map[string]any{"client": p.Client, "clientKind": p.Kind, "clientId": p.ID, "tier": p.Tier, "reason": clip(reason, 300)})
}

// --- HTTP: keys, grants and settings ---

// AccessKey is an AI key as pages show it: never the key.
type AccessKey struct {
	ID         string     `json:"id"`
	UserID     string     `json:"userId"`
	Username   string     `json:"username,omitempty"`
	Name       string     `json:"name"`
	Client     string     `json:"client"`
	Hint       string     `json:"hint"`
	Tier       string     `json:"tier"`
	Workspaces []string   `json:"workspaces"`
	Domains    []string   `json:"domains"`
	OtherAreas bool       `json:"otherAreas"`
	IPAllow    []string   `json:"ipAllow"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	LastIP     string     `json:"lastIp"`
	LastClient string     `json:"lastClient"`
	// State is active, expired or revoked.
	State        string `json:"state"`
	RevokedBy    string `json:"revokedBy,omitempty"`
	RevokeReason string `json:"revokeReason,omitempty"`
}

// Grant is an OAuth client a person approved, as pages show it.
type Grant struct {
	ID       string `json:"id"`
	UserID   string `json:"userId"`
	Username string `json:"username,omitempty"`
	ClientID string `json:"clientId"`
	// Client is the name the client chose for itself (ClientNamed), or
	// the host of its metadata document.
	Client string `json:"client"`
	// ClientKind is registered or metadata; ClientNamed says the name was
	// chosen by the client, not checked by anyone.
	ClientKind   string     `json:"clientKind"`
	ClientNamed  bool       `json:"clientNamed"`
	Tier         string     `json:"tier"`
	Workspaces   []string   `json:"workspaces"`
	Domains      []string   `json:"domains"`
	OtherAreas   bool       `json:"otherAreas"`
	CreatedAt    time.Time  `json:"createdAt"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt"`
	LastIP       string     `json:"lastIp"`
	State        string     `json:"state"`
	RevokedBy    string     `json:"revokedBy,omitempty"`
	RevokeReason string     `json:"revokeReason,omitempty"`
}

// AccessView is the Tools and Access page and My AI's connected clients.
type AccessView struct {
	Keys   []AccessKey `json:"keys"`
	Grants []Grant     `json:"grants"`
	// Clients are the registered and metadata OAuth clients, for
	// administrators (all=1) only.
	Clients []OAuthClientView `json:"clients"`
	// Paused says the caller's clients stop at their next call: they lack
	// Use AI or Connect AI Clients. Nothing is deleted.
	Paused bool `json:"paused"`
	// All says the lists hold everyone's (administrators, all=1).
	All bool `json:"all"`
	// CanConnect says the caller may make keys and approve clients;
	// CanAct that they may give a client the act tier.
	CanConnect bool `json:"canConnect"`
	CanAct     bool `json:"canAct"`
	// ActEnabled is the policy's act tier; KillSwitch the kill switch.
	ActEnabled bool           `json:"actEnabled"`
	KillSwitch bool           `json:"killSwitch"`
	Settings   AccessSettings `json:"settings"`
	CanEdit    bool           `json:"canEdit"`
	// Endpoint is the MCP address clients use; Issuer the OAuth issuer.
	Endpoint string `json:"endpoint"`
	Issuer   string `json:"issuer"`
}

func keyState(revoked *time.Time, expires time.Time, now time.Time) string {
	switch {
	case revoked != nil:
		return "revoked"
	case !expires.After(now):
		return "expired"
	}
	return "active"
}

func (m *Module) accessView(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	all := r.URL.Query().Get("all") == "1"
	if all && !realAdmin(r) {
		platform.Error(w, 403, "Only administrators see everyone's AI clients")
		return
	}
	v := AccessView{Keys: []AccessKey{}, Grants: []Grant{}, Clients: []OAuthClientView{}, All: all, CanEdit: realAdmin(r), Endpoint: m.Resource(ctx), Issuer: m.Issuer(ctx)}
	var err error
	if v.Settings, err = m.Access(ctx); err != nil {
		platform.Error(w, 500, "Could not read the AI access settings")
		return
	}
	pol, err := m.policy(ctx, nil)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	v.ActEnabled, v.KillSwitch = pol.ActEnabled, pol.KillSwitch
	v.CanConnect = m.HasRight != nil && m.HasRight(ctx, u.ID, RightUse) && m.HasRight(ctx, u.ID, RightConnect)
	v.CanAct = v.CanConnect && m.HasRight(ctx, u.ID, RightAct)
	v.Paused = m.connectRights(ctx, u.ID) != ""
	who := ""
	if !all {
		who = u.ID
	}
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT k.id::text,k.user_id,COALESCE(u.username,''),k.name,k.client,k.hint,k.tier,k.workspaces,k.domains,k.other_areas,k.ip_allow,k.expires_at,k.created_at,
 k.last_used_at,k.last_ip,k.last_client,k.revoked_at,k.revoked_by,k.revoke_reason
 FROM ai_access_keys k LEFT JOIN users u ON u.id::text=k.user_id WHERE k.tenant_id=$1 AND ($2='' OR k.user_id=$2)
 AND (k.revoked_at IS NULL OR k.revoked_at>now()-interval '30 days') AND k.expires_at>now()-interval '30 days' ORDER BY k.created_at DESC LIMIT 500`, tid(ctx), who)
	if err != nil {
		platform.Error(w, 500, "Could not read AI keys")
		return
	}
	for rows.Next() {
		var k AccessKey
		var revoked *time.Time
		if err := rows.Scan(&k.ID, &k.UserID, &k.Username, &k.Name, &k.Client, &k.Hint, &k.Tier, &k.Workspaces, &k.Domains, &k.OtherAreas, &k.IPAllow, &k.ExpiresAt, &k.CreatedAt,
			&k.LastUsedAt, &k.LastIP, &k.LastClient, &revoked, &k.RevokedBy, &k.RevokeReason); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read AI keys")
			return
		}
		k.State = keyState(revoked, k.ExpiresAt, now)
		v.Keys = append(v.Keys, k)
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT g.id::text,g.user_id,COALESCE(u.username,''),g.client_id,g.client_name,COALESCE(c.kind,'registered'),g.tier,g.workspaces,g.domains,g.other_areas,
 g.created_at,g.expires_at,g.last_used_at,g.last_ip,g.revoked_at,g.revoked_by,g.revoke_reason
 FROM ai_oauth_grants g LEFT JOIN users u ON u.id::text=g.user_id LEFT JOIN ai_oauth_clients c ON c.id=g.client_id WHERE g.tenant_id=$1 AND ($2='' OR g.user_id=$2)
 AND (g.revoked_at IS NULL OR g.revoked_at>now()-interval '30 days') AND g.expires_at>now()-interval '30 days' ORDER BY g.created_at DESC LIMIT 500`, tid(ctx), who)
	if err != nil {
		platform.Error(w, 500, "Could not read AI clients")
		return
	}
	for rows.Next() {
		var g Grant
		var revoked *time.Time
		if err := rows.Scan(&g.ID, &g.UserID, &g.Username, &g.ClientID, &g.Client, &g.ClientKind, &g.Tier, &g.Workspaces, &g.Domains, &g.OtherAreas,
			&g.CreatedAt, &g.ExpiresAt, &g.LastUsedAt, &g.LastIP, &revoked, &g.RevokedBy, &g.RevokeReason); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not read AI clients")
			return
		}
		g.State = keyState(revoked, g.ExpiresAt, now)
		g.ClientNamed = g.ClientKind == "registered"
		v.Grants = append(v.Grants, g)
	}
	rows.Close()
	if all {
		if v.Clients, err = m.oauthClients(ctx); err != nil {
			platform.Error(w, 500, "Could not read OAuth clients")
			return
		}
	}
	platform.JSON(w, 200, v)
}

// KeyCreate makes an AI key.
type KeyCreate struct {
	Name string `json:"name"`
	// Client names the AI tool the key is for (an editor, a chat app or an
	// agent).
	Client string `json:"client"`
	// Tier is read, propose or act.
	Tier       string   `json:"tier"`
	Workspaces []string `json:"workspaces"`
	Domains    []string `json:"domains"`
	// OtherAreas lets a key limited to workspaces use the tools that
	// cannot be limited to one (alerts, servers, logs and the like).
	OtherAreas bool     `json:"otherAreas"`
	IPAllow    []string `json:"ipAllow"`
	// Days until it expires, up to the settings' longest.
	Days int `json:"days"`
}

// KeyCreated is a new AI key, shown this once.
type KeyCreated struct {
	ID  string `json:"id"`
	Key string `json:"key"`
	// Endpoint is the MCP address to give the client.
	Endpoint string `json:"endpoint"`
}

// ValidDomain checks a domain name a scope may name; the MCP module sets it
// from its tool catalog.
var ValidDomain = func(string) bool { return true }

// cleanScopes validates workspace and domain scopes.
func cleanList(in []string, max int, valid func(string) bool) ([]string, bool) {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || slices.Contains(out, s) {
			continue
		}
		if len(s) > 100 || !valid(s) {
			return nil, false
		}
		out = append(out, s)
	}
	return out, len(out) <= max
}

// canGrant checks the person may give a client this tier: Use AI and
// Connect AI Clients, and Act With AI for the act tier.
func (m *Module) canGrant(ctx context.Context, userID, tier string) string {
	if m.HasRight == nil || !m.HasRight(ctx, userID, RightUse) {
		return "This needs the Use AI right (ai.use)"
	}
	if !m.HasRight(ctx, userID, RightConnect) {
		return "This needs the Connect AI Clients right (ai.connect)"
	}
	if TierRank(tier) == 0 {
		return "Choose the read, propose or act tier"
	}
	if tier == "act" && !m.HasRight(ctx, userID, RightAct) {
		return "The act tier needs the Act With AI right (ai.act)"
	}
	return ""
}

func (m *Module) createKey(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var in KeyCreate
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := m.canGrant(ctx, u.ID, in.Tier); msg != "" {
		platform.Error(w, 403, msg)
		return
	}
	s, err := m.Access(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI access settings")
		return
	}
	in.Name, in.Client = strings.TrimSpace(in.Name), strings.TrimSpace(in.Client)
	if in.Name == "" || len(in.Name) > 80 || len(in.Client) > 80 {
		platform.Error(w, 400, "Use a name of up to 80 characters, and a client name of up to 80")
		return
	}
	if in.Days < 1 || in.Days > s.KeyMaxDays {
		platform.Error(w, 400, "An AI key lasts 1 to "+itoa(s.KeyMaxDays)+" days")
		return
	}
	ws, ok := cleanList(in.Workspaces, 50, func(string) bool { return true })
	if !ok {
		platform.Error(w, 400, "Name at most 50 workspaces")
		return
	}
	domains, ok := cleanList(in.Domains, 50, ValidDomain)
	if !ok {
		platform.Error(w, 400, "Name known domains only")
		return
	}
	ips, ok := cleanIPs(in.IPAllow)
	if !ok {
		platform.Error(w, 400, "The allow-list takes up to 20 addresses or CIDR ranges")
		return
	}
	// Making a credential needs a recent sign-in, as for API keys.
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	token := secretToken("wmik_")
	id := newID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not create the AI key")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO ai_access_keys(id,tenant_id,user_id,name,client,digest,hint,tier,workspaces,domains,ip_allow,expires_at,created_by,other_areas)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, id, tid(ctx), u.ID, in.Name, in.Client, digestOf(token), token[len(token)-4:], in.Tier, ws, domains, ips,
		m.now().Add(time.Duration(in.Days)*24*time.Hour), u.Username, in.OtherAreas && len(ws) > 0); err != nil {
		platform.Error(w, 500, "Could not create the AI key")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "ai.access.key.create", "ai/access/keys/"+id, "success", nil,
		map[string]any{"name": in.Name, "client": in.Client, "tier": in.Tier, "workspaces": ws, "otherAreas": in.OtherAreas && len(ws) > 0, "domains": domains, "ipAllow": len(ips), "days": in.Days}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not create the AI key")
		return
	}
	platform.JSON(w, 201, KeyCreated{ID: id, Key: token, Endpoint: m.Resource(ctx)})
}

// RevokeInput is why a key or grant was revoked; an administrator revoking
// someone else's must say why.
type RevokeInput struct {
	Reason string `json:"reason"`
}

func (m *Module) revoke(table, action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if closedInTenants(w, r) {
			return
		}
		ctx := r.Context()
		u := platform.CurrentUser(r)
		var in RevokeInput
		if r.ContentLength > 0 && !platform.Decode(w, r, &in) {
			return
		}
		in.Reason = strings.TrimSpace(in.Reason)
		id := r.PathValue("id")
		var owner string
		var revoked *time.Time
		if err := m.DB.QueryRow(ctx, `SELECT user_id,revoked_at FROM `+table+` WHERE id::text=$1 AND tenant_id=$2`, id, tid(ctx)).Scan(&owner, &revoked); err != nil {
			platform.Error(w, 404, "Not found")
			return
		}
		if owner != u.ID {
			if !realAdmin(r) {
				platform.Error(w, 404, "Not found")
				return
			}
			if len(in.Reason) < 3 {
				platform.Error(w, 400, "Say why you revoke someone else's AI client")
				return
			}
		}
		if revoked != nil {
			platform.JSON(w, 200, map[string]bool{"ok": true})
			return
		}
		tx, err := m.DB.Begin(ctx)
		if err != nil {
			platform.Error(w, 500, "Could not revoke")
			return
		}
		defer tx.Rollback(ctx)
		if _, err = tx.Exec(ctx, `UPDATE `+table+` SET revoked_at=now(),revoked_by=$2,revoke_reason=$3 WHERE id::text=$1 AND revoked_at IS NULL`, id, u.Username, clip(in.Reason, 500)); err != nil {
			platform.Error(w, 500, "Could not revoke")
			return
		}
		if table == "ai_oauth_grants" {
			// The grant's tokens stop at once.
			if _, err = tx.Exec(ctx, `UPDATE ai_oauth_tokens SET expires_at=now() WHERE grant_id::text=$1 AND expires_at>now()`, id); err != nil {
				platform.Error(w, 500, "Could not revoke")
				return
			}
		}
		if err = platform.AuditTx(ctx, tx, r, action, "ai/access/"+id, "success", nil, map[string]any{"owner": owner, "reason": clip(in.Reason, 500)}); err != nil || tx.Commit(ctx) != nil {
			platform.Error(w, 500, "Could not revoke")
			return
		}
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}

func (m *Module) putAccess(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	ctx := r.Context()
	var in AccessSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.AccessMinutes < 5 || in.AccessMinutes > 60 || in.GrantDays < 1 || in.GrantDays > 365 || in.KeyMaxDays < 1 || in.KeyMaxDays > 365 ||
		in.ClientRate < 1 || in.ClientRate > 6000 || in.UserRate < 1 || in.UserRate > 6000 || in.MaxResults < 10 || in.MaxResults > 500 {
		platform.Error(w, 400, "Access tokens last 5 to 60 minutes, grants and keys 1 to 365 days, rates are 1 to 6,000 a minute and results 10 to 500 items")
		return
	}
	before, err := m.Access(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI access settings")
		return
	}
	if in.Version != before.Version {
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	}
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO ai_access_settings(tenant_id,oauth_enabled,registration,metadata_clients,access_minutes,grant_days,key_max_days,client_rate,user_rate,max_results,version,updated_by,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,2,$11,now())
 ON CONFLICT(tenant_id) DO UPDATE SET oauth_enabled=$2,registration=$3,metadata_clients=$4,access_minutes=$5,grant_days=$6,key_max_days=$7,client_rate=$8,user_rate=$9,max_results=$10,
 version=ai_access_settings.version+1,updated_by=$11,updated_at=now() WHERE ai_access_settings.version=$12`,
		tid(ctx), in.OAuthEnabled, in.Registration, in.MetadataClients, in.AccessMinutes, in.GrantDays, in.KeyMaxDays, in.ClientRate, in.UserRate, in.MaxResults, u.Username, in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	}
	after := in
	after.Version, after.UpdatedBy = in.Version+1, u.Username
	if err = platform.AuditTx(ctx, tx, r, "ai.access.update", "ai/access/settings", "success", before, after); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	platform.JSON(w, 200, after)
}

func itoa(n int) string { return strconv.Itoa(n) }

// ClientLabel is how an OAuth client's name is shown: a registered client
// chose its own name, so it says so; a metadata client is named by its
// document's host.
func ClientLabel(name, kind string) string {
	if kind == "metadata" {
		return name
	}
	return name + " (name chosen by the client)"
}

// OAuthClientView is a registered or metadata OAuth client, for
// administrators.
type OAuthClientView struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Name is the name the client chose for itself.
	Name       string     `json:"name"`
	URI        string     `json:"uri"`
	Redirects  []string   `json:"redirectUris"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	// Grants is how many live grants people gave it.
	Grants int `json:"grants"`
}

func (m *Module) oauthClients(ctx context.Context) ([]OAuthClientView, error) {
	rows, err := m.DB.Query(ctx, `SELECT c.id,c.kind,c.name,c.uri,c.redirect_uris,c.created_at,c.last_used_at,
 (SELECT count(*) FROM ai_oauth_grants g WHERE g.client_id=c.id AND g.revoked_at IS NULL AND g.expires_at>now())
 FROM ai_oauth_clients c WHERE c.tenant_id=$1 ORDER BY c.created_at DESC LIMIT 500`, tid(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OAuthClientView{}
	for rows.Next() {
		var c OAuthClientView
		if err := rows.Scan(&c.ID, &c.Kind, &c.Name, &c.URI, &c.Redirects, &c.CreatedAt, &c.LastUsedAt, &c.Grants); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// deleteClient removes an OAuth client (administrators, with a reason):
// its grants are revoked and its tokens stop at once; its pending requests
// and codes go with it. It may register or be named again later.
func (m *Module) deleteClient(w http.ResponseWriter, r *http.Request) {
	if closedInTenants(w, r) || !m.admin(w, r) {
		return
	}
	ctx := r.Context()
	var in RevokeInput
	if r.ContentLength > 0 && !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) < 3 {
		platform.Error(w, 400, "Say why you delete this client")
		return
	}
	id := r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not delete the client")
		return
	}
	defer tx.Rollback(ctx)
	var name, kind string
	if err := tx.QueryRow(ctx, `DELETE FROM ai_oauth_clients WHERE id=$1 AND tenant_id=$2 RETURNING name,kind`, id, tid(ctx)).Scan(&name, &kind); err != nil {
		platform.Error(w, 404, "Not found")
		return
	}
	u := platform.CurrentUser(r)
	var grants []string
	rows, err := tx.Query(ctx, `SELECT id::text FROM ai_oauth_grants WHERE client_id=$1 AND tenant_id=$2 AND revoked_at IS NULL`, id, tid(ctx))
	if err == nil {
		for rows.Next() {
			var g string
			if rows.Scan(&g) == nil {
				grants = append(grants, g)
			}
		}
		rows.Close()
	}
	for _, g := range grants {
		if err = revokeGrant(ctx, tx, g, u.Username, "client deleted: "+clip(in.Reason, 400)); err != nil {
			platform.Error(w, 500, "Could not delete the client")
			return
		}
	}
	for _, q := range []string{`DELETE FROM ai_oauth_requests WHERE client_id=$1 AND tenant_id=$2`, `DELETE FROM ai_oauth_codes WHERE client_id=$1 AND tenant_id=$2`} {
		if _, err = tx.Exec(ctx, q, id, tid(ctx)); err != nil {
			platform.Error(w, 500, "Could not delete the client")
			return
		}
	}
	if err = platform.AuditTx(ctx, tx, r, "ai.access.client.delete", "ai/access/clients", "success", nil,
		map[string]any{"client": ClientLabel(name, kind), "clientKind": kind, "grants": len(grants), "reason": clip(in.Reason, 500)}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not delete the client")
		return
	}
	platform.JSON(w, 200, map[string]any{"ok": true, "grantsRevoked": len(grants)})
}
