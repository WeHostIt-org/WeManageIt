package inventory

import (
	"context"
	"encoding/json"
	"sort"
	"sync"

	"wemanageit/internal/platform"
)

func newID() string { return platform.ID() }

// node is one asset in the in-memory graph.
type node struct {
	id, key, kind, name, source, state string
	permKind, permID, workspace        string
	namespace, scope                   string
	facts                              map[string]any
	// primary is the asset this one is merged into, or itself.
	primary string
}

// link is one active edge seen from one end.
type link struct {
	edge, other, typ, via, origin, label string
}

// attrs are the attributes the graph needs.
type attrs struct {
	owner, ownerUser, project, stage string
	criticality                      int
}

// snapshot is the graph built from the database, kept until the
// inventory changes (§6.4).
type snapshot struct {
	version int64
	nodes   map[string]*node
	byKey   map[string]string
	out     map[string][]link
	in      map[string][]link
	attrs   map[string]attrs
	// Effective values, with the asset they come from.
	effCrit        map[string]int
	effCritFrom    map[string]string
	effOwner       map[string]string
	effProject     map[string]string
	projectsByName map[string]string
}

type graphCache struct {
	mu   sync.Mutex
	snap *snapshot
}

var graphs sync.Map // *Module → *graphCache

func (m *Module) cache() *graphCache {
	c, _ := graphs.LoadOrStore(m, &graphCache{})
	return c.(*graphCache)
}

// graph returns the current snapshot, rebuilding it when the inventory
// changed.
func (m *Module) graph(ctx context.Context) (*snapshot, error) {
	c := m.cache()
	c.mu.Lock()
	defer c.mu.Unlock()
	v := m.Version()
	if c.snap != nil && c.snap.version == v {
		return c.snap, nil
	}
	s, err := m.load(ctx)
	if err != nil {
		return nil, err
	}
	s.version = v
	c.snap = s
	return s, nil
}

// canon is the primary asset an ID stands for.
func (s *snapshot) canon(id string) string {
	if n := s.nodes[id]; n != nil && n.primary != "" {
		return n.primary
	}
	return id
}

func (m *Module) load(ctx context.Context) (*snapshot, error) {
	s := &snapshot{nodes: map[string]*node{}, byKey: map[string]string{}, out: map[string][]link{}, in: map[string][]link{}, attrs: map[string]attrs{},
		effCrit: map[string]int{}, effCritFrom: map[string]string{}, effOwner: map[string]string{}, effProject: map[string]string{}, projectsByName: map[string]string{}}
	rows, err := m.DB.Query(ctx, `SELECT id::text,key,kind,name,source,state,perm_kind,perm_id,COALESCE(workspace_id::text,''),scope,COALESCE(merged_into::text,''),facts FROM inventory_assets WHERE state<>'removed'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		n := &node{}
		var facts []byte
		if err := rows.Scan(&n.id, &n.key, &n.kind, &n.name, &n.source, &n.state, &n.permKind, &n.permID, &n.workspace, &n.scope, &n.primary, &facts); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(facts, &n.facts)
		if ns, ok := n.facts["namespace"].(string); ok {
			n.namespace = ns
		}
		if n.permKind == "workspace" && n.workspace != "" {
			n.permID = n.workspace
		}
		s.nodes[n.id] = n
		s.byKey[n.key] = n.id
	}
	rows.Close()
	// A chain of merges resolves to its last primary.
	for _, n := range s.nodes {
		seen := 0
		for n.primary != "" && s.nodes[n.primary] != nil && s.nodes[n.primary].primary != "" && seen < 10 {
			n.primary = s.nodes[n.primary].primary
			seen++
		}
		if s.nodes[n.primary] == nil {
			n.primary = ""
		}
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text,from_id::text,to_id::text,type,via,origin,label FROM inventory_edges WHERE state='active'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, from, to, typ, via, origin, label string
		if rows.Scan(&id, &from, &to, &typ, &via, &origin, &label) != nil {
			continue
		}
		if s.nodes[from] == nil || s.nodes[to] == nil {
			continue
		}
		from, to = s.canon(from), s.canon(to)
		if from == to {
			continue
		}
		s.out[from] = append(s.out[from], link{id, to, typ, via, origin, label})
		s.in[to] = append(s.in[to], link{id, from, typ, via, origin, label})
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT asset_id::text,COALESCE(owner_group::text,''),COALESCE(owner_user::text,''),COALESCE(project_id::text,''),COALESCE(stage,''),COALESCE(criticality,0) FROM inventory_attributes`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var a attrs
		if rows.Scan(&id, &a.owner, &a.ownerUser, &a.project, &a.stage, &a.criticality) == nil {
			s.attrs[id] = a
		}
	}
	rows.Close()
	s.effective()
	return s, nil
}

// dependency edges: the source relies on the target, so the target is at
// least as critical as the source (§4.5).
var dependency = map[string]bool{RunsOn: true, DependsOn: true, RoutesTo: true, StoresOn: true}

// effective computes effective criticality, owner and project (§4.5).
func (s *snapshot) effective() {
	for id := range s.nodes {
		if s.canon(id) != id {
			continue
		}
		if c := s.attrs[id].criticality; c > 0 {
			s.effCrit[id], s.effCritFrom[id] = c, id
		}
	}
	lower := func(to, from string) bool {
		c := s.effCrit[from]
		if c == 0 {
			return false
		}
		if cur := s.effCrit[to]; cur == 0 || c < cur {
			s.effCrit[to], s.effCritFrom[to] = c, s.effCritFrom[from]
			return true
		}
		return false
	}
	for round := 0; round < 64; round++ {
		changed := false
		for from, links := range s.out {
			for _, l := range links {
				switch {
				case dependency[l.typ]:
					changed = lower(l.other, from) || changed
				case l.typ == PartOf:
					// The parts of a critical service are critical.
					changed = lower(from, l.other) || changed
				}
			}
		}
		if !changed {
			break
		}
	}
	// Owner and project come from what an asset is part of.
	for id := range s.nodes {
		if s.canon(id) != id {
			continue
		}
		s.effOwner[id] = s.inherit(id, func(a attrs) string { return a.owner })
		s.effProject[id] = s.inherit(id, func(a attrs) string { return a.project })
	}
	// A host takes the project of what runs on it when all of it shares
	// one project.
	for id := range s.nodes {
		if s.canon(id) != id || s.effProject[id] != "" {
			continue
		}
		project, ok := "", true
		any := false
		for _, l := range s.in[id] {
			if l.typ != RunsOn {
				continue
			}
			p := s.effProject[l.other]
			any = true
			if p == "" || (project != "" && p != project) {
				ok = false
				break
			}
			project = p
		}
		if any && ok && project != "" {
			s.effProject[id] = project
		}
	}
}

// inherit walks part-of upwards (up to 6 hops) for the first asset with
// a value.
func (s *snapshot) inherit(id string, get func(attrs) string) string {
	seen := map[string]bool{}
	frontier := []string{id}
	for depth := 0; depth < 7 && len(frontier) > 0; depth++ {
		var next []string
		for _, x := range frontier {
			if seen[x] {
				continue
			}
			seen[x] = true
			if v := get(s.attrs[x]); v != "" {
				return v
			}
			for _, l := range s.out[x] {
				if l.typ == PartOf {
					next = append(next, l.other)
				}
			}
		}
		sort.Strings(next)
		frontier = next
	}
	return ""
}

// neighbourhood is the assets within depth of focus, following edges in
// direction ("in", "out" or "both") and of the given types (all when
// empty), visible to the person, up to limit assets.
func (s *snapshot) neighbourhood(focus string, depth int, direction string, types map[string]bool, vis *visibility, limit int) (map[string]bool, bool) {
	focus = s.canon(focus)
	got := map[string]bool{focus: true}
	frontier := []string{focus}
	truncated := false
	for d := 0; d < depth && len(frontier) > 0; d++ {
		var next []string
		for _, x := range frontier {
			var links []link
			if direction != "in" {
				links = append(links, s.out[x]...)
			}
			if direction != "out" {
				links = append(links, s.in[x]...)
			}
			for _, l := range links {
				if len(types) > 0 && !types[l.typ] {
					continue
				}
				if got[l.other] || !vis.has(l.other) {
					continue
				}
				if len(got) >= limit {
					truncated = true
					continue
				}
				got[l.other] = true
				next = append(next, l.other)
			}
		}
		frontier = next
	}
	return got, truncated
}
