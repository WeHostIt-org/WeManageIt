package recovery

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kinds are the kinds of service Recovery can judge, in the order pages
// list them.
var Kinds = []string{"server", "stack", "database", "proxmox-guest", "k8s-namespace"}

// HostData is what backups protect on one Server with the agent, from
// the backup coverage report (backuppolicies.Coverage).
type HostData struct {
	ServerID string
	// Error says the Server's containers and volumes could not be listed,
	// so what they keep is not known.
	Error string
	// Files are the Server's own sources (paths, commands, the machine),
	// one part each.
	Files []PartFacts
	// Volumes are its Docker volumes, by name.
	Volumes []PartFacts
	// Containers are its containers by name; a stateless one mounts no
	// data.
	Containers []ContainerData
}

// ContainerData is one container's data: one part per data mount.
type ContainerData struct {
	Name      string
	Stateless bool
	Parts     []PartFacts
}

// Asset is a present inventory asset as Recovery reads it.
type Asset struct {
	ID, Key, Kind, Name, Ref string
	PermKind, PermID, Scope  string
	Site                     string
	Criticality              int
}

// Edge is an active inventory relationship, by asset keys.
type Edge struct{ From, To, Type string }

// Graph is a tenant's inventory. Collected is false until the inventory
// has finished a collection.
type Graph struct {
	Collected bool
	Assets    []Asset
	Edges     []Edge
}

// Location is a place copies are kept, for the site settings.
type Location struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// collect gathers the facts for one tenant. It reads each source once:
// the Servers, the backup coverage report, the inventory, and the
// Proxmox and Kubernetes records, so its cost grows with the number of
// services. A source that fails leaves the services it concerns unknown.
func (m *Module) collect(ctx context.Context, tenantID int64, s Settings) (Facts, error) {
	f := Facts{CollectedAt: m.now(), Problems: []string{}, Services: []ServiceFacts{}, Locations: []Location{}}
	in := map[string]bool{}
	for _, k := range s.Kinds {
		in[k] = true
	}
	type server struct {
		id, name, kind string
		agent          bool
	}
	servers := []server{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,kind,endpoint LIKE 'agent://%' FROM environments WHERE tenant_id=$1 ORDER BY name`, tenantID)
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var sv server
		if err := rows.Scan(&sv.id, &sv.name, &sv.kind, &sv.agent); err != nil {
			rows.Close()
			return f, err
		}
		servers = append(servers, sv)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return f, err
	}
	// Backup coverage, by Server.
	hosts := map[string]HostData{}
	hostsKnown, hostsWhy := false, "Backup policies are not available in this edition"
	if m.Hosts != nil {
		list, err := m.Hosts(ctx, s.TestDays)
		if err != nil {
			hostsWhy = "Could not read backup coverage"
			f.Problems = append(f.Problems, hostsWhy)
		} else {
			hostsKnown = true
			for _, h := range list {
				hosts[h.ServerID] = h
			}
		}
	}
	// The inventory, for everything beyond Servers.
	var g Graph
	if m.Inventory != nil {
		g, err = m.Inventory(ctx, tenantID)
		if err != nil {
			f.Problems = append(f.Problems, "Could not read the inventory")
			g = Graph{}
		}
	}
	f.Inventory = g.Collected
	assets := map[string]Asset{}
	for _, a := range g.Assets {
		assets[a.Key] = a
	}
	out := map[string][]Edge{}
	into := map[string][]Edge{}
	for _, e := range g.Edges {
		out[e.From] = append(out[e.From], e)
		into[e.To] = append(into[e.To], e)
	}
	containerOf := func(serverID, name string) (ContainerData, bool, string) {
		h, ok := hosts[serverID]
		switch {
		case !hostsKnown:
			return ContainerData{}, false, hostsWhy
		case !ok:
			return ContainerData{}, false, "Its Server has no agent, so the data it keeps cannot be read"
		case h.Error != "":
			return ContainerData{}, false, h.Error
		}
		for _, c := range h.Containers {
			if c.Name == name {
				return c, true, ""
			}
		}
		return ContainerData{}, false, "Container " + name + " is not running, so the data it keeps cannot be read"
	}
	add := func(sf ServiceFacts) {
		if a, ok := assets[sf.Key]; ok {
			sf.AssetID, sf.Site, sf.Criticality = a.ID, a.Site, a.Criticality
		}
		if sf.Parts == nil {
			sf.Parts = []PartFacts{}
		}
		f.Services = append(f.Services, sf)
	}
	// Servers.
	if in["server"] {
		for _, sv := range servers {
			if sv.kind != "docker" {
				continue
			}
			sf := ServiceFacts{Key: "server:" + sv.id, Kind: "server", Name: sv.name, PermKind: "server", PermID: sv.id, ServerID: sv.id, State: Known}
			h, ok := hosts[sv.id]
			switch {
			case !hostsKnown:
				sf.State, sf.Why = Unknown, hostsWhy
			case !sv.agent:
				// Backups need the agent: nothing WeManageIt runs copies it.
				sf.Parts = []PartFacts{{Name: "Server files", Streams: []StreamFacts{}}}
			case !ok:
				sf.State, sf.Why = Unknown, "The Server did not appear in the backup coverage report"
			case h.Error != "":
				sf.State, sf.Why = Unknown, h.Error
			default:
				sf.Parts = append(sf.Parts, h.Files...)
				if len(h.Files) == 0 {
					sf.Parts = append(sf.Parts, PartFacts{Name: "Server files", Streams: []StreamFacts{}})
				}
				for _, v := range h.Volumes {
					sf.Parts = append(sf.Parts, PartFacts{Name: "Volume " + v.Name, Streams: v.Streams})
				}
			}
			add(sf)
		}
	}
	keys := func(kind string) []Asset {
		list := []Asset{}
		for _, a := range g.Assets {
			if a.Kind == kind {
				list = append(list, a)
			}
		}
		return list
	}
	serverOf := func(key string) string {
		for _, e := range out[key] {
			if e.Type == "runs-on" && strings.HasPrefix(e.To, "server:") {
				return strings.TrimPrefix(e.To, "server:")
			}
		}
		return ""
	}
	// Stacks: as protected as the data of their containers.
	if in["stack"] {
		for _, a := range keys("stack") {
			sf := ServiceFacts{Key: a.Key, Kind: "stack", Name: a.Name, PermKind: a.PermKind, PermID: a.PermID, ServerID: a.Scope, State: Known}
			names := []string{}
			for _, e := range into[a.Key] {
				if e.Type == "part-of" && strings.HasPrefix(e.From, "container:") {
					if _, name, ok := strings.Cut(strings.TrimPrefix(e.From, "container:"), "/"); ok {
						names = append(names, name)
					}
				}
			}
			sort.Strings(names)
			if len(names) == 0 {
				sf.State, sf.Why = Unknown, "None of its containers are running, so the data it keeps cannot be read"
			}
			stateless := 0
			for _, name := range names {
				c, ok, why := containerOf(a.Scope, name)
				if !ok {
					sf.State, sf.Why, sf.Parts = Unknown, why, nil
					break
				}
				if c.Stateless {
					stateless++
					continue
				}
				for _, p := range c.Parts {
					sf.Parts = append(sf.Parts, PartFacts{Name: name + " " + p.Name, Streams: p.Streams})
				}
			}
			if sf.State == Known && len(names) > 0 && stateless == len(names) {
				sf.State, sf.Why = Stateless, "Its containers keep no volumes or bind mounts"
			}
			add(sf)
		}
	}
	// Databases: as protected as the container they run in.
	if in["database"] {
		for _, a := range keys("database") {
			sf := ServiceFacts{Key: a.Key, Kind: "database", Name: a.Name, PermKind: a.PermKind, PermID: a.PermID, ServerID: serverOf(a.Key), State: Unknown,
				Why: "It does not run in a container on a Server, so WeManageIt cannot tell what backs it up"}
			for _, e := range out[a.Key] {
				if e.Type != "runs-on" || !strings.HasPrefix(e.To, "container:") {
					continue
				}
				env, name, _ := strings.Cut(strings.TrimPrefix(e.To, "container:"), "/")
				sf.ServerID = env
				c, ok, why := containerOf(env, name)
				switch {
				case !ok:
					sf.Why = why
				case c.Stateless:
					// A database container with no data mount keeps its data
					// in the container: nothing backs that up.
					sf.State, sf.Why = Known, ""
					sf.Parts = []PartFacts{{Name: "Container " + name, Streams: []StreamFacts{}}}
				default:
					sf.State, sf.Why = Known, ""
					for _, p := range c.Parts {
						sf.Parts = append(sf.Parts, PartFacts{Name: name + " " + p.Name, Streams: p.Streams})
					}
				}
				break
			}
			add(sf)
		}
	}
	// Proxmox guests: their backups and verifications recorded by
	// WeManageIt.
	if in["proxmox-guest"] {
		guests := keys("proxmox-guest")
		records, err := m.proxmoxRecords(ctx, tenantID, len(guests) > 0)
		for _, a := range guests {
			sf := ServiceFacts{Key: a.Key, Kind: "proxmox-guest", Name: a.Name, PermKind: a.PermKind, PermID: a.PermID, State: Known}
			if err != nil {
				sf.State, sf.Why = Unknown, "Could not read the Proxmox backup records"
			} else {
				sf.Parts = []PartFacts{{Name: "Disks", Streams: []StreamFacts{}}}
				if st, ok := records[strings.TrimPrefix(a.Key, "proxmox-guest:")]; ok {
					st.Name, st.ID, st.PermKind, st.PermID = a.Name, a.Key, a.PermKind, a.PermID
					sf.Parts[0].Streams = append(sf.Parts[0].Streams, st)
				}
			}
			add(sf)
		}
		if err != nil {
			f.Problems = append(f.Problems, "Could not read the Proxmox backup records")
		}
	}
	// Kubernetes namespaces: their protection plans' snapshots and drills.
	if in["k8s-namespace"] {
		namespaces := keys("k8s-namespace")
		plans, err := m.kubeRecords(ctx, tenantID, len(namespaces) > 0)
		for _, a := range namespaces {
			env, ns, _ := strings.Cut(strings.TrimPrefix(a.Key, "k8s-namespace:"), "/")
			sf := ServiceFacts{Key: a.Key, Kind: "k8s-namespace", Name: a.Name, PermKind: a.PermKind, PermID: a.PermID, ServerID: env, State: Known}
			if err != nil {
				sf.State, sf.Why = Unknown, "Could not read the Kubernetes protection plans"
			} else {
				sf.Parts = []PartFacts{{Name: "Persistent volumes", Streams: []StreamFacts{}}}
				for _, st := range plans[env+"/"+ns] {
					st.PermKind, st.PermID = a.PermKind, a.PermID
					sf.Parts[0].Streams = append(sf.Parts[0].Streams, st)
				}
			}
			add(sf)
		}
		if err != nil {
			f.Problems = append(f.Problems, "Could not read the Kubernetes protection plans")
		}
	}
	if m.Inventory != nil && !g.Collected && (in["stack"] || in["database"] || in["proxmox-guest"] || in["k8s-namespace"]) {
		f.Problems = append(f.Problems, "The inventory has not finished a collection yet, so only Servers are listed")
	}
	dependencies(&f, g)
	// The places copies are kept, for the site settings.
	seen := map[string]bool{}
	for _, sf := range f.Services {
		for _, p := range sf.Parts {
			for _, st := range p.Streams {
				for _, c := range st.Copies {
					if !seen[c.Location] && !c.SameMachine {
						seen[c.Location] = true
						f.Locations = append(f.Locations, Location{ID: c.Location, Name: c.Name, Kind: c.Kind})
					}
				}
			}
		}
	}
	sort.Slice(f.Locations, func(i, j int) bool { return f.Locations[i].Name < f.Locations[j].Name })
	return f, nil
}

// dependencies records, from the service map, which services each one
// needs running first: a stack needs its Server, the databases in it and
// the stacks its services depend on; a database needs its Server.
func dependencies(f *Facts, g Graph) {
	present := map[string]int{}
	for i, s := range f.Services {
		present[s.Key] = i
	}
	need := func(from, to string) {
		i, ok := present[from]
		if _, ok2 := present[to]; !ok || !ok2 || from == to {
			return
		}
		for _, k := range f.Services[i].DependsOn {
			if k == to {
				return
			}
		}
		f.Services[i].DependsOn = append(f.Services[i].DependsOn, to)
	}
	stackOf := func(key string) string {
		if rest, ok := strings.CutPrefix(key, "stack-service:"); ok {
			id, _, _ := strings.Cut(rest, "/")
			return "stack:" + id
		}
		return ""
	}
	for _, e := range g.Edges {
		switch {
		case e.Type == "runs-on" && strings.HasPrefix(e.To, "server:") && (strings.HasPrefix(e.From, "stack:") || strings.HasPrefix(e.From, "database:")):
			need(e.From, e.To)
		case e.Type == "part-of" && strings.HasPrefix(e.From, "database:") && strings.HasPrefix(e.To, "stack:"):
			need(e.To, e.From)
		case e.Type == "depends-on" && strings.HasPrefix(e.From, "stack-service:") && strings.HasPrefix(e.To, "stack-service:"):
			need(stackOf(e.From), stackOf(e.To))
		}
	}
	for i := range f.Services {
		sort.Strings(f.Services[i].DependsOn)
	}
}

// exists reports whether a table of another module is there: editions
// without the module never create it.
func (m *Module) exists(ctx context.Context, table string) (bool, error) {
	var ok bool
	err := m.DB.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&ok)
	return ok, err
}

// proxmoxRecords reads the Proxmox backups and verifications WeManageIt
// ran, by integration/vmid: each storage's latest successful backup, and
// the latest successful verification (a restore to a temporary guest) or
// restore.
func (m *Module) proxmoxRecords(ctx context.Context, tenantID int64, needed bool) (map[string]StreamFacts, error) {
	out := map[string]StreamFacts{}
	if !needed {
		return out, nil
	}
	if ok, err := m.exists(ctx, "proxmox_backups"); err != nil || !ok {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT integration_id::text,vmid,kind,storage,max(finished_at) FROM proxmox_backups
 WHERE status='succeeded' AND finished_at IS NOT NULL AND tenant_id=$1 GROUP BY 1,2,3,4 ORDER BY 1,2,4`, tenantID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var integration, kind, storage string
		var vmid int
		var at time.Time
		if err := rows.Scan(&integration, &vmid, &kind, &storage, &at); err != nil {
			return out, err
		}
		k := integration + "/" + strconv.Itoa(vmid)
		st, ok := out[k]
		if !ok {
			st = StreamFacts{Source: "proxmox", Detail: "Proxmox backups", Copies: []CopyFacts{}}
		}
		switch kind {
		case "backup":
			st.Copies = append(st.Copies, CopyFacts{Location: "proxmox:" + integration + "/" + storage, Name: storage, Kind: "proxmox", At: at})
		case "verify", "restore":
			if st.LastVerified == nil || at.After(*st.LastVerified) {
				a := at
				st.LastVerified, st.Evidence = &a, kind
			}
		}
		out[k] = st
	}
	return out, rows.Err()
}

// kubeRecords reads the Kubernetes protection plans by cluster/namespace:
// each plan's latest successful snapshot (kept in the cluster) and its
// latest successful drill or restore.
func (m *Module) kubeRecords(ctx context.Context, tenantID int64, needed bool) (map[string][]StreamFacts, error) {
	out := map[string][]StreamFacts{}
	if !needed {
		return out, nil
	}
	if ok, err := m.exists(ctx, "kube_protection_plans"); err != nil || !ok {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.name,p.environment_id::text,p.namespace,
 (SELECT max(r.finished_at) FROM kube_protection_runs r WHERE r.plan_id=p.id AND r.kind='snapshot' AND r.status='succeeded' AND r.tenant_id=p.tenant_id),
 (SELECT max(r.finished_at) FROM kube_protection_runs r WHERE r.plan_id=p.id AND r.kind IN ('drill','restore') AND r.status='succeeded' AND r.tenant_id=p.tenant_id)
 FROM kube_protection_plans p WHERE p.tenant_id=$1 ORDER BY p.name`, tenantID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, env, ns string
		var snap, tested *time.Time
		if err := rows.Scan(&id, &name, &env, &ns, &snap, &tested); err != nil {
			return out, err
		}
		st := StreamFacts{Source: "kubernetes", ID: id, Name: name, Detail: "Protection plan", Copies: []CopyFacts{}, LastVerified: tested}
		if tested != nil {
			st.Evidence = "drill"
		}
		if snap != nil {
			st.Copies = append(st.Copies, CopyFacts{Location: "kubernetes:" + env, Name: "Volume snapshots", Kind: "snapshot", At: *snap, SameMachine: true})
		}
		out[env+"/"+ns] = append(out[env+"/"+ns], st)
	}
	return out, rows.Err()
}

// describe is a short account of a collection for the audit trail.
func describe(f Facts) string {
	return fmt.Sprintf("%d services, %d problems", len(f.Services), len(f.Problems))
}
