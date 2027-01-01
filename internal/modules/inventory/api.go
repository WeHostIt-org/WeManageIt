package inventory

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/resources"
	"wemanageit/internal/platform"
)

// Register adds the inventory's routes (§8.1). Every route is in the API
// catalog with its access; lists are filtered here, per asset.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/inventory/assets", m.list)
	mux.HandleFunc("POST /api/inventory/assets", m.createAsset)
	mux.HandleFunc("GET /api/inventory/assets/{id}", m.get)
	mux.HandleFunc("DELETE /api/inventory/assets/{id}", m.deleteAsset)
	mux.HandleFunc("PUT /api/inventory/assets/{id}/attributes", m.putAttributes)
	mux.HandleFunc("GET /api/inventory/assets/{id}/relationships", m.relationships)
	mux.HandleFunc("GET /api/inventory/assets/{id}/history", m.history)
	mux.HandleFunc("GET /api/inventory/assets/{id}/timeline", m.timeline)
	mux.HandleFunc("POST /api/inventory/assets/{id}/notes", m.note)
	mux.HandleFunc("POST /api/inventory/assets/{id}/split", m.split)
	mux.HandleFunc("PUT /api/inventory/bulk", m.bulk)
	mux.HandleFunc("GET /api/inventory/lookup", m.lookup)
	mux.HandleFunc("POST /api/inventory/edges", m.addEdge)
	mux.HandleFunc("DELETE /api/inventory/edges/{id}", m.removeEdge)
	mux.HandleFunc("POST /api/inventory/edges/{id}/decision", m.decideEdge)
	mux.HandleFunc("GET /api/inventory/matches", m.matches)
	mux.HandleFunc("POST /api/inventory/matches/{id}/decision", m.decideMatch)
	mux.HandleFunc("GET /api/inventory/graph", m.graphRoute)
	mux.HandleFunc("GET /api/inventory/database-use", m.databaseUse)
	mux.HandleFunc("GET /api/inventory/health", m.healthRoute)
	mux.HandleFunc("POST /api/inventory/impact", m.impact)
	mux.HandleFunc("GET /api/inventory/export", m.export)
	mux.HandleFunc("POST /api/inventory/import", m.importCSV)
	mux.HandleFunc("GET /api/inventory/kinds", m.kinds)
	mux.HandleFunc("GET /api/inventory/sources", m.sourcesRoute)
	mux.HandleFunc("POST /api/inventory/sources/{source}/collect", m.collectNow)
	mux.HandleFunc("GET /api/inventory/views", m.listViews)
	mux.HandleFunc("POST /api/inventory/views", m.createView)
	mux.HandleFunc("PUT /api/inventory/views/{id}", m.updateView)
	mux.HandleFunc("DELETE /api/inventory/views/{id}", m.deleteView)
	mux.HandleFunc("GET /api/inventory/projects", m.listProjects)
	mux.HandleFunc("POST /api/inventory/projects", m.createProject)
	mux.HandleFunc("PUT /api/inventory/projects/{id}", m.updateProject)
	mux.HandleFunc("DELETE /api/inventory/projects/{id}", m.deleteProject)
	mux.HandleFunc("GET /api/inventory/backstage", m.getBackstage)
	mux.HandleFunc("PUT /api/inventory/backstage", m.putBackstage)
	mux.HandleFunc("GET /api/inventory/settings", m.getSettings)
	mux.HandleFunc("PUT /api/inventory/settings", m.putSettings)
}

// Ref names a group, user or project.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Summary is an asset in a list.
type Summary struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Source string `json:"source"`
	State  string `json:"state"`
	Health string `json:"health"`
	AtRisk bool   `json:"atRisk"`
	// Location is where it is: its server, cluster or provider.
	Location             string   `json:"location"`
	Owner                *Ref     `json:"owner"`
	Project              *Ref     `json:"project"`
	Criticality          int      `json:"criticality"`
	EffectiveCriticality int      `json:"effectiveCriticality"`
	Stage                string   `json:"stage"`
	Tags                 []string `json:"tags"`
	// Facets counts the sources merged into it (1 when not merged).
	Facets int `json:"facets"`
}

// Page is one page of the inventory.
type Page struct {
	Items     []Summary      `json:"items"`
	Total     int            `json:"total"`
	Offset    int            `json:"offset"`
	Limit     int            `json:"limit"`
	Kinds     map[string]int `json:"kinds"`
	Groups    []GroupCount   `json:"groups"`
	Attention Attention      `json:"attention"`
}

// GroupCount is one group of a grouped list or map.
type GroupCount struct {
	Key    string         `json:"key"`
	Label  string         `json:"label"`
	Count  int            `json:"count"`
	Health map[string]int `json:"health"`
}

// Attention counts what needs a look (§10.2).
type Attention struct {
	NoOwner         int `json:"noOwner"`
	Unprotected     int `json:"unprotected"`
	Unwatched       int `json:"unwatched"`
	WarrantyEnding  int `json:"warrantyEnding"`
	SuggestedEdges  int `json:"suggestedEdges"`
	Matches         int `json:"matches"`
	Conflicts       int `json:"conflicts"`
	StaleManualEdge int `json:"staleEdges"`
}

// ctxData is what a list request reads once.
type ctxData struct {
	s          *snapshot
	vis        *visibility
	health     map[string]Health
	meta       map[[2]string]meta
	groups     map[string]string
	projects   map[string]string
	places     map[string]string
	workspaces map[string]string
	hw         map[string]hwRow
	facets     map[string]int
}

type meta struct {
	description string
	tags        []string
	links       []resources.Link
}

type hwRow struct {
	lifecycle, warrantyEnd, endOfLife, site, assetTag string
}

// catalogKinds are kinds the Resources catalog keeps details for by
// their own ID.
var catalogKinds = map[string]bool{"stack": true, "repository": true, "checkout": true, "build": true, "procedure": true, "action": true, "flow": true, "schedule": true, "registry": true}

// metaRef is where an asset's tags, description and links live: the
// Resources catalog's row for catalog kinds (environment for servers and
// clusters), otherwise a row keyed by the asset's kind and key.
func metaRef(kind, key string) (string, string) {
	_, id, _ := strings.Cut(key, ":")
	switch {
	case kind == "server" || kind == "cluster":
		return "environment", id
	case catalogKinds[kind]:
		return kind, id
	}
	return kind, key
}

func (m *Module) loadMeta(ctx context.Context) map[[2]string]meta {
	out := map[[2]string]meta{}
	rows, err := m.DB.Query(ctx, `SELECT kind,id,description,tags,links FROM resource_metadata`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, id, d string
		var tags []string
		var links []byte
		if rows.Scan(&k, &id, &d, &tags, &links) == nil {
			x := meta{description: d, tags: tags}
			_ = json.Unmarshal(links, &x.links)
			out[[2]string{k, id}] = x
		}
	}
	return out
}

func (m *Module) names(ctx context.Context, query string) map[string]string {
	out := map[string]string{}
	rows, err := m.DB.Query(ctx, query)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = name
		}
	}
	return out
}

// visibleCanon is visibility over primary assets: a merged asset is
// readable when any of its facets is.
func (m *Module) visibleCanon(ctx context.Context, v *viewer, s *snapshot) (*visibility, error) {
	vis, err := m.visible(ctx, v)
	if err != nil || vis.all {
		return vis, err
	}
	for id := range vis.ids {
		vis.ids[s.canon(id)] = true
	}
	return vis, nil
}

func (m *Module) prepare(r *http.Request) (*ctxData, error) {
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	vis, err := m.visibleCanon(ctx, m.viewerFor(r), s)
	if err != nil {
		return nil, err
	}
	d := &ctxData{s: s, vis: vis, health: m.healthOf(ctx, s), meta: m.loadMeta(ctx),
		groups:     m.names(ctx, `SELECT id::text,name FROM iam_groups`),
		projects:   m.names(ctx, `SELECT id::text,name FROM inventory_projects`),
		places:     m.names(ctx, `SELECT id::text,name FROM environments UNION ALL SELECT id::text,name FROM proxmox_integrations`),
		workspaces: m.names(ctx, `SELECT id::text,name FROM workspaces`),
		hw:         map[string]hwRow{}, facets: map[string]int{}}
	rows, err := m.DB.Query(ctx, `SELECT asset_id::text,COALESCE(lifecycle,''),COALESCE(warranty_end::text,''),COALESCE(end_of_life::text,''),site,asset_tag FROM inventory_attributes`)
	if err == nil {
		for rows.Next() {
			var id string
			var h hwRow
			if rows.Scan(&id, &h.lifecycle, &h.warrantyEnd, &h.endOfLife, &h.site, &h.assetTag) == nil {
				d.hw[id] = h
			}
		}
		rows.Close()
	}
	for id, n := range s.nodes {
		d.facets[s.canon(id)]++
		_ = n
	}
	return d, nil
}

func (d *ctxData) tags(n *node) []string {
	if n.kind == "server" || n.kind == "cluster" {
		if t, ok := n.facts["tags"].([]any); ok {
			out := make([]string, 0, len(t))
			for _, x := range t {
				if s, ok := x.(string); ok {
					out = append(out, s)
				}
			}
			return out
		}
		return []string{}
	}
	k, id := metaRef(n.kind, n.key)
	if t := d.meta[[2]string{k, id}].tags; t != nil {
		return t
	}
	return []string{}
}

func (d *ctxData) summary(id string) Summary {
	s := d.s
	n := s.nodes[id]
	a := s.attrs[id]
	h := d.health[id]
	out := Summary{ID: id, Key: n.key, Kind: n.kind, Name: n.name, Source: n.source, State: n.state, Health: h.State, AtRisk: h.AtRisk,
		Criticality: a.criticality, EffectiveCriticality: s.effCrit[id], Stage: a.stage, Tags: d.tags(n), Facets: d.facets[id]}
	if out.Health == "" {
		out.Health = "unknown"
	}
	if out.Stage == "" {
		out.Stage = stageFromTags(out.Tags)
	}
	if g := s.effOwner[id]; g != "" {
		out.Owner = &Ref{ID: g, Name: d.groups[g]}
	}
	if p := s.effProject[id]; p != "" {
		out.Project = &Ref{ID: p, Name: d.projects[p]}
	}
	out.Location = d.places[n.scope]
	if out.Location == "" {
		for _, l := range s.out[id] {
			if l.typ == RunsOn {
				out.Location = s.nodes[l.other].name
				break
			}
		}
	}
	return out
}

// stageFromTags reads stage:<x> or env:<x> tags (decision 1).
func stageFromTags(tags []string) string {
	for _, t := range tags {
		k, v, ok := strings.Cut(strings.ToLower(t), ":")
		if !ok || (k != "stage" && k != "env") {
			continue
		}
		switch v {
		case "prod", "production", "live":
			return "production"
		case "staging", "stage", "preprod", "uat":
			return "staging"
		case "dev", "development":
			return "development"
		case "test", "testing", "qa":
			return "test"
		}
	}
	return ""
}

// filter is a list or map filter (§8.2).
type filter struct {
	kinds                         []string
	q, tag, project, owner, stage string
	health, source, lifecycle     string
	criticality, effective        int
	warrantyBefore                string
	state                         string
	hideAutomation                bool
	matchIDs                      map[string]bool
}

var automationKinds = map[string]bool{"action": true, "flow": true, "procedure": true, "schedule": true, "repository": true, "build": true, "checkout": true, "http-route": true}

func (m *Module) parseFilter(r *http.Request) filter {
	q := r.URL.Query()
	f := filter{kinds: q["kind"], q: strings.TrimSpace(q.Get("q")), tag: q.Get("tag"), project: q.Get("project"), owner: q.Get("owner"), stage: q.Get("stage"),
		health: q.Get("health"), source: q.Get("source"), lifecycle: q.Get("lifecycle"), warrantyBefore: q.Get("warrantyBefore"), state: q.Get("state")}
	f.criticality, _ = strconv.Atoi(q.Get("criticality"))
	f.effective, _ = strconv.Atoi(q.Get("effectiveCriticality"))
	f.hideAutomation = q.Get("automation") == "hide"
	if f.state == "" {
		f.state = "present"
	}
	if len(f.q) >= 2 {
		// Identifiers and descriptions match too.
		f.matchIDs = map[string]bool{}
		if rows, err := m.DB.Query(r.Context(), `SELECT DISTINCT asset_id::text FROM inventory_identifiers WHERE value ILIKE $1`, "%"+likeEscape(f.q)+"%"); err == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					f.matchIDs[id] = true
				}
			}
			rows.Close()
		}
	}
	return f
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// match applies a filter to one primary asset.
func (d *ctxData) match(id string, f filter, sum Summary) bool {
	n := d.s.nodes[id]
	if f.state != "any" && n.state != f.state && !(f.state == "present" && n.state == "missing") {
		return false
	}
	if len(f.kinds) > 0 && !slices.Contains(f.kinds, n.kind) {
		return false
	}
	if f.hideAutomation && automationKinds[n.kind] {
		return false
	}
	if f.q != "" {
		ql := strings.ToLower(f.q)
		hit := strings.Contains(strings.ToLower(n.name), ql) || strings.Contains(strings.ToLower(n.key), ql) || f.matchIDs[id]
		for _, t := range sum.Tags {
			hit = hit || strings.Contains(strings.ToLower(t), ql)
		}
		k, ref := metaRef(n.kind, n.key)
		hit = hit || strings.Contains(strings.ToLower(d.meta[[2]string{k, ref}].description), ql)
		for fid, fn := range d.s.nodes {
			if fn.primary == id && (strings.Contains(strings.ToLower(fn.name), ql) || f.matchIDs[fid]) {
				hit = true
			}
		}
		if !hit {
			return false
		}
	}
	if f.tag != "" && !slices.Contains(sum.Tags, f.tag) {
		return false
	}
	if !refMatches(f.project, sum.Project) || !refMatches(f.owner, sum.Owner) {
		return false
	}
	if f.stage != "" && sum.Stage != f.stage {
		return false
	}
	if f.health != "" && sum.Health != f.health {
		return false
	}
	if f.source != "" && !strings.HasPrefix(n.source, f.source) {
		return false
	}
	if f.criticality > 0 && sum.Criticality != f.criticality {
		return false
	}
	if f.effective > 0 && (sum.EffectiveCriticality == 0 || sum.EffectiveCriticality > f.effective) {
		return false
	}
	if f.lifecycle != "" && d.hw[id].lifecycle != f.lifecycle {
		return false
	}
	if f.warrantyBefore != "" && (d.hw[id].warrantyEnd == "" || d.hw[id].warrantyEnd > f.warrantyBefore) {
		return false
	}
	return true
}

// refMatches applies an owner or project filter: "" any, "none" unset,
// otherwise that ID.
func refMatches(want string, got *Ref) bool {
	switch want {
	case "":
		return true
	case "none":
		return got == nil
	}
	return got != nil && got.ID == want
}

// groupKey places an asset in a group (groupBy).
func (d *ctxData) groupKey(id, by string, sum Summary) (string, string) {
	n := d.s.nodes[id]
	switch by {
	case "kind":
		return n.kind, n.kind
	case "project":
		if sum.Project != nil {
			return sum.Project.ID, sum.Project.Name
		}
		return "", "No project"
	case "owner":
		if sum.Owner != nil {
			return sum.Owner.ID, sum.Owner.Name
		}
		return "", "No owner"
	case "stage":
		if sum.Stage != "" {
			return sum.Stage, sum.Stage
		}
		return "", "No stage"
	case "server":
		if sum.Location != "" {
			return sum.Location, sum.Location
		}
		return "", "No server"
	case "workspace":
		if n.workspace != "" {
			return n.workspace, d.workspaceName(n.workspace)
		}
		return "", "No workspace"
	case "site":
		if s := d.hw[id].site; s != "" {
			return s, s
		}
		return "", "No site"
	}
	if strings.HasPrefix(by, "tag:") {
		prefix := strings.TrimPrefix(by, "tag:") + ":"
		for _, t := range sum.Tags {
			if v, ok := strings.CutPrefix(t, prefix); ok {
				return v, v
			}
		}
		return "", "Untagged"
	}
	return n.kind, n.kind
}

func (d *ctxData) workspaceName(id string) string {
	if n, ok := d.workspaces[id]; ok {
		return n
	}
	return id
}

// Seen are those of the assets that the request's person may see, by name.
// An asset merged into another keeps the ID it was asked for by.
func (m *Module) Seen(r *http.Request, ids []string) ([]Summary, error) {
	d, err := m.prepare(r)
	if err != nil {
		return nil, err
	}
	out, had := []Summary{}, map[string]bool{}
	for _, id := range ids {
		at := d.s.canon(id)
		if had[at] || !d.vis.has(at) {
			continue
		}
		if _, ok := d.s.nodes[at]; ok {
			had[at] = true
			sum := d.summary(at)
			sum.ID = id
			out = append(out, sum)
		}
	}
	slices.SortFunc(out, func(a, b Summary) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 50, 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			platform.Error(w, 400, "limit must be from 1 to 500")
			return
		}
		limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			platform.Error(w, 400, "offset must be 0 or more")
			return
		}
		offset = n
	}
	sortBy := q.Get("sort")
	if sortBy == "" {
		sortBy = "name"
	}
	if !slices.Contains([]string{"name", "kind", "criticality", "health", "location"}, sortBy) {
		platform.Error(w, 400, "sort is name, kind, criticality, health or location")
		return
	}
	d, err := m.prepare(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	f := m.parseFilter(r)
	page := Page{Items: []Summary{}, Offset: offset, Limit: limit, Kinds: map[string]int{}, Groups: []GroupCount{}}
	var all []Summary
	groups := map[string]*GroupCount{}
	by := q.Get("groupBy")
	for id := range d.s.nodes {
		if d.s.canon(id) != id || !d.vis.has(id) {
			continue
		}
		sum := d.summary(id)
		kindless := f
		kindless.kinds = nil
		if !d.match(id, kindless, sum) {
			continue
		}
		page.Kinds[sum.Kind]++
		if !d.match(id, f, sum) {
			continue
		}
		all = append(all, sum)
		if by != "" {
			k, label := d.groupKey(id, by, sum)
			g := groups[k]
			if g == nil {
				g = &GroupCount{Key: k, Label: label, Health: map[string]int{}}
				groups[k] = g
			}
			g.Count++
			g.Health[sum.Health]++
		}
	}
	// Removed assets are not in the graph; they are read for their own
	// state filter, so their history stays reachable.
	if f.state == "removed" || f.state == "any" {
		v := m.viewerFor(r)
		rows, err := m.DB.Query(r.Context(), `SELECT id::text,key,kind,name,source,perm_kind,perm_id,COALESCE(workspace_id::text,''),scope FROM inventory_assets WHERE state='removed' ORDER BY lower(name) LIMIT 5000`)
		if err == nil {
			for rows.Next() {
				var x row
				var name, source, scope string
				if rows.Scan(&x.id, &x.key, &x.kind, &name, &source, &x.permKind, &x.permID, &x.workspace, &scope) != nil {
					continue
				}
				if x.permKind == "workspace" {
					x.permID = x.workspace
				}
				if !v.can(x) || (len(f.kinds) > 0 && !slices.Contains(f.kinds, x.kind)) || (f.q != "" && !strings.Contains(strings.ToLower(name), strings.ToLower(f.q))) {
					continue
				}
				all = append(all, Summary{ID: x.id, Key: x.key, Kind: x.kind, Name: name, Source: source, State: "removed", Health: "unknown", Location: d.places[scope], Tags: []string{}, Facets: 1})
			}
			rows.Close()
		}
	}
	desc := q.Get("order") == "desc"
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		less := strings.ToLower(a.Name) < strings.ToLower(b.Name)
		switch sortBy {
		case "kind":
			if a.Kind != b.Kind {
				less = a.Kind < b.Kind
			}
		case "criticality":
			ca, cb := orNine(a.EffectiveCriticality), orNine(b.EffectiveCriticality)
			if ca != cb {
				less = ca < cb
			}
		case "health":
			if rank[a.Health] != rank[b.Health] {
				less = rank[a.Health] > rank[b.Health]
			}
		case "location":
			if a.Location != b.Location {
				less = strings.ToLower(a.Location) < strings.ToLower(b.Location)
			}
		}
		if desc {
			return !less
		}
		return less
	})
	page.Total = len(all)
	if offset < len(all) {
		page.Items = all[offset:min(len(all), offset+limit)]
	}
	for _, g := range groups {
		page.Groups = append(page.Groups, *g)
	}
	sort.Slice(page.Groups, func(i, j int) bool { return page.Groups[i].Label < page.Groups[j].Label })
	page.Attention = m.attention(r.Context(), d)
	platform.JSON(w, 200, page)
}

func orNine(c int) int {
	if c == 0 {
		return 9
	}
	return c
}

// attention counts the attention strip among what the person may read.
func (m *Module) attention(ctx context.Context, d *ctxData) Attention {
	var a Attention
	settings := m.settings(ctx)
	soon := time.Now().AddDate(0, 0, 90).Format("2006-01-02")
	for id, n := range d.s.nodes {
		if d.s.canon(id) != id || !d.vis.has(id) || n.state == "removed" {
			continue
		}
		h := d.health[id]
		c := d.s.effCrit[id]
		if c > 0 && d.s.effOwner[id] == "" && (settings.RequireOwnerFor == 0 && c == 1 || settings.RequireOwnerFor > 0 && c <= settings.RequireOwnerFor) {
			a.NoOwner++
		}
		if h.Unprotected {
			a.Unprotected++
		}
		if h.Unwatched {
			a.Unwatched++
		}
		if w := d.hw[id].warrantyEnd; w != "" && w <= soon {
			a.WarrantyEnding++
		}
	}
	vis := d.vis
	count := func(query string) int {
		rows, err := m.DB.Query(ctx, query)
		if err != nil {
			return 0
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var x, y string
			if rows.Scan(&x, &y) == nil && vis.has(d.s.canon(x)) && vis.has(d.s.canon(y)) {
				n++
			}
		}
		return n
	}
	a.SuggestedEdges = count(`SELECT from_id::text,to_id::text FROM inventory_edges WHERE state='suggested'`)
	a.StaleManualEdge = count(`SELECT from_id::text,to_id::text FROM inventory_edges WHERE state='stale'`)
	a.Matches = count(`SELECT a::text,b::text FROM inventory_matches WHERE state='suggested' AND NOT conflict`)
	a.Conflicts = count(`SELECT a::text,b::text FROM inventory_matches WHERE state='suggested' AND conflict`)
	return a
}

// Facet is one source's view of a merged asset.
type Facet struct {
	ID     string         `json:"id"`
	Key    string         `json:"key"`
	Kind   string         `json:"kind"`
	Name   string         `json:"name"`
	Source string         `json:"source"`
	Facts  map[string]any `json:"facts"`
}

// Detail is one asset with everything the asset page shows.
type Detail struct {
	Summary
	Facts       map[string]any   `json:"facts"`
	Facets      []Facet          `json:"facets"`
	Identifiers []Identifier     `json:"identifiers"`
	Attributes  Attributes       `json:"attributes"`
	Description string           `json:"description"`
	Links       []resources.Link `json:"links"`
	HealthInfo  Health           `json:"healthDetail"`
	// CriticalityFrom is the asset whose criticality sets the effective
	// one.
	CriticalityFrom *Ref           `json:"criticalityFrom"`
	Workspace       *Ref           `json:"workspace"`
	FirstSeen       time.Time      `json:"firstSeen"`
	LastSeen        time.Time      `json:"lastSeen"`
	CanEdit         bool           `json:"canEdit"`
	Findings        *FindingCounts `json:"findings"`
	Incidents       []IncidentRef  `json:"incidents"`
}

// assetFor resolves a path {id} (an ID or a key) to a readable primary
// asset, or answers 404.
func (m *Module) assetFor(w http.ResponseWriter, r *http.Request) (*ctxData, string, bool) {
	d, err := m.prepare(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return nil, "", false
	}
	ref := r.PathValue("id")
	id := ref
	if d.s.nodes[id] == nil {
		id = d.s.byKey[ref]
		if id == "" {
			id = d.s.byKey[aliasKey(ref)]
		}
	}
	if id == "" {
		// A removed asset is still found by ID for its history.
		var found string
		if m.DB.QueryRow(r.Context(), `SELECT id::text FROM inventory_assets WHERE (id::text=$1 OR key=$1) AND state='removed'`, ref).Scan(&found) == nil && d.vis.all {
			id = found
		}
	}
	if id == "" || (d.s.nodes[id] == nil && !d.vis.all) {
		platform.Error(w, 404, "Asset not found")
		return nil, "", false
	}
	if d.s.nodes[id] != nil {
		id = d.s.canon(id)
		if !d.vis.has(id) {
			platform.Error(w, 404, "Asset not found")
			return nil, "", false
		}
	}
	return d, id, true
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	d, id, ok := m.assetFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if d.s.nodes[id] == nil {
		platform.Error(w, 404, "Asset not found")
		return
	}
	v := m.viewerFor(r)
	n := d.s.nodes[id]
	out := Detail{Summary: d.summary(id), Facts: n.facts, Facets: []Facet{}, Identifiers: []Identifier{}, HealthInfo: d.health[id], Incidents: []IncidentRef{}}
	if out.Facts == nil {
		out.Facts = map[string]any{}
	}
	if out.HealthInfo.Reasons == nil {
		out.HealthInfo = Health{ID: id, State: "unknown", Reasons: []HealthReason{}}
	}
	// Facets: this asset and those merged into it, each shown only to who
	// may read it.
	facetIDs := []string{id}
	for fid, fn := range d.s.nodes {
		if fn.primary == id && fid != id {
			facetIDs = append(facetIDs, fid)
		}
	}
	sort.Strings(facetIDs[1:])
	readable := func(fid string) bool {
		fn := d.s.nodes[fid]
		return v.admin() || v.can(row{id: fid, key: fn.key, kind: fn.kind, permKind: fn.permKind, permID: fn.permID, workspace: fn.workspace, namespace: fn.namespace}) || fn.permKind == "derived"
	}
	for _, fid := range facetIDs {
		fn := d.s.nodes[fid]
		if fid != id && !readable(fid) {
			continue
		}
		facts := fn.facts
		if facts == nil {
			facts = map[string]any{}
		}
		out.Facets = append(out.Facets, Facet{ID: fid, Key: fn.key, Kind: fn.kind, Name: fn.name, Source: fn.source, Facts: facts})
	}
	visibleFacets := []string{}
	for _, f := range out.Facets {
		visibleFacets = append(visibleFacets, f.ID)
	}
	if rows, err := m.DB.Query(ctx, `SELECT scheme,value,strength,trusted FROM inventory_identifiers WHERE asset_id=ANY($1) ORDER BY strength DESC,scheme,value`, visibleFacets); err == nil {
		for rows.Next() {
			var i Identifier
			if rows.Scan(&i.Scheme, &i.Value, &i.Strength, &i.Trusted) == nil {
				out.Identifiers = append(out.Identifiers, i)
			}
		}
		rows.Close()
	}
	_ = m.DB.QueryRow(ctx, `SELECT first_seen,last_seen FROM inventory_assets WHERE id=$1`, id).Scan(&out.FirstSeen, &out.LastSeen)
	out.Attributes = m.readAttributes(ctx, id, n)
	k, ref := metaRef(n.kind, n.key)
	md := d.meta[[2]string{k, ref}]
	out.Description, out.Links = md.description, md.links
	if out.Links == nil {
		out.Links = []resources.Link{}
	}
	if from := d.s.effCritFrom[id]; from != "" && from != id && d.vis.has(from) {
		out.CriticalityFrom = &Ref{ID: from, Name: d.s.nodes[from].name}
	}
	if n.workspace != "" {
		out.Workspace = &Ref{ID: n.workspace, Name: d.workspaceName(n.workspace)}
	}
	out.CanEdit = m.canWrite(ctx, v, row{id: id, key: n.key, kind: n.kind, permKind: n.permKind, permID: n.permID, workspace: n.workspace}, d.s.effOwner[id])
	if m.Findings != nil {
		if f, ok := m.Findings(ctx, []string{n.key})[n.key]; ok {
			out.Findings = &f
		}
	}
	if m.Incidents != nil {
		out.Incidents = append(out.Incidents, m.Incidents(ctx, []string{id})[id]...)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) lookup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d, err := m.prepare(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	id := ""
	if key := q.Get("key"); key != "" {
		if id = d.s.byKey[key]; id == "" {
			id = d.s.byKey[aliasKey(key)]
		}
		if id == "" {
			id, _ = m.Resolve(r.Context(), key)
		}
	} else if ident := q.Get("identifier"); ident != "" {
		scheme, value, ok := strings.Cut(ident, ":")
		if !ok {
			platform.Error(w, 400, "identifier is scheme:value")
			return
		}
		// cloud-instance:<provider>:<id> keeps its provider in the scheme.
		if scheme == "cloud-instance" || scheme == "provider-id" {
			p, rest, _ := strings.Cut(value, ":")
			scheme, value = scheme+":"+p, rest
		}
		rows, err := m.DB.Query(r.Context(), `SELECT asset_id::text FROM inventory_identifiers WHERE scheme=$1 AND value=$2`, scheme, normalize(scheme, value))
		if err == nil {
			for rows.Next() {
				var a string
				if rows.Scan(&a) == nil && d.s.nodes[a] != nil && d.vis.has(d.s.canon(a)) {
					id = a
					break
				}
			}
			rows.Close()
		}
	} else {
		platform.Error(w, 400, "Give key or identifier")
		return
	}
	if id == "" || d.s.nodes[id] == nil || !d.vis.has(d.s.canon(id)) {
		platform.Error(w, 404, "Asset not found")
		return
	}
	r.SetPathValue("id", d.s.canon(id))
	m.get(w, r)
}

// KindInfo describes an asset kind (GET /api/inventory/kinds).
type KindInfo struct {
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	Category string `json:"category"`
	Icon     string `json:"icon"`
	// Hidden kinds are left off the map unless shown (§4.1).
	Hidden   bool       `json:"hidden"`
	Hardware bool       `json:"hardware"`
	Manual   bool       `json:"manual"`
	Plugin   string     `json:"plugin,omitempty"`
	Facts    []FactInfo `json:"facts"`
}

// FactInfo is a declared fact of a kind.
type FactInfo struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Tracked bool   `json:"tracked"`
}

// Kinds is the catalog of kinds and edge types.
type Kinds struct {
	Kinds     []KindInfo `json:"kinds"`
	EdgeTypes []string   `json:"edgeTypes"`
}

// CoreKinds are Core's asset kinds (§4.1).
var CoreKinds = []KindInfo{
	{Kind: "server", Label: "Server", Category: "compute", Icon: "server", Hardware: true},
	{Kind: "cluster", Label: "Kubernetes cluster", Category: "compute", Icon: "cluster"},
	{Kind: "k8s-node", Label: "Kubernetes node", Category: "compute", Icon: "server"},
	{Kind: "swarm", Label: "Docker Swarm", Category: "compute", Icon: "cluster"},
	{Kind: "proxmox-cluster", Label: "Proxmox cluster", Category: "compute", Icon: "cluster"},
	{Kind: "proxmox-node", Label: "Proxmox node", Category: "compute", Icon: "server", Hardware: true},
	{Kind: "proxmox-guest", Label: "Proxmox guest", Category: "compute", Icon: "vm"},
	{Kind: "cloud-server", Label: "Cloud server", Category: "compute", Icon: "vm"},
	{Kind: "iac-environment", Label: "IaC environment", Category: "automation", Icon: "stack"},
	{Kind: "iac-resource", Label: "IaC resource", Category: "automation", Icon: "box"},
	{Kind: "fleet", Label: "Fleet", Category: "compute", Icon: "group"},
	{Kind: "stack", Label: "Compose stack", Category: "workload", Icon: "stack"},
	{Kind: "stack-service", Label: "Stack service", Category: "workload", Icon: "service"},
	{Kind: "container", Label: "Container", Category: "workload", Icon: "container"},
	{Kind: "swarm-stack", Label: "Swarm stack", Category: "workload", Icon: "stack"},
	{Kind: "swarm-service", Label: "Swarm service", Category: "workload", Icon: "service"},
	{Kind: "k8s-namespace", Label: "Kubernetes namespace", Category: "workload", Icon: "group"},
	{Kind: "k8s-object", Label: "Kubernetes object", Category: "workload", Icon: "service"},
	{Kind: "website", Label: "Website", Category: "web", Icon: "globe"},
	{Kind: "domain", Label: "Domain", Category: "web", Icon: "globe"},
	{Kind: "endpoint", Label: "Endpoint", Category: "web", Icon: "plug"},
	{Kind: "certificate", Label: "Certificate", Category: "web", Icon: "lock"},
	{Kind: "http-route", Label: "HTTP route", Category: "web", Icon: "route", Hidden: true},
	{Kind: "backup-policy", Label: "Backup policy", Category: "data", Icon: "backup"},
	{Kind: "backup-repository", Label: "Backup repository", Category: "data", Icon: "database"},
	{Kind: "database", Label: "Database", Category: "data", Icon: "database"},
	{Kind: "volume", Label: "Volume", Category: "data", Icon: "disk"},
	{Kind: "proxmox-storage", Label: "Proxmox storage", Category: "data", Icon: "disk"},
	{Kind: "object-storage", Label: "Object storage", Category: "data", Icon: "bucket"},
	{Kind: "registry", Label: "Registry", Category: "data", Icon: "box"},
	{Kind: "connection-resource", Label: "Connection resource", Category: "automation", Icon: "plug", Hidden: true},
	{Kind: "action", Label: "Action", Category: "automation", Icon: "bolt", Hidden: true},
	{Kind: "flow", Label: "Flow", Category: "automation", Icon: "flow", Hidden: true},
	{Kind: "procedure", Label: "Procedure", Category: "automation", Icon: "list", Hidden: true},
	{Kind: "schedule", Label: "Schedule", Category: "automation", Icon: "clock", Hidden: true},
	{Kind: "repository", Label: "Git repository", Category: "delivery", Icon: "git", Hidden: true},
	{Kind: "build", Label: "Build", Category: "delivery", Icon: "hammer", Hidden: true},
	{Kind: "checkout", Label: "Checkout", Category: "delivery", Icon: "git", Hidden: true},
	{Kind: "uptime-monitor", Label: "Uptime monitor", Category: "monitoring", Icon: "pulse"},
	{Kind: "status-page", Label: "Status page", Category: "monitoring", Icon: "page"},
	{Kind: "crowdsec-bouncer", Label: "CrowdSec bouncer", Category: "monitoring", Icon: "lock"},
	{Kind: "crowdsec-machine", Label: "CrowdSec machine", Category: "monitoring", Icon: "pulse"},
	{Kind: "service", Label: "Service", Category: "service", Icon: "service", Manual: true},
	{Kind: "hardware", Label: "Hardware", Category: "hardware", Icon: "chip", Manual: true, Hardware: true},
	{Kind: "external", Label: "External service", Category: "external", Icon: "cloud", Manual: true},
}

// PluginKinds lists installed plugins' asset kinds (set by server.go).
var PluginKinds func(ctx context.Context) []KindInfo

func (m *Module) kindList(ctx context.Context) []KindInfo {
	out := append([]KindInfo(nil), CoreKinds...)
	for i := range out {
		if out[i].Facts == nil {
			out[i].Facts = []FactInfo{}
		}
	}
	out = append(out, pluginKindList()...)
	if PluginKinds != nil {
		out = append(out, PluginKinds(ctx)...)
	}
	return out
}

func (m *Module) kinds(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, Kinds{Kinds: m.kindList(r.Context()), EdgeTypes: EdgeTypes})
}
