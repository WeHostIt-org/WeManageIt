package firewall

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// The posture score says how well a Server's firewall is set up, from 0 to
// 100, as deductions a person can read and act on. It judges the setup,
// not the attacks: being attacked costs nothing. A Server whose firewall
// was never read has no score rather than a bad one.

// PostureReason is why points were taken off.
type PostureReason struct {
	// Kind is a fixed name; Text says it in a sentence.
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Points int    `json:"points"`
}

// ServerPosture is one Server's score.
type ServerPosture struct {
	EnvironmentID string          `json:"environmentId"`
	Server        string          `json:"server"`
	Score         int             `json:"score"`
	Reasons       []PostureReason `json:"reasons"`
}

// Posture is the score of the Servers a person may read: their average,
// lowest first.
type Posture struct {
	// Score is null when no Server could be scored.
	Score *int `json:"score"`
	// Unscored Servers were never read.
	Unscored int             `json:"unscored"`
	Servers  []ServerPosture `json:"servers"`
}

// postureInput is what a score is made from.
type postureInput struct {
	engines []agentprotocol.FirewallEngine
	// dropsRest is set when a rule drops or rejects all incoming traffic
	// left, whatever the default policy says.
	dropsRest         bool
	conflicts         int
	okAt              *time.Time
	drift             string
	high, medium, low int
}

// filtersIncoming reports whether an active engine drops or rejects
// incoming traffic nothing allows.
func filtersIncoming(engines []agentprotocol.FirewallEngine) bool {
	for _, e := range engines {
		if e.State != agentprotocol.FirewallOK || e.ID == agentprotocol.EngineDocker || e.ID == agentprotocol.EngineIp6tables {
			continue
		}
		for _, p := range e.Policies {
			if p.Direction != "in" {
				continue
			}
			switch policy := strings.ToLower(p.Policy); {
			case policy == "drop", policy == "reject", policy == "deny":
				return true
			case e.ID == agentprotocol.EngineFirewalld && (policy == "default" || policy == "%%reject%%"):
				return true // a zone's default target rejects what no rule allows
			}
		}
	}
	return false
}

func scorePosture(in postureInput, now time.Time) (int, []PostureReason) {
	reasons := []PostureReason{}
	take := func(kind, text string, points int) {
		reasons = append(reasons, PostureReason{kind, text, points})
	}
	if !in.dropsRest && !filtersIncoming(in.engines) {
		take("open_default", "Incoming traffic that no rule allows is let in", 30)
	}
	switch in.drift {
	case DriftMissing:
		take("missing", "WeManageIt's rules are missing from the Server", 15)
	case DriftDrifted:
		take("drifted", "The rules on the Server differ from its rule set", 10)
	}
	if in.conflicts > 0 {
		take("conflicts", counted(in.conflicts, "warning", "warnings")+" about firewall engines working against each other", 10)
	}
	if in.high > 0 {
		take("high_findings", counted(in.high, "open high exposure finding", "open high exposure findings"), min(in.high*15, 45))
	}
	if in.medium > 0 {
		take("medium_findings", counted(in.medium, "open medium exposure finding", "open medium exposure findings"), min(in.medium*5, 15))
	}
	if in.low > 0 {
		take("low_findings", counted(in.low, "open low exposure finding", "open low exposure findings"), min(in.low, 5))
	}
	if in.okAt == nil || now.Sub(*in.okAt) > 24*time.Hour {
		take("stale", "The firewall could not be read for a day", 10)
	}
	score := 100
	for _, r := range reasons {
		score -= r.Points
	}
	return max(score, 0), reasons
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa0(n) + " " + many
}

// posture scores Servers, lowest first.
func (m *Module) posture(ctx context.Context, envs []string) (Posture, error) {
	p := Posture{Servers: []ServerPosture{}}
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,f.engines,
 EXISTS(SELECT 1 FROM jsonb_array_elements(f.rules) r WHERE r->>'direction'='in' AND r->>'action' IN ('drop','reject') AND r->>'expressed'='true'
  AND NOT r ?| ARRAY['proto','source','destination','ports','sourcePorts','inInterface','state','set']),
 jsonb_array_length(f.conflicts),f.ok_at,COALESCE(b.drift,''),
 count(x.id) FILTER (WHERE x.severity='high'),count(x.id) FILTER (WHERE x.severity='medium'),count(x.id) FILTER (WHERE x.severity='low')
 FROM environments e LEFT JOIN fw_hosts f ON f.environment_id=e.id LEFT JOIN fw_ruleset_servers b ON b.environment_id=e.id
 LEFT JOIN sec_exposure_findings x ON x.environment_id=e.id AND x.status='open'
 WHERE e.id::text=ANY($1) GROUP BY e.id,e.name,f.engines,f.rules,f.conflicts,f.ok_at,b.drift`, envs)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	now, sum := m.now(), 0
	for rows.Next() {
		s, in := ServerPosture{}, postureInput{}
		var engines []byte
		var conflicts *int
		if err := rows.Scan(&s.EnvironmentID, &s.Server, &engines, &in.dropsRest, &conflicts, &in.okAt, &in.drift, &in.high, &in.medium, &in.low); err != nil {
			return p, err
		}
		if in.okAt == nil {
			p.Unscored++
			continue
		}
		_ = json.Unmarshal(engines, &in.engines)
		if conflicts != nil {
			in.conflicts = *conflicts
		}
		s.Score, s.Reasons = scorePosture(in, now)
		sum += s.Score
		p.Servers = append(p.Servers, s)
	}
	if n := len(p.Servers); n > 0 {
		avg := (sum + n/2) / n
		p.Score = &avg
	}
	slices.SortStableFunc(p.Servers, func(a, b ServerPosture) int {
		if a.Score != b.Score {
			return a.Score - b.Score
		}
		return strings.Compare(a.Server, b.Server)
	})
	return p, rows.Err()
}
