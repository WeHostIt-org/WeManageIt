package databases

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/alerts"
)

// AlertRules are the starter alert rules: each is off until an
// administrator turns it on in Databases settings, and applies to every
// monitored instance of its engine. Alerts go through Core's Alerts and
// Alerters like any other (type database).
type AlertRules struct {
	// PostgreSQL.
	Connections        bool `json:"connections"`
	ConnectionsPercent int  `json:"connectionsPercent"`
	IdleTransaction    bool `json:"idleTransaction"`
	IdleTransactionMin int  `json:"idleTransactionMinutes"`
	Blocked            bool `json:"blocked"`
	BlockedMin         int  `json:"blockedMinutes"`
	Replication        bool `json:"replication"`
	ReplicationMB      int  `json:"replicationMegabytes"`
	XIDAge             bool `json:"xidAge"`
	XIDAgePercent      int  `json:"xidAgePercent"`
	// Valkey and Redis.
	Memory              bool `json:"memory"`
	MemoryPercent       int  `json:"memoryPercent"`
	RejectedWrites      bool `json:"rejectedWrites"`
	BlockedClients      bool `json:"blockedClients"`
	BlockedClientsCount int  `json:"blockedClientsCount"`
	ValkeyReplication   bool `json:"valkeyReplication"`
	ValkeyReplicationMB int  `json:"valkeyReplicationMegabytes"`
}

// DefaultAlertRules are the starter rules' thresholds, all off.
func DefaultAlertRules() AlertRules {
	return AlertRules{ConnectionsPercent: 80, IdleTransactionMin: 5, BlockedMin: 2, ReplicationMB: 100, XIDAgePercent: 50,
		MemoryPercent: 80, BlockedClientsCount: 1, ValkeyReplicationMB: 10}
}

// check validates the thresholds.
func (a AlertRules) check() string {
	switch {
	case a.ConnectionsPercent < 1 || a.ConnectionsPercent > 100, a.MemoryPercent < 1 || a.MemoryPercent > 100:
		return "Use a percentage from 1 to 100"
	case a.XIDAgePercent < 1 || a.XIDAgePercent > 95:
		return "Use a transaction ID age from 1 to 95 percent"
	case a.IdleTransactionMin < 1 || a.IdleTransactionMin > 1440, a.BlockedMin < 1 || a.BlockedMin > 1440:
		return "Use minutes from 1 to 1440"
	case a.ReplicationMB < 1 || a.ReplicationMB > 1<<20, a.ValkeyReplicationMB < 1 || a.ValkeyReplicationMB > 1<<20:
		return "Use a replication lag from 1 MB to 1 TB"
	case a.BlockedClientsCount < 1 || a.BlockedClientsCount > 100000:
		return "Use a number of blocked clients from 1 to 100000"
	}
	return ""
}

// AlertType is the alert type of database alerts.
const AlertType = alerts.Database

// finding is one rule's state for one sample: firing at a level, with
// what it saw.
type finding struct {
	rule, level, title, message string
	value, threshold            string
}

// evaluate applies the rules to one successful sample.
func evaluate(r AlertRules, engine string, s Sample) (firing []finding, rules []string) {
	g := s.Gauges
	mb := func(b float64) string { return fmt.Sprintf("%.1f MB", b/1e6) }
	pct := func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) }
	fire := func(rule, level, title, message, value, threshold string) {
		firing = append(firing, finding{rule: rule, level: level, title: title, message: message, value: value, threshold: threshold})
	}
	if engine == "postgres" {
		rules = []string{"connections", "idle-transaction", "blocked", "replication", "xid-age"}
		if used, ok := g["connections_used_ratio"]; ok && r.Connections {
			limit := float64(r.ConnectionsPercent) / 100
			switch {
			case used >= max(0.95, limit):
				fire("connections", "critical", "connections nearly all in use", "New connections will soon be refused.", pct(used), pct(limit))
			case used >= limit:
				fire("connections", "warning", "connections near the limit", "Connections are near max_connections.", pct(used), pct(limit))
			}
		}
		if age := g["oldest_idle_in_transaction_seconds"]; r.IdleTransaction && age >= float64(r.IdleTransactionMin*60) {
			fire("idle-transaction", "warning", "a session idle in a transaction", "An open transaction holds its locks and keeps vacuum from cleaning up.",
				fmt.Sprintf("%.0f min", age/60), fmt.Sprintf("%d min", r.IdleTransactionMin))
		}
		if wait := g["oldest_lock_wait_seconds"]; r.Blocked && wait >= float64(r.BlockedMin*60) {
			fire("blocked", "warning", "a session blocked by a lock", "A session has waited for a lock another session holds.",
				fmt.Sprintf("%.0f min", wait/60), fmt.Sprintf("%d min", r.BlockedMin))
		}
		if lag, ok := g["replication_lag_bytes"]; ok && r.Replication && lag >= float64(r.ReplicationMB)*1e6 {
			fire("replication", "warning", "a standby is behind", "A standby's replay is behind this primary.", mb(lag), fmt.Sprintf("%d MB", r.ReplicationMB))
		}
		if age, ok := g["xid_age_ratio"]; ok && r.XIDAge {
			limit := float64(r.XIDAgePercent) / 100
			switch {
			case age >= max(0.75, limit):
				fire("xid-age", "critical", "transaction IDs near wraparound", "PostgreSQL stops accepting writes before wraparound; vacuum must freeze old rows.", pct(age), pct(limit))
			case age >= limit:
				fire("xid-age", "warning", "transaction ID age high", "Vacuum is not freezing old rows fast enough.", pct(age), pct(limit))
			}
		}
		return firing, rules
	}
	rules = []string{"memory", "rejected-writes", "blocked-clients", "replication"}
	if used, ok := g["memory_used_ratio"]; ok && r.Memory {
		limit := float64(r.MemoryPercent) / 100
		policy := s.Info["maxmemory_policy"]
		why := "Once full it evicts keys by its policy (" + policy + ")."
		if policy == "noeviction" {
			why = "With noeviction a full server refuses writes."
		}
		switch {
		case used >= min(limit+0.1, 1):
			fire("memory", "critical", "memory nearly full", why, pct(used), pct(min(limit+0.1, 1)))
		case used >= limit:
			fire("memory", "warning", "memory filling up", why, pct(used), pct(limit))
		}
	}
	if r.RejectedWrites {
		oom, ev := s.Rates["oom_rejections"], s.Rates["evicted_keys"]
		switch {
		case oom != nil && *oom > 0:
			fire("rejected-writes", "critical", "writes refused, memory full", "The server refuses writes because maxmemory is reached.", fmt.Sprintf("%.1f/s", *oom), "0")
		case ev != nil && *ev > 0 && s.Info["maxmemory_policy"] == "noeviction":
			fire("rejected-writes", "critical", "keys evicted on a noeviction server", "Keys were evicted although the policy is noeviction.", fmt.Sprintf("%.1f/s", *ev), "0")
		}
	}
	if n := g["blocked_clients"]; r.BlockedClients && n >= float64(r.BlockedClientsCount) {
		fire("blocked-clients", "warning", "clients blocked", "Clients wait in blocking commands.", fmt.Sprintf("%.0f", n), fmt.Sprint(r.BlockedClientsCount))
	}
	if lag, ok := g["replication_lag_bytes"]; ok && r.ValkeyReplication && lag >= float64(r.ValkeyReplicationMB)*1e6 {
		fire("replication", "warning", "a replica is behind", "A replica's offset is behind this primary.", mb(lag), fmt.Sprintf("%d MB", r.ValkeyReplicationMB))
	}
	return firing, rules
}

// alerter raises and resolves database alerts. raised remembers the keys
// this Core opened (seeded from the open alerts), so a cleared condition
// resolves once.
type alerter struct {
	mu     sync.Mutex
	raised map[string]bool
	seeded bool
}

func alertKey(id, rule string) string { return "database:" + id + ":" + rule }

// alert applies the rules to a sample of an instance this Core samples in
// the background.
func (m *Module) alert(ctx context.Context, id string, tgt target, s Sample) {
	if m.Raise == nil || !s.OK {
		return
	}
	m.seedAlerts(ctx)
	firing, rules := evaluate(m.alertRules(), tgt.engine, s)
	now := map[string]finding{}
	for _, f := range firing {
		now[f.rule] = f
	}
	for _, rule := range rules {
		key := alertKey(id, rule)
		f, bad := now[rule]
		if !bad {
			m.resolveAlert(ctx, key, tgt.name+": cleared")
			continue
		}
		e := alerts.Event{Key: key, Type: AlertType, Level: f.level, EnvironmentID: tgt.environmentID, ResourceKind: "database", ResourceID: id,
			ResourceName: tgt.name, Title: tgt.name + ": " + f.title, Message: f.message + " Now " + f.value + ", threshold " + f.threshold + ".",
			Details: map[string]string{"database": tgt.name, "databaseId": id, "engine": tgt.engine, "rule": rule, "value": f.value, "threshold": f.threshold,
				"link": "#Databases?db=" + id}}
		if m.Raise(ctx, e) == nil {
			m.alerts.mu.Lock()
			m.alerts.raised[key] = true
			m.alerts.mu.Unlock()
		}
	}
}

func (m *Module) resolveAlert(ctx context.Context, key, message string) {
	m.alerts.mu.Lock()
	open := m.alerts.raised[key]
	m.alerts.mu.Unlock()
	if !open || m.Resolve == nil {
		return
	}
	if m.Resolve(ctx, key, message) == nil {
		m.alerts.mu.Lock()
		delete(m.alerts.raised, key)
		m.alerts.mu.Unlock()
	}
}

// seedAlerts learns the database alerts open before this Core started.
func (m *Module) seedAlerts(ctx context.Context) {
	m.alerts.mu.Lock()
	defer m.alerts.mu.Unlock()
	if m.alerts.raised == nil {
		m.alerts.raised = map[string]bool{}
	}
	if m.alerts.seeded || m.OpenAlerts == nil {
		return
	}
	keys, err := m.OpenAlerts(ctx, "database:")
	if err != nil {
		return
	}
	for _, k := range keys {
		m.alerts.raised[k] = true
	}
	m.alerts.seeded = true
}

// resolveGone resolves the alerts of instances no longer sampled in the
// background (removed, their login removed, or their container gone).
func (m *Module) resolveGone(ctx context.Context, sampled map[string]time.Duration) {
	m.seedAlerts(ctx)
	m.alerts.mu.Lock()
	var gone []string
	for k := range m.alerts.raised {
		parts := strings.SplitN(k, ":", 3)
		if len(parts) == 3 {
			if _, ok := sampled[parts[1]]; !ok {
				gone = append(gone, k)
			}
		}
	}
	m.alerts.mu.Unlock()
	for _, k := range gone {
		m.resolveAlert(ctx, k, "No longer monitored")
	}
}

func (m *Module) alertRules() AlertRules {
	if r := m.rules.Load(); r != nil {
		return *r
	}
	return DefaultAlertRules()
}
