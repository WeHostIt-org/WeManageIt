package gitops

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"wemanageit/internal/modules/containers"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

//go:embed resource-sync.schema.json
var schemaJSON []byte

func (m *Module) Register(private, public *http.ServeMux) {
	m.Jobs.Handle("gitops.plan", m.executePlan)
	m.Jobs.Handle("gitops.apply", m.executeApply)
	m.Jobs.Handle("gitops.reconcile", m.executeReconcile)
	private.HandleFunc("GET /api/gitops/syncs", m.list)
	private.HandleFunc("POST /api/gitops/syncs", m.save)
	private.HandleFunc("PUT /api/gitops/syncs/{id}", m.save)
	private.HandleFunc("DELETE /api/gitops/syncs/{id}", m.remove)
	private.HandleFunc("GET /api/gitops/syncs/{id}/plan", m.plan)
	private.HandleFunc("POST /api/gitops/syncs/{id}/refresh", m.refresh)
	private.HandleFunc("POST /api/gitops/syncs/{id}/apply", m.apply)
	private.HandleFunc("GET /api/gitops/export", m.export)
	// The schema documents the file format only; editors fetch it without a session.
	public.HandleFunc("GET /schemas/resource-sync.json", m.schema)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+syncColumns+` FROM gitops_syncs ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load resource syncs")
		return
	}
	defer rows.Close()
	out := []Sync{}
	for rows.Next() {
		s, err := scanSync(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read resource sync")
			return
		}
		out = append(out, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read resource syncs")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Name         string `json:"name"`
		RepositoryID string `json:"repositoryId"`
		Path         string `json:"path"`
		Prune        bool   `json:"prune"`
		Version      int    `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		platform.Error(w, 400, "Resource sync name must contain 1–80 characters")
		return
	}
	if in.Path == "" {
		in.Path = "."
	}
	if in.Path != "." && !gitmodule.ValidPath(in.Path) {
		platform.Error(w, 400, "Use a repository-relative TOML file or directory path without traversal")
		return
	}
	if _, err := m.Git.Repository(r.Context(), in.RepositoryID); err != nil {
		platform.Error(w, 400, "Choose a saved Git repository")
		return
	}
	id := r.PathValue("id")
	var err error
	var count int64
	if id == "" {
		id = platform.ID()
		tag, e := m.DB.Exec(r.Context(), `INSERT INTO gitops_syncs(id,name,repository_id,path,prune,owner_id) VALUES($1,$2,$3,$4,$5,$6)`, id, in.Name, in.RepositoryID, in.Path, in.Prune, platform.CurrentUser(r).ID)
		err, count = e, tag.RowsAffected()
	} else {
		// Any edit invalidates the reviewed plan; queued executions recheck the version.
		tag, e := m.DB.Exec(r.Context(), `UPDATE gitops_syncs SET name=$2,repository_id=$3,path=$4,prune=$5,owner_id=$6,version=version+1,plan='',plan_commit='',plan_digest='',summary='{}',planned_at=NULL WHERE id=$1 AND version=$7`, id, in.Name, in.RepositoryID, in.Path, in.Prune, platform.CurrentUser(r).ID, in.Version)
		err, count = e, tag.RowsAffected()
	}
	if err != nil || count == 0 {
		platform.Error(w, 409, "Could not save resource sync. Check the unique name and refresh stale edits")
		return
	}
	platform.Audit(m.DB, r, "gitops.sync.save", id, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM gitops_syncs WHERE id=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not remove resource sync")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Resource sync not found")
		return
	}
	platform.Audit(m.DB, r, "gitops.sync.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) plan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.getSync(r.Context(), r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Resource sync not found")
		return
	}
	p, err := m.storedPlan(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.Audit(m.DB, r, "gitops.plan.read", r.PathValue("id"), "success")
	platform.JSON(w, 200, p)
}
func (m *Module) refresh(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.getSync(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Resource sync not found")
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "gitops.plan", "gitops:"+s.ID, s.Name+" · plan", planExecution{SyncID: s.ID, Version: s.Version})
	jobs.Accepted(w, j, err)
}
func (m *Module) apply(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Digest string `json:"digest"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	s, err := m.getSync(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Resource sync not found")
		return
	}
	if s.PlanDigest == "" || in.Digest != s.PlanDigest {
		platform.Error(w, 409, "Refresh and review the current plan before applying")
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "gitops.apply", "gitops:"+s.ID, s.Name+" · apply", applyExecution{s.ID, s.Version, s.PlanDigest, platform.CurrentUser(r)})
	jobs.Accepted(w, j, err)
}
func (m *Module) schema(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/schema+json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(schemaJSON)
}

// export renders current repositories, saved stacks and sync-managed deployments as TOML,
// so existing configuration can be committed and brought under a resource sync.
func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	doc, err := m.exportDocument(r)
	if err != nil {
		platform.Error(w, 500, "Could not export configuration")
		return
	}
	text, err := Encode(doc)
	if err != nil {
		platform.Error(w, 500, "Could not export configuration")
		return
	}
	platform.Audit(m.DB, r, "gitops.export", "configuration", "success")
	platform.JSON(w, 200, map[string]string{"toml": text})
}
func (m *Module) exportDocument(r *http.Request) (Document, error) {
	ctx := r.Context()
	st := &state{envs: map[string]environment{}, envNames: map[string]string{}, accNames: map[string]string{}}
	if err := m.load(ctx, st); err != nil {
		return Document{}, err
	}
	var doc Document
	names := []string{}
	for name := range st.repos {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		repo := st.repos[name]
		doc.Repositories = append(doc.Repositories, RepositoryResource{Name: repo.Name, URL: repo.URL, Provider: repo.Provider, Account: st.accNames[repo.AccountID], Branch: repo.Branch, Commit: repo.Commit, ComposePath: repo.ComposePath, Environment: st.envNames[repo.EnvironmentID], Project: repo.Project, Webhook: repo.Webhook, AutoDeploy: repo.AutoDeploy})
	}
	keys := []string{}
	for key := range st.owned {
		if strings.HasPrefix(key, "deployment|") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		o := st.owned[key]
		var in containers.CreateInput
		if json.Unmarshal([]byte(o.State), &in) != nil {
			continue
		}
		envID, _, _ := strings.Cut(strings.TrimPrefix(key, "deployment|"), "/")
		d := DeploymentResource{Name: o.Name, Environment: st.envNames[envID], Image: in.Image, Restart: in.Restart, Network: in.Network, Env: in.Env, Bindings: in.Bindings, Command: in.Command, Labels: in.Labels}
		if in.Name != o.Name {
			d.Container = in.Name
		}
		for _, p := range in.Ports {
			d.Ports = append(d.Ports, PortResource{p.Host, p.Container, p.Protocol, p.Bind})
		}
		for _, mount := range in.Mounts {
			d.Mounts = append(d.Mounts, MountResource{mount.Type, mount.Source, mount.Target, mount.ReadOnly})
		}
		if !in.Start {
			d.Start = &in.Start
		}
		if !in.Pull {
			d.Pull = &in.Pull
		}
		doc.Deployments = append(doc.Deployments, d)
	}
	saved, err := m.Stacks.All(ctx)
	if err != nil {
		return doc, err
	}
	count := map[string]int{}
	for _, s := range saved {
		count[s.Name]++
	}
	for _, s := range saved {
		stack := StackResource{Name: s.Name, Environment: st.envNames[s.EnvironmentID], Compose: s.Definition}
		if count[s.Name] > 1 {
			stack.Name, stack.Project = s.Name+"@"+strings.ReplaceAll(stack.Environment, ":", "-"), s.Name
		}
		doc.Stacks = append(doc.Stacks, stack)
	}
	return doc, nil
}
