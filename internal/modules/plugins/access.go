package plugins

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
)

// Plugins reach WeManageIt in two ways, both with a short-lived "wmip_"
// token issued for one handler call, acting as the administrator who made
// it: the API operations their manifest declares (ctx.wmi), and services
// only an agent's server can reach, relayed through that agent.

const accessSchema = `CREATE TABLE IF NOT EXISTS plugin_tokens(digest text PRIMARY KEY,plugin_id text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
 user_id uuid NOT NULL,operations jsonb NOT NULL,relay jsonb NOT NULL,expires_at timestamptz NOT NULL);`

// Operation is a WeManageIt API operation a plugin may be granted.
type Operation struct {
	Name   string `json:"name"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Title  string `json:"title"`
	Access string `json:"access"`
}

// Relayer makes HTTP requests from an agent's server.
type Relayer interface {
	Relay(ctx context.Context, id, method, target string, header http.Header, body []byte) (*http.Response, error)
}

// reserved are paths no plugin may be granted: managing plugins, the
// relay (which every token reaches anyway), and what would let a plugin
// take Core itself or its secrets: upgrades, settings, registry
// credentials, Actions isolation and placement, backup downloads (any
// path ending in /download, below), Proxmox Backup Server's servers and
// operations, which carry its tokens and every change it can make, and
// Proxmox provisioning, whose profiles hold secrets and whose routes create
// guests, run steps as root and reveal break-glass passwords.
var reserved = []string{"/api/plugins", "/api/marketplace", "/api/plugin-runtime", "/api/versions", "/api/settings", "/api/registries",
	"/api/actions/isolation", "/api/actions/placement", "/api/backup-downloads", "/api/proxmox-pbs-migration",
	"/api/proxmox-provisioning", "/api/tenant/plugins"}

const relayPath = "/api/plugin-runtime/relay"

// operations resolves names to the operations plugins may be granted.
func (m *Module) operations(names []string) ([]Operation, error) {
	if len(names) == 0 {
		return nil, nil
	}
	known := map[string]Operation{}
	if m.Operations != nil {
		for _, op := range m.Operations() {
			known[op.Name] = op
		}
	}
	out := []Operation{}
	var unknown []string
	for _, name := range names {
		op, ok := known[name]
		if !ok || grantsReserved(op.Path) {
			unknown = append(unknown, name)
			continue
		}
		out = append(out, op)
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("This WeManageIt has no operation plugins may use named %s; update WeManageIt or the plugin", strings.Join(unknown, ", "))
	}
	return out, nil
}

// describe gives the operations a manifest names, for review. A name this
// WeManageIt does not offer plugins keeps only its name and Access
// "unavailable".
func (m *Module) describe(names []string) []Operation {
	out := []Operation{}
	for _, name := range names {
		op, err := m.operations([]string{name})
		if err != nil {
			out = append(out, Operation{Name: name, Access: "unavailable"})
			continue
		}
		out = append(out, op[0])
	}
	return out
}

func grantsReserved(path string) bool {
	if strings.HasSuffix(path, "/download") || strings.Contains(path, "/download/") {
		return true
	}
	// Every backup server route below the list: calls, changes, tests,
	// events and webhook secrets.
	if strings.HasPrefix(path, "/api/proxmox-pbs/") {
		return true
	}
	if strings.HasPrefix(path, "/api/proxmox/") {
		for _, s := range []string{"/provision", "/provisions", "/templates", "/adopt", "/break-glass", "/onboarding", "/unmanaged"} {
			if strings.HasSuffix(path, s) {
				return true
			}
		}
	}
	for _, p := range reserved {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// agentFor finds the agent of an environment chosen in an agent field.
func (m *Module) agentFor(ctx context.Context, environment string) (string, error) {
	var name, endpoint string
	err := m.DB.QueryRow(ctx, `SELECT name,endpoint FROM environments WHERE id::text=$1`, environment).Scan(&name, &endpoint)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("The server chosen for this plugin no longer exists; choose another in its settings")
	}
	if err != nil {
		return "", err
	}
	id, ok := strings.CutPrefix(endpoint, "agent://")
	if !ok || id == "" {
		return "", fmt.Errorf("%s is not managed by an agent, so it cannot relay the plugin's requests", name)
	}
	return id, nil
}

// checkAgents checks the servers chosen in agent fields.
func (m *Module) checkAgents(ctx context.Context, fields []pluginkit.Field, values map[string]string) error {
	for _, f := range fields {
		if f.Type == "agent" && values[f.ID] != "" {
			if _, err := m.agentFor(ctx, values[f.ID]); err != nil {
				return fmt.Errorf("%s: %w", f.Label, err)
			}
		}
	}
	return nil
}

// grant is what one handler call may reach in WeManageIt.
type grant struct {
	// Core is the call input's "core": the API's address, the token, the
	// declared operations by name and the relayed hosts.
	Core map[string]any
	// Host is the API's host, added to the handler's network access.
	Host string
	// Direct are the hosts the handler reaches itself, as host:port.
	Direct []string
	// Named says a direct host is one the connection names, which may be
	// on a private network, rather than one the manifest names.
	Named  bool
	revoke func()
}

// grantCall issues the token for one handler call when the plugin declares
// operations or relayed hosts. Without a user (or an API address) it only
// resolves the direct hosts.
func (m *Module) grantCall(ctx context.Context, id string, mf *pluginkit.Manifest, values map[string]string) (grant, error) {
	g := grant{revoke: func() {}}
	relay := map[string]string{}
	inv, _ := invocationFrom(ctx)
	if err := checkRoutes(mf, values); err != nil {
		return g, err
	}
	if inv.TenantOwned {
		if err := m.checkTenantHosts(ctx, mf, inv.Tenant, values); err != nil {
			return g, err
		}
	}
	if inv.Owner != "" {
		// A workspace's connection reaches private networks only when an
		// administrator allowed it, and never this machine (workspaces.go).
		if err := checkWorkspaceHosts(mf, values, inv.Private); err != nil {
			return g, err
		}
	}
	named := mf.NamedURLs(values)
	private := map[string]bool{}
	for _, v := range mf.PrivateURLs(values) {
		private[pluginkit.URLHost(v)] = true
	}
	for _, r := range mf.Routes(values) {
		if strings.HasPrefix(r.Host, "*.") {
			// A *.domain entry (API 7) is for the requests Core sends:
			// declarative nodes and credential types. A handler never
			// reaches it.
			continue
		}
		if r.Pin != "" {
			// Core makes the requests to a pinned host (pinned.go); the
			// handler cannot reach it directly.
			relay[r.Host] = pinPrefix + r.Pin
			continue
		}
		if r.Via == "" && coreHeld(mf, r.Host, values) {
			// Core adds a credential it holds (credentials.go).
			relay[r.Host] = corePrefix
			continue
		}
		if r.Via == "" {
			// Deno is given host:port: the port the address names, else
			// that of its scheme, else 443.
			http, typed := false, false
			for _, v := range named {
				if pluginkit.URLHost(v) == r.Host {
					typed = true
					// An address an administrator typed may be on a private
					// network (unless its private switch is off, API 10); a
					// workspace's only when allowed.
					g.Named = g.Named || (inv.Private && private[r.Host])
					http = http || strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "http://")
				}
			}
			if typed && !private[r.Host] && privateLiteral(r.Host) {
				// Deno's deny list leaves out a range the allowed host itself
				// is in, so an address whose private switch is off is refused
				// here instead.
				return g, fmt.Errorf("%s is on a private network; turn on the connection's private network switch to reach it", r.Host)
			}
			if inv.Tool {
				// Core sends a tool's requests itself, to hold them to
				// reading (relayCall).
				relay[r.Host] = corePrefix
				continue
			}
			g.Direct = append(g.Direct, hostPort(r.Host, http))
			continue
		}
		agent, err := m.agentFor(ctx, r.Via)
		if err != nil {
			return g, err
		}
		relay[r.Host] = agent
	}
	if err := m.credentialRelay(ctx, inv, relay); err != nil {
		return g, err
	}
	ops, err := m.operations(mf.Operations())
	if err != nil {
		return g, err
	}
	if inv.Tool {
		ops = slices.DeleteFunc(ops, func(o Operation) bool { return o.Method != http.MethodGet })
	}
	user := platform.ContextUser(ctx)
	if inv.Hook != nil && user.ID == "" {
		// A hook acting for nobody gets no credentials: no ctx.wmi, and no
		// relayed or pinned hosts.
		return g, nil
	}
	if (inv.Owner != "" || inv.Tenant > tenant.Platform) && user.ID == "" {
		// A workspace connection's background run gets an egress-only token:
		// relayed, pinned and credentialed hosts, never ctx.wmi.
		ops = nil
	}
	if len(ops) == 0 && len(relay) == 0 {
		return g, nil
	}
	base := ""
	if m.APIBase != nil {
		base = strings.TrimRight(m.APIBase(), "/")
	}
	if base == "" || pluginkit.URLHost(base) == "" {
		return g, errors.New("WeManageIt's own address is not set, so plugins cannot reach it")
	}
	if user.ID == "" && inv.Owner == "" && inv.Tenant <= tenant.Platform {
		return g, errors.New("This plugin acts in WeManageIt, so an administrator must call it")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return g, err
	}
	token := "wmip_" + hex.EncodeToString(raw)
	expires := time.Now().Add(m.WriteTimeout)
	if d, ok := ctx.Deadline(); ok {
		expires = d
	}
	opsJSON, _ := json.Marshal(ops)
	relayJSON, _ := json.Marshal(relay)
	var holder any
	if user.ID != "" {
		holder = user.ID
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO plugin_tokens(digest,plugin_id,user_id,operations,relay,expires_at,connection,login,credential,tool,for_tenant,for_role) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		tokenDigest(token), id, holder, opsJSON, relayJSON, expires, inv.Connection, inv.Login, credentialOf(inv), inv.Tool, max(int64(inv.Tenant), 1), inv.tokenRole()); err != nil {
		return g, errors.New("Could not issue the plugin's credentials")
	}
	byName := map[string]map[string]string{}
	for _, op := range ops {
		byName[op.Name] = map[string]string{"method": op.Method, "path": op.Path}
	}
	hosts := []string{}
	for h := range relay {
		hosts = append(hosts, h)
	}
	sockets := []string{}
	for h, route := range relay {
		if !inv.Tool && (strings.HasPrefix(route, pinPrefix) || route == corePrefix) {
			sockets = append(sockets, h)
		}
	}
	g.Core = map[string]any{"base": base, "token": token, "operations": byName, "relay": hosts, "sockets": sockets}
	g.Host = hostPort(pluginkit.URLHost(base), strings.HasPrefix(base, "http://"))
	g.revoke = func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(cleanup, `DELETE FROM plugin_tokens WHERE digest=$1 OR expires_at<now()`, tokenDigest(token))
	}
	return g, nil
}

func tokenDigest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// VerifyToken authenticates a plugin's request to the API: the token must
// be live and its administrator active, and the request one of the
// plugin's declared operations or the relay.
func (m *Module) VerifyToken(r *http.Request, token string) (platform.User, int, string) {
	var u platform.User
	var raw []byte
	var holder *string
	var plugin string
	var forTenant tenant.ID
	err := m.DB.QueryRow(r.Context(), `SELECT COALESCE(u.id::text,''),COALESCE(u.username,''),COALESCE(u.role,''),t.operations,t.user_id::text,t.plugin_id,t.for_tenant FROM plugin_tokens t LEFT JOIN users u ON u.id=t.user_id
WHERE t.digest=$1 AND t.expires_at>now() AND (t.user_id IS NULL OR u.status='active')`, tokenDigest(token)).Scan(&u.ID, &u.Username, &u.Role, &raw, &holder, &plugin, &forTenant)
	if err != nil || (holder != nil && u.ID == "") {
		return u, 401, "Plugin credentials expired with their call"
	}
	if r.Method == "POST" && r.URL.Path == relayPath {
		if holder == nil || forTenant > tenant.Platform {
			// An egress-only token (a workspace connection's background
			// run) acts for nobody: it only relays. So does a tenant's
			// here: the relay asks the token, not the person.
			u = platform.User{Username: "plugin:" + plugin}
		}
		return u, 0, ""
	}
	if holder == nil {
		return u, 403, "This plugin run acts for nobody, so it may not call WeManageIt"
	}
	var ops []Operation
	_ = json.Unmarshal(raw, &ops)
	for _, op := range ops {
		if op.Method == r.Method && pathMatches(op.Path, r.URL.Path) && !grantsReserved(r.URL.Path) {
			return u, 0, ""
		}
	}
	return u, 403, fmt.Sprintf("This plugin may not call %s %s: it is not in the plugin's permissions", r.Method, r.URL.Path)
}

// pathMatches matches a request path against an operation's path, whose
// {name} segments match one segment and {name...} the rest.
func pathMatches(pattern, path string) bool {
	ps, xs := strings.Split(pattern, "/"), strings.Split(path, "/")
	for i, p := range ps {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "...}") {
			return i < len(xs)
		}
		if i >= len(xs) {
			return false
		}
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			if xs[i] == "" {
				return false
			}
			continue
		}
		if p != xs[i] {
			return false
		}
	}
	return len(ps) == len(xs)
}

// RelayInput is a request a handler makes through an agent.
type RelayInput struct {
	Method  string     `json:"method"`
	URL     string     `json:"url"`
	Headers [][]string `json:"headers"`
	// Body is base64.
	Body string `json:"body"`
}

// RelayOutput is the response the agent's server got.
type RelayOutput struct {
	Status  int        `json:"status"`
	Headers [][]string `json:"headers"`
	Body    string     `json:"body"`
}

// relayCall relays a handler's request to a host its token routes through
// an agent.
func (m *Module) relayCall(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "wmip_") {
		platform.Error(w, 403, "Only running plugins use the relay")
		return
	}
	var raw []byte
	var plugin, conn, credential string
	var login, tool bool
	var forTenant tenant.ID
	if err := m.DB.QueryRow(r.Context(), `SELECT relay,plugin_id,connection,login,credential,tool,for_tenant FROM plugin_tokens WHERE digest=$1 AND expires_at>now()`, tokenDigest(token)).Scan(&raw, &plugin, &conn, &login, &credential, &tool, &forTenant); err != nil {
		platform.Error(w, 401, "Plugin credentials expired with their call")
		return
	}
	relay := map[string]string{}
	_ = json.Unmarshal(raw, &relay)
	r.Body = http.MaxBytesReader(w, r.Body, 3<<20)
	var in RelayInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if tool && !readsOnly(in) {
		platform.Error(w, 403, "A plugin's tool only reads: it sends GET and HEAD requests without a body or a method override")
		return
	}
	target, err := url.Parse(in.URL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" || target.User != nil {
		platform.Error(w, 400, "Relay an http or https address")
		return
	}
	agent, ok := relay[target.Host]
	if !ok {
		agent, ok = relay[target.Hostname()]
		if ok && (agent == corePrefix || strings.HasPrefix(agent, pinPrefix)) && !defaultPort(target) {
			// A host Core reaches itself is reached on its own port only, as a
			// handler's direct hosts are (hostPort), not on any port of it.
			ok = false
		}
	}
	if !ok {
		platform.Error(w, 403, fmt.Sprintf("This plugin does not relay requests to %s", target.Host))
		return
	}
	body, err := base64.StdEncoding.DecodeString(in.Body)
	if err != nil {
		platform.Error(w, 400, "The request body must be base64")
		return
	}
	header := http.Header{}
	for _, kv := range in.Headers {
		if len(kv) == 2 {
			header.Add(kv[0], kv[1])
		}
	}
	var res *http.Response
	if agent == credentialPrefix {
		// A node handler's Credential, which Credentials v2 adds (nodes.go).
		res, err = m.credentialRequest(r.Context(), credential, in.Method, target.String(), header, body)
	} else {
		res, err = m.relayed(r.Context(), w, plugin, conn, login, forTenant, agent, in, target, header, body)
		if res == nil && err == nil {
			return
		}
	}
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.writeRelayed(w, res)
}

// readsOnly says a relayed request is a plain read: GET or HEAD, with no
// body and no header or query parameter that asks the service for another
// method.
func readsOnly(in RelayInput) bool {
	if (in.Method != http.MethodGet && in.Method != http.MethodHead) || in.Body != "" {
		return false
	}
	for _, kv := range in.Headers {
		if len(kv) > 0 && overridesMethod(kv[0]) {
			return false
		}
	}
	u, err := url.Parse(in.URL)
	if err != nil {
		return false
	}
	// A query that does not parse may still mean something to the service.
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for k := range query {
		if overridesMethod(k) {
			return false
		}
	}
	return true
}

// overridesMethod says a header or a query parameter is one frameworks read
// a request's real method from, however it is written: X-HTTP-Method-Override,
// x_http_method_override, _method, _method[].
func overridesMethod(name string) bool {
	name, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(name)), "[")
	switch strings.Trim(strings.ReplaceAll(name, "_", "-"), "-") {
	case "http-method-override", "x-http-method-override", "x-http-method", "x-method-override", "x-original-method", "x-forwarded-method", "http-method", "method-override":
		return true
	case "method":
		// Only as _method: a plain "method" is an ordinary filter.
		return strings.HasPrefix(name, "_")
	}
	return false
}

// defaultPort says a URL names no port or its scheme's own.
func defaultPort(u *url.URL) bool {
	p := u.Port()
	return p == "" || (p == "443" && u.Scheme == "https") || (p == "80" && u.Scheme == "http")
}

// relayed makes a handler's request through Core or an agent; a nil
// response and error means it already answered.
func (m *Module) relayed(ctx context.Context, w http.ResponseWriter, plugin, conn string, login bool, forTenant tenant.ID, agent string, in RelayInput, target *url.URL, header http.Header, body []byte) (*http.Response, error) {
	e, err := m.egressContext(ctx, plugin, conn, login, forTenant)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return nil, nil
	}
	var res *http.Response
	pin, pinned := strings.CutPrefix(agent, pinPrefix)
	if !pinned {
		pin = ""
	}
	switch {
	case pinned || agent == corePrefix:
		// Core makes the request itself (credentials.go): pinned, or with
		// a credential it holds, through the guard.
		res, err = m.coreRequest(ctx, e, pin, in.Method, target.String(), header, body)
	case m.Agents == nil:
		platform.Error(w, 503, "Agents are not available")
		return nil, nil
	default:
		// The agent's server makes it; Core adds any credential it holds.
		req, rerr := http.NewRequestWithContext(ctx, in.Method, target.String(), nil)
		if rerr != nil {
			platform.Error(w, 400, "Relay an http or https address")
			return nil, nil
		}
		req.Header = header
		if _, err = m.authorizeRequest(ctx, e, req, false); err == nil {
			res, err = m.Agents.Relay(ctx, agent, in.Method, req.URL.String(), req.Header, body)
		}
	}
	return res, err
}

// writeRelayed answers the relay with a response.
func (m *Module) writeRelayed(w http.ResponseWriter, res *http.Response) {
	defer res.Body.Close()
	got, err := io.ReadAll(io.LimitReader(res.Body, 8<<20+1))
	if err != nil {
		platform.Error(w, 502, "The relayed response was cut off: "+err.Error())
		return
	}
	if len(got) > 8<<20 {
		platform.Error(w, 502, "The relayed response is larger than 8 MiB")
		return
	}
	out := RelayOutput{Status: res.StatusCode, Headers: [][]string{}, Body: base64.StdEncoding.EncodeToString(got)}
	for k, vs := range res.Header {
		for _, v := range vs {
			out.Headers = append(out.Headers, []string{k, v})
		}
	}
	platform.JSON(w, 200, out)
}
