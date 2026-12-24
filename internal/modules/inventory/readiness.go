package inventory

import (
	"context"
	"sort"
	"strings"
	"time"
)

// ReadinessService is a service of the catalog with what it is made of, as
// Readiness reads it (docs/READINESS.md). It is read as the system:
// Readiness decides what each person sees with ReadableBy.
type ReadinessService struct {
	ID, Key, Name, Ref     string
	OwnerGroup, OwnerUser  string
	Stage, Project, Source string
	Description            string
	Tags                   []string
	Facts                  map[string]any
	Tier, Links            int
	Parts                  []ReadinessPart
	// Parts starts with the service itself. Certificates are those its
	// addresses answer with.
	Certificates []ReadinessCertificate
}

// ReadinessPart is one thing a service is made of. Host marks a Server
// that only runs parts of the service and is not a part itself.
type ReadinessPart struct {
	ID, Key, Kind, Name, Ref, Scope string
	Stage, Owner, Project           string
	Tier                            int
	Host                            bool
	Facts                           map[string]any
	// In lists the parts this one is part of, by ID; Volumes the volumes
	// it stores data on. Monitors and Policies are the uptime monitors and
	// backup policies attached to it, by their own IDs.
	In, Volumes, Monitors, Policies []string
}

// ReadinessCertificate is a certificate as last seen. Valid is nil when
// nothing verified it.
type ReadinessCertificate struct {
	NotAfter time.Time
	Valid    *bool
}

// maxReadinessParts bounds how much of the map one service takes in.
const maxReadinessParts = 2000

// ReadinessServices reads every service of the catalog with its parts:
// what is part of it (at any depth), what it runs on, stores on or routes
// to directly, the volumes of its containers and the addresses that lead
// to it. Another service is never a part: it has a score of its own.
// Collected is false until a collection has finished.
func (m *Module) ReadinessServices(ctx context.Context) (list []ReadinessService, collected bool, err error) {
	if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_sources WHERE last_finished IS NOT NULL)`).Scan(&collected); err != nil {
		return nil, false, err
	}
	s, err := m.graph(ctx)
	if err != nil {
		return nil, false, err
	}
	metas := m.loadMeta(ctx)
	projects := m.names(ctx, `SELECT id::text,name FROM inventory_projects`)
	list = []ReadinessService{}
	for id, n := range s.nodes {
		if n.kind != "service" || s.canon(id) != id {
			continue
		}
		at := s.attrs[id]
		md := metas[metaOf(n)]
		x := ReadinessService{ID: id, Key: n.key, Name: n.name, Ref: refOf(n), OwnerGroup: s.effOwner[id], OwnerUser: at.ownerUser, Stage: at.stage,
			Project: projects[s.effProject[id]], Source: n.source, Description: md.description, Tags: md.tags, Facts: n.facts, Tier: at.criticality, Links: len(md.links)}
		x.Parts, x.Certificates = s.readinessParts(id, projects)
		list = append(list, x)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	return list, collected, nil
}

func metaOf(n *node) [2]string {
	k, ref := metaRef(n.kind, n.key)
	return [2]string{k, ref}
}

// refOf is the part of a key after its kind: the ID other modules use.
func refOf(n *node) string { _, ref, _ := strings.Cut(n.key, ":"); return ref }

func (s *snapshot) readinessParts(service string, projects map[string]string) ([]ReadinessPart, []ReadinessCertificate) {
	seen := map[string]bool{service: true}
	hosts := map[string]bool{}
	order := []string{service}
	add := func(id string) {
		n := s.nodes[id]
		if n == nil || n.kind == "service" || seen[id] || len(order) > maxReadinessParts {
			return
		}
		switch n.kind {
		case "uptime-monitor", "backup-policy", "certificate", "status-page":
			return
		}
		seen[id] = true
		order = append(order, id)
	}
	// What the service itself points at is a part of it too.
	for _, l := range s.out[service] {
		if l.typ == RunsOn || l.typ == StoresOn || l.typ == RoutesTo || l.typ == DependsOn {
			add(l.other)
		}
	}
	for i := 0; i < len(order); i++ {
		id := order[i]
		for _, l := range s.in[id] {
			if l.typ == PartOf || l.typ == RoutesTo {
				add(l.other)
			}
		}
		for _, l := range s.out[id] {
			if l.typ == StoresOn {
				add(l.other)
			}
		}
	}
	for _, id := range order[1:] {
		for _, l := range s.out[id] {
			if l.typ == RunsOn && !seen[l.other] && s.nodes[l.other].kind == "server" {
				hosts[l.other] = true
			}
		}
	}
	certs := map[string]bool{}
	tls := func(endpoint string) {
		for _, l := range s.out[endpoint] {
			if n := s.nodes[l.other]; l.typ == DependsOn && n.kind == "certificate" && n.facts["core"] != true {
				certs[l.other] = true
			}
		}
	}
	part := func(id string) ReadinessPart {
		n := s.nodes[id]
		at := s.attrs[id]
		p := ReadinessPart{ID: id, Key: n.key, Kind: n.kind, Name: n.name, Ref: refOf(n), Scope: n.scope, Facts: n.facts, Host: hosts[id],
			Stage: at.stage, Tier: s.effCrit[id], Owner: s.effOwner[id], Project: projects[s.effProject[id]]}
		for _, l := range s.out[id] {
			o := s.nodes[l.other]
			switch {
			case l.typ == PartOf && o.kind != "service":
				p.In = append(p.In, l.other)
			case l.typ == StoresOn:
				p.Volumes = append(p.Volumes, l.other)
			case l.typ == MonitoredBy:
				p.Monitors = append(p.Monitors, refOf(o))
			case l.typ == BackedUpBy:
				p.Policies = append(p.Policies, refOf(o))
			}
			if l.typ == MonitoredBy && !hosts[id] {
				// The certificate a monitor saw belongs to the address it
				// checks, whether or not a route leads from there to here.
				for _, w := range s.in[l.other] {
					if w.typ == MonitoredBy && s.nodes[w.other].kind == "endpoint" {
						tls(w.other)
					}
				}
			}
		}
		if n.kind == "endpoint" {
			tls(id)
		}
		return p
	}
	out := make([]ReadinessPart, 0, len(order)+len(hosts))
	// The service comes first, so what is attached to it counts as well.
	for _, id := range order {
		out = append(out, part(id))
	}
	hostIDs := make([]string, 0, len(hosts))
	for id := range hosts {
		hostIDs = append(hostIDs, id)
	}
	sort.Strings(hostIDs)
	for _, id := range hostIDs {
		out = append(out, part(id))
	}
	list := []ReadinessCertificate{}
	for id := range certs {
		n := s.nodes[id]
		after, _ := n.facts["notAfter"].(string)
		t, err := time.Parse(time.RFC3339, after)
		if err != nil {
			continue
		}
		c := ReadinessCertificate{NotAfter: t}
		if v, ok := n.facts["valid"].(bool); ok {
			c.Valid = &v
		}
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].NotAfter.Before(list[j].NotAfter) })
	return out, list
}
