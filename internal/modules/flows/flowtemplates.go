package flows

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Flow templates start a Builder Flow from a graph: built-in ones that
// ship with WeManageIt, and each workspace's library, which its
// developers save from their Flows. Choosing one opens it as a new,
// unsaved Flow. A template keeps no credentials, pinned data or Error
// Flow; archived ones are hidden, never deleted, and can be restored.

const schemaTemplates = `
CREATE TABLE IF NOT EXISTS flow_templates (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, description text NOT NULL DEFAULT '',
 category text NOT NULL DEFAULT '', definition text NOT NULL, version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS flow_templates_name ON flow_templates(workspace_id, lower(name)) WHERE archived_at IS NULL;
ALTER TABLE flow_templates ADD COLUMN IF NOT EXISTS plugin text NOT NULL DEFAULT '';
ALTER TABLE flow_templates ADD COLUMN IF NOT EXISTS plugin_template text NOT NULL DEFAULT '';
ALTER TABLE flow_templates ADD COLUMN IF NOT EXISTS plugin_digest text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS flow_templates_plugin ON flow_templates(workspace_id, plugin, plugin_template) WHERE plugin <> '';
`

// FlowTemplate is a template: built-in, or in a workspace's library.
type FlowTemplate struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	BuiltIn     bool   `json:"builtIn"`
	// Plugin is the plugin that shipped it (plugin API 17), or empty.
	Plugin string `json:"plugin,omitempty"`
	// Fill lists what someone using it sets before it runs.
	Fill  []string `json:"fill,omitempty"`
	Graph Graph    `json:"graph"`
	// Needs lists the nodes that ask for more than editing: infrastructure
	// nodes, which run with their own permissions and an Approval, and
	// plugin nodes, with whether their plugin is installed.
	Needs      []TemplateNeed `json:"needs"`
	Version    int            `json:"version,omitempty"`
	CreatedBy  string         `json:"createdBy,omitempty"`
	CreatedAt  *time.Time     `json:"createdAt,omitempty"`
	UpdatedBy  string         `json:"updatedBy,omitempty"`
	UpdatedAt  *time.Time     `json:"updatedAt,omitempty"`
	ArchivedAt *time.Time     `json:"archivedAt,omitempty"`
}

// TemplateNeed is one thing a template needs: kind infrastructure or
// plugin, and a label such as "Run Action".
type TemplateNeed struct {
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	Installed bool   `json:"installed"`
}

// TemplateInput saves a template; Graph is optional on an update, which
// then keeps the graph.
type TemplateInput struct {
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Graph       *Graph `json:"graph,omitempty"`
	Version     int    `json:"version"`
}

// infrastructureNodes run on Servers, Stacks and clusters: with the permissions of
// whoever the run acts as, and an Approval when they make changes.
var infrastructureNodes = []string{"wmi.action", "wmi.procedure", "wmi.stack", "wmi.server.command", "wmi.proxmox.guest", "wmi.crowdsec.ban", "wmi.cloud.create", "wmi.cloud.destroy", "wmi.cloud.resize"}

const (
	maxTemplateName        = 80
	maxTemplateDescription = 1000
	maxTemplateCategory    = 40
	builtInPrefix          = "builtin:"
)

//go:embed flowtemplates.json
var builtInJSON []byte

func builtInTemplates() ([]FlowTemplate, error) {
	var list []FlowTemplate
	if err := json.Unmarshal(builtInJSON, &list); err != nil {
		return nil, err
	}
	for i := range list {
		list[i].ID = builtInPrefix + list[i].ID
		list[i].BuiltIn = true
		list[i].Needs = templateNeeds(&list[i].Graph)
	}
	return list, nil
}

func (m *Module) registerTemplates(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flow-templates", m.listTemplates)
	mux.HandleFunc("POST /api/flow-templates", m.saveTemplate)
	mux.HandleFunc("GET /api/flow-templates/{id}", m.getTemplate)
	mux.HandleFunc("PUT /api/flow-templates/{id}", m.saveTemplate)
	mux.HandleFunc("POST /api/flow-templates/{id}/archive", m.archiveTemplate)
	mux.HandleFunc("POST /api/flow-templates/{id}/restore", m.archiveTemplate)
	mux.HandleFunc("POST /api/flows/import/n8n", m.importN8n)
}

// templateNeeds lists a graph's infrastructure and plugin nodes, once
// per node type.
func templateNeeds(g *Graph) []TemplateNeed {
	out := []TemplateNeed{}
	seen := map[string]bool{}
	for _, n := range g.Nodes {
		if seen[n.Type] {
			continue
		}
		seen[n.Type] = true
		t, ok := nodeType(n.Type)
		switch {
		case slices.Contains(infrastructureNodes, n.Type) && ok:
			out = append(out, TemplateNeed{Kind: "infrastructure", Label: t.Spec().Title, Installed: true})
		case strings.HasPrefix(n.Type, "plugin:"):
			label := n.Type
			if ok {
				s := t.Spec()
				label = s.Title
				if s.Plugin != nil {
					label = s.Plugin.Name + ": " + s.Title
				}
			}
			out = append(out, TemplateNeed{Kind: "plugin", Label: label, Installed: ok})
		}
	}
	return out
}

// templateGraph is what a template keeps of a graph: no credentials,
// pinned data, Error Flow or password parameters, which belong to whoever
// uses it.
func templateGraph(g Graph) Graph {
	b, _ := json.Marshal(g)
	var out Graph
	_ = json.Unmarshal(b, &out)
	out.PinData = nil
	out.Settings.ErrorFlow = ""
	for i := range out.Nodes {
		n := &out.Nodes[i]
		n.Credentials = nil
		if t, ok := nodeType(n.Type); ok {
			for _, p := range t.Spec().Parameters {
				if p.Type == "password" {
					delete(n.Parameters, p.Name)
				}
			}
		}
	}
	if out.Nodes == nil {
		out.Nodes = []Node{}
	}
	if out.Edges == nil {
		out.Edges = []Edge{}
	}
	return out
}

// callerWorkspace is the workspace a template request is for: the one it
// names, or the default; the caller must be a member.
func (m *Module) callerWorkspace(w http.ResponseWriter, r *http.Request, id string) (string, bool) {
	if id == "" {
		id = workspaces.DefaultID
	}
	if !workspaces.Exists(r.Context(), m.DB, id) {
		platform.Error(w, 400, "Choose an existing workspace")
		return "", false
	}
	if workspaces.CallerRole(r.Context(), m.DB, id) == "" {
		platform.Error(w, 403, "You are not a member of that workspace")
		return "", false
	}
	return id, true
}

func (m *Module) listTemplates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ws, ok := m.callerWorkspace(w, r, r.URL.Query().Get("workspaceId"))
	if !ok {
		return
	}
	out, err := builtInTemplates()
	if err != nil {
		platform.Error(w, 500, "Could not read the built-in templates")
		return
	}
	lib, err := m.libraryTemplates(r.Context(), ws, "", r.URL.Query().Get("archived") == "true")
	if err != nil {
		platform.Error(w, 500, "Could not list the templates")
		return
	}
	platform.JSON(w, 200, append(out, lib...))
}

// libraryTemplates reads a workspace's templates, or one by ID.
func (m *Module) libraryTemplates(ctx context.Context, workspace, id string, archived bool) ([]FlowTemplate, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,workspace_id,name,description,category,definition,version,created_by,created_at,updated_by,updated_at,archived_at,plugin
 FROM flow_templates WHERE ($1='' OR workspace_id::text=$1) AND ($2='' OR id::text=$2) AND ($3 OR archived_at IS NULL) ORDER BY lower(name)`, workspace, id, archived || id != "")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FlowTemplate{}
	for rows.Next() {
		var t FlowTemplate
		var sealed string
		var created, updated time.Time
		if err := rows.Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.Description, &t.Category, &sealed, &t.Version, &t.CreatedBy, &created, &t.UpdatedBy, &updated, &t.ArchivedAt, &t.Plugin); err != nil {
			return nil, err
		}
		t.CreatedAt, t.UpdatedAt = &created, &updated
		if t.Graph, err = m.openGraph(sealed); err != nil {
			return nil, err
		}
		t.Needs = templateNeeds(&t.Graph)
		out = append(out, t)
	}
	return out, rows.Err()
}

// template reads a built-in or library template by ID.
func (m *Module) template(ctx context.Context, id string) (FlowTemplate, error) {
	if strings.HasPrefix(id, builtInPrefix) {
		list, err := builtInTemplates()
		if err != nil {
			return FlowTemplate{}, err
		}
		for _, t := range list {
			if t.ID == id {
				return t, nil
			}
		}
		return FlowTemplate{}, pgx.ErrNoRows
	}
	if !uuidLike(id) {
		return FlowTemplate{}, pgx.ErrNoRows
	}
	list, err := m.libraryTemplates(ctx, "", id, true)
	if err == nil && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return FlowTemplate{}, err
	}
	return list[0], nil
}

func uuidLike(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

func (m *Module) getTemplate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	t, err := m.template(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Template not found")
		return
	}
	if !t.BuiltIn {
		if _, ok := m.callerWorkspace(w, r, t.WorkspaceID); !ok {
			return
		}
	}
	platform.JSON(w, 200, t)
}

func checkTemplateInput(in *TemplateInput) string {
	in.Name, in.Category, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Category), strings.TrimSpace(in.Description)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > maxTemplateName:
		return "Give the template a name of up to 80 characters"
	case utf8.RuneCountInString(in.Description) > maxTemplateDescription:
		return "Keep the description to 1000 characters"
	case utf8.RuneCountInString(in.Category) > maxTemplateCategory:
		return "Keep the category to 40 characters"
	}
	if g := in.Graph; g != nil {
		switch {
		case len(g.Nodes) == 0:
			return "A template needs at least one node"
		case len(g.Nodes) > maxNodes:
			return "A template has at most 500 nodes"
		case len(g.Edges) > maxEdges:
			return "A template has at most 2000 connections"
		}
	}
	return ""
}

// saveTemplate adds a template to a workspace's library (POST) or changes
// one (PUT). Developers and admins of the workspace may.
func (m *Module) saveTemplate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TemplateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := checkTemplateInput(&in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	ws := in.WorkspaceID
	if id != "" {
		t, err := m.template(ctx, id)
		if err != nil || t.BuiltIn {
			platform.Error(w, 404, "Template not found")
			return
		}
		if t.ArchivedAt != nil {
			platform.Error(w, 409, "Restore the template before changing it")
			return
		}
		if ws != "" && ws != t.WorkspaceID {
			platform.Error(w, 403, "The template is in another workspace")
			return
		}
		ws = t.WorkspaceID
		if in.Graph == nil {
			in.Graph = &t.Graph
		}
	} else if in.Graph == nil {
		platform.Error(w, 400, "A template needs at least one node")
		return
	}
	ws, ok := m.callerWorkspace(w, r, ws)
	if !ok || !workspaces.RequireDeveloper(w, r, m.DB, ws) {
		return
	}
	g := templateGraph(*in.Graph)
	sealed := m.seal(g)
	if len(sealed) > maxGraphDefinitionSz {
		platform.Error(w, 400, "The template is larger than 4 MB")
		return
	}
	user := platform.CurrentUser(r).Username
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(ctx, `INSERT INTO flow_templates(id,workspace_id,name,description,category,definition,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$7)`,
			id, ws, in.Name, in.Description, in.Category, sealed, user)
	} else {
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(ctx, `UPDATE flow_templates SET name=$2,description=$3,category=$4,definition=$5,version=version+1,updated_by=$6,updated_at=now()
 WHERE id::text=$1 AND archived_at IS NULL AND ($7=0 OR version=$7)`, id, in.Name, in.Description, in.Category, sealed, user, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This template changed since you opened it. Reload it before saving.")
			return
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "Another template in this workspace has that name")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the template")
		return
	}
	action := "flow.template.create"
	if r.PathValue("id") != "" {
		action = "flow.template.update"
	}
	platform.Audit(m.DB, r, action, id, "success")
	t, err := m.template(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the template")
		return
	}
	status := 200
	if r.PathValue("id") == "" {
		status = 201
	}
	platform.JSON(w, status, t)
}

// archiveTemplate hides a library template (archive) or shows it again
// (restore). Nothing is deleted.
func (m *Module) archiveTemplate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	t, err := m.template(ctx, r.PathValue("id"))
	if err != nil || t.BuiltIn {
		platform.Error(w, 404, "Template not found")
		return
	}
	if _, ok := m.callerWorkspace(w, r, t.WorkspaceID); !ok || !workspaces.RequireDeveloper(w, r, m.DB, t.WorkspaceID) {
		return
	}
	restore := strings.HasSuffix(r.URL.Path, "/restore")
	user := platform.CurrentUser(r).Username
	if restore {
		_, err = m.DB.Exec(ctx, `UPDATE flow_templates SET archived_at=NULL,updated_by=$2,updated_at=now() WHERE id::text=$1`, t.ID, user)
	} else {
		_, err = m.DB.Exec(ctx, `UPDATE flow_templates SET archived_at=COALESCE(archived_at,now()),updated_by=$2,updated_at=now() WHERE id::text=$1`, t.ID, user)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "Another template in this workspace has that name; rename one first")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not change the template")
		return
	}
	action := "flow.template.archive"
	if restore {
		action = "flow.template.restore"
	}
	platform.Audit(m.DB, r, action, t.ID, "success")
	if t, err = m.template(ctx, t.ID); err != nil {
		platform.Error(w, 500, "Could not load the template")
		return
	}
	platform.JSON(w, 200, t)
}

// importN8n converts a workflow exported from n8n into an unsaved graph,
// for the editor. It runs and fetches nothing.
func (m *Module) importN8n(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		WorkspaceID string `json:"workspaceId"`
		Text        string `json:"text"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ws, ok := m.callerWorkspace(w, r, in.WorkspaceID)
	if !ok || !workspaces.RequireDeveloper(w, r, m.DB, ws) {
		return
	}
	out, err := ImportN8n([]byte(in.Text))
	if err != nil {
		msg := err.Error()
		platform.Error(w, 400, strings.ToUpper(msg[:1])+msg[1:])
		return
	}
	platform.JSON(w, 200, out)
}
