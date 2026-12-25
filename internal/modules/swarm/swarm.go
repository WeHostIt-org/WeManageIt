// Package swarm manages Docker Swarms. A Swarm is reached through one or
// more of its manager nodes, each an existing Docker environment; Core uses
// the first manager that answers and belongs to the Swarm it recorded, so a
// Swarm stays manageable while one manager is down. Everything else (nodes,
// services, tasks, stacks, configs, secrets, overlay networks and cluster
// volumes) is read from and written to Docker's Swarm API on that manager.
package swarm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE IF NOT EXISTS swarms(id uuid PRIMARY KEY,name text NOT NULL,description text NOT NULL DEFAULT '',cluster_id text NOT NULL,
 health text NOT NULL DEFAULT 'unknown' CHECK(health IN ('healthy','degraded','down','unknown')),health_summary text NOT NULL DEFAULT '',checked_at timestamptz,
 version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS swarms_name ON swarms(lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS swarms_cluster ON swarms(cluster_id);
CREATE TABLE IF NOT EXISTS swarm_managers(swarm_id uuid NOT NULL REFERENCES swarms(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,position integer NOT NULL,PRIMARY KEY(swarm_id,environment_id));
`

type Module struct {
	DB           *pgxpool.Pool
	Environments *environments.Module
	Jobs         *jobs.Module
	// Alert raises (or, with raise false, resolves) a Swarm health alert.
	Alert func(ctx context.Context, key, swarmID, name, level, title, message string, raise bool) error
	// RegistryAuth returns the X-Registry-Auth header for an image pulled
	// through a manager environment.
	RegistryAuth func(ctx context.Context, environmentID, image string) (string, string, error)
	// RegistryConfig returns registry credentials (a Docker config.json)
	// for stack deployments through a manager environment.
	RegistryConfig func(ctx context.Context, environmentID string) ([]byte, error)
	// Command runs the docker CLI; replaced in tests.
	Command func(ctx context.Context, name string, args ...string) *exec.Cmd
	// ContainerDefinition reads a container's settings as the container
	// editor's form, by ID or name.
	ContainerDefinition func(ctx context.Context, environmentID, container string) (containers.CreateInput, error)
	// AdmitImages checks images by the supply chain rules before a service
	// runs them, after Admit (images.go). It answers the digest of each one
	// the service is held to.
	AdmitImages func(ctx context.Context, managerID, swarmID, subject string, images []string, out io.Writer) (map[string]string, error)
	// Enforced reports whether there is any supply chain rule to check.
	Enforced func(ctx context.Context) (bool, error)
	// Admit decides whether a stack or service may be deployed (readiness
	// rules and deploy policies); what it warns about goes to out.
	Admit func(ctx context.Context, d Deployment, out io.Writer) error
	// Vault seals saved stack variables.
	Vault *platform.Vault
	// Now is replaced in tests.
	Now   func() time.Time
	locks sync.Map
}

// New prepares the Swarm tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, e *environments.Module, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.swarm.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+stackSchema); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Environments: e, Jobs: queue}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/swarms", m.list)
	mux.HandleFunc("POST /api/swarms", m.save)
	mux.HandleFunc("GET /api/swarms/{id}", m.get)
	mux.HandleFunc("PUT /api/swarms/{id}", m.save)
	mux.HandleFunc("DELETE /api/swarms/{id}", m.remove)
	mux.HandleFunc("GET /api/swarms/{id}/health", m.health)
	mux.HandleFunc("GET /api/swarms/{id}/join", m.join)
	mux.HandleFunc("GET /api/swarms/{id}/nodes", m.listNodes)
	mux.HandleFunc("GET /api/swarms/{id}/nodes/{node}", m.inspectNode)
	mux.HandleFunc("PUT /api/swarms/{id}/nodes/{node}", m.updateNode)
	mux.HandleFunc("DELETE /api/swarms/{id}/nodes/{node}", m.removeNode)
	m.registerServices(mux)
	m.registerStacks(mux)
	m.registerObjects(mux)
	m.registerNetworks(mux)
}

// Manager is a manager node Core uses to reach a Swarm.
type Manager struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
}

// Swarm is a connected Docker Swarm.
type Swarm struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	ClusterID   string    `json:"clusterId"`
	Managers    []Manager `json:"managers"`
	// Health is the last checked state: healthy, degraded, down or unknown.
	Health        string     `json:"health"`
	HealthSummary string     `json:"healthSummary"`
	CheckedAt     *time.Time `json:"checkedAt"`
	Version       int        `json:"version"`
	CreatedBy     string     `json:"createdBy"`
	CreatedAt     time.Time  `json:"createdAt"`
}

// Input connects or changes a Swarm.
type Input struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Managers are Docker environments on the Swarm's manager nodes, in the
	// order Core tries them.
	Managers []string `json:"managers"`
	Version  int      `json:"version"`
}

var (
	uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	// objectRef is a Swarm object's ID or name.
	objectRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
)

func (in *Input) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if in.Name == "" || len(in.Name) > 80 {
		return errors.New("Name must contain 1–80 characters")
	}
	if len(in.Description) > 500 {
		return errors.New("Keep the description to 500 characters")
	}
	if len(in.Managers) == 0 || len(in.Managers) > 7 {
		return errors.New("Choose 1–7 manager servers")
	}
	seen := map[string]bool{}
	for _, id := range in.Managers {
		if !uuidText.MatchString(id) || seen[id] {
			return errors.New("Choose each manager server once")
		}
		seen[id] = true
	}
	return nil
}

func (m *Module) load(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, where string, args ...any) ([]Swarm, error) {
	rows, err := q.Query(ctx, `SELECT s.id,s.name,s.description,s.cluster_id,s.health,s.health_summary,s.checked_at,s.version,s.created_by,s.created_at,
 COALESCE(array_agg(e.id::text ORDER BY sm.position) FILTER (WHERE e.id IS NOT NULL),'{}'),COALESCE(array_agg(e.name ORDER BY sm.position) FILTER (WHERE e.id IS NOT NULL),'{}')
 FROM swarms s LEFT JOIN swarm_managers sm ON sm.swarm_id=s.id LEFT JOIN environments e ON e.id=sm.environment_id `+where+` GROUP BY s.id ORDER BY s.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Swarm{}
	for rows.Next() {
		var s Swarm
		var ids, names []string
		if err = rows.Scan(&s.ID, &s.Name, &s.Description, &s.ClusterID, &s.Health, &s.HealthSummary, &s.CheckedAt, &s.Version, &s.CreatedBy, &s.CreatedAt, &ids, &names); err != nil {
			return nil, err
		}
		s.Managers = []Manager{}
		for i := range ids {
			s.Managers = append(s.Managers, Manager{EnvironmentID: ids[i], Name: names[i]})
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Get returns one Swarm.
func (m *Module) Get(ctx context.Context, id string) (Swarm, error) {
	if !uuidText.MatchString(id) {
		return Swarm{}, pgx.ErrNoRows
	}
	list, err := m.load(ctx, m.DB, "WHERE s.id=$1", id)
	if err != nil {
		return Swarm{}, err
	}
	if len(list) == 0 {
		return Swarm{}, pgx.ErrNoRows
	}
	return list[0], nil
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	list, err := m.load(r.Context(), m.DB, "")
	if err != nil {
		platform.Error(w, 500, "Could not load Swarms")
		return
	}
	reach := platform.Reaching(r, "read")
	for i := range list {
		list[i].hideServers(reach)
	}
	platform.JSON(w, 200, list)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	s, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Swarm not found")
		return
	}
	s.hideServers(platform.Reaching(r, "read"))
	platform.JSON(w, 200, s)
}

// hiddenWord stands in for a manager server's name the person may not read.
const hiddenWord = "a manager server"

// hiddenManagers are the Swarm's managers on servers reach does not allow.
func (s Swarm) hiddenManagers(reach platform.Reach) []Manager {
	out := []Manager{}
	for _, mgr := range s.Managers {
		if !reach("server", mgr.EnvironmentID) {
			out = append(out, mgr)
		}
	}
	return out
}

// conceal replaces the names of hidden managers in text.
func conceal(text string, hidden []Manager) string {
	for _, mgr := range hidden {
		if mgr.Name != "" {
			text = strings.ReplaceAll(text, mgr.Name, hiddenWord)
		}
	}
	return text
}

// hideServers leaves out the manager servers the person may not read, and
// their names from the health summary: a permission on a Swarm does not
// reveal its manager servers.
func (s *Swarm) hideServers(reach platform.Reach) {
	hidden := s.hiddenManagers(reach)
	if len(hidden) == 0 {
		return
	}
	kept := []Manager{}
	for _, mgr := range s.Managers {
		if reach("server", mgr.EnvironmentID) {
			kept = append(kept, mgr)
		}
	}
	s.Managers = kept
	s.HealthSummary = conceal(s.HealthSummary, hidden)
}

// swarmInfo is the Swarm part of Docker's /info.
type swarmInfo struct {
	NodeID           string
	NodeAddr         string
	LocalNodeState   string
	ControlAvailable bool
	Error            string
	Nodes, Managers  int
	Cluster          *struct {
		ID   string
		Spec struct{ Name string }
	}
}

// probe connects to one manager environment and reads its Swarm state.
func (m *Module) probe(ctx context.Context, environmentID string) (*containers.Engine, environments.Environment, swarmInfo, error) {
	var info swarmInfo
	env, creds, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, env, info, errors.New("Server not found")
	}
	if env.Kind == "kubernetes" {
		return nil, env, info, fmt.Errorf("%s is a Kubernetes cluster, not a Docker Swarm manager", env.Name)
	}
	e, err := containers.NewEngine(ctx, env, creds, m.Environments.AgentTransport)
	if err != nil {
		return nil, env, info, err
	}
	if e.Podman() {
		e.Close()
		return nil, env, info, fmt.Errorf("%s runs Podman, which has no Swarm mode", env.Name)
	}
	b, err := e.Call(ctx, "GET", "/info", nil)
	if err != nil {
		e.Close()
		return nil, env, info, err
	}
	var data struct{ Swarm swarmInfo }
	if json.Unmarshal(b, &data) != nil {
		e.Close()
		return nil, env, info, errors.New("Invalid engine response")
	}
	return e, env, data.Swarm, nil
}

// managerProblem explains why a probed engine cannot manage a Swarm.
func managerProblem(name string, info swarmInfo) string {
	switch {
	case info.LocalNodeState == "locked":
		return name + " is a locked Swarm manager; unlock it with docker swarm unlock"
	case info.LocalNodeState != "active":
		return name + " is not part of a Swarm"
	case !info.ControlAvailable:
		return name + " is a Swarm worker; choose a manager node"
	case info.Cluster == nil || info.Cluster.ID == "":
		return name + " did not report its Swarm"
	}
	return ""
}

// Conn is a connection to a Swarm through one of its managers.
type Conn struct {
	*containers.Engine
	Swarm   Swarm
	Manager Manager
	NodeID  string
	// Failures are the managers tried before this one.
	Failures []string
}

// Connect reaches a Swarm through the first manager that answers and
// still belongs to it.
func (m *Module) Connect(ctx context.Context, id string) (*Conn, error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(s.Managers) == 0 {
		return nil, errors.New("This Swarm has no manager servers; add one")
	}
	failures := []string{}
	for _, mgr := range s.Managers {
		e, _, info, err := m.probe(ctx, mgr.EnvironmentID)
		if err != nil {
			failures = append(failures, mgr.Name+": "+err.Error())
			continue
		}
		if p := managerProblem(mgr.Name, info); p != "" {
			e.Close()
			failures = append(failures, p)
			continue
		}
		if info.Cluster.ID != s.ClusterID {
			e.Close()
			failures = append(failures, mgr.Name+" now belongs to a different Swarm ("+info.Cluster.ID+")")
			continue
		}
		e.Security = m.restrictions(ctx, s)
		e.Name = s.Name
		return &Conn{Engine: e, Swarm: s, Manager: mgr, NodeID: info.NodeID, Failures: failures}, nil
	}
	return nil, &Unreachable{Failures: failures}
}

// restrictions combines the security restrictions of every manager server:
// services can land on any node, so the strictest applies.
func (m *Module) restrictions(ctx context.Context, s Swarm) environments.Security {
	var out environments.Security
	for _, mgr := range s.Managers {
		env, _, err := m.Environments.Get(ctx, mgr.EnvironmentID)
		if err != nil {
			continue
		}
		r := env.Security
		out.DenyBindMounts = out.DenyBindMounts || r.DenyBindMounts
		out.DenyPrivileged = out.DenyPrivileged || r.DenyPrivileged
		out.DenyHostNamespaces = out.DenyHostNamespaces || r.DenyHostNamespaces
		out.DenyDevices = out.DenyDevices || r.DenyDevices
		out.DenyCapabilities = out.DenyCapabilities || r.DenyCapabilities
		out.DenyTerminals = out.DenyTerminals || r.DenyTerminals
	}
	return out
}

// Unreachable is returned when no manager of a Swarm answered.
type Unreachable struct{ Failures []string }

func (u *Unreachable) Error() string {
	return "No manager of this Swarm is reachable: " + strings.Join(u.Failures, "; ")
}

// conn connects for a request, answering with the error itself.
func (m *Module) conn(w http.ResponseWriter, r *http.Request) *Conn {
	c, err := m.Connect(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Swarm not found")
		return nil
	case err != nil:
		platform.Error(w, 502, err.Error())
		return nil
	}
	return c
}

// engineStatus maps an engine error to an HTTP status.
func engineStatus(err error) int {
	var e *containers.EngineError
	var restricted *environments.Restricted
	var refused *held
	switch {
	case errors.As(err, &refused):
		return 409
	case errors.As(err, &restricted):
		return 403
	case errors.As(err, &e):
		switch e.Status {
		case 400, 404, 409:
			return e.Status
		case 403:
			return 409
		case 503:
			return 503
		}
	}
	return 502
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	// Someone who may change the Swarm but not read some of its manager
	// servers does not see them (hideServers): they stay managers. New
	// managers must be servers the person may read.
	reach := platform.Reaching(r, "read")
	existing, hidden := map[string]bool{}, []Manager{}
	if id != "" {
		if s, err := m.Get(ctx, id); err == nil {
			hidden = s.hiddenManagers(reach)
			for _, mgr := range hidden {
				if !slices.Contains(in.Managers, mgr.EnvironmentID) {
					in.Managers = append(in.Managers, mgr.EnvironmentID)
				}
			}
			for _, mgr := range s.Managers {
				existing[mgr.EnvironmentID] = true
			}
		}
	}
	for _, envID := range in.Managers {
		if !existing[envID] && !reach("server", envID) {
			platform.Error(w, 403, "You do not have read access to that manager server")
			return
		}
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// Every reachable manager must be an active manager of one Swarm; at
	// least one must answer so the Swarm's identity is known.
	cluster, warnings := "", []string{}
	for _, envID := range in.Managers {
		e, env, info, err := m.probe(ctx, envID)
		if err != nil {
			if env.ID == "" {
				platform.Error(w, 400, "Choose existing Docker servers as managers")
				return
			}
			if env.Kind == "kubernetes" || strings.Contains(err.Error(), "Podman") {
				platform.Error(w, 400, conceal(err.Error(), hidden))
				return
			}
			warnings = append(warnings, conceal(env.Name+" is unreachable now: "+err.Error(), hidden))
			continue
		}
		e.Close()
		if p := managerProblem(env.Name, info); p != "" {
			platform.Error(w, 400, conceal(p, hidden))
			return
		}
		if cluster != "" && info.Cluster.ID != cluster {
			platform.Error(w, 400, conceal(env.Name+" belongs to a different Swarm than the other managers", hidden))
			return
		}
		cluster = info.Cluster.ID
	}
	if cluster == "" {
		platform.Error(w, 502, "No chosen manager is reachable, so the Swarm cannot be identified: "+strings.Join(warnings, "; "))
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Swarm")
		return
	}
	defer tx.Rollback(ctx)
	user := platform.CurrentUser(r).Username
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO swarms(id,name,description,cluster_id,created_by) VALUES($1,$2,$3,$4,$5)`, id, in.Name, in.Description, cluster, user)
	} else {
		var current string
		if err = tx.QueryRow(ctx, `SELECT cluster_id FROM swarms WHERE id=$1 FOR UPDATE`, id).Scan(&current); err != nil {
			platform.Error(w, 404, "Swarm not found")
			return
		}
		if current != cluster {
			platform.Error(w, 409, "These managers belong to a different Swarm; connect it as a new Swarm instead")
			return
		}
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE swarms SET name=$2,description=$3,version=version+1 WHERE id=$1 AND version=$4`, id, in.Name, in.Description, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone else changed this Swarm; reload and try again")
			return
		}
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM swarm_managers WHERE swarm_id=$1`, id)
		}
	}
	for i, envID := range in.Managers {
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO swarm_managers(swarm_id,environment_id,position) VALUES($1,$2,$3)`, id, envID, i)
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "swarms_cluster") {
			platform.Error(w, 409, "This Swarm is already connected")
			return
		}
		if strings.Contains(err.Error(), "swarms_name") {
			platform.Error(w, 409, "Another Swarm has this name")
			return
		}
		platform.Error(w, 500, "Could not save the Swarm")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the Swarm")
		return
	}
	platform.Audit(m.DB, r, "swarm.save", id, "success")
	s, _ := m.Get(ctx, id)
	s.hideServers(reach)
	status := 200
	if r.Method == "POST" {
		status = 201
	}
	platform.JSON(w, status, map[string]any{"swarm": s, "warnings": warnings})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !uuidText.MatchString(id) {
		platform.Error(w, 404, "Swarm not found")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM swarms WHERE id=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Swarm not found")
		return
	}
	if m.Alert != nil {
		_ = m.Alert(r.Context(), "swarm:"+id, id, "", "", "", "The Swarm was disconnected from WeManageIt", false)
	}
	platform.Audit(m.DB, r, "swarm.remove", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// call runs one engine request and decodes its JSON answer.
func call(ctx context.Context, e *containers.Engine, method, path string, body, out any) error {
	b, err := e.Call(ctx, method, path, body)
	if err != nil {
		return err
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	if json.Unmarshal(b, out) != nil {
		return errors.New("Invalid engine response")
	}
	return nil
}

// logError records background errors.
func logError(what string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("Swarm background work failed", "task", what, "error", err)
	}
}
