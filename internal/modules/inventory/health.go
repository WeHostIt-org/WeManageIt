package inventory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// Health is an asset's state with the reasons for it (§4.6).
type Health struct {
	ID      string         `json:"id"`
	State   string         `json:"state"`
	Reasons []HealthReason `json:"reasons"`
	// AtRisk: something it relies on is down. Unprotected and Unwatched:
	// criticality 1 or 2 without working backups or monitors.
	AtRisk      bool `json:"atRisk"`
	Unprotected bool `json:"unprotected"`
	Unwatched   bool `json:"unwatched"`
}

// HealthReason is one signal behind a state.
type HealthReason struct {
	Signal string `json:"signal"`
	Level  string `json:"level"`
	Text   string `json:"text"`
}

// rank orders states from worst.
var rank = map[string]int{"down": 4, "degraded": 3, "maintenance": 2, "ok": 1, "unknown": 0}

type healthCache struct {
	mu      sync.Mutex
	at      time.Time
	version int64
	byID    map[string]Health
}

// healthRefresh is how long health is reused (§6.5).
const healthRefresh = 15 * time.Second

// healthOf returns every asset's health, recomputed at most every 15
// seconds or when the inventory changed.
func (m *Module) healthOf(ctx context.Context, s *snapshot) map[string]Health {
	m.health.mu.Lock()
	defer m.health.mu.Unlock()
	if m.health.byID != nil && m.health.version == s.version && time.Since(m.health.at) < healthRefresh {
		return m.health.byID
	}
	m.health.byID = m.evaluate(ctx, s)
	m.health.at, m.health.version = time.Now(), s.version
	return m.health.byID
}

// InvalidateHealth makes the next read recompute health (alerts and
// monitor changes).
func (m *Module) InvalidateHealth() {
	m.health.mu.Lock()
	m.health.at = time.Time{}
	m.health.mu.Unlock()
}

func set(h *Health, state, signal, text string) {
	if rank[state] > rank[h.State] {
		h.State = state
	}
	level := map[string]string{"down": "critical", "degraded": "warning", "maintenance": "info", "ok": "info"}[state]
	if state != "ok" {
		h.Reasons = append(h.Reasons, HealthReason{Signal: signal, Level: level, Text: text})
	}
}

// evaluate computes health from the facts collectors keep and the
// signals other modules record (§6.5): open alerts, monitor states,
// maintenance, certificates, incidents and compliance findings.
func (m *Module) evaluate(ctx context.Context, s *snapshot) map[string]Health {
	out := map[string]Health{}
	for id, n := range s.nodes {
		if s.canon(id) != id {
			continue
		}
		h := Health{ID: id, State: "unknown", Reasons: []HealthReason{}}
		state, _ := n.facts["state"].(string)
		switch n.kind {
		case "server":
			switch state {
			case "online":
				set(&h, "ok", "agent", "")
			case "offline":
				set(&h, "down", "agent", "The server's agent has not checked in")
			case "unreachable":
				h.Reasons = append(h.Reasons, HealthReason{Signal: "engine", Level: "info", Text: "The engine could not be reached"})
			}
		case "container":
			switch state {
			case "running":
				if n.facts["health"] == "unhealthy" {
					set(&h, "down", "container", "The container is unhealthy")
				} else {
					set(&h, "ok", "container", "")
				}
			case "restarting", "paused":
				set(&h, "degraded", "container", "The container is "+state)
			case "exited", "dead":
				set(&h, "down", "container", "The container is "+state)
			case "created":
				set(&h, "degraded", "container", "The container was created but not started")
			}
		case "uptime-monitor":
			switch state {
			case "up":
				set(&h, "ok", "monitor", "")
			case "down":
				set(&h, "down", "monitor", "The monitor is down")
			case "pending":
				set(&h, "degraded", "monitor", "The monitor is pending")
			case "maintenance":
				set(&h, "maintenance", "monitor", "In maintenance")
			}
		case "swarm":
			switch n.facts["health"] {
			case "healthy":
				set(&h, "ok", "swarm", "")
			case "degraded":
				set(&h, "degraded", "swarm", "The Swarm is degraded")
			case "down":
				set(&h, "down", "swarm", "The Swarm is down")
			}
		case "k8s-object":
			if want, ok := num(n.facts["replicas"]); ok {
				ready, _ := num(n.facts["readyReplicas"])
				switch {
				case want == 0:
					set(&h, "ok", "kubernetes", "")
				case ready == 0:
					set(&h, "down", "kubernetes", "No replica is ready")
				case ready < want:
					set(&h, "degraded", "kubernetes", itoa(ready)+" of "+itoa(want)+" replicas are ready")
				default:
					set(&h, "ok", "kubernetes", "")
				}
			}
		case "proxmox-guest", "proxmox-node":
			switch state {
			case "running", "online":
				set(&h, "ok", "proxmox", "")
			case "stopped", "offline":
				if n.facts["template"] != true {
					set(&h, "down", "proxmox", "Proxmox reports it "+state)
				}
			}
		case "certificate":
			if after, ok := n.facts["notAfter"].(string); ok {
				if t, err := time.Parse(time.RFC3339, after); err == nil {
					switch left := time.Until(t); {
					case left < 0:
						set(&h, "down", "certificate", "The certificate expired")
					case left < 14*24*time.Hour:
						set(&h, "degraded", "certificate", "The certificate expires within 14 days")
					default:
						set(&h, "ok", "certificate", "")
					}
				}
			}
			if v, ok := n.facts["valid"].(bool); ok && !v {
				set(&h, "degraded", "certificate", "The certificate does not verify")
			}
		default:
			if n.source != "manual" {
				switch strings.ToLower(state) {
				case "ok", "up", "online", "running", "healthy", "connected", "active":
					set(&h, "ok", n.kind, "")
				case "down", "offline", "stopped", "disconnected", "failed", "error":
					set(&h, "down", n.kind, "Reported "+state)
				case "degraded", "warning", "upgrading", "pending":
					set(&h, "degraded", n.kind, "Reported "+state)
				case "maintenance":
					set(&h, "maintenance", n.kind, "In maintenance")
				}
			}
		}
		out[id] = h
	}
	// A stack and a Kubernetes namespace are as healthy as their parts.
	for id, n := range s.nodes {
		if s.canon(id) != id || (n.kind != "stack" && n.kind != "stack-service" && n.kind != "swarm-stack") {
			continue
		}
		h := out[id]
		total, bad := 0, 0
		for _, l := range s.in[id] {
			if l.typ != PartOf || s.nodes[l.other] == nil || s.nodes[l.other].kind != "container" {
				continue
			}
			total++
			if out[l.other].State == "down" {
				bad++
			}
		}
		switch {
		case total == 0:
		case bad == total:
			set(&h, "down", "containers", "Every container is down")
		case bad > 0:
			set(&h, "degraded", "containers", itoa(bad)+" of "+itoa(total)+" containers are down")
		default:
			set(&h, "ok", "containers", "")
		}
		out[id] = h
	}
	// Signals other modules keep.
	m.alertSignals(ctx, s, out)
	// Monitors: a down monitor puts what it watches down; maintenance too.
	for id := range out {
		h := out[id]
		for _, l := range s.out[id] {
			if l.typ != MonitoredBy {
				continue
			}
			mon := s.nodes[l.other]
			if mon == nil {
				continue
			}
			switch out[l.other].State {
			case "down":
				set(&h, "down", "monitor", "Monitor "+mon.name+" is down")
			case "maintenance":
				set(&h, "maintenance", "monitor", "Monitor "+mon.name+" is in maintenance")
			case "ok":
				if h.State == "unknown" {
					set(&h, "ok", "monitor", "")
				}
			}
		}
		out[id] = h
	}
	if m.Incidents != nil {
		ids := make([]string, 0, len(out))
		for id := range out {
			ids = append(ids, id)
		}
		for id, refs := range m.Incidents(ctx, ids) {
			if h, ok := out[id]; ok {
				for _, r := range refs {
					set(&h, "degraded", "incident", "Open incident "+r.Number+": "+r.Title)
				}
				out[id] = h
			}
		}
	}
	if m.Findings != nil {
		keys := make([]string, 0, len(out))
		for id := range out {
			keys = append(keys, s.nodes[id].key)
		}
		for key, f := range m.Findings(ctx, keys) {
			if id := s.byKey[key]; id != "" {
				if h, ok := out[s.canon(id)]; ok && (f.Critical > 0 || f.High > 0) {
					set(&h, "degraded", "compliance", itoa(f.Critical+f.High)+" critical or high compliance findings")
					out[s.canon(id)] = h
				}
			}
		}
	}
	// Markers.
	for id := range out {
		h := out[id]
		for _, l := range s.out[id] {
			if dependency[l.typ] && out[l.other].State == "down" {
				h.AtRisk = true
			}
		}
		if c := s.effCrit[id]; c > 0 && c <= 2 && protectable[s.nodes[id].kind] {
			backed, watched := false, false
			for _, l := range s.out[id] {
				if l.typ == BackedUpBy && out[l.other].State != "down" {
					backed = true
				}
				if l.typ == MonitoredBy && out[l.other].State != "down" {
					watched = true
				}
			}
			h.Unprotected, h.Unwatched = !backed, !watched
		}
		sort.SliceStable(h.Reasons, func(i, j int) bool {
			return rank[levelState(h.Reasons[i].Level)] > rank[levelState(h.Reasons[j].Level)]
		})
		out[id] = h
	}
	return out
}

// protectable kinds are the ones backups and monitors are expected for.
var protectable = map[string]bool{"server": true, "stack": true, "container": true, "volume": true, "proxmox-guest": true, "website": true, "domain": true, "service": true}

func levelState(level string) string {
	return map[string]string{"critical": "down", "warning": "degraded", "info": "maintenance"}[level]
}

func num(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	}
	return 0, false
}

// alertSignals applies open alerts and monitoring alerts (§4.6).
func (m *Module) alertSignals(ctx context.Context, s *snapshot, out map[string]Health) {
	apply := func(key, level, text string) {
		id := s.byKey[key]
		if id == "" {
			return
		}
		id = s.canon(id)
		h, ok := out[id]
		if !ok {
			return
		}
		state := "degraded"
		if level == "critical" {
			state = "down"
		}
		set(&h, state, "alert", text)
		out[id] = h
	}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(environment_id::text,''),COALESCE(resource_kind,''),COALESCE(resource_id,''),level,title FROM alerts WHERE resolved_at IS NULL AND level IN ('warning','critical') LIMIT 5000`)
	if err == nil {
		for rows.Next() {
			var env, kind, id, level, title string
			if rows.Scan(&env, &kind, &id, &level, &title) != nil {
				continue
			}
			switch {
			case kind != "" && id != "":
				k := kind
				if kind == "environment" || kind == "server" {
					k = "server"
				}
				apply(k+":"+id, level, title)
			case env != "":
				apply("server:"+env, level, title)
			}
		}
		rows.Close()
	}
	rows, err = m.DB.Query(ctx, `SELECT environment_id::text,resource,level FROM monitoring_alerts WHERE resolved_at IS NULL`)
	if err == nil {
		for rows.Next() {
			var env, resource, level string
			if rows.Scan(&env, &resource, &level) == nil {
				apply("server:"+env, level, "High "+resource+" use")
			}
		}
		rows.Close()
	}
}
