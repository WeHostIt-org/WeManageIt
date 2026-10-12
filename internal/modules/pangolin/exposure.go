package pangolin

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Ingress levels, most exposed first.
const (
	IngressUnauthenticated = "unauthenticated"
	IngressAuthenticated   = "authenticated"
	IngressPrivate         = "private"
)

var ingressRank = map[string]int{IngressUnauthenticated: 3, IngressAuthenticated: 2, IngressPrivate: 1}

// Ingress is how a workload is reached through Pangolin: the most exposed
// way in, described, with where the evidence came from and how fresh it is.
type Ingress struct {
	Level  string     `json:"level"`
	Detail string     `json:"detail"`
	Source string     `json:"source"`
	AsOf   *time.Time `json:"asOf"`
	Stale  bool       `json:"stale"`
}

// Evidence is Pangolin's exposure evidence for every linked server: each
// workload's ingress, keyed server/container (server/#host for the server
// itself), and the servers whose evidence is incomplete, with why.
type Evidence struct {
	Workloads  map[string]Ingress `json:"workloads"`
	Incomplete map[string]string  `json:"incomplete"`
}

// Exposure collects ingress evidence across connections. A Compose service
// counts for each of its containers; stale, failed or ambiguous evidence
// marks the server incomplete rather than isolated.
func (m *Module) Exposure(ctx context.Context) (Evidence, error) {
	ev := Evidence{Workloads: map[string]Ingress{}, Incomplete: map[string]string{}}
	conns, err := m.Connections(ctx)
	if err != nil {
		return ev, err
	}
	members := map[string]map[string][]string{}
	service := func(env, name string) []string {
		if members[env] == nil {
			members[env] = map[string][]string{}
			if m.Containers != nil {
				if list, err := m.Containers(ctx, env); err == nil {
					for _, c := range list {
						if c.Service != "" {
							k := c.Project + "/" + c.Service
							members[env][k] = append(members[env][k], c.Name)
						}
					}
				}
			}
		}
		return members[env][name]
	}
	note := func(env, why string) {
		if !strings.Contains(ev.Incomplete[env], why) {
			ev.Incomplete[env] = strings.TrimPrefix(ev.Incomplete[env]+"; "+why, "; ")
		}
	}
	add := func(key string, in Ingress) {
		cur, seen := ev.Workloads[key]
		if !seen || ingressRank[in.Level] > ingressRank[cur.Level] {
			ev.Workloads[key] = in
		}
	}
	for _, conn := range conns {
		inv, err := m.Inventory(ctx, conn.ID)
		if err != nil {
			continue
		}
		linked := map[string]bool{}
		for _, s := range inv.Sites {
			if s.EnvironmentID != "" {
				linked[s.EnvironmentID] = true
				switch {
				case inv.SyncedAt == nil:
					note(s.EnvironmentID, conn.Name+" has not been imported")
				case inv.Error != "":
					note(s.EnvironmentID, conn.Name+"'s last import failed")
				case inv.Stale:
					note(s.EnvironmentID, conn.Name+"'s import is stale")
				}
			}
		}
		source := "Pangolin " + conn.Name
		keys := func(mp Mapping) []string {
			switch mp.Kind {
			case "container":
				return []string{mp.EnvironmentID + "/" + mp.Resource}
			case "service":
				out := []string{}
				for _, c := range service(mp.EnvironmentID, mp.Resource) {
					out = append(out, mp.EnvironmentID+"/"+c)
				}
				return out
			case "host":
				return []string{mp.EnvironmentID + "/#host"}
			}
			return nil
		}
		for _, r := range inv.Resources {
			if !r.Enabled || r.BlockAccess {
				continue
			}
			for _, mp := range r.Mappings {
				if mp.State == "ambiguous" && linked[mp.EnvironmentID] {
					note(mp.EnvironmentID, fmt.Sprintf("%s target %s is ambiguous", conn.Name, mp.ObjectID))
				}
				if (mp.State != "matched" && mp.State != "linked") || (mp.Target != nil && !mp.Target.Enabled) {
					continue
				}
				in := Ingress{Source: source, AsOf: inv.SyncedAt, Stale: inv.Stale}
				switch {
				case r.Kind() == "tcp" || r.Kind() == "udp":
					in.Level, in.Detail = IngressUnauthenticated, fmt.Sprintf("%s (%s), raw %s with no Pangolin authentication", r.Name, r.Address, strings.ToUpper(r.Kind()))
				case len(r.Authentication) == 0:
					in.Level, in.Detail = IngressUnauthenticated, fmt.Sprintf("%s (%s), open to anyone", r.Name, r.Address)
				default:
					in.Level, in.Detail = IngressAuthenticated, fmt.Sprintf("%s (%s) behind %s", r.Name, r.Address, strings.Join(r.Authentication, ", "))
				}
				for _, k := range keys(mp) {
					add(k, in)
				}
			}
		}
		for _, p := range inv.Private {
			mp := p.Mapping
			if p.Enabled != nil && !*p.Enabled || (mp.State != "matched" && mp.State != "linked") {
				continue
			}
			in := Ingress{Level: IngressPrivate, Detail: p.Name + " for Pangolin clients", Source: source, AsOf: inv.SyncedAt, Stale: inv.Stale}
			for _, k := range keys(mp) {
				add(k, in)
			}
		}
	}
	return ev, nil
}

// Changed is called after an import changes evidence, so priorities
// follow it.
func (m *Module) changed(ctx context.Context) {
	if m.Changed != nil {
		m.Changed(ctx)
	}
}
