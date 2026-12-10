package observability

// Grafana notification policies and mute timings in a migration become
// this instance's policy tree and time intervals (notifypolicy.go).

import (
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/guard"
)

// grafanaRoute is a Grafana notification policy.
type grafanaRoute struct {
	Receiver            string            `json:"receiver"`
	ObjectMatchers      [][]string        `json:"object_matchers"`
	Matchers            []string          `json:"matchers"`
	Match               map[string]string `json:"match"`
	MatchRE             map[string]string `json:"match_re"`
	Continue            bool              `json:"continue"`
	MuteTimeIntervals   []string          `json:"mute_time_intervals"`
	ActiveTimeIntervals []string          `json:"active_time_intervals"`
	Routes              []grafanaRoute    `json:"routes"`
}

var legacyMatcher = regexp.MustCompile(`^\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*(=~|!~|!=|=)\s*"?(.*?)"?\s*$`)

// convertGrafanaPolicies turns a Grafana tree into a Policy. receivers maps
// contact point names to Alerter IDs; notes collect what did not carry.
func convertGrafanaPolicies(g grafanaRoute, receivers map[string][]string, notes *[]string) Policy {
	p := Policy{Matchers: []PolicyMatcher{}, Receivers: []string{}, Continue: g.Continue,
		MuteTimeIntervals: g.MuteTimeIntervals, ActiveTimeIntervals: g.ActiveTimeIntervals, Routes: []Policy{}}
	if p.MuteTimeIntervals == nil {
		p.MuteTimeIntervals = []string{}
	}
	if p.ActiveTimeIntervals == nil {
		p.ActiveTimeIntervals = []string{}
	}
	if g.Receiver != "" {
		if ids, ok := receivers[g.Receiver]; ok {
			p.Receivers = append(p.Receivers, ids...)
		} else {
			*notes = append(*notes, "notification policies: contact point "+g.Receiver+" was not migrated; its policies use their parent's Alerters")
		}
	}
	for _, om := range g.ObjectMatchers {
		if len(om) == 3 {
			p.Matchers = append(p.Matchers, PolicyMatcher{Label: om[0], Op: om[1], Value: om[2]})
		}
	}
	for _, s := range g.Matchers {
		if m := legacyMatcher.FindStringSubmatch(s); m != nil {
			p.Matchers = append(p.Matchers, PolicyMatcher{Label: m[1], Op: m[2], Value: m[3]})
		}
	}
	for k, v := range g.Match {
		p.Matchers = append(p.Matchers, PolicyMatcher{Label: k, Op: "=", Value: v})
	}
	for k, v := range g.MatchRE {
		p.Matchers = append(p.Matchers, PolicyMatcher{Label: k, Op: "=~", Value: v})
	}
	for _, c := range g.Routes {
		p.Routes = append(p.Routes, convertGrafanaPolicies(c, receivers, notes))
	}
	return p
}

// migratePolicies applies a plan's mute timings and policy tree. The tree
// is applied only when this instance has none.
func (m *Module) migratePolicies(r *http.Request, plan MigrationPlan, notes *[]string) (intervals int, policies bool) {
	ctx := r.Context()
	var timings []ProvisionInterval
	if len(plan.MuteTimings) > 0 {
		_ = json.Unmarshal(plan.MuteTimings, &timings)
	}
	names := map[string]bool{}
	if rows, err := m.DB.Query(ctx, `SELECT name FROM obs_time_intervals`); err == nil {
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				names[n] = true
			}
		}
		rows.Close()
	}
	for _, t := range timings {
		if names[t.Name] {
			*notes = append(*notes, "mute timing "+t.Name+": a time interval with this name exists; kept the existing one")
			continue
		}
		if msg := checkIntervalInput(TimeInterval{Name: t.Name, TimeIntervals: t.TimeIntervals}); msg != "" {
			*notes = append(*notes, "mute timing "+t.Name+": "+msg)
			continue
		}
		b, _ := json.Marshal(t.TimeIntervals)
		if _, err := m.DB.Exec(ctx, `INSERT INTO obs_time_intervals(id, name, intervals) VALUES($1,$2,$3)`, uuid.NewString(), t.Name, b); err != nil {
			*notes = append(*notes, "mute timing "+t.Name+": could not be saved")
			continue
		}
		names[t.Name] = true
		intervals++
	}
	if len(plan.Policies) == 0 || string(plan.Policies) == "null" {
		return intervals, false
	}
	var g grafanaRoute
	if json.Unmarshal(plan.Policies, &g) != nil {
		*notes = append(*notes, "notification policies: the Grafana tree could not be read")
		return intervals, false
	}
	tree, _, err := m.loadPolicies(ctx)
	if err != nil {
		return intervals, false
	}
	if tree.active() {
		*notes = append(*notes, "notification policies: this instance already has a policy tree; the Grafana tree is kept in the plan")
		return intervals, false
	}
	receivers := map[string][]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text, name FROM alerters`); err == nil {
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				receivers[name] = append(receivers[name], id)
			}
		}
		rows.Close()
	}
	root := convertGrafanaPolicies(g, receivers, notes)
	root.Matchers, root.MuteTimeIntervals, root.ActiveTimeIntervals = []PolicyMatcher{}, []string{}, []string{}
	count := 0
	if msg := checkPolicy(root, 0, names, &count); msg != "" {
		*notes = append(*notes, "notification policies: "+msg)
		return intervals, false
	}
	if err := m.storePolicies(ctx, root, -1, user(r).Username, ""); err != nil {
		*notes = append(*notes, "notification policies: could not be saved")
		return intervals, false
	}
	*notes = append(*notes, "notification policies: grouping and group timings are not carried; incident rules group alerts")
	return intervals, true
}

// MigrationSummary is one migration in the list.
type MigrationSummary struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	State     string    `json:"state"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (m *Module) listMigrations(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text, source_url, state, created_by, created_at, updated_at FROM obs_migrations ORDER BY created_at DESC LIMIT 50`)
	if err != nil {
		platform.Error(w, 500, "The migrations could not be read")
		return
	}
	defer rows.Close()
	out := []MigrationSummary{}
	for rows.Next() {
		var s MigrationSummary
		if rows.Scan(&s.ID, &s.Source, &s.State, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt) == nil {
			s.Source = guard.Scrub(s.Source)
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}
