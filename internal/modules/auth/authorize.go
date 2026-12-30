package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/settings"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// authorize applies permissions and rights to every authenticated
// request, whichever way it arrived (session, API key, run token, the CLI
// or a WebSocket), before any module runs:
//
//  1. Administrators pass, except that with separation of duties the
//     separated operations need their right (super administrators keep
//     them).
//  2. A right that covers the operation lets it run with the role the
//     operation needs.
//  3. An operation on one resource (a server and what is on it, a stack,
//     a build…) runs with the role it needs when the person's level and
//     specific permissions on that resource allow it. In resource mode,
//     non-administrators without that permission are refused, even when
//     their role would allow it.
//  4. A list of resources runs the same way and is filtered to the ones
//     the person may read.
//
// Raising the role for one request is recorded as a platform.Delegation:
// the audit trail shows it, and Jobs re-checks it when an execution runs.
// Everything else falls through to the modules' own role checks, which
// stay in force.
func (m *Module) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Inside a tenant nothing raises a request's role: the person acts
		// with the role their tenant role maps to (the tenancy gate set it),
		// and rights and permissions count only where a module checks them.
		if tenant.Role(r.Context()) != "" {
			r = r.WithContext(context.WithValue(r.Context(), keyCapped{}, true))
		}
		// A run's caps (H-3) hold on every request made for it, outer or in
		// process.
		if !m.withinRunCaps(r) {
			platform.Error(w, 403, "Someone who last changed this code may not do this; a run's credentials carry the lesser access of its authors and the person running it")
			return
		}
		// Step-up rules hold for calls made in process for a browser
		// session too, not only for the address it called.
		if !m.innerStepUp(w, r) {
			return
		}
		// A scoped key's scopes come first: they only ever narrow it.
		if m.Operations != nil && !m.scoped(w, r) {
			return
		}
		if m.Operations == nil {
			next.ServeHTTP(w, r)
			return
		}
		// The router serves HEAD with GET handlers, so it is authorized as
		// GET; paths are matched escaped, segment by segment, as the router
		// matches them (an encoded slash does not split a segment).
		if r.Method == http.MethodHead {
			r = r.WithContext(r.Context())
			r.Method = http.MethodGet
		}
		op, ok := findOperation(m.operations(), r.Method, r.URL.EscapedPath())
		if !ok {
			// In resource mode an API call the catalog does not know is
			// refused to non-administrators rather than left to role checks.
			if strings.HasPrefix(r.URL.Path, "/api/") && platform.CurrentUser(r).Role != "admin" && m.accessSettings(r.Context()).Mode == "resources" {
				platform.Error(w, 403, "This operation is not available in resource mode")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		u := platform.CurrentUser(r)
		policy := m.accessSettings(ctx)
		// 1. Separation of duties.
		if right := separatedRight(op.Method, op.Path); right != "" && policy.SeparateDuties && !m.isSuperAdmin(ctx, u.ID) {
			e, err := m.effectiveFor(ctx, u.ID)
			if err != nil {
				platform.Error(w, 503, "Could not check permissions")
				return
			}
			if _, held := e.Rights[right]; !held {
				label, _ := rightOf(right)
				platform.Error(w, 403, "This needs the "+label.Label+" right, which is separated from administration")
				return
			}
			m.serveAs(w, r, next, u, neededRole(ctx, m, op, r), "right:"+right, nil)
			return
		}
		if u.Role == "admin" {
			next.ServeHTTP(w, r)
			return
		}
		// An AI client reaches the MCP endpoint whatever its person's role:
		// its tool list is built from their own rights, and every tool call
		// is authorized again as them.
		if _, ok := platform.AIPrincipalFrom(ctx); ok && op.Method == http.MethodPost && op.Path == "/api/mcp" {
			m.serveAs(w, r, next, u, neededRole(ctx, m, op, r), "ai:mcp", nil)
			return
		}
		// Handlers match body keys case-insensitively, so the body is read
		// here the same way, and a body naming a field twice is refused.
		if duplicateBodyKeys(r) {
			platform.Error(w, 400, "Request body names a field more than once")
			return
		}
		need := neededRole(ctx, m, op, r)
		target, scoped := m.classify(r, op)
		list, listed := listRoutes[op.Method+" "+op.Path]
		e, err := m.effectiveFor(ctx, u.ID)
		if err != nil {
			platform.Error(w, 503, "Could not check permissions")
			return
		}
		// 2. Rights.
		for name := range e.Rights {
			if right, ok := rightOf(name); ok && right.matches(op.Method, op.Path) {
				// Infrastructure administration covers every server; other
				// rights reach only the servers the person may run things on.
				if roleRank(u.Role) < roleRank(need) {
					if refusal := m.namedServers(ctx, e, policy, r, op, name == "infrastructure.admin"); refusal != "" {
						platform.Error(w, 403, refusal)
						return
					}
					// A right raises its holder to administrator for the
					// operation; it never reaches administrators themselves.
					// Inside a tenant it raises nobody.
					if tenant.Role(ctx) == "" && m.touchesAdministrator(ctx, r) {
						platform.Error(w, 403, "Rights do not reach administrators or the administrator role; ask a super administrator")
						return
					}
				}
				m.serveAs(w, r, next, u, need, "right:"+name, nil)
				return
			}
		}
		// 3. One resource.
		if scoped {
			if !m.permits(ctx, e, policy, target) {
				if policy.Mode == "resources" {
					platform.Error(w, 403, "You do not have "+target.Level+" access to this "+kindWord(target.Kind)+specificWord(target.Specific))
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			grant := target.Kind + ":" + target.ID + ":" + target.Level
			if target.Specific != "" {
				grant += ":" + target.Specific
			}
			if roleRank(u.Role) >= roleRank(need) {
				next.ServeHTTP(w, r)
				return
			}
			// A raised request may only name servers the person may run
			// things on.
			if refusal := m.namedServers(ctx, e, policy, r, op, false); refusal != "" {
				platform.Error(w, 403, refusal)
				return
			}
			m.serveAs(w, r, next, u, need, grant, nil)
			return
		}
		// 4. Lists.
		if listed {
			has := e.hasKind(list.kind) || (policy.Mode == "resources" && policy.Transparent) || (isWorkspaceKind(list.kind) && m.memberAnywhere(ctx, u.ID))
			switch {
			case policy.Mode == "resources":
				if roleRank(u.Role) >= roleRank(need) || has {
					m.serveAs(w, r, next, u, maxRole(u.Role, need), "list:"+list.kind, &list)
					return
				}
			case roleRank(u.Role) < roleRank(need) && has:
				m.serveAs(w, r, next, u, need, "list:"+list.kind, &list)
				return
			}
		}
		if m.workspaceAccess(w, r, next, u, op, need) {
			return
		}
		// Creating a resource on a server needs write there in resource
		// mode, and is allowed with it in roles mode.
		if create, ok := createsOnServer[op.Path]; ok && r.Method == http.MethodPost {
			refs := serverReferences(r)
			ok := len(refs) > 0
			for _, id := range refs {
				t := target2("server", id, create.Level)
				t.Specific = create.Specific
				ok = ok && m.permits(ctx, e, policy, t)
			}
			switch {
			case ok && roleRank(u.Role) < roleRank(need):
				if refusal := m.namedServers(ctx, e, policy, r, op, true); refusal != "" {
					platform.Error(w, 403, refusal)
					return
				}
				grant := "server:" + refs[0] + ":" + create.Level
				if create.Specific != "" {
					grant += ":" + create.Specific
				}
				m.serveAs(w, r, next, u, need, grant, nil)
				return
			case !ok && policy.Mode == "resources":
				platform.Error(w, 403, "You do not have "+create.Level+" access"+specificWord(create.Specific)+" to that server")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func maxRole(a, b string) string {
	if roleRank(a) >= roleRank(b) {
		return a
	}
	return b
}

func target2(kind, id, level string) resourceTarget {
	return resourceTarget{Kind: kind, ID: id, Level: level}
}

// createsOnServer are operations that create a resource on the server
// their body names.
var createsOnServer = map[string]resourceTarget{"/api/stacks": {Level: "write"}, "/api/checkouts": {Level: "write"}, "/api/backup-policies": {Level: "write"}, "/api/terminals": {Level: "execute", Specific: "terminal"}}

func (m *Module) operations() []Operation {
	m.opsOnce.Do(func() { m.opsList = m.Operations() })
	return m.opsList
}

// noDelegation are operations that change a server's endpoint, credentials
// or security restrictions. Changing them could point Core at its own
// engine or lift DenyPrivileged, so they need a real administrator and are
// never raised by permissions or rights.
var noDelegation = map[string]bool{
	"PUT /api/environments/{id}":          true,
	"PUT /api/environments/{id}/security": true,
	"PUT /api/proxmox/{id}":               true,
	// Proxmox provisioning runs steps as root on new guests and holds
	// their secrets.
	"POST /api/proxmox/{id}/provision":                 true,
	"POST /api/proxmox/{id}/templates":                 true,
	"POST /api/proxmox/{id}/guests/{vmid}/adopt":       true,
	"POST /api/proxmox/{id}/guests/{vmid}/break-glass": true,
	"PUT /api/proxmox-provisioning/settings":           true,
	"POST /api/proxmox-provisioning/steps":             true,
	"PUT /api/proxmox-provisioning/steps/{step}":       true,
	"POST /api/proxmox-provisioning/profiles":          true,
	"PUT /api/proxmox-provisioning/profiles/{profile}": true,
	"POST /api/proxmox-provisioning/import":            true,
	"POST /api/proxmox-provisioning/bootstrap":         true,
	"PUT /api/proxmox-pbs/{id}":                        true,
}

// raisedNever are the path prefixes and Proxmox guest suffixes no right,
// permission or delegation raises anyone on, reads included: provisioning
// runs steps as root on guests and holds their secrets, and a backup server
// holds every guest's backups.
var (
	raisedNeverPrefixes = []string{"/api/proxmox-provisioning", "/api/proxmox-pbs", "/api/proxmox-guests"}
	// Consoles are root shells; deleting, decommissioning, approving,
	// rebooting a node and cleaning up orphans destroy what they reach.
	raisedNeverSuffixes = []string{"/provision", "/provisions", "/templates", "/adopt", "/break-glass", "/onboarding", "/unmanaged", "/pbs-protection",
		"/console", "/decommission", "/decision", "/reboot", "/orphans/cleanup",
		// Snapshot clean-up and reviews remove snapshots; converting, moving
		// disks and cloning rewrite storage; task logs can hold secrets.
		"/snapshots/cleanup", "/snapshots/review", "/convert", "/disks/move", "/clone", "/tasks/log",
		// Network apply, SDN and the firewall can cut every path to the
		// cluster; storage definitions and uploads reach every node.
		"/network/apply", "/sdn/apply", "/sdn/simple", "/firewall", "/firewall/change", "/storage-definitions", "/upload", "/download"}
	// raisedNeverWithin are path parts never raised wherever they sit.
	raisedNeverWithin = []string{"/storage-definitions/", "/firewall/"}
	// raisedNeverDelete is deleting a Proxmox guest.
	raisedNeverDelete = regexp.MustCompile(`^/api/proxmox/[^/]+/guests/[^/]+/?$`)
	// raisedNeverCreate is creating a Proxmox guest.
	raisedNeverCreate = regexp.MustCompile(`^/api/proxmox/[^/]+/guests/?$`)
	// raisedNeverChange are changes (any method but GET) to a node's
	// network (create, change, delete, revert) and deleting storage content.
	raisedNeverChange = regexp.MustCompile(`^/api/proxmox/[^/]+/nodes/[^/]+/(network(/[^/]+)?|storage/[^/]+/content(/.*)?)/?$`)
	// raisedNeverAdmin is the cluster's administration, reads included:
	// backup jobs, HA, replication, pools, users, tokens and ACLs, host
	// configuration backups (which hold secrets), the notification webhook,
	// and each node's packages, services, logs, disks, certificates, system
	// settings and power.
	// Monitoring settings (which turn alerts off), the node checks and the
	// costs (money) are never raised either.
	raisedNeverAdmin = regexp.MustCompile(`^/api/proxmox/[^/]+/((access|rotate-token|admin-settings|backup-jobs|cluster-admin|host-backups|notifications|monitor-settings|node-facts|costs)|nodes/[^/]+/(apt|services|syslog|disks|certificates|system|power))(/.*)?$`)
)

// neverRaised reports a path under raisedNever. It reads the raw path and
// the catalog's pattern, so an encoded or odd path cannot slip past.
func neverRaised(p string) bool {
	p = strings.TrimRight(strings.ToLower(p), "/")
	for _, prefix := range raisedNeverPrefixes {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	if strings.HasPrefix(p, "/api/proxmox/") {
		if raisedNeverAdmin.MatchString(p) {
			return true
		}
		for _, s := range raisedNeverSuffixes {
			if strings.HasSuffix(p, s) {
				return true
			}
		}
		for _, s := range raisedNeverWithin {
			if strings.Contains(p, s) {
				return true
			}
		}
	}
	return false
}

// serveAs runs the request as someone with role, recording why.
func (m *Module) serveAs(w http.ResponseWriter, r *http.Request, next http.Handler, u platform.User, role, grant string, filter *listRoute) {
	ctx := r.Context()
	if roleRank(role) > roleRank(u.Role) && ctx.Value(keyCapped{}) == nil {
		if op, ok := findOperation(m.operations(), r.Method, r.URL.EscapedPath()); ok && noDelegation[op.Method+" "+op.Path] {
			platform.Error(w, 403, "Changing a server's endpoint, credentials or security restrictions needs an administrator")
			return
		} else if neverRaised(r.URL.Path) || ok && neverRaised(op.Path) || r.Method == "DELETE" && (raisedNeverDelete.MatchString(strings.ToLower(r.URL.Path)) || ok && raisedNeverDelete.MatchString(op.Path)) ||
			r.Method == "POST" && (raisedNeverCreate.MatchString(strings.ToLower(r.URL.Path)) || ok && raisedNeverCreate.MatchString(op.Path)) ||
			r.Method != "GET" && r.Method != "HEAD" && (raisedNeverChange.MatchString(strings.ToLower(r.URL.Path)) || ok && raisedNeverChange.MatchString(op.Path)) {
			platform.Error(w, 403, "This Proxmox action needs an administrator")
			return
		}
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: grant, Role: u.Role})
		u.Role = role
		ctx = platform.WithUser(ctx, u)
		// A raised request never reveals masked values.
		if q := r.URL.Query(); q.Has("reveal") {
			q.Del("reveal")
			r.URL.RawQuery = q.Encode()
		}
	}
	r = r.WithContext(ctx)
	if filter == nil {
		next.ServeHTTP(w, r)
		return
	}
	buf := &bufferedWriter{header: http.Header{}}
	next.ServeHTTP(buf, r)
	body := buf.body.Bytes()
	if buf.status == 0 || buf.status == 200 {
		body = m.filterList(ctx, platform.CurrentUser(r), *filter, body)
	}
	for k, v := range buf.header {
		w.Header()[k] = v
	}
	w.Header().Del("Content-Length")
	if buf.status != 0 {
		w.WriteHeader(buf.status)
	}
	_, _ = w.Write(body)
}

type bufferedWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferedWriter) Header() http.Header         { return b.header }
func (b *bufferedWriter) Write(p []byte) (int, error) { return b.body.Write(p) }
func (b *bufferedWriter) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

// neededRole is the role an operation needs: its catalog access, or for
// logs and inspections the role chosen in Settings.
func neededRole(ctx context.Context, m *Module, op Operation, r *http.Request) string {
	if r.Method == http.MethodGet && (strings.HasSuffix(op.Path, "/logs") || strings.HasSuffix(op.Path, "/inspect")) {
		if g, err := settings.Load(ctx, m.DB); err == nil {
			if strings.HasSuffix(op.Path, "/logs") {
				return maxRole(g.LogsRole, accessRole(op.Access))
			}
			return maxRole(g.InspectRole, accessRole(op.Access))
		}
		return "admin"
	}
	return accessRole(op.Access)
}

func accessRole(access string) string {
	switch access {
	case "admin", "session-admin":
		return "admin"
	case "operator":
		return "operator"
	}
	return "viewer"
}

// resourceTarget is the resource an operation acts on and what it needs.
type resourceTarget struct {
	Kind, ID string
	Level    string
	Specific string
}

func kindWord(kind string) string {
	if k, ok := kindOf(kind); ok {
		return strings.ToLower(strings.TrimSuffix(k.Label, "s"))
	}
	return kind
}

func specificWord(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// classify finds the resource an operation acts on from its path.
func (m *Module) classify(r *http.Request, op Operation) (resourceTarget, bool) {
	t := strings.Split(strings.Trim(op.Path, "/"), "/")
	p := pathSegments(r.URL.EscapedPath())
	// A trailing {rest...} takes the remaining segments as one.
	if n := len(t); n > 0 && isRest(t[n-1]) && len(p) >= n-1 {
		p = append(p[:n-1:n-1], strings.Join(p[n-1:], "/"))
	}
	if len(t) != len(p) || len(t) < 3 {
		return resourceTarget{}, false
	}
	if target, ok := classifyItem(r, t, p); ok {
		return target, true
	}
	if t[1] == "flow-runs" && t[2] == "{job}" {
		return m.classifyFlowRun(r, p[2])
	}
	get := r.Method == http.MethodGet
	level := func(execute ...string) string {
		if get {
			return "read"
		}
		rest := strings.Join(t[3:], "/")
		if slices.Contains(execute, rest) {
			return "execute"
		}
		return "write"
	}
	switch {
	case t[1] == "environments" && t[2] == "{id}":
		target := resourceTarget{Kind: "server", ID: p[2]}
		rest := strings.Join(t[3:], "/")
		switch {
		case get && (strings.HasSuffix(rest, "/logs") || rest == "logs"):
			target.Level, target.Specific = "read", "logs"
		case get && (strings.HasSuffix(rest, "/inspect") || strings.HasSuffix(rest, "/history")):
			target.Level, target.Specific = "read", "inspect"
		case get && strings.HasSuffix(rest, "/processes"):
			target.Level, target.Specific = "read", "processes"
		case get && (strings.HasPrefix(rest, "host/files") || rest == "host/devices" || rest == "host/disks" || rest == "containers/{container}/definition" || strings.HasPrefix(rest, "host/update")):
			target.Level = "write"
		case rest == "containers/{container}/exec", rest == "kubernetes/namespaces/{ns}/pods/{pod}/exec", rest == "kubernetes/exec/{ticket}":
			// Consoles in containers and pods are terminals.
			target.Level, target.Specific = "execute", "terminal"
		case rest == "fail2ban/refresh", rest == "crowdsec/refresh", rest == "firewall/refresh":
			// Reading Fail2ban, CrowdSec or the firewall again changes nothing
			// on the server.
			target.Level = "read"
		case strings.HasPrefix(rest, "kubernetes") && rest != "kubernetes/protection":
			// The Kubernetes module applies cluster roles and namespaces
			// itself; here reaching the cluster is enough.
			target.Level = "read"
		default:
			target.Level = level("containers/{container}/{action}", "images/pull", "images/updates", "host/updates/check", "fail2ban/ban", "fail2ban/unban", "crowdsec/ban", "crowdsec/unban")
		}
		return target, true
	case t[1] == "stacks" && t[2] == "{id}":
		target := resourceTarget{Kind: "stack", ID: p[2], Level: level("{action}")}
		switch {
		case get && t[len(t)-1] == "logs":
			target.Specific = "logs"
		case get && t[len(t)-1] == "source":
			target.Level = "write"
		}
		return target, true
	case t[1] == "builds" && t[2] == "{id}":
		return resourceTarget{Kind: "build", ID: p[2], Level: level("run")}, true
	case t[1] == "checkouts" && t[2] == "{id}":
		return resourceTarget{Kind: "checkout", ID: p[2], Level: level("{action}")}, true
	case t[1] == "procedures" && t[2] == "{id}":
		target := resourceTarget{Kind: "procedure", ID: p[2], Level: level("run")}
		if t[len(t)-1] == "webhook-secret" {
			target.Level = "write"
		}
		return target, true
	case t[1] == "registries" && t[2] == "{id}":
		return resourceTarget{Kind: "registry", ID: p[2], Level: level("test")}, true
	case t[1] == "swarms" && t[2] == "{id}":
		target := resourceTarget{Kind: "swarm", ID: p[2], Level: level("services/{service}/scale", "services/{service}/restart", "services/{service}/rollback")}
		rest := strings.Join(t[3:], "/")
		switch {
		case get && strings.HasSuffix(rest, "/logs"):
			target.Specific = "logs"
		case get && (rest == "nodes/{node}" || strings.HasSuffix(rest, "/inspect")):
			target.Specific = "inspect"
		case get && rest == "join":
			target.Level = "write"
		}
		return target, true
	case t[1] == "backup-policies" && t[2] == "{id}":
		return resourceTarget{Kind: "backup-policy", ID: p[2], Level: level("run", "retention-preview", "healthcheck/test")}, true
	case len(t) >= 4 && t[1] == "uptime" && t[2] == "pages" && t[3] == "{id}":
		// Reading a page needs read; its design (even reading it: drafts
		// are not public), files and domains need write.
		lvl := "write"
		if get && (len(t) == 4 || t[4] != "design") {
			lvl = "read"
		}
		return resourceTarget{Kind: "status-page", ID: p[3], Level: lvl}, true
	case len(t) >= 4 && t[1] == "uptime" && t[2] == "monitors" && t[3] == "{id}":
		// Checking, pausing, resuming and setting a manual status run the
		// monitor; everything else that is not a read changes it.
		lvl := "write"
		switch {
		case get:
			lvl = "read"
		case len(t) == 5 && t[4] == "{action}" && slices.Contains([]string{"pause", "resume", "check", "status"}, p[4]):
			lvl = "execute"
		}
		return resourceTarget{Kind: "uptime-monitor", ID: p[3], Level: lvl}, true
	case len(t) >= 4 && t[1] == "git" && t[2] == "repositories" && t[3] == "{id}":
		rest := strings.Join(t[4:], "/")
		lvl := "write"
		switch {
		case get:
			lvl = "read"
		case rest == "{action}":
			lvl = "execute"
		}
		return resourceTarget{Kind: "repository", ID: p[3], Level: lvl}, true
	case t[1] == "databases" && t[2] == "{id}":
		// Reading needs read; every change needs a real administrator,
		// which the module checks itself.
		return resourceTarget{Kind: "database", ID: p[2], Level: level()}, true
	case t[1] == "terminals" && t[2] == "{id}" && m.Terminal != nil:
		env, owner, ok := m.Terminal(p[2])
		if !ok {
			return resourceTarget{}, false
		}
		target := resourceTarget{Kind: "server", ID: env, Level: "execute", Specific: "attach"}
		// Owners are matched by user ID: a username can be renamed and reused.
		if u := platform.CurrentUser(r); owner != "" && owner == u.ID {
			target.Specific = "terminal"
		}
		return target, true
	}
	return resourceTarget{}, false
}

// rawBody reads up to 2 MiB of the request body, leaving it for the
// handler.
func rawBody(r *http.Request) []byte {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(buf), r.Body), r.Body}
	if err != nil {
		return nil
	}
	return buf
}

// duplicateBodyKeys reports whether a JSON request body names a field
// twice, in any letter case.
func duplicateBodyKeys(r *http.Request) bool {
	return platform.DuplicateKeys(rawBody(r))
}

// jsonBody reads a JSON object request body with its keys folded by
// platform.FoldKey, the way handlers' struct decoding matches them, leaving
// the body for the handler. A body naming a key twice reads as nil.
func jsonBody(r *http.Request) map[string]any {
	var body map[string]any
	if json.Unmarshal(rawBody(r), &body) != nil {
		return nil
	}
	folded := make(map[string]any, len(body))
	for k, v := range body {
		k = platform.FoldKey(k)
		if _, dup := folded[k]; dup {
			return nil
		}
		folded[k] = v
	}
	return folded
}

// bodyField reads one string field of a JSON request body.
func bodyField(r *http.Request, key string) string {
	s, _ := jsonBody(r)[platform.FoldKey(key)].(string)
	return s
}

// namedServers checks the servers a raised request's body names: execute
// on each (unless anyServer), and Terminal on the server of a backup policy
// with command hooks. It returns why the request is refused, or "".
func (m *Module) namedServers(ctx context.Context, e effective, policy AccessSettings, r *http.Request, op Operation, anyServer bool) string {
	refs := serverReferences(r)
	if !anyServer {
		for _, id := range refs {
			if !m.permits(ctx, e, policy, target2("server", id, "execute")) {
				return "You do not have execute access to the server this names"
			}
		}
	}
	if backupHooks(r, op) || m.restoreTestHooks(ctx, r, op) {
		if len(refs) == 0 {
			return "Backup hooks run commands on the policy's server: name it"
		}
		for _, id := range refs {
			t := target2("server", id, "execute")
			t.Specific = "terminal"
			if !m.permits(ctx, e, policy, t) {
				return "Backup hooks run commands on the server, which needs the Terminal permission there"
			}
		}
	}
	return ""
}

var anyUUID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// touchesAdministrator reports whether a request names an administrator
// principal anywhere in its path, query or body (a person or service
// account with the administrator role, or a group granting it, by ID or
// as user:/group:<id>), or sets a role field to admin.
func (m *Module) touchesAdministrator(ctx context.Context, r *http.Request) bool {
	ids := anyUUID.FindAllString(r.URL.Path+" "+r.URL.RawQuery, -1)
	makesAdmin := false
	var walk func(key string, v any)
	walk = func(key string, v any) {
		switch v := v.(type) {
		case string:
			ids = append(ids, anyUUID.FindAllString(v, -1)...)
			// role, defaultRole, maxRole, roles: ["admin"]…
			if strings.Contains(key, platform.FoldKey("role")) && v == "admin" {
				makesAdmin = true
			}
		case []any:
			for _, x := range v {
				walk(key, x)
			}
		case map[string]any:
			for k, x := range v {
				walk(platform.FoldKey(k), x)
			}
		}
	}
	var body any
	if json.Unmarshal(rawBody(r), &body) == nil {
		walk("", body)
	}
	if makesAdmin {
		return true
	}
	if len(ids) == 0 {
		return false
	}
	for i := range ids {
		ids[i] = strings.ToLower(ids[i])
	}
	var found bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=ANY($1) AND (role='admin' OR super_admin))
 OR EXISTS(SELECT 1 FROM iam_groups WHERE id::text=ANY($1) AND role='admin')`, ids).Scan(&found)
	// When it cannot be checked, the request is refused.
	return err != nil || found
}

// restoreTestHooks reports whether a request tests restoring a snapshot
// whose policy has check hooks, which run on the server it names.
func (m *Module) restoreTestHooks(ctx context.Context, r *http.Request, op Operation) bool {
	if op.Method != http.MethodPost || op.Path != "/api/backup-snapshots/{id}/restore-test" {
		return false
	}
	p := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(p) != 4 {
		return false
	}
	var hooks bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_snapshots s JOIN backup_policies b ON b.id=s.policy_id
 CROSS JOIN LATERAL jsonb_array_elements(COALESCE(b.definition::jsonb->'hooks','[]'::jsonb)) h WHERE s.id::text=$1 AND h->>'phase'='check')`, p[2]).Scan(&hooks)
	// When it cannot be checked, the hooks are assumed to be there.
	return err != nil || hooks
}

// backupHooks reports whether a request saves a backup policy with command
// hooks.
func backupHooks(r *http.Request, op Operation) bool {
	if (op.Method != http.MethodPost || op.Path != "/api/backup-policies") && (op.Method != http.MethodPut || op.Path != "/api/backup-policies/{id}") {
		return false
	}
	hooks, _ := jsonBody(r)[platform.FoldKey("hooks")].([]any)
	return len(hooks) > 0
}

// serverReferences reads the servers a JSON request body names
// (environmentId, environmentIds, in any letter case), leaving the body for
// the handler.
func serverReferences(r *http.Request) []string {
	body := jsonBody(r)
	if body == nil {
		return nil
	}
	out := []string{}
	add := func(v any) {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	for _, key := range []string{"environmentId", "targetEnvironmentId", "serverId"} {
		add(body[platform.FoldKey(key)])
	}
	for _, key := range []string{"environmentIds", "environments"} {
		if list, ok := body[platform.FoldKey(key)].([]any); ok {
			for _, v := range list {
				add(v)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// listRoute is a list of resources of a kind; field holds each item's
// resource ID.
type listRoute struct {
	kind  string
	field string
}

var listRoutes = map[string]listRoute{
	"GET /api/environments":     {"server", "id"},
	"GET /api/stacks":           {"stack", "id"},
	"GET /api/builds":           {"build", "id"},
	"GET /api/checkouts":        {"checkout", "id"},
	"GET /api/procedures":       {"procedure", "id"},
	"GET /api/registries":       {"registry", "id"},
	"GET /api/backup-policies":  {"backup-policy", "id"},
	"GET /api/swarms":           {"swarm", "id"},
	"GET /api/uptime/monitors":  {"uptime-monitor", "id"},
	"GET /api/uptime/pages":     {"status-page", "id"},
	"GET /api/databases":        {"database", "id"},
	"GET /api/git/repositories": {"repository", "id"},
	"GET /api/terminals":        {"server", "environmentId"},
	"GET /api/actions":          {"action", "id"},
	"GET /api/flows":            {"flow", "id"},
	"GET /api/apps":             {"app", "id"},
	"GET /api/schedules":        {"schedule", "id"},
	"GET /api/resources":        {"*", "id"},
	// GET /api/search is not a list route: the search module applies the
	// caller's scope inside its queries, before counts and limits, and a
	// buffered filter afterwards would get "more" and facets wrong.
}

// catalogKinds maps the resource catalog's kinds to permission kinds.
var catalogKinds = map[string]string{"environment": "server", "stack": "stack", "repository": "repository", "checkout": "checkout", "build": "build", "procedure": "procedure", "registry": "registry"}

// filterList keeps the items of a JSON list (or of its items field) the
// person may read.
func (m *Module) filterList(ctx context.Context, u platform.User, route listRoute, body []byte) []byte {
	if route.kind == "" {
		return body
	}
	policy := m.accessSettings(ctx)
	if policy.Mode == "resources" && policy.Transparent {
		return body
	}
	e, err := m.effectiveFor(ctx, u.ID)
	if err != nil {
		return []byte("[]")
	}
	keep := func(item map[string]any) bool {
		kind := route.kind
		if kind == "*" {
			k, _ := item["kind"].(string)
			mapped, ok := catalogKinds[k]
			if !ok {
				// Other kinds keep the role's access.
				return true
			}
			kind = mapped
		}
		id, _ := item[route.field].(string)
		name, _ := item["name"].(string)
		return m.permitsNamed(ctx, e, policy, resourceTarget{Kind: kind, ID: id, Level: "read"}, name)
	}
	var list []map[string]any
	if json.Unmarshal(body, &list) == nil {
		out := []map[string]any{}
		for _, item := range list {
			if keep(item) {
				out = append(out, item)
			}
		}
		b, _ := json.Marshal(out)
		return append(b, '\n')
	}
	var page map[string]any
	if json.Unmarshal(body, &page) != nil {
		return body
	}
	for _, field := range []string{"items", "results"} {
		raw, ok := page[field].([]any)
		if !ok {
			continue
		}
		out := []any{}
		for _, v := range raw {
			if item, ok := v.(map[string]any); !ok || keep(item) {
				out = append(out, v)
			}
		}
		removed := len(raw) - len(out)
		page[field] = out
		if total, ok := page["total"].(float64); ok {
			page["total"] = total - float64(removed)
		}
	}
	b, _ := json.Marshal(page)
	return append(b, '\n')
}

// effective is what a person's permissions, groups and role templates
// give them, with where each part comes from.
type effective struct {
	UserID string
	Grants []SourcedGrant
	// Rights maps each right to where it comes from.
	Rights map[string][]string
	// Until is when the first of the grants and role assignments it holds
	// ends (zero when none does): a kept copy ends then too.
	Until time.Time `json:",omitempty"`
}

// soonest moves e.Until to at when at is earlier.
func (e *effective) soonest(at *time.Time) {
	if at != nil && (e.Until.IsZero() || at.Before(e.Until)) {
		e.Until = *at
	}
}

// accessChanged ends every kept copy of people's permissions (and the
// kept pages, which depend on them). Every function that commits a change
// to access calls it after the commit, deferred, whoever its caller is: an
// API request, a Flow node, the assistant, a single sign-on return, SCIM,
// a leader loop. TestEveryAccessWriteEndsKeptCopies keeps it so.
func (m *Module) accessChanged(ctx context.Context) {
	if m.Perf != nil {
		m.Perf.Bump(context.WithoutCancel(ctx), perfcache.AccessArea)
		return
	}
	perfcache.AccessChanged(ctx)
}

// effectiveFor is a person's permissions: kept in Valkey while nothing
// about anyone's permissions changed (perfcache.AccessArea) for at most
// the permissions lifetime, and read from PostgreSQL otherwise. The kept
// copy is per tenant and tenant role, and anything wrong with it reads
// PostgreSQL.
func (m *Module) effectiveFor(ctx context.Context, userID string) (effective, error) {
	if m.Perf == nil {
		return m.effectiveLive(ctx, userID)
	}
	var live effective
	var liveErr error
	fromDB := false
	raw, err := m.Perf.Computed(ctx, perfcache.Permissions, []string{perfcache.AccessArea}, []string{"effective", userID}, func(ctx context.Context) ([]byte, time.Time, error) {
		fromDB = true
		live, liveErr = m.effectiveLive(ctx, userID)
		if liveErr != nil {
			return nil, time.Time{}, liveErr
		}
		b, err := json.Marshal(live)
		return b, live.Until, err
	})
	if fromDB {
		return live, liveErr
	}
	var e effective
	if err != nil || json.Unmarshal(raw, &e) != nil || e.UserID != userID || (!e.Until.IsZero() && !time.Now().Before(e.Until)) {
		return m.effectiveLive(ctx, userID)
	}
	if e.Rights == nil {
		e.Rights = map[string][]string{}
	}
	if e.Grants == nil {
		e.Grants = []SourcedGrant{}
	}
	return e, nil
}

// SourcedGrant is a grant and where it comes from.
type SourcedGrant struct {
	Grant
	Source    string     `json:"source"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

func (e effective) hasKind(kind string) bool {
	for _, g := range e.Grants {
		if g.Kind == kind {
			return true
		}
	}
	return false
}

// effectiveFor loads a person's grants and rights.
func (m *Module) effectiveLive(ctx context.Context, userID string) (effective, error) {
	e := effective{UserID: userID, Grants: []SourcedGrant{}, Rights: map[string][]string{}}
	// Inside a tenant the person's tenant role brings its rights; the
	// queries below then read only that tenant's groups and permissions.
	if role := tenant.Role(ctx); role != "" {
		for _, right := range TenantRoleRights[role] {
			if ScopeOf(right) == TenantSafe {
				e.Rights[right] = append(e.Rights[right], "tenant role "+role)
			}
		}
	}
	principals, err := principalsChecked(ctx, m.DB, userID)
	if err != nil {
		return e, err
	}
	names := map[string]string{"user:" + userID: "direct"}
	if rows, err := m.DB.Query(ctx, `SELECT 'group:'||id::text,name FROM iam_groups WHERE 'group:'||id::text=ANY($1)`, principals); err == nil {
		for rows.Next() {
			var p, n string
			if rows.Scan(&p, &n) == nil {
				names[p] = "group " + n
			}
		}
		rows.Close()
	} else {
		return e, err
	}
	rows, err := m.DB.Query(ctx, `SELECT principal,kind,target,level,specific,expires_at FROM iam_permissions WHERE principal=ANY($1) AND (expires_at IS NULL OR expires_at>now())`, principals)
	if err != nil {
		return e, err
	}
	for rows.Next() {
		var g SourcedGrant
		var principal string
		if rows.Scan(&principal, &g.Kind, &g.Target, &g.Level, &g.Specific, &g.ExpiresAt) == nil {
			g.Source = names[principal] + " permission"
			e.Grants = append(e.Grants, g)
			e.soonest(g.ExpiresAt)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT a.principal,r.name,r.rights,r.permissions,a.expires_at FROM iam_role_assignments a JOIN iam_roles r ON r.id=a.role_id
 WHERE a.principal=ANY($1) AND (a.expires_at IS NULL OR a.expires_at>now())`, principals)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	for rows.Next() {
		var principal, role string
		var rights []string
		var raw []byte
		var expires *time.Time
		if rows.Scan(&principal, &role, &rights, &raw, &expires) != nil {
			continue
		}
		source := "role " + role + " (" + names[principal] + ")"
		e.soonest(expires)
		for _, right := range rights {
			e.Rights[right] = append(e.Rights[right], source)
		}
		var grants []Grant
		_ = json.Unmarshal(raw, &grants)
		for _, g := range grants {
			e.Grants = append(e.Grants, SourcedGrant{Grant: g, Source: source, ExpiresAt: expires})
		}
	}
	return e, rows.Err()
}

// levelOn computes the level and specific permissions on one resource.
func (m *Module) levelOn(ctx context.Context, e effective, policy AccessSettings, kind, id, name string) (int, map[string]bool, []string) {
	level, specific, sources := 0, map[string]bool{}, []string{}
	if policy.Mode == "resources" && policy.Transparent {
		level = 1
		sources = append(sources, "transparent mode")
	}
	lookedUp := name != ""
	for _, g := range e.Grants {
		if g.Kind != kind {
			continue
		}
		if strings.HasPrefix(g.Target, "re:") && !lookedUp {
			name, lookedUp = m.resourceName(ctx, kind, id), true
		}
		if !g.covers(id, name) {
			continue
		}
		if levelRank(g.Level) > level {
			level = levelRank(g.Level)
		}
		for _, s := range g.Specific {
			specific[s] = true
		}
		sources = append(sources, g.Source)
	}
	return level, specific, sources
}

// Principals are a person's principal names: user:<id>, the Everyone group
// and the groups they belong to.
func (m *Module) Principals(ctx context.Context, userID string) []string {
	return principalsOf(ctx, m.DB, userID)
}

// PrincipalsChecked is Principals with the error of a failed group lookup,
// for callers where a group can take access away as well as give it.
func (m *Module) PrincipalsChecked(ctx context.Context, userID string) ([]string, error) {
	return principalsChecked(ctx, m.DB, userID)
}

// ResourceLevel is the level (read, execute, write or "") and specific
// permissions a person holds on one resource through permissions, groups
// and role templates, without other modules' extra levels.
func (m *Module) ResourceLevel(ctx context.Context, userID, kind, id string) (string, []string) {
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return "", nil
	}
	level, specific, _ := m.levelOn(ctx, e, m.accessSettings(ctx), kind, id, "")
	out := []string{}
	for s := range specific {
		out = append(out, s)
	}
	sort.Strings(out)
	if level == 0 {
		return "", out
	}
	return Levels[level-1], out
}

func (m *Module) permits(ctx context.Context, e effective, policy AccessSettings, t resourceTarget) bool {
	return m.permitsNamed(ctx, e, policy, t, "")
}

func (m *Module) permitsNamed(ctx context.Context, e effective, policy AccessSettings, t resourceTarget, name string) bool {
	if t.ID == "" {
		return false
	}
	level, specific, _ := m.levelOn(ctx, e, policy, t.Kind, t.ID, name)
	if m.ExtraLevel != nil && e.UserID != "" {
		if extra, more := m.ExtraLevel(ctx, e.UserID, t.Kind, t.ID); extra > 0 {
			level = max(level, extra)
			for _, sp := range more {
				specific[sp] = true
			}
		}
	}
	// Workspace items take their level from workspace roles and folder and
	// item permissions; Procedures from either.
	if isWorkspaceKind(t.Kind) && e.UserID != "" {
		level = max(level, m.itemLevel(ctx, e.UserID, t.Kind, t.ID))
	}
	return level >= levelRank(t.Level) && (t.Specific == "" || specific[t.Specific])
}

// Permits re-checks a delegation when an execution runs: the person is
// active and still holds the right or the level it named.
func (m *Module) Permits(ctx context.Context, userID, grant string) bool {
	var role string
	if err := m.DB.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, userID).Scan(&role); err != nil {
		return false
	}
	if role == "admin" {
		return true
	}
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return false
	}
	if name, ok := strings.CutPrefix(grant, "right:"); ok {
		_, held := e.Rights[name]
		return held
	}
	parts := strings.Split(grant, ":")
	if len(parts) < 3 {
		return false
	}
	if parts[0] == "workspace" {
		return m.workspaceGrant(ctx, userID, parts[1], parts[2])
	}
	t := resourceTarget{Kind: parts[0], ID: parts[1], Level: parts[2]}
	if len(parts) > 3 {
		t.Specific = parts[3]
	}
	return m.permits(ctx, e, m.accessSettings(ctx), t)
}

// EffectiveAccess is what a person may do beyond their role.
type EffectiveAccess struct {
	UserID     string            `json:"userId"`
	Username   string            `json:"username"`
	Role       string            `json:"role"`
	RoleSource string            `json:"roleSource"`
	SuperAdmin bool              `json:"superAdmin"`
	DevOps     bool              `json:"devops"`
	Groups     []GroupMembership `json:"groups"`
	Grants     []SourcedGrant    `json:"grants"`
	Rights     []HeldRight       `json:"rights"`
	Settings   AccessSettings    `json:"settings"`
}

// GroupMembership is a group a person belongs to.
type GroupMembership struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Source string `json:"source"`
	Via    string `json:"via"`
}

// HeldRight is a right and where it comes from.
type HeldRight struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Sources []string `json:"sources"`
}

func (m *Module) effectiveAccess(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if id == "me" {
		id = platform.CurrentUser(r).ID
	} else if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := EffectiveAccess{UserID: id, Groups: []GroupMembership{}, Rights: []HeldRight{}, Settings: m.accessSettings(ctx)}
	if err := m.DB.QueryRow(ctx, `SELECT username,role,role_source,super_admin FROM users WHERE id::text=$1`, id).Scan(&out.Username, &out.Role, &out.RoleSource, &out.SuperAdmin); err != nil {
		platform.Error(w, 404, "Person not found")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT g.id,g.name,g.role,COALESCE(m.source,'everyone') FROM iam_groups g LEFT JOIN iam_group_members m ON m.group_id=g.id AND m.user_id::text=$1
 WHERE g.everyone OR m.user_id IS NOT NULL ORDER BY NOT g.everyone,lower(g.name)`, id)
	if err != nil {
		platform.Error(w, 500, "Could not load groups")
		return
	}
	for rows.Next() {
		var g GroupMembership
		if rows.Scan(&g.ID, &g.Name, &g.Role, &g.Source) == nil {
			out.Groups = append(out.Groups, g)
		}
	}
	rows.Close()
	for i := range out.Groups {
		out.Groups[i].Via = membershipVia(ctx, m.DB, out.Groups[i].Source)
	}
	e, err := m.effectiveFor(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load permissions")
		return
	}
	out.Grants = e.Grants
	for _, right := range Rights {
		if sources, ok := e.Rights[right.Name]; ok {
			out.Rights = append(out.Rights, HeldRight{Name: right.Name, Label: right.Label, Sources: sources})
		}
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_role_assignments WHERE role_id=$1 AND principal='user:'||$2)`, DevOpsRoleID, id).Scan(&out.DevOps)
	platform.JSON(w, 200, out)
}

// ResourceHolder is someone who can reach a resource, and how.
type ResourceHolder struct {
	UserID   string   `json:"userId"`
	Username string   `json:"username"`
	Role     string   `json:"role"`
	Level    string   `json:"level"`
	Specific []string `json:"specific"`
	Sources  []string `json:"sources"`
}

// ResourceHolders answers who can reach one resource.
type ResourceHolders struct {
	Kind    string           `json:"kind"`
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Mode    string           `json:"mode"`
	Holders []ResourceHolder `json:"holders"`
	Notes   []string         `json:"notes"`
}

func (m *Module) resourceHolders(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	kind, id := r.URL.Query().Get("kind"), r.URL.Query().Get("id")
	if _, ok := kindOf(kind); !ok {
		platform.Error(w, 400, "Name a resource kind")
		return
	}
	name := m.resourceName(ctx, kind, id)
	if name == "" {
		platform.Error(w, 404, "Resource not found")
		return
	}
	policy := m.accessSettings(ctx)
	out := ResourceHolders{Kind: kind, ID: id, Name: name, Mode: policy.Mode, Holders: []ResourceHolder{}, Notes: []string{"Administrators reach every resource."}}
	if policy.Mode == "roles" {
		out.Notes = append(out.Notes, "Roles mode: viewers and operators also reach it through their role; the people below have permissions on top.")
	}
	rows, err := m.DB.Query(ctx, `SELECT id,username,role FROM users WHERE status='active' ORDER BY lower(username)`)
	if err != nil {
		platform.Error(w, 500, "Could not load people")
		return
	}
	type person struct{ id, name, role string }
	people := []person{}
	for rows.Next() {
		var p person
		if rows.Scan(&p.id, &p.name, &p.role) == nil {
			people = append(people, p)
		}
	}
	rows.Close()
	for _, p := range people {
		h := ResourceHolder{UserID: p.id, Username: p.name, Role: p.role, Specific: []string{}, Sources: []string{}}
		if p.role == "admin" {
			h.Level, h.Sources = "write", []string{"administrator"}
			out.Holders = append(out.Holders, h)
			continue
		}
		e, err := m.effectiveFor(ctx, p.id)
		if err != nil {
			continue
		}
		level, specific, sources := m.levelOn(ctx, e, policy, kind, id, name)
		if level == 0 {
			continue
		}
		h.Level, h.Sources = Levels[level-1], sources
		for s := range specific {
			h.Specific = append(h.Specific, s)
		}
		sort.Strings(h.Specific)
		out.Holders = append(out.Holders, h)
	}
	platform.JSON(w, 200, out)
}

// describeGrant is a grant in words, for explanations.
func describeGrant(g SourcedGrant) string {
	target := "every " + kindWord(g.Kind)
	switch {
	case strings.HasPrefix(g.Target, "re:"):
		target = kindWord(g.Kind) + "s matching " + strconv.Quote(strings.TrimPrefix(g.Target, "re:"))
	case g.Target != "*":
		target = kindWord(g.Kind) + " " + g.Target
	}
	out := g.Level + " on " + target
	if len(g.Specific) > 0 {
		out += " with " + strings.Join(g.Specific, ", ")
	}
	return out + " (" + g.Source + ")"
}
