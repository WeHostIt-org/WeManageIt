package flows

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/probe"
)

// Flows inside a tenant (docs/FLOWS.md, "Inside a Tenant"). A tenant's
// Flows are its own: its Operators make them, they run as the member who
// last saved them, and every call they make into Core passes the tenant
// gate as that member. What a node may be is a list, not a ban: a node type
// that is not on it, a new one included, does not exist there. Everything
// that runs a program, opens a Credential or reaches the platform's Servers,
// files, AI providers, plugins or approvals is left out.

// tenantNodes are the node types a tenant's Flows may use.
var tenantNodes = map[string]bool{
	"trigger.manual": true, "trigger.schedule": true, "trigger.webhook": true, "trigger.error": true,
	"core.aggregate": true, "core.code": true, "core.crypto": true, "core.dateTime": true, "core.set": true, "core.filter": true,
	"core.html": true, "core.limit": true, "core.markdown": true, "core.dedupe": true, "core.sort": true, "core.splitOut": true,
	"core.summarize": true, "core.xml": true,
	"core.compare": true, "core.if": true, "core.loop": true, "core.merge": true, "core.noop": true, "core.respond": true,
	"core.subflow": true, "core.stopAndError": true, "core.switch": true, "core.wait": true,
	"core.http": true, "wmi.incident": true, "wmi.page": true, workloadType: true,
}

// TenantGate is what Flows inside tenants need of the tenancy module.
type TenantGate struct {
	// Operates reports whether a person may change and run the Flows of a
	// tenant now: a member whose role reaches it, while the platform has
	// not withheld Flows.
	Operates func(ctx context.Context, id tenant.ID, userID string) bool
	// Slug names the tenant in its webhooks' addresses.
	Slug func(ctx context.Context, id tenant.ID) (string, error)
	// Egress are the outside hosts the tenant may reach.
	Egress func(ctx context.Context, id tenant.ID) ([]string, error)
	// Secret opens one of the tenant's Secrets for a request.
	Secret func(ctx context.Context, id tenant.ID, name string) (string, error)
	// Call marks ctx as a run's own call into Core, which the gate takes
	// without a browser session or address.
	Call func(ctx context.Context) context.Context
	// Failed tells the person a run acts as that it failed.
	Failed func(ctx context.Context, id tenant.ID, userID, flowID, flow, reason string)
}

func inTenant(ctx context.Context) bool { return tenant.Of(ctx) != tenant.Platform }

// tenantWorkspace stands for the workspace of a tenant's Flows, so names are
// unique in each tenant and a Flow finds only the tenant's others.
func tenantWorkspace(id tenant.ID) string {
	return fmt.Sprintf("00000000-0000-4000-9001-%012x", int64(id))
}

const tenantGrant = "tenant-flows:"

// grantOf is the delegation a run of the tenant of ctx is queued with. Jobs
// checks it again before every execution (TenantPermits).
func grantOf(ctx context.Context) string { return tenantGrant + tenant.Of(ctx).String() + ":execute" }

// TenantPermits answers a delegation of a tenant's Flows; known is false
// for every other one.
func (m *Module) TenantPermits(ctx context.Context, userID, grant string) (ok, known bool) {
	rest, known := strings.CutPrefix(grant, tenantGrant)
	if !known {
		return false, false
	}
	n, err := strconv.ParseInt(strings.TrimSuffix(rest, ":execute"), 10, 64)
	return err == nil && tenant.ID(n).Valid() && m.operates(ctx, tenant.ID(n), userID), true
}

func (m *Module) operates(ctx context.Context, id tenant.ID, userID string) bool {
	return m.Tenants.Operates != nil && userID != "" && m.Tenants.Operates(tenant.AsPlatform(ctx), id, userID)
}

// opened serves a route inside tenants too. The gate has checked the
// person's role for the route; here the request is raised for the tenant's
// Flows only, as authorize raises a workspace member's for one Flow, so the
// handler and Jobs take it, with the person's own role kept beside it.
func (m *Module) opened(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if !inTenant(ctx) {
			h(w, r)
			return
		}
		u := platform.CurrentUser(r)
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: grantOf(ctx), Role: u.Role})
		u.Role = "admin"
		h(w, r.WithContext(platform.WithUser(ctx, u)))
	}
}

// asTenantsWork is ctx for queueing and cancelling a tenant's runs: Core's
// own work, which the database does not confine, as the same tenant. What
// it acts on was read confined.
func asTenantsWork(ctx context.Context) context.Context {
	if !inTenant(ctx) {
		return ctx
	}
	// The Change Calendar decides what a run does to Servers when it does
	// it; that a Flow runs is the tenant's own affair.
	return platform.WithChangeChecked(tenant.With(tenant.AsPlatform(ctx), tenant.Of(ctx)))
}

// callerLevel is the caller's own level on a Flow (workspaces.ItemLevel);
// inside a tenant the role the gate gave says it.
func (m *Module) callerLevel(ctx context.Context, flowID string) int {
	if inTenant(ctx) {
		if workspaces.Caller(ctx).Role == "operator" {
			return 3
		}
		return 1
	}
	level, _ := workspaces.CallerItemLevel(ctx, m.DB, "flow", flowID)
	return level
}

// checkTenantGraph refuses what a tenant's Flow may not hold. Every plan
// passes it, and every execution checks its plan again.
func checkTenantGraph(ctx context.Context, g *Graph) error {
	if !inTenant(ctx) || g == nil {
		return nil
	}
	var bad []string
	for i := range g.Nodes {
		n := &g.Nodes[i]
		say := func(why string) { bad = append(bad, "Node "+n.Name+": "+why) }
		switch {
		case !tenantNodes[n.Type]:
			say("this kind of node is not available in your tenant")
			continue
		case len(n.Credentials) > 0 || paramString(n, "authentication") == "credential":
			say("credentials are not available in your tenant; name a Secret in a header instead")
		}
		switch n.Type {
		case "core.code":
			if codeMode(n) != "javascript" {
				say("only JavaScript in the page's own mode runs in your tenant")
			}
		case "trigger.webhook":
			if a := optionOr(n, "auth", "token"); a != "signature" && a != "none" {
				say("choose a signature or no authentication")
			}
		case "core.http":
			if t := paramString(n, "bodyType"); t == "binary" || t == "multipart" {
				say("files are not available in your tenant's Flows")
			}
			if err := checkSecretHeaders(n); err != nil {
				say(err.Error())
			}
		}
	}
	for _, items := range g.PinData {
		if len(binaryIDs([][]Item{items})) > 0 {
			bad = append(bad, "Files are not available in your tenant's Flows")
			break
		}
	}
	if len(bad) > 0 {
		return &Problems{List: bad}
	}
	return nil
}

// checkTenantPlan is checkTenantGraph for all a plan holds.
func checkTenantPlan(ctx context.Context, p plan) error {
	if !inTenant(ctx) {
		return nil
	}
	if p.Kind != KindGraph || p.Graph == nil || len(p.Subflows) > 0 || len(p.Steps) > 0 {
		return errTenantOpenFlow
	}
	if err := checkTenantGraph(ctx, p.Graph); err != nil {
		return err
	}
	for _, g := range p.SubGraphs {
		if err := checkTenantGraph(ctx, &g); err != nil {
			return err
		}
	}
	return nil
}

var (
	errTenantOpenFlow = errors.New("Flows in your tenant are made of nodes; OpenFlow definitions run on the platform only")
	errTenantFiles    = errors.New("files are not available in your tenant's Flows")
)

// tenantNodeSpecs are the node types a tenant's editor offers, without what
// they do not take there.
func tenantNodeSpecs() []NodeSpec {
	out := []NodeSpec{}
	for name := range tenantNodes {
		t := nodeTypes[name]
		if t == nil {
			continue
		}
		s := t.Spec()
		s.Credentials = nil
		drop, only := []string{}, map[string][]string{}
		switch name {
		case "core.code":
			s.ChildJob = false
			only["mode"] = []string{"javascript"}
		case "trigger.webhook":
			only["auth"] = []string{"signature", "none"}
		case "core.http":
			drop = []string{"authentication", "binaryProperty", "fileField", "responseProperty"}
			only["bodyType"] = []string{"none", "json", "form", "raw"}
			only["responseFormat"] = []string{"auto", "json", "text"}
		case "wmi.incident":
			drop = []string{"assetIds", "resources"}
		case "wmi.page":
			drop = []string{"resources"}
		}
		params := []ParamSpec{}
		for _, p := range s.Parameters {
			if slices.Contains(drop, p.Name) {
				continue
			}
			if keep, ok := only[p.Name]; ok {
				p.Options = keep
				p.Choices = slices.DeleteFunc(slices.Clone(p.Choices), func(c Choice) bool { return !slices.Contains(keep, str(c.Value)) })
				if !slices.Contains(keep, str(p.Default)) {
					p.Default = keep[0]
				}
			}
			if name == "core.http" && p.Name == "headers" {
				p.Description = "A value may name one of the tenant's Secrets, such as Bearer ${secret:API_TOKEN}, when the URL's host is written out."
			}
			params = append(params, p)
		}
		s.Parameters = params
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b NodeSpec) int { return strings.Compare(a.Group+a.Title, b.Group+b.Title) })
	return out
}

// tenantClient sends a tenant's requests: to public addresses only, never
// the hosts the Flow settings allow the platform, and only to the hosts the
// tenant may reach. Every connection is checked, redirects' too.
func (m *Module) tenantClient(ctx context.Context, timeout time.Duration) *http.Client {
	dial := probe.GuardedDialer(false, 15*time.Second)
	id := tenant.Of(ctx)
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: timeout, MaxIdleConnsPerHost: 4, IdleConnTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, _ := net.SplitHostPort(address)
			if m.Tenants.Egress == nil {
				return nil, netguard.ErrHost
			}
			hosts, err := m.Tenants.Egress(ctx, id)
			if err != nil {
				return nil, err
			}
			if !netguard.HostAllowed(hosts, strings.Trim(host, "[]")) {
				return nil, netguard.ErrHost
			}
			return dial.DialContext(ctx, network, address)
		}},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errScheme
			}
			return nil
		}}
}

// WebhookInfo is a Webhook node's address, below Core's own.
type WebhookInfo struct {
	Path string `json:"path"`
	// SecretSet is whether requests can be signed yet.
	SecretSet bool `json:"secretSet"`
	// Secret is the new signing secret, shown this once.
	Secret string `json:"secret,omitempty"`
}

// webhookInfo says where a saved Webhook node answers.
func (m *Module) webhookInfo(w http.ResponseWriter, r *http.Request) {
	m.webhook(w, r, func(ctx context.Context, flow, node string) (WebhookInfo, error) {
		var out WebhookInfo
		var err error
		out.Path, out.SecretSet, err = m.Routes.Managed(ctx, flow, node)
		return out, err
	})
}

// webhookSecret makes a new signing secret for a Webhook node.
func (m *Module) webhookSecret(w http.ResponseWriter, r *http.Request) {
	m.webhook(w, r, func(ctx context.Context, flow, node string) (WebhookInfo, error) {
		out := WebhookInfo{SecretSet: true}
		var err error
		if out.Path, _, err = m.Routes.Managed(ctx, flow, node); err != nil {
			return out, err
		}
		if out.Secret, err = m.Routes.RotateManaged(ctx, flow, node); err == nil {
			platform.Audit(m.DB, r, "flow.webhook.secret", flow+"/"+node, "success")
		}
		return out, err
	})
}

func (m *Module) webhook(w http.ResponseWriter, r *http.Request, do func(ctx context.Context, flow, node string) (WebhookInfo, error)) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ws := ""
	if !m.mayEdit(w, r, &ws, r.PathValue("id")) {
		return
	}
	if m.Routes == nil {
		platform.Error(w, 503, "HTTP Routes are unavailable")
		return
	}
	out, err := do(r.Context(), r.PathValue("id"), r.PathValue("node"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Save the Flow to give this Webhook its address")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the Webhook")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, out)
}

// --- Secrets in a request's headers -----------------------------------------

// secretRef is a tenant's Secret in a header, as in a Stack's environment.
var secretRef = regexp.MustCompile(`\$\{secret:([A-Za-z0-9_.-]{1,64})\}`)

// secretHeaderRows are the header rows of an HTTP Request node that name
// a Secret, as the node is saved. What an expression makes at run time
// never counts, so data a run was sent cannot name one.
func secretHeaderRows(n *Node) map[string]string {
	out := map[string]string{}
	rows, _ := n.Parameters["headers"].([]any)
	for _, r := range listRows(rows) {
		if name, v := strings.TrimSpace(str(r["name"])), str(r["value"]); secretRef.MatchString(v) {
			out[name] = v
		}
	}
	return out
}

// literalOrigin is the scheme and host of a node's URL when they are
// written out, not made by an expression.
func literalOrigin(raw string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(raw), "https://")
	if !ok {
		return "", false
	}
	host, _, _ := strings.Cut(rest, "/")
	host, _, _ = strings.Cut(host, "?")
	if host == "" || strings.ContainsAny(host, "{}@ ") {
		return "", false
	}
	return strings.ToLower(host), true
}

// checkSecretHeaders: a Secret goes only to a host the Flow's editor wrote
// out, over https.
func checkSecretHeaders(n *Node) error {
	rows := secretHeaderRows(n)
	if len(rows) == 0 {
		return nil
	}
	for name, v := range rows {
		if strings.Contains(v, "{{") || strings.Contains(name, "{{") {
			return errors.New("a header that names a Secret cannot hold an expression")
		}
	}
	if _, ok := literalOrigin(paramString(n, "url")); !ok {
		return errors.New("a request with a Secret needs an https URL whose host is written out, not made by an expression")
	}
	return nil
}

// withSecretHeaders puts the Secrets a node's headers name into a request,
// and returns the client that sends it: one that follows no redirect to
// another host. On the platform nothing changes.
func (c *NodeCall) withSecretHeaders(ctx context.Context, client *http.Client, req *http.Request) (*http.Client, error) {
	if !inTenant(ctx) {
		return client, nil
	}
	rows := secretHeaderRows(c.Node)
	if len(rows) == 0 {
		return client, nil
	}
	if err := checkSecretHeaders(c.Node); err != nil {
		return nil, err
	}
	origin, _ := literalOrigin(paramString(c.Node, "url"))
	same := func(u *url.URL) bool { return u.Scheme == "https" && strings.ToLower(u.Host) == origin }
	if !same(req.URL) {
		return nil, errors.New("a request with a Secret goes only to " + origin)
	}
	if c.r.m.Tenants.Secret == nil {
		return nil, errors.New("Secrets are unavailable")
	}
	for name, raw := range rows {
		var failed error
		value := secretRef.ReplaceAllStringFunc(raw, func(ref string) string {
			v, err := c.r.m.Tenants.Secret(ctx, tenant.Of(ctx), secretRef.FindStringSubmatch(ref)[1])
			if err != nil {
				failed = err
			}
			c.r.addSecret(v)
			return v
		})
		if failed != nil {
			return nil, failed
		}
		req.Header.Set(name, strings.TrimSpace(value))
	}
	own := *client
	own.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !same(next.URL) {
			return errors.New("the server redirected a request with a Secret to another host")
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(next, via)
		}
		return nil
	}
	return &own, nil
}

// --- Stack or Container -------------------------------------------------------

const workloadType = "tenant.workload"

var workloadActions = []string{"start", "stop", "restart", "deploy", "list"}

// workloadNode starts, stops, restarts and deploys what the tenant runs,
// with the calls its own pages make and what they check: the member's role
// and servers, the workload policy, the quotas and the Change Calendar.
type workloadNode struct{}

func init() { registerNode(workloadNode{}) }

func (workloadNode) Spec() NodeSpec {
	return NodeSpec{Type: workloadType, Version: 1, Title: "Stack or Container", Group: "wmi", Mode: "perItem", PerItem: true, Icon: "container", Docs: "flow-nodes/stack-or-container.md",
		Description: "Starts, stops, restarts, deploys or lists your tenant's Stacks and containers.",
		Parameters: []ParamSpec{
			{Name: "kind", Label: "What", Type: "options", Options: []string{"stack", "container"}, Default: "stack", Required: true},
			{Name: "action", Label: "Action", Type: "options", Options: workloadActions, Default: "restart", Required: true, Description: "Deploy is for Stacks."},
			{Name: "name", Label: "Name", Type: "string", Description: "The Stack's or container's name; not for list."},
			{Name: "server", Label: "Server", Type: "string", Description: "The server's name, when more than one has something of that name."},
		}}
}
func (workloadNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (workloadNode) Check(n *Node, problem func(string, ...any)) {
	kind, action := optionOr(n, "kind", "stack"), optionOr(n, "action", "restart")
	checkOption(n, "kind", []string{"stack", "container"}, problem)
	checkOption(n, "action", workloadActions, problem)
	if kind == "container" && action == "deploy" {
		problem("only a Stack can be deployed")
	}
	if action != "list" {
		required(n, problem, "name", "say which Stack or container")
	}
}

type tenantThing struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ServerID   string `json:"serverId"`
	ServerName string `json:"serverName"`
	State      string `json:"state,omitempty"`
}

func (workloadNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	if !inTenant(ctx) {
		return nil, errors.New("this node runs inside tenants; use the Stack node here")
	}
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	kind, action := orName(str(p["kind"]), "stack"), orName(str(p["action"]), "restart")
	if !slices.Contains(workloadActions, action) || kind == "container" && action == "deploy" {
		return nil, fmt.Errorf("unknown action %q", action)
	}
	name, server := strings.TrimSpace(str(p["name"])), strings.TrimSpace(str(p["server"]))
	things := []tenantThing{}
	if kind == "stack" {
		err = r.api(ctx, u, http.MethodGet, "/api/tenant/stacks", nil, &things)
	} else {
		things, err = r.tenantContainers(ctx, u)
	}
	if err != nil {
		return nil, err
	}
	things = slices.DeleteFunc(things, func(t tenantThing) bool {
		return server != "" && t.ServerName != server && t.ServerID != server || action != "list" && t.Name != name && t.ID != name
	})
	if action == "list" {
		out := make([]Item, len(things))
		for i, t := range things {
			out[i] = Item{JSON: map[string]any{"id": t.ID, "name": t.Name, "server": t.ServerName, "serverId": t.ServerID, "state": t.State}}
		}
		return one(out), nil
	}
	switch len(things) {
	case 0:
		return nil, fmt.Errorf("your tenant has no %s named %s", kind, name)
	case 1:
	default:
		return nil, fmt.Errorf("%d servers have a %s named %s; say which server", len(things), kind, name)
	}
	t := things[0]
	path := pathOf("api", "tenant", "stacks", t.ID, action)
	if kind == "container" {
		path = pathOf("api", "tenant", "servers", t.ServerID, "containers", t.ID, action)
	}
	if err = r.api(ctx, u, http.MethodPost, path, map[string]any{}, nil); err != nil {
		return nil, err
	}
	return one([]Item{{JSON: map[string]any{"id": t.ID, "name": t.Name, "server": t.ServerName, "action": action}}}), nil
}

// tenantContainers are the containers of every server that answers.
func (r *graphRun) tenantContainers(ctx context.Context, u platform.User) ([]tenantThing, error) {
	var servers []tenantThing
	if err := r.api(ctx, u, http.MethodGet, "/api/tenant/servers", nil, &servers); err != nil {
		return nil, err
	}
	out := []tenantThing{}
	for _, s := range servers {
		var list []tenantThing
		if err := r.api(ctx, u, http.MethodGet, pathOf("api", "tenant", "servers", s.ID, "containers"), nil, &list); err != nil {
			r.logf("%s: %v", s.Name, err)
			continue
		}
		for _, c := range list {
			c.ServerID, c.ServerName = s.ID, s.Name
			out = append(out, c)
		}
	}
	return out, nil
}
