package firewall

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// The rules of several Servers side by side: which rule is on which of
// them, from what each Server's agent last read. Every engine's rules are
// compared, not only WeManageIt's.

const (
	maxCompared     = 100
	maxComparedRows = 5000
)

// ComparedServer is a Server in a comparison.
type ComparedServer struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	State       string     `json:"state"`
	Controlling string     `json:"controlling"`
	Rules       int        `json:"rules"`
	Truncated   bool       `json:"truncated"`
	CheckedAt   *time.Time `json:"checkedAt"`
}

// ComparedRule is a rule, or an engine's default, and the Servers it is on.
type ComparedRule struct {
	// Kind is rule or default.
	Kind string                     `json:"kind"`
	Rule agentprotocol.FirewallRule `json:"rule"`
	// Editable is set for WeManageIt's own rules; the others are read only.
	Editable bool `json:"editable"`
	// Generated is set for rules another program writes by itself, such as
	// Docker's, Fail2ban's or CrowdSec's, which rarely match across Servers.
	Generated bool     `json:"generated"`
	Servers   []string `json:"servers"`
	Same      bool     `json:"same"`
}

// RuleComparison is several Servers' rules side by side.
type RuleComparison struct {
	Servers   []ComparedServer `json:"servers"`
	Rows      []ComparedRule   `json:"rows"`
	Same      int              `json:"same"`
	Different int              `json:"different"`
	Truncated bool             `json:"truncated"`
}

// managedPlace reports whether a rule is in WeManageIt's own place.
func managedPlace(r agentprotocol.FirewallRule) bool {
	return r.Table == "wmi_managed" || strings.HasPrefix(r.Chain, "WMI-") || strings.HasPrefix(r.Comment, "wmi:")
}

func generatedRule(r agentprotocol.FirewallRule) bool {
	if r.Engine == agentprotocol.EngineDocker || r.Engine == agentprotocol.EngineCrowdSec {
		return true
	}
	chain := strings.ToLower(r.Chain)
	for _, p := range []string{"docker", "f2b-", "crowdsec", "kube-", "cali-", "libvirt", "ts-"} {
		if strings.HasPrefix(chain, p) && chain != "docker-user" {
			return true
		}
	}
	return strings.HasPrefix(r.Table, "f2b") || strings.HasPrefix(r.Table, "crowdsec")
}

// comparedKey is what makes two rules the same: everything they say, but
// not where they stand, what they counted or how the engine numbers them.
func comparedKey(r agentprotocol.FirewallRule) string {
	r.NativeID, r.Packets, r.Bytes, r.Members = "", 0, 0, nil
	if r.Expressed {
		r.Native = ""
	}
	raw, _ := json.Marshal(r)
	return string(raw)
}

// compare lines up the rules of Servers, in the order of servers.
func compare(servers []ComparedServer, rules map[string][]agentprotocol.FirewallRule, engines map[string][]agentprotocol.FirewallEngine) RuleComparison {
	out := RuleComparison{Servers: servers, Rows: []ComparedRule{}}
	at := map[string]int{}
	add := func(key, env string, row ComparedRule) {
		i, ok := at[key]
		if !ok {
			i = len(out.Rows)
			at[key] = i
			row.Servers = []string{}
			out.Rows = append(out.Rows, row)
		}
		if n := len(out.Rows[i].Servers); n == 0 || out.Rows[i].Servers[n-1] != env {
			out.Rows[i].Servers = append(out.Rows[i].Servers, env)
		}
	}
	readable := 0
	for _, s := range servers {
		if s.State != agentprotocol.FirewallOK {
			continue
		}
		readable++
		for _, e := range engines[s.ID] {
			for _, p := range e.Policies {
				r := agentprotocol.FirewallRule{Engine: e.ID, Chain: p.Scope, Direction: p.Direction, Action: p.Policy, Expressed: true}
				add("default "+comparedKey(r), s.ID, ComparedRule{Kind: "default", Rule: r})
			}
		}
		for _, r := range rules[s.ID] {
			key := comparedKey(r)
			r.Packets, r.Bytes, r.NativeID, r.Members = 0, 0, "", nil
			add("rule "+key, s.ID, ComparedRule{Kind: "rule", Rule: r, Editable: managedPlace(r), Generated: generatedRule(r)})
		}
	}
	for i := range out.Rows {
		out.Rows[i].Same = len(out.Rows[i].Servers) == readable
		if out.Rows[i].Same {
			out.Same++
		} else {
			out.Different++
		}
	}
	// What differs first; what programs write by themselves last.
	rank := func(r ComparedRule) int {
		n := 0
		if r.Same {
			n++
		}
		if r.Generated {
			n += 2
		}
		return n
	}
	sort.SliceStable(out.Rows, func(i, j int) bool { return rank(out.Rows[i]) < rank(out.Rows[j]) })
	if len(out.Rows) > maxComparedRows {
		out.Rows, out.Truncated = out.Rows[:maxComparedRows], true
	}
	return out
}

// compareRules answers ?servers=a,b,c or ?group=id: the Servers of them
// the caller may read.
func (m *Module) compareRules(w http.ResponseWriter, r *http.Request) {
	ctx, u, q := r.Context(), platform.CurrentUser(r), r.URL.Query()
	var ids []string
	if g := q.Get("group"); g != "" {
		groups, err := m.hostGroups(ctx)
		if err != nil {
			platform.Error(w, 500, "Could not read the groups")
			return
		}
		for _, one := range groups {
			if one.ID == g {
				ids = one.Servers
			}
		}
	} else {
		for _, id := range strings.Split(q.Get("servers"), ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	visible := m.visibleTo(ctx, u)
	may := []string{}
	for _, id := range uniq(ids) {
		if uuidLike(id) && visible(id) {
			may = append(may, id)
		}
	}
	if len(may) < 2 {
		platform.Error(w, 400, "Choose at least two Servers you may read")
		return
	}
	if len(may) > maxCompared {
		platform.Error(w, 400, "Compare at most 100 Servers at a time")
		return
	}
	out, err := m.comparison(ctx, may)
	if err != nil {
		platform.Error(w, 500, "Could not read the rules")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) comparison(ctx context.Context, ids []string) (RuleComparison, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,COALESCE(f.state,'pending'),COALESCE(f.controlling,''),COALESCE(f.truncated,false),f.checked_at,COALESCE(f.rules,'[]'),COALESCE(f.engines,'[]')
 FROM environments e LEFT JOIN fw_hosts f ON f.environment_id=e.id WHERE e.id::text = ANY($1) ORDER BY e.name`, ids)
	if err != nil {
		return RuleComparison{}, err
	}
	defer rows.Close()
	servers := []ComparedServer{}
	rules, engines := map[string][]agentprotocol.FirewallRule{}, map[string][]agentprotocol.FirewallEngine{}
	for rows.Next() {
		var s ComparedServer
		var rr, ee []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.State, &s.Controlling, &s.Truncated, &s.CheckedAt, &rr, &ee); err != nil {
			return RuleComparison{}, err
		}
		var list []agentprotocol.FirewallRule
		var eng []agentprotocol.FirewallEngine
		_ = json.Unmarshal(rr, &list)
		_ = json.Unmarshal(ee, &eng)
		s.Rules = len(list)
		servers = append(servers, s)
		rules[s.ID], engines[s.ID] = list, eng
	}
	if err := rows.Err(); err != nil {
		return RuleComparison{}, err
	}
	return compare(servers, rules, engines), nil
}
