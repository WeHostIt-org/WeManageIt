package jobs

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Waiting says why a pending execution has not started, and where to
// resolve it.
type Waiting struct {
	// Code is scheduled, parent, worker, dispatcher, paused, slots or next.
	Code   string `json:"code"`
	Reason string `json:"reason"`
	// Link is the page that resolves it, with its label.
	Link      string `json:"link,omitempty"`
	LinkLabel string `json:"linkLabel,omitempty"`
}

const (
	// Links are web app pages.
	settingsLink = "#Executions"
	workersLink  = "#Workers"
)

// Why says why pending execution j has not started.
func (m *Module) Why(ctx context.Context, j Job) Waiting {
	if j.RunAfter != nil && j.RunAfter.After(time.Now()) {
		return Waiting{Code: "scheduled", Reason: "It waits until " + j.RunAfter.UTC().Format("2006-01-02 15:04:05 UTC") + ": a newer request for the same work replaces it until then."}
	}
	if j.ParentID != "" {
		var state string
		var cancelled bool
		if m.DB.QueryRow(ctx, `SELECT state,cancel_requested FROM jobs WHERE id=$1`, j.ParentID).Scan(&state, &cancelled) == nil && (state != "running" || cancelled) {
			if cancelled && state == "running" {
				state = "being cancelled"
			}
			return Waiting{Code: "parent", Reason: "It starts only while its parent execution runs, and the parent is " + state + "."}
		}
	}
	s, err := m.Configuration(ctx)
	if err != nil {
		return Waiting{Code: "dispatcher", Reason: "The execution settings could not be read: " + err.Error(), Link: settingsLink, LinkLabel: "Execution settings"}
	}
	// Core runs every kind but Actions, and Actions with its own tags.
	if j.Kind == "action.run" && !slices.Contains(s.tags(), j.Tag) {
		return m.whyRemote(ctx, j.Tag)
	}
	if s.Paused {
		return Waiting{Code: "paused", Reason: "Executions are paused.", Link: settingsLink, LinkLabel: "Resume executions"}
	}
	if w, full := m.slots(ctx, j.Kind, s); full {
		return w
	}
	if w, full := m.tenantFull(ctx, j); full {
		return w
	}
	if problem, action := m.leading(m.stale()); problem != "" {
		return Waiting{Code: "dispatcher", Reason: "No dispatcher: " + problem + ". " + action + ".", Link: settingsLink, LinkLabel: "Dispatcher status"}
	}
	var ahead int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE state='pending' AND id<>$1 AND (priority>$2 OR (priority=$2 AND sequence<$3)) AND (run_after IS NULL OR run_after<=now())`, j.ID, j.Priority, j.Sequence).Scan(&ahead)
	if ahead > 0 {
		return Waiting{Code: "next", Reason: fmt.Sprintf("%d earlier executions are queued ahead of it; it starts when a slot frees.", ahead)}
	}
	return Waiting{Code: "next", Reason: "It is next and starts within a few seconds."}
}

// Waiting says why an execution of kind is not starting: executions are
// paused, or the slots it needs are taken, by which executions.
func (m *Module) Waiting(ctx context.Context, kind string) string {
	s, err := m.Configuration(ctx)
	switch {
	case err != nil:
		return "the execution settings could not be read."
	case s.Paused:
		return "executions are paused in Settings › Executions."
	}
	if w, full := m.slots(ctx, kind, s); full {
		return strings.ToLower(w.Reason[:1]) + w.Reason[1:]
	}
	if problem, _ := m.leading(m.stale()); problem != "" {
		return problem + "."
	}
	return "no execution slot was given to it; check that Core's execution worker is running (Settings › Executions)."
}

// tenantFull reports a Flow run whose tenant already runs as many Flows at
// once as it may.
func (m *Module) tenantFull(ctx context.Context, j Job) (Waiting, bool) {
	if j.Kind != "flow.run" || j.ParentID != "" || m.TenantFlowRuns == nil {
		return Waiting{}, false
	}
	var id, running int64
	if m.DB.QueryRow(ctx, `SELECT j.tenant_id,(SELECT count(*) FROM jobs r WHERE r.state='running' AND r.kind='flow.run' AND r.tenant_id=j.tenant_id) FROM jobs j WHERE j.id=$1`, j.ID).Scan(&id, &running) != nil {
		return Waiting{}, false
	}
	most, limited := m.TenantFlowRuns(ctx)[id]
	if !limited || running < most {
		return Waiting{}, false
	}
	return Waiting{Code: "slots", Reason: fmt.Sprintf("Its tenant may run %d Flows at once, and %d are running; it starts when one ends.", most, running)}, true
}

// stale is how long the dispatcher may go without looking for work.
func (m *Module) stale() time.Duration { return max(3*m.PollInterval, 15*time.Second) }

// slots reports whether every slot an execution of kind needs is taken,
// and by what: running executions and stopped handlers that still hold
// theirs.
func (m *Module) slots(ctx context.Context, kind string, s Settings) (Waiting, bool) {
	own := strings.Contains(ownSlots, "'"+kind+"'")
	query := `SELECT label FROM jobs WHERE state='running' AND NOT remote AND kind NOT IN (` + ownSlots + `) ORDER BY started_at`
	args := []any{}
	limit := s.Concurrency
	if own {
		query, args, limit = `SELECT label FROM jobs WHERE state='running' AND kind=$1 ORDER BY started_at`, []any{kind}, s.ownLimit(kind)
	}
	rows, err := m.DB.Query(ctx, query, args...)
	if err != nil {
		return Waiting{Code: "slots", Reason: "The running executions could not be read: " + err.Error()}, true
	}
	defer rows.Close()
	var labels []string
	for rows.Next() {
		var l string
		if rows.Scan(&l) == nil {
			labels = append(labels, "“"+l+"”")
		}
	}
	if !own {
		labels = append(labels, m.stuckHolding()...)
	}
	if len(labels) < limit {
		return Waiting{}, false
	}
	return Waiting{Code: "slots", Reason: fmt.Sprintf("All %d execution slots are taken by %s; see Settings › Executions.", limit, quoteAll(labels)), Link: settingsLink, LinkLabel: "Execution settings"}, true
}

// whyRemote says why an Action for a worker tag Core does not run waits.
func (m *Module) whyRemote(ctx context.Context, tag string) Waiting {
	name := "“" + tag + "”"
	if tag == "" {
		name = "untagged"
	}
	var exists bool
	if m.DB.QueryRow(ctx, `SELECT to_regclass('worker_groups') IS NOT NULL AND to_regclass('workers') IS NOT NULL`).Scan(&exists) != nil || !exists {
		return Waiting{Code: "worker", Reason: "It needs a worker group that runs " + name + " Actions, and none exists; Core does not run them.", Link: workersLink, LinkLabel: "Worker groups"}
	}
	rows, err := m.DB.Query(ctx, `SELECT g.name,count(w.id) FILTER (WHERE w.last_seen>now()-interval '60 seconds') FROM worker_groups g LEFT JOIN workers w ON w.group_name=g.name WHERE $1=ANY(g.tags) GROUP BY g.name ORDER BY g.name`, tag)
	if err != nil {
		return Waiting{Code: "worker", Reason: "The worker groups could not be read: " + err.Error(), Link: workersLink, LinkLabel: "Worker groups"}
	}
	defer rows.Close()
	var groups []string
	connected := 0
	for rows.Next() {
		var g string
		var n int
		if rows.Scan(&g, &n) == nil {
			groups = append(groups, "“"+g+"”")
			connected += n
		}
	}
	switch {
	case len(groups) == 0:
		return Waiting{Code: "worker", Reason: "It needs a worker group that runs " + name + " Actions, and none has that tag; Core does not run them.", Link: workersLink, LinkLabel: "Worker groups"}
	case connected == 0:
		return Waiting{Code: "worker", Reason: "It needs worker group " + quoteAll(groups) + ", and none of its workers is connected.", Link: workersLink, LinkLabel: "Worker groups"}
	}
	return Waiting{Code: "worker", Reason: fmt.Sprintf("It waits for a free worker in %s (%d connected).", quoteAll(groups), connected), Link: workersLink, LinkLabel: "Worker groups"}
}
