package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// The WeManageIt nodes. Infrastructure nodes (Run Procedure, Stack
// changes, Run Command on Server) run once for all their items, so one
// Approval covers them; the others run per item.

func init() {
	for _, t := range []NodeType{eventTrigger{}, notifyTrigger{}, procedureNode{}, stackNode{}, commandNode{}, incidentNode{}, pageNode{}, alertNode{},
		runbookNode{}, changeCheckNode{}, sloNode{}, readinessNode{}, observeNode{}, observeWriteNode{}, inventoryNode{}, workIssueNode{}} {
		registerNode(t)
	}
}

func withGate(params ...ParamSpec) []ParamSpec { return append(params, gateSpec...) }

func required(n *Node, problem func(string, ...any), name, what string) {
	if strings.TrimSpace(paramString(n, name)) == "" {
		problem("%s", what)
	}
}

// strList is a list parameter given as a list or comma-separated text.
func strList(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s := strings.TrimSpace(str(e)); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		for _, s := range x {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(x, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// toMap turns an API response into an item's JSON.
func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m == nil {
		return map[string]any{"result": v}
	}
	return m
}

// allParams are the node's parameters for each of its items.
func allParams(c *NodeCall) ([]map[string]any, error) {
	items := c.input0()
	out := make([]map[string]any, len(items))
	for i := range items {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		out[i] = p
	}
	return out, nil
}

// pairedTo marks items as coming from input item i.
func pairedTo(items []Item, i int) []Item {
	for k := range items {
		items[k].PairedItem = []Pair{{Item: i}}
	}
	return items
}

// --- Lookups --------------------------------------------------------------

type stackRef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	Version       int    `json:"version"`
}

type serverRef struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	Connection json.RawMessage `json:"connection,omitempty"`
}

// pickRef finds ref by ID or name among items, saying which when the name is
// ambiguous.
func pickRef[T any](what, ref string, items []T, id, name func(T) string) (T, error) {
	var zero T
	var named []T
	for _, it := range items {
		if id(it) == ref {
			return it, nil
		}
		if strings.EqualFold(name(it), ref) {
			named = append(named, it)
		}
	}
	switch len(named) {
	case 0:
		return zero, fmt.Errorf("no %s %s, or you may not see it", what, ref)
	case 1:
		return named[0], nil
	}
	return zero, fmt.Errorf("%d %ss are named %s; use its ID", len(named), what, ref)
}

func (r *graphRun) stacks(ctx context.Context, u platform.User) ([]stackRef, error) {
	var out []stackRef
	err := r.api(ctx, u, http.MethodGet, "/api/stacks", nil, &out)
	return out, err
}

func (r *graphRun) servers(ctx context.Context, u platform.User) ([]serverRef, error) {
	var out []serverRef
	err := r.api(ctx, u, http.MethodGet, "/api/environments", nil, &out)
	return out, err
}

// --- Run Procedure ----------------------------------------------------------

type procedureNode struct{}

func (procedureNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.procedure", Version: 1, Title: "Run Procedure", Group: "wmi", Mode: "once", Docs: "flow-nodes/run-procedure.md",
		Description: "Runs a Procedure and waits for it to finish; asks for an Approval on every run.",
		Parameters: withForcedGate(
			ParamSpec{Name: "procedure", Label: "Procedure", Type: "procedure", Required: true},
			ParamSpec{Name: "wait", Label: "Wait until it finishes", Type: "boolean", Default: true},
		)}
}
func (procedureNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (procedureNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "procedure", "choose the Procedure to run")
	checkGate(n, problem)
}

type procedureRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}

func (procedureNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	params, err := allParams(c)
	if err != nil {
		return nil, err
	}
	var all []procedureRef
	if err := r.api(ctx, u, http.MethodGet, "/api/procedures", nil, &all); err != nil {
		return nil, err
	}
	targets := make([]procedureRef, len(params))
	var ops []gateOp
	for i, p := range params {
		if targets[i], err = pickRef("Procedure", str(p["procedure"]), all, func(x procedureRef) string { return x.ID }, func(x procedureRef) string { return x.Name }); err != nil {
			return nil, err
		}
		label := "Run Procedure " + targets[i].Name
		ops = append(ops, gateOp{Label: label, Method: http.MethodPost, Path: pathOf("api", "procedures", targets[i].ID, "run"),
			Change: &changeCheck{Kind: "procedure.run", Resource: "procedure:" + targets[i].ID, Label: label}})
	}
	what := "Run Procedure " + targets[0].Name
	if len(targets) > 1 {
		what = fmt.Sprintf("Run %d Procedures", len(targets))
	}
	by, err := r.gate(ctx, c, u, what, ops)
	if err != nil {
		return nil, err
	}
	var out []Item
	for i, t := range targets {
		wait := true
		if v, ok := params[i]["wait"].(bool); ok {
			wait = v
		}
		res, err := r.op(ctx, c, i, func() (string, any, error) {
			var j jobs.Job
			if err := r.api(ctx, u, http.MethodPost, pathOf("api", "procedures", t.ID, "run"), map[string]any{"version": t.Version}, &j); err != nil {
				return "", nil, err
			}
			r.logf("%s: queued %s [%s].", c.Node.Name, j.Label, j.ID)
			return j.ID, map[string]any{"job": j.ID, "state": j.State, "label": j.Label}, nil
		}, followIf(ctx, wait, r, c))
		r.audit(ctx, c, u, "procedure.run", "procedure:"+t.ID, outcomeOf(err), by, map[string]any{"procedure": t.Name})
		if err != nil {
			return nil, err
		}
		m := toMap(res)
		m["procedure"] = map[string]any{"id": t.ID, "name": t.Name}
		out = append(out, pairedTo([]Item{{JSON: m}}, i)...)
	}
	return one(out), nil
}

// followIf follows a job to its end when wait is set.
func followIf(ctx context.Context, wait bool, r *graphRun, c *NodeCall) func(string) (any, error) {
	if !wait {
		return nil
	}
	return func(job string) (any, error) {
		out, err := r.followJob(ctx, c, job)
		return out, err
	}
}

func outcomeOf(err error) string {
	if err != nil {
		return "failure"
	}
	return "success"
}

// --- Stack ---------------------------------------------------------------

var stackOperations = []string{"deploy", "pull", "start", "stop", "down", "status"}

type stackNode struct{}

func (stackNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.stack", Version: 1, Title: "Stack", Group: "wmi", Mode: "once", Docs: "flow-nodes/stack.md",
		Description: "Deploys, pulls, starts, stops or takes down a Stack, or reads its status. Changes ask for an Approval on every run.",
		Parameters: withForcedGate(
			ParamSpec{Name: "operation", Label: "Operation", Type: "options", Options: stackOperations, Required: true, Default: "status"},
			ParamSpec{Name: "stack", Label: "Stack", Type: "stack", Required: true},
			ParamSpec{Name: "services", Label: "Services", Type: "list", Description: "Only these services; empty is all."},
			ParamSpec{Name: "pullFirst", Label: "Pull images first", Type: "boolean", Description: "Deploy only."},
			ParamSpec{Name: "wait", Label: "Wait until it finishes", Type: "boolean", Default: true},
		)}
}
func (stackNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (stackNode) Check(n *Node, problem func(string, ...any)) {
	op := paramString(n, "operation")
	if op != "" && !strings.Contains(op, "{{") && !slices.Contains(stackOperations, op) {
		problem("choose an operation: %s", strings.Join(stackOperations, ", "))
	}
	required(n, problem, "stack", "choose the Stack")
	if op != "status" {
		checkGate(n, problem)
	}
}

func (stackNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	params, err := allParams(c)
	if err != nil {
		return nil, err
	}
	all, err := r.stacks(ctx, u)
	if err != nil {
		return nil, err
	}
	type target struct {
		stack stackRef
		op    string
		body  map[string]any
	}
	targets := make([]target, len(params))
	var ops []gateOp
	for i, p := range params {
		op := str(p["operation"])
		if !slices.Contains(stackOperations, op) {
			return nil, fmt.Errorf("item %d: unknown operation %q", i, op)
		}
		s, err := pickRef("Stack", str(p["stack"]), all, func(x stackRef) string { return x.ID }, func(x stackRef) string { return x.Name })
		if err != nil {
			return nil, err
		}
		body := map[string]any{}
		if services := strList(p["services"]); len(services) > 0 {
			body["services"] = services
		}
		if pull, _ := p["pullFirst"].(bool); pull && op == "deploy" {
			body["pull"] = true
		}
		targets[i] = target{s, op, body}
		if op == "status" {
			continue
		}
		label := stackLabel(op, s.Name, body)
		ops = append(ops, gateOp{Label: label, Method: http.MethodPost, Path: pathOf("api", "stacks", s.ID, op),
			Change: &changeCheck{Kind: "compose." + op, Resource: "stack:" + s.ID, Label: label, Stacks: []string{s.ID}, Servers: nonEmpty(s.EnvironmentID)}})
	}
	var by approved
	if len(ops) > 0 {
		what := ops[0].Label
		if len(ops) > 1 {
			what = fmt.Sprintf("Change %d Stacks", len(ops))
		}
		if by, err = r.gate(ctx, c, u, what, ops); err != nil {
			return nil, err
		}
	}
	var statuses []map[string]any
	var out []Item
	for i, t := range targets {
		ref := map[string]any{"id": t.stack.ID, "name": t.stack.Name, "environmentId": t.stack.EnvironmentID}
		if t.op == "status" {
			if statuses == nil {
				if err := r.api(ctx, u, http.MethodGet, "/api/stacks/status", nil, &statuses); err != nil {
					return nil, err
				}
			}
			m := map[string]any{"stack": ref, "state": "unknown"}
			for _, s := range statuses {
				if str(s["id"]) == t.stack.ID {
					for k, v := range s {
						if k != "id" {
							m[k] = v
						}
					}
				}
			}
			var services any
			if err := r.api(ctx, u, http.MethodGet, pathOf("api", "stacks", t.stack.ID, "services"), nil, &services); err == nil {
				m["services"] = services
			}
			out = append(out, pairedTo([]Item{{JSON: m}}, i)...)
			continue
		}
		wait := true
		if v, ok := params[i]["wait"].(bool); ok {
			wait = v
		}
		res, err := r.op(ctx, c, i, func() (string, any, error) {
			var j jobs.Job
			if err := r.api(ctx, u, http.MethodPost, pathOf("api", "stacks", t.stack.ID, t.op), t.body, &j); err != nil {
				return "", nil, err
			}
			r.logf("%s: queued %s [%s].", c.Node.Name, j.Label, j.ID)
			return j.ID, map[string]any{"job": j.ID, "state": j.State, "label": j.Label}, nil
		}, followIf(ctx, wait, r, c))
		r.audit(ctx, c, u, "stack."+t.op, "stack:"+t.stack.ID, outcomeOf(err), by, map[string]any{"stack": t.stack.Name, "request": t.body})
		if err != nil {
			return nil, err
		}
		m := toMap(res)
		m["stack"], m["operation"] = ref, t.op
		out = append(out, pairedTo([]Item{{JSON: m}}, i)...)
	}
	return one(out), nil
}

func stackLabel(op, name string, body map[string]any) string {
	verb := map[string]string{"deploy": "Deploy", "pull": "Pull images for", "start": "Start", "stop": "Stop", "down": "Take down"}[op]
	s := verb + " Stack " + name
	if p, _ := body["pull"].(bool); p {
		s = "Pull images and deploy Stack " + name
	}
	if sv, ok := body["services"].([]string); ok {
		s += " (" + strings.Join(sv, ", ") + ")"
	}
	return s
}

func nonEmpty(s ...string) []string {
	var out []string
	for _, x := range s {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

// --- Run Command on Server ----------------------------------------------

type commandNode struct{}

func (commandNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.server.command", Version: 1, Title: "Run Command on Server", Group: "wmi", Mode: "once", Docs: "flow-nodes/run-command-on-server.md",
		Description: "Runs a one-line command on agent-managed Servers, through a terminal session; asks for an Approval on every run. One item per Server.",
		Parameters: withForcedGate(
			ParamSpec{Name: "servers", Label: "Servers", Type: "servers", Required: true},
			ParamSpec{Name: "command", Label: "Command", Type: "string", Required: true},
			ParamSpec{Name: "shell", Label: "Shell", Type: "string", Description: "Empty is the terminal settings' default."},
			ParamSpec{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: 60},
			ParamSpec{Name: "failOnError", Label: "Fail on a non-zero exit code", Type: "boolean", Default: true},
		)}
}
func (commandNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (commandNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "servers", "choose the Servers")
	cmd := paramString(n, "command")
	switch {
	case strings.TrimSpace(cmd) == "":
		problem("write the command")
	case strings.ContainsAny(cmd, "\r\n") && !strings.Contains(cmd, "{{"):
		problem("the command is one line")
	case len(cmd) > 4096:
		problem("a command is at most 4096 bytes")
	}
	if t := paramInt(n, "timeout", 60); t < 1 || t > 600 {
		problem("a command times out after 1 to 600 seconds")
	}
	checkGate(n, problem)
}

func (commandNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	params, err := allParams(c)
	if err != nil {
		return nil, err
	}
	all, err := r.servers(ctx, u)
	if err != nil {
		return nil, err
	}
	type target struct {
		item    int
		server  serverRef
		command string
	}
	var targets []target
	var ops []gateOp
	for i, p := range params {
		cmd := strings.TrimSpace(str(p["command"]))
		if cmd == "" || strings.ContainsAny(cmd, "\r\n") || len(cmd) > 4096 {
			return nil, fmt.Errorf("item %d: the command is one line of at most 4096 bytes", i)
		}
		refs := strList(p["servers"])
		if len(refs) == 0 {
			return nil, fmt.Errorf("item %d: choose the Servers", i)
		}
		for _, ref := range refs {
			s, err := pickRef("Server", ref, all, func(x serverRef) string { return x.ID }, func(x serverRef) string { return x.Name })
			if err != nil {
				return nil, err
			}
			targets = append(targets, target{i, s, cmd})
			label := fmt.Sprintf("Run `%s` on Server %s", cmd, s.Name)
			ops = append(ops, gateOp{Label: label, Method: http.MethodPost, Path: "/api/terminals",
				Change: &changeCheck{Kind: "server.command", Class: "automation", Resource: "server:" + s.ID, Label: label, Servers: []string{s.ID}}})
		}
	}
	if len(targets) > 64 {
		return nil, errors.New("run a command on at most 64 Servers at once")
	}
	what := ops[0].Label
	if len(ops) > 1 {
		what = fmt.Sprintf("Run commands on %d Servers", len(ops))
	}
	by, err := r.gate(ctx, c, u, what, ops)
	if err != nil {
		return nil, err
	}
	var out []Item
	for k, t := range targets {
		p := params[t.item]
		timeout := 60
		if f, ok := num(p["timeout"]); ok {
			timeout = min(max(int(f), 1), 600)
		}
		res, err := r.op(ctx, c, k, func() (string, any, error) {
			res, err := r.command(ctx, c, u, t.server, str(p["shell"]), t.command, timeout)
			return "", res, err
		}, nil)
		r.audit(ctx, c, u, "server.command", "server:"+t.server.ID, outcomeOf(err), by, map[string]any{"server": t.server.Name, "command": t.command})
		if err != nil {
			return nil, err
		}
		m := toMap(res)
		fail, set := p["failOnError"].(bool)
		if !set {
			fail = true
		}
		if code, ok := num(m["exitCode"]); fail && ok && code != 0 {
			return nil, fmt.Errorf("the command exited with %g on Server %s", code, t.server.Name)
		}
		if timedOut, _ := m["timedOut"].(bool); fail && timedOut {
			return nil, fmt.Errorf("the command timed out on Server %s", t.server.Name)
		}
		out = append(out, pairedTo([]Item{{JSON: m}}, t.item)...)
	}
	return one(out), nil
}

// command runs one command on a Server in a terminal session of its own,
// closed afterwards.
func (r *graphRun) command(ctx context.Context, c *NodeCall, u platform.User, s serverRef, shell, command string, timeout int) (map[string]any, error) {
	var term struct {
		ID string `json:"id"`
	}
	in := map[string]any{"environmentId": s.ID, "target": "server", "name": "Flow " + r.p.Name + ": " + c.Node.Name}
	if shell != "" {
		in["shell"] = shell
	}
	if err := r.api(ctx, u, http.MethodPost, "/api/terminals", in, &term); err != nil {
		return nil, fmt.Errorf("Server %s: %w", s.Name, err)
	}
	defer func() {
		_ = r.api(context.WithoutCancel(ctx), u, http.MethodDelete, pathOf("api", "terminals", term.ID), nil, nil)
	}()
	var res struct {
		Output   string `json:"output"`
		ExitCode *int   `json:"exitCode"`
		TimedOut bool   `json:"timedOut"`
	}
	r.logf("%s: running a command on Server %s.", c.Node.Name, s.Name)
	if err := r.api(ctx, u, http.MethodPost, pathOf("api", "terminals", term.ID, "execute"), map[string]any{"command": command, "timeoutSeconds": timeout}, &res); err != nil {
		return nil, fmt.Errorf("Server %s: %w", s.Name, err)
	}
	return map[string]any{"server": map[string]any{"id": s.ID, "name": s.Name}, "command": command,
		"exitCode": res.ExitCode, "output": logTail(res.Output, 256<<10), "timedOut": res.TimedOut}, nil
}

// --- Incident ------------------------------------------------------------

var incidentOperations = []string{"create", "update", "acknowledge", "investigate", "mitigate", "resolve", "reopen", "get", "list"}

type incidentNode struct{}

func (incidentNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.incident", Version: 1, Title: "Incident", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/incident.md",
		Description: "Creates, updates, moves along, reads or lists incidents.",
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: incidentOperations, Required: true, Default: "create"},
			{Name: "incident", Label: "Incident", Type: "string", Description: "ID, number or INC-142; not for create or list."},
			{Name: "title", Label: "Title", Type: "string"},
			{Name: "summary", Label: "Summary", Type: "markdown"},
			{Name: "severity", Label: "Severity", Type: "number", Description: "1 (most severe) to 4."},
			{Name: "resources", Label: "Affected resources", Type: "object", Description: "A list of {kind, id, name}."},
			{Name: "assetIds", Label: "Inventory assets", Type: "list"},
			{Name: "message", Label: "Message", Type: "string", Description: "For acknowledge, investigate, mitigate, resolve and reopen."},
			{Name: "state", Label: "State", Type: "options", Options: []string{"open", "resolved", "all"}, Description: "For list."},
			{Name: "search", Label: "Search", Type: "string", Description: "For list: title or INC-n."},
			{Name: "limit", Label: "Limit", Type: "number", Default: 50, Description: "For list, up to 200."},
		}}
}
func (incidentNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (incidentNode) Check(n *Node, problem func(string, ...any)) {
	op := paramString(n, "operation")
	if !strings.Contains(op, "{{") && !slices.Contains(incidentOperations, op) {
		problem("choose an operation: %s", strings.Join(incidentOperations, ", "))
	}
	switch op {
	case "create":
		required(n, problem, "title", "give the incident a title")
	case "list":
	default:
		required(n, problem, "incident", "say which incident")
	}
	if s, ok := num(n.Parameters["severity"]); ok && (s < 1 || s > 4) {
		problem("severity is 1 to 4")
	}
}

func (incidentNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	op, ref := str(p["operation"]), strings.TrimSpace(str(p["incident"]))
	var res map[string]any
	switch op {
	case "create":
		body := map[string]any{"title": str(p["title"]), "summary": str(p["summary"]), "severity": 3}
		if s, ok := num(p["severity"]); ok {
			body["severity"] = int(s)
		}
		if v, ok := p["resources"]; ok && v != nil {
			body["resources"] = v
		}
		if a := strList(p["assetIds"]); len(a) > 0 {
			body["assetIds"] = a
		}
		err = r.api(ctx, u, http.MethodPost, "/api/incidents", body, &res)
	case "update":
		var cur map[string]any
		if err = r.api(ctx, u, http.MethodGet, pathOf("api", "incidents", ref), nil, &cur); err != nil {
			break
		}
		body := map[string]any{"version": cur["version"]}
		for _, k := range []string{"title", "summary"} {
			if v, ok := p[k]; ok && str(v) != "" {
				body[k] = str(v)
			}
		}
		if s, ok := num(p["severity"]); ok {
			body["severity"] = int(s)
		}
		if a := strList(p["assetIds"]); len(a) > 0 {
			body["assetIds"] = a
		}
		err = r.api(ctx, u, http.MethodPatch, pathOf("api", "incidents", str(cur["id"])), body, &res)
	case "acknowledge", "investigate", "mitigate", "resolve", "reopen":
		err = r.api(ctx, u, http.MethodPost, pathOf("api", "incidents", ref, op), map[string]any{"message": str(p["message"])}, &res)
	case "get":
		err = r.api(ctx, u, http.MethodGet, pathOf("api", "incidents", ref), nil, &res)
	case "list":
		q := url.Values{}
		if s := str(p["state"]); s != "" {
			q.Set("state", s)
		}
		if s := str(p["search"]); s != "" {
			q.Set("q", s)
		}
		if s, ok := num(p["severity"]); ok {
			q.Set("severity", strconv.Itoa(int(s)))
		}
		limit := 50
		if l, ok := num(p["limit"]); ok {
			limit = min(max(int(l), 1), 200)
		}
		q.Set("limit", strconv.Itoa(limit))
		var page struct {
			Items []map[string]any `json:"items"`
		}
		if err = r.api(ctx, u, http.MethodGet, "/api/incidents?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		out := make([]Item, len(page.Items))
		for i, it := range page.Items {
			out[i] = Item{JSON: it}
		}
		return one(out), nil
	default:
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	if err != nil {
		return nil, err
	}
	return one([]Item{{JSON: res}}), nil
}

// --- Page On-Call ----------------------------------------------------------

type pageNode struct{}

var pageTargets = []string{"policy", "schedule", "person"}

func (pageNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.page", Version: 1, Title: "Page On-Call", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/page-on-call.md",
		Description: "Pages an escalation policy, whoever is on call on a schedule, or a person, and opens the incident they are paged about.",
		Parameters: []ParamSpec{
			{Name: "target", Label: "Page", Type: "options", Options: pageTargets, Required: true, Default: "policy",
				Description: "policy follows its steps until someone acknowledges; schedule and person page one person."},
			{Name: "id", Label: "Policy, schedule or person", Type: "string", Required: true, Description: "Its ID, as its page or the API shows it."},
			{Name: "title", Label: "Title", Type: "string", Required: true},
			{Name: "summary", Label: "Summary", Type: "markdown"},
			{Name: "severity", Label: "Severity", Type: "number", Default: 2, Description: "1 (most severe) to 4."},
			{Name: "key", Label: "Key", Type: "string", Description: "While an incident with the same key is open, another page joins it and pages nobody again."},
			{Name: "resources", Label: "Affected resources", Type: "object", Description: "A list of {kind, id, name}."},
		}}
}
func (pageNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (pageNode) Check(n *Node, problem func(string, ...any)) {
	if t := paramString(n, "target"); !strings.Contains(t, "{{") && !slices.Contains(pageTargets, t) {
		problem("choose what to page: %s", strings.Join(pageTargets, ", "))
	}
	required(n, problem, "id", "say which policy, schedule or person to page")
	required(n, problem, "title", "give the page a title")
	if s, ok := num(n.Parameters["severity"]); ok && (s < 1 || s > 4) {
		problem("severity is 1 to 4")
	}
}

func (pageNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	u, err := c.r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	field, ok := map[string]string{"policy": "escalationPolicyId", "schedule": "scheduleId", "person": "userId"}[str(p["target"])]
	if !ok {
		return nil, fmt.Errorf("unknown target %q: use %s", str(p["target"]), strings.Join(pageTargets, ", "))
	}
	body := map[string]any{field: strings.TrimSpace(str(p["id"])), "title": str(p["title"]), "summary": str(p["summary"]), "key": str(p["key"])}
	if s, ok := num(p["severity"]); ok {
		body["severity"] = int(s)
	}
	if v, ok := p["resources"]; ok && v != nil {
		body["resources"] = v
	}
	var res map[string]any
	if err = c.r.api(ctx, u, http.MethodPost, "/api/oncall/page", body, &res); err != nil {
		return nil, err
	}
	return one([]Item{{JSON: res}}), nil
}

// --- Send Alert ------------------------------------------------------------

type alertNode struct{}

func (alertNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.alert", Version: 1, Title: "Send Alert", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/send-alert.md",
		Description: "Sends an alert through the alert routing rules or straight to chosen Alerters, of any kind; resolves one it raised.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Send", Type: "options", Options: []string{"notify", "raise", "resolve"}, Default: "notify",
				Description: "notify sends once; raise opens an alert a later resolve closes."},
			{Name: "alerters", Label: "Alerters", Type: "alerters", Description: "Empty uses the routing rules."},
			{Name: "level", Label: "Level", Type: "options", Options: []string{"info", "warning", "critical"}, Default: "warning"},
			{Name: "title", Label: "Title", Type: "string"},
			{Name: "message", Label: "Message", Type: "markdown"},
			{Name: "key", Label: "Key", Type: "string", Description: "Names a raised alert, for resolve; empty is the Flow and node."},
			{Name: "details", Label: "Details", Type: "object"},
		}}
}
func (alertNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (alertNode) Check(n *Node, problem func(string, ...any)) {
	mode := paramString(n, "mode")
	if mode != "" && !strings.Contains(mode, "{{") && !slices.Contains([]string{"notify", "raise", "resolve"}, mode) {
		problem("send is notify, raise or resolve")
	}
	if mode != "resolve" {
		required(n, problem, "title", "give the alert a title")
	}
}

func (alertNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(str(p["key"]))
	if key == "" {
		key = "flow:" + r.p.FlowID + ":" + c.Node.ID
	}
	body := map[string]any{"mode": orName(str(p["mode"]), "notify"), "key": key, "level": orName(str(p["level"]), "warning"),
		"title": str(p["title"]), "message": str(p["message"]), "alerters": strList(p["alerters"]),
		"source": map[string]any{"flow": r.p.FlowID, "flowName": r.p.Name, "run": r.id, "node": c.Node.Name}}
	if d, ok := p["details"].(map[string]any); ok {
		details := map[string]string{}
		for k, v := range d {
			details[k] = str(v)
		}
		body["details"] = details
	}
	var res map[string]any
	if err := r.api(ctx, u, http.MethodPost, "/api/alerts/send", body, &res); err != nil {
		return nil, err
	}
	return one([]Item{{JSON: res}}), nil
}

// --- Start Runbook ---------------------------------------------------------

type runbookNode struct{}

func (runbookNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.runbook", Version: 1, Title: "Start Runbook", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/start-runbook.md",
		Description: "Starts a Runbook run for people to work through, on a Server or Stack and optionally for an incident. Its steps keep their own Approvals and gates.",
		Parameters: []ParamSpec{
			{Name: "runbook", Label: "Runbook", Type: "runbook", Required: true},
			{Name: "title", Label: "Run title", Type: "string"},
			{Name: "subjectKind", Label: "Runs on", Type: "options", Options: []string{"", "environment", "stack"}},
			{Name: "subject", Label: "Server or Stack", Type: "string"},
			{Name: "incident", Label: "Incident", Type: "string", Description: "ID or INC-142."},
		}}
}
func (runbookNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (runbookNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "runbook", "choose the Runbook")
	if k := paramString(n, "subjectKind"); k != "" && strings.TrimSpace(paramString(n, "subject")) == "" {
		problem("choose the Server or Stack it runs on")
	}
}

func (runbookNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	body := map[string]any{"title": str(p["title"])}
	if inc := strings.TrimSpace(str(p["incident"])); inc != "" {
		body["incident"] = inc
	}
	if kind := str(p["subjectKind"]); kind != "" {
		ref := strings.TrimSpace(str(p["subject"]))
		id := ref
		switch kind {
		case "stack":
			all, err := r.stacks(ctx, u)
			if err != nil {
				return nil, err
			}
			s, err := pickRef("Stack", ref, all, func(x stackRef) string { return x.ID }, func(x stackRef) string { return x.Name })
			if err != nil {
				return nil, err
			}
			id = s.ID
		case "environment":
			all, err := r.servers(ctx, u)
			if err != nil {
				return nil, err
			}
			s, err := pickRef("Server", ref, all, func(x serverRef) string { return x.ID }, func(x serverRef) string { return x.Name })
			if err != nil {
				return nil, err
			}
			id = s.ID
		}
		body["subjectKind"], body["subjectId"] = kind, id
	}
	var run map[string]any
	if err := r.api(ctx, u, http.MethodPost, pathOf("api", "runbooks", str(p["runbook"]), "runs"), body, &run); err != nil {
		return nil, err
	}
	out := map[string]any{"run": run, "link": fmt.Sprintf("#runbook-run/%v", run["number"])}
	r.logf("%s: started Runbook run %v.", c.Node.Name, run["number"])
	return one([]Item{{JSON: out}}), nil
}

// --- Check Change Calendar -------------------------------------------------

type changeCheckNode struct{}

var changeKinds = []string{"compose.deploy", "compose.pull", "procedure.run", "action.run", "server.command"}

func (changeCheckNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.change.check", Version: 1, Title: "Check Change Calendar", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/check-change-calendar.md",
		Description: "Says whether the change calendar lets a change run now: items go out on allowed or blocked, with the decision.",
		Parameters: []ParamSpec{
			{Name: "kind", Label: "Change", Type: "options", Options: changeKinds, Default: "compose.deploy"},
			{Name: "servers", Label: "Servers", Type: "servers"},
			{Name: "stacks", Label: "Stacks", Type: "stacks"},
			{Name: "label", Label: "Describe the change", Type: "string"},
		}}
}
func (changeCheckNode) Ports(*Node) ([]string, []string) {
	return mainHandle, []string{"allowed", "blocked"}
}
func (changeCheckNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "kind", "choose the kind of change")
}

func (changeCheckNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	in := changeCheck{Kind: str(p["kind"]), Label: str(p["label"]), Servers: strList(p["servers"]), Stacks: strList(p["stacks"])}
	if in.Kind == "server.command" {
		in.Class = "automation"
	}
	var d map[string]any
	if err := r.api(ctx, u, http.MethodPost, "/api/changes/check", in, &d); err != nil {
		return nil, err
	}
	item := cloneItem(c.input0()[0])
	item.JSON["change"] = d
	outcome := str(d["outcome"])
	if outcome == "allow" || outcome == "warn" {
		return [][]Item{{item}, {}}, nil
	}
	return [][]Item{{}, {item}}, nil
}

// --- Query Observe -----------------------------------------------------------

type observeNode struct{}

func (observeNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.observe.query", Version: 1, Title: "Query Observe", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/query-observe.md",
		Description: "Queries Observe's metrics (PromQL) or logs (LogQL): one item per series or log line.",
		Parameters: []ParamSpec{
			{Name: "source", Label: "Source", Type: "options", Options: []string{"metrics", "logs"}, Default: "metrics"},
			{Name: "query", Label: "Query", Type: "code", Required: true},
			{Name: "from", Label: "From", Type: "string", Default: "now-1h"},
			{Name: "to", Label: "To", Type: "string", Default: "now"},
			{Name: "instant", Label: "Latest value only", Type: "boolean", Description: "Metrics only."},
			{Name: "limit", Label: "Limit", Type: "number", Default: 1000, Description: "Most series or log lines, up to 5000."},
		}}
}
func (observeNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (observeNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "query", "write the query")
	if s := paramString(n, "source"); s != "" && s != "metrics" && s != "logs" {
		problem("the source is metrics or logs")
	}
}

// --- Write to Observe ---------------------------------------------------------

type observeWriteNode struct{}

func (observeWriteNode) Spec() NodeSpec {
	metrics, logs := show("kind", "metric"), show("kind", "log")
	return NodeSpec{Type: "wmi.observe.write", Version: 1, Title: "Write to Observe", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/write-observe.md",
		Description: "Writes a metric sample or a log line to Observe with the run's own identity, labelled with a Server the run may change.",
		Parameters: []ParamSpec{
			{Name: "kind", Label: "Write", Type: "options", Options: []string{"metric", "log"}, Default: "metric"},
			{Name: "environment", Label: "Server", Type: "string", Description: "The Server's ID; the data is labelled with it. Empty writes instance-level data, which needs an administrator."},
			{Name: "name", Label: "Metric name", Type: "string", ShowWhen: metrics},
			{Name: "value", Label: "Value", Type: "number", ShowWhen: metrics},
			{Name: "counter", Label: "Counter", Type: "boolean", ShowWhen: metrics, Description: "Store as a counter instead of a gauge."},
			{Name: "body", Label: "Log line", Type: "string", ShowWhen: logs},
			{Name: "level", Label: "Level", Type: "options", Options: []string{"auto", "debug", "info", "warn", "error"}, Default: "auto", ShowWhen: logs, Description: "auto finds it in the line."},
			{Name: "labels", Label: "Labels", Type: "object", Description: "Label names and values, such as {\"job\": \"backup\"}."},
		}}
}
func (observeWriteNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (observeWriteNode) Check(n *Node, problem func(string, ...any)) {
	switch paramString(n, "kind") {
	case "", "metric":
		required(n, problem, "name", "name the metric")
	case "log":
		required(n, problem, "body", "write the log line")
	default:
		problem("write a metric or a log")
	}
}

func (observeWriteNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	labels := map[string]string{}
	if m, ok := p["labels"].(map[string]any); ok {
		for k, v := range m {
			labels[k] = str(v)
		}
	}
	body := map[string]any{"environmentId": str(p["environment"])}
	if str(p["kind"]) == "log" {
		level := str(p["level"])
		if level == "auto" {
			level = ""
		}
		body["logs"] = []any{map[string]any{"body": str(p["body"]), "level": level, "labels": labels}}
	} else {
		v, ok := num(p["value"])
		if !ok {
			return nil, errors.New("the value is not a number")
		}
		typ := "gauge"
		if counter, _ := p["counter"].(bool); counter {
			typ = "counter"
		}
		body["metrics"] = []any{map[string]any{"name": str(p["name"]), "value": v, "labels": labels, "type": typ}}
	}
	var res struct {
		Accepted   int `json:"accepted"`
		Rejected   int `json:"rejected"`
		Rejections []struct {
			Reason string `json:"reason"`
		} `json:"rejections"`
	}
	if err := r.api(ctx, u, http.MethodPost, "/api/observe/write", body, &res); err != nil {
		return nil, err
	}
	if res.Rejected > 0 && len(res.Rejections) > 0 {
		return nil, errors.New("Observe refused it: " + res.Rejections[0].Reason)
	}
	item := cloneItem(c.input0()[0])
	item.JSON["observe"] = map[string]any{"accepted": res.Accepted}
	return one([]Item{item}), nil
}

// frame is a columnar Observe frame.
type frame struct {
	Name   string `json:"name"`
	Fields []struct {
		Name   string            `json:"name"`
		Type   string            `json:"type"`
		Labels map[string]string `json:"labels"`
		Values []any             `json:"values"`
	} `json:"fields"`
}

func (observeNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	limit := 1000
	if l, ok := num(p["limit"]); ok {
		limit = min(max(int(l), 1), 5000)
	}
	logs := str(p["source"]) == "logs"
	q := map[string]any{"refId": "A", "expr": str(p["query"]), "datasource": map[string]any{"uid": "wmi-metrics"}}
	if logs {
		q["datasource"], q["maxLines"] = map[string]any{"uid": "wmi-logs"}, limit
	} else if instant, _ := p["instant"].(bool); instant {
		q["instant"], q["range"] = true, false
	}
	body := map[string]any{"from": orName(str(p["from"]), "now-1h"), "to": orName(str(p["to"]), "now"), "queries": []any{q}}
	var res struct {
		Results map[string]struct {
			Frames []frame `json:"frames"`
			Error  string  `json:"error"`
		} `json:"results"`
	}
	if err := r.api(ctx, u, http.MethodPost, "/api/observe/query", body, &res); err != nil {
		return nil, err
	}
	a := res.Results["A"]
	if a.Error != "" {
		return nil, errors.New(a.Error)
	}
	var out []Item
	for _, f := range a.Frames {
		out = append(out, frameItems(f, logs)...)
		if len(out) >= limit {
			out = out[:limit]
			break
		}
	}
	return one(out), nil
}

// frameItems turns a frame into items: for logs one per row, for metrics
// one per value field (a series), with its labels and points.
func frameItems(f frame, logs bool) []Item {
	var out []Item
	var times []any
	for _, fl := range f.Fields {
		if fl.Type == "time" {
			times = fl.Values
		}
	}
	if logs {
		rows := 0
		for _, fl := range f.Fields {
			rows = max(rows, len(fl.Values))
		}
		for i := range rows {
			m := map[string]any{}
			for _, fl := range f.Fields {
				if i < len(fl.Values) {
					m[fl.Name] = fl.Values[i]
				}
			}
			out = append(out, Item{JSON: m})
		}
		return out
	}
	for _, fl := range f.Fields {
		if fl.Type == "time" {
			continue
		}
		points := make([]any, 0, len(fl.Values))
		for i, v := range fl.Values {
			pt := map[string]any{"value": v}
			if i < len(times) {
				pt["time"] = times[i]
			}
			points = append(points, pt)
		}
		labels := map[string]any{}
		for k, v := range fl.Labels {
			labels[k] = v
		}
		m := map[string]any{"name": orName(f.Name, fl.Name), "labels": labels, "points": points}
		if len(fl.Values) > 0 {
			m["value"] = fl.Values[len(fl.Values)-1]
		}
		out = append(out, Item{JSON: m})
	}
	return out
}

// --- Search Inventory --------------------------------------------------------

var inventoryOperations = []string{"search", "get", "relationships", "impact"}

type inventoryNode struct{}

func (inventoryNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.inventory", Version: 1, Title: "Search Inventory", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/search-inventory.md",
		Description: "Searches Inventory's assets, reads one with its relationships, or says what an operation on assets would affect.",
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: inventoryOperations, Default: "search"},
			{Name: "search", Label: "Search", Type: "string", Description: "For search."},
			{Name: "kind", Label: "Kinds", Type: "list", Description: "For search."},
			{Name: "tag", Label: "Tag", Type: "string", Description: "For search."},
			{Name: "filters", Label: "More filters", Type: "object", Description: "For search: owner, project, health, criticality and others."},
			{Name: "asset", Label: "Asset", Type: "string", Description: "ID or key; for get and relationships. For impact, a list."},
			{Name: "depth", Label: "Depth", Type: "number", Default: 1, Description: "For relationships, 1 to 4."},
			{Name: "impactOperation", Label: "Operation to assess", Type: "options",
				Options: []string{"stop", "reboot", "delete", "scale-down", "disconnect", "down", "restart", "upgrade", "restore"}, Description: "For impact."},
			{Name: "limit", Label: "Limit", Type: "number", Default: 50, Description: "For search, up to 500."},
		}}
}
func (inventoryNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (inventoryNode) Check(n *Node, problem func(string, ...any)) {
	op := orName(paramString(n, "operation"), "search")
	if !strings.Contains(op, "{{") && !slices.Contains(inventoryOperations, op) {
		problem("choose an operation: %s", strings.Join(inventoryOperations, ", "))
	}
	if op != "search" {
		required(n, problem, "asset", "say which asset")
	}
	if op == "impact" {
		required(n, problem, "impactOperation", "choose the operation to assess")
	}
}

func (inventoryNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	switch op := orName(str(p["operation"]), "search"); op {
	case "search":
		q := url.Values{}
		if s := str(p["search"]); s != "" {
			q.Set("q", s)
		}
		for _, k := range strList(p["kind"]) {
			q.Add("kind", k)
		}
		if s := str(p["tag"]); s != "" {
			q.Set("tag", s)
		}
		if f, ok := p["filters"].(map[string]any); ok {
			for k, v := range f {
				if k != "limit" && k != "offset" {
					q.Set(k, str(v))
				}
			}
		}
		limit := 50
		if l, ok := num(p["limit"]); ok {
			limit = min(max(int(l), 1), 500)
		}
		q.Set("limit", strconv.Itoa(limit))
		var page struct {
			Items []map[string]any `json:"items"`
		}
		if err := r.api(ctx, u, http.MethodGet, "/api/inventory/assets?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		out := make([]Item, len(page.Items))
		for i, it := range page.Items {
			out[i] = Item{JSON: it}
		}
		return one(out), nil
	case "get":
		var a map[string]any
		if err := r.api(ctx, u, http.MethodGet, pathOf("api", "inventory", "assets", str(p["asset"])), nil, &a); err != nil {
			return nil, err
		}
		return one([]Item{{JSON: a}}), nil
	case "relationships":
		depth := 1
		if d, ok := num(p["depth"]); ok {
			depth = min(max(int(d), 1), 4)
		}
		var g struct {
			Asset map[string]any   `json:"asset"`
			Nodes []map[string]any `json:"nodes"`
			Edges []map[string]any `json:"edges"`
		}
		if err := r.api(ctx, u, http.MethodGet, pathOf("api", "inventory", "assets", str(p["asset"]), "relationships")+"?depth="+strconv.Itoa(depth), nil, &g); err != nil {
			return nil, err
		}
		nodes := map[string]any{}
		for _, n := range g.Nodes {
			nodes[str(n["id"])] = n
		}
		out := make([]Item, len(g.Edges))
		for i, e := range g.Edges {
			e["fromAsset"], e["toAsset"] = nodes[str(e["from"])], nodes[str(e["to"])]
			out[i] = Item{JSON: e}
		}
		return one(out), nil
	case "impact":
		var res map[string]any
		body := map[string]any{"targets": strList(p["asset"]), "operation": str(p["impactOperation"])}
		if err := r.api(ctx, u, http.MethodPost, "/api/inventory/impact", body, &res); err != nil {
			return nil, err
		}
		return one([]Item{{JSON: res}}), nil
	default:
		return nil, fmt.Errorf("unknown operation %q", op)
	}
}
