package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// The access trace answers "may this person do this, and which rule says
// so?". It asks authorize itself, as Can does, and serves nothing: the
// answer is the one a real request would get, not a second reading of the
// rules. Only the words around it are worked out here.

// AccessTrace is one person's access to one operation.
type AccessTrace struct {
	UserID    string `json:"userId"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	Operation string `json:"operation"`
	Method    string `json:"method"`
	Path      string `json:"path"`
	// Needs is the role the operation needs.
	Needs   string `json:"needs"`
	Allowed bool   `json:"allowed"`
	// Rule names what decided: status, role, right, permission, workspace,
	// list, separation, resource-mode, refused or none.
	Rule string `json:"rule"`
	// Reason is the rule in words, and Sources is where the person has it
	// from.
	Reason  string   `json:"reason"`
	Sources []string `json:"sources"`
	// Ways are what would allow a denied operation.
	Ways  []string `json:"ways"`
	Notes []string `json:"notes"`
}

// answer keeps the refusal authorize writes.
type answer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.header }
func (a *answer) Write(p []byte) (int, error) { return a.body.Write(p) }
func (a *answer) WriteHeader(code int)        { a.status = code }

func (m *Module) accessTrace(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.Operations == nil {
		platform.Error(w, 503, "The operation catalog is unavailable")
		return
	}
	q := r.URL.Query()
	path := q.Get("path")
	if !strings.HasPrefix(path, "/api/") || strings.ContainsAny(path, "{}?#") {
		platform.Error(w, 400, "Name the operation's path, with each {part} filled in")
		return
	}
	op, ok := findOperation(m.operations(), strings.ToUpper(q.Get("method")), (&url.URL{Path: path}).EscapedPath())
	if !ok {
		platform.Error(w, 404, "No such operation")
		return
	}
	out, err := m.trace(r.Context(), r.PathValue("id"), op, path, q.Get("server"))
	if err != nil {
		platform.Error(w, 404, "Person not found")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) trace(ctx context.Context, userID string, op Operation, path, server string) (AccessTrace, error) {
	out := AccessTrace{UserID: userID, Operation: op.Title, Method: op.Method, Path: path, Sources: []string{}, Ways: []string{}, Notes: []string{}}
	var source, provider, status string
	if err := m.DB.QueryRow(ctx, `SELECT u.username,u.role,u.role_source,u.status,COALESCE((SELECT p.name FROM auth_providers p WHERE 'provider:'||p.id::text=u.role_source),'')
 FROM users u WHERE u.id::text=$1`, userID).Scan(&out.Username, &out.Role, &source, &status, &provider); err != nil {
		return out, err
	}
	u, active := m.ActiveUser(ctx, userID)
	if !active {
		out.Rule, out.Reason, out.Needs = "status", "The account is not active or has expired, so it may do nothing.", accessRole(op.Access)
		out.Notes = append(out.Notes, "Account status: "+status)
		return out, nil
	}
	via := roleVia(out.Role, source, provider)
	if u.Role != out.Role {
		via = u.Role + " role from a temporary elevation"
	}
	out.Role = u.Role

	// The person alone, asking nothing but authorize (see UserCan).
	ctx = platform.WithUser(platform.WithoutRunCaps(platform.WithoutDelegation(ctx)), u)
	probe, err := http.NewRequestWithContext(context.WithValue(ctx, canProbe{}, true), op.Method, "/", nil)
	if err != nil {
		return out, err
	}
	probe.URL, probe.RequestURI, probe.Body = &url.URL{Path: path}, path, http.NoBody
	if server != "" {
		body, _ := json.Marshal(map[string]string{"environmentId": server})
		probe.Body, probe.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	}
	out.Needs = neededRole(ctx, m, op, probe)
	reached, as, grant := false, "", ""
	said := &answer{header: http.Header{}}
	m.authorize(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		d, _ := platform.DelegationFrom(r.Context())
		reached, as, grant = true, platform.CurrentUser(r).Role, d.Grant
	})).ServeHTTP(said, probe)
	out.Allowed = reached && roleRank(as) >= roleRank(out.Needs)

	policy := m.accessSettings(ctx)
	e, err := m.effectiveFor(ctx, userID)
	if err != nil {
		return out, err
	}
	target, scoped := m.classify(probe, op)
	separated := ""
	if right := separatedRight(op.Method, op.Path); policy.SeparateDuties && right != "" && !m.isSuperAdmin(ctx, userID) {
		separated = right
	}
	switch {
	case !reached:
		var refusal struct{ Error string }
		_ = json.Unmarshal(said.body.Bytes(), &refusal)
		out.Rule, out.Reason = "refused", refusal.Error
		if separated != "" && len(e.Rights[separated]) == 0 {
			out.Rule = "separation"
		} else if policy.Mode == "resources" && scoped {
			out.Rule = "resource-mode"
		}
	case out.Allowed && separated != "":
		right, _ := rightOf(separated)
		out.Rule, out.Reason, out.Sources = "right", "The "+right.Label+" right allows it. Duties are separated, so the role alone does not.", e.Rights[separated]
	case out.Allowed && grant == "":
		out.Rule, out.Reason, out.Sources = "role", "The "+as+" role allows it.", []string{via}
		if scoped && as != "admin" && policy.Mode == "resources" {
			out.Rule, out.Reason = "permission", "Resource mode: "+target.Level+" access to this "+kindWord(target.Kind)+specificWord(target.Specific)+" allows it."
			out.Sources = m.levelSources(ctx, e, policy, target)
		}
	case out.Allowed:
		m.explainGrant(ctx, &out, e, policy, grant)
	default:
		out.Rule, out.Reason = "none", "It needs the "+out.Needs+" role. The person has the "+out.Role+" role, and no right, permission or workspace role gives them this operation."
		out.Sources = []string{via}
	}
	if !out.Allowed {
		out.Ways = m.waysTo(op, out, target, scoped, separated)
	}
	switch op.Access {
	case "session", "session-admin":
		out.Notes = append(out.Notes, "It needs a browser session: API keys and run tokens are refused.")
	}
	if _, creates := createsOnServer[op.Path]; creates && op.Method == http.MethodPost && server == "" {
		out.Notes = append(out.Notes, "The answer can depend on the Server it is created on. Name a Server to check that too.")
	}
	return out, nil
}

// levelSources is where a person's level on a resource comes from.
func (m *Module) levelSources(ctx context.Context, e effective, policy AccessSettings, t resourceTarget) []string {
	out := []string{}
	if policy.Mode == "resources" && policy.Transparent && t.Level == "read" {
		out = append(out, "transparent mode")
	}
	name := m.resourceName(ctx, t.Kind, t.ID)
	for _, g := range e.Grants {
		if g.Kind == t.Kind && g.covers(t.ID, name) {
			out = append(out, describeGrant(g))
		}
	}
	if len(out) == 0 {
		out = append(out, "a workspace role, or a permission on the item or its folder")
	}
	return out
}

// explainGrant puts the grant authorize raised the request with in words.
func (m *Module) explainGrant(ctx context.Context, out *AccessTrace, e effective, policy AccessSettings, grant string) {
	if name, ok := strings.CutPrefix(grant, "right:"); ok {
		right, _ := rightOf(name)
		out.Rule, out.Reason, out.Sources = "right", "The "+right.Label+" right allows it.", append(out.Sources, e.Rights[name]...)
		return
	}
	parts := strings.Split(grant, ":")
	switch {
	case parts[0] == "list":
		out.Rule, out.Reason = "list", "The list opens, and shows only what the person may read."
		return
	case parts[0] == "workspace" && len(parts) >= 3:
		out.Rule, out.Reason = "workspace", "Any workspace member may do this."
		if parts[1] != "*" {
			name := ""
			_ = m.DB.QueryRow(ctx, `SELECT name FROM workspaces WHERE id::text=$1`, parts[1]).Scan(&name)
			u, _ := m.ActiveUser(ctx, out.UserID)
			out.Reason = "The person's role in the workspace " + name + " allows it."
			out.Sources = append(out.Sources, "workspace role "+workspaces.Role(ctx, m.DB, parts[1], u))
		}
		return
	case len(parts) < 3:
		out.Rule, out.Reason = "permission", "A permission allows it."
		return
	}
	t := resourceTarget{Kind: parts[0], ID: parts[1], Level: parts[2]}
	if len(parts) > 3 {
		t.Specific = parts[3]
	}
	name := m.resourceName(ctx, t.Kind, t.ID)
	if name == "" {
		name = "this " + kindWord(t.Kind)
	}
	out.Rule, out.Reason = "permission", "The person has "+t.Level+" access"+specificWord(t.Specific)+" to "+name+"."
	out.Sources = append(out.Sources, m.levelSources(ctx, e, policy, t)...)
}

// waysTo lists what would allow a denied operation.
func (m *Module) waysTo(op Operation, out AccessTrace, t resourceTarget, scoped bool, separated string) []string {
	ways := []string{}
	if separated != "" {
		right, _ := rightOf(separated)
		return append(ways, "The "+right.Label+" right")
	}
	for _, right := range Rights {
		if right.matches(op.Method, op.Path) {
			ways = append(ways, "The "+right.Label+" right")
		}
	}
	sort.Strings(ways)
	if scoped && !noDelegation[op.Method+" "+op.Path] && !neverRaised(op.Path) {
		ways = append(ways, "A permission: "+t.Level+specificWord(t.Specific)+" on this "+kindWord(t.Kind))
	}
	if roleRank(out.Role) < roleRank(out.Needs) {
		ways = append(ways, "The "+out.Needs+" role")
	}
	return ways
}
