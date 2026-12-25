package inventory

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"wemanageit/internal/platform"
)

// Operations an impact is computed for (§7.1).
var impactOperations = map[string]string{
	"stop": "down", "reboot": "down", "delete": "down", "scale-down": "down", "disconnect": "down", "down": "down",
	"restart": "interrupted", "upgrade": "interrupted", "restore": "interrupted",
}

// Operation maps a catalog route to the assets it acts on (§7.1). Target
// is a key template whose {name}s are the route's path values; Op is the
// operation, or Ops picks it from the value of OpFrom (an action).
type Operation struct {
	Method, Path string
	Op           string
	OpFrom       string
	Ops          map[string]string
	Target       string
}

// RegisterOperation lets a module say what one of its routes does, so
// confirmations can show its impact. Modules register their own.
func (m *Module) RegisterOperation(op Operation) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.operations = append(m.operations, op)
}

// matchRoute resolves a request path against the registry.
func (m *Module) matchRoute(method, path string) ([]string, string, bool) {
	m.mu.Lock()
	ops := append([]Operation(nil), m.operations...)
	m.mu.Unlock()
	segs := strings.Split(strings.Trim(path, "/"), "/")
	for _, o := range ops {
		if !strings.EqualFold(o.Method, method) {
			continue
		}
		tmpl := strings.Split(strings.Trim(o.Path, "/"), "/")
		if len(tmpl) != len(segs) {
			continue
		}
		values := map[string]string{}
		ok := true
		for i, t := range tmpl {
			if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
				values[strings.Trim(t, "{}")] = segs[i]
			} else if t != segs[i] {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		op := o.Op
		if o.OpFrom != "" {
			op = o.Ops[values[o.OpFrom]]
		}
		if op == "" {
			continue
		}
		key := o.Target
		for k, v := range values {
			key = strings.ReplaceAll(key, "{"+k+"}", v)
		}
		return []string{key}, op, true
	}
	return nil, "", false
}

// ImpactInput names what an operation acts on: targets (asset IDs or
// keys) with an operation, or a route resolved through the registry.
type ImpactInput struct {
	Targets   []string     `json:"targets"`
	Operation string       `json:"operation"`
	Route     *ImpactRoute `json:"route,omitempty"`
}

// ImpactRoute is a catalog request: its method and actual path.
type ImpactRoute struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// ImpactItem is one affected asset.
type ImpactItem struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Criticality int    `json:"criticality"`
	// Why says how the operation reaches it ("runs on prod-db-1").
	Why string `json:"why"`
}

// Impact is the blast radius of an operation (§7.2).
type Impact struct {
	Operation   string        `json:"operation"`
	Targets     []ImpactItem  `json:"targets"`
	Down        []ImpactItem  `json:"down"`
	Interrupted []ImpactItem  `json:"interrupted"`
	Reduced     []ImpactItem  `json:"reduced"`
	AtRisk      []ImpactItem  `json:"atRisk"`
	Unprotected []ImpactItem  `json:"unprotected"`
	WillAlert   []ImpactItem  `json:"willAlert"`
	Provisioned []ImpactItem  `json:"provisionedBy"`
	Owners      []OwnerRef    `json:"owners"`
	OnCall      []string      `json:"onCall"`
	Incidents   []IncidentRef `json:"incidents"`
	Maintenance []string      `json:"maintenance"`
	Changes     []Change      `json:"recentChanges"`
	// Hidden counts affected assets the person may not read; they are
	// never named (decision 3).
	Hidden     int  `json:"hidden"`
	Incomplete bool `json:"incomplete"`
	// Highest is the most critical effective criticality involved (0 none).
	Highest int `json:"highestCriticality"`
	// Policy is what the impact policy asks of the confirmation.
	Policy ImpactNeeds `json:"policy"`
}

// ImpactNeeds is what the impact policy requires (§7.5).
type ImpactNeeds struct {
	TypedConfirmation bool `json:"typedConfirmation"`
	RequireReason     bool `json:"requireReason"`
}

// OwnerRef names an owner group.
type OwnerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

const (
	impactDepth = 6
	impactNodes = 5000
)

// resolveTargets turns IDs and keys into canonical asset IDs.
func (s *snapshot) resolveTargets(targets []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range targets {
		id := t
		if s.nodes[id] == nil {
			id = s.byKey[t]
			if id == "" {
				id = s.byKey[aliasKey(t)]
			}
		}
		if id == "" || s.nodes[id] == nil {
			continue
		}
		id = s.canon(id)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// aliasKey maps the aliases other designs use to inventory keys:
// environment:<id> is the server; Compliance's stack:<env>/<project>
// is resolved by Resolve.
func aliasKey(k string) string {
	if id, ok := strings.CutPrefix(k, "environment:"); ok {
		return "server:" + id
	}
	if id, ok := strings.CutPrefix(k, "kubernetes:"); ok {
		return "cluster:" + id
	}
	return k
}

// computeImpact walks reverse edges from the targets (§7.2). vis nil reads
// everything (frozen plan snapshots are taken as the system).
func (m *Module) computeImpact(ctx context.Context, s *snapshot, targets []string, op string, vis *visibility) (Impact, error) {
	effect, ok := impactOperations[op]
	if !ok {
		return Impact{}, errors.New("operation is stop, restart, reboot, upgrade, delete, restore, scale-down, disconnect or down")
	}
	ids := s.resolveTargets(targets)
	if len(ids) == 0 {
		return Impact{}, errors.New("No target is in the inventory")
	}
	imp := Impact{Operation: op}
	state := map[string]string{}
	why := map[string]string{}
	item := func(id string) ImpactItem {
		n := s.nodes[id]
		return ImpactItem{ID: id, Key: n.key, Kind: n.kind, Name: n.name, Criticality: s.effCrit[id], Why: why[id]}
	}
	for _, id := range ids {
		state[id] = "target"
	}
	// Reduced capacity: replicated workloads keep running elsewhere.
	replicated := func(id string) bool {
		n := s.nodes[id]
		if n.kind != "k8s-object" && n.kind != "swarm-service" {
			return false
		}
		r, _ := num(n.facts["readyReplicas"])
		return r >= 2
	}
	type step struct {
		id, effect string
		depth      int
	}
	queue := []step{}
	for _, id := range ids {
		queue = append(queue, step{id, effect, 0})
		// A Kubernetes node's cluster workloads lose a node's share.
		if s.nodes[id].kind == "k8s-node" {
			for _, l := range s.out[id] {
				if l.typ != PartOf {
					continue
				}
				for _, w := range s.workloadsOf(l.other) {
					if _, done := state[w]; done {
						continue
					}
					if replicated(w) {
						state[w], why[w] = "reduced", "replicas stay on other nodes"
					} else {
						state[w], why[w] = "atRisk", "may run on "+s.nodes[id].name
					}
				}
			}
		}
	}
	worse := func(a, b string) bool {
		order := map[string]int{"down": 4, "interrupted": 3, "reduced": 2, "atRisk": 1}
		return order[a] > order[b]
	}
	for len(queue) > 0 && len(state) < impactNodes {
		x := queue[0]
		queue = queue[1:]
		if x.depth >= impactDepth {
			imp.Incomplete = true
			continue
		}
		for _, l := range s.in[x.id] {
			src := l.other
			var e string
			switch l.typ {
			case RunsOn, PartOf, StoresOn, RoutesTo:
				e = x.effect
				if x.effect == "atRisk" {
					e = "atRisk"
				}
			case DependsOn:
				e = "atRisk"
			default:
				continue
			}
			if e == "down" && replicated(src) && l.typ == RunsOn {
				e = "reduced"
			}
			if old, seen := state[src]; seen && (old == "target" || !worse(e, old)) {
				continue
			}
			state[src] = e
			verb := map[string]string{RunsOn: "runs on", PartOf: "part of", StoresOn: "stores data on", RoutesTo: "routes to", DependsOn: "depends on"}[l.typ]
			why[src] = verb + " " + s.nodes[x.id].name
			// At-risk assets are walked one more level only, as possibly
			// affected.
			if e == "atRisk" && x.effect == "atRisk" {
				continue
			}
			queue = append(queue, step{src, e, x.depth + 1})
		}
	}
	if len(queue) > 0 {
		imp.Incomplete = true
	}
	// What protects and watches the affected assets, and who provisioned
	// the targets.
	alerted, unprotected, provisioned := map[string]string{}, map[string]string{}, map[string]string{}
	for id, st := range state {
		if st == "atRisk" {
			continue
		}
		for _, l := range s.out[id] {
			switch l.typ {
			case MonitoredBy:
				if _, ok := alerted[l.other]; !ok {
					alerted[l.other] = "watches " + s.nodes[id].name
				}
			case BackedUpBy:
				if st == "target" && (op == "delete" || op == "stop" || op == "reboot") {
					if _, ok := unprotected[l.other]; !ok {
						unprotected[l.other] = "backs up " + s.nodes[id].name
					}
				}
			}
		}
		if st == "target" {
			for _, l := range s.in[id] {
				if l.typ == Provisions {
					provisioned[l.other] = "provisions " + s.nodes[id].name
				}
				// A disabled or deleted backup policy leaves what it backs up
				// unprotected.
				if l.typ == BackedUpBy && (op == "delete" || op == "stop") {
					unprotected[l.other] = "backed up by " + s.nodes[id].name
				}
			}
		}
	}
	visible := func(id string) bool { return vis == nil || vis.has(id) }
	folded, crit := s.foldSame(state, visible)
	add := func(list *[]ImpactItem, id string) {
		if !visible(id) {
			imp.Hidden++
			return
		}
		i := item(id)
		if c := crit[id]; c > 0 && (i.Criticality == 0 || c < i.Criticality) {
			i.Criticality = c
		}
		*list = append(*list, i)
	}
	owners := map[string]bool{}
	for id, st := range state {
		if c := s.effCrit[id]; c > 0 && (imp.Highest == 0 || c < imp.Highest) && st != "atRisk" {
			imp.Highest = c
		}
		if o := s.effOwner[id]; o != "" && visible(id) {
			owners[o] = true
		}
		if folded[id] {
			continue
		}
		switch st {
		case "target":
			add(&imp.Targets, id)
		case "down":
			add(&imp.Down, id)
		case "interrupted":
			add(&imp.Interrupted, id)
		case "reduced":
			add(&imp.Reduced, id)
		case "atRisk":
			add(&imp.AtRisk, id)
		}
	}
	for id, w := range alerted {
		why[id] = w
		add(&imp.WillAlert, id)
	}
	for id, w := range unprotected {
		why[id] = w
		add(&imp.Unprotected, id)
	}
	for id, w := range provisioned {
		why[id] = w
		add(&imp.Provisioned, id)
	}
	for _, list := range []*[]ImpactItem{&imp.Targets, &imp.Down, &imp.Interrupted, &imp.Reduced, &imp.AtRisk, &imp.Unprotected, &imp.WillAlert, &imp.Provisioned} {
		if *list == nil {
			*list = []ImpactItem{}
		}
		sortItems(*list)
	}
	// Context: owners, on-call, incidents, maintenance, recent changes.
	imp.Owners, imp.OnCall, imp.Incidents, imp.Maintenance, imp.Changes = []OwnerRef{}, []string{}, []IncidentRef{}, []string{}, []Change{}
	for g := range owners {
		imp.Owners = append(imp.Owners, OwnerRef{ID: g, Name: m.groupName(ctx, g)})
		if m.OnCall != nil {
			imp.OnCall = append(imp.OnCall, m.OnCall(ctx, g)...)
		}
	}
	sort.Slice(imp.Owners, func(i, j int) bool { return imp.Owners[i].Name < imp.Owners[j].Name })
	if m.Incidents != nil {
		var affected []string
		for id := range state {
			if visible(id) {
				affected = append(affected, id)
			}
		}
		for _, refs := range m.Incidents(ctx, affected) {
			imp.Incidents = append(imp.Incidents, refs...)
		}
	}
	var monitorIDs []string
	for id := range alerted {
		if n := s.nodes[id]; n.kind == "uptime-monitor" {
			monitorIDs = append(monitorIDs, strings.TrimPrefix(n.key, "uptime-monitor:"))
		}
	}
	if len(monitorIDs) > 0 && m.DB != nil {
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT title FROM uptime_maintenance WHERE active AND monitor_ids && $1::uuid[] AND (ends IS NULL OR ends > now())`, monitorIDs)
		if err == nil {
			for rows.Next() {
				var t string
				if rows.Scan(&t) == nil {
					imp.Maintenance = append(imp.Maintenance, t)
				}
			}
			rows.Close()
		}
	}
	if m.DB == nil {
		return imp, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT c.asset_id::text,a.name,c.at,c.actor_kind,c.actor,c.change,c.diff FROM inventory_changes c JOIN inventory_assets a ON a.id=c.asset_id
 WHERE c.asset_id=ANY($1) AND c.at > now() - interval '24 hours' ORDER BY c.at DESC LIMIT 20`, ids)
	if err == nil {
		for rows.Next() {
			var c Change
			var diff []byte
			if rows.Scan(&c.AssetID, &c.AssetName, &c.At, &c.ActorKind, &c.Actor, &c.Change, &diff) == nil {
				c.Diff = rawJSON(diff)
				imp.Changes = append(imp.Changes, c)
			}
		}
		rows.Close()
		imp.Changes = readableChanges(imp.Changes, s, vis)
	}
	policy := m.settings(ctx).ImpactPolicy
	imp.Policy.TypedConfirmation = policy.TypedConfirmation > 0 && imp.Highest > 0 && imp.Highest <= policy.TypedConfirmation
	if policy.RequireReason {
		for _, x := range append(append([]ImpactItem{}, imp.Down...), imp.Targets...) {
			if x.Criticality == 1 {
				imp.Policy.RequireReason = true
			}
		}
	}
	return imp, nil
}

// foldSame finds the affected assets that are the same running thing as
// another one, so an impact names and counts each once: a Stack's service
// and its containers, and a found database that has the name of the
// container it runs on. The container stands for them; when the person may
// not read it, the one they may read does, and nothing is counted as
// hidden. crit is the criticality a stand-in takes over.
func (s *snapshot) foldSame(state map[string]string, visible func(string) bool) (folded map[string]bool, crit map[string]int) {
	folded, crit = map[string]bool{}, map[string]int{}
	var services, databases []string
	for id, st := range state {
		switch kind := s.nodes[id].kind; {
		case st == "target":
		case kind == "stack-service":
			services = append(services, id)
		case kind == "database":
			databases = append(databases, id)
		}
	}
	sort.Strings(services)
	sort.Strings(databases)
	for _, id := range append(services, databases...) {
		links, typ := s.in[id], PartOf
		if s.nodes[id].kind == "database" {
			links, typ = s.out[id], RunsOn
		}
		var same, seen []string
		for _, l := range links {
			c := s.nodes[l.other]
			if l.typ != typ || c.kind != "container" || (state[c.id] != state[id] && state[c.id] != "target") {
				continue
			}
			if typ == RunsOn && c.name != s.nodes[id].name {
				continue
			}
			same = append(same, c.id)
			if visible(c.id) {
				seen = append(seen, c.id)
			}
		}
		if len(same) == 0 {
			continue
		}
		if len(seen) == 0 && visible(id) && !folded[same[0]] {
			for _, c := range same {
				folded[c] = true
			}
			continue
		}
		folded[id] = true
		if !visible(id) {
			continue
		}
		for _, c := range seen {
			if n := s.effCrit[id]; n > 0 && (crit[c] == 0 || n < crit[c]) {
				crit[c] = n
			}
		}
	}
	return folded, crit
}

// workloadsOf lists the Kubernetes workloads of a cluster.
func (s *snapshot) workloadsOf(cluster string) []string {
	var out []string
	for _, ns := range s.in[cluster] {
		if ns.typ != PartOf || s.nodes[ns.other].kind != "k8s-namespace" {
			continue
		}
		for _, w := range s.in[ns.other] {
			if w.typ == PartOf && s.nodes[w.other].kind == "k8s-object" {
				if _, ok := s.nodes[w.other].facts["replicas"]; ok {
					out = append(out, w.other)
				}
			}
		}
	}
	return out
}

func sortItems(list []ImpactItem) {
	sort.SliceStable(list, func(i, j int) bool {
		ci, cj := list[i].Criticality, list[j].Criticality
		if ci == 0 {
			ci = 9
		}
		if cj == 0 {
			cj = 9
		}
		if ci != cj {
			return ci < cj
		}
		return list[i].Name < list[j].Name
	})
}

func (m *Module) groupName(ctx context.Context, id string) string {
	var name string
	if m.DB == nil {
		return id
	}
	_ = m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE id::text=$1`, id).Scan(&name)
	return name
}

// impact answers POST /api/inventory/impact. It reads only; nothing is
// recorded.
func (m *Module) impact(w http.ResponseWriter, r *http.Request) {
	var in ImpactInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Route != nil {
		keys, op, ok := m.matchRoute(in.Route.Method, in.Route.Path)
		if !ok {
			platform.Error(w, 404, "That operation has no impact analysis")
			return
		}
		in.Targets, in.Operation = keys, op
	}
	if len(in.Targets) == 0 || len(in.Targets) > 50 {
		platform.Error(w, 400, "Name 1 to 50 targets")
		return
	}
	ctx := r.Context()
	s, err := m.graph(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	vis, err := m.visibleCanon(ctx, m.viewerFor(r), s)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	// A target the person cannot read is as unknown as a missing one.
	var targets []string
	for _, id := range s.resolveTargets(in.Targets) {
		if vis.has(id) {
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 {
		platform.Error(w, 404, "No target is in the inventory")
		return
	}
	imp, err := m.computeImpact(ctx, s, targets, in.Operation, vis)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, imp)
}

// FreezeImpact computes an impact as the system, to store with a reviewed
// plan (§7.3). Modules call it when a plan is made and again at run.
func (m *Module) FreezeImpact(ctx context.Context, keys []string, op string) (*Impact, error) {
	s, err := m.graph(ctx)
	if err != nil {
		return nil, err
	}
	imp, err := m.computeImpact(ctx, s, keys, op, nil)
	if err != nil {
		return nil, err
	}
	return &imp, nil
}

// Worse reports whether a recomputed impact is worse than the one a plan
// was approved with (§7.3): a more critical asset, or 20 % more down.
func Worse(approved, now *Impact) (bool, string) {
	if approved == nil || now == nil {
		return false, ""
	}
	if now.Highest > 0 && (approved.Highest == 0 || now.Highest < approved.Highest) {
		return true, "The impact now includes criticality " + itoa(now.Highest)
	}
	a, b := len(approved.Down), len(now.Down)
	if b > a && (a == 0 || float64(b-a)/float64(a) > 0.2) {
		return true, itoa(b) + " assets would go down, " + itoa(a) + " when the plan was approved"
	}
	return false, ""
}

// BlockUnattended reports whether the impact policy refuses an
// unattended run whose impact got worse.
func (m *Module) BlockUnattended(ctx context.Context) bool {
	return m.settings(ctx).ImpactPolicy.BlockUnattended
}
