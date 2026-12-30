package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Builder nodes (plugin API 7, docs/design/plugin-api-7.md). The Flow
// engine builds nodes from installed plugins' manifests (NodePlugins),
// sends declarative requests through a plugin's connection (NodeRequest),
// runs node handlers (RunNode) and serves icons. A node reaches its service
// through one of two things: a workspace Credential, which Credentials v2
// adds at egress, or the plugin's own connection, used as API 4–6 Flow
// steps use it but with the run owner's own rights in the workspace.

const nodesSchema = `ALTER TABLE plugin_tokens ADD COLUMN IF NOT EXISTS credential text NOT NULL DEFAULT '';
ALTER TABLE plugin_tokens ADD COLUMN IF NOT EXISTS tool boolean NOT NULL DEFAULT false;`

// credentialPrefix marks a relayed host Core reaches with the node's
// Credential, through Credentials v2.
const credentialPrefix = "credential:"

// NodePlugin is an installed plugin whose manifest the Builder reads.
type NodePlugin struct {
	ID       string
	Name     string
	Version  string
	Tier     string
	Manifest pluginkit.Manifest
}

// nodeCache keeps NodePlugins for a few seconds: node types are looked up
// for every node a run checks.
type nodeCache struct {
	mu   sync.Mutex
	at   time.Time
	list []NodePlugin
}

// nodeCacheFor is how long NodePlugins is kept; installs and removals on
// this Core forget it at once.
const nodeCacheFor = 10 * time.Second

// NodePlugins lists the installed plugins that add nodes: API 7 nodes, and
// the Flow steps and events of API 4–6 plugins.
func (m *Module) NodePlugins(ctx context.Context) ([]NodePlugin, error) {
	m.nodes.mu.Lock()
	defer m.nodes.mu.Unlock()
	if m.nodes.list != nil && time.Since(m.nodes.at) < nodeCacheFor {
		return m.nodes.list, nil
	}
	ps, err := m.Plugins(ctx)
	if err != nil {
		return nil, err
	}
	out := []NodePlugin{}
	types := []connresources.Type{}
	installed := map[string]bool{}
	for _, p := range ps {
		installed[p.ID] = true
	}
	for id, b := range m.Builtins {
		if b != nil && !installed[id] {
			out = append(out, NodePlugin{ID: id, Name: b.Manifest.Name, Version: "built-in", Tier: TierOfficial, Manifest: b.Manifest})
		}
	}
	for _, p := range ps {
		mf := p.Manifest
		steps := mf.Contributes != nil && len(mf.Contributes.FlowSteps) > 0
		if mf.API < 4 || len(mf.Nodes) == 0 && !steps && len(mf.Events) == 0 && len(mf.Credentials) == 0 {
			continue
		}
		out = append(out, NodePlugin{ID: p.ID, Name: mf.Name, Version: p.Version, Tier: p.Tier, Manifest: mf})
		if mf.API >= 7 {
			for _, c := range mf.Credentials {
				types = append(types, connresources.PluginCredentialType(p.ID, c))
			}
		}
	}
	connresources.SetPluginTypes(types)
	m.nodes.list, m.nodes.at = out, time.Now()
	return out, nil
}

// forgetNodes makes NodePlugins read the plugins again.
func (m *Module) forgetNodes() {
	m.nodes.mu.Lock()
	m.nodes.list = nil
	m.nodes.mu.Unlock()
	if m.NodesChanged != nil {
		m.NodesChanged()
	}
}

// NodeAccess is one node run's use of a plugin.
type NodeAccess struct {
	// UserID is whom the run acts as, with their own rights.
	UserID string
	// Workspace is the Flow's workspace.
	Workspace string
	Plugin    string
	// Connection is a connection's ID or name, "" for a plugin's only
	// connection; unused when Credential is set.
	Connection string
	// Credential is the workspace Credential the node uses instead.
	Credential *credentials.Use
	// Action is the operation's read, write or infra, and WorkspaceRole
	// what it asks of the caller in a workspace connection's workspace.
	Action, WorkspaceRole string
	// Flow, Node and Run name the use in Activity.
	Flow, Node, Run string
}

// nodeUser loads the user a node run acts as, with their own role.
func (m *Module) nodeUser(ctx context.Context, id string) (platform.User, error) {
	var u platform.User
	if m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, id).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return u, errors.New("Plugin nodes run for an active user; whoever owns this run is not one")
	}
	return u, nil
}

// nodeRole is the least workspace role an operation needs on a workspace's
// connection: operator for reads, admin for changes, unless the operation
// says operator.
func nodeRole(a NodeAccess) string {
	if a.WorkspaceRole != "" {
		return a.WorkspaceRole
	}
	if a.Action == "read" {
		return "operator"
	}
	return "admin"
}

// nodeConnection checks the run's owner may use the connection a node
// names in the Flow's workspace, and loads it: an instance administrator
// may use any; others a connection of the Flow's own workspace (or one
// with a scope bound to it) with the role the operation needs.
func (m *Module) nodeConnection(ctx context.Context, a NodeAccess) (context.Context, *Installed, string, map[string]string, connGrant, error) {
	p, values, err := m.Plugin(ctx, a.Plugin)
	if err != nil {
		return ctx, nil, "", nil, connGrant{}, err
	}
	u, err := m.nodeUser(ctx, a.UserID)
	if err != nil {
		return ctx, nil, "", nil, connGrant{}, err
	}
	ctx = platform.WithUser(ctx, u)
	conn, err := m.stepConnection(ctx, &p, a.Connection)
	if err != nil {
		return ctx, nil, "", nil, connGrant{}, err
	}
	g, err := m.authorize(ctx, &p, conn, "", nodeRole(a))
	if err != nil {
		return ctx, nil, "", nil, g, err
	}
	if !g.Admin && g.Workspace != a.Workspace {
		return ctx, nil, "", nil, g, fmt.Errorf("The %s connection belongs to another workspace", p.Manifest.Name)
	}
	if p.Manifest.Connection.Multiple {
		var ok bool
		if values, ok, err = m.connectionValues(ctx, &p, conn); err != nil {
			return ctx, nil, "", nil, g, err
		}
		p.Configured = ok
	}
	if !p.Configured {
		return ctx, nil, "", nil, g, fmt.Errorf("Connect %s first: its setup is incomplete", p.Manifest.Name)
	}
	return ctx, &p, conn, values, g, nil
}

// NodeConnection is what $credential shows a node using the plugin's
// connection: its values that are not secret.
func (m *Module) NodeConnection(ctx context.Context, a NodeAccess) (map[string]any, error) {
	_, p, _, values, _, err := m.nodeConnection(ctx, a)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	held := p.Manifest.HeldFields()
	for _, f := range p.Manifest.Connection.Fields {
		if f.Type == "secret" || f.Type == "sharedValue" || held[f.ID] || values[f.ID] == "" {
			continue
		}
		out[f.ID] = fieldValue(f, values[f.ID])
	}
	return out, nil
}

// NodeRequest sends a declarative node's request through the plugin's
// connection, as the plugin's handlers would: only to the hosts the
// connection's egress names, through an agent where it says so, trusting
// a pinned certificate, and with the credentials Core holds added.
func (m *Module) NodeRequest(ctx context.Context, a NodeAccess, req *http.Request) (*http.Response, error) {
	ctx, p, conn, values, g, err := m.nodeConnection(ctx, a)
	if err != nil {
		return nil, err
	}
	if g.Owner != "" {
		if err := checkWorkspaceHosts(&p.Manifest, values, g.Private); err != nil {
			return nil, err
		}
	}
	var route *pluginkit.Route
	for _, r := range p.Manifest.Routes(values) {
		if strings.EqualFold(r.Host, req.URL.Host) || pluginkit.HostMatches(r.Host, req.URL.Hostname()) {
			r := r
			route = &r
			break
		}
	}
	if route == nil {
		return nil, fmt.Errorf("%s may not reach %s", p.Manifest.Name, req.URL.Host)
	}
	var body []byte
	if req.Body != nil {
		if body, err = io.ReadAll(io.LimitReader(req.Body, 8<<20+1)); err != nil {
			return nil, err
		}
		if len(body) > 8<<20 {
			return nil, errors.New("the request body is larger than 8 MiB")
		}
	}
	e := &egressFor{Plugin: p, Connection: conn, Values: values, Private: g.Private}
	if route.Via == "" {
		return m.coreRequest(ctx, e, route.Pin, req.Method, req.URL.String(), req.Header, body)
	}
	if m.Agents == nil {
		return nil, errors.New("Agents are not available")
	}
	agent, err := m.agentFor(ctx, route.Via)
	if err != nil {
		return nil, err
	}
	out := req.Clone(ctx)
	if _, err = m.authorizeRequest(ctx, e, out, false); err != nil {
		return nil, err
	}
	return m.Agents.Relay(ctx, agent, req.Method, out.URL.String(), out.Header, body)
}

// RunNode runs a node handler (or an optionsFrom, poll or subscribe
// handler) for a node run, with input as its args, and returns what it
// returned. With a Credential, requests to its hosts go through Core,
// which adds it; the handler never sees it.
func (m *Module) RunNode(ctx context.Context, a NodeAccess, handler string, input map[string]any) (json.RawMessage, error) {
	var packed []byte
	if err := m.DB.QueryRow(ctx, `SELECT bundle FROM plugins WHERE id=$1`, a.Plugin).Scan(&packed); err != nil {
		return nil, errNotInstalled
	}
	inv := invocation{Purpose: "node"}
	var p *Installed
	values := map[string]string{}
	if a.Credential != nil {
		installed, _, err := m.Plugin(ctx, a.Plugin)
		if err != nil {
			return nil, err
		}
		u, err := m.nodeUser(ctx, a.UserID)
		if err != nil {
			return nil, err
		}
		ctx, p = platform.WithUser(ctx, u), &installed
		inv.Workspace, inv.Credential = a.Workspace, a.Credential
		inv.Caller = &Caller{ID: u.ID, Username: u.Username, Role: u.Role}
	} else {
		var conn string
		var g connGrant
		var err error
		if ctx, p, conn, values, g, err = m.nodeConnection(ctx, a); err != nil {
			return nil, err
		}
		u := platform.ContextUser(ctx)
		inv.Connection, inv.Owner, inv.Private, inv.Workspace, inv.WorkspaceRole = conn, g.Owner, g.Private, g.Workspace, g.Role
		inv.Caller = &Caller{ID: u.ID, Username: u.Username, Role: u.Role}
	}
	h, ok := p.Manifest.Handlers[handler]
	if !ok {
		return nil, fmt.Errorf("%s has no handler %q", p.Manifest.Name, handler)
	}
	if n, o, guarded := p.Manifest.GuardedOperation(handler); guarded && p.Manifest.API >= 12 {
		// A guarded operation's handler runs only after its guards pass
		// for the run's owner, at the moment it runs (API 12).
		if a.Credential != nil {
			return nil, fmt.Errorf("%s: %s runs only with the plugin's connection", p.Manifest.Name, o.Title)
		}
		if err := m.guardNode(ctx, p, values, n, o, platform.ContextUser(ctx)); err != nil {
			m.auditNode(ctx, a, p, handler, err)
			return nil, err
		}
		inv.Guarded = true
	}
	inv.Tier, inv.Mode = p.Tier, h.Mode
	if h.Mode == "node" {
		// Host functions see a node handler as a change, as a write's.
		inv.Mode = "write"
	}
	inv.Environments = m.environments(ctx, p, inv.Connection, values, inv, input)
	if inv.Guarded && p.Manifest.API >= 24 && inv.Caller.Role == "admin" {
		// API 24: a guarded operation waits for an Approval that names every
		// item's parameters, so the server an administrator's Flow names in
		// one is chosen as on the plugin's page.
		inv.Environments = append(inv.Environments, itemServers(input)...)
	}
	inv.Binds = chosenBinds(&p.Manifest, values)
	ctx = withInvocation(ctx, inv)
	b, err := pluginkit.Read(packed)
	if err != nil {
		return nil, err
	}
	timeout := m.WriteTimeout
	if h.Mode == "read" {
		timeout = m.ReadTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := m.execute(ctx, b, handler, h, input, values)
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	if h.Mode != "read" {
		m.auditNode(ctx, a, p, handler, err)
	}
	if err != nil {
		return nil, err
	}
	return res.Result, nil
}

// itemServers are the servers the items of a node's run name in their
// environmentId parameter.
func itemServers(input map[string]any) []string {
	out := []string{}
	items, _ := input["items"].([]any)
	for _, it := range items {
		row, _ := it.(map[string]any)
		if p, _ := row["parameters"].(map[string]any); p != nil {
			if env, _ := p["environmentId"].(string); env != "" {
				out = append(out, env)
			}
		}
	}
	return out
}

// GuardNode checks a guarded operation's guards (API 12, api12nodes.go)
// for the run's owner before the Flow asks for its Approval, so a run its
// owner could not do is refused before anyone is asked. RunNode checks
// them again when the handler runs.
func (m *Module) GuardNode(ctx context.Context, a NodeAccess, node, operation string) error {
	ctx, p, _, values, _, err := m.nodeConnection(ctx, a)
	if err != nil {
		return err
	}
	for _, n := range p.Manifest.Nodes {
		for _, o := range n.Operations {
			if n.ID == node && o.ID == operation && o.Guarded() && p.Manifest.API >= 12 {
				return m.guardNode(ctx, p, values, n, o, platform.ContextUser(ctx))
			}
		}
	}
	return nil
}

// guardNode is a guarded operation's checks for u: the connection's
// switch, the plugin's right and the Change Calendar, as guard does for a
// handler a person calls.
func (m *Module) guardNode(ctx context.Context, p *Installed, values map[string]string, n pluginkit.Node, o pluginkit.Operation, u platform.User) error {
	label := p.Manifest.Name + ": " + o.Title
	if o.EnabledBy != "" && strings.TrimSpace(values[o.EnabledBy]) != "true" {
		field := o.EnabledBy
		for _, f := range p.Manifest.Connection.Fields {
			if f.ID == o.EnabledBy {
				field = f.Label
			}
		}
		return refuse(403, "%s is off for this connection. An administrator turns on %s in the connection's settings.", label, field)
	}
	if o.Right != "" {
		r, _ := p.Manifest.RightOf(o.Right)
		if u.ID == "" || m.Host.HoldsRight == nil || !m.Host.HoldsRight(ctx, u.ID, pluginkit.RightName(p.ID, o.Right)) {
			return refuse(403, "%s needs the %s right (%s), which %s does not hold", label, r.Label, pluginkit.RightName(p.ID, o.Right), orUser(u.Username))
		}
	}
	if o.Change {
		if m.Host.ChangeGate == nil {
			return refuse(503, "The Change Calendar is unavailable, so %s cannot run", label)
		}
		// A Flow's change is an automation's, so a freeze on automatic
		// changes holds it, as it holds WeManageIt's own Flow nodes.
		actx := platform.WithChangeOrigin(ctx, platform.OriginAutomation)
		if err := m.Host.ChangeGate(actx, u, "plugin."+p.ID+"."+n.ID+"."+o.ID, truncate(label, 300), nil); err != nil {
			return refuse(409, "The Change Calendar does not allow this now: %s", err.Error())
		}
	}
	return nil
}

func orUser(name string) string {
	if name == "" {
		return "whoever runs it"
	}
	return name
}

// auditNode records a node's change in Activity as plugin.node.
func (m *Module) auditNode(ctx context.Context, a NodeAccess, p *Installed, what string, err error) {
	u := platform.ContextUser(ctx)
	outcome := "success"
	if err != nil {
		outcome = "failure: " + err.Error()
	}
	if len(outcome) > 300 {
		outcome = outcome[:300]
	}
	details := map[string]any{"flow": a.Flow, "node": a.Node, "run": a.Run, "action": a.Action}
	if a.Credential != nil {
		details["credential"] = a.Credential.Credential
	} else {
		details["connection"] = m.connectionName(ctx, p, a.Connection)
	}
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "plugin.node",
		Resource: p.ID + "/" + what, Outcome: outcome, Details: details})
}

// AuditNodeRequest records a declarative node's change in Activity.
func (m *Module) AuditNodeRequest(ctx context.Context, a NodeAccess, operation string, err error) {
	p, _, perr := m.Plugin(ctx, a.Plugin)
	if perr != nil {
		return
	}
	if u, uerr := m.nodeUser(ctx, a.UserID); uerr == nil {
		ctx = platform.WithUser(ctx, u)
	}
	m.auditNode(ctx, a, &p, operation, err)
}

// credentialRelay adds a node Credential's hosts to a handler call's
// relay: Core sends requests to them with the Credential added.
func (m *Module) credentialRelay(ctx context.Context, inv invocation, relay map[string]string) error {
	if inv.Credential == nil {
		return nil
	}
	if m.Credentials == nil {
		return errors.New("Credentials are not available")
	}
	info, err := m.Credentials.Describe(ctx, *inv.Credential)
	if err != nil {
		return err
	}
	for _, h := range info.AllowedHosts {
		if !strings.HasPrefix(h, "*.") {
			relay[h] = credentialPrefix
		}
	}
	return nil
}

// credentialRequest sends a handler's relayed request with the node's
// Credential.
func (m *Module) credentialRequest(ctx context.Context, raw, method, target string, header http.Header, body []byte) (*http.Response, error) {
	var use credentials.Use
	if json.Unmarshal([]byte(raw), &use) != nil || use.Credential == "" {
		return nil, errors.New("This plugin call has no Credential")
	}
	if m.Credentials == nil {
		return nil, errors.New("Credentials are not available")
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, vs := range header {
		if k := http.CanonicalHeaderKey(k); k == "Host" || k == "Authorization" || k == "Cookie" {
			continue
		}
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	return m.Credentials.Do(ctx, use, req)
}

// VerifyNodeHook checks a webhook trigger's request as the plugin's
// webhooks are checked.
func (m *Module) VerifyNodeHook(h pluginkit.WebhookTrigger, secret string, r *http.Request, body []byte) bool {
	return verifyWebhook(&pluginkit.Webhook{Verify: h.Verify, Header: h.Header, Prefix: h.Prefix, Encoding: h.Encoding, Format: h.Format}, secret, r, body)
}

// icon serves a plugin's or its node's SVG icon, checked again, as an
// image that runs nothing.
func (m *Module) icon(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	var packed []byte
	var raw []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT bundle,manifest FROM plugins WHERE id=$1`, r.PathValue("id")).Scan(&packed, &raw); err != nil {
		platform.Error(w, 404, "Plugin not found")
		return
	}
	var mf pluginkit.Manifest
	name := path.Clean(r.PathValue("path"))
	if json.Unmarshal(raw, &mf) != nil || !slices.Contains(mf.Icons(), name) {
		platform.Error(w, 404, "No such icon")
		return
	}
	b, err := pluginkit.Read(packed)
	if err != nil || pluginkit.CheckIcon(b.Files[name]) != nil {
		platform.Error(w, 404, "No such icon")
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(b.Files[name])
}

// NodeConnectionChoice is a connection a node may use, for the picker.
type NodeConnectionChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Workspace is the connection's own workspace, "" for an instance one.
	Workspace string `json:"workspace"`
}

// nodeConnections lists the connections of a plugin the caller may use in
// a Flow of a workspace (?workspaceId=).
func (m *Module) nodeConnections(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		b, ok := m.builtin(r.Context(), r.PathValue("id"))
		if !ok {
			platform.Error(w, 404, "Plugin not found")
			return
		}
		// A built-in's connections are shared infrastructure: only
		// administrators choose them.
		out := []NodeConnectionChoice{}
		if platform.CurrentUser(r).Role == "admin" && b.List != nil {
			list, err := b.List(r.Context())
			if err != nil {
				platform.Error(w, 500, "Could not list connections")
				return
			}
			for _, c := range list {
				out = append(out, NodeConnectionChoice{ID: c[0], Name: c[1]})
			}
		}
		platform.JSON(w, 200, out)
		return
	}
	ws := r.URL.Query().Get("workspaceId")
	out := []NodeConnectionChoice{}
	if !p.Manifest.Connection.Multiple {
		if _, err := m.authorize(r.Context(), &p, "", "", "operator"); err == nil {
			out = append(out, NodeConnectionChoice{Name: p.Manifest.Name})
		}
		platform.JSON(w, 200, out)
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,COALESCE(workspace_id::text,'') FROM plugin_connections WHERE plugin=$1 ORDER BY name`, p.ID)
	if err != nil {
		platform.Error(w, 500, "Could not list connections")
		return
	}
	var all []NodeConnectionChoice
	for rows.Next() {
		var c NodeConnectionChoice
		if rows.Scan(&c.ID, &c.Name, &c.Workspace) == nil {
			all = append(all, c)
		}
	}
	rows.Close()
	for _, c := range all {
		g, err := m.authorize(r.Context(), &p, c.ID, "", "operator")
		if err == nil && (g.Admin || g.Workspace == ws) {
			out = append(out, c)
		}
	}
	platform.JSON(w, 200, out)
}

// credentialOf is the Credential a call's token may use, as JSON.
func credentialOf(inv invocation) string {
	if inv.Credential == nil {
		return ""
	}
	raw, _ := json.Marshal(inv.Credential)
	return string(raw)
}
