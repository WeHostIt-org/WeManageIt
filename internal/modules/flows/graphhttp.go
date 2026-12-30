package flows

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

func (m *Module) registerGraph(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows/{id}/nodes/{node}/webhook", m.opened(m.webhookInfo))
	mux.HandleFunc("POST /api/flows/{id}/nodes/{node}/webhook/secret", m.opened(m.webhookSecret))
	mux.HandleFunc("GET /api/flows/node-types", m.opened(m.nodeTypes))
	mux.HandleFunc("POST /api/flows/node-options", m.nodeOptions)
	mux.HandleFunc("GET /api/flows/{id}/nodes/{node}/hook", m.hookInfo)
	mux.HandleFunc("GET /api/flows/{id}/nodes/{node}/listener", m.listenerInfo)
	mux.HandleFunc("POST /api/flows/{id}/nodes/{node}/hook/secret", m.rotateHook)
	mux.HandleFunc("GET /api/flows/settings", m.getSettings)
	mux.HandleFunc("PUT /api/flows/settings", m.putSettings)
	mux.HandleFunc("POST /api/flows/convert", m.convertDefinition)
	mux.HandleFunc("POST /api/flows/{id}/convert", m.convertFlow)
	mux.HandleFunc("GET /api/flows/{id}/graph", m.opened(m.exportGraph))
	mux.HandleFunc("GET /api/flows/{id}/versions", m.opened(m.versions))
	mux.HandleFunc("GET /api/flows/{id}/versions/{version}", m.opened(m.version))
	mux.HandleFunc("POST /api/flows/{id}/versions/{version}/restore", m.opened(m.restoreVersion))
	mux.HandleFunc("GET /api/flow-runs/{job}/nodes/{path}", m.opened(m.nodeItems))
}

// keepVersion records a Flow's current version in flow_versions, unless
// it is there already: before a save (so versions saved before versions
// were kept are kept too) and after one.
func keepVersion(ctx context.Context, tx pgx.Tx, id, note string) error {
	_, err := tx.Exec(ctx, `INSERT INTO flow_versions(flow_id,version,kind,definition,saved_by,saved_at,note)
 SELECT id,version,kind,definition,updated_by,updated_at,$2 FROM flows WHERE id::text=$1 ON CONFLICT DO NOTHING`, id, note)
	return err
}

func (m *Module) nodeTypes(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if inTenant(r.Context()) {
		platform.JSON(w, 200, tenantNodeSpecs())
		return
	}
	platform.JSON(w, 200, NodeTypes())
}

// ConvertInput converts an OpenFlow definition, or (for a saved Flow)
// the Flow itself when Save is set.
type ConvertInput struct {
	Definition OpenFlow `json:"definition"`
	Save       bool     `json:"save"`
	Version    int      `json:"version"`
}

// Converted is a conversion, and the Flow when it was saved.
type Converted struct {
	Conversion
	Flow *Flow `json:"flow,omitempty"`
}

func (m *Module) convertDefinition(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConvertInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := check(&in.Definition); err != nil {
		badDefinition(w, err)
		return
	}
	platform.JSON(w, 200, Converted{Conversion: Convert(in.Definition)})
}

// convertFlow converts a saved OpenFlow Flow. Saving keeps the OpenFlow
// version in the Flow's versions.
func (m *Module) convertFlow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConvertInput
	if !platform.Decode(w, r, &in) {
		return
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	if f.Kind == KindGraph {
		platform.Error(w, 409, "This Flow is a graph already")
		return
	}
	out := Converted{Conversion: Convert(*f.Definition)}
	if out.Graph.Summary == "" {
		out.Graph.Summary = f.Name
	}
	if !in.Save {
		platform.JSON(w, 200, out)
		return
	}
	if len(out.Problems) > 0 {
		platform.JSON(w, 400, map[string]any{"error": "This Flow does not convert yet", "problems": out.Problems})
		return
	}
	if in.Version != f.Version {
		platform.Error(w, 409, "This flow changed since you opened it. Reload it before converting.")
		return
	}
	if _, err = m.planGraph(r.Context(), f.WorkspaceID, f.ID, f.Name, 0, out.Graph, nil, false); err != nil {
		badDefinition(w, err)
		return
	}
	saved := Flow{ID: f.ID, Kind: KindGraph, Graph: &out.Graph}
	if !m.replaceDefinition(w, r, f, saved, "Converted from OpenFlow version "+strconv.Itoa(f.Version)) {
		return
	}
	platform.Audit(m.DB, r, "flow.convert", f.ID, "success")
	if nf, err := m.load(r.Context(), "", f.ID); err == nil {
		out.Flow = &nf
	}
	platform.JSON(w, 200, out)
}

// replaceDefinition saves a Flow's new definition as its next version,
// keeping the one it replaces.
func (m *Module) replaceDefinition(w http.ResponseWriter, r *http.Request, f, saved Flow, note string) bool {
	var def any = saved.Definition
	if saved.Kind == KindGraph {
		def = saved.Graph
	}
	if !m.unattendedStepUp(w, r, f.ID, saved.Graph) {
		return false
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Flow storage unavailable")
		return false
	}
	defer tx.Rollback(r.Context())
	if err = keepVersion(r.Context(), tx, f.ID, ""); err != nil {
		platform.Error(w, 500, "Could not save the flow")
		return false
	}
	tag, err := tx.Exec(r.Context(), `UPDATE flows SET kind=$2,definition=$3,slots=$4,version=version+1,updated_at=now(),updated_by=$5 WHERE id::text=$1 AND version=$6`,
		f.ID, saved.Kind, m.seal(def), saved.slots(), platform.CurrentUser(r).Username, f.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the flow")
		return false
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This flow changed since you opened it. Reload it.")
		return false
	}
	synced := Flow{ID: f.ID, WorkspaceID: f.WorkspaceID, Name: f.Name, Kind: saved.Kind, Graph: saved.Graph}
	if err = m.syncRoutes(r.Context(), tx, synced, platform.CurrentUser(r).ID); err != nil {
		badDefinition(w, err)
		return false
	}
	if err = m.grantUnattended(r.Context(), tx, f.ID, saved.Graph, platform.CurrentUser(r)); err != nil {
		var refused *SaveError
		if errors.As(err, &refused) {
			platform.Error(w, refused.Status, refused.Message)
		} else {
			platform.Error(w, 500, "Could not save the flow")
		}
		return false
	}
	if err = keepVersion(r.Context(), tx, f.ID, note); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save the flow")
		return false
	}
	if m.Saved != nil {
		m.Saved(f.ID, f.Version+1, platform.CurrentUser(r).Username)
	}
	return true
}

func (m *Module) exportGraph(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	if f.Kind != KindGraph {
		platform.Error(w, 409, "This is an OpenFlow Flow; export it from /api/flows/"+f.ID+"/openflow")
		return
	}
	g := *f.Graph
	if g.Summary == "" {
		g.Summary = f.Name
	}
	if g.Description == "" {
		g.Description = f.Description
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+safeFile(f.Name)+`.graph.json"`)
	platform.JSON(w, 200, g)
}

// FlowVersion is a saved version of a Flow; Definition or Graph is only
// in a single version's read.
type FlowVersion struct {
	Version    int       `json:"version"`
	Kind       string    `json:"kind"`
	SavedBy    string    `json:"savedBy"`
	SavedAt    time.Time `json:"savedAt"`
	Note       string    `json:"note"`
	Definition *OpenFlow `json:"definition,omitempty"`
	Graph      *Graph    `json:"graph,omitempty"`
}

func (m *Module) versions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.load(r.Context(), "", r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,kind,saved_by,saved_at,note FROM flow_versions WHERE flow_id::text=$1 ORDER BY version DESC LIMIT 200`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	defer rows.Close()
	out := []FlowVersion{}
	for rows.Next() {
		var v FlowVersion
		if err = rows.Scan(&v.Version, &v.Kind, &v.SavedBy, &v.SavedAt, &v.Note); err != nil {
			platform.Error(w, 500, "Could not read versions")
			return
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) readVersion(ctx context.Context, id, version string) (FlowVersion, error) {
	var v FlowVersion
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT version,kind,saved_by,saved_at,note,definition FROM flow_versions WHERE flow_id::text=$1 AND version::text=$2`, id, version).
		Scan(&v.Version, &v.Kind, &v.SavedBy, &v.SavedAt, &v.Note, &sealed)
	if err != nil {
		return v, err
	}
	f := Flow{Kind: v.Kind}
	if err = m.openFlow(&f, sealed); err != nil {
		return v, err
	}
	v.Definition, v.Graph = f.Definition, f.Graph
	return v, nil
}

func (m *Module) version(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	v, err := m.readVersion(r.Context(), r.PathValue("id"), r.PathValue("version"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Version not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the version")
		return
	}
	platform.JSON(w, 200, v)
}

// restoreVersion saves an earlier version as the Flow's next one.
func (m *Module) restoreVersion(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return
	}
	if in.Version != f.Version {
		platform.Error(w, 409, "This flow changed since you opened it. Reload it before restoring.")
		return
	}
	v, err := m.readVersion(r.Context(), f.ID, r.PathValue("version"))
	if err != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	saved := Flow{ID: f.ID, Kind: v.Kind, Definition: v.Definition, Graph: v.Graph}
	if v.Kind == KindGraph {
		if err = checkGraph(v.Graph); err == nil {
			err = checkTenantGraph(r.Context(), v.Graph)
		}
	} else if inTenant(r.Context()) {
		err = errTenantOpenFlow
	} else {
		err = check(v.Definition)
	}
	if err != nil {
		badDefinition(w, err)
		return
	}
	if !m.replaceDefinition(w, r, f, saved, "Restored version "+strconv.Itoa(v.Version)) {
		return
	}
	platform.Audit(m.DB, r, "flow.restore", f.ID+"@"+strconv.Itoa(v.Version), "success")
	nf, err := m.load(r.Context(), "", f.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the flow")
		return
	}
	platform.JSON(w, 200, nf)
}

// NodeItems is a page of a node run's input or output items.
type NodeItems struct {
	Path    string   `json:"path"`
	Side    string   `json:"side"`
	Handle  string   `json:"handle"`
	Handles []string `json:"handles"`
	Total   int      `json:"total"`
	Offset  int      `json:"offset"`
	Items   []Item   `json:"items"`
}

var nodePath = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}(\[\d+\])?(>[a-z][a-z0-9_]{0,63}(\[\d+\])?){0,8}$`)

// nodeItems pages a node's items: its output on a handle, or its input,
// gathered from the nodes before it as it ran.
func (m *Module) nodeItems(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	job, path := r.PathValue("job"), r.PathValue("path")
	if !nodePath.MatchString(path) {
		platform.Error(w, 400, "Name a node of the run")
		return
	}
	q := r.URL.Query()
	side := q.Get("side")
	if side == "" {
		side = "output"
	}
	if side != "output" && side != "input" {
		platform.Error(w, 400, "side is input or output")
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	offset = max(offset, 0)
	g, err := m.runGraph(r.Context(), job, path)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	prefix, id := "", path
	if i := strings.LastIndex(path, ">"); i >= 0 {
		prefix, id = path[:i+1], path[i+1:]
	}
	n := g.node(id)
	if n == nil {
		platform.Error(w, 404, "The run's Flow has no such node")
		return
	}
	outputs := func(p string) [][]Item {
		var raw []byte
		if m.DB.QueryRow(r.Context(), `SELECT output FROM flow_node_runs WHERE job_id::text=$1 AND path=$2 ORDER BY run_index DESC LIMIT 1`, job, p).Scan(&raw) != nil {
			return nil
		}
		var out [][]Item
		_ = json.Unmarshal(raw, &out)
		return out
	}
	ins, outs := ports(n)
	handles := outs
	var all [][]Item
	if side == "output" {
		all = outputs(path)
	} else {
		handles = ins
		all = make([][]Item, len(ins))
		for _, e := range g.Edges {
			if e.Target != id {
				continue
			}
			h := handleIndex(ins, e.TargetHandle)
			src := g.node(e.Source)
			if h < 0 || src == nil {
				continue
			}
			_, srcOuts := ports(src)
			sh := handleIndex(srcOuts, e.SourceHandle)
			if got := outputs(prefix + e.Source); sh >= 0 && sh < len(got) {
				all[h] = append(all[h], got[sh]...)
			}
		}
	}
	handle := q.Get("handle")
	hi := handleIndex(handles, handle)
	if hi < 0 {
		platform.Error(w, 400, "The node has no such handle")
		return
	}
	out := NodeItems{Path: path, Side: side, Handle: handles[hi], Handles: handles, Offset: offset, Items: []Item{}}
	if hi < len(all) {
		items := all[hi]
		out.Total = len(items)
		if offset < len(items) {
			out.Items = items[offset:min(offset+limit, len(items))]
		}
	}
	platform.JSON(w, 200, out)
}

// runGraph is the graph a node of a run belongs to: the run's, or a
// sub-Flow's, from the run's plan.
func (m *Module) runGraph(ctx context.Context, job, path string) (*Graph, error) {
	var sealed, kind string
	if err := m.DB.QueryRow(ctx, `SELECT j.payload,fr.kind FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id WHERE fr.job_id::text=$1`, job).Scan(&sealed, &kind); err != nil {
		return nil, err
	}
	if kind != KindGraph {
		return nil, errors.New("not a graph run")
	}
	raw, err := m.Vault.Open(sealed)
	var p plan
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil || p.Graph == nil {
		return nil, errors.New("the run's plan is not available")
	}
	parts := strings.Split(path, ">")
	g := p.Graph
	key := ""
	for _, part := range parts[:len(parts)-1] {
		if i := strings.Index(part, "["); i >= 0 {
			part = part[:i]
		}
		key += part
		sub, ok := p.SubGraphs[key]
		if !ok {
			return nil, errors.New("no such sub-Flow")
		}
		g = &sub
		key += ">"
	}
	return g, nil
}
