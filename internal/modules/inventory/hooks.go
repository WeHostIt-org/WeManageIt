package inventory

import (
	"context"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// The hooks other features call (§13). Each takes the caller's Reach, as
// their own pages do, so nothing reads more through a hook than through
// the API; a nil reach reads as the system.

// reachable reports whether a reach covers an asset: its permission kind
// when it has one, else the system's view only.
func reachable(n *node, reach platform.Reach) bool {
	if reach == nil || platform.Everything(reach) {
		return true
	}
	for _, k := range resourceKinds {
		if n.permKind == k {
			return reach(k, n.permID)
		}
	}
	return n.permKind == "derived" || n.permKind == "manual"
}

// Resolve finds an asset by key, with the aliases other designs use:
// environment:<id>, and Compliance's stack:<environment>/<project> (a
// saved stack, or else the project's containers' first one).
func (m *Module) Resolve(ctx context.Context, key string) (string, error) {
	s, err := m.graph(ctx)
	if err != nil {
		return "", err
	}
	if id := s.byKey[key]; id != "" {
		return s.canon(id), nil
	}
	if id := s.byKey[aliasKey(key)]; id != "" {
		return s.canon(id), nil
	}
	if rest, ok := strings.CutPrefix(key, "stack:"); ok {
		if env, project, ok := strings.Cut(rest, "/"); ok {
			var id string
			if m.DB.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, env, project).Scan(&id) == nil {
				if a := s.byKey["stack:"+id]; a != "" {
					return s.canon(a), nil
				}
			}
			for aid, n := range s.nodes {
				if n.kind == "container" && n.scope == env && n.facts["project"] == project {
					return s.canon(aid), nil
				}
			}
		}
	}
	return "", nil
}

// Relation is one relationship as policy inputs see it.
type Relation struct {
	Type      string `json:"type"`
	Direction string `json:"direction"`
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Depth     int    `json:"depth"`
}

// Relations lists an asset's relationships to a depth of at most 2, for
// Compliance's policy inputs.
func (m *Module) Relations(ctx context.Context, key string, depth int, reach platform.Reach) ([]Relation, error) {
	if depth < 1 || depth > 2 {
		depth = 1
	}
	id, err := m.Resolve(ctx, key)
	if err != nil || id == "" {
		return []Relation{}, err
	}
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	out := []Relation{}
	seen := map[string]bool{id: true}
	frontier := []string{id}
	for d := 1; d <= depth; d++ {
		var next []string
		for _, x := range frontier {
			for _, pair := range []struct {
				links []link
				dir   string
			}{{s.out[x], "out"}, {s.in[x], "in"}} {
				for _, l := range pair.links {
					n := s.nodes[l.other]
					if n == nil || seen[l.other] || !reachable(n, reach) {
						continue
					}
					seen[l.other] = true
					out = append(out, Relation{Type: l.typ, Direction: pair.dir, Key: n.key, Kind: n.kind, Name: n.name, Depth: d})
					next = append(next, l.other)
				}
			}
		}
		frontier = next
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Depth < out[j].Depth || out[i].Depth == out[j].Depth && out[i].Key < out[j].Key
	})
	return out, nil
}

// ProjectOf is an asset's effective project (decision 2): its own, or of
// what it is part of, or of everything on its host.
func (m *Module) ProjectOf(ctx context.Context, key string) (id, name string, err error) {
	aid, err := m.Resolve(ctx, key)
	if err != nil || aid == "" {
		return "", "", err
	}
	s, err := m.graph(ctx)
	if err != nil {
		return "", "", err
	}
	id = s.effProject[aid]
	if id != "" {
		_ = m.DB.QueryRow(ctx, `SELECT name FROM inventory_projects WHERE id::text=$1`, id).Scan(&name)
	}
	return id, name, nil
}

// OwnerOf is an asset's effective owner group.
func (m *Module) OwnerOf(ctx context.Context, key string) (string, error) {
	aid, err := m.Resolve(ctx, key)
	if err != nil || aid == "" {
		return "", err
	}
	s, err := m.graph(ctx)
	if err != nil {
		return "", err
	}
	return s.effOwner[aid], nil
}

// Service is a service asset as Incidents names it (Incidents §4.6:
// services(id, name, owner_team_id, tier)). It is a function, not a SQL
// view, because Core database snapshots cover tables only.
type Service struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	OwnerTeamID string `json:"ownerTeamId"`
	Tier        int    `json:"tier"`
}

// Services lists the service assets, or those with the given IDs.
func (m *Module) Services(ctx context.Context, ids []string) ([]Service, error) {
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.name,COALESCE(t.owner_group::text,''),COALESCE(t.criticality,0) FROM inventory_assets a
 LEFT JOIN inventory_attributes t ON t.asset_id=a.id WHERE a.kind='service' AND a.state<>'removed' AND (cardinality($1::text[])=0 OR a.id::text=ANY($1)) ORDER BY lower(a.name)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Service{}
	for rows.Next() {
		var s Service
		if err := rows.Scan(&s.ID, &s.Name, &s.OwnerTeamID, &s.Tier); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ServicesFor turns a resource into the service assets it belongs to,
// through part-of, runs-on and routes-to up to 4 hops (Incidents §4.6).
func (m *Module) ServicesFor(ctx context.Context, kind, id string) ([]string, error) {
	key := kind + ":" + id
	aid, err := m.Resolve(ctx, key)
	if err != nil || aid == "" {
		return []string{}, err
	}
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	seen := map[string]bool{aid: true}
	frontier := []string{aid}
	for d := 0; d < 4 && len(frontier) > 0; d++ {
		var next []string
		for _, x := range frontier {
			if s.nodes[x].kind == "service" {
				out = append(out, x)
				continue
			}
			// Up through what it is part of, and back from what depends on it.
			for _, l := range s.out[x] {
				if l.typ == PartOf && !seen[l.other] {
					seen[l.other] = true
					next = append(next, l.other)
				}
			}
			for _, l := range s.in[x] {
				if (l.typ == RunsOn || l.typ == RoutesTo || l.typ == PartOf && s.nodes[l.other].kind == "service") && !seen[l.other] {
					seen[l.other] = true
					next = append(next, l.other)
				}
			}
		}
		frontier = next
	}
	for _, x := range frontier {
		if s.nodes[x].kind == "service" {
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return compact(out), nil
}

func compact(s []string) []string {
	out := s[:0]
	for i, x := range s {
		if i == 0 || x != s[i-1] {
			out = append(out, x)
		}
	}
	return out
}

// ServiceImpact is the services upstream and downstream of others.
type ServiceImpact struct {
	Upstream   []string `json:"upstream"`
	Downstream []string `json:"downstream"`
	Depth      int      `json:"depth"`
}

// Impact lists the services the given services depend on (upstream) and
// those that depend on them (downstream), for the incident page's blast
// radius (Incidents §4.6).
func (m *Module) Impact(ctx context.Context, serviceIDs []string, reach platform.Reach) (ServiceImpact, error) {
	out := ServiceImpact{Upstream: []string{}, Downstream: []string{}, Depth: 4}
	s, err := m.graph(ctx)
	if err != nil {
		return out, err
	}
	start := map[string]bool{}
	for _, id := range serviceIDs {
		if s.nodes[id] != nil {
			start[s.canon(id)] = true
		}
	}
	walk := func(forward bool) []string {
		seen := map[string]bool{}
		for id := range start {
			seen[id] = true
		}
		var found []string
		frontier := make([]string, 0, len(start))
		for id := range start {
			frontier = append(frontier, id)
		}
		for d := 0; d < out.Depth && len(frontier) > 0; d++ {
			var next []string
			for _, x := range frontier {
				links := s.in[x]
				if forward {
					links = s.out[x]
				}
				for _, l := range links {
					if !dependency[l.typ] && l.typ != PartOf || seen[l.other] || !reachable(s.nodes[l.other], reach) {
						continue
					}
					seen[l.other] = true
					next = append(next, l.other)
					if s.nodes[l.other].kind == "service" {
						found = append(found, l.other)
					}
				}
			}
			frontier = next
		}
		sort.Strings(found)
		return found
	}
	out.Upstream, out.Downstream = walk(true), walk(false)
	if out.Upstream == nil {
		out.Upstream = []string{}
	}
	if out.Downstream == nil {
		out.Downstream = []string{}
	}
	return out, nil
}

// Changes is the change feed of services and their parts (Incidents
// §4.6): history entries of the services and what they are made of.
func (m *Module) Changes(ctx context.Context, serviceIDs []string, from, to time.Time, reach platform.Reach) ([]Change, error) {
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, sid := range serviceIDs {
		if s.nodes[sid] == nil {
			continue
		}
		set, _ := s.neighbourhood(sid, 2, "in", map[string]bool{PartOf: true}, &visibility{all: true}, 500)
		for x := range set {
			if reachable(s.nodes[x], reach) {
				ids = append(ids, s.facetIDs(x)...)
			}
		}
	}
	if len(ids) == 0 {
		return []Change{}, nil
	}
	return m.changes(ctx, ids, 1<<62, from, to, 500)
}

// Document is an asset as Search indexes it (§13).
type Document struct {
	ID          string            `json:"id"`
	Key         string            `json:"key"`
	Kind        string            `json:"kind"`
	Name        string            `json:"name"`
	State       string            `json:"state"`
	Identifiers []string          `json:"identifiers"`
	Facts       map[string]string `json:"facts"`
	PermKind    string            `json:"permKind"`
	PermID      string            `json:"permId"`
	WorkspaceID string            `json:"workspaceId"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

// searchable facts are indexed; the rest stay out of search.
var searchable = []string{"image", "hostname", "os", "project", "service", "namespace", "objectKind", "url", "address", "target", "type", "vendor", "model", "serial", "host"}

// Documents is Search's change feed: assets changed since a time, with
// the permission fields Search filters on.
func (m *Module) Documents(ctx context.Context, since time.Time, limit int) ([]Document, error) {
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.key,a.kind,a.name,a.state,a.facts,a.perm_kind,a.perm_id,COALESCE(a.workspace_id::text,''),
 GREATEST(a.updated_at,a.last_seen,COALESCE(a.removed_at,a.updated_at)),COALESCE((SELECT array_agg(i.scheme||':'||i.value) FROM inventory_identifiers i WHERE i.asset_id=a.id),'{}')
 FROM inventory_assets a WHERE GREATEST(a.updated_at,COALESCE(a.removed_at,a.updated_at)) > $1 ORDER BY 10 LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Document{}
	for rows.Next() {
		var d Document
		var facts []byte
		if err := rows.Scan(&d.ID, &d.Key, &d.Kind, &d.Name, &d.State, &facts, &d.PermKind, &d.PermID, &d.WorkspaceID, &d.UpdatedAt, &d.Identifiers); err != nil {
			return nil, err
		}
		var all map[string]any
		_ = jsonUnmarshal(facts, &all)
		d.Facts = map[string]string{}
		for _, k := range searchable {
			if v, ok := all[k].(string); ok && v != "" {
				d.Facts[k] = v
			}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// checkWarranties raises warranty alerts at the configured days before a
// warranty ends (§10.5); each threshold alerts once per warranty date.
func (m *Module) checkWarranties(ctx context.Context) {
	if m.Alert == nil {
		return
	}
	days := m.settings(ctx).WarrantyAlertDays
	if len(days) == 0 {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.key,a.name,t.warranty_end,t.warned FROM inventory_attributes t JOIN inventory_assets a ON a.id=t.asset_id
 WHERE t.warranty_end IS NOT NULL AND a.state<>'removed' AND t.warranty_end <= now()::date + $1::int`, days[len(days)-1])
	if err != nil {
		return
	}
	type due struct {
		id, key, name string
		end           time.Time
		threshold     int
	}
	var list []due
	for rows.Next() {
		var d due
		var warned int
		if rows.Scan(&d.id, &d.key, &d.name, &d.end, &warned) != nil {
			continue
		}
		left := int(time.Until(d.end).Hours() / 24)
		// The smallest threshold reached that has not been warned yet.
		for _, t := range days {
			if left <= t && (warned == 0 || t < warned) {
				d.threshold = t
				break
			}
		}
		if d.threshold > 0 {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		level := "warning"
		msg := d.name + "'s warranty ends on " + d.end.Format("2006-01-02")
		if time.Until(d.end) < 0 {
			msg = d.name + "'s warranty ended on " + d.end.Format("2006-01-02")
		}
		m.Alert(ctx, "inventory.warranty:"+d.id+":"+itoa(d.threshold), "inventory.warranty", level, "Warranty ending: "+d.name, msg, false)
		_, _ = m.DB.Exec(ctx, `UPDATE inventory_attributes SET warned=$2 WHERE asset_id::text=$1`, d.id, d.threshold)
	}
}
