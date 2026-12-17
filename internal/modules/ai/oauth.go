package ai

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// OAuth for hosted MCP clients (docs/MCP.md, "OAuth"), following the MCP
// authorization specification (2026-07-28 and the 2025 revisions before
// it): WeManageIt is both the protected resource (/api/mcp) and its
// authorization server.
//
//   - Protected resource metadata (RFC 9728) and authorization server
//     metadata (RFC 8414); a 401 from /api/mcp names the former in
//     WWW-Authenticate.
//   - Clients are identified by a client ID metadata document URL, or
//     register dynamically (RFC 7591). Every client is public: no secrets.
//   - The authorization code flow with PKCE S256 only, redirect URIs matched
//     exactly, the resource indicator (RFC 8707) bound into every token, and
//     the issuer in the authorization response (RFC 9207).
//   - The person signs in as always (password, passkey, OIDC or SAML), sees a
//     plain consent screen with the tier and scopes, and approving needs a
//     recent sign-in.
//   - Access tokens are short; refresh tokens rotate on every use, and a
//     refresh token used twice revokes the whole grant.
//   - Codes and tokens are stored as SHA-256 digests only.

// Scopes clients may ask for: one per tier.
var oauthScopes = []string{"mcp:read", "mcp:propose", "mcp:act"}

// Issuer is the OAuth issuer: the instance's public address.
func (m *Module) Issuer(ctx context.Context) string {
	if m.Base == nil {
		return ""
	}
	return strings.TrimRight(m.Base(ctx), "/")
}

// Resource is the MCP endpoint's canonical URI, which tokens are bound to.
func (m *Module) Resource(ctx context.Context) string {
	if i := m.Issuer(ctx); i != "" {
		return i + "/api/mcp"
	}
	return "/api/mcp"
}

// canonical lowercases a URI's scheme and host and drops a trailing slash,
// for comparing resources.
func canonical(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" || u.Fragment != "" {
		return ""
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/")
}

func sameResource(a, b string) bool {
	return a != "" && canonical(a) != "" && canonical(a) == canonical(b)
}

// resourceFor checks the resource a client names: the MCP endpoint, or the
// instance itself, both kept as the endpoint. Empty takes the endpoint, for
// older clients.
func (m *Module) resourceFor(ctx context.Context, asked string) (string, bool) {
	own := m.Resource(ctx)
	if asked == "" || sameResource(asked, own) || sameResource(asked, m.Issuer(ctx)) {
		return own, true
	}
	return "", false
}

// Challenge adds the WWW-Authenticate header MCP clients discover OAuth
// from to 401 answers of the MCP endpoint, and a 403 for a missing scope.
func (m *Module) Challenge(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/mcp" {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(&challenger{ResponseWriter: w, header: `Bearer resource_metadata="` + m.Issuer(r.Context()) + `/.well-known/oauth-protected-resource/api/mcp", scope="mcp:read"`}, r)
	})
}

type challenger struct {
	http.ResponseWriter
	header string
	wrote  bool
}

func (c *challenger) WriteHeader(code int) {
	if !c.wrote && code == http.StatusUnauthorized {
		c.Header().Set("WWW-Authenticate", c.header)
	}
	c.wrote = true
	c.ResponseWriter.WriteHeader(code)
}

func (c *challenger) Write(b []byte) (int, error) {
	if !c.wrote {
		c.WriteHeader(http.StatusOK)
	}
	return c.ResponseWriter.Write(b)
}

func (c *challenger) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// RegisterPublic adds the OAuth routes that need no session.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", m.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/api/mcp", m.resourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", m.serverMetadata)
	mux.HandleFunc("OPTIONS /.well-known/", cors(nil))
	mux.HandleFunc("POST /oauth/register", cors(m.register))
	mux.HandleFunc("OPTIONS /oauth/register", cors(nil))
	mux.HandleFunc("GET /oauth/authorize", m.authorizeStart)
	mux.HandleFunc("POST /oauth/token", cors(m.token))
	mux.HandleFunc("OPTIONS /oauth/token", cors(nil))
	mux.HandleFunc("POST /oauth/revoke", cors(m.revokeToken))
	mux.HandleFunc("OPTIONS /oauth/revoke", cors(nil))
}

// cors lets browser-based clients read these endpoints: none of them
// takes a cookie.
func cors(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if h == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h(w, r)
	}
}

func (m *Module) oauthOn(ctx context.Context) bool {
	s, err := m.Access(ctx)
	return err == nil && s.OAuthEnabled
}

func (m *Module) resourceMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	out := map[string]any{"resource": m.Resource(ctx), "scopes_supported": oauthScopes, "bearer_methods_supported": []string{"header"},
		"resource_name": "WeManageIt", "resource_documentation": m.Issuer(ctx) + "/#wiki/mcp", "authorization_servers": []string{}}
	if m.oauthOn(ctx) && m.Issuer(ctx) != "" {
		out["authorization_servers"] = []string{m.Issuer(ctx)}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serverMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	s, err := m.Access(ctx)
	if err != nil || !s.OAuthEnabled {
		platform.Error(w, 404, "OAuth for AI clients is off")
		return
	}
	i := m.Issuer(ctx)
	if i == "" {
		platform.Error(w, 404, "OAuth for AI clients needs the instance's public address (Settings)")
		return
	}
	out := map[string]any{"issuer": i, "authorization_endpoint": i + "/oauth/authorize", "token_endpoint": i + "/oauth/token", "revocation_endpoint": i + "/oauth/revoke",
		"response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
		"revocation_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": oauthScopes,
		"authorization_response_iss_parameter_supported": true, "client_id_metadata_document_supported": s.MetadataClients,
		"service_documentation": i + "/#wiki/mcp"}
	if s.Registration {
		out["registration_endpoint"] = i + "/oauth/register"
	}
	platform.JSON(w, 200, out)
}

// oauthError is an OAuth error answer.
func oauthError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, status, map[string]string{"error": code, "error_description": description})
}

// --- Clients ---

// oauthClient is a registered or metadata-document client.
type oauthClient struct {
	ID, Kind, Name, URI string
	Redirects           []string
}

var schemeRE = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// validRedirect accepts https addresses, http on the loopback address for
// native apps, and private-use schemes (com.example.app:/cb). No fragments,
// no credentials, no javascript, data or file schemes.
func validRedirect(raw string) bool {
	if len(raw) > 500 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.User != nil || !schemeRE.MatchString(u.Scheme) {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Host != ""
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	case "javascript", "data", "file", "vbscript", "about", "blob", "ftp", "ws", "wss":
		return false
	}
	// A private-use scheme for a native app must be one only it owns: a
	// reverse domain name.
	return strings.Contains(u.Scheme, ".")
}

func (m *Module) register(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	s, err := m.Access(ctx)
	if err != nil || !s.OAuthEnabled || !s.Registration {
		oauthError(w, 403, "access_denied", "Dynamic client registration is off")
		return
	}
	if !m.calls.allow(addressKey("register", r), 20, m.now()) {
		oauthError(w, 429, "slow_down", "Too many registrations from this address")
		return
	}
	var in struct {
		RedirectURIs            []string `json:"redirect_uris"`
		ClientName              string   `json:"client_name"`
		ClientURI               string   `json:"client_uri"`
		SoftwareID              string   `json:"software_id"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
		oauthError(w, 400, "invalid_client_metadata", "The registration is not valid JSON")
		return
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 10 {
		oauthError(w, 400, "invalid_redirect_uri", "Give 1 to 10 redirect URIs")
		return
	}
	for _, u := range in.RedirectURIs {
		if !validRedirect(u) {
			oauthError(w, 400, "invalid_redirect_uri", "Redirect URIs are https, http on the loopback address, or a private-use scheme, without a fragment")
			return
		}
	}
	for _, g := range in.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			oauthError(w, 400, "invalid_client_metadata", "Only the authorization_code and refresh_token grants are offered")
			return
		}
	}
	name := clip(strings.TrimSpace(in.ClientName), 80)
	if name == "" {
		name = "AI client"
	}
	address := platform.AddressBucket(platform.ClientIP(r))
	if msg := m.clientRoom(ctx, "registered", address); msg != "" {
		oauthError(w, 429, "temporarily_unavailable", msg)
		return
	}
	id := secretToken("wmic_")[:37]
	if _, err := m.DB.Exec(ctx, `INSERT INTO ai_oauth_clients(id,tenant_id,kind,name,uri,redirect_uris,software,address) VALUES($1,$2,'registered',$3,$4,$5,$6,$7)`,
		id, tid(ctx), name, clip(in.ClientURI, 300), in.RedirectURIs, clip(in.SoftwareID, 120), address); err != nil {
		oauthError(w, 500, "server_error", "Could not register the client")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, map[string]any{"client_id": id, "client_id_issued_at": m.now().Unix(), "client_name": name, "redirect_uris": in.RedirectURIs,
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
}

// MetadataFetch reads a client ID metadata document; tests replace it.
// By default it goes through the outbound guard to public addresses only,
// with no redirects, a 5 second limit and at most 16 KB.
var errClientDoc = errors.New("the client metadata document could not be read")

func (m *Module) fetchMetadata(ctx context.Context, raw string) ([]byte, error) {
	if m.MetadataFetch != nil {
		return m.MetadataFetch(ctx, raw)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, errClientDoc
	}
	req.Header.Set("Accept", "application/json")
	res, err := m.client(false).Do(req)
	if err != nil {
		return nil, errClientDoc
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errClientDoc
	}
	return io.ReadAll(io.LimitReader(res.Body, 16<<10))
}

// clientOf finds a client: a registered one, or one whose ID is the https
// URL of its metadata document (fetched, checked and kept for a day).
func (m *Module) clientOf(ctx context.Context, id, address string) (oauthClient, error) {
	c := oauthClient{ID: id}
	var fetched *time.Time
	err := m.DB.QueryRow(ctx, `SELECT kind,name,uri,redirect_uris,fetched_at FROM ai_oauth_clients WHERE id=$1 AND tenant_id=$2`, id, tid(ctx)).Scan(&c.Kind, &c.Name, &c.URI, &c.Redirects, &fetched)
	if err == nil && (c.Kind == "registered" || fetched != nil && time.Since(*fetched) < 24*time.Hour) {
		return c, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	u, perr := url.Parse(id)
	if perr != nil || u.Scheme != "https" || u.Host == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" || u.User != nil || len(id) > 500 {
		return c, errors.New("unknown client")
	}
	s, serr := m.Access(ctx)
	if serr != nil || !s.MetadataClients {
		return c, errors.New("clients identified by a metadata document are off")
	}
	// A new metadata client takes room; one known already is refreshed.
	if err != nil {
		if msg := m.clientRoom(ctx, "metadata", address); msg != "" {
			return c, errors.New(msg)
		}
	}
	body, ferr := m.fetchMetadata(ctx, id)
	if ferr != nil {
		return c, ferr
	}
	var doc struct {
		ClientID                string   `json:"client_id"`
		ClientName              string   `json:"client_name"`
		ClientURI               string   `json:"client_uri"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	if json.Unmarshal(body, &doc) != nil || doc.ClientID != id || len(doc.RedirectURIs) == 0 || len(doc.RedirectURIs) > 10 {
		return c, errClientDoc
	}
	if doc.TokenEndpointAuthMethod != "" && doc.TokenEndpointAuthMethod != "none" {
		return c, errors.New("only public clients (token_endpoint_auth_method none) are accepted")
	}
	for _, r := range doc.RedirectURIs {
		if !validRedirect(r) {
			return c, errClientDoc
		}
	}
	c.Kind, c.Name, c.URI, c.Redirects = "metadata", clip(strings.TrimSpace(doc.ClientName), 80), clip(doc.ClientURI, 300), doc.RedirectURIs
	if c.Name == "" {
		c.Name = u.Host
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO ai_oauth_clients(id,tenant_id,kind,name,uri,redirect_uris,fetched_at,address) VALUES($1,$2,'metadata',$3,$4,$5,now(),$6)
 ON CONFLICT(id) DO UPDATE SET name=$3,uri=$4,redirect_uris=$5,fetched_at=now()`, id, tid(ctx), c.Name, c.URI, c.Redirects, address)
	return c, nil
}

// --- Authorization ---

// consentError sends the browser to the consent page with an error, for
// requests that must not be redirected to the client (an unknown client
// or a redirect URI that does not match).
func consentError(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/oauth/consent?error="+url.QueryEscape(code), http.StatusFound)
}

// redirectWith sends the browser back to the client with parameters and
// the issuer.
func (m *Module) redirectWith(ctx context.Context, redirect string, params url.Values) string {
	u, _ := url.Parse(redirect)
	q := u.Query()
	for k, v := range params {
		q[k] = v
	}
	q.Set("iss", m.Issuer(ctx))
	u.RawQuery = q.Encode()
	return u.String()
}

var challengeRE = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// tierOfScope is the highest tier a scope string asks for; read when none.
func tierOfScope(scope string) string {
	tier := "read"
	for _, s := range strings.Fields(scope) {
		if t, ok := strings.CutPrefix(s, "mcp:"); ok && TierRank(t) > TierRank(tier) {
			tier = t
		}
	}
	return tier
}

func (m *Module) authorizeStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	if !m.oauthOn(ctx) {
		consentError(w, r, "oauth_off")
		return
	}
	if !m.calls.allow(addressKey("authorize", r), 30, m.now()) {
		consentError(w, r, "slow_down")
		return
	}
	address := platform.AddressBucket(platform.ClientIP(r))
	q := r.URL.Query()
	c, err := m.clientOf(ctx, q.Get("client_id"), address)
	if err != nil {
		consentError(w, r, "unknown_client")
		return
	}
	redirect := q.Get("redirect_uri")
	// Exact matching: no prefixes, no added paths or parameters.
	if redirect == "" && len(c.Redirects) == 1 {
		redirect = c.Redirects[0]
	}
	if !slices.Contains(c.Redirects, redirect) {
		consentError(w, r, "redirect_mismatch")
		return
	}
	state := q.Get("state")
	fail := func(code, desc string) {
		http.Redirect(w, r, m.redirectWith(ctx, redirect, url.Values{"error": {code}, "error_description": {desc}, "state": {state}}), http.StatusFound)
	}
	if q.Get("response_type") != "code" {
		fail("unsupported_response_type", "Only the code response type is offered")
		return
	}
	if q.Get("code_challenge_method") != "S256" || !challengeRE.MatchString(q.Get("code_challenge")) {
		fail("invalid_request", "PKCE with the S256 method is required")
		return
	}
	resource, ok := m.resourceFor(ctx, q.Get("resource"))
	if !ok {
		fail("invalid_target", "The resource is not this server's MCP endpoint")
		return
	}
	for _, s := range strings.Fields(q.Get("scope")) {
		if !slices.Contains(oauthScopes, s) && s != "offline_access" {
			fail("invalid_scope", "Scopes are mcp:read, mcp:propose and mcp:act")
			return
		}
	}
	if len(state) > 500 {
		fail("invalid_request", "The state is too long")
		return
	}
	if msg := m.pendingRoom(ctx, address); msg != "" {
		fail("temporarily_unavailable", msg)
		return
	}
	id := secretToken("")
	if _, err := m.DB.Exec(ctx, `INSERT INTO ai_oauth_requests(id,tenant_id,client_id,redirect_uri,state,challenge,scope,resource,expires_at,address) VALUES($1,$2,$3,$4,$5,$6,$7,$8,now()+interval '10 minutes',$9)`,
		digestOf(id), tid(ctx), c.ID, redirect, state, q.Get("code_challenge"), clip(q.Get("scope"), 200), resource, address); err != nil {
		fail("server_error", "Could not start the authorization")
		return
	}
	http.Redirect(w, r, "/oauth/consent?request="+url.QueryEscape(id), http.StatusFound)
}

// ConsentRequest is what the consent page shows.
type ConsentRequest struct {
	Client string `json:"client"`
	// ClientKind is registered (the client registered itself: its name is
	// its own claim) or metadata (named by its metadata document's address).
	ClientKind string `json:"clientKind"`
	ClientID   string `json:"clientId"`
	ClientURI  string `json:"clientUri"`
	// RedirectHost is where the browser goes back to.
	RedirectHost string `json:"redirectHost"`
	// Tier is the highest tier the client asked for; MaxTier the highest
	// the person may give.
	Tier    string `json:"tier"`
	MaxTier string `json:"maxTier"`
	// Refusal says why the person cannot approve, when they cannot.
	Refusal    string `json:"refusal,omitempty"`
	ActEnabled bool   `json:"actEnabled"`
	GrantDays  int    `json:"grantDays"`
	Username   string `json:"username"`
}

// openRequest reads a pending request by the browser's request ID.
func (m *Module) openRequest(ctx context.Context, id string) (client oauthClient, redirect, state, challenge, scope, resource string, err error) {
	var clientID string
	err = m.DB.QueryRow(ctx, `SELECT client_id,redirect_uri,state,challenge,scope,resource FROM ai_oauth_requests WHERE id=$1 AND tenant_id=$2 AND expires_at>now() AND decided_at IS NULL`,
		digestOf(id), tid(ctx)).Scan(&clientID, &redirect, &state, &challenge, &scope, &resource)
	if err != nil {
		return
	}
	client, err = m.clientOf(ctx, clientID, "")
	return
}

func (m *Module) consentGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	c, redirect, _, _, scope, _, err := m.openRequest(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "This authorization request has expired or was already answered; start again from your AI client")
		return
	}
	u := platform.CurrentUser(r)
	s, _ := m.Access(ctx)
	pol, _ := m.policy(ctx, nil)
	ru, _ := url.Parse(redirect)
	out := ConsentRequest{Client: ClientLabel(c.Name, c.Kind), ClientKind: c.Kind, ClientID: c.ID, ClientURI: c.URI, RedirectHost: ru.Scheme + "://" + ru.Host, Tier: tierOfScope(scope),
		ActEnabled: pol.ActEnabled, GrantDays: s.GrantDays, Username: u.Username}
	if ru.Host == "" {
		out.RedirectHost = ru.Scheme + ":"
	}
	for _, t := range tierOrder {
		if m.canGrant(ctx, u.ID, t) == "" && TierRank(t) <= TierRank(out.Tier) {
			out.MaxTier = t
		}
	}
	if out.MaxTier == "" {
		out.Refusal = m.canGrant(ctx, u.ID, "read")
	}
	platform.JSON(w, 200, out)
}

// ConsentInput is the person's answer: the tier and scopes they give,
// never more than the client asked for or they hold.
type ConsentInput struct {
	Tier       string   `json:"tier"`
	Workspaces []string `json:"workspaces"`
	Domains    []string `json:"domains"`
	// OtherAreas lets a client limited to workspaces use the tools that
	// cannot be limited to one.
	OtherAreas bool `json:"otherAreas"`
}

func (m *Module) consentApprove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	var in ConsentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	c, redirect, state, challenge, scope, resource, err := m.openRequest(ctx, id)
	if err != nil {
		platform.Error(w, 404, "This authorization request has expired or was already answered; start again from your AI client")
		return
	}
	u := platform.CurrentUser(r)
	if msg := m.canGrant(ctx, u.ID, in.Tier); msg != "" {
		platform.Error(w, 403, msg)
		return
	}
	if TierRank(in.Tier) > TierRank(tierOfScope(scope)) {
		platform.Error(w, 400, "The client did not ask for this tier")
		return
	}
	ws, ok := cleanList(in.Workspaces, 50, func(string) bool { return true })
	domains, ok2 := cleanList(in.Domains, 50, ValidDomain)
	if !ok || !ok2 {
		platform.Error(w, 400, "Name known domains and at most 50 workspaces")
		return
	}
	// Approving a client is making a credential: it needs a recent sign-in.
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	s, err := m.Access(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI access settings")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not approve")
		return
	}
	defer tx.Rollback(ctx)
	// The request is answered once, by one person.
	tag, err := tx.Exec(ctx, `UPDATE ai_oauth_requests SET decided_by=$2,decided_at=now() WHERE id=$1 AND decided_at IS NULL AND expires_at>now()`, digestOf(id), u.ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This authorization request was already answered")
		return
	}
	grant := newID()
	if _, err = tx.Exec(ctx, `INSERT INTO ai_oauth_grants(id,tenant_id,user_id,client_id,client_name,tier,workspaces,domains,resource,expires_at,other_areas) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		grant, tid(ctx), u.ID, c.ID, c.Name, in.Tier, ws, domains, resource, m.now().Add(time.Duration(s.GrantDays)*24*time.Hour), in.OtherAreas && len(ws) > 0); err != nil {
		platform.Error(w, 500, "Could not approve")
		return
	}
	// A client someone approved is in use: it no longer expires unused.
	if _, err = tx.Exec(ctx, `UPDATE ai_oauth_clients SET last_used_at=now() WHERE id=$1`, c.ID); err != nil {
		platform.Error(w, 500, "Could not approve")
		return
	}
	code := secretToken("")
	if _, err = tx.Exec(ctx, `INSERT INTO ai_oauth_codes(digest,tenant_id,grant_id,client_id,redirect_uri,challenge,resource,expires_at) VALUES($1,$2,$3::uuid,$4,$5,$6,$7,now()+interval '2 minutes')`,
		digestOf(code), tid(ctx), grant, c.ID, redirect, challenge, resource); err != nil {
		platform.Error(w, 500, "Could not approve")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "ai.access.grant.create", "ai/access/"+grant, "success", nil,
		map[string]any{"client": ClientLabel(c.Name, c.Kind), "clientId": c.ID, "clientKind": c.Kind, "tier": in.Tier, "workspaces": ws, "otherAreas": in.OtherAreas && len(ws) > 0, "domains": domains}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not approve")
		return
	}
	platform.JSON(w, 200, map[string]string{"redirect": m.redirectWith(ctx, redirect, url.Values{"code": {code}, "state": {state}})})
}

func (m *Module) consentDeny(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	id := r.PathValue("id")
	_, redirect, state, _, _, _, err := m.openRequest(ctx, id)
	if err != nil {
		platform.Error(w, 404, "This authorization request has expired or was already answered")
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE ai_oauth_requests SET decided_by=$2,decided_at=now() WHERE id=$1 AND decided_at IS NULL`, digestOf(id), platform.CurrentUser(r).ID)
	platform.JSON(w, 200, map[string]string{"redirect": m.redirectWith(ctx, redirect, url.Values{"error": {"access_denied"}, "error_description": {"The person declined"}, "state": {state}})})
}

// --- Tokens ---

// pkceOK checks a code verifier against its S256 challenge in constant
// time.
func pkceOK(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, c := range verifier {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", c)) {
			return false
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

// issue makes a grant's access and refresh tokens.
func (m *Module) issue(ctx context.Context, tx pgx.Tx, grant string, s AccessSettings, refreshUntil time.Time) (access, refresh string, err error) {
	access, refresh = secretToken("wmio_"), secretToken("wmir_")
	if _, err = tx.Exec(ctx, `INSERT INTO ai_oauth_tokens(digest,tenant_id,grant_id,kind,expires_at) VALUES($1,$2,$3::uuid,'access',$4),($5,$2,$3::uuid,'refresh',$6)`,
		digestOf(access), tid(ctx), grant, m.now().Add(time.Duration(s.AccessMinutes)*time.Minute), digestOf(refresh), refreshUntil); err != nil {
		return "", "", err
	}
	// Spent tokens a day old are dropped; the grant keeps its history.
	_, err = tx.Exec(ctx, `DELETE FROM ai_oauth_tokens WHERE grant_id=$1::uuid AND expires_at<now()-interval '1 day'`, grant)
	return access, refresh, err
}

// revokeGrant revokes a grant and its tokens, inside tx.
func revokeGrant(ctx context.Context, tx pgx.Tx, grant, by, reason string) error {
	if _, err := tx.Exec(ctx, `UPDATE ai_oauth_grants SET revoked_at=now(),revoked_by=$2,revoke_reason=$3 WHERE id=$1::uuid AND revoked_at IS NULL`, grant, by, reason); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE ai_oauth_tokens SET expires_at=now() WHERE grant_id=$1::uuid AND expires_at>now()`, grant)
	return err
}

func (m *Module) token(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	if !m.calls.allow(addressKey("token", r), 120, m.now()) {
		oauthError(w, 429, "slow_down", "Too many token requests from this address")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, 400, "invalid_request", "Send the token request as a form")
		return
	}
	s, err := m.Access(ctx)
	if err != nil || !s.OAuthEnabled {
		oauthError(w, 400, "unauthorized_client", "OAuth for AI clients is off")
		return
	}
	clientID := r.PostForm.Get("client_id")
	if clientID == "" {
		if id, _, ok := r.BasicAuth(); ok {
			clientID, _ = url.QueryUnescape(id)
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		oauthError(w, 500, "server_error", "Try again")
		return
	}
	defer tx.Rollback(ctx)
	var grant, tier, grantClient string
	var expires time.Time
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		var client, redirect, challenge, resource string
		var used *time.Time
		var codeExpires time.Time
		err = tx.QueryRow(ctx, `SELECT grant_id::text,client_id,redirect_uri,challenge,resource,expires_at,used_at FROM ai_oauth_codes WHERE digest=$1 AND tenant_id=$2 FOR UPDATE`,
			digestOf(r.PostForm.Get("code")), tid(ctx)).Scan(&grant, &client, &redirect, &challenge, &resource, &codeExpires, &used)
		if err != nil {
			oauthError(w, 400, "invalid_grant", "The code is not valid")
			return
		}
		if used != nil {
			// A code used twice was stolen or replayed: its grant ends.
			_ = revokeGrant(ctx, tx, grant, "OAuth", "authorization code used twice")
			_ = platform.AuditTx(ctx, tx, r, "ai.access.grant.revoke", "ai/access/"+grant, "failure", nil, map[string]any{"reason": "authorization code used twice"})
			_ = tx.Commit(ctx)
			oauthError(w, 400, "invalid_grant", "The code was already used")
			return
		}
		// A code that fails a check is spent: it cannot be tried again.
		burn := func(desc string) {
			if _, err := tx.Exec(ctx, `UPDATE ai_oauth_codes SET used_at=now(),expires_at=now() WHERE digest=$1`, digestOf(r.PostForm.Get("code"))); err == nil {
				_ = tx.Commit(ctx)
			}
			oauthError(w, 400, "invalid_grant", desc)
		}
		if !codeExpires.After(m.now()) || client != clientID || redirect != r.PostForm.Get("redirect_uri") {
			burn("The code is expired, or was issued to another client or redirect URI")
			return
		}
		if !pkceOK(r.PostForm.Get("code_verifier"), challenge) {
			burn("The code verifier does not match")
			return
		}
		if asked := r.PostForm.Get("resource"); asked != "" && !sameResource(asked, resource) && !sameResource(asked, m.Issuer(ctx)) {
			oauthError(w, 400, "invalid_target", "The resource is not the one the code was issued for")
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE ai_oauth_codes SET used_at=now() WHERE digest=$1`, digestOf(r.PostForm.Get("code"))); err != nil {
			oauthError(w, 500, "server_error", "Try again")
			return
		}
	case "refresh_token":
		var used *time.Time
		var tokenExpires time.Time
		err = tx.QueryRow(ctx, `SELECT grant_id::text,expires_at,used_at FROM ai_oauth_tokens WHERE digest=$1 AND kind='refresh' AND tenant_id=$2 FOR UPDATE`,
			digestOf(r.PostForm.Get("refresh_token")), tid(ctx)).Scan(&grant, &tokenExpires, &used)
		if err != nil {
			oauthError(w, 400, "invalid_grant", "The refresh token is not valid")
			return
		}
		if used != nil {
			// Refresh tokens rotate: one used again was copied, so the
			// whole grant ends and the person must approve the client again.
			_ = revokeGrant(ctx, tx, grant, "OAuth", "refresh token used twice")
			_ = platform.AuditTx(ctx, tx, r, "ai.access.grant.revoke", "ai/access/"+grant, "failure", nil, map[string]any{"reason": "refresh token used twice"})
			_ = tx.Commit(ctx)
			oauthError(w, 400, "invalid_grant", "The refresh token was already used; the client must be approved again")
			return
		}
		if !tokenExpires.After(m.now()) {
			oauthError(w, 400, "invalid_grant", "The refresh token has expired")
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE ai_oauth_tokens SET used_at=now() WHERE digest=$1`, digestOf(r.PostForm.Get("refresh_token"))); err != nil {
			oauthError(w, 500, "server_error", "Try again")
			return
		}
	default:
		oauthError(w, 400, "unsupported_grant_type", "Use authorization_code or refresh_token")
		return
	}
	var revoked *time.Time
	var userID string
	if err = tx.QueryRow(ctx, `SELECT client_id,tier,expires_at,revoked_at,user_id FROM ai_oauth_grants WHERE id=$1::uuid`, grant).Scan(&grantClient, &tier, &expires, &revoked, &userID); err != nil ||
		revoked != nil || !expires.After(m.now()) {
		oauthError(w, 400, "invalid_grant", "The client's approval was revoked or has expired")
		return
	}
	if grantClient != clientID {
		oauthError(w, 400, "invalid_grant", "The token was issued to another client")
		return
	}
	access, refresh, err := m.issue(ctx, tx, grant, s, expires)
	if err != nil || tx.Commit(ctx) != nil {
		oauthError(w, 500, "server_error", "Try again")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	platform.JSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": s.AccessMinutes * 60, "refresh_token": refresh, "scope": "mcp:" + tier})
}

// revokeToken is RFC 7009: a refresh token ends its grant, an access token
// itself. Unknown tokens answer 200 too.
func (m *Module) revokeToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if closedInTenants(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.ParseForm() != nil {
		oauthError(w, 400, "invalid_request", "Send the revocation as a form")
		return
	}
	if !m.calls.allow(addressKey("revoke", r), 120, m.now()) {
		oauthError(w, 429, "slow_down", "Too many revocations from this address")
		return
	}
	tok := r.PostForm.Get("token")
	var grant, kind, client string
	if err := m.DB.QueryRow(ctx, `SELECT t.grant_id::text,t.kind,g.client_id FROM ai_oauth_tokens t JOIN ai_oauth_grants g ON g.id=t.grant_id WHERE t.digest=$1 AND t.tenant_id=$2`,
		digestOf(tok), tid(ctx)).Scan(&grant, &kind, &client); err == nil && client == r.PostForm.Get("client_id") {
		tx, err := m.DB.Begin(ctx)
		if err == nil {
			defer tx.Rollback(ctx)
			if kind == "refresh" {
				err = revokeGrant(ctx, tx, grant, "client", "revoked by the client")
			} else {
				_, err = tx.Exec(ctx, `UPDATE ai_oauth_tokens SET expires_at=now() WHERE digest=$1`, digestOf(tok))
			}
			if err == nil {
				_ = tx.Commit(ctx)
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
}

// Caps on what anyone may make without signing in: registered and
// metadata clients, and pending authorization requests. One address (an
// IPv6 /64) gets a small share, so it cannot use up the whole cap.
const (
	maxClients           = 5000
	maxClientsPerAddress = 25
	maxPending           = 5000
	maxPendingPerAddress = 30
)

// clientRoom says why no new client of a kind may be made from an
// address, or "".
func (m *Module) clientRoom(ctx context.Context, kind, address string) string {
	var total, mine int
	if err := m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE address=$3 AND $3<>'') FROM ai_oauth_clients WHERE tenant_id=$1 AND kind=$2`,
		tid(ctx), kind, address).Scan(&total, &mine); err != nil {
		return "Could not check the client limits; try again"
	}
	if mine >= maxClientsPerAddress {
		return "Too many clients from this address; unused ones expire after 24 hours"
	}
	if total >= maxClients {
		return "Too many clients; unused ones expire after 24 hours, and an administrator can delete others"
	}
	return ""
}

// pendingRoom says why no new authorization request may start from an
// address, or "".
func (m *Module) pendingRoom(ctx context.Context, address string) string {
	var total, mine int
	if err := m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE address=$2) FROM ai_oauth_requests WHERE tenant_id=$1 AND decided_at IS NULL AND expires_at>now()`,
		tid(ctx), address).Scan(&total, &mine); err != nil {
		return "Could not check the authorization limits; try again"
	}
	if mine >= maxPendingPerAddress {
		return "Too many pending authorizations from this address; finish or wait 10 minutes"
	}
	if total >= maxPending {
		return "Too many pending authorizations; try again in a few minutes"
	}
	return ""
}

// SweepOAuth removes, every 10 minutes until ctx ends: registered clients
// no one approved within 24 hours, metadata clients unused for 30 days,
// spent or expired codes, requests and tokens a day old, and grants
// revoked or expired more than 30 days ago (the audit trail keeps their
// history). It also drops idle rate limit buckets.
func (m *Module) SweepOAuth(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		_ = m.Sweep(tenant.With(ctx, tenant.Platform))
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sweep is one SweepOAuth pass.
func (m *Module) Sweep(ctx context.Context) error {
	t := tid(ctx)
	for _, q := range []string{
		`DELETE FROM ai_oauth_clients c WHERE c.tenant_id=$1 AND c.kind='registered' AND c.last_used_at IS NULL AND c.created_at<now()-interval '24 hours'
 AND NOT EXISTS(SELECT 1 FROM ai_oauth_grants g WHERE g.client_id=c.id)`,
		`DELETE FROM ai_oauth_clients c WHERE c.tenant_id=$1 AND c.kind='metadata' AND COALESCE(c.last_used_at,c.created_at)<now()-interval '30 days'
 AND NOT EXISTS(SELECT 1 FROM ai_oauth_grants g WHERE g.client_id=c.id AND g.revoked_at IS NULL AND g.expires_at>now())`,
		`DELETE FROM ai_oauth_requests WHERE tenant_id=$1 AND expires_at<now()-interval '1 day'`,
		`DELETE FROM ai_oauth_codes WHERE tenant_id=$1 AND expires_at<now()-interval '1 day'`,
		`DELETE FROM ai_oauth_tokens WHERE tenant_id=$1 AND expires_at<now()-interval '1 day'`,
		`DELETE FROM ai_oauth_tokens t USING ai_oauth_grants g WHERE t.grant_id=g.id AND g.tenant_id=$1
 AND (g.revoked_at<now()-interval '30 days' OR g.expires_at<now()-interval '30 days')`,
		`DELETE FROM ai_oauth_codes c USING ai_oauth_grants g WHERE c.grant_id=g.id AND g.tenant_id=$1
 AND (g.revoked_at<now()-interval '30 days' OR g.expires_at<now()-interval '30 days')`,
		`DELETE FROM ai_oauth_grants WHERE tenant_id=$1 AND (revoked_at<now()-interval '30 days' OR expires_at<now()-interval '30 days')`,
	} {
		if _, err := m.DB.Exec(ctx, q, t); err != nil {
			return err
		}
	}
	m.calls.mu.Lock()
	m.calls.sweep(m.now())
	m.calls.mu.Unlock()
	return nil
}
