// Package fleets manages many environments at once. Environment groups
// segment environments by stage, customer, site or business unit; Edge
// groups hold agent-managed servers. Fleet deployments put one Compose
// definition on every environment a group targets, with per-group and
// per-device variables; Edge jobs run a script across servers, on demand or
// on a schedule; governance policies check what is deployed to a group and
// detect and remediate drift.
package fleets

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/params"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Jobs         *jobs.Module
	Environments *environments.Module
	Stacks       *stacks.Module
	Git          *gitmodule.Module
	// Engine connects to a Docker environment, for Edge jobs.
	Engine func(ctx context.Context, environmentID string) (*containers.Engine, error)
	// Pull pulls an image an Edge job needs on a server.
	Pull func(ctx context.Context, environmentID, image string, out io.Writer) error
	// Workloads lists a Kubernetes cluster's pod templates, for policy checks.
	Workloads func(ctx context.Context, environmentID string) ([]Manifest, error)
	// openTree reads Git sources; tests replace it.
	openTree func(ctx context.Context, src gitmodule.Source, commit string) (Tree, error)
	now      func() time.Time
	running  sync.WaitGroup
}

// Tree is a fetched Git commit.
type Tree interface {
	Commit() string
	List(dir string) ([]string, error)
	Read(path string) (string, error)
	Close()
}

// Group is a set of environments: those chosen explicitly plus those whose
// tags match. Edge groups only ever contain agent-managed servers.
type Group struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Kind           string            `json:"kind"`
	Purpose        string            `json:"purpose"`
	Description    string            `json:"description"`
	EnvironmentIDs []string          `json:"environmentIds"`
	MatchTags      []string          `json:"matchTags"`
	MatchMode      string            `json:"matchMode"`
	Variables      map[string]string `json:"variables"`
	Members        []Member          `json:"members"`
	Access         []Grant           `json:"access"`
	Version        int               `json:"version"`
	UpdatedAt      time.Time         `json:"updatedAt"`
	UpdatedBy      string            `json:"updatedBy"`
	// Role is the caller's role on the group: admin, operator or viewer.
	Role string `json:"role"`
}

// Member is an environment in a group, and why.
type Member struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Edge     bool   `json:"edge"`
	Explicit bool   `json:"explicit"`
}

// Grant gives a person access to every environment in a group.
type Grant struct {
	UserID   string `json:"userId"`
	Username string `json:"username,omitempty"`
	Role     string `json:"role"`
}

const schema = `CREATE TABLE fleet_groups(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,
 kind text NOT NULL DEFAULT 'environment' CHECK(kind IN ('environment','edge')),
 purpose text NOT NULL DEFAULT 'other' CHECK(purpose IN ('stage','customer','site','business-unit','other')),
 description text NOT NULL DEFAULT '',environment_ids uuid[] NOT NULL DEFAULT '{}',match_tags text[] NOT NULL DEFAULT '{}',
 match_mode text NOT NULL DEFAULT 'any' CHECK(match_mode IN ('any','all')),variables text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE fleet_group_access(group_id uuid NOT NULL REFERENCES fleet_groups(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,role text NOT NULL CHECK(role IN ('viewer','operator')),PRIMARY KEY(group_id,user_id));
CREATE INDEX fleet_group_access_user ON fleet_group_access(user_id);
CREATE TABLE fleet_device_variables(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 variables text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE VIEW fleet_group_members AS
 SELECT g.id AS group_id,e.id AS environment_id,e.id=ANY(g.environment_ids) AS explicit FROM fleet_groups g JOIN environments e
 ON (e.id=ANY(g.environment_ids) OR (cardinality(g.match_tags)>0 AND ((g.match_mode='any' AND e.tags && g.match_tags) OR (g.match_mode='all' AND e.tags @> g.match_tags))))
 AND (g.kind<>'edge' OR e.endpoint LIKE 'agent://%');`

// MemberRows resolves group membership: the environments chosen
// explicitly plus those whose tags match, with Edge groups holding
// agent-managed servers only. It is a subquery rather than a view because
// Core database snapshots cover tables only; give it an alias.
const MemberRows = `(SELECT g.id AS group_id,e.id AS environment_id,e.id=ANY(g.environment_ids) AS explicit FROM fleet_groups g JOIN environments e
 ON (e.id=ANY(g.environment_ids) OR (cardinality(g.match_tags)>0 AND ((g.match_mode='any' AND e.tags && g.match_tags) OR (g.match_mode='all' AND e.tags @> g.match_tags))))
 AND (g.kind<>'edge' OR e.endpoint LIKE 'agent://%'))`

// dropView removes the view the first migration creates: snapshots refuse
// schemas with views.
const dropView = `DROP VIEW IF EXISTS fleet_group_members;`

// migrations are applied in order; each runs once.
var migrations = []string{schema, deploymentSchema, policySchema, edgeSchema, dropView}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, env *environments.Module, s *stacks.Module, g *gitmodule.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fleets.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='fleets' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('fleets',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Environments: env, Stacks: s, Git: g}
	queue.Handle("edge.job", m.executeEdgeJob)
	return m, tx.Commit(ctx)
}

func (m *Module) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fleets/groups", m.listGroups)
	mux.HandleFunc("POST /api/fleets/groups", m.saveGroup)
	mux.HandleFunc("PUT /api/fleets/groups/{id}", m.saveGroup)
	mux.HandleFunc("DELETE /api/fleets/groups/{id}", m.removeGroup)
	mux.HandleFunc("PUT /api/fleets/groups/{id}/access", m.saveAccess)
	mux.HandleFunc("POST /api/fleets/preview", m.previewMembers)
	mux.HandleFunc("GET /api/fleets/devices/{id}/variables", m.deviceVariables)
	mux.HandleFunc("PUT /api/fleets/devices/{id}/variables", m.saveDeviceVariables)
	m.registerDeployments(mux)
	m.registerPolicies(mux)
	m.registerEdgeJobs(mux)
}

var (
	groupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,79}$`)
	purposes  = map[string]bool{"stage": true, "customer": true, "site": true, "business-unit": true, "other": true}
)

// GroupInput creates or updates a group.
type GroupInput struct {
	Name           string            `json:"name"`
	Kind           string            `json:"kind"`
	Purpose        string            `json:"purpose"`
	Description    string            `json:"description"`
	EnvironmentIDs []string          `json:"environmentIds"`
	MatchTags      []string          `json:"matchTags"`
	MatchMode      string            `json:"matchMode"`
	Variables      map[string]string `json:"variables"`
	Version        int               `json:"version"`
}

func (in *GroupInput) normalize() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Kind == "" {
		in.Kind = "environment"
	}
	if in.Purpose == "" {
		in.Purpose = "other"
	}
	if in.MatchMode == "" {
		in.MatchMode = "any"
	}
	in.EnvironmentIDs = unique(in.EnvironmentIDs)
	in.MatchTags = unique(in.MatchTags)
	if in.Variables == nil {
		in.Variables = map[string]string{}
	}
	switch {
	case !groupName.MatchString(in.Name):
		return errors.New("Use a group name of 1–80 letters, digits, spaces, dots, dashes or underscores")
	case in.Kind != "environment" && in.Kind != "edge":
		return errors.New("Choose an environment group or an Edge group")
	case !purposes[in.Purpose]:
		return errors.New("Choose what the group segments: stage, customer, site, business unit or other")
	case in.MatchMode != "any" && in.MatchMode != "all":
		return errors.New("Match any or all of the tags")
	case len(in.Description) > 500:
		return errors.New("Keep the description under 500 characters")
	case len(in.EnvironmentIDs) > 1000 || len(in.MatchTags) > 20:
		return errors.New("Choose at most 1,000 environments and 20 tags")
	}
	for _, t := range in.MatchTags {
		if len(t) > 40 {
			return errors.New("Tags must be 40 characters or fewer")
		}
	}
	return params.Validate(in.Variables)
}

func unique(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range list {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// sealVariables stores variables encrypted: they often hold site-specific
// credentials.
func (m *Module) sealVariables(v map[string]string) string {
	if len(v) == 0 {
		return ""
	}
	b, _ := json.Marshal(v)
	return m.Vault.Seal(string(b))
}

func (m *Module) openVariables(sealed string) (map[string]string, error) {
	out := map[string]string{}
	if sealed == "" {
		return out, nil
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, errors.New("Could not decrypt variables")
	}
	return out, json.Unmarshal([]byte(raw), &out)
}

// roleOn returns the caller's role on each group: administrators hold admin
// on every group; others hold what they were granted.
func (m *Module) roles(ctx context.Context, u platform.User) (map[string]string, bool, error) {
	if u.Role == "admin" {
		return nil, true, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT group_id::text,role FROM fleet_group_access WHERE user_id::text=$1`, u.ID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var g, role string
		if err = rows.Scan(&g, &role); err != nil {
			return nil, false, err
		}
		// Viewers on the platform never operate, whatever the grant says.
		if role == "operator" && u.Role == "viewer" {
			role = "viewer"
		}
		out[g] = role
	}
	return out, false, rows.Err()
}

// Accessible returns the environments a person may use through group access
// at least at role (viewer or operator). all is true for administrators.
func (m *Module) Accessible(ctx context.Context, u platform.User, role string) (envs map[string]bool, all bool, err error) {
	roles, all, err := m.roles(ctx, u)
	if err != nil || all {
		return nil, all, err
	}
	groups := []string{}
	for g, r := range roles {
		if role == "viewer" || r == "operator" {
			groups = append(groups, g)
		}
	}
	envs = map[string]bool{}
	if len(groups) == 0 {
		return envs, false, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT environment_id::text FROM `+MemberRows+` members WHERE group_id::text=ANY($1)`, groups)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, false, err
		}
		envs[id] = true
	}
	return envs, false, rows.Err()
}

// GroupsOf returns the groups an environment belongs to, by ID.
func (m *Module) GroupsOf(ctx context.Context, environmentID string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT group_id::text FROM `+MemberRows+` members WHERE environment_id::text=$1 ORDER BY 1`, environmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Members returns the environments of groups plus chosen environments,
// without duplicates, ordered by name.
func (m *Module) Members(ctx context.Context, groupIDs, environmentIDs []string) ([]Member, error) {
	if groupIDs == nil {
		groupIDs = []string{}
	}
	if environmentIDs == nil {
		environmentIDs = []string{}
	}
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,e.kind,e.endpoint LIKE 'agent://%',bool_or(e.id::text=ANY($2))
 FROM environments e LEFT JOIN `+MemberRows+` gm ON gm.environment_id=e.id
 WHERE gm.group_id::text=ANY($1) OR e.id::text=ANY($2) GROUP BY e.id,e.name,e.kind,e.endpoint ORDER BY e.name`, groupIDs, environmentIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var mb Member
		if err = rows.Scan(&mb.ID, &mb.Name, &mb.Kind, &mb.Edge, &mb.Explicit); err != nil {
			return nil, err
		}
		out = append(out, mb)
	}
	return out, rows.Err()
}

func (m *Module) loadGroups(ctx context.Context, where string, args ...any) ([]Group, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,kind,purpose,description,environment_ids::text[],match_tags,match_mode,variables,version,updated_at,updated_by FROM fleet_groups `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	out := []Group{}
	sealed := []string{}
	for rows.Next() {
		var g Group
		var v string
		if err = rows.Scan(&g.ID, &g.Name, &g.Kind, &g.Purpose, &g.Description, &g.EnvironmentIDs, &g.MatchTags, &g.MatchMode, &v, &g.Version, &g.UpdatedAt, &g.UpdatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
		sealed = append(sealed, v)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	byID := map[string]*Group{}
	for i := range out {
		g := &out[i]
		if g.Variables, err = m.openVariables(sealed[i]); err != nil {
			return nil, err
		}
		g.Members, g.Access = []Member{}, []Grant{}
		byID[g.ID] = g
	}
	rows, err = m.DB.Query(ctx, `SELECT gm.group_id::text,e.id::text,e.name,e.kind,e.endpoint LIKE 'agent://%',gm.explicit FROM `+MemberRows+` gm JOIN environments e ON e.id=gm.environment_id ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var gid string
		var mb Member
		if err = rows.Scan(&gid, &mb.ID, &mb.Name, &mb.Kind, &mb.Edge, &mb.Explicit); err != nil {
			rows.Close()
			return nil, err
		}
		if g := byID[gid]; g != nil {
			g.Members = append(g.Members, mb)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT a.group_id::text,a.user_id::text,u.username,a.role FROM fleet_group_access a JOIN users u ON u.id=a.user_id ORDER BY u.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var gid string
		var a Grant
		if err = rows.Scan(&gid, &a.UserID, &a.Username, &a.Role); err != nil {
			return nil, err
		}
		if g := byID[gid]; g != nil {
			g.Access = append(g.Access, a)
		}
	}
	return out, rows.Err()
}

func (m *Module) listGroups(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	roles, all, err := m.roles(r.Context(), u)
	if err != nil {
		platform.Error(w, 500, "Could not load groups")
		return
	}
	groups, err := m.loadGroups(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load groups")
		return
	}
	out := []Group{}
	for _, g := range groups {
		switch {
		case all:
			g.Role = "admin"
		case roles[g.ID] != "":
			g.Role = roles[g.ID]
			// Variables can hold credentials; access lists are administration.
			g.Variables, g.Access = map[string]string{}, []Grant{}
		default:
			continue
		}
		out = append(out, g)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveGroup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in GroupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var known int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM environments WHERE id::text=ANY($1)`, in.EnvironmentIDs).Scan(&known); err != nil || known != len(in.EnvironmentIDs) {
		platform.Error(w, 400, "One of the chosen environments no longer exists")
		return
	}
	if in.Kind == "edge" {
		var other int
		_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM environments WHERE id::text=ANY($1) AND endpoint NOT LIKE 'agent://%'`, in.EnvironmentIDs).Scan(&other)
		if other > 0 {
			platform.Error(w, 400, "Edge groups hold agent-managed servers only")
			return
		}
	}
	id := r.PathValue("id")
	u := platform.CurrentUser(r)
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO fleet_groups(id,name,kind,purpose,description,environment_ids,match_tags,match_mode,variables,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			id, in.Name, in.Kind, in.Purpose, in.Description, in.EnvironmentIDs, in.MatchTags, in.MatchMode, m.sealVariables(in.Variables), u.Username)
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(r.Context(), `UPDATE fleet_groups SET name=$2,kind=$3,purpose=$4,description=$5,environment_ids=$6,match_tags=$7,match_mode=$8,variables=$9,updated_by=$10,updated_at=now(),version=version+1 WHERE id::text=$1 AND version=$11`,
			id, in.Name, in.Kind, in.Purpose, in.Description, in.EnvironmentIDs, in.MatchTags, in.MatchMode, m.sealVariables(in.Variables), u.Username, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The group changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the group. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "fleet.group.save", id, "success")
	groups, err := m.loadGroups(r.Context(), "WHERE id::text=$1", id)
	if err != nil || len(groups) == 0 {
		platform.Error(w, 500, "Could not load the group")
		return
	}
	groups[0].Role = "admin"
	platform.JSON(w, 200, groups[0])
}

func (m *Module) removeGroup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	var users []string
	_ = m.DB.QueryRow(r.Context(), `SELECT coalesce(array_agg(name ORDER BY name),'{}') FROM (
 SELECT name FROM fleet_deployments WHERE $1::uuid=ANY(group_ids) UNION ALL SELECT name FROM fleet_policies WHERE $1::uuid=ANY(group_ids)
 UNION ALL SELECT name FROM fleet_edge_jobs WHERE $1::uuid=ANY(group_ids)) used`, id).Scan(&users)
	if len(users) > 0 {
		platform.Error(w, 409, "Still targeted by "+strings.Join(users, ", ")+"; change those first")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM fleet_groups WHERE id::text=$1`, id)
	if err != nil {
		platform.Error(w, 500, "Could not remove the group")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Group not found")
		return
	}
	platform.Audit(m.DB, r, "fleet.group.remove", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// saveAccess replaces who may use a group's environments.
func (m *Module) saveAccess(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Grants []Grant `json:"grants"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Grants) > 500 {
		platform.Error(w, 400, "Grant access to at most 500 people per group")
		return
	}
	seen := map[string]bool{}
	for _, g := range in.Grants {
		if g.Role != "viewer" && g.Role != "operator" {
			platform.Error(w, 400, "Grant viewer or operator access")
			return
		}
		if seen[g.UserID] {
			platform.Error(w, 400, "Each person can hold one role on a group")
			return
		}
		seen[g.UserID] = true
	}
	id := r.PathValue("id")
	err := pgx.BeginFunc(r.Context(), m.DB, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(r.Context(), `SELECT true FROM fleet_groups WHERE id::text=$1 FOR UPDATE`, id).Scan(&exists); err != nil {
			return errNotFound
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM fleet_group_access WHERE group_id::text=$1`, id); err != nil {
			return err
		}
		for _, g := range in.Grants {
			if _, err := tx.Exec(r.Context(), `INSERT INTO fleet_group_access(group_id,user_id,role) VALUES($1,$2,$3)`, id, g.UserID, g.Role); err != nil {
				return errors.New("One of the people no longer exists")
			}
		}
		_, err := tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'fleet.group.access',$2,'success')`, platform.CurrentUser(r).Username, id)
		return err
	})
	if errors.Is(err, errNotFound) {
		platform.Error(w, 404, "Group not found")
		return
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

var errNotFound = errors.New("not found")

// previewMembers shows which environments a draft group would hold.
func (m *Module) previewMembers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in GroupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = "preview"
	if err := in.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT e.id::text,e.name,e.kind,e.endpoint LIKE 'agent://%',e.id::text=ANY($1) FROM environments e
 WHERE (e.id::text=ANY($1) OR (cardinality($2::text[])>0 AND (($3='any' AND e.tags && $2::text[]) OR ($3='all' AND e.tags @> $2::text[]))))
 AND ($4<>'edge' OR e.endpoint LIKE 'agent://%') ORDER BY e.name`, in.EnvironmentIDs, in.MatchTags, in.MatchMode, in.Kind)
	if err != nil {
		platform.Error(w, 500, "Could not preview the group")
		return
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var mb Member
		if rows.Scan(&mb.ID, &mb.Name, &mb.Kind, &mb.Edge, &mb.Explicit) == nil {
			out = append(out, mb)
		}
	}
	platform.JSON(w, 200, out)
}

// deviceVariables are one environment's own values, layered over its groups'.
func (m *Module) deviceVariables(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	v, err := m.device(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]any{"variables": v})
}

func (m *Module) device(ctx context.Context, id string) (map[string]string, error) {
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT variables FROM fleet_device_variables WHERE environment_id::text=$1`, id).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, errors.New("Could not load device variables")
	}
	return m.openVariables(sealed)
}

func (m *Module) saveDeviceVariables(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Variables map[string]string `json:"variables"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := params.Validate(in.Variables); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err := m.DB.Exec(r.Context(), `INSERT INTO fleet_device_variables(environment_id,variables,updated_by) VALUES($1,$2,$3)
 ON CONFLICT(environment_id) DO UPDATE SET variables=$2,updated_by=$3,updated_at=now()`, id, m.sealVariables(in.Variables), platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	platform.Audit(m.DB, r, "fleet.device.variables", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// owner is the administrator who last saved a deployment or Edge job.
// Its executions run with that administrator's authority, as Schedules
// do: whoever asks for a run (an operator with group access, a schedule or
// reconciliation) is checked first and recorded in the label and audit log.
func (m *Module) owner(ctx context.Context, table, id string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM `+table+` t JOIN users u ON u.id=t.owner_id WHERE t.id::text=$1 AND u.role='admin' AND u.status='active'`, id).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("The administrator who last saved this is no longer an active administrator; an administrator must save it again before it runs")
	}
	return u, nil
}

// label names an execution, and who asked for it when that is not its owner.
func label(base string, requester, owner platform.User) string {
	if requester.Username != "" && requester.Username != owner.Username {
		return base + " · requested by " + requester.Username
	}
	return base
}
