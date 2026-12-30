package plugins

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/probe"
	"wemanageit/internal/secretref"
)

// Core-held credentials (API 6, item 11). A manifest's connection.auth
// names, per host, the fields Core adds to requests itself: a bearer
// token, a header, basic credentials, a query parameter, an OAuth 2 token
// Core exchanges from a client's ID and secret, or a session a login
// handler opens. Requests to such a host go through Core's relay, as
// pinned hosts do, and handlers never see the fields: they are left out of
// ctx.connection (host.go). Exchanged tokens and sessions are sealed in
// plugin_sessions and dropped when the connection changes.

const credentialsSchema = `CREATE TABLE IF NOT EXISTS plugin_sessions(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,
 auth integer NOT NULL,value text NOT NULL,expires_at timestamptz NOT NULL,PRIMARY KEY(plugin,connection,auth));
ALTER TABLE plugin_tokens ADD COLUMN IF NOT EXISTS login boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS plugin_connection_links(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,kind text NOT NULL,
 consumer text NOT NULL,linked_by text NOT NULL,linked_at timestamptz NOT NULL DEFAULT now(),audited_at timestamptz,uses bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(plugin,connection,kind,consumer));`

// corePrefix marks a relayed host Core reaches itself, adding the
// credential it holds.
const corePrefix = "core:"

// coreHeld says whether Core holds a credential for a host.
func coreHeld(mf *pluginkit.Manifest, host string, values map[string]string) bool {
	if mf.API < 6 {
		return false
	}
	if _, a := mf.AuthFor(host, values); a != nil {
		return true
	}
	// A plugin with a session reaches its other hosts through Core too,
	// so a session's base address (Backblaze B2's apiUrl) gets it.
	for _, a := range mf.Connection.Auth {
		if a.Type == "session" {
			return true
		}
	}
	return false
}

// dropSessions forgets a connection's exchanged tokens and sessions.
func (m *Module) dropSessions(ctx context.Context, plugin, conn string) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM plugin_sessions WHERE plugin=$1 AND connection=$2`, plugin, conn)
}

// egressClient makes requests Core sends for a plugin: through the probe
// guard (metadata never; private networks only for a host an
// administrator typed, item 1), without a proxy, and never following
// redirects, so a credential stays with its host. pin, when set, is the
// only certificate trusted.
func egressClient(pin string, allowPrivate bool, host string) (*http.Client, error) {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           egressDialer(allowPrivate, typedLoopback(host)).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		DisableKeepAlives:     true,
	}
	if pin != "" {
		cfg, err := pinnedTLS(pin)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = cfg
	} else {
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

var errLocal = errors.New("this machine and link-local addresses are blocked")

// egressDialer checks each connection Core makes for a plugin against the
// address it actually connects to, after name resolution, so a name that
// resolves elsewhere on a later lookup (DNS rebinding) cannot slip past:
// cloud metadata never; this machine (loopback, unspecified) and
// link-local addresses never, unless the address typed is itself
// loopback (loopback); private ones only when allowPrivate.
func egressDialer(allowPrivate, loopback bool) *net.Dialer {
	return netguard.Guard(&net.Dialer{Timeout: 15 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		switch {
		case probe.IsMetadata(ip):
			return errors.New("cloud metadata address blocked")
		case probe.IsLocal(ip) && !(allowPrivate && loopback && probe.IsLoopback(ip)):
			return errLocal
		case !allowPrivate && probe.IsPrivate(ip):
			return errors.New("private network address blocked")
		}
		return nil
	}})
}

// typedLoopback says whether a request's host is written as this machine:
// localhost or a loopback address literal.
func typedLoopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && probe.IsLoopback(ip)
}

// egressFor is what Core needs to make a relayed request for a token:
// the plugin, its connection's values and where those hosts may be.
type egressFor struct {
	Plugin     *Installed
	Connection string
	Values     map[string]string
	// Private says hosts the connection names may be on private networks.
	Private bool
	// Login marks a session's login run, which gets no session itself.
	Login bool
	// Tenant is the tenant the run is for (tenants.go), and Owned says the
	// connection is that tenant's own: only public addresses then, and of
	// those the ones in Allowed, when it lists any.
	Tenant  tenant.ID
	Owned   bool
	Allowed []string
}

// client makes Core's requests to one host of the connection.
func (e *egressFor) client(pin, host string) (*http.Client, error) {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	if e.Owned && !netguard.HostAllowed(e.Allowed, strings.Trim(name, "[]")) {
		return nil, fmt.Errorf("The tenant may not reach %s", name)
	}
	return egressClient(pin, e.Private && e.named(host), host)
}

// egressContext loads the plugin and connection a relay token belongs to.
func (m *Module) egressContext(ctx context.Context, plugin, conn string, login bool, forTenant tenant.ID) (*egressFor, error) {
	p, values, err := m.Plugin(ctx, plugin)
	if err != nil {
		return nil, err
	}
	if forTenant > tenant.Platform && p.Manifest.TenantMode() == pluginkit.TenantInstanced {
		e := &egressFor{Plugin: &p, Connection: conn, Login: login, Tenant: forTenant, Owned: true}
		if e.Values, _, err = m.tenantValues(ctx, &p, forTenant, conn); err != nil {
			return nil, err
		}
		if m.Tenants.Egress == nil {
			return nil, errors.New("What the tenant may reach is unknown")
		}
		if e.Allowed, err = m.Tenants.Egress(ctx, forTenant); err != nil {
			return nil, errors.New("What the tenant may reach could not be read")
		}
		return e, nil
	}
	if p.Manifest.Connection.Multiple {
		if values, _, err = m.connectionValues(ctx, &p, conn); err != nil {
			return nil, err
		}
	}
	e := &egressFor{Plugin: &p, Connection: conn, Values: values, Private: true, Login: login, Tenant: forTenant}
	inv := invocation{Connection: conn}
	if err := m.placeRun(ctx, &p, &inv); err == nil {
		e.Private = inv.Private
	} else {
		e.Private = false
	}
	return e, nil
}

// named says whether a host is one the connection's own addresses name
// and that may be on a private network (PrivateURLs: unless its url
// field's private switch is off, API 10), rather than a fixed manifest
// host.
func (e *egressFor) named(host string) bool {
	for _, v := range e.Plugin.Manifest.PrivateURLs(e.Values) {
		if strings.EqualFold(pluginkit.URLHost(v), host) {
			return true
		}
	}
	return false
}

// resolved are the values auth templates read: shared values resolved.
func (m *Module) resolved(ctx context.Context, e *egressFor) (map[string]string, error) {
	ctx = consumer(ctx, &e.Plugin.Manifest, e.Connection, e.Values)
	out := map[string]string{}
	for k, v := range e.Values {
		out[k] = v
	}
	for _, f := range e.Plugin.Manifest.Connection.Fields {
		if e.Owned && platformValue(out[f.ID]) {
			return nil, fmt.Errorf("%s: a tenant's connection cannot use the platform's references", f.Label)
		}
		if out[f.ID] != "" && (f.Type == "sharedValue" || f.Type == "secret" && secretref.Is(out[f.ID])) {
			if m.Host.SharedValue == nil {
				return nil, errors.New("Shared values are unavailable to plugins")
			}
			v, err := m.Host.SharedValue(ctx, out[f.ID])
			if err != nil {
				return nil, fmt.Errorf("%s: %v", f.Label, err)
			}
			out[f.ID] = v
		}
	}
	return out, nil
}

// authorizeRequest adds the credential Core holds for the request's host;
// fresh drops a cached token or session first (after a 401).
func (m *Module) authorizeRequest(ctx context.Context, e *egressFor, req *http.Request, fresh bool) (bool, error) {
	if e.Plugin.Manifest.API < 6 {
		return false, nil
	}
	i, a := e.Plugin.Manifest.AuthForRequest(req.URL.Host, pluginkit.CredentialPath(req.URL), e.Values)
	if a != nil {
		// Never over plain http unless the address typed is http (API 10
		// review): a handler cannot downgrade the request to read the key.
		if err := e.Plugin.Manifest.CheckAuthScheme(a, req.URL.Scheme, e.Values); err != nil {
			return false, err
		}
	}
	if a == nil {
		// A session whose login named its API's base address (B2) covers
		// that host too.
		i, a = m.sessionFor(ctx, e, req.URL.Host)
		if a != nil && !strings.EqualFold(req.URL.Scheme, "https") {
			return false, errors.New("Core adds the connection's session only to https requests")
		}
	}
	if a == nil {
		return false, nil
	}
	values, err := m.resolved(ctx, e)
	if err != nil {
		return false, err
	}
	x := func(t string) string { return pluginkit.Expand(t, values) }
	switch a.Type {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+x(a.Token))
	case "header":
		req.Header.Set(a.Name, x(a.Value))
	case "basic":
		req.SetBasicAuth(x(a.Username), x(a.Password))
	case "query":
		q := req.URL.Query()
		q.Set(a.Name, x(a.Value))
		req.URL.RawQuery = q.Encode()
	case "oauth2-client-credentials":
		token, err := m.exchange(ctx, e, i, a, values, fresh)
		if err != nil {
			return true, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	case "form-login":
		s, err := m.formSession(ctx, e, i, a, values, fresh)
		if err != nil {
			return true, err
		}
		for _, c := range s.Cookies {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
	case "session":
		if e.Login {
			// The login handler signs in itself.
			return false, nil
		}
		s, err := m.session(ctx, e, i, a, fresh)
		if err != nil {
			return true, err
		}
		for k, v := range s.Headers {
			if !strings.EqualFold(k, "host") {
				req.Header.Set(k, v)
			}
		}
		for _, c := range s.Cookies {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	return a.Type == "oauth2-client-credentials" || a.Type == "session" || a.Type == "form-login", nil
}

// cached reads a sealed token or session that has not expired.
func (m *Module) cached(ctx context.Context, e *egressFor, i int, into any) bool {
	var sealed string
	if m.DB.QueryRow(ctx, `SELECT value FROM plugin_sessions WHERE plugin=$1 AND connection=$2 AND auth=$3 AND expires_at>now()`, e.Plugin.ID, e.Connection, i).Scan(&sealed) != nil {
		return false
	}
	plain, err := m.Vault.Open(sealed)
	return err == nil && json.Unmarshal([]byte(plain), into) == nil
}

func (m *Module) keep(ctx context.Context, e *egressFor, i int, v any, ttl time.Duration) {
	raw, _ := json.Marshal(v)
	_, _ = m.DB.Exec(ctx, `INSERT INTO plugin_sessions(plugin,connection,auth,value,expires_at) VALUES($1,$2,$3,$4,now()+make_interval(secs => $5))
 ON CONFLICT (plugin,connection,auth) DO UPDATE SET value=EXCLUDED.value,expires_at=EXCLUDED.expires_at`, e.Plugin.ID, e.Connection, i, m.Vault.Seal(string(raw)), ttl.Seconds())
}

// exchange returns an OAuth 2 access token for a client's credentials,
// from the cache or the token endpoint.
func (m *Module) exchange(ctx context.Context, e *egressFor, i int, a *pluginkit.Auth, values map[string]string, fresh bool) (string, error) {
	var tok struct {
		Token string `json:"token"`
	}
	if !fresh && m.cached(ctx, e, i, &tok) && tok.Token != "" {
		return tok.Token, nil
	}
	tokenURL := a.TokenURL.Resolve(values)
	if tokenURL == "" {
		return "", errors.New("The connection names no token address for its choice")
	}
	form := url.Values{"grant_type": {"client_credentials"}}
	if len(a.Scopes) > 0 {
		form.Set("scope", strings.Join(a.Scopes, " "))
	}
	id, secret := pluginkit.Expand(a.ClientID, values), pluginkit.Expand(a.ClientSecret, values)
	if a.Style != "basic" {
		form.Set("client_id", id)
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("The token address is not valid")
	}
	if req.URL.Scheme != "https" {
		return "", errors.New("Core exchanges tokens over https only")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if a.Style == "basic" {
		req.SetBasicAuth(url.QueryEscape(id), url.QueryEscape(secret))
	}
	client, err := e.client("", req.URL.Host)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Could not exchange the connection's credentials: %v", scrub(err))
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var out struct {
		AccessToken string  `json:"access_token"`
		ExpiresIn   float64 `json:"expires_in"`
	}
	if res.StatusCode != 200 || json.Unmarshal(body, &out) != nil || out.AccessToken == "" {
		return "", fmt.Errorf("The token endpoint refused the connection's credentials (HTTP %d)", res.StatusCode)
	}
	ttl := time.Duration(out.ExpiresIn)*time.Second - time.Minute
	if ttl < time.Minute {
		ttl = time.Minute
	}
	if ttl > 24*time.Hour {
		ttl = 24 * time.Hour
	}
	m.keep(ctx, e, i, map[string]string{"token": out.AccessToken}, ttl)
	return out.AccessToken, nil
}

// heldSession is what a session's login handler returned.
type heldSession struct {
	Headers map[string]string `json:"headers"`
	Cookies []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"cookies"`
	ExpiresIn float64 `json:"expiresIn"`
	// BaseURL is where the session's API answers, when the login says so
	// (Backblaze B2's apiUrl); its host must be one the plugin may reach.
	BaseURL string `json:"baseUrl,omitempty"`
}

// session returns a connection's session, signing in with the login
// handler when there is none.
func (m *Module) session(ctx context.Context, e *egressFor, i int, a *pluginkit.Auth, fresh bool) (heldSession, error) {
	var s heldSession
	if !fresh && m.cached(ctx, e, i, &s) {
		return s, nil
	}
	inv := invocation{Connection: e.Connection, ForCore: true, Login: true, Purpose: "session"}
	if e.Tenant > tenant.Platform {
		inv.Tenant, inv.WorkspaceRole, inv.Nobody, inv.ServesAll = e.Tenant, "viewer", true, !e.Owned
	}
	res, err := m.Run(withInvocation(context.WithoutCancel(ctx), inv), e.Plugin.ID, a.Login, nil)
	if err != nil {
		return s, err
	}
	if res.Error != "" {
		return s, errors.New("Signing in failed: " + res.Error)
	}
	if json.Unmarshal(res.Result, &s) != nil || (len(s.Headers) == 0 && len(s.Cookies) == 0) {
		return s, errors.New("The login handler must return {headers, cookies, expiresIn}")
	}
	if len(s.Headers) > 20 || len(s.Cookies) > 20 {
		return s, errors.New("A session has up to 20 headers and 20 cookies")
	}
	if s.BaseURL != "" {
		host := pluginkit.URLHost(s.BaseURL)
		known := false
		for _, r := range e.Plugin.Manifest.Routes(e.Values) {
			known = known || strings.EqualFold(r.Host, host)
		}
		if !known || !strings.HasPrefix(s.BaseURL, "https://") {
			return s, errors.New("The session's baseUrl must be an https address on one of the plugin's egress hosts")
		}
	}
	ttl := time.Hour
	if d, err := time.ParseDuration(a.TTL); err == nil {
		ttl = d
	}
	if s.ExpiresIn > 0 && time.Duration(s.ExpiresIn)*time.Second < ttl {
		ttl = time.Duration(s.ExpiresIn) * time.Second
	}
	if ttl < time.Minute {
		ttl = time.Minute
	}
	m.keep(ctx, e, i, s, ttl)
	return s, nil
}

// scrub keeps an error's message free of the address's query, where a
// credential may be.
func scrub(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}

// coreRequest makes a relayed request Core itself sends: to a pinned host
// (trusting only its certificate) or a host Core holds a credential for,
// adding it. A 401 after a cached token or session is tried once more
// with a fresh one.
func (m *Module) coreRequest(ctx context.Context, e *egressFor, pin, method, target string, header http.Header, body []byte) (*http.Response, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	if pin != "" && u.Scheme != "https" {
		return nil, errors.New("A pinned host is reached over https")
	}
	client, err := e.client(pin, u.Host)
	if err != nil {
		return nil, err
	}
	send := func(fresh bool) (*http.Response, bool, error) {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
		if err != nil {
			return nil, false, err
		}
		for k, vs := range header {
			if http.CanonicalHeaderKey(k) == "Host" {
				continue
			}
			for _, v := range vs {
				req.Header.Add(k, v)
			}
		}
		renewable, err := m.authorizeRequest(ctx, e, req, fresh)
		if err != nil {
			return nil, false, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, false, scrub(err)
		}
		return res, renewable, nil
	}
	res, renewable, err := send(false)
	if err == nil && renewable && res.StatusCode == http.StatusUnauthorized {
		res.Body.Close()
		res, _, err = send(true)
		// A form login whose new session is refused at once is not tried
		// again for a while: each try would send the service the password.
		if i, a := e.Plugin.Manifest.AuthForRequest(u.Host, pluginkit.CredentialPath(u), e.Values); a != nil && a.Type == "form-login" && err == nil {
			if res.StatusCode == http.StatusUnauthorized {
				m.formRefused(ctx, e, i)
			} else {
				formLogins.worked(formKey(e, i))
			}
		}
	}
	return res, err
}

// decodeBody reads a relay request's base64 body.
func decodeBody(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

// sessionFor finds the session auth entry whose cached session's base
// address is on host.
func (m *Module) sessionFor(ctx context.Context, e *egressFor, host string) (int, *pluginkit.Auth) {
	for i := range e.Plugin.Manifest.Connection.Auth {
		a := &e.Plugin.Manifest.Connection.Auth[i]
		if a.Type != "session" || !pluginkit.WhenHolds(a.When, e.Values) {
			continue
		}
		var s heldSession
		if m.cached(ctx, e, i, &s) && s.BaseURL != "" && strings.EqualFold(pluginkit.URLHost(s.BaseURL), host) {
			return i, a
		}
	}
	return -1, nil
}

// sessionBase answers ctx.session.baseUrl(host): the base address the
// session for an auth host returned when signing in, signing in first.
func (m *Module) sessionBase(ctx context.Context, inv invocation, host string) (string, error) {
	e, err := m.egressContext(ctx, inv.Plugin.ID, inv.Connection, inv.Login, inv.Tenant)
	if err != nil {
		return "", err
	}
	i, a := e.Plugin.Manifest.AuthFor(host, e.Values)
	if a == nil || a.Type != "session" {
		return "", fmt.Errorf("%s has no session for %s", e.Plugin.Manifest.Name, host)
	}
	s, err := m.session(ctx, e, i, a, false)
	return s.BaseURL, err
}

// formLogins tracks form logins per plugin, connection and auth entry,
// on this Core: one sign-in at a time, and a growing pause after a new
// session the service refused at once (API 17 review).
var formLogins = &formLoginState{locks: map[string]*sync.Mutex{}, last: map[string]time.Time{}, failed: map[string]formFailure{}}

type formFailure struct {
	until time.Time
	wait  time.Duration
}

type formLoginState struct {
	mu     sync.Mutex
	locks  map[string]*sync.Mutex
	last   map[string]time.Time
	failed map[string]formFailure
}

// Form login backoff: the first pause, and the longest.
const (
	formBackoffFirst = 5 * time.Minute
	formBackoffMax   = 6 * time.Hour
	// formRecent is how long a new session counts as just made: a request
	// that wants a fresh one uses it rather than signing in again.
	formRecent = 30 * time.Second
)

func formKey(e *egressFor, i int) string {
	return e.Plugin.ID + "\x00" + e.Connection + "\x00" + strconv.Itoa(i)
}

func (f *formLoginState) lock(key string) *sync.Mutex {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.locks[key]
	if !ok {
		l = &sync.Mutex{}
		f.locks[key] = l
	}
	return l
}

// pausedUntil is when signing in may be tried again, zero when it may now.
func (f *formLoginState) pausedUntil(key string, now time.Time) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x, ok := f.failed[key]; ok && now.Before(x.until) {
		return x.until
	}
	return time.Time{}
}

func (f *formLoginState) signedIn(key string, now time.Time) {
	f.mu.Lock()
	f.last[key] = now
	f.mu.Unlock()
}

func (f *formLoginState) recent(key string, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return now.Sub(f.last[key]) < formRecent
}

// refused records a refused new session, doubling the pause each time.
func (f *formLoginState) refused(key string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	wait := formBackoffFirst
	if x, ok := f.failed[key]; ok {
		wait = min(x.wait*2, formBackoffMax)
	}
	f.failed[key] = formFailure{until: now.Add(wait), wait: wait}
	delete(f.last, key)
}

func (f *formLoginState) worked(key string) {
	f.mu.Lock()
	delete(f.failed, key)
	f.mu.Unlock()
}

// formRefused forgets a form login's session the service refused and
// pauses signing in.
func (m *Module) formRefused(ctx context.Context, e *egressFor, i int) {
	formLogins.refused(formKey(e, i), time.Now())
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM plugin_sessions WHERE plugin=$1 AND connection=$2 AND auth=$3`, e.Plugin.ID, e.Connection, i)
}

// loginPin is the certificate pin the plugin's egress gives the login
// form's host, so the password goes only where the connection's requests
// go.
func loginPin(e *egressFor, u *url.URL) string {
	for _, r := range e.Plugin.Manifest.Routes(e.Values) {
		if r.Pin != "" && (strings.EqualFold(r.Host, u.Host) || strings.EqualFold(r.Host, u.Hostname())) {
			return r.Pin
		}
	}
	return ""
}

// formSession returns a form-login entry's session cookies, signing in
// with its form when none is kept (API 17). One sign-in runs at a time per
// plugin, connection and entry; after the service refused a new session,
// signing in pauses (5 minutes, doubling to 6 hours). The service's answer
// is never shown: only its HTTP status.
func (m *Module) formSession(ctx context.Context, e *egressFor, i int, a *pluginkit.Auth, values map[string]string, fresh bool) (heldSession, error) {
	var s heldSession
	if !fresh && m.cached(ctx, e, i, &s) {
		return s, nil
	}
	key := formKey(e, i)
	l := formLogins.lock(key)
	l.Lock()
	defer l.Unlock()
	now := time.Now()
	// Another request may have signed in while this one waited.
	if (!fresh || formLogins.recent(key, now)) && m.cached(ctx, e, i, &s) {
		return s, nil
	}
	if until := formLogins.pausedUntil(key, now); !until.IsZero() {
		return heldSession{}, fmt.Errorf("Signing in failed: the service refused the last new session, so WeManageIt signs in again after %s UTC", until.UTC().Format("15:04"))
	}
	s, err := m.formSignIn(ctx, e, a, values)
	if err != nil {
		return heldSession{}, err
	}
	formLogins.signedIn(key, time.Now())
	m.keep(ctx, e, i, s, time.Duration(s.ExpiresIn)*time.Second)
	return s, nil
}

// formSignIn sends the login form and reads the session from the answer.
func (m *Module) formSignIn(ctx context.Context, e *egressFor, a *pluginkit.Auth, values map[string]string) (heldSession, error) {
	var s heldSession
	f := a.Form
	if f == nil {
		return s, errors.New("The connection's form login is incomplete")
	}
	target := pluginkit.Expand(f.URL, values)
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return s, errors.New("The connection's login address is not valid")
	}
	if err := e.Plugin.Manifest.CheckAuthScheme(a, u.Scheme, values); err != nil {
		return s, err
	}
	if want := pluginkit.URLHost(pluginkit.Expand(a.Host, values)); want == "" || !strings.EqualFold(u.Host, want) && !strings.EqualFold(u.Hostname(), want) {
		return s, errors.New("The connection's login address is not on its host")
	}
	pin := loginPin(e, u)
	if pin != "" && u.Scheme != "https" {
		return s, errors.New("A pinned host is reached over https")
	}
	client, err := e.client(pin, u.Host)
	if err != nil {
		return s, err
	}
	// With a success cookie, the value it had before signing in (an
	// anonymous session) does not count as signed in.
	before := ""
	var sent []*http.Cookie
	if f.Success != nil && f.Success.Cookie != "" {
		req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
		if err != nil {
			return s, errors.New("The connection's login address is not valid")
		}
		res, err := client.Do(req)
		if err != nil {
			return s, fmt.Errorf("Could not reach the login form: %v", scrub(err))
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		res.Body.Close()
		for _, c := range res.Cookies() {
			if slices.Contains(f.Cookies, c.Name) && c.Value != "" {
				sent = append(sent, &http.Cookie{Name: c.Name, Value: c.Value})
				if c.Name == f.Success.Cookie {
					before = c.Value
				}
			}
		}
	}
	body := map[string]string{}
	for k, v := range f.Body {
		body[k] = pluginkit.Expand(v, values)
	}
	var payload []byte
	contentType := "application/x-www-form-urlencoded"
	if f.BodyType == "json" {
		payload, _ = json.Marshal(body)
		contentType = "application/json"
	} else {
		form := url.Values{}
		for k, v := range body {
			form.Set(k, v)
		}
		payload = []byte(form.Encode())
	}
	method := f.Method
	if method == "" {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	if err != nil {
		return s, errors.New("The connection's login address is not valid")
	}
	req.Header.Set("Content-Type", contentType)
	for _, c := range sent {
		req.AddCookie(c)
	}
	res, err := client.Do(req)
	if err != nil {
		return s, fmt.Errorf("Could not reach the login form: %v", scrub(err))
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	ttl := time.Hour
	if d, err := time.ParseDuration(a.TTL); err == nil {
		ttl = d
	}
	now := time.Now()
	changed := false
	for _, c := range res.Cookies() {
		if !slices.Contains(f.Cookies, c.Name) || c.Value == "" || c.MaxAge < 0 {
			continue
		}
		// A cookie that has already expired is the service clearing it.
		if c.MaxAge == 0 && !c.Expires.IsZero() && !c.Expires.After(now) {
			continue
		}
		s.Cookies = append(s.Cookies, struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}{c.Name, c.Value})
		if f.Success != nil && c.Name == f.Success.Cookie && c.Value != before {
			changed = true
		}
		if c.MaxAge > 0 && time.Duration(c.MaxAge)*time.Second < ttl {
			ttl = time.Duration(c.MaxAge) * time.Second
		} else if c.MaxAge == 0 && !c.Expires.IsZero() && c.Expires.Sub(now) < ttl {
			ttl = c.Expires.Sub(now)
		}
	}
	ok := res.StatusCode >= 200 && res.StatusCode < 300
	if f.Success != nil {
		ok = (len(f.Success.Status) == 0 && ok) || slices.Contains(f.Success.Status, res.StatusCode)
		if f.Success.Cookie != "" && !changed {
			ok = false
		}
	}
	if !ok || len(s.Cookies) == 0 {
		return heldSession{}, fmt.Errorf("Signing in with the login form failed (HTTP %d): the service did not accept it or set no session cookie", res.StatusCode)
	}
	ttl -= 30 * time.Second
	if ttl < time.Minute {
		ttl = time.Minute
	}
	s.ExpiresIn = ttl.Seconds()
	return s, nil
}
