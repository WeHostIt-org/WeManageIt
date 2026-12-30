package flows

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Plugin trigger nodes (plugin API 7) start Flows three ways:
//
//   - poll: the leader's RunPolls asks the service for new items every
//     few minutes, keeping each node's state in flow_plugin_polls;
//   - webhook: each node has its own URL, /hooks/plugin-nodes/<flow>/<node>,
//     with a secret Core keeps sealed in flow_plugin_hooks, which a
//     subscribe handler may register with the service;
//   - event: one of the plugin's API 4 events, fired through FirePlugin.
//
// Runs act as whoever last saved the Flow, as other triggers' do. A run
// starts with {pluginItems: [...]} as its input, which the trigger node
// turns back into items.

const schemaPluginTriggers = `
CREATE TABLE IF NOT EXISTS flow_plugin_polls (
 flow_id text NOT NULL, node_id text NOT NULL, state jsonb NOT NULL DEFAULT '{}', due_at timestamptz NOT NULL DEFAULT now(),
 last_at timestamptz, error text NOT NULL DEFAULT '', PRIMARY KEY (flow_id, node_id)
);
CREATE TABLE IF NOT EXISTS flow_plugin_hooks (
 flow_id text NOT NULL, node_id text NOT NULL, node_type text NOT NULL DEFAULT '', secret text NOT NULL,
 subscription jsonb, state text NOT NULL DEFAULT 'subscribe', error text NOT NULL DEFAULT '',
 parameters jsonb NOT NULL DEFAULT '{}', credentials jsonb NOT NULL DEFAULT '{}', owner text NOT NULL DEFAULT '',
 workspace_id text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (flow_id, node_id)
);
`

// pluginItemsKey is the run input that carries a plugin trigger's items.
const pluginItemsKey = "pluginItems"

// maxSeen is how many item keys a dedupe poll remembers.
const maxSeen = 10000

// pluginTrigger runs a plugin trigger node at the start of a run: the
// items its poll, webhook or event brought. A test run from the Builder,
// which brings none, polls once without keeping state.
func (r *graphRun) pluginTrigger(ctx context.Context, c *NodeCall, t apiNode) ([][]Item, error) {
	in := c.input0()
	if len(in) == 1 {
		if list, ok := in[0].JSON[pluginItemsKey].([]any); ok {
			return one(itemsOf(list)), nil
		}
	}
	if p := t.node.Trigger.Poll; p != nil && r.p.Test {
		items, _, err := r.poll(ctx, c, t, map[string]any{}, false)
		return one(items), err
	}
	return one(in), nil
}

// poll asks the service for items once: through a read handler, which
// gets {parameters, state, first} and returns {items, state}, or a
// declarative request whose new items dedupe or since pick out.
func (r *graphRun) poll(ctx context.Context, c *NodeCall, t apiNode, state map[string]any, first bool) ([]Item, map[string]any, error) {
	p := t.node.Trigger.Poll
	use, err := r.pluginUse(ctx, c, t, "read", "")
	if err != nil {
		return nil, state, err
	}
	params, err := c.Params()
	if err != nil {
		return nil, state, err
	}
	if p.Handler != "" {
		raw, err := r.m.Plugins.RunNode(ctx, use.access, p.Handler, map[string]any{"parameters": params, "state": state["handler"], "first": first,
			"credential": use.fields})
		if err != nil {
			return nil, state, err
		}
		var res struct {
			Items []handlerItem `json:"items"`
			State any           `json:"state"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, state, fmt.Errorf("%s returned something other than {items, state}", p.Handler)
		}
		got, err := handlerOutputs(mustJSON(map[string]any{"items": res.Items}))
		if err != nil {
			return nil, state, err
		}
		return got[0], map[string]any{"handler": res.State}, nil
	}
	resp := p.Response
	if resp == nil {
		resp = &pluginkit.Response{}
	}
	base := pluginkit.MergeRequests(t.node.Request, p.Request)
	vars := pluginVars(params, use.fields)
	vars["$state"] = state
	items, err := r.pluginPages(ctx, c, t, use, &base, t.node.Parameters, params, resp, vars, 0, false)
	if err != nil {
		return nil, state, err
	}
	next := map[string]any{}
	var fresh []Item
	switch {
	case p.Dedupe != "":
		seen, _ := state["seen"].([]any)
		known := map[string]bool{}
		for _, k := range seen {
			known[str(k)] = true
		}
		for _, it := range items {
			v, _ := lookup(it.JSON, p.Dedupe)
			k := str(v)
			if k == "" || known[k] {
				continue
			}
			known[k] = true
			seen = append(seen, k)
			fresh = append(fresh, it)
		}
		if len(seen) > maxSeen {
			seen = seen[len(seen)-maxSeen:]
		}
		next["seen"] = seen
	case p.Since != "":
		newest := str(state["since"])
		for _, it := range items {
			v, _ := lookup(it.JSON, p.Since)
			at := str(v)
			if at == "" || laterThan(newest, at) || at == str(state["since"]) {
				continue
			}
			if newest == "" || laterThan(at, newest) {
				newest = at
			}
			fresh = append(fresh, it)
		}
		next["since"] = newest
	default:
		fresh = items
	}
	if fresh == nil {
		fresh = []Item{}
	}
	return fresh, next, nil
}

// laterThan compares two timestamps: as RFC 3339 times, else as numbers
// or text.
func laterThan(a, b string) bool {
	ta, ea := time.Parse(time.RFC3339Nano, a)
	tb, eb := time.Parse(time.RFC3339Nano, b)
	if ea == nil && eb == nil {
		return ta.After(tb)
	}
	if na, ok := num(a); ok {
		if nb, ok := num(b); ok {
			return na > nb
		}
	}
	return a > b
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// --- Flows with plugin triggers ------------------------------------------

// pluginTriggerKind says how a node starts a Flow: poll, webhook or event
// ("" for none).
func pluginTriggerKind(n *Node) (apiNode, string) {
	switch t := typeOf(n.Type).(type) {
	case apiNode:
		switch tr := t.node.Trigger; {
		case tr == nil:
		case tr.Poll != nil:
			return t, "poll"
		case tr.Webhook != nil:
			return t, "webhook"
		case tr.Event != "":
			return t, "event"
		}
	case pluginEventsNode:
		return apiNode{}, "event"
	}
	return apiNode{}, ""
}

// RunPolls polls plugin poll triggers that are due and keeps webhook
// subscriptions in step, until ctx ends. The leader runs it.
func (m *Module) RunPolls(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		m.pollDue(ctx)
		m.syncSubscriptions(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// pollDue polls each saved Flow's poll triggers that are due.
func (m *Module) pollDue(ctx context.Context) {
	if m.Plugins == nil {
		return
	}
	flows, err := m.eventFlows(ctx)
	if err != nil {
		return
	}
	for _, ef := range flows {
		for _, n := range ef.polls {
			if ctx.Err() != nil {
				return
			}
			m.pollNode(ctx, ef.flow, n)
		}
	}
}

// pollNode polls one node if it is due: the first poll only notes what
// is there, later ones start a run with what is new.
func (m *Module) pollNode(ctx context.Context, f Flow, n Node) {
	t, kind := pluginTriggerKind(&n)
	if kind != "poll" {
		return
	}
	every := t.node.Trigger.Poll.Interval()
	if d, err := time.ParseDuration(paramString(&n, "every")); err == nil && d >= time.Minute && d <= 24*time.Hour {
		every = d
	}
	var raw []byte
	var last *time.Time
	err := m.DB.QueryRow(ctx, `INSERT INTO flow_plugin_polls (flow_id,node_id) VALUES ($1,$2) ON CONFLICT (flow_id,node_id) DO UPDATE SET flow_id=EXCLUDED.flow_id
 RETURNING state,last_at`, f.ID, n.ID).Scan(&raw, &last)
	if err != nil {
		return
	}
	// Claim the poll, so that a slow one is not started twice.
	tag, err := m.DB.Exec(ctx, `UPDATE flow_plugin_polls SET due_at=now()+$3::interval WHERE flow_id=$1 AND node_id=$2 AND due_at<=now()`,
		f.ID, n.ID, fmt.Sprintf("%d seconds", int(every.Seconds())))
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	state := map[string]any{}
	_ = json.Unmarshal(raw, &state)
	first := last == nil
	octx, u, err := m.runOwnerNamed(ctx, m.DB, f.UpdatedBy, f.ID)
	if err != nil {
		m.pollFailed(ctx, f, n, fmt.Errorf("%s, who last saved it, can no longer run it; save it again", orName(f.UpdatedBy, "whoever saved it")))
		return
	}
	run, err := m.exprRun(octx, f, f.Graph, "", u)
	if err != nil {
		return
	}
	run.p.Name = f.Name
	c := &NodeCall{r: run, Node: &n, Path: n.ID, creds: &nodeCreds{}}
	pctx, cancel := context.WithTimeout(octx, 2*time.Minute)
	items, next, err := run.poll(pctx, c, t, state, first)
	cancel()
	run.credentialsDone(ctx, c.creds, err)
	if err != nil {
		m.pollFailed(ctx, f, n, err)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE flow_plugin_polls SET state=$3,last_at=now(),error='' WHERE flow_id=$1 AND node_id=$2`, f.ID, n.ID, mustJSON(next))
	if first || len(items) == 0 {
		return
	}
	if len(items) > maxNodeItems {
		items = items[:maxNodeItems]
	}
	if err := m.startPluginRun(ctx, f, n, "poll", jsonOf(items)); err != nil {
		slog.ErrorContext(ctx, "Flows: trigger did not start Flow", "node", n.Name, "flow", f.Name, "flow_id", f.ID, "error", err)
	}
}

// pollFailed records why a poll failed, for the node's status.
func (m *Module) pollFailed(ctx context.Context, f Flow, n Node, err error) {
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	_, _ = m.DB.Exec(ctx, `UPDATE flow_plugin_polls SET error=$3,last_at=now() WHERE flow_id=$1 AND node_id=$2`, f.ID, n.ID, msg)
	slog.WarnContext(ctx, "Flows: polling failed", "node", n.Name, "flow", f.Name, "flow_id", f.ID, "error", msg)
}

// startPluginRun starts a run of f at a plugin trigger node with items, as
// whoever last saved f.
func (m *Module) startPluginRun(ctx context.Context, f Flow, n Node, how string, items []any) error {
	octx, u, err := m.runOwnerNamed(ctx, m.DB, f.UpdatedBy, f.ID)
	owner := ownRole(octx, u)
	if err != nil {
		m.blocked(ctx, platform.User{Username: f.UpdatedBy}, f.ID, "", n.Name+": "+err.Error())
		return fmt.Errorf("%s, who last saved it, can no longer run it; save it again", orName(f.UpdatedBy, "whoever saved it"))
	}
	p, err := m.planFlow(ctx, f, nil, false)
	if err != nil {
		return err
	}
	if err := m.subFlowsAllowed(ctx, m.DB, owner, p); err != nil {
		m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
		return err
	}
	p.Input, p.Trigger = map[string]any{pluginItemsKey: items}, n.ID
	p.Chain = append(slices.Clone(chainOf(ctx)), f.ID)
	ctx = platform.WithChangeOrigin(octx, platform.OriginAutomation)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := actions.CheckReviewed(ctx, tx, owner, m.editors(ctx, f, p)); err != nil {
		m.blocked(ctx, owner, f.ID, "", n.Name+": "+err.Error())
		return err
	}
	j, err := m.enqueueRun(ctx, tx, u, f, p, "Flow: "+f.Name+" ("+n.Name+", "+how+")")
	if err != nil {
		return err
	}
	m.started(ctx, tx, owner, f.ID, j.ID, n.Name)
	return tx.Commit(ctx)
}

// --- Events -------------------------------------------------------------

// FirePlugin starts the Flows a plugin's event triggers: API 7 event
// trigger nodes and API 4–6 plugins' event nodes. It returns how many
// runs it started.
func (m *Module) FirePlugin(ctx context.Context, plugin, connection, event string, data map[string]any) int {
	chain := chainOf(ctx)
	if len(chain) >= maxEventChain {
		return 0
	}
	ctx = context.WithoutCancel(ctx)
	flows, err := m.eventFlows(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "Flows: reading plugin event triggers failed", "error", err)
		return 0
	}
	item := Item{JSON: data}
	started := 0
	for _, ef := range flows {
		if slices.Contains(chain, ef.flow.ID) {
			continue
		}
		for _, n := range ef.pluginEvents {
			if !pluginEventMatches(&n, plugin, connection, event, item) {
				continue
			}
			if !m.eventAllowed(ef.flow.ID) {
				break
			}
			if err := m.startPluginRun(withChain(ctx, chain), ef.flow, n, "event", []any{data}); err != nil {
				slog.ErrorContext(ctx, "Flows: plugin event did not start Flow", "plugin", plugin, "event", event, "flow", ef.flow.Name, "flow_id", ef.flow.ID, "error", err)
				continue
			}
			started++
			break
		}
	}
	return started
}

// pluginEventMatches says whether a plugin event starts a node.
func pluginEventMatches(n *Node, plugin, connection, event string, item Item) bool {
	if n.Settings.Disabled {
		return false
	}
	p, _, _ := pluginkit.ParseNodeType(n.Type)
	if p != plugin {
		return false
	}
	switch t := typeOf(n.Type).(type) {
	case apiNode:
		if t.node.Trigger == nil || t.node.Trigger.Event != event {
			return false
		}
	case pluginEventsNode:
		if !slices.Contains(eventList(n), event) {
			return false
		}
	default:
		return false
	}
	if ref := credentialRef(n, "connection"); ref != "" && connection != "" && strings.TrimPrefix(ref, "connection:") != connection {
		return false
	}
	if cond := paramString(n, "condition"); cond != "" {
		v, err := graphExpressions.Eval(cond, &ExprScope{Item: item, Input: []Item{item}, Budget: &ExprBudget{}})
		if err != nil || !truth(v) {
			return false
		}
	}
	return true
}

// --- Webhooks -------------------------------------------------------------

// maxHookBody is the most a plugin webhook call may send.
const maxHookBody = 1 << 20

// hookURL is a webhook trigger node's address.
func (m *Module) hookURL(ctx context.Context, flowID, nodeID string) string {
	base := ""
	if m.Approvals != nil && m.Approvals.Base != nil {
		base = strings.TrimRight(m.Approvals.Base(ctx), "/")
	}
	return base + "/hooks/plugin-nodes/" + url.PathEscape(flowID) + "/" + url.PathEscape(nodeID)
}

func newHookSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// syncPluginHooks records a saved Flow's webhook trigger nodes in its save
// transaction: a new node gets a secret and is queued to subscribe, a
// changed one to subscribe again, and a removed one to unsubscribe. The
// leader's RunPolls does the subscribing.
func (m *Module) syncPluginHooks(ctx context.Context, tx pgx.Tx, f Flow, owner string) error {
	want := map[string]*Node{}
	if f.Kind == KindGraph && f.Graph != nil {
		for i := range f.Graph.Nodes {
			n := &f.Graph.Nodes[i]
			if _, kind := pluginTriggerKind(n); kind == "webhook" && !n.Settings.Disabled {
				want[n.ID] = n
			}
		}
	}
	rows, err := tx.Query(ctx, `SELECT node_id,parameters,credentials,state FROM flow_plugin_hooks WHERE flow_id=$1`, f.ID)
	if err != nil {
		return err
	}
	type have struct {
		params, creds []byte
		state         string
	}
	existing := map[string]have{}
	for rows.Next() {
		var id string
		var h have
		if rows.Scan(&id, &h.params, &h.creds, &h.state) == nil {
			existing[id] = h
		}
	}
	rows.Close()
	for id, n := range want {
		params, creds := mustJSON(n.Parameters), mustJSON(n.Credentials)
		h, ok := existing[id]
		switch {
		case !ok:
			_, err = tx.Exec(ctx, `INSERT INTO flow_plugin_hooks (flow_id,node_id,node_type,secret,parameters,credentials,owner,workspace_id)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, f.ID, id, n.Type, m.Vault.Seal(newHookSecret()), params, creds, owner, f.WorkspaceID)
		case h.state == "removed" || h.state == "unsubscribe" || string(h.params) != string(params) || string(h.creds) != string(creds):
			_, err = tx.Exec(ctx, `UPDATE flow_plugin_hooks SET node_type=$3,parameters=$4,credentials=$5,owner=$6,workspace_id=$7,state='subscribe',error='',updated_at=now()
 WHERE flow_id=$1 AND node_id=$2`, f.ID, id, n.Type, params, creds, owner, f.WorkspaceID)
		}
		if err != nil {
			return err
		}
	}
	for id, h := range existing {
		if want[id] == nil && h.state != "removed" {
			if _, err = tx.Exec(ctx, `UPDATE flow_plugin_hooks SET state='unsubscribe',updated_at=now() WHERE flow_id=$1 AND node_id=$2`, f.ID, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncSubscriptions runs the subscribe and unsubscribe handlers queued by
// saves.
func (m *Module) syncSubscriptions(ctx context.Context) {
	if m.Plugins == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT flow_id,node_id,node_type,secret,COALESCE(subscription,'null'),state,parameters,credentials,owner,workspace_id
 FROM flow_plugin_hooks WHERE state IN ('subscribe','unsubscribe') AND updated_at<now()-interval '1 second' ORDER BY updated_at LIMIT 20`)
	if err != nil {
		return
	}
	type job struct {
		flow, node, typ, secret, state, owner, workspace string
		sub, params, creds                               []byte
	}
	var jobs []job
	for rows.Next() {
		var j job
		if rows.Scan(&j.flow, &j.node, &j.typ, &j.secret, &j.sub, &j.state, &j.params, &j.creds, &j.owner, &j.workspace) == nil {
			jobs = append(jobs, j)
		}
	}
	rows.Close()
	for _, j := range jobs {
		n := Node{ID: j.node, Name: j.node, Type: j.typ}
		_ = json.Unmarshal(j.params, &n.Parameters)
		_ = json.Unmarshal(j.creds, &n.Credentials)
		t, kind := pluginTriggerKind(&n)
		if kind != "webhook" {
			// The plugin is gone or changed: there is nothing to call.
			next := map[string]string{"subscribe": "subscribe", "unsubscribe": "removed"}[j.state]
			_, _ = m.DB.Exec(ctx, `UPDATE flow_plugin_hooks SET state=$3,error=$4,updated_at=now() WHERE flow_id=$1 AND node_id=$2`, j.flow, j.node, next,
				"the plugin that adds this node is not installed")
			continue
		}
		calls := subscriptionCalls(j.state, j.sub, t.node.Trigger.Webhook)
		done := map[string]string{"subscribe": "subscribed", "unsubscribe": "removed"}[j.state]
		var err error
		if len(calls) > 0 {
			var secret string
			secret, err = m.Vault.Open(j.secret)
			for _, c := range calls {
				if err != nil {
					break
				}
				err = m.callSubscription(ctx, j.flow, j.workspace, j.owner, &n, t, c.handler, secret, j.sub, c.subscribe)
			}
		}
		if err != nil {
			msg := err.Error()
			if len(msg) > 500 {
				msg = msg[:500]
			}
			// Try again in a minute.
			_, _ = m.DB.Exec(ctx, `UPDATE flow_plugin_hooks SET error=$3,updated_at=now()+interval '1 minute' WHERE flow_id=$1 AND node_id=$2`, j.flow, j.node, msg)
			continue
		}
		_, _ = m.DB.Exec(ctx, `UPDATE flow_plugin_hooks SET state=$3,error='',updated_at=now() WHERE flow_id=$1 AND node_id=$2`, j.flow, j.node, done)
	}
}

// callSubscription runs a subscribe handler, which gets {url, secret,
// parameters} and returns what unsubscribe will need, or an unsubscribe
// handler, which gets {url, subscription, parameters}.
func (m *Module) callSubscription(ctx context.Context, flowID, workspace, ownerID string, n *Node, t apiNode, handler, secret string, sub []byte, subscribe bool) error {
	f, err := m.load(ctx, "", flowID)
	if err != nil {
		f = Flow{ID: flowID, WorkspaceID: workspace, Name: flowID}
	}
	var owner platform.User
	if m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, ownerID).Scan(&owner.ID, &owner.Username, &owner.Role) != nil {
		return errors.New("whoever saved the Flow is no longer active; save it again")
	}
	run, err := m.exprRun(ctx, f, &Graph{Nodes: []Node{*n}}, "", owner)
	if err != nil {
		return err
	}
	c := &NodeCall{r: run, Node: n, Path: n.ID, creds: &nodeCreds{}}
	defer run.credentialsDone(ctx, c.creds, nil)
	use, err := run.pluginUse(ctx, c, t, "write", "")
	if err != nil {
		return err
	}
	input := map[string]any{"url": m.hookURL(ctx, flowID, n.ID), "parameters": n.Parameters, "credential": use.fields}
	if subscribe {
		input["secret"] = secret
	} else {
		var s any
		_ = json.Unmarshal(sub, &s)
		input["subscription"] = s
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	raw, err := m.Plugins.RunNode(cctx, use.access, handler, input)
	if err != nil {
		return err
	}
	if subscribe {
		_, err = m.DB.Exec(ctx, `UPDATE flow_plugin_hooks SET subscription=$3 WHERE flow_id=$1 AND node_id=$2`, flowID, n.ID, []byte(raw))
	} else {
		// The registration is gone: a retry must not remove it again.
		_, err = m.DB.Exec(ctx, `UPDATE flow_plugin_hooks SET subscription=NULL WHERE flow_id=$1 AND node_id=$2`, flowID, n.ID)
	}
	return err
}

// subscriptionCall is one subscribe or unsubscribe handler to run.
type subscriptionCall struct {
	handler   string
	subscribe bool
}

// subscriptionCalls are the handlers a queued hook job runs, in order. A
// node that holds a subscription and subscribes again (saved with other
// settings or a Credential, or its secret rotated) unsubscribes first:
// services such as GitLab and Jira add a second webhook for the same
// address otherwise, and each event would start two runs.
func subscriptionCalls(state string, sub []byte, h *pluginkit.WebhookTrigger) []subscriptionCall {
	if h == nil {
		return nil
	}
	held := len(bytes.TrimSpace(sub)) > 0 && string(bytes.TrimSpace(sub)) != "null"
	var calls []subscriptionCall
	switch state {
	case "unsubscribe":
		if h.Unsubscribe != "" {
			calls = append(calls, subscriptionCall{h.Unsubscribe, false})
		}
	case "subscribe":
		if held && h.Unsubscribe != "" {
			calls = append(calls, subscriptionCall{h.Unsubscribe, false})
		}
		if h.Subscribe != "" {
			calls = append(calls, subscriptionCall{h.Subscribe, true})
		}
	}
	return calls
}

// pluginHook starts a run from a call to a webhook trigger node's URL,
// once the call is verified with the node's secret.
func (m *Module) pluginHook(w http.ResponseWriter, r *http.Request) {
	flowID, nodeID := r.PathValue("flow"), r.PathValue("node")
	var sealed, state string
	if len(flowID) > 64 || len(nodeID) > 64 || m.Plugins == nil ||
		m.DB.QueryRow(r.Context(), `SELECT secret,state FROM flow_plugin_hooks WHERE flow_id=$1 AND node_id=$2`, flowID, nodeID).Scan(&sealed, &state) != nil ||
		state == "unsubscribe" || state == "removed" {
		platform.Error(w, http.StatusNotFound, "Not found")
		return
	}
	f, err := m.load(r.Context(), "", flowID)
	if err != nil || f.Graph == nil {
		platform.Error(w, http.StatusNotFound, "Not found")
		return
	}
	var n *Node
	for i := range f.Graph.Nodes {
		if f.Graph.Nodes[i].ID == nodeID && !f.Graph.Nodes[i].Settings.Disabled {
			n = &f.Graph.Nodes[i]
		}
	}
	if n == nil {
		platform.Error(w, http.StatusNotFound, "Not found")
		return
	}
	t, kind := pluginTriggerKind(n)
	if kind != "webhook" {
		platform.Error(w, http.StatusNotFound, "Not found")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHookBody+1))
	if err != nil || len(body) > maxHookBody {
		platform.Error(w, http.StatusRequestEntityTooLarge, "Send at most 1 MiB")
		return
	}
	secret, err := m.Vault.Open(sealed)
	h := t.node.Trigger.Webhook
	if err != nil || !m.Plugins.VerifyNodeHook(*h, secret, r, body) {
		_ = platform.WriteAudit(r.Context(), m.DB, platform.AuditEntry{Actor: platform.ClientAddress(r), Action: "flow.hook.rejected",
			Resource: flowID + "/" + nodeID, Outcome: "denied: not signed with the node's secret"})
		platform.Error(w, http.StatusUnauthorized, "The call is not signed with this trigger's secret")
		return
	}
	payload := map[string]any{"method": r.Method, "query": queryOf(r.URL.Query()), "headers": headersOf(r.Header), "body": bodyOf(body, r.Header.Get("Content-Type"))}
	items := []any{payload["body"]}
	if list, ok := payload["body"].([]any); ok {
		items = list
	}
	if h.Handler != "" {
		got, err := m.hookItems(r.Context(), f, n, t, h.Handler, payload)
		if err != nil {
			platform.Error(w, http.StatusBadGateway, "The plugin could not read the call")
			slog.ErrorContext(r.Context(), "Flows: plugin could not read the webhook call", "node", n.Name, "flow", f.Name, "flow_id", f.ID, "request_id", platform.RequestID(r.Context()), "error", err)
			return
		}
		items = got
	}
	for i, it := range items {
		if _, ok := it.(map[string]any); !ok {
			items[i] = map[string]any{"value": it}
		}
	}
	if len(items) == 0 {
		platform.JSON(w, http.StatusOK, map[string]any{"started": false})
		return
	}
	if err := m.startPluginRun(context.WithoutCancel(r.Context()), f, *n, "webhook", items); err != nil {
		platform.Error(w, http.StatusConflict, "The Flow could not start")
		slog.ErrorContext(r.Context(), "Flows: trigger did not start Flow", "node", n.Name, "flow", f.Name, "flow_id", f.ID, "request_id", platform.RequestID(r.Context()), "error", err)
		return
	}
	platform.JSON(w, http.StatusAccepted, map[string]any{"started": true})
}

// hookItems has a webhook trigger's handler turn a call into items.
func (m *Module) hookItems(ctx context.Context, f Flow, n *Node, t apiNode, handler string, payload map[string]any) ([]any, error) {
	octx, u, err := m.runOwnerNamed(ctx, m.DB, f.UpdatedBy, f.ID)
	if err != nil {
		return nil, err
	}
	run, err := m.exprRun(octx, f, f.Graph, "", u)
	if err != nil {
		return nil, err
	}
	c := &NodeCall{r: run, Node: n, Path: n.ID, creds: &nodeCreds{}}
	defer run.credentialsDone(ctx, c.creds, nil)
	use, err := run.pluginUse(octx, c, t, "read", "")
	if err != nil {
		return nil, err
	}
	raw, err := m.Plugins.RunNode(octx, use.access, handler, map[string]any{"request": payload, "parameters": n.Parameters, "credential": use.fields})
	if err != nil {
		return nil, err
	}
	got, err := handlerOutputs(raw)
	if err != nil {
		return nil, err
	}
	return jsonOf(got[0]), nil
}

// HookInfo is a webhook trigger node's address and status, for the
// Builder.
type HookInfo struct {
	URL   string `json:"url"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Secret is shown once, when it is made again.
	Secret string `json:"secret,omitempty"`
}

// hookInfo shows a saved webhook trigger node's URL and subscription.
func (m *Module) hookInfo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ws := ""
	if !m.mayEdit(w, r, &ws, r.PathValue("id")) {
		return
	}
	var out HookInfo
	if m.DB.QueryRow(r.Context(), `SELECT state,error FROM flow_plugin_hooks WHERE flow_id=$1 AND node_id=$2`, r.PathValue("id"), r.PathValue("node")).Scan(&out.State, &out.Error) != nil {
		platform.Error(w, 404, "Save the Flow to give this trigger its URL")
		return
	}
	out.URL = m.hookURL(r.Context(), r.PathValue("id"), r.PathValue("node"))
	platform.JSON(w, 200, out)
}

// rotateHook makes a webhook trigger node's secret again and shows it,
// once; a subscribed node subscribes again with it.
func (m *Module) rotateHook(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ws := ""
	if !m.mayEdit(w, r, &ws, r.PathValue("id")) {
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	secret := newHookSecret()
	tag, err := m.DB.Exec(r.Context(), `UPDATE flow_plugin_hooks SET secret=$3,state=CASE WHEN state IN ('subscribed','subscribe') THEN 'subscribe' ELSE state END,updated_at=now()
 WHERE flow_id=$1 AND node_id=$2 AND state NOT IN ('unsubscribe','removed')`, r.PathValue("id"), r.PathValue("node"), m.Vault.Seal(secret))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Save the Flow to give this trigger its URL")
		return
	}
	platform.Audit(m.DB, r, "flow.hook.rotate", r.PathValue("id")+"/"+r.PathValue("node"), "success")
	var out HookInfo
	_ = m.DB.QueryRow(r.Context(), `SELECT state,error FROM flow_plugin_hooks WHERE flow_id=$1 AND node_id=$2`, r.PathValue("id"), r.PathValue("node")).Scan(&out.State, &out.Error)
	out.URL, out.Secret = m.hookURL(r.Context(), r.PathValue("id"), r.PathValue("node")), secret
	platform.JSON(w, 200, out)
}
