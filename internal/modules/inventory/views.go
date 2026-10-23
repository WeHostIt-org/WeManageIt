package inventory

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// Project is an optional grouping and scoping label (decision 2). It is
// not a permission boundary.
type Project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	OwnerGroup  string    `json:"ownerGroup"`
	Assets      int       `json:"assets"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
}

// ProjectInput creates or changes a project.
type ProjectInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	OwnerGroup  string `json:"ownerGroup"`
}

func (in *ProjectInput) validate() string {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		return "Name the project in 1 to 80 characters"
	}
	if utf8.RuneCountInString(in.Description) > 500 {
		return "Keep the description to 500 characters"
	}
	if in.OwnerGroup != "" && !uuidLike(in.OwnerGroup) {
		return "ownerGroup is a group ID"
	}
	return ""
}

func (m *Module) listProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read projects")
		return
	}
	vis, err := m.visibleCanon(ctx, m.viewerFor(r), s)
	if err != nil {
		platform.Error(w, 500, "Could not read projects")
		return
	}
	counts := map[string]int{}
	for id, p := range s.effProject {
		if vis.has(id) && p != "" {
			counts[p]++
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,COALESCE(owner_group::text,''),created_by,created_at FROM inventory_projects ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "Could not read projects")
		return
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		if rows.Scan(&p.ID, &p.Name, &p.Description, &p.OwnerGroup, &p.CreatedBy, &p.CreatedAt) == nil {
			p.Assets = counts[p.ID]
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) projectAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !m.viewerFor(r).right(RightInventory) {
		platform.Error(w, 403, "Projects need the Inventory management right")
		return false
	}
	return true
}

func (m *Module) createProject(w http.ResponseWriter, r *http.Request) {
	var in ProjectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := in.validate(); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if !m.projectAllowed(w, r) {
		return
	}
	id := newID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO inventory_projects(id,name,description,owner_group,created_by) VALUES($1,$2,$3,$4,$5)`,
		id, in.Name, in.Description, nilIf(in.OwnerGroup, ""), platform.CurrentUser(r).Username); err != nil {
		if strings.Contains(err.Error(), "inventory_projects_name") {
			platform.Error(w, 409, "A project with that name exists")
			return
		}
		platform.Error(w, 500, "Could not create the project")
		return
	}
	m.audit(r, "inventory.project.create", id, map[string]any{"name": in.Name})
	var p Project
	_ = m.DB.QueryRow(r.Context(), `SELECT id::text,name,description,COALESCE(owner_group::text,''),created_by,created_at FROM inventory_projects WHERE id=$1`, id).
		Scan(&p.ID, &p.Name, &p.Description, &p.OwnerGroup, &p.CreatedBy, &p.CreatedAt)
	platform.JSON(w, 201, p)
}

func (m *Module) updateProject(w http.ResponseWriter, r *http.Request) {
	var in ProjectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := in.validate(); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if !m.projectAllowed(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE inventory_projects SET name=$2,description=$3,owner_group=$4 WHERE id::text=$1`, r.PathValue("id"), in.Name, in.Description, nilIf(in.OwnerGroup, ""))
	if err != nil {
		if strings.Contains(err.Error(), "inventory_projects_name") {
			platform.Error(w, 409, "A project with that name exists")
			return
		}
		platform.Error(w, 500, "Could not save the project")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Project not found")
		return
	}
	m.audit(r, "inventory.project.update", r.PathValue("id"), map[string]any{"name": in.Name})
	m.bump()
	var p Project
	_ = m.DB.QueryRow(r.Context(), `SELECT id::text,name,description,COALESCE(owner_group::text,''),created_by,created_at FROM inventory_projects WHERE id::text=$1`, r.PathValue("id")).
		Scan(&p.ID, &p.Name, &p.Description, &p.OwnerGroup, &p.CreatedBy, &p.CreatedAt)
	platform.JSON(w, 200, p)
}

func (m *Module) deleteProject(w http.ResponseWriter, r *http.Request) {
	if !m.projectAllowed(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM inventory_projects WHERE id::text=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not delete the project")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Project not found")
		return
	}
	m.audit(r, "inventory.project.delete", r.PathValue("id"), nil)
	m.bump()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// View is a saved map or list view (§5.5). Data in a shared view is
// always read as the viewer.
type View struct {
	ID        string          `json:"id"`
	OwnerKind string          `json:"ownerKind"`
	OwnerID   string          `json:"ownerId"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Query     json.RawMessage `json:"query"`
	Positions json.RawMessage `json:"positions"`
	Version   int             `json:"version"`
	CreatedBy string          `json:"createdBy"`
	UpdatedAt time.Time       `json:"updatedAt"`
	CanEdit   bool            `json:"canEdit"`
}

// ViewInput saves a view.
type ViewInput struct {
	OwnerKind string          `json:"ownerKind"`
	OwnerID   string          `json:"ownerId"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Query     json.RawMessage `json:"query"`
	Positions json.RawMessage `json:"positions"`
	Version   int             `json:"version"`
}

func (m *Module) viewAllowed(ctx context.Context, v *viewer, ownerKind, ownerID string) bool {
	switch ownerKind {
	case "user":
		return ownerID == v.g.UserID
	case "group":
		return v.g.Admin || m.managesGroup(ctx, v.g.UserID, ownerID)
	case "organization":
		return v.g.Admin
	}
	return false
}

func (in *ViewInput) validate(userID string) string {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		return "Name the view in 1 to 80 characters"
	}
	if in.Kind != "map" && in.Kind != "list" {
		return "kind is map or list"
	}
	if in.OwnerKind == "" {
		in.OwnerKind, in.OwnerID = "user", userID
	}
	if in.OwnerKind == "organization" {
		in.OwnerID = ""
	}
	if in.OwnerKind != "user" && in.OwnerKind != "group" && in.OwnerKind != "organization" {
		return "ownerKind is user, group or organization"
	}
	if len(in.Query) == 0 {
		in.Query = json.RawMessage("{}")
	}
	if len(in.Positions) == 0 {
		in.Positions = json.RawMessage("{}")
	}
	var probe map[string]any
	if json.Unmarshal(in.Query, &probe) != nil || json.Unmarshal(in.Positions, &probe) != nil {
		return "query and positions are JSON objects"
	}
	if len(in.Query)+len(in.Positions) > 256<<10 {
		return "Keep a view under 256 KiB"
	}
	return ""
}

func (m *Module) listViews(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewerFor(r)
	rows, err := m.DB.Query(ctx, `SELECT id::text,owner_kind,COALESCE(owner_id::text,''),name,kind,query,positions,version,created_by,updated_at FROM inventory_views
 WHERE (owner_kind='user' AND owner_id::text=$1) OR owner_kind='organization' OR (owner_kind='group' AND owner_id::text=ANY($2)) ORDER BY lower(name)`, v.g.UserID, v.g.Groups)
	if err != nil {
		platform.Error(w, 500, "Could not read views")
		return
	}
	defer rows.Close()
	out := []View{}
	for rows.Next() {
		var x View
		var q, p []byte
		if rows.Scan(&x.ID, &x.OwnerKind, &x.OwnerID, &x.Name, &x.Kind, &q, &p, &x.Version, &x.CreatedBy, &x.UpdatedAt) == nil {
			x.Query, x.Positions = q, p
			x.CanEdit = m.viewAllowed(ctx, v, x.OwnerKind, x.OwnerID)
			out = append(out, x)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createView(w http.ResponseWriter, r *http.Request) {
	var in ViewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	if msg := in.validate(u.ID); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	ctx := r.Context()
	v := m.viewerFor(r)
	if !m.viewAllowed(ctx, v, in.OwnerKind, in.OwnerID) {
		platform.Error(w, 403, "Group views need a manager of the group, organization views an administrator")
		return
	}
	var count int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM inventory_views WHERE created_by=$1`, u.Username).Scan(&count)
	if count >= 100 {
		platform.Error(w, 409, "Keep up to 100 views")
		return
	}
	id := newID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO inventory_views(id,owner_kind,owner_id,name,kind,query,positions,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		id, in.OwnerKind, nilIf(in.OwnerID, ""), in.Name, in.Kind, []byte(in.Query), []byte(in.Positions), u.Username); err != nil {
		platform.Error(w, 500, "Could not save the view")
		return
	}
	if in.OwnerKind != "user" {
		m.audit(r, "inventory.view.share", id, map[string]any{"ownerKind": in.OwnerKind, "ownerId": in.OwnerID, "name": in.Name})
	}
	platform.JSON(w, 201, m.viewByID(ctx, v, id))
}

func (m *Module) viewByID(ctx context.Context, v *viewer, id string) View {
	var x View
	var q, p []byte
	_ = m.DB.QueryRow(ctx, `SELECT id::text,owner_kind,COALESCE(owner_id::text,''),name,kind,query,positions,version,created_by,updated_at FROM inventory_views WHERE id::text=$1`, id).
		Scan(&x.ID, &x.OwnerKind, &x.OwnerID, &x.Name, &x.Kind, &q, &p, &x.Version, &x.CreatedBy, &x.UpdatedAt)
	x.Query, x.Positions = q, p
	x.CanEdit = m.viewAllowed(ctx, v, x.OwnerKind, x.OwnerID)
	return x
}

func (m *Module) updateView(w http.ResponseWriter, r *http.Request) {
	var in ViewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	ctx := r.Context()
	v := m.viewerFor(r)
	old := m.viewByID(ctx, v, r.PathValue("id"))
	if old.ID == "" {
		platform.Error(w, 404, "View not found")
		return
	}
	if !old.CanEdit {
		platform.Error(w, 403, "You may not change this view")
		return
	}
	if in.OwnerKind == "" {
		in.OwnerKind, in.OwnerID = old.OwnerKind, old.OwnerID
	}
	if msg := in.validate(u.ID); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if !m.viewAllowed(ctx, v, in.OwnerKind, in.OwnerID) {
		platform.Error(w, 403, "Group views need a manager of the group, organization views an administrator")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE inventory_views SET owner_kind=$2,owner_id=$3,name=$4,kind=$5,query=$6,positions=$7,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$8`,
		old.ID, in.OwnerKind, nilIf(in.OwnerID, ""), in.Name, in.Kind, []byte(in.Query), []byte(in.Positions), in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the view")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The view changed since you opened it; reload and try again")
		return
	}
	if in.OwnerKind != old.OwnerKind || in.OwnerID != old.OwnerID {
		m.audit(r, "inventory.view.share", old.ID, map[string]any{"ownerKind": in.OwnerKind, "ownerId": in.OwnerID})
	}
	platform.JSON(w, 200, m.viewByID(ctx, v, old.ID))
}

func (m *Module) deleteView(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewerFor(r)
	old := m.viewByID(ctx, v, r.PathValue("id"))
	if old.ID == "" {
		platform.Error(w, 404, "View not found")
		return
	}
	if !old.CanEdit {
		platform.Error(w, 403, "You may not delete this view")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM inventory_views WHERE id::text=$1`, old.ID); err != nil {
		platform.Error(w, 500, "Could not delete the view")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
