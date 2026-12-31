package flows

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// WeManageIt Event triggers start graph Flows when something happens in
// WeManageIt: an incident opens, an alert resolves, a Stack deploys. A
// Flow's triggers are read from its saved graph (cached by version); its
// runs act as whoever last saved it, who must still be an active
// administrator and able to read what the event is about.

// Event is something that happened in WeManageIt.
type Event struct {
	// Type is one of EventTypes, such as incident.triggered.
	Type string
	// WorkspaceID limits the event to a workspace's Flows; "" is any.
	WorkspaceID string
	// Kind and ID are what the event is about, for the owner's read
	// check (a permission kind such as stack or server; "" skips it).
	Kind, ID string
	// FlowID starts that Flow only; empty starts every Flow that listens.
	FlowID string
	// Data is the trigger's item.
	Data map[string]any
	// Tenant is the tenant the event belongs to. Unset, it is the tenant
	// of the context Fire is called with. Runs it starts belong to it.
	Tenant tenant.ID
}

// EventTypes are the events WeManageIt Event triggers start on, by group.
var EventTypes = []string{
	"incident.triggered", "incident.updated", "incident.acknowledged", "incident.investigating", "incident.mitigated",
	"incident.resolved", "incident.reopened", "incident.escalated", "incident.note_added",
	"alert.opened", "alert.escalated", "alert.resolved",
	"stack.deployed", "stack.pulled", "stack.failed",
	"procedure.succeeded", "procedure.failed",
	"runbook.completed", "runbook.failed", "runbook.abandoned",
	"approval.approved", "approval.rejected",
	"error.new", "error.returned",
	"work.issue.created", "work.issue.updated", "work.issue.transitioned", "work.issue.resolved", "work.issue.commented",
	"work.issue.sla_breached", "work.issue.linked", "work.issue.moved", "work.issue.deleted", "work.issue.work_logged", "work.issue.button",
	"work.sprint.started", "work.sprint.ended", "work.version.created", "work.version.released",
	"work.code.branch_created", "work.code.commit_pushed", "work.code.merge_request_opened", "work.code.merge_request_merged",
	"work.code.build_succeeded", "work.code.build_failed", "work.code.deployment_succeeded", "work.code.deployment_failed",
	"business.customer.added", "business.health.dropped", "business.customer.no_contact", "business.playbook.started",
}

// FlowOnlyEventTypes are the EventTypes that start Flows only and are
// never notification events. Work's events would reach every audience of
// a notification route, whoever may browse the issue, so a Flow (which
// checks that its owner may) is their only route out; personal Work
// notices go to one person through notify.Personal instead
// (docs/WORK.md#notifications). Every other EventType but alerts' is in
// the notification catalogue (TestNotifyInternalEvents).
//
// Errors' texts come from whoever holds the key of a public web page, and
// Errors sends its own alerts (docs/ERROR-TRACKING.md), so its events start
// Flows only too. Business's events name customers, whom not everyone may
// read about.
var FlowOnlyEventTypes = []string{
	"error.new", "error.returned",
	"work.issue.created", "work.issue.updated", "work.issue.transitioned", "work.issue.resolved", "work.issue.commented",
	"work.issue.sla_breached", "work.issue.linked", "work.issue.moved", "work.issue.deleted", "work.issue.work_logged", "work.issue.button",
	"work.sprint.started", "work.sprint.ended", "work.version.created", "work.version.released",
	"work.code.branch_created", "work.code.commit_pushed", "work.code.merge_request_opened", "work.code.merge_request_merged",
	"work.code.build_succeeded", "work.code.build_failed", "work.code.deployment_succeeded", "work.code.deployment_failed",
	"business.customer.added", "business.health.dropped", "business.customer.no_contact", "business.playbook.started",
}

// maxEventChain is how many Flow runs an event chain may pass through.
const maxEventChain = 5

type chainKey struct{}

// withChain marks what a run does as caused by it, so the events it
// causes carry the chain of Flows that led to them.
func withChain(ctx context.Context, flows []string) context.Context {
	return context.WithValue(ctx, chainKey{}, flows)
}

func chainOf(ctx context.Context) []string {
	c, _ := ctx.Value(chainKey{}).([]string)
	return c
}

// ChainOf is the chain of Flow runs that led to a call, for modules that
// start Flows themselves (Work transitions).
func ChainOf(ctx context.Context) []string { return slices.Clone(chainOf(ctx)) }

// WithChain carries a chain to a run another module starts in process:
// the run's own events and calls continue it (see run).
func WithChain(ctx context.Context, chain []string) context.Context {
	return withChain(ctx, slices.Clone(chain))
}

// eventTrigger is the WeManageIt Event trigger node.
type eventTrigger struct{}

func (eventTrigger) Spec() NodeSpec {
	return NodeSpec{Type: "trigger.wmi", Version: 1, Title: "WeManageIt Event", Group: "trigger", Trigger: true, Mode: "once", Docs: "flow-nodes/wemanageit-event.md",
		Description: "Starts the Flow when something happens in WeManageIt, with the event as one item. Runs act as whoever last saved the Flow.",
		Parameters: []ParamSpec{
			{Name: "events", Label: "Events", Type: "multiOptions", Options: EventTypes, Required: true},
			{Name: "severity", Label: "Severity at most", Type: "number", Description: "Incidents only: 1 is the most severe."},
			{Name: "match", Label: "Only when", Type: "object", Description: "Fields the event must have, such as stack or environment; * matches any ending."},
			{Name: "condition", Label: "Condition", Type: "expression", Description: "Starts only when this is true for the event's item."},
		}}
}
func (eventTrigger) Ports(*Node) ([]string, []string) { return nil, mainHandle }
func (eventTrigger) Check(n *Node, problem func(string, ...any)) {
	events := eventList(n)
	if len(events) == 0 {
		problem("choose the events that start the Flow")
	}
	for _, e := range events {
		if !slices.Contains(EventTypes, e) {
			problem("unknown event %q", e)
		}
	}
	if v, ok := n.Parameters["match"]; ok && v != nil {
		if _, isMap := v.(map[string]any); !isMap {
			problem("only when is a set of fields and values")
		}
	}
	if c := paramString(n, "condition"); c != "" {
		if err := graphExpressions.Check(c); err != nil {
			problem("condition: %v", err)
		}
	}
}
func (eventTrigger) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	return one(c.input0()), nil
}

func eventList(n *Node) []string {
	var out []string
	switch v := n.Parameters["events"].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// matches says whether an event starts a trigger node.
func (eventTrigger) matches(n *Node, e Event, item Item) bool {
	if n.Settings.Disabled || !slices.Contains(eventList(n), e.Type) {
		return false
	}
	if most, ok := num(n.Parameters["severity"]); ok && most > 0 {
		if s, ok := num(e.Data["severity"]); !ok || s > most {
			return false
		}
	}
	if m, ok := n.Parameters["match"].(map[string]any); ok {
		for k, want := range m {
			if !matchValue(str(want), str(e.Data[k])) {
				return false
			}
		}
	}
	if cond := paramString(n, "condition"); cond != "" {
		v, err := graphExpressions.Eval(cond, &ExprScope{Item: item, Input: []Item{item}, Budget: &ExprBudget{}})
		if err != nil || !truth(v) {
			return false
		}
	}
	return true
}

// matchValue matches a value exactly, or by prefix with a trailing *.
func matchValue(want, got string) bool {
	if p, ok := strings.CutSuffix(want, "*"); ok {
		return strings.HasPrefix(got, p)
	}
	return want == got
}

// --- Firing -------------------------------------------------------------

// eventFlow is a saved graph Flow's WeManageIt Event triggers.
type eventFlow struct {
	version int
	// tenant owns the Flow: it hears only its own tenant's events.
	tenant tenant.ID
	nodes  []Node
	// pluginEvents and polls are its plugin event and poll triggers.
	pluginEvents, polls []Node
	// listeners are its listener triggers (listeners.go).
	listeners []Node
	flow      Flow
	lastFire  time.Time
	fired     int
}

type eventIndex struct {
	mu    sync.Mutex
	flows map[string]*eventFlow
}

// Fire starts the Flows an event triggers. It returns how many runs it
// started; Flows it could not start are logged on Core's log.
func (m *Module) Fire(ctx context.Context, e Event) int {
	if !slices.Contains(EventTypes, e.Type) {
		return 0
	}
	chain := chainOf(ctx)
	if len(chain) >= maxEventChain {
		slog.WarnContext(ctx, "Flows: event not passed on: it comes from a chain of Flow runs", "event", e.Type, "chain_length", len(chain))
		return 0
	}
	ctx = context.WithoutCancel(ctx)
	// The event carries its tenant explicitly. Only that tenant's Flows
	// hear it, and the runs it starts are queued as that tenant (enqueueRun
	// sets the Flow's tenant, jobs records it on the execution).
	if !e.Tenant.Valid() {
		e.Tenant = tenant.Of(ctx)
	}
	ctx = tenant.With(ctx, e.Tenant)
	flows, err := m.eventFlows(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "Flows: reading WeManageIt Event triggers failed", "error", err)
		return 0
	}
	data := map[string]any{}
	for k, v := range e.Data {
		data[k] = v
	}
	data["event"], data["at"] = e.Type, time.Now().UTC().Format(time.RFC3339)
	item := Item{JSON: data}
	started := 0
	for _, ef := range flows {
		// A Flow hears only its own tenant's events (TN5).
		if ef.tenant != e.Tenant {
			continue
		}
		if e.FlowID != "" && ef.flow.ID != e.FlowID {
			continue
		}
		if e.WorkspaceID != "" && ef.flow.WorkspaceID != e.WorkspaceID {
			continue
		}
		if slices.Contains(chain, ef.flow.ID) {
			slog.WarnContext(ctx, "Flows: event not passed to Flow: a run of it caused the event", "event", e.Type, "flow", ef.flow.Name, "flow_id", ef.flow.ID)
			continue
		}
		for _, n := range ef.nodes {
			if !(eventTrigger{}).matches(&n, e, item) {
				continue
			}
			if !m.eventAllowed(ef.flow.ID) {
				slog.WarnContext(ctx, "Flows: event not passed to Flow: more than 20 events a second", "event", e.Type, "flow", ef.flow.Name, "flow_id", ef.flow.ID)
				break
			}
			if _, err := m.startOnEvent(ctx, ef.flow, n, e, data, chain); err != nil {
				slog.ErrorContext(ctx, "Flows: event did not start Flow", "event", e.Type, "flow", ef.flow.Name, "flow_id", ef.flow.ID, "error", err)
				continue
			}
			started++
			break
		}
	}
	return started
}

// eventAllowed limits each Flow to 20 events a second.
func (m *Module) eventAllowed(id string) bool {
	m.events.mu.Lock()
	defer m.events.mu.Unlock()
	ef := m.events.flows[id]
	if ef == nil {
		return false
	}
	if time.Since(ef.lastFire) > time.Second {
		ef.lastFire, ef.fired = time.Now(), 0
	}
	ef.fired++
	return ef.fired <= 20
}

// eventFlows are the saved graph Flows with WeManageIt Event triggers,
// reread when a Flow's version changes.
func (m *Module) eventFlows(ctx context.Context) ([]*eventFlow, error) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT id::text,version,tenant_id FROM flows WHERE kind=$1`, KindGraph)
	if err != nil {
		return nil, err
	}
	versions := map[string]int{}
	owners := map[string]tenant.ID{}
	for rows.Next() {
		var id string
		var v int
		var of tenant.ID
		if err := rows.Scan(&id, &v, &of); err != nil {
			rows.Close()
			return nil, err
		}
		versions[id], owners[id] = v, of
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	m.events.mu.Lock()
	if m.events.flows == nil {
		m.events.flows = map[string]*eventFlow{}
	}
	var stale []string
	for id := range m.events.flows {
		if _, ok := versions[id]; !ok {
			delete(m.events.flows, id)
		}
	}
	for id, v := range versions {
		if ef := m.events.flows[id]; ef == nil || ef.version != v {
			stale = append(stale, id)
		} else {
			ef.tenant = owners[id]
		}
	}
	m.events.mu.Unlock()
	for _, id := range stale {
		f, err := m.load(ctx, "", id)
		if err != nil || f.Graph == nil {
			continue
		}
		ef := &eventFlow{version: f.Version, flow: f, tenant: owners[id]}
		for _, n := range f.Graph.Nodes {
			if n.Settings.Disabled {
				continue
			}
			if n.Type == "trigger.wmi" {
				ef.nodes = append(ef.nodes, n)
			}
			if _, ok := nodeTypes[n.Type].(listenerNode); ok {
				ef.listeners = append(ef.listeners, n)
			}
			switch _, kind := pluginTriggerKind(&n); kind {
			case "event":
				ef.pluginEvents = append(ef.pluginEvents, n)
			case "poll":
				ef.polls = append(ef.polls, n)
			}
		}
		m.events.mu.Lock()
		if prev := m.events.flows[id]; prev != nil {
			ef.lastFire, ef.fired = prev.lastFire, prev.fired
		}
		m.events.flows[id] = ef
		m.events.mu.Unlock()
	}
	m.events.mu.Lock()
	defer m.events.mu.Unlock()
	out := make([]*eventFlow, 0, len(m.events.flows))
	for _, ef := range m.events.flows {
		if len(ef.nodes)+len(ef.pluginEvents)+len(ef.polls)+len(ef.listeners) > 0 {
			out = append(out, ef)
		}
	}
	slices.SortFunc(out, func(a, b *eventFlow) int { return strings.Compare(a.flow.ID, b.flow.ID) })
	return out, nil
}

// startOnEvent starts a run of f at trigger node n, as whoever last saved
// f, who needs run access to it.
func (m *Module) startOnEvent(ctx context.Context, f Flow, n Node, e Event, data map[string]any, chain []string) (string, error) {
	octx, u, err := m.runOwnerNamed(ctx, m.DB, f.UpdatedBy, f.ID)
	owner := ownRole(octx, u)
	if err != nil {
		m.blocked(ctx, platform.User{Username: f.UpdatedBy}, f.ID, "", n.Name+": "+err.Error())
		return "", fmt.Errorf("%s, who last saved it, can no longer run it; save it again", orName(f.UpdatedBy, "whoever saved it"))
	}
	if e.Kind != "" && e.ID != "" && m.WMI != nil && m.WMI.CanRead != nil && !m.WMI.CanRead(ctx, u.ID, e.Kind, e.ID) {
		return "", fmt.Errorf("%s may not read the %s the event is about", u.Username, e.Kind)
	}
	p, err := m.planFlow(ctx, f, nil, false)
	if err != nil {
		return "", err
	}
	if err := m.subFlowsAllowed(ctx, m.DB, owner, p); err != nil {
		m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
		return "", err
	}
	p.Input, p.Trigger = data, n.ID
	p.Chain = append(slices.Clone(chain), f.ID)
	ctx = platform.WithChangeOrigin(octx, platform.OriginAutomation)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if err := actions.CheckReviewed(ctx, tx, owner, m.editors(ctx, f, p)); err != nil {
		m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
		return "", err
	}
	j, err := m.enqueueRun(ctx, tx, u, f, p, "Flow: "+f.Name+" ("+e.Type+")")
	if err != nil {
		return "", err
	}
	m.started(ctx, tx, owner, f.ID, j.ID, n.Name)
	return j.ID, tx.Commit(ctx)
}
