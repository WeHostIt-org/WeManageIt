package flows

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Work automation rules are the graph Flows that start on Work events or
// use the Work Issue node: Work Settings and each project list them, with
// its triggers, last run and its own recent audit entries, and opens the
// Flow to change it.

// WorkRule is one Flow that automates Work.
type WorkRule struct {
	ID          string   `json:"id"`
	WorkspaceID string   `json:"workspaceId"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Events      []string `json:"events"`
	Scheduled   bool     `json:"scheduled"`
	Operations  []string `json:"operations"`
	// Projects are the project keys the rule names: what its triggers
	// match and where it creates issues. Empty: it names none, so it may
	// act in any project.
	Projects  []string        `json:"projects"`
	Disabled  bool            `json:"disabled"`
	UpdatedBy string          `json:"updatedBy"`
	UpdatedAt time.Time       `json:"updatedAt"`
	Audit     []WorkRuleAudit `json:"audit"`
}

// WorkRuleAudit is an audit entry about a rule's Flow.
type WorkRuleAudit struct {
	Action  string    `json:"action"`
	Actor   string    `json:"actor"`
	Outcome string    `json:"outcome"`
	At      time.Time `json:"at"`
}

// workRule reads what a Flow does with Work; ok is false when it does
// nothing with Work.
func workRule(f Flow) (WorkRule, bool) {
	r := WorkRule{ID: f.ID, WorkspaceID: f.WorkspaceID, Name: f.Name, Description: f.Description, UpdatedBy: f.UpdatedBy, UpdatedAt: f.UpdatedAt,
		Events: []string{}, Operations: []string{}, Projects: []string{}, Audit: []WorkRuleAudit{}}
	if f.Graph == nil {
		return r, false
	}
	// A key written out, not one an expression or a pattern gives.
	names := func(v any) {
		key := strings.ToUpper(strings.TrimSpace(str(v)))
		if key != "" && !strings.ContainsAny(key, "{*") && !slices.Contains(r.Projects, key) {
			r.Projects = append(r.Projects, key)
		}
	}
	triggers, enabled := 0, 0
	for _, n := range f.Graph.Nodes {
		switch n.Type {
		case "trigger.wmi":
			for _, e := range eventList(&n) {
				if strings.HasPrefix(e, "work.") && !slices.Contains(r.Events, e) {
					r.Events = append(r.Events, e)
				}
			}
			if match, ok := n.Parameters["match"].(map[string]any); ok {
				names(match["project"])
			}
		case "trigger.schedule":
			r.Scheduled = true
		case "wmi.work":
			if op := paramString(&n, "operation"); op != "" && !slices.Contains(r.Operations, op) {
				r.Operations = append(r.Operations, op)
			}
			names(n.Parameters["project"])
		}
		if nodeTypes[n.Type] != nil && nodeTypes[n.Type].Spec().Trigger {
			triggers++
			if !n.Settings.Disabled {
				enabled++
			}
		}
	}
	r.Disabled = triggers > 0 && enabled == 0
	return r, len(r.Events) > 0 || len(r.Operations) > 0
}

// workRules lists the Flows that automate Work: administrators only, as
// the Flows list is.
func (m *Module) workRules(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM flows WHERE kind=$1 ORDER BY lower(name) LIMIT 2000`, KindGraph)
	if err != nil {
		platform.Error(w, 500, "Could not load flows")
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []WorkRule{}
	for _, id := range ids {
		f, err := m.load(ctx, "", id)
		if err != nil {
			continue
		}
		rule, ok := workRule(f)
		if !ok {
			continue
		}
		ar, err := m.DB.Query(ctx, `SELECT action,actor,outcome,created_at FROM audit WHERE tenant_id=$1 AND resource=$2 AND action LIKE 'flow.%' ORDER BY id DESC LIMIT 5`,
			int64(tenant.Of(ctx)), f.ID)
		if err == nil {
			for ar.Next() {
				var a WorkRuleAudit
				if ar.Scan(&a.Action, &a.Actor, &a.Outcome, &a.At) == nil {
					rule.Audit = append(rule.Audit, a)
				}
			}
			ar.Close()
		}
		out = append(out, rule)
	}
	platform.JSON(w, 200, out)
}
