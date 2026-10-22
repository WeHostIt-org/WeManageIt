package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Kubernetes access: who may do what in a cluster, and in which
// namespaces. Instance administrators administer every cluster. Others
// get a cluster role from access entries (for them or a group they belong
// to), from server permissions on the cluster, or, while the cluster is
// not restricted, from their instance role.
//
//	helpdesk  read everything in its namespaces, and logs
//	operator  helpdesk, plus exec and day-2 operations (restart, scale)
//	user      operator, plus deploying and changing applications,
//	          configuration, Services, claims and Ingresses
//	admin     everything in the cluster: namespaces, quotas, access,
//	          settings and Secret values
//
// Several entries add up: the highest role per namespace counts.

const accessSchema = `CREATE TABLE IF NOT EXISTS kube_settings(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 settings jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS kube_access(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 principal text NOT NULL,role text NOT NULL,namespaces text[] NOT NULL DEFAULT '{}',created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz,UNIQUE(environment_id,principal,role,namespaces));
CREATE INDEX IF NOT EXISTS kube_access_environment ON kube_access(environment_id);`

// Roles in order of power.
var Roles = []string{"helpdesk", "operator", "user", "admin"}

func roleRank(r string) int { return slices.Index(Roles, r) + 1 }

// Verbs a role allows.
const (
	VerbRead    = "read"
	VerbLogs    = "logs"
	VerbExec    = "exec"
	VerbOperate = "operate"
	VerbDeploy  = "deploy"
	VerbSecrets = "secrets"
	VerbManage  = "manage"
)

var roleVerbs = map[string][]string{
	"helpdesk": {VerbRead, VerbLogs},
	"operator": {VerbRead, VerbLogs, VerbExec, VerbOperate},
	"user":     {VerbRead, VerbLogs, VerbExec, VerbOperate, VerbDeploy},
	"admin":    {VerbRead, VerbLogs, VerbExec, VerbOperate, VerbDeploy, VerbSecrets, VerbManage},
}

// ClusterSettings are a cluster's access and governance settings; later
// features add their own fields.
type ClusterSettings struct {
	// Restricted makes access entries and server permissions the only way
	// in for people who are not administrators.
	Restricted bool `json:"restricted"`
	// DefaultNamespaceAdminOnly keeps the default namespace to cluster
	// administrators.
	DefaultNamespaceAdminOnly bool `json:"defaultNamespaceAdminOnly"`
	// ShowSecrets lets users and operators read Secret values in their
	// namespaces; by default only cluster administrators can.
	ShowSecrets bool `json:"showSecrets"`
	// Bindings keeps ClusterRoles and role bindings in the cluster in step
	// with the access entries, for impersonated requests.
	Bindings bool `json:"bindings"`
	// OvercommitLimit caps the CPU and memory namespace quotas may promise,
	// as a multiple of what the nodes offer (1.5 is 150%); 0 is no limit.
	OvercommitLimit float64 `json:"overcommitLimit"`
	// IngressClasses are the ingress classes people below cluster
	// administrator may use; empty allows any.
	IngressClasses []string `json:"ingressClasses"`
	// IngressNamespaces overrides IngressClasses per namespace; an empty
	// list makes Ingress unavailable there.
	IngressNamespaces map[string][]string `json:"ingressNamespaces"`
	// IngressAdminOnly keeps creating and changing Ingresses to cluster
	// administrators.
	IngressAdminOnly bool `json:"ingressAdminOnly"`
	// BlockLoadBalancers and BlockNodePorts refuse those Service types
	// from people below cluster administrator.
	BlockLoadBalancers bool `json:"blockLoadBalancers"`
	BlockNodePorts     bool `json:"blockNodePorts"`
	// PodSecurity is the Pod Security level enforced in namespaces
	// WeManageIt creates; empty sets none.
	PodSecurity string `json:"podSecurity"`
	// Admission rules WeManageIt applies to its own writes: CPU and memory
	// limits on every container, no floating image tags, and images only
	// from Registries when it lists any.
	RequireLimits bool     `json:"requireLimits"`
	BlockLatest   bool     `json:"blockLatest"`
	Registries    []string `json:"registries"`
	// CodeOnly makes Git the way to deploy (see codeonly.go).
	CodeOnly CodeOnly `json:"codeOnly"`
	// StorageClasses are the rules for each storage class, by name.
	StorageClasses map[string]StorageRule `json:"storageClasses"`
	Version        int                    `json:"version"`
	Updated        *time.Time             `json:"updatedAt,omitempty"`
}

// Entry gives a person or group a role in a cluster, in some namespaces
// (none means all).
type Entry struct {
	ID         string     `json:"id"`
	Principal  string     `json:"principal"`
	Name       string     `json:"name"`
	Role       string     `json:"role"`
	Namespaces []string   `json:"namespaces"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
}

// Grant is one source of a person's role in a cluster.
type Grant struct {
	Role       string   `json:"role"`
	Namespaces []string `json:"namespaces"`
	Source     string   `json:"source"`
}

// Access is what one person may do in one cluster.
type Access struct {
	Admin    bool            `json:"admin"`
	Grants   []Grant         `json:"grants"`
	Settings ClusterSettings `json:"-"`
	username string
	userID   string
	userRole string
}

// RoleIn is the person's role in a namespace ("" for none); ns "" asks
// for a cluster-wide role.
func (a Access) RoleIn(ns string) string {
	if a.Admin {
		return "admin"
	}
	best := ""
	for _, g := range a.Grants {
		if len(g.Namespaces) > 0 && (ns == "" || !slices.Contains(g.Namespaces, ns)) {
			continue
		}
		if roleRank(g.Role) > roleRank(best) {
			best = g.Role
		}
	}
	if ns == "default" && a.Settings.DefaultNamespaceAdminOnly && best != "admin" {
		return ""
	}
	return best
}

// Can reports whether the person may do verb in ns ("" for the cluster).
func (a Access) Can(verb, ns string) bool {
	role := a.RoleIn(ns)
	if role == "" {
		return false
	}
	if verb == VerbSecrets && role != "admin" {
		return a.Settings.ShowSecrets && (role == "user" || role == "operator")
	}
	return slices.Contains(roleVerbs[role], verb)
}

// Any reports whether the person has any role in the cluster.
func (a Access) Any() bool {
	if a.Admin {
		return true
	}
	for _, g := range a.Grants {
		if g.Role != "" {
			return true
		}
	}
	return false
}

// Visible filters namespaces to those the person may read.
func (a Access) Visible(all []string) []string {
	out := []string{}
	for _, ns := range all {
		if a.Can(VerbRead, ns) {
			out = append(out, ns)
		}
	}
	return out
}

// Wide reports whether the person reads every namespace, so cluster-wide
// lists need no filtering.
func (a Access) Wide() bool {
	return a.Can(VerbRead, "") && !(a.Settings.DefaultNamespaceAdminOnly && !a.Admin)
}

// Me is a person's own access summary, for the UI.
type Me struct {
	Role       string              `json:"role"`
	Admin      bool                `json:"admin"`
	Grants     []Grant             `json:"grants"`
	Namespaces map[string][]string `json:"namespaces"`
	Cluster    []string            `json:"cluster"`
}

func (a Access) me(namespaces []string) Me {
	out := Me{Role: a.RoleIn(""), Admin: a.Admin, Grants: a.Grants, Namespaces: map[string][]string{}, Cluster: []string{}}
	if out.Grants == nil {
		out.Grants = []Grant{}
	}
	verbs := []string{VerbRead, VerbLogs, VerbExec, VerbOperate, VerbDeploy, VerbSecrets, VerbManage}
	for _, v := range verbs {
		if a.Can(v, "") {
			out.Cluster = append(out.Cluster, v)
		}
	}
	for _, ns := range namespaces {
		for _, v := range verbs {
			if a.Can(v, ns) {
				out.Namespaces[ns] = append(out.Namespaces[ns], v)
			}
		}
	}
	return out
}

func (m *Module) loadSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, env string) ClusterSettings {
	s := ClusterSettings{Version: 0}
	var raw []byte
	var version int
	var at time.Time
	if err := q.QueryRow(ctx, `SELECT settings,version,updated_at FROM kube_settings WHERE environment_id::text=$1`, env).Scan(&raw, &version, &at); err == nil {
		_ = json.Unmarshal(raw, &s)
		s.Version, s.Updated = version, &at
	}
	return s
}

// Settings returns a cluster's settings.
func (m *Module) Settings(ctx context.Context, env string) ClusterSettings {
	return m.loadSettings(ctx, m.DB, env)
}

var instanceRoles = map[string]string{"operator": "operator", "viewer": "helpdesk"}
var levelRoles = map[string]string{"read": "helpdesk", "execute": "operator", "write": "admin"}

// AccessFor works out what a person may do in a cluster. It starts from
// the person's own role: a request raised to reach the cluster (classify
// asks only for read) must not make its holder cluster admin.
func (m *Module) AccessFor(ctx context.Context, u platform.User, env string) Access {
	if d, ok := platform.DelegationFrom(ctx); ok {
		u.Role = d.Role
	}
	a := Access{Settings: m.Settings(ctx, env), Grants: []Grant{}, username: u.Username, userID: u.ID, userRole: u.Role}
	if u.Role == "admin" {
		a.Admin = true
		return a
	}
	if !a.Settings.Restricted {
		if r := instanceRoles[u.Role]; r != "" {
			a.Grants = append(a.Grants, Grant{Role: r, Namespaces: []string{}, Source: "instance role " + u.Role})
		}
	}
	if m.IAMLevel != nil && u.ID != "" {
		if level, _ := m.IAMLevel(ctx, u.ID, "server", env); level != "" {
			a.Grants = append(a.Grants, Grant{Role: levelRoles[level], Namespaces: []string{}, Source: level + " permission on the cluster"})
		}
	}
	principals := []string{"user:" + u.ID}
	if m.Principals != nil && u.ID != "" {
		principals = m.Principals(ctx, u.ID)
	}
	rows, err := m.DB.Query(ctx, `SELECT a.role,a.namespaces,a.principal,coalesce(u.username,g.name,a.principal) FROM kube_access a
 LEFT JOIN users u ON a.principal='user:'||u.id::text LEFT JOIN iam_groups g ON a.principal='group:'||g.id::text
 WHERE a.environment_id::text=$1 AND a.principal=ANY($2) AND (a.expires_at IS NULL OR a.expires_at>now())`, env, principals)
	if err != nil {
		return a
	}
	defer rows.Close()
	for rows.Next() {
		var g Grant
		var principal, name string
		if rows.Scan(&g.Role, &g.Namespaces, &principal, &name) == nil {
			if strings.HasPrefix(principal, "group:") {
				g.Source = "group " + name
			} else {
				g.Source = "access entry"
			}
			a.Grants = append(a.Grants, g)
		}
	}
	return a
}

// ExtraLevel lets people with an access entry on a cluster reach it (read,
// with logs) through the permission layer; the module applies their role.
func (m *Module) ExtraLevel(ctx context.Context, userID, kind, id string) (int, []string) {
	if kind != "server" || m.Principals == nil {
		return 0, nil
	}
	var n int
	if m.DB.QueryRow(ctx, `SELECT count(*) FROM kube_access WHERE environment_id::text=$1 AND principal=ANY($2) AND (expires_at IS NULL OR expires_at>now())`, id, m.Principals(ctx, userID)).Scan(&n) != nil || n == 0 {
		return 0, nil
	}
	return 1, []string{"logs"}
}

var errDenied = errors.New("denied")

// allow checks verb in ns for the request's person and answers 403 when
// it is not allowed.
func (m *Module) allow(w http.ResponseWriter, r *http.Request, env, verb, ns string) (Access, bool) {
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), env)
	if a.Can(verb, ns) {
		return a, true
	}
	where := "this cluster"
	if ns != "" {
		where = "namespace " + ns
	}
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
	} else {
		platform.Error(w, 403, fmt.Sprintf("Your role does not allow %s in %s", verbWords[verb], where))
	}
	return a, false
}

var verbWords = map[string]string{VerbRead: "reading", VerbLogs: "reading logs", VerbExec: "running commands", VerbOperate: "operating workloads",
	VerbDeploy: "deploying and changing resources", VerbSecrets: "reading Secret values", VerbManage: "administering the cluster"}

// kubeCluster resolves a Kubernetes environment from the path.
func (m *Module) kubeCluster(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, bool) {
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return e, nil, false
	}
	if e.Kind != "kubernetes" {
		platform.Error(w, 400, "This environment is not a Kubernetes cluster")
		return e, nil, false
	}
	return e, c, true
}

type AccessView struct {
	Me       Me              `json:"me"`
	Settings ClusterSettings `json:"settings"`
	Entries  []Entry         `json:"entries"`
	Roles    []RoleInfo      `json:"roles"`
}

// RoleInfo describes a role for the UI.
type RoleInfo struct {
	Name  string   `json:"name"`
	Verbs []string `json:"verbs"`
}

func (m *Module) entries(ctx context.Context, env string) []Entry {
	out := []Entry{}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.principal,coalesce(u.username,g.name,a.principal),a.role,a.namespaces,a.created_by,a.created_at,a.expires_at FROM kube_access a
 LEFT JOIN users u ON a.principal='user:'||u.id::text LEFT JOIN iam_groups g ON a.principal='group:'||g.id::text
 WHERE a.environment_id::text=$1 ORDER BY 3,a.role`, env)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var e Entry
		if rows.Scan(&e.ID, &e.Principal, &e.Name, &e.Role, &e.Namespaces, &e.CreatedBy, &e.CreatedAt, &e.ExpiresAt) == nil {
			out = append(out, e)
		}
	}
	return out
}

// access shows the person's own access, and for cluster administrators
// the settings and entries.
func (m *Module) access(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	namespaces := []string{}
	var list struct {
		Items []struct {
			Metadata struct{ Name string } `json:"metadata"`
		} `json:"items"`
	}
	if _, err := m.get(r.Context(), e, c, "/api/v1/namespaces", &list); err == nil {
		for _, n := range list.Items {
			namespaces = append(namespaces, n.Metadata.Name)
		}
	}
	sort.Strings(namespaces)
	out := AccessView{Me: a.me(namespaces), Settings: a.Settings, Entries: []Entry{}, Roles: []RoleInfo{}}
	for _, r := range Roles {
		out.Roles = append(out.Roles, RoleInfo{Name: r, Verbs: roleVerbs[r]})
	}
	if a.Can(VerbManage, "") {
		out.Entries = m.entries(r.Context(), e.ID)
	}
	platform.JSON(w, 200, out)
}

type EntryInput struct {
	Principal  string     `json:"principal"`
	Role       string     `json:"role"`
	Namespaces []string   `json:"namespaces"`
	ExpiresAt  *time.Time `json:"expiresAt"`
}

func (m *Module) addEntry(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	var in EntryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if roleRank(in.Role) == 0 {
		platform.Error(w, 400, "role is helpdesk, operator, user or admin")
		return
	}
	if in.Namespaces == nil {
		in.Namespaces = []string{}
	}
	if len(in.Namespaces) > 100 {
		platform.Error(w, 400, "At most 100 namespaces")
		return
	}
	for _, ns := range in.Namespaces {
		if !dnsLabel.MatchString(ns) {
			platform.Error(w, 400, "Invalid namespace "+ns)
			return
		}
	}
	sort.Strings(in.Namespaces)
	in.Namespaces = slices.Compact(in.Namespaces)
	// Cluster administrators are cluster-wide.
	if in.Role == "admin" && len(in.Namespaces) > 0 {
		platform.Error(w, 400, "Cluster administrators cover the whole cluster; leave namespaces empty")
		return
	}
	if in.ExpiresAt != nil && in.ExpiresAt.Before(time.Now()) {
		platform.Error(w, 400, "The expiry is in the past")
		return
	}
	kind, id, _ := strings.Cut(in.Principal, ":")
	var exists bool
	switch kind {
	case "user":
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1)`, id).Scan(&exists)
	case "group":
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1)`, id).Scan(&exists)
	}
	if !exists {
		platform.Error(w, 400, "principal is user:<id> or group:<id> of an existing person or group")
		return
	}
	entry := platform.ID()
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the access entry")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `INSERT INTO kube_access(id,environment_id,principal,role,namespaces,created_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		entry, e.ID, in.Principal, in.Role, in.Namespaces, platform.CurrentUser(r).Username, in.ExpiresAt); err != nil {
		platform.Error(w, 409, "This person or group already has that role in those namespaces")
		return
	}
	if err = platform.AuditTx(r.Context(), tx, r, "kubernetes.access.add", e.ID, "success", nil, in); err != nil {
		platform.Error(w, 500, "Could not audit the change")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save the access entry")
		return
	}
	platform.JSON(w, 200, map[string]string{"id": entry, "problem": m.syncAfterChange(r, e.ID)})
}

func (m *Module) removeEntry(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM kube_access WHERE id::text=$1 AND environment_id=$2`, r.PathValue("entry"), e.ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Access entry not found")
		return
	}
	platform.Audit(m.DB, r, "kubernetes.access.remove", e.ID, "success")
	platform.JSON(w, 200, map[string]any{"ok": true, "problem": m.syncAfterChange(r, e.ID)})
}

// saveSettings replaces a cluster's settings; version must match.
func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	var in ClusterSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validateSettings(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	defer tx.Rollback(ctx)
	before := m.loadSettings(ctx, tx, e.ID)
	if before.Version != in.Version {
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	}
	in.Version++
	now := time.Now().UTC()
	in.Updated = &now
	raw, _ := json.Marshal(in)
	if _, err = tx.Exec(ctx, `INSERT INTO kube_settings(environment_id,settings,version,updated_by,updated_at) VALUES($1,$2,$3,$4,now())
 ON CONFLICT(environment_id) DO UPDATE SET settings=EXCLUDED.settings,version=EXCLUDED.version,updated_by=EXCLUDED.updated_by,updated_at=now()`,
		e.ID, raw, in.Version, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "kubernetes.settings", e.ID, "success", before, in); err != nil {
		platform.Error(w, 500, "Could not audit the change")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	problem := ""
	if in.Bindings && (!before.Bindings || in.DefaultNamespaceAdminOnly != before.DefaultNamespaceAdminOnly) {
		problem = m.syncAfterChange(r, e.ID)
	}
	platform.JSON(w, 200, map[string]any{"settings": in, "problem": problem})
}

// validateSettings checks fields later features add; access fields are
// plain switches.
func validateSettings(s *ClusterSettings) error {
	if err := validateAdmission(s); err != nil {
		return err
	}
	if err := validateCodeOnly(s); err != nil {
		return err
	}
	return validateGovernance(s)
}
