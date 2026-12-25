package netquality

import (
	"cmp"
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/netmesh"
)

// host is a server as plans see it.
type host struct {
	id, name  string
	tags      []string
	agent     bool
	probes    bool
	addresses []string
	override  string
	peer      string
	echo      int
	problem   string
	version   int
	digest    string
	running   int
	planError string
	stretched bool
	pps       float64
	last      *time.Time
}

// hosts reads every server with what its agent said about its network.
func (m *Module) hosts(ctx context.Context) (map[string]*host, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,e.tags,a.id IS NOT NULL,COALESCE('network-probes'=ANY(a.options),false),COALESCE(h.addresses,'{}'),COALESCE(h.address_override,''),
 COALESCE(h.echo_port,0),COALESCE(h.problem,''),COALESCE(h.plan_version,0),COALESCE(h.plan_digest,''),COALESCE(h.running_plan,0),COALESCE(h.plan_error,''),COALESCE(h.stretched,false),
 COALESCE(h.packets_per_second,0),h.last_results
 FROM environments e LEFT JOIN agents a ON a.id=e.id AND NOT a.revoked AND a.approved LEFT JOIN netmesh_hosts h ON h.environment_id=e.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*host{}
	for rows.Next() {
		h := &host{}
		if err := rows.Scan(&h.id, &h.name, &h.tags, &h.agent, &h.probes, &h.addresses, &h.override, &h.echo, &h.problem, &h.version, &h.digest, &h.running, &h.planError, &h.stretched, &h.pps, &h.last); err != nil {
			return nil, err
		}
		out[h.id] = h
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if m.Agents.Peers != nil {
		peers := m.Agents.Peers(ctx)
		shared := map[string]int{}
		for _, a := range peers {
			shared[a]++
		}
		for id, s := range peers {
			// Servers behind one address are not told apart by it.
			if a, err := netip.ParseAddr(s); out[id] != nil && err == nil && netmesh.Refused(a) == "" && shared[s] == 1 {
				out[id].peer = s
			}
		}
	}
	return out, nil
}

// address is where a server is reached: the address an administrator set
// for it, else the one its agent connects to Core from. What an agent says
// its addresses are is only shown: a server that was broken into could name
// any, and the others would send to it.
func (h *host) address() string { return or(h.override, h.peer) }

func (g Group) has(h *host) bool {
	return slices.Contains(g.Members, h.id) || slices.ContainsFunc(g.Tags, func(t string) bool { return slices.Contains(h.tags, t) })
}

// row is a link as plans write it.
type row struct {
	ID         string `json:"id"`
	Group      string `json:"group_id"`
	Source     string `json:"source"`
	Target     string `json:"target,omitempty"`
	TargetName string `json:"target_name"`
	Address    string `json:"address"`
	Method     string `json:"method"`
	Port       int    `json:"port"`
	Interval   int    `json:"interval_s"`
	Count      int    `json:"count"`
	Problem    string `json:"problem"`
}

// plan is an agent's plan and the version it runs.
type plan struct {
	agentprotocol.NetMeshPlan
	running int
}

// Why a link is not measured.
const (
	noProbes  = "The source server's agent does not run network probes"
	noAddress = "The target server has no known address; set one under Servers"
	noEcho    = "The target server's agent does not answer UDP echoes"
	otherEcho = "The target server's agent answers UDP echoes on another port than the group's"
	tooMany   = "The source server already measures as many links as an agent takes"
)

// buildPlans decides who measures whom, brings the links up to date and
// returns every agent's plan.
func (m *Module) buildPlans(ctx context.Context) ([]plan, error) {
	settings, err := m.settings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	groups, err := m.groups(ctx, m.DB, `WHERE g.enabled`)
	if err != nil {
		return nil, err
	}
	hosts, err := m.hosts(ctx)
	if err != nil {
		return nil, err
	}
	rows := []row{}
	links := map[string][]agentprotocol.NetMeshLink{}
	echoes := map[string][]agentprotocol.NetMeshEcho{}
	possible := map[string]int{}
	for _, g := range groups {
		members := []string{}
		for id, h := range hosts {
			if g.has(h) {
				members = append(members, id)
			}
		}
		slices.Sort(members)
		var key []byte
		if g.Method == "udp" {
			if key, err = m.Vault.OpenBytesFor(sealPurpose, g.ID, g.echoKey); err != nil {
				return nil, err
			}
			for _, id := range members {
				if hosts[id].probes {
					echoes[id] = append(echoes[id], agentprotocol.NetMeshEcho{Group: g.ID, Key: key})
				}
			}
		}
		edges, n := groupEdges(g, members)
		possible[g.ID] = n
		for _, e := range edges {
			r := row{Group: g.ID, Source: e.source, Target: e.target, Method: g.Method, Port: g.Port, Interval: g.IntervalSeconds, Count: g.Count}
			if e.external != nil {
				r.ID, r.TargetName, r.Address = linkID(g.ID, e.source, "target:"+e.external.Name), e.external.Name, e.external.Address
				if g.Method == "udp" {
					// Nothing outside answers our echoes.
					r.Method, r.Port = "icmp", 0
				}
			} else {
				t := hosts[e.target]
				r.ID, r.Address = linkID(g.ID, e.source, e.target), t.address()
				switch {
				case r.Address == "":
					r.Problem = noAddress
				case g.Method == "udp" && (t.echo == 0 || !t.probes):
					r.Problem = noEcho
				case g.Method == "udp" && t.echo != g.Port:
					r.Problem = otherEcho
				}
			}
			switch {
			case !hosts[e.source].probes:
				r.Problem = noProbes
			case r.Problem == "" && len(links[e.source]) >= agentprotocol.NetMeshMaxLinks:
				r.Problem = tooMany
			}
			if r.Problem == "" {
				l := agentprotocol.NetMeshLink{ID: r.ID, Address: r.Address, Method: r.Method, Port: r.Port, Interval: r.Interval, Count: r.Count, Size: g.Size, TimeoutMs: g.TimeoutMs}
				if r.Method == "udp" {
					l.Group = g.ID
				}
				links[e.source] = append(links[e.source], l)
			}
			rows = append(rows, r)
		}
	}
	index := map[string]int{}
	for i, r := range rows {
		index[r.ID] = i
	}
	plans := []plan{}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	for id, h := range hosts {
		if !h.probes || (h.version == 0 && len(links[id]) == 0 && len(echoes[id]) == 0) {
			continue
		}
		list := links[id]
		slices.SortFunc(list, func(a, b agentprotocol.NetMeshLink) int { return cmp.Compare(a.ID, b.ID) })
		rates := make([]rate, len(list))
		for i, l := range list {
			rates[i] = rate{l.Interval, l.Count}
		}
		stretched, pps := fit(rates, settings.PacketsPerSecond), 0.0
		for i, r := range rates {
			list[i].Interval, list[i].Count = r.interval, r.count
			rows[index[list[i].ID]].Interval, rows[index[list[i].ID]].Count = r.interval, r.count
			pps += float64(r.count) / float64(r.interval)
		}
		echo := echoes[id]
		slices.SortFunc(echo, func(a, b agentprotocol.NetMeshEcho) int { return cmp.Compare(a.Group, b.Group) })
		p := plan{NetMeshPlan: agentprotocol.NetMeshPlan{Version: h.version, Agent: id, Links: list, Echo: echo}, running: h.running}
		p.Digest = agentprotocol.NetMeshDigest(p.NetMeshPlan)
		if p.Digest != h.digest || stretched != h.stretched || pps != h.pps {
			if err := tx.QueryRow(ctx, `INSERT INTO netmesh_hosts AS h(environment_id,plan_version,plan_digest,stretched,packets_per_second) VALUES($1,1,$2,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET plan_version=h.plan_version+CASE WHEN h.plan_digest<>$2 THEN 1 ELSE 0 END,plan_digest=$2,stretched=$3,packets_per_second=$4 RETURNING plan_version`,
				id, p.Digest, stretched, pps).Scan(&p.Version); err != nil {
				return nil, err
			}
		}
		plans = append(plans, p)
	}
	body, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	// A link that now goes elsewhere starts over; one that merely changed
	// its pace keeps its state.
	if _, err = tx.Exec(ctx, `INSERT INTO netmesh_links AS l(id,group_id,source,target,target_name,address,method,port,interval_s,count,problem)
 SELECT id,group_id,source,target,target_name,address,method,port,interval_s,count,problem
 FROM jsonb_to_recordset($1::jsonb) AS x(id uuid,group_id uuid,source uuid,target uuid,target_name text,address text,method text,port integer,interval_s integer,count integer,problem text)
 ON CONFLICT(id) DO UPDATE SET address=EXCLUDED.address,method=EXCLUDED.method,port=EXCLUDED.port,interval_s=EXCLUDED.interval_s,count=EXCLUDED.count,problem=EXCLUDED.problem,active=true,left_at=NULL,
 state=CASE WHEN l.active AND EXCLUDED.problem='' AND (l.address,l.method,l.port)=(EXCLUDED.address,EXCLUDED.method,EXCLUDED.port) THEN l.state ELSE 'unknown' END,
 since=CASE WHEN l.active AND EXCLUDED.problem='' AND (l.address,l.method,l.port)=(EXCLUDED.address,EXCLUDED.method,EXCLUDED.port) THEN l.since ELSE now() END,
 answered=l.answered AND (l.address,l.method,l.port)=(EXCLUDED.address,EXCLUDED.method,EXCLUDED.port),
 recent=CASE WHEN (l.address,l.method,l.port)=(EXCLUDED.address,EXCLUDED.method,EXCLUDED.port) THEN l.recent ELSE '[]' END,
 baseline_at=CASE WHEN (l.address,l.method,l.port)=(EXCLUDED.address,EXCLUDED.method,EXCLUDED.port) THEN l.baseline_at END
 WHERE NOT l.active OR (l.address,l.method,l.port,l.interval_s,l.count,l.problem) IS DISTINCT FROM (EXCLUDED.address,EXCLUDED.method,EXCLUDED.port,EXCLUDED.interval_s,EXCLUDED.count,EXCLUDED.problem)`, body); err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	if _, err = tx.Exec(ctx, `UPDATE netmesh_links SET active=false,left_at=now(),state='unknown',since=now(),error='',path_due='' WHERE active AND NOT (id=ANY($1::text[]::uuid[]))`, ids); err != nil {
		return nil, err
	}
	for id, n := range possible {
		if _, err = tx.Exec(ctx, `UPDATE netmesh_groups SET possible=$2 WHERE id=$1 AND possible<>$2`, id, n); err != nil {
			return nil, err
		}
	}
	return plans, tx.Commit(ctx)
}

// planRetry is the wait before a plan is sent again to an agent that does
// not run it.
const planRetry = 30 * time.Second

// sendPlans gives agents the plans they do not run yet.
func (m *Module) sendPlans(ctx context.Context, plans []plan) {
	if m.Agents.Call == nil {
		return
	}
	now := m.now()
	for _, p := range plans {
		if p.running == p.Version || now.Sub(m.sent[p.Agent]) < planRetry || (m.Agents.Online != nil && !m.Agents.Online(ctx, p.Agent)) {
			continue
		}
		if _, busy := m.sending.LoadOrStore(p.Agent, true); busy {
			continue
		}
		m.sent[p.Agent] = now
		m.jobs.Add(1)
		go func() {
			defer m.jobs.Done()
			defer m.sending.Delete(p.Agent)
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			body, err := json.Marshal(p.NetMeshPlan)
			var reply struct{ Version int }
			if err == nil {
				if body, err = m.Agents.Call(ctx, p.Agent, agentprotocol.NetMeshPlanTask, body); err == nil {
					err = json.Unmarshal(body, &reply)
				}
			}
			problem := ""
			if err != nil {
				problem = clip(err.Error(), 300)
			}
			_, _ = m.DB.Exec(ctx, `UPDATE netmesh_hosts SET running_plan=CASE WHEN $3='' THEN $2 ELSE running_plan END,plan_error=$3 WHERE environment_id=$1`, p.Agent, reply.Version, problem)
		}()
	}
}

// clip cuts text from an agent to a length, without control characters.
func clip(s string, n int) string {
	out := []rune{}
	for _, r := range s {
		if r >= ' ' && r != 0x7f && r != 0xfffd && len(out) < n {
			out = append(out, r)
		}
	}
	return string(out)
}
