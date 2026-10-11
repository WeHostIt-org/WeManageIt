package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// A fork is a workspace copied from another for isolated development. Its
// Routes, Schedules and Triggers start disabled, and its paths carry the
// fork's prefix. Its changes return to the parent by promotion, which is
// paired with the fork.

// ForkInput creates a fork.
type ForkInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// PathPrefix keeps the fork's routes and app paths apart (default from
	// its name).
	PathPrefix string `json:"pathPrefix"`
}

// Fork describes a fork and how it and its parent changed since.
type Fork struct {
	ForkID     string       `json:"forkId"`
	ParentID   string       `json:"parentId"`
	ParentName string       `json:"parentName"`
	CreatedBy  string       `json:"createdBy"`
	CreatedAt  time.Time    `json:"createdAt"`
	Changes    []ForkChange `json:"changes"`
}

// ForkChange is how an item changed since the fork: in the fork, in the
// parent (added, changed, deleted or empty), and whether both did.
type ForkChange struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Fork     string `json:"fork"`
	Parent   string `json:"parent"`
	Conflict bool   `json:"conflict"`
	Diff     string `json:"diff,omitempty"`
}

func (m *Module) registerForks(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/workspaces/{id}/fork", m.fork)
	mux.HandleFunc("GET /api/workspaces/{id}/fork", m.forkStatus)
	mux.HandleFunc("POST /api/workspaces/{id}/fork/update", m.updateFork)
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func (m *Module) fork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ForkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	parent := r.PathValue("id")
	u := platform.CurrentUser(r)
	rules, err := m.rules(r.Context(), parent)
	if err != nil {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	if rules.RestrictForks && !m.bypasses(r.Context(), rules, u) {
		platform.Error(w, 403, "This workspace does not allow forks")
		return
	}
	if in.PathPrefix == "" {
		in.PathPrefix = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(in.Name), "-"), "-")
		if len(in.PathPrefix) > 32 {
			in.PathPrefix = strings.Trim(in.PathPrefix[:32], "-")
		}
	}
	if !prefixPattern.MatchString(in.PathPrefix) {
		platform.Error(w, 400, "Use a path prefix of lowercase letters, digits and dashes")
		return
	}
	ctx := trusted(r.Context())
	base, err := m.Export(ctx, u, parent)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	var parentName string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM workspaces WHERE id::text=$1`, parent).Scan(&parentName)
	if in.Description == "" {
		in.Description = "Fork of " + parentName
	}
	var created struct{ ID string }
	if err := m.call(ctx, u, "POST", "/api/workspaces", map[string]any{"name": in.Name, "description": in.Description}, &created); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	raw, _ := json.Marshal(base)
	if _, err = m.DB.Exec(ctx, `INSERT INTO workspace_forks(fork_id,parent_id,base,created_by) VALUES($1,$2,$3,$4)`, created.ID, parent, m.Vault.Seal(string(raw)), u.Username); err == nil {
		_, err = m.DB.Exec(ctx, `INSERT INTO delivery_settings(workspace_id,promotes_to,path_prefix,owner_id) VALUES($1,$2,$3,$4)`, created.ID, parent, in.PathPrefix, u.ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not record the fork")
		return
	}
	// Variables are shared by the instance; items are copied.
	base.Variables = nil
	changes, err := m.Apply(ctx, u, created.ID, base, Options{Disable: true, Message: "Forked from " + parentName, DeployApps: true})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "workspace.fork", created.ID, "from "+parent)
	platform.JSON(w, 200, map[string]any{"id": created.ID, "changes": changes})
}

// forkOf reads a fork's parent and its state when forked.
func (m *Module) forkOf(ctx context.Context, fork string) (Fork, Bundle, error) {
	var f Fork
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT k.fork_id::text,k.parent_id::text,w.name,k.created_by,k.created_at,k.base FROM workspace_forks k JOIN workspaces w ON w.id=k.parent_id
 WHERE k.fork_id::text=$1`, fork).Scan(&f.ForkID, &f.ParentID, &f.ParentName, &f.CreatedBy, &f.CreatedAt, &sealed)
	if err != nil {
		return f, Bundle{}, errors.New("This workspace is not a fork")
	}
	var base Bundle
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &base)
	}
	return f, base, err
}

// compare is how each item changed between base and now.
func compare(base, now Bundle) map[string]string {
	out := map[string]string{}
	was := map[string]string{}
	for _, it := range base.Items {
		was[it.Key()] = it.Hash()
	}
	for _, it := range now.Items {
		h, ok := was[it.Key()]
		switch {
		case !ok:
			out[it.Key()] = "added"
		case h != it.Hash():
			out[it.Key()] = "changed"
		}
		delete(was, it.Key())
	}
	for k := range was {
		out[k] = "deleted"
	}
	return out
}

// withoutActivation compares items as forks hold them: disabled.
func withoutActivation(b Bundle) Bundle {
	out := Bundle{}
	for _, it := range b.Items {
		if activating[it.Kind] {
			it.Spec = clone(it.Spec)
			it.Spec["enabled"] = false
		}
		out.Items = append(out.Items, it)
	}
	return out
}

func (m *Module) forkChanges(ctx context.Context, u platform.User, fork string) (Fork, Bundle, Bundle, error) {
	f, base, err := m.forkOf(ctx, fork)
	if err != nil {
		return f, base, Bundle{}, err
	}
	mine, err := m.Export(ctx, u, fork)
	if err != nil {
		return f, base, mine, err
	}
	theirs, err := m.Export(ctx, u, f.ParentID)
	if err != nil {
		return f, base, mine, err
	}
	inFork := compare(withoutActivation(base), withoutActivation(mine))
	inParent := compare(base, theirs)
	byKey := map[string]Item{}
	for _, it := range theirs.Items {
		byKey[it.Key()] = it
	}
	keys := map[string]bool{}
	for k := range inFork {
		keys[k] = true
	}
	for k := range inParent {
		keys[k] = true
	}
	mineByKey := map[string]Item{}
	for _, it := range mine.Items {
		mineByKey[it.Key()] = it
	}
	f.Changes = []ForkChange{}
	for k := range keys {
		kind, name, _ := strings.Cut(k, "/")
		c := ForkChange{Kind: kind, Name: name, Fork: inFork[k], Parent: inParent[k]}
		c.Conflict = c.Fork != "" && c.Parent != ""
		if c.Fork != "" {
			before, after := "", ""
			if it, ok := byKey[k]; ok {
				before = Text(it)
			}
			if it, ok := mineByKey[k]; ok {
				after = Text(it)
			}
			c.Diff = Diff(before, after)
		}
		f.Changes = append(f.Changes, c)
	}
	return f, base, theirs, nil
}

func (m *Module) forkStatus(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, _, _, err := m.forkChanges(trusted(r.Context()), platform.CurrentUser(r), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, f)
}

// updateFork brings the parent's changes into the fork: items only the
// parent changed are applied, conflicts are left for the person to
// resolve, and the fork's base moves to the parent's current state.
func (m *Module) updateFork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := trusted(r.Context())
	u := platform.CurrentUser(r)
	fork := r.PathValue("id")
	f, base, theirs, err := m.forkChanges(ctx, u, fork)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var take Bundle
	theirsByKey := map[string]Item{}
	for _, it := range theirs.Items {
		theirsByKey[it.Key()] = it
	}
	var conflicts []string
	var deletions []string
	for _, c := range f.Changes {
		key := c.Kind + "/" + c.Name
		switch {
		case c.Conflict:
			conflicts = append(conflicts, key)
		case c.Parent == "added" || c.Parent == "changed":
			take.Items = append(take.Items, theirsByKey[key])
		case c.Parent == "deleted":
			deletions = append(deletions, key)
		}
	}
	changes, err := m.Apply(ctx, u, fork, take, Options{Disable: true, Message: "Update from " + f.ParentName, DeployApps: true})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	// Deleted in the parent and untouched here: delete here too.
	if len(deletions) > 0 {
		mine, _ := m.Export(ctx, u, fork)
		keep := Bundle{}
		for _, it := range mine.Items {
			if !contains(deletions, it.Key()) {
				keep.Items = append(keep.Items, it)
			}
		}
		more, _ := m.Apply(ctx, u, fork, keep, Options{Prune: true, Message: "Update from " + f.ParentName})
		for _, c := range more {
			if c.Op == "delete" {
				changes = append(changes, c)
			}
		}
	}
	// The new base: the parent now, except where conflicts keep the old one.
	newBase := Bundle{}
	baseByKey := map[string]Item{}
	for _, it := range base.Items {
		baseByKey[it.Key()] = it
	}
	for _, it := range theirs.Items {
		if contains(conflicts, it.Key()) {
			if old, ok := baseByKey[it.Key()]; ok {
				newBase.Items = append(newBase.Items, old)
			}
			continue
		}
		newBase.Items = append(newBase.Items, it)
	}
	raw, _ := json.Marshal(newBase)
	_, _ = m.DB.Exec(ctx, `UPDATE workspace_forks SET base=$2 WHERE fork_id::text=$1`, fork, m.Vault.Seal(string(raw)))
	platform.Audit(m.DB, r, "workspace.fork.update", fork, "")
	platform.JSON(w, 200, map[string]any{"changes": changes, "conflicts": conflicts})
}
