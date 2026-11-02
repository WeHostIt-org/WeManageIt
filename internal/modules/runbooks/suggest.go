package runbooks

import (
	"context"
	"net/http"
	"slices"
	"sort"

	"wemanageit/internal/platform"
)

// Suggestion is a Runbook offered for an incident, a Server or a Stack.
type Suggestion struct {
	RunbookID   string `json:"runbookId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Reason says why it is offered, such as "Alert type uptime.down".
	Reason string   `json:"reason"`
	Score  int      `json:"score"`
	Can    []string `json:"can"`
}

// Suggestions are the Runbooks offered somewhere, with that place's runs.
type Suggestions struct {
	Runbooks []Suggestion `json:"runbooks"`
	Runs     []Run        `json:"runs"`
}

// match is what a suggestion is for: kind:ref pairs, each with a score
// and a reason.
type match struct {
	kind, ref, reason string
	score             int
}

// Matches for an incident: its alert types rank first, then the Servers,
// Stacks and assets it names, then the tags of its Servers.
func incidentMatches(i IncidentRef, tags map[string][]string) []match {
	out := []match{}
	for _, t := range i.AlertTypes {
		out = append(out, match{"alert-type", t, "Alert type " + t, 3})
	}
	for _, r := range i.Resources {
		switch r[0] {
		case "server":
			out = append(out, match{"environment", r[1], "Server on this incident", 2})
		case "stack":
			out = append(out, match{"stack", r[1], "Stack on this incident", 2})
		}
	}
	for _, a := range i.Assets {
		out = append(out, match{"asset", a, "Asset on this incident", 2})
	}
	for _, e := range i.EnvironmentIDs {
		out = append(out, match{"environment", e, "Server on this incident", 2})
		for _, t := range tags[e] {
			out = append(out, match{"tag", t, "Tag " + t, 1})
		}
	}
	return out
}

// rank keeps each Runbook's best match, highest score first, then by name.
func rank(found []Suggestion) []Suggestion {
	best := map[string]Suggestion{}
	order := []string{}
	for _, s := range found {
		b, ok := best[s.RunbookID]
		if !ok {
			order = append(order, s.RunbookID)
		}
		if !ok || s.Score > b.Score {
			best[s.RunbookID] = s
		}
	}
	out := make([]Suggestion, 0, len(order))
	for _, id := range order {
		out = append(out, best[id])
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Score != out[b].Score {
			return out[a].Score > out[b].Score
		}
		return out[a].Name < out[b].Name
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

// For finds the published Runbooks u may read that match.
func (m *Module) find(ctx context.Context, u platform.User, matches []match) []Suggestion {
	found := []Suggestion{}
	for _, x := range matches {
		rows, err := m.DB.Query(ctx, `SELECT b.id::text,b.name,b.description FROM runbook_links l JOIN runbooks b ON b.id=l.runbook_id
 WHERE l.kind=$1 AND l.ref=$2 AND b.deleted_at IS NULL AND b.published_version>0`, x.kind, x.ref)
		if err != nil {
			continue
		}
		for rows.Next() {
			var s Suggestion
			if rows.Scan(&s.RunbookID, &s.Name, &s.Description) == nil {
				s.Reason, s.Score = x.reason, x.score
				found = append(found, s)
			}
		}
		rows.Close()
	}
	out := []Suggestion{}
	for _, s := range rank(found) {
		level := m.level(ctx, u, s.RunbookID)
		if level >= levelRead {
			s.Can = can(level)
			out = append(out, s)
		}
	}
	return out
}

func (m *Module) tags(ctx context.Context, ids []string) map[string][]string {
	out := map[string][]string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,tags FROM environments WHERE id::text=ANY($1)`, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var tags []string
		if rows.Scan(&id, &tags) == nil {
			out[id] = tags
		}
	}
	return out
}

// ForIncident suggests Runbooks for an incident.
func (m *Module) ForIncident(ctx context.Context, u platform.User, i IncidentRef) []Suggestion {
	return m.find(ctx, u, incidentMatches(i, m.tags(ctx, i.EnvironmentIDs)))
}

// Link is the address of the best Runbook for an incident, for
// notifications ("" when none matches).
func (m *Module) IncidentLink(ctx context.Context, i IncidentRef) (string, string) {
	found := []Suggestion{}
	for _, x := range incidentMatches(i, m.tags(ctx, i.EnvironmentIDs)) {
		var s Suggestion
		if m.DB.QueryRow(ctx, `SELECT b.id::text,b.name FROM runbook_links l JOIN runbooks b ON b.id=l.runbook_id WHERE l.kind=$1 AND l.ref=$2 AND b.deleted_at IS NULL AND b.published_version>0 ORDER BY b.name LIMIT 1`,
			x.kind, x.ref).Scan(&s.RunbookID, &s.Name) == nil {
			s.Score = x.score
			found = append(found, s)
		}
	}
	if list := rank(found); len(list) > 0 {
		return list[0].Name, "#runbook/" + list[0].RunbookID
	}
	return "", ""
}

// AlerterLink is the address of the best Runbook for an alert sent through
// an Alerter: one linked to the Alerter and the alert's type first, then
// to the type, then to the Alerter.
func (m *Module) AlerterLink(ctx context.Context, alerter, alertType string) (string, string) {
	var id, name string
	err := m.DB.QueryRow(ctx, `SELECT b.id::text,b.name FROM runbooks b WHERE b.deleted_at IS NULL AND b.published_version>0 AND
 (EXISTS(SELECT 1 FROM runbook_links l WHERE l.runbook_id=b.id AND l.kind='alerter' AND l.ref=$1) OR EXISTS(SELECT 1 FROM runbook_links l WHERE l.runbook_id=b.id AND l.kind='alert-type' AND l.ref=$2))
 ORDER BY (EXISTS(SELECT 1 FROM runbook_links l WHERE l.runbook_id=b.id AND l.kind='alerter' AND l.ref=$1))::int+(EXISTS(SELECT 1 FROM runbook_links l WHERE l.runbook_id=b.id AND l.kind='alert-type' AND l.ref=$2))::int*2 DESC,b.name LIMIT 1`,
		alerter, alertType).Scan(&id, &name)
	if err != nil {
		return "", ""
	}
	return name, "#runbook/" + id
}

func (m *Module) suggest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	q := r.URL.Query()
	out := Suggestions{Runbooks: []Suggestion{}, Runs: []Run{}}
	where, arg := "", ""
	switch {
	case q.Get("incident") != "":
		if m.Incident == nil {
			platform.JSON(w, 200, out)
			return
		}
		i, ok := m.Incident(r, q.Get("incident"))
		if !ok {
			platform.Error(w, 404, "Incident not found")
			return
		}
		out.Runbooks = m.ForIncident(ctx, u, i)
		where, arg = "r.incident_id::text=$1", i.ID
	case q.Get("stack") != "":
		s, err := m.subject(ctx, u, "stack", q.Get("stack"))
		if err != nil {
			platform.Error(w, 404, "Stack not found")
			return
		}
		matches := []match{{"stack", s.ID, "Linked to this Stack", 2}, {"environment", s.ServerID, "Linked to its Server", 1}}
		for _, t := range m.tags(ctx, []string{s.ServerID})[s.ServerID] {
			matches = append(matches, match{"tag", t, "Tag " + t, 1})
		}
		out.Runbooks = m.find(ctx, u, matches)
		where, arg = "r.subject_kind='stack' AND r.subject_id=$1", s.ID
	case q.Get("environment") != "":
		s, err := m.subject(ctx, u, "environment", q.Get("environment"))
		if err != nil {
			platform.Error(w, 404, "Server not found")
			return
		}
		matches := []match{{"environment", s.ID, "Linked to this Server", 2}}
		for _, t := range m.tags(ctx, []string{s.ID})[s.ID] {
			matches = append(matches, match{"tag", t, "Tag " + t, 1})
		}
		out.Runbooks = m.find(ctx, u, matches)
		where, arg = "(r.subject_server=$1)", s.ID
	default:
		platform.Error(w, 400, "Name an incident, stack or environment")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+runFrom+`WHERE NOT r.test AND `+where+` ORDER BY r.state='running' DESC,r.started_at DESC LIMIT 20`, arg)
	if err == nil {
		list := []Run{}
		for rows.Next() {
			if run, err := scanRun(rows); err == nil {
				list = append(list, run)
			}
		}
		rows.Close()
		for _, run := range list {
			if read, _, _ := m.runAccess(ctx, u, run); !read {
				continue
			}
			if steps, err := m.steps(ctx, m.DB, run.ID); err == nil {
				run.Progress = progress(run.Definition, steps)
			}
			run.Definition = nil
			if len(out.Runs) < 5 || slices.Contains([]string{"running"}, run.State) {
				out.Runs = append(out.Runs, run)
			}
		}
	}
	platform.JSON(w, 200, out)
}
