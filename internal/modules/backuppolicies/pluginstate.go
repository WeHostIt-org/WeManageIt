package backuppolicies

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform/tenant"
)

// PluginCoverage is backup coverage as plugins with host backups.read see
// it (plugin API 17): per server and resource only the kind, name, status,
// policy names, when it was last copied and restore-tested, and a fixed
// reason code. Never a resource's detail (mount points, images), the
// paths left uncovered, an agent's error, what a copy holds, a
// repository's address or credentials, or keys.
type PluginCoverage struct {
	Servers    []PluginServerCoverage `json:"servers"`
	Totals     map[string]int         `json:"totals"`
	StaleHours int                    `json:"staleHours"`
	VerifyDays int                    `json:"verifyDays"`
}

// PluginServerCoverage is one server's resources; Error is a reason code
// ("inventory-unavailable") when its containers and volumes could not be
// listed.
type PluginServerCoverage struct {
	ID        string                  `json:"id"`
	Name      string                  `json:"name"`
	Error     string                  `json:"error,omitempty"`
	Resources []PluginCoveredResource `json:"resources"`
}

// PluginCoveredResource is one resource's protection. Reason is one of
// ReasonCodes, "" when protected.
type PluginCoveredResource struct {
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	Reason       string     `json:"reason"`
	Policies     []string   `json:"policies"`
	LastCopy     *time.Time `json:"lastCopy"`
	LastVerified *time.Time `json:"lastVerified"`
	// Of containers, and never sent: what AppBackups matches apps by.
	image, project string
	volumes        []string
}

// ReasonCodes are the reasons plugins are given.
var ReasonCodes = []string{"no-policy", "never-copied", "copy-stale", "not-restore-tested", "no-data", "mount-not-covered"}

// reasonCode turns a resource's judgement into a fixed code.
func reasonCode(r CoveredResource) string {
	switch {
	case r.Status == "protected":
		return ""
	case r.Kind == "container" && strings.HasPrefix(r.Reason, "Not backed up:"):
		return "mount-not-covered"
	case r.Status == "unprotected":
		return "no-policy"
	case r.Status == "stale" && r.LastCopy == nil:
		return "never-copied"
	case r.Status == "stale":
		return "copy-stale"
	case r.Status == "unverified":
		return "not-restore-tested"
	case r.Status == "stateless":
		return "no-data"
	}
	return ""
}

// trim is c as plugins see it.
func trim(c Coverage) PluginCoverage {
	out := PluginCoverage{Servers: []PluginServerCoverage{}, Totals: map[string]int{}, StaleHours: c.StaleHours, VerifyDays: c.VerifyDays}
	for _, s := range c.Servers {
		ps := PluginServerCoverage{ID: s.ID, Name: s.Name, Resources: []PluginCoveredResource{}}
		if s.Error != "" {
			ps.Error = "inventory-unavailable"
		}
		for _, r := range s.Resources {
			policies := r.Policies
			if policies == nil {
				policies = []string{}
			}
			pr := PluginCoveredResource{Kind: r.Kind, Name: r.Name, Status: r.Status, Reason: reasonCode(r),
				Policies: policies, LastCopy: r.LastCopy, LastVerified: r.LastVerified}
			if r.Kind == "container" {
				pr.image, pr.project, pr.volumes = r.Detail, r.Project, r.Volumes
			}
			ps.Resources = append(ps.Resources, pr)
			out.Totals[r.Status]++
		}
		out.Servers = append(out.Servers, ps)
	}
	return out
}

// pluginStateTTL is how long an answer for plugins is kept, so a plugin
// polling coverage does not read every server's inventory each time.
const pluginStateTTL = 5 * time.Minute

// maxPluginStates bounds the answers kept.
const maxPluginStates = 256

type pluginState struct {
	at  time.Time
	val PluginCoverage
}

var (
	pluginStatesMu sync.Mutex
	pluginStates   = map[string]pluginState{}
)

// CoverageOf is the backup coverage of the given servers (every server
// when none), judged against the report's default limits, for plugins
// with host backups.read (plugin API 17). Only the servers named are read,
// and an answer is kept for five minutes per tenant and list of servers.
func CoverageOf(ctx context.Context, m *Module, servers []string) (PluginCoverage, error) {
	only := slices.Clone(servers)
	slices.Sort(only)
	only = slices.Compact(only)
	t, _ := tenant.From(ctx)
	key := strconv.FormatInt(int64(t), 10) + "\x00" + strings.Join(only, ",")
	now := time.Now()
	pluginStatesMu.Lock()
	if e, ok := pluginStates[key]; ok && now.Sub(e.at) < pluginStateTTL {
		pluginStatesMu.Unlock()
		return e.val, nil
	}
	pluginStatesMu.Unlock()
	var filter []string
	if len(only) > 0 {
		filter = only
	}
	c, err := m.coverageOnly(ctx, 48, 30, filter)
	if err != nil {
		return PluginCoverage{}, err
	}
	out := trim(c)
	pluginStatesMu.Lock()
	defer pluginStatesMu.Unlock()
	if len(pluginStates) >= maxPluginStates {
		for k, e := range pluginStates {
			if now.Sub(e.at) >= pluginStateTTL || len(pluginStates) >= maxPluginStates {
				delete(pluginStates, k)
			}
		}
	}
	pluginStates[key] = pluginState{at: now, val: out}
	return out, nil
}
