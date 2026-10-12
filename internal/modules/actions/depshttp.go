package actions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

func (m *Module) registerDependencies(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/action-dependencies", m.dependencies)
	mux.HandleFunc("GET /api/action-dependencies/locks/{key}", m.getLock)
	mux.HandleFunc("GET /api/action-dependencies/settings", m.getDependencySettings)
	mux.HandleFunc("PUT /api/action-dependencies/settings", m.putDependencySettings)
	mux.HandleFunc("GET /api/action-dependency-sets", m.listSets)
	mux.HandleFunc("POST /api/action-dependency-sets", m.saveSet)
	mux.HandleFunc("PUT /api/action-dependency-sets/{id}", m.saveSet)
	mux.HandleFunc("DELETE /api/action-dependency-sets/{id}", m.deleteSet)
	mux.HandleFunc("GET /api/action-dependencies/caches", m.listCaches)
	mux.HandleFunc("DELETE /api/action-dependencies/caches/{environment}/{key}", m.deleteCache)
	mux.HandleFunc("POST /api/action-codebases", m.uploadCodebase)
	mux.HandleFunc("GET /api/action-codebases/{hash}", m.getCodebase)
}

// DependencyInput describes an Action as the editor has it.
type DependencyInput struct {
	ActionID    string   `json:"actionId"`
	WorkspaceID string   `json:"workspaceId"`
	Runtime     string   `json:"runtime"`
	Settings    Settings `json:"settings"`
	Script      string   `json:"script"`
	Codebase    string   `json:"codebase"`
	// Resolve queues resolving when there is no lock yet; Refresh resolves
	// again, replacing the lock, to pick up newer versions.
	Resolve bool `json:"resolve"`
	Refresh bool `json:"refresh"`
}

// DependencyView is what an Action needs and how it is locked.
type DependencyView struct {
	// Ecosystem is empty for runtimes without packages.
	Ecosystem string    `json:"ecosystem"`
	Manifest  *Manifest `json:"manifest"`
	Lock      *Lock     `json:"lock"`
	// Shared are the workspace Actions the script imports.
	Shared   []string `json:"shared"`
	JobID    string   `json:"jobId,omitempty"`
	Registry string   `json:"registry,omitempty"`
}

func (m *Module) dependencies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DependencyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Script) > maxScript {
		platform.Error(w, 400, "Provide a script of up to 256 KiB")
		return
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	rt, ok := RuntimeByID(in.Runtime)
	if !ok {
		platform.Error(w, 400, "Unknown runtime")
		return
	}
	in.Settings.normalize()
	man, shared, err := m.manifest(r.Context(), in.WorkspaceID, in.ActionID, in.Runtime, in.Settings, in.Script, in.Codebase)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out := DependencyView{Ecosystem: EcosystemFor(in.Runtime), Manifest: man, Shared: sortedKeys(shared)}
	if reg, ok := m.dependencySettings(r.Context()).Registries[out.Ecosystem]; ok {
		out.Registry = reg.URL
	}
	if man != nil {
		man.Deps = sortedPackages(man.Deps)
		if in.Refresh {
			_, _ = m.DB.Exec(r.Context(), `DELETE FROM action_locks WHERE key=$1`, man.Key)
			platform.Audit(m.DB, r, "action.dependencies.refresh", man.Key, "success")
		}
		out.Lock, _ = m.storedLock(r.Context(), man.Key)
		if out.Lock == nil && (in.Resolve || in.Refresh) {
			if rt.Kind == "container" && in.Settings.EnvironmentID == "" {
				platform.Error(w, 400, "Choose the Docker server to resolve the dependencies on")
				return
			}
			u := platform.CurrentUser(r)
			j, err := m.Jobs.Enqueue(r.Context(), u, "action.lock", "action-lock:"+man.Key, "Dependencies: "+strings.TrimSpace(in.Runtime),
				lockPayload{ActionID: in.ActionID, Name: in.Runtime, Runtime: in.Runtime, Settings: in.Settings, Script: in.Script, Shared: shared, Manifest: man})
			// Busy means the same dependencies are being resolved already.
			if err != nil && !errors.Is(err, jobs.ErrBusy) {
				platform.Error(w, 500, "Could not queue resolving the dependencies")
				return
			}
			out.JobID = j.ID
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getLock(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	l, err := m.storedLock(r.Context(), r.PathValue("key"))
	if err != nil {
		platform.Error(w, 404, "No lock for these dependencies yet")
		return
	}
	platform.JSON(w, 200, l)
}

// adoptLock keeps a lock made during local development when it matches
// what the Action needs.
func (m *Module) adoptLock(ctx context.Context, a Action, l *Lock) {
	if l == nil {
		return
	}
	man, _, err := m.manifest(ctx, a.WorkspaceID, a.ID, a.Runtime, a.Settings, a.Script, a.Codebase)
	if err != nil || man == nil || l.Key != man.Key || l.Installer != man.Installer {
		return
	}
	spec := installerSpecs[l.Installer]
	files := map[string]string{}
	for _, name := range append(append([]string{}, spec.Lockfiles...), "deno.lock") {
		if body, ok := l.Files[name]; ok && len(body) <= 16<<20 {
			files[name] = body
		}
	}
	if len(files) == 0 {
		return
	}
	adopted := &Lock{Key: man.Key, Ecosystem: man.Ecosystem, Installer: man.Installer, Files: files, Packages: lockPackages(man.Installer, files), ResolvedAt: time.Now().UTC()}
	_, _ = m.storeLock(ctx, adopted)
}

func (m *Module) getDependencySettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s := m.dependencySettings(r.Context())
	if s.Registries == nil {
		s.Registries = map[string]Registry{}
	}
	platform.JSON(w, 200, DependencySettingsView{Registries: s.Registries, Cache: s.Cache, Ecosystems: Ecosystems})
}

// DependencySettingsView is the settings with the ecosystems they cover.
type DependencySettingsView struct {
	Registries map[string]Registry `json:"registries"`
	Cache      CacheSettings       `json:"cache"`
	Ecosystems []Ecosystem         `json:"ecosystems"`
}

func validEcosystem(id string) bool {
	return slices.ContainsFunc(Ecosystems, func(e Ecosystem) bool { return e.ID == id })
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

func (m *Module) putDependencySettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DependencySettings
	if !platform.Decode(w, r, &in) {
		return
	}
	names := map[string]string{}
	for id, reg := range in.Registries {
		reg.URL, reg.Credential, reg.Scope = strings.TrimSpace(reg.URL), strings.TrimSpace(reg.Credential), strings.TrimSpace(reg.Scope)
		switch {
		case !validEcosystem(id):
			platform.Error(w, 400, "Unknown ecosystem "+id)
			return
		case reg.URL == "":
			delete(in.Registries, id)
			continue
		case !validURL(reg.URL):
			platform.Error(w, 400, id+": use an http or https URL without credentials in it; put them in a shared secret")
			return
		case id == "npm" && !reg.Exclusive && !strings.HasPrefix(reg.Scope, "@"):
			platform.Error(w, 400, "npm: give the scope the registry serves (@acme), or make it replace the public registry")
			return
		case (id == "cargo" || id == "rubygems") && !reg.Exclusive:
			platform.Error(w, 400, id+": a private registry replaces the public one; use a registry that also mirrors it")
			return
		case len(reg.Scope) > 512:
			platform.Error(w, 400, id+": keep the scope under 512 characters")
			return
		}
		if reg.Credential != "" {
			names["R_"+strings.ToUpper(id)] = reg.Credential
		}
		in.Registries[id] = reg
	}
	if in.Cache.RetentionDays == 0 {
		in.Cache.RetentionDays = 30
	}
	if in.Cache.RetentionDays < 1 || in.Cache.RetentionDays > 3650 {
		platform.Error(w, 400, "Keep caches for 1 to 3650 days")
		return
	}
	if s := in.Cache.S3; s != nil {
		s.Endpoint, s.Bucket, s.Region, s.Prefix = strings.TrimSpace(s.Endpoint), strings.TrimSpace(s.Bucket), strings.TrimSpace(s.Region), strings.Trim(strings.TrimSpace(s.Prefix), "/")
		if s.Endpoint == "" && s.Bucket == "" {
			in.Cache.S3 = nil
		} else {
			switch {
			case !validURL(s.Endpoint):
				platform.Error(w, 400, "S3: use an http or https endpoint")
				return
			case s.Bucket == "" || len(s.Bucket) > 63:
				platform.Error(w, 400, "S3: name the bucket")
				return
			case s.AccessKey == "" || s.SecretKey == "":
				platform.Error(w, 400, "S3: choose the shared secrets with the access key and the secret key")
				return
			}
			names["S3_ACCESS"], names["S3_SECRET"] = s.AccessKey, s.SecretKey
		}
	}
	if err := sharedvalues.Validate(names); err != nil {
		platform.Error(w, 400, "Choose shared secrets by name")
		return
	}
	for _, name := range names {
		var exists bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name=$1)`, name).Scan(&exists) != nil || !exists {
			platform.Error(w, 400, "There is no shared value named "+name)
			return
		}
	}
	raw, _ := json.Marshal(in)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO action_dependency_settings(id,settings) VALUES(true,$1) ON CONFLICT (id) DO UPDATE SET settings=EXCLUDED.settings`, raw); err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	platform.Audit(m.DB, r, "action.dependencies.settings", "", "success")
	m.getDependencySettings(w, r)
}

// sets lists a workspace's dependency sets.
func (m *Module) sets(ctx context.Context, workspaceID string) ([]DependencySet, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,workspace_id,name,ecosystem,content,is_default,updated_at,updated_by FROM action_dependency_sets WHERE workspace_id::text=$1 ORDER BY name`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DependencySet{}
	for rows.Next() {
		var s DependencySet
		if err = rows.Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Ecosystem, &s.Content, &s.Default, &s.UpdatedAt, &s.UpdatedBy); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) listSets(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	workspace := r.URL.Query().Get("workspace")
	if workspace == "" {
		workspace = workspaces.DefaultID
	}
	out, err := m.sets(r.Context(), workspace)
	if err != nil {
		platform.Error(w, 500, "Could not load dependency sets")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveSet(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in DependencySet
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	switch {
	case !setName.MatchString(in.Name):
		platform.Error(w, 400, "Name the set with up to 64 letters, digits, dots, dashes and underscores")
		return
	case !validEcosystem(in.Ecosystem):
		platform.Error(w, 400, "Choose the ecosystem")
		return
	case len(in.Content) > 64<<10:
		platform.Error(w, 400, "Keep a dependency set under 64 KiB")
		return
	case !workspaces.Exists(r.Context(), m.DB, in.WorkspaceID):
		platform.Error(w, 400, "Choose an existing workspace")
		return
	}
	if _, err := ParseSet(in.Ecosystem, in.Content); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	user := platform.CurrentUser(r).Username
	id := r.PathValue("id")
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO action_dependency_sets(id,workspace_id,name,ecosystem,content,is_default,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			id, in.WorkspaceID, in.Name, in.Ecosystem, in.Content, in.Default, user)
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(r.Context(), `UPDATE action_dependency_sets SET name=$2,ecosystem=$3,content=$4,is_default=$5,updated_by=$6,updated_at=now() WHERE id::text=$1`,
			id, in.Name, in.Ecosystem, in.Content, in.Default, user)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 404, "Dependency set not found")
			return
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "This workspace already has a set with that name, or a default set for that ecosystem")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the dependency set")
		return
	}
	platform.Audit(m.DB, r, "action.dependencies.set", id, "success")
	var s DependencySet
	_ = m.DB.QueryRow(r.Context(), `SELECT id,workspace_id,name,ecosystem,content,is_default,updated_at,updated_by FROM action_dependency_sets WHERE id::text=$1`, id).
		Scan(&s.ID, &s.WorkspaceID, &s.Name, &s.Ecosystem, &s.Content, &s.Default, &s.UpdatedAt, &s.UpdatedBy)
	platform.JSON(w, 200, s)
}

func (m *Module) deleteSet(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM action_dependency_sets WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Dependency set not found")
		return
	}
	platform.Audit(m.DB, r, "action.dependencies.set.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// DependencyCache is a cache volume on a server.
type DependencyCache struct {
	EnvironmentID string    `json:"environmentId"`
	Environment   string    `json:"environment"`
	Key           string    `json:"key"`
	Volume        string    `json:"volume"`
	Installer     string    `json:"installer"`
	Image         string    `json:"image"`
	Packages      int       `json:"packages"`
	FromS3        bool      `json:"fromS3"`
	Ready         bool      `json:"ready"`
	CreatedAt     time.Time `json:"createdAt"`
	UsedAt        time.Time `json:"usedAt"`
}

func (m *Module) listCaches(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT c.environment_id,COALESCE(e.name,''),c.key,c.volume,c.installer,c.image,c.packages,c.from_s3,c.ready,c.created_at,c.used_at
FROM action_dep_caches c LEFT JOIN environments e ON e.id=c.environment_id ORDER BY c.used_at DESC LIMIT 500`)
	if err != nil {
		platform.Error(w, 500, "Could not load dependency caches")
		return
	}
	defer rows.Close()
	out := []DependencyCache{}
	for rows.Next() {
		var c DependencyCache
		if err = rows.Scan(&c.EnvironmentID, &c.Environment, &c.Key, &c.Volume, &c.Installer, &c.Image, &c.Packages, &c.FromS3, &c.Ready, &c.CreatedAt, &c.UsedAt); err != nil {
			platform.Error(w, 500, "Could not read dependency caches")
			return
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) deleteCache(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	env, key := r.PathValue("environment"), r.PathValue("key")
	var volume string
	if m.DB.QueryRow(r.Context(), `SELECT volume FROM action_dep_caches WHERE environment_id::text=$1 AND key=$2`, env, key).Scan(&volume) != nil {
		platform.Error(w, 404, "Cache not found")
		return
	}
	if m.Engine != nil {
		e, err := m.Engine(r.Context(), env)
		if err == nil {
			_, err = e.Call(r.Context(), "DELETE", "/volumes/"+volume, nil)
			e.Close()
		}
		if err != nil && !isNotFound(err) {
			platform.Error(w, 409, "Could not remove the volume: "+err.Error())
			return
		}
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM action_dep_caches WHERE environment_id::text=$1 AND key=$2`, env, key)
	platform.Audit(m.DB, r, "action.dependencies.cache.delete", volume, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
