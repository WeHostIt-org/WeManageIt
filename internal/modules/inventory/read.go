package inventory

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

func jsonUnmarshal(b []byte, v any) error {
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, v)
}

func rawJSON(b []byte) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("{}")
	}
	return json.RawMessage(b)
}

// Change is one history entry (§5.4).
type Change struct {
	ID        int64           `json:"id"`
	AssetID   string          `json:"assetId"`
	AssetName string          `json:"assetName"`
	At        time.Time       `json:"at"`
	ActorKind string          `json:"actorKind"`
	Actor     string          `json:"actor"`
	Change    string          `json:"change"`
	Diff      json.RawMessage `json:"diff"`
}

// Relationships are an asset's edges and the assets at their ends.
type Relationships struct {
	Asset string      `json:"asset"`
	Nodes []GraphNode `json:"nodes"`
	Edges []EdgeOut   `json:"edges"`
	// Truncated is true when the depth or node cap cut the answer.
	Truncated bool `json:"truncated"`
}

// GraphNode is an asset on the map.
type GraphNode struct {
	ID                   string `json:"id"`
	Key                  string `json:"key"`
	Kind                 string `json:"kind"`
	Name                 string `json:"name"`
	Health               string `json:"health"`
	AtRisk               bool   `json:"atRisk"`
	Unprotected          bool   `json:"unprotected"`
	Unwatched            bool   `json:"unwatched"`
	Criticality          int    `json:"criticality"`
	EffectiveCriticality int    `json:"effectiveCriticality"`
	Owner                *Ref   `json:"owner"`
	Project              *Ref   `json:"project"`
	Stage                string `json:"stage"`
	Location             string `json:"location"`
	Group                string `json:"group"`
	Facets               int    `json:"facets"`
	Incidents            int    `json:"incidents"`
	Findings             int    `json:"findings"`
	// Changed is when it last changed, within the last 24 hours.
	Changed *time.Time `json:"changed"`
	// LastSeen is when its source last read it, which its health is as of;
	// only an asset's relationships carry it.
	LastSeen *time.Time `json:"lastSeen,omitempty"`
}

// GraphGroup is a collapsed group on the overview map.
type GraphGroup struct {
	ID       string         `json:"id"`
	Label    string         `json:"label"`
	Count    int            `json:"count"`
	Health   map[string]int `json:"health"`
	Expanded bool           `json:"expanded"`
}

// GraphGroupEdge counts edges between two groups.
type GraphGroupEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"`
}

// Graph is the service map's data (GET /api/inventory/graph).
type Graph struct {
	Nodes      []GraphNode      `json:"nodes"`
	Edges      []EdgeOut        `json:"edges"`
	Groups     []GraphGroup     `json:"groups"`
	GroupEdges []GraphGroupEdge `json:"groupEdges"`
	Grouped    bool             `json:"grouped"`
	Truncated  bool             `json:"truncated"`
	Focus      string           `json:"focus"`
}

// overviewLimit is the visible size above which the map shows groups
// (§6.4).
const overviewLimit = 400

func (d *ctxData) graphNode(id string, by string, incidents map[string][]IncidentRef, findings map[string]FindingCounts, changed map[string]time.Time) GraphNode {
	sum := d.summary(id)
	h := d.health[id]
	g := GraphNode{ID: id, Key: sum.Key, Kind: sum.Kind, Name: sum.Name, Health: sum.Health, AtRisk: h.AtRisk, Unprotected: h.Unprotected, Unwatched: h.Unwatched,
		Criticality: sum.Criticality, EffectiveCriticality: sum.EffectiveCriticality, Owner: sum.Owner, Project: sum.Project, Stage: sum.Stage, Location: sum.Location, Facets: sum.Facets}
	if by != "" {
		g.Group, _ = d.groupKey(id, by, sum)
	}
	g.Incidents = len(incidents[id])
	if f, ok := findings[sum.Key]; ok {
		g.Findings = f.Critical + f.High + f.Medium + f.Low
	}
	if t, ok := changed[id]; ok {
		g.Changed = &t
	}
	return g
}

// edgesAmong lists the active (or requested state) edges between a set
// of primary assets, with their facets' edges folded in.
func (m *Module) edgesAmong(ctx context.Context, s *snapshot, set map[string]bool, states []string) ([]EdgeOut, error) {
	ids := make([]string, 0, len(set)*2)
	for id := range s.nodes {
		if set[s.canon(id)] {
			ids = append(ids, id)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,from_id::text,to_id::text,type,via,label,origin,source,state,evidence,confidence,reason,created_by,first_seen,last_seen
 FROM inventory_edges WHERE from_id=ANY($1) AND to_id=ANY($1) AND state=ANY($2)`, ids, states)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EdgeOut{}
	seen := map[string]bool{}
	for rows.Next() {
		var e EdgeOut
		var ev []byte
		if err := rows.Scan(&e.ID, &e.From, &e.To, &e.Type, &e.Via, &e.Label, &e.Origin, &e.Source, &e.State, &ev, &e.Confidence, &e.Reason, &e.CreatedBy, &e.FirstSeen, &e.LastSeen); err != nil {
			return nil, err
		}
		e.From, e.To = s.canon(e.From), s.canon(e.To)
		if e.From == e.To {
			continue
		}
		k := e.From + "|" + e.To + "|" + e.Type + "|" + e.Via
		if seen[k] && e.State == "active" {
			continue
		}
		seen[k] = true
		_ = jsonUnmarshal(ev, &e.Evidence)
		if e.Evidence == nil {
			e.Evidence = map[string]any{}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func typesOf(r *http.Request) map[string]bool {
	out := map[string]bool{}
	for _, t := range r.URL.Query()["types"] {
		for _, x := range strings.Split(t, ",") {
			if slices.Contains(EdgeTypes, x) {
				out[x] = true
			}
		}
	}
	return out
}

func (m *Module) relationships(w http.ResponseWriter, r *http.Request) {
	d, id, ok := m.assetFor(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	depth := 1
	if v := q.Get("depth"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 4 {
			platform.Error(w, 400, "depth is 1 to 4")
			return
		}
		depth = n
	}
	direction := q.Get("direction")
	if direction == "" {
		direction = "both"
	}
	if direction != "in" && direction != "out" && direction != "both" {
		platform.Error(w, 400, "direction is in, out or both")
		return
	}
	state := q.Get("state")
	if state == "" {
		state = "active"
	}
	ctx := r.Context()
	set, truncated := d.s.neighbourhood(id, depth, direction, typesOf(r), d.vis, 2000)
	states := []string{"active"}
	if state != "active" {
		states = []string{state}
		// Suggested and stale edges reach assets the active graph does not.
		rows, err := m.DB.Query(ctx, `SELECT from_id::text,to_id::text FROM inventory_edges WHERE state=$1 AND (from_id=$2 OR to_id=$2)`, state, id)
		if err == nil {
			for rows.Next() {
				var a, b string
				if rows.Scan(&a, &b) == nil {
					for _, x := range []string{a, b} {
						if d.s.nodes[x] != nil && d.vis.has(d.s.canon(x)) {
							set[d.s.canon(x)] = true
						}
					}
				}
			}
			rows.Close()
		}
	}
	edges, err := m.edgesAmong(ctx, d.s, set, states)
	if err != nil {
		platform.Error(w, 500, "Could not read relationships")
		return
	}
	if depth == 1 {
		edges = slices.DeleteFunc(edges, func(e EdgeOut) bool { return e.From != id && e.To != id })
	}
	types := typesOf(r)
	if len(types) > 0 {
		edges = slices.DeleteFunc(edges, func(e EdgeOut) bool { return !types[e.Type] })
	}
	out := Relationships{Asset: id, Nodes: []GraphNode{}, Edges: edges, Truncated: truncated}
	keep := map[string]bool{id: true}
	for _, e := range edges {
		keep[e.From], keep[e.To] = true, true
	}
	for x := range keep {
		if d.s.nodes[x] != nil {
			out.Nodes = append(out.Nodes, d.graphNode(x, "", nil, nil, nil))
		}
	}
	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].Name < out.Nodes[j].Name })
	m.seen(ctx, d.s, out.Nodes)
	platform.JSON(w, 200, out)
}

// seen fills in when each node was last read. It is asked for apart from
// the snapshot, which stays as it is while assets are only seen again.
func (m *Module) seen(ctx context.Context, s *snapshot, nodes []GraphNode) {
	at := map[string]*GraphNode{}
	for i := range nodes {
		at[nodes[i].ID] = &nodes[i]
	}
	ids := []string{}
	for id := range s.nodes {
		if at[s.canon(id)] != nil {
			ids = append(ids, id)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,last_seen FROM inventory_assets WHERE id::text=ANY($1)`, ids)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var t time.Time
		if rows.Scan(&id, &t) != nil {
			continue
		}
		// An asset several sources describe was read when the last did.
		if n := at[s.canon(id)]; n != nil && (n.LastSeen == nil || t.After(*n.LastSeen)) {
			n.LastSeen = &t
		}
	}
}

func (m *Module) graphRoute(w http.ResponseWriter, r *http.Request) {
	d, err := m.prepare(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	f := m.parseFilter(r)
	if q.Get("automation") != "show" {
		f.hideAutomation = true
	}
	by := q.Get("groupBy")
	out := Graph{Nodes: []GraphNode{}, Edges: []EdgeOut{}, Groups: []GraphGroup{}, GroupEdges: []GraphGroupEdge{}}
	set := map[string]bool{}
	if focus := q.Get("focus"); focus != "" {
		id := focus
		if d.s.nodes[id] == nil {
			id = d.s.byKey[focus]
		}
		if id == "" || d.s.nodes[id] == nil || !d.vis.has(d.s.canon(id)) {
			platform.Error(w, 404, "Asset not found")
			return
		}
		id = d.s.canon(id)
		depth := 2
		if v := q.Get("depth"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 4 {
				platform.Error(w, 400, "depth is 1 to 4")
				return
			}
			depth = n
		}
		direction := q.Get("direction")
		if direction == "" {
			direction = "both"
		}
		types := typesOf(r)
		got, truncated := d.s.neighbourhood(id, depth, direction, types, d.vis, 1500)
		out.Focus, out.Truncated = id, truncated
		for x := range got {
			if x == id || d.match(x, f, d.summary(x)) {
				set[x] = true
			}
		}
	} else {
		for id := range d.s.nodes {
			if d.s.canon(id) != id || !d.vis.has(id) {
				continue
			}
			if d.match(id, f, d.summary(id)) {
				set[id] = true
			}
		}
	}
	// Collapse into groups when the map would be too large to read.
	expanded := map[string]bool{}
	for _, e := range q["expand"] {
		for _, x := range strings.Split(e, ",") {
			expanded[x] = true
		}
	}
	if out.Focus == "" && (len(set) > overviewLimit || q.Get("grouped") == "1") {
		if by == "" {
			by = "kind"
		}
		out.Grouped = true
		groups := map[string]*GraphGroup{}
		member := map[string]string{}
		for id := range set {
			sum := d.summary(id)
			k, label := d.groupKey(id, by, sum)
			g := groups[k]
			if g == nil {
				g = &GraphGroup{ID: k, Label: label, Health: map[string]int{}, Expanded: expanded[k]}
				groups[k] = g
			}
			g.Count++
			g.Health[sum.Health]++
			member[id] = k
		}
		counts := map[[2]string]int{}
		for id := range set {
			for _, l := range d.s.out[id] {
				if !set[l.other] {
					continue
				}
				a, b := member[id], member[l.other]
				if a != b && (!expanded[a] || !expanded[b]) {
					counts[[2]string{a, b}]++
				}
			}
		}
		for _, g := range groups {
			out.Groups = append(out.Groups, *g)
		}
		sort.Slice(out.Groups, func(i, j int) bool { return out.Groups[i].Label < out.Groups[j].Label })
		for k, n := range counts {
			out.GroupEdges = append(out.GroupEdges, GraphGroupEdge{From: k[0], To: k[1], Count: n})
		}
		sort.Slice(out.GroupEdges, func(i, j int) bool {
			return out.GroupEdges[i].From+out.GroupEdges[i].To < out.GroupEdges[j].From+out.GroupEdges[j].To
		})
		// Only expanded groups keep their members.
		for id := range set {
			if !expanded[member[id]] {
				delete(set, id)
			}
		}
	}
	if len(set) > 1500 {
		out.Truncated = true
		ids := make([]string, 0, len(set))
		for id := range set {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return orNine(d.s.effCrit[ids[i]]) < orNine(d.s.effCrit[ids[j]]) })
		for _, id := range ids[1500:] {
			delete(set, id)
		}
	}
	layers := map[string]bool{"health": true}
	for _, l := range strings.Split(q.Get("layers"), ",") {
		layers[l] = true
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	var incidents map[string][]IncidentRef
	if layers["incidents"] && m.Incidents != nil {
		incidents = m.Incidents(ctx, ids)
	}
	var findings map[string]FindingCounts
	if layers["findings"] && m.Findings != nil {
		keys := make([]string, 0, len(ids))
		for _, id := range ids {
			keys = append(keys, d.s.nodes[id].key)
		}
		findings = m.Findings(ctx, keys)
	}
	changed := map[string]time.Time{}
	if layers["changes"] && len(ids) > 0 {
		all := []string{}
		for id, n := range d.s.nodes {
			if set[d.s.canon(id)] {
				all = append(all, n.id)
			}
		}
		rows, err := m.DB.Query(ctx, `SELECT asset_id::text,max(at) FROM inventory_changes WHERE asset_id=ANY($1) AND at > now() - interval '24 hours' GROUP BY asset_id`, all)
		if err == nil {
			for rows.Next() {
				var id string
				var at time.Time
				if rows.Scan(&id, &at) == nil {
					id = d.s.canon(id)
					if at.After(changed[id]) {
						changed[id] = at
					}
				}
			}
			rows.Close()
		}
	}
	for _, id := range ids {
		out.Nodes = append(out.Nodes, d.graphNode(id, by, incidents, findings, changed))
	}
	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].Name < out.Nodes[j].Name })
	states := []string{"active"}
	if q.Get("suggested") == "1" {
		states = append(states, "suggested")
	}
	edges, err := m.edgesAmong(ctx, d.s, set, states)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	if types := typesOf(r); len(types) > 0 {
		edges = slices.DeleteFunc(edges, func(e EdgeOut) bool { return !types[e.Type] })
	}
	out.Edges = edges
	platform.JSON(w, 200, out)
}

func (m *Module) healthRoute(w http.ResponseWriter, r *http.Request) {
	ids := []string{}
	for _, v := range r.URL.Query()["ids"] {
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				ids = append(ids, x)
			}
		}
	}
	if len(ids) == 0 || len(ids) > 500 {
		platform.Error(w, 400, "ids names 1 to 500 assets")
		return
	}
	d, err := m.prepare(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	out := []Health{}
	for _, id := range ids {
		c := d.s.canon(id)
		if d.s.nodes[c] == nil || !d.vis.has(c) {
			continue
		}
		h, ok := d.health[c]
		if !ok {
			h = Health{ID: c, State: "unknown", Reasons: []HealthReason{}}
		}
		h.ID = id
		out = append(out, h)
	}
	platform.JSON(w, 200, out)
}

// facetIDs lists an asset and the facets merged into it.
func (s *snapshot) facetIDs(id string) []string {
	out := []string{id}
	for fid, n := range s.nodes {
		if n.primary == id && fid != id {
			out = append(out, fid)
		}
	}
	return out
}

// readableChanges drops the relationship entries whose other asset the
// person may not read: an edge's history names it ("to"), so a visible
// asset's history would otherwise reveal a hidden neighbour. vis nil is
// everything.
func readableChanges(list []Change, s *snapshot, vis *visibility) []Change {
	if vis == nil || vis.all {
		return list
	}
	return slices.DeleteFunc(list, func(c Change) bool {
		if !strings.HasPrefix(c.Change, "edge-") {
			return false
		}
		var d struct {
			To string `json:"to"`
		}
		_ = json.Unmarshal(c.Diff, &d)
		return d.To != "" && !vis.has(d.To) && !vis.has(s.canon(d.To))
	})
}

func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	d, id, ok := m.assetFor(w, r)
	if !ok {
		return
	}
	ids := []string{id}
	if d.s.nodes[id] != nil {
		ids = d.s.facetIDs(id)
	}
	before := int64(1 << 62)
	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			platform.Error(w, 400, "before is a change ID")
			return
		}
		before = n
	}
	out, err := m.changes(r.Context(), ids, before, time.Time{}, time.Time{}, 200)
	if err != nil {
		platform.Error(w, 500, "Could not read history")
		return
	}
	platform.JSON(w, 200, readableChanges(out, d.s, d.vis))
}

func (m *Module) changes(ctx context.Context, ids []string, before int64, from, to time.Time, limit int) ([]Change, error) {
	if to.IsZero() {
		to = time.Now().Add(time.Hour)
	}
	rows, err := m.DB.Query(ctx, `SELECT c.id,c.asset_id::text,COALESCE(a.name,''),c.at,c.actor_kind,c.actor,c.change,c.diff FROM inventory_changes c LEFT JOIN inventory_assets a ON a.id=c.asset_id
 WHERE c.asset_id=ANY($1) AND c.id<$2 AND c.at>=$3 AND c.at<=$4 ORDER BY c.id DESC LIMIT $5`, ids, before, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var c Change
		var diff []byte
		if err := rows.Scan(&c.ID, &c.AssetID, &c.AssetName, &c.At, &c.ActorKind, &c.Actor, &c.Change, &diff); err != nil {
			return nil, err
		}
		c.Diff = rawJSON(diff)
		out = append(out, c)
	}
	return out, rows.Err()
}

// TimelineEntry is one event on an asset's timeline.
type TimelineEntry struct {
	At     time.Time       `json:"at"`
	Kind   string          `json:"kind"`
	Title  string          `json:"title"`
	Level  string          `json:"level"`
	Detail json.RawMessage `json:"detail"`
}

// timeline merges the asset's history with the alerts and incidents
// other modules keep for it (§5.4). Nothing is copied.
func (m *Module) timeline(w http.ResponseWriter, r *http.Request) {
	d, id, ok := m.assetFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	from, to := time.Now().AddDate(0, 0, -30), time.Now().Add(time.Hour)
	if v := q.Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			platform.Error(w, 400, "from is an RFC 3339 time")
			return
		}
		from = t
	}
	if v := q.Get("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			platform.Error(w, 400, "to is an RFC 3339 time")
			return
		}
		to = t
	}
	ids := []string{id}
	if d.s.nodes[id] != nil {
		ids = d.s.facetIDs(id)
	}
	out := []TimelineEntry{}
	changes, err := m.changes(ctx, ids, 1<<62, from, to, 500)
	if err != nil {
		platform.Error(w, 500, "Could not read the timeline")
		return
	}
	for _, c := range readableChanges(changes, d.s, d.vis) {
		out = append(out, TimelineEntry{At: c.At, Kind: "change", Title: c.Change, Level: "info", Detail: jsonOf(c)})
	}
	// Alerts raised for the asset.
	var keys []string
	for _, fid := range ids {
		if n := d.s.nodes[fid]; n != nil {
			keys = append(keys, n.key)
		}
	}
	for _, k := range keys {
		kind, ref, _ := strings.Cut(k, ":")
		envOnly := ""
		if kind == "server" {
			envOnly = ref
		}
		rows, err := m.DB.Query(ctx, `SELECT started_at,resolved_at,level,title FROM alerts WHERE ((resource_kind=$1 AND resource_id=$2) OR (environment_id::text=$3 AND COALESCE(resource_kind,'') IN ('','server','environment')))
 AND started_at>=$4 AND started_at<=$5 ORDER BY started_at DESC LIMIT 200`, kind, ref, envOnly, from, to)
		if err != nil {
			continue
		}
		for rows.Next() {
			var at time.Time
			var resolved *time.Time
			var level, title string
			if rows.Scan(&at, &resolved, &level, &title) == nil {
				out = append(out, TimelineEntry{At: at, Kind: "alert", Title: title, Level: level, Detail: jsonOf(map[string]any{"resolvedAt": resolved})})
			}
		}
		rows.Close()
	}
	if m.Incidents != nil {
		for _, ref := range m.Incidents(ctx, []string{id})[id] {
			out = append(out, TimelineEntry{At: time.Now(), Kind: "incident", Title: ref.Number + " " + ref.Title, Level: ref.Severity, Detail: jsonOf(ref)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	platform.JSON(w, 200, out)
}

// exportColumns are the CSV columns (§8.2).
var exportColumns = []string{"id", "key", "kind", "name", "source", "state", "health", "location", "owner", "project", "criticality", "effectiveCriticality", "stage", "tags",
	"manufacturer", "model", "serial", "assetTag", "lifecycle", "warrantyEnd", "endOfLife", "site", "rack"}

const exportLimit = 100000

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	format, what := q.Get("format"), q.Get("what")
	if format == "" {
		format = "csv"
	}
	if what == "" {
		what = "assets"
	}
	if format != "csv" && format != "json" {
		platform.Error(w, 400, "format is csv or json")
		return
	}
	if what != "assets" && what != "graph" {
		platform.Error(w, 400, "what is assets or graph")
		return
	}
	if what == "graph" && format != "json" {
		platform.Error(w, 400, "The graph exports as JSON")
		return
	}
	d, err := m.prepare(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	ctx := r.Context()
	f := m.parseFilter(r)
	var ids []string
	for id := range d.s.nodes {
		if d.s.canon(id) == id && d.vis.has(id) && d.match(id, f, d.summary(id)) {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return d.s.nodes[ids[i]].name < d.s.nodes[ids[j]].name })
	if len(ids) > exportLimit {
		ids = ids[:exportLimit]
	}
	m.audit(r, "inventory.export", "inventory", map[string]any{"format": format, "what": what, "rows": len(ids), "filters": r.URL.RawQuery})
	stamp := time.Now().UTC().Format("20060102-150405")
	if what == "graph" {
		set := map[string]bool{}
		for _, id := range ids {
			set[id] = true
		}
		edges, err := m.edgesAmong(ctx, d.s, set, []string{"active"})
		if err != nil {
			platform.Error(w, 500, "Could not export")
			return
		}
		nodes := make([]GraphNode, 0, len(ids))
		for _, id := range ids {
			nodes = append(nodes, d.graphNode(id, "", nil, nil, nil))
		}
		w.Header().Set("Content-Disposition", `attachment; filename="inventory-graph-`+stamp+`.json"`)
		platform.JSON(w, 200, map[string]any{"nodes": nodes, "edges": edges})
		return
	}
	type exported struct {
		Summary
		Facts      map[string]any `json:"facts"`
		Attributes Attributes     `json:"attributes"`
	}
	if format == "json" {
		out := make([]exported, 0, len(ids))
		for _, id := range ids {
			n := d.s.nodes[id]
			facts := n.facts
			if facts == nil {
				facts = map[string]any{}
			}
			out = append(out, exported{Summary: d.summary(id), Facts: facts, Attributes: m.readAttributes(ctx, id, n)})
		}
		w.Header().Set("Content-Disposition", `attachment; filename="inventory-`+stamp+`.json"`)
		platform.JSON(w, 200, out)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="inventory-`+stamp+`.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write(exportColumns)
	for _, id := range ids {
		s := d.summary(id)
		a := m.readAttributes(ctx, id, d.s.nodes[id])
		owner, project := "", ""
		if s.Owner != nil {
			owner = s.Owner.Name
		}
		if s.Project != nil {
			project = s.Project.Name
		}
		_ = cw.Write(csvSafe([]string{s.ID, s.Key, s.Kind, s.Name, s.Source, s.State, s.Health, s.Location, owner, project, intText(s.Criticality), intText(s.EffectiveCriticality),
			s.Stage, strings.Join(s.Tags, ";"), a.Manufacturer, a.Model, a.Serial, a.AssetTag, a.Lifecycle, a.WarrantyEnd, a.EndOfLife, a.Site, a.Rack}))
	}
	cw.Flush()
}

func intText(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// csvSafe keeps spreadsheet programs from running a cell as a formula.
func csvSafe(cells []string) []string {
	for i, c := range cells {
		if c != "" && strings.ContainsRune("=+-@\t\r", rune(c[0])) {
			cells[i] = "'" + c
		}
	}
	return cells
}

// SourceStatus is one collector's last run.
type SourceStatus struct {
	Source       string     `json:"source"`
	LastStarted  *time.Time `json:"lastStarted"`
	LastFinished *time.Time `json:"lastFinished"`
	DurationMS   int        `json:"durationMs"`
	Assets       int        `json:"assets"`
	Edges        int        `json:"edges"`
	Error        string     `json:"error"`
	Unreachable  []string   `json:"unreachable"`
}

func (m *Module) sourceStatus(ctx context.Context, name string) ([]SourceStatus, error) {
	rows, err := m.DB.Query(ctx, `SELECT source,last_started,last_finished,duration_ms,assets,edges,error,unreachable FROM inventory_sources WHERE ($1='' OR source=$1) ORDER BY source`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceStatus{}
	for rows.Next() {
		var s SourceStatus
		var un []byte
		if err := rows.Scan(&s.Source, &s.LastStarted, &s.LastFinished, &s.DurationMS, &s.Assets, &s.Edges, &s.Error, &un); err != nil {
			return nil, err
		}
		_ = jsonUnmarshal(un, &s.Unreachable)
		if s.Unreachable == nil {
			s.Unreachable = []string{}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) sourcesRoute(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.sourceStatus(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not read the sources")
		return
	}
	// Registered sources that never ran are listed too.
	for _, s := range m.sourceList() {
		found := false
		for _, o := range out {
			found = found || o.Source == s.Name
		}
		if !found {
			out = append(out, SourceStatus{Source: s.Name, Unreachable: []string{}})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source < out[j].Source })
	platform.JSON(w, 200, out)
}

func (m *Module) collectNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	name := r.PathValue("source")
	for _, s := range m.sourceList() {
		if s.Name != name {
			continue
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		err := m.Collect(ctx, s)
		_ = m.Correlate(ctx)
		m.audit(r, "inventory.collect", name, nil)
		st, _ := m.sourceStatus(ctx, name)
		if err != nil {
			platform.Error(w, 502, "Collection failed: "+trim(err.Error(), 300))
			return
		}
		if len(st) == 1 {
			platform.JSON(w, 200, st[0])
			return
		}
		platform.JSON(w, 200, SourceStatus{Source: name, Unreachable: []string{}})
		return
	}
	platform.Error(w, 404, "Source not found")
}
