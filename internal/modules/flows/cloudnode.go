package flows

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// --- Cloud servers -----------------------------------------------------------
//
// These nodes ask Cloud for changes as the Cloud page does: the run's own
// rights, the connection's rails, the kill switch and the change calendar
// all hold. Create, Destroy and Resize first have Cloud check the change,
// show it in an Approval that only an administrator who did not start the
// run answers, with a recent sign-in, and then send exactly that. Taking a
// snapshot interrupts nothing and asks for no Approval of its own.

func init() {
	for _, n := range []NodeType{cloudCreateNode{}, cloudWaitNode{}, cloudDestroyNode{}, cloudResizeNode{}, cloudSnapshotNode{}, cloudPricesNode{}, cloudReportNode{}} {
		registerNode(n)
	}
}

// cloudGate is their fixed Approval, whatever the node's settings.
var cloudGate = gateRule{Fixed: true, Roles: []string{"admin"}, StepUp: true}

var (
	cloudServerSpec = ParamSpec{Name: "server", Label: "Cloud Server", Type: "string", Required: true, Description: "Its name or ID on the Cloud page."}
	cloudWaitSpec   = ParamSpec{Name: "wait", Label: "Wait until it finishes", Type: "boolean", Default: true}
)

type cloudServer struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	State         string            `json:"state"`
	Status        string            `json:"status"`
	EnvironmentID string            `json:"environmentId"`
	IPv4          string            `json:"ipv4"`
	IPv6          string            `json:"ipv6"`
	Connection    string            `json:"connection"`
	Provider      string            `json:"provider"`
	Type          string            `json:"type"`
	Location      string            `json:"location"`
	Monthly       string            `json:"monthly"`
	Currency      string            `json:"currency"`
	Role          string            `json:"role"`
	Customer      string            `json:"customer"`
	Game          string            `json:"game"`
	PoolID        string            `json:"poolId"`
	PoolName      string            `json:"poolName"`
	Message       string            `json:"message"`
	Tags          map[string]string `json:"tags"`
	Version       int               `json:"version"`
}

func (s cloudServer) out() map[string]any {
	return map[string]any{"id": s.ID, "name": s.Name, "serverId": s.EnvironmentID, "state": s.State, "status": s.Status, "ipv4": s.IPv4, "ipv6": s.IPv6, "connection": s.Connection,
		"provider": s.Provider, "type": s.Type, "location": s.Location, "monthly": s.Monthly, "currency": s.Currency, "role": s.Role, "customer": s.Customer, "game": s.Game, "pool": s.PoolName, "poolId": s.PoolID}
}

type cloudOperation struct {
	ID         string `json:"id"`
	ServerID   string `json:"serverId"`
	ServerName string `json:"serverName"`
	Kind       string `json:"kind"`
	State      string `json:"state"`
	Monthly    string `json:"monthly"`
	Currency   string `json:"currency"`
	Message    string `json:"message"`
	Answer     string `json:"answer"`
}

func (o cloudOperation) out() map[string]any {
	return map[string]any{"id": o.ID, "kind": o.Kind, "state": o.State, "monthly": o.Monthly, "currency": o.Currency, "message": orName(o.Message, o.Answer)}
}

// cloudPlan is a change Cloud checked.
type cloudPlan struct {
	State       string `json:"state"`
	Label       string `json:"label"`
	Fingerprint string `json:"fingerprint"`
}

func (r *graphRun) cloudServers(ctx context.Context, u platform.User) ([]cloudServer, error) {
	var list struct {
		Servers []cloudServer `json:"servers"`
	}
	return list.Servers, r.api(ctx, u, http.MethodGet, "/api/cloud/servers", nil, &list)
}

func pickCloudServer(ref any, list []cloudServer) (cloudServer, error) {
	return pickRef("cloud server", str(ref), list, func(x cloudServer) string { return x.ID }, func(x cloudServer) string { return x.Name })
}

type cloudNamed struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (r *graphRun) cloudNamed(ctx context.Context, u platform.User, what, path string, ref any) (cloudNamed, error) {
	var list []cloudNamed
	if err := r.api(ctx, u, http.MethodGet, path, nil, &list); err != nil {
		return cloudNamed{}, err
	}
	return pickRef(what, str(ref), list, func(x cloudNamed) string { return x.ID }, func(x cloudNamed) string { return x.Name })
}

// cloudCheck has Cloud check a change without making it.
func (r *graphRun) cloudCheck(ctx context.Context, u platform.User, path string, body map[string]any) (cloudPlan, error) {
	in := map[string]any{"check": true}
	for k, v := range body {
		in[k] = v
	}
	var p cloudPlan
	if err := r.api(ctx, u, http.MethodPost, path, in, &p); err != nil {
		return p, err
	}
	if p.State != "checked" || p.Fingerprint == "" {
		return p, errors.New("this Core does not check a Cloud change before it runs; update it")
	}
	return p, nil
}

// cloudStep is one request of a node, with the plan an Approval showed; a
// snapshot has none.
type cloudStep struct {
	path string
	body map[string]any
	plan cloudPlan
}

func (s cloudStep) gate() gateOp {
	return gateOp{Label: s.plan.Label, Method: http.MethodPost, Path: s.path, Exact: s.plan.Fingerprint}
}

// cloudSend sends an approved step once per run, and follows it.
func (r *graphRun) cloudSend(ctx context.Context, c *NodeCall, u platform.User, idx int, s cloudStep, by approved, wait bool) (map[string]any, error) {
	var follow func(string) (any, error)
	if wait {
		follow = func(id string) (any, error) {
			o, err := r.cloudFollow(ctx, u, id)
			return o.out(), err
		}
	}
	res, err := r.op(ctx, c, idx, func() (string, any, error) {
		call := ctx
		if s.plan.Fingerprint != "" {
			call = platform.WithApprovedStep(ctx, platform.ApprovedStepInfo{By: by.By, ByID: by.ByID, Fingerprint: s.plan.Fingerprint})
		}
		var o cloudOperation
		if err := r.api(call, u, http.MethodPost, s.path, s.body, &o); err != nil {
			return "", nil, err
		}
		r.logf("%s: asked for %s of %s [%s].", c.Node.Name, o.Kind, o.ServerName, o.ID)
		return o.ID, o.out(), nil
	}, follow)
	return toMap(res), err
}

// cloudFollow waits for a change to finish. One that waits for Cloud's own
// approval is returned as it is: nobody holds a run for days.
func (r *graphRun) cloudFollow(ctx context.Context, u platform.User, id string) (cloudOperation, error) {
	ticker := time.NewTicker(cloudPoll(r))
	defer ticker.Stop()
	for missed := 0; ; {
		var list []cloudOperation
		err := r.api(ctx, u, http.MethodGet, "/api/cloud/operations", nil, &list)
		i := slices.IndexFunc(list, func(o cloudOperation) bool { return o.ID == id })
		if i >= 0 {
			missed = 0
			switch o := list[i]; o.State {
			case "queued", "sending", "sent":
			case "done", "approval":
				return o, nil
			default:
				return o, fmt.Errorf("the %s of %s was not made (%s): %s", o.Kind, o.ServerName, o.State, orName(orName(o.Message, o.Answer), "no reason was given"))
			}
		} else if missed++; missed >= 10 {
			return cloudOperation{ID: id}, fmt.Errorf("the change was asked for, but its result cannot be read (%s): %v", id, orName(errText(err), "it is no longer among the latest ones"))
		}
		select {
		case <-ctx.Done():
			return cloudOperation{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

// cloudPoll is how often a run looks: Cloud acts every few seconds at best.
func cloudPoll(r *graphRun) time.Duration { return max(r.m.Jobs.PollInterval, 50*time.Millisecond) * 4 }

func waits(p map[string]any) bool {
	v, ok := p["wait"].(bool)
	return !ok || v
}

// cloudRun is what every node of this file starts with.
func cloudRun(ctx context.Context, c *NodeCall) (platform.User, []map[string]any, error) {
	u, err := c.r.wmiActor(ctx)
	if err != nil {
		return u, nil, err
	}
	params, err := allParams(c)
	return u, params, err
}

// --- Create Cloud Server ---

type cloudCreateNode struct{}

func (cloudCreateNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.cloud.create", Version: 1, Title: "Create Cloud Server", Group: "wmi", Mode: "once", Docs: "flow-nodes/create-cloud-server.md",
		Description: "Creates a server at a cloud provider, inside the connection's rails, with the WeManageIt agent on it; every run asks an administrator other than whoever started it to approve the server and its price.",
		Parameters: []ParamSpec{
			{Name: "connection", Label: "Connection", Type: "string", Required: true, Description: "A provider connection, by name or ID."},
			{Name: "name", Label: "Name", Type: "string", Required: true, Description: "A host name no other Server has."},
			{Name: "type", Label: "Size", Type: "string", Required: true, Description: "Such as cx22; Get Cloud Prices lists them."},
			{Name: "location", Label: "Location", Type: "string", Required: true},
			{Name: "image", Label: "Image", Type: "string", Required: true, Description: "Such as ubuntu-24.04."},
			{Name: "firewallTemplate", Label: "Firewall Template", Type: "string", Description: "By name or ID; empty for none."},
			{Name: "ttlHours", Label: "Time to Live (Hours)", Type: "number", Default: 0, Description: "Destroys the server by itself after so many hours; 0 keeps it."},
			{Name: "tags", Label: "Tags", Type: "list", Description: "Written name=value."},
			{Name: "role", Label: "Role", Type: "string"},
			{Name: "customer", Label: "Customer", Type: "string"},
			{Name: "game", Label: "Game", Type: "string"},
			cloudWaitSpec, gateSpec[1], lockedStepUp,
		}}
}
func (cloudCreateNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cloudCreateNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "connection", "choose the provider connection")
	required(n, problem, "name", "name the server")
	required(n, problem, "type", "choose the size")
	required(n, problem, "location", "choose the location")
	required(n, problem, "image", "choose the image")
	checkGate(n, problem)
}

// cloudTags reads name=value pairs.
func cloudTags(v any) (map[string]string, error) {
	out := map[string]string{}
	for _, s := range strList(v) {
		k, x, ok := strings.Cut(s, "=")
		if k = strings.TrimSpace(k); !ok || k == "" {
			return nil, fmt.Errorf("write a tag as name=value, not %q", s)
		}
		out[k] = strings.TrimSpace(x)
	}
	return out, nil
}

func (cloudCreateNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, params, err := cloudRun(ctx, c)
	if err != nil {
		return nil, err
	}
	steps := make([]cloudStep, len(params))
	var ops []gateOp
	names := map[string]bool{}
	for i, p := range params {
		cn, err := r.cloudNamed(ctx, u, "provider connection", "/api/cloud/providers", p["connection"])
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		tags, err := cloudTags(p["tags"])
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		ttl, _ := num(p["ttlHours"])
		if ttl != math.Trunc(ttl) || ttl < 0 {
			return nil, fmt.Errorf("item %d: the time to live is a whole number of hours", i)
		}
		name := strings.TrimSpace(str(p["name"]))
		if names[name] {
			return nil, fmt.Errorf("two items ask for a server named %s", name)
		}
		names[name] = true
		body := map[string]any{"connection": cn.ID, "name": name, "type": strings.TrimSpace(str(p["type"])), "location": strings.TrimSpace(str(p["location"])), "image": strings.TrimSpace(str(p["image"])),
			"ttlHours": int(ttl), "tags": tags, "role": str(p["role"]), "customer": str(p["customer"]), "game": str(p["game"])}
		if ref := strings.TrimSpace(str(p["firewallTemplate"])); ref != "" {
			t, err := r.cloudNamed(ctx, u, "firewall template", "/api/cloud/firewall-templates", ref)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			body["firewallTemplate"] = t.ID
		}
		steps[i] = cloudStep{path: "/api/cloud/servers", body: body}
		// A resumed run's servers exist by now, so a server already asked
		// for is not checked again; its Approval is.
		if steps[i].plan, err = r.cloudPlanned(ctx, c, u, i, steps[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		ops = append(ops, steps[i].gate())
	}
	if len(ops) == 0 {
		return one(nil), nil
	}
	what := fmt.Sprintf("Create %d cloud servers", len(ops))
	if len(ops) == 1 {
		what = "Create cloud server " + str(steps[0].body["name"])
	}
	by, err := r.gateWith(ctx, c, u, what, ops, cloudGate)
	if err != nil {
		return nil, err
	}
	var out []Item
	for i, s := range steps {
		res, err := r.cloudSend(ctx, c, u, i, s, by, waits(params[i]))
		r.audit(ctx, c, u, "cloud.create", str(s.body["name"]), outcomeOf(err), by, map[string]any{"change": s.plan.Label})
		if err != nil {
			return nil, err
		}
		m := map[string]any{"operation": res}
		if list, err := r.cloudServers(ctx, u); err == nil {
			for _, x := range list {
				if x.Name == str(s.body["name"]) {
					m["server"] = x.out()
				}
			}
		}
		out = append(out, pairedTo([]Item{{JSON: m}}, i)...)
	}
	return one(out), nil
}

// cloudPlanned checks a step, once per run: what the Approval showed is
// kept, because after the first of several changes the same check would
// answer differently.
func (r *graphRun) cloudPlanned(ctx context.Context, c *NodeCall, u platform.User, idx int, s cloudStep) (cloudPlan, error) {
	res, err := r.op(ctx, c, planOffset+idx, func() (string, any, error) {
		p, err := r.cloudCheck(ctx, u, s.path, s.body)
		return "", p, err
	}, nil)
	if err != nil {
		return cloudPlan{}, err
	}
	m := toMap(res)
	return cloudPlan{State: str(m["state"]), Label: str(m["label"]), Fingerprint: str(m["fingerprint"])}, nil
}

// planOffset keeps the plans of a node's items apart from their changes.
const planOffset = 1 << 20

// --- Wait For Agent ---

type cloudWaitNode struct{}

const maxAgentWait = 120

func (cloudWaitNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.cloud.wait", Version: 1, Title: "Wait For Agent", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/wait-for-agent.md",
		Description: "Waits until the agent on a new cloud server has enrolled, then passes on the Server; fails when it does not in time.",
		Parameters: []ParamSpec{cloudServerSpec,
			{Name: "minutes", Label: "Wait at Most (Minutes)", Type: "number", Default: 20, Description: "1 to 120."}}}
}
func (cloudWaitNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cloudWaitNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "server", "say which cloud server")
	if v, ok := num(n.Parameters["minutes"]); ok && (v < 1 || v > maxAgentWait) {
		problem("wait 1 to %d minutes", maxAgentWait)
	}
}
func (cloudWaitNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	minutes, ok := num(p["minutes"])
	if !ok {
		minutes = 20
	}
	if minutes < 1 || minutes > maxAgentWait {
		return nil, fmt.Errorf("wait 1 to %d minutes", maxAgentWait)
	}
	end := time.Now().Add(time.Duration(minutes * float64(time.Minute)))
	ticker := time.NewTicker(cloudPoll(r))
	defer ticker.Stop()
	for {
		list, err := r.cloudServers(ctx, u)
		if err != nil {
			return nil, err
		}
		s, err := pickCloudServer(p["server"], list)
		if err != nil {
			return nil, err
		}
		switch {
		case s.State == "enrolled" && s.EnvironmentID != "":
			return one([]Item{{JSON: map[string]any{"server": s.out()}}}), nil
		case s.State != "requested" && s.State != "creating" && s.State != "booting":
			return nil, fmt.Errorf("the agent on %s will not enrol: %s", s.Name, orName(s.Message, s.State))
		case time.Now().After(end):
			return nil, fmt.Errorf("the agent on %s did not enrol in %g minutes", s.Name, minutes)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// --- Destroy Cloud Server ---

type cloudDestroyNode struct{}

func (cloudDestroyNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.cloud.destroy", Version: 1, Title: "Destroy Cloud Server", Group: "wmi", Mode: "once", Docs: "flow-nodes/destroy-cloud-server.md",
		Description: "Destroys a server WeManageIt created at a provider, after an Approval on every run by an administrator other than whoever started it. Never servers it found, protected ones or ones with data volumes.",
		Parameters: []ParamSpec{cloudServerSpec,
			{Name: "snapshot", Label: "Take a Last Snapshot", Type: "boolean", Default: false, Description: "Nothing is destroyed until it is finished. Its price must be within the cap in Cloud settings."},
			cloudWaitSpec, gateSpec[1], lockedStepUp}}
}
func (cloudDestroyNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cloudDestroyNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "server", "say which cloud server")
	checkGate(n, problem)
}

// cloudChange runs a node that changes servers that exist: each item's
// steps are checked first, one Approval shows all of them, and then they
// run in order.
func cloudChange(ctx context.Context, c *NodeCall, what, op string, steps func(s cloudServer, p map[string]any) []cloudStep) ([][]Item, error) {
	r := c.r
	u, params, err := cloudRun(ctx, c)
	if err != nil {
		return nil, err
	}
	list, err := r.cloudServers(ctx, u)
	if err != nil {
		return nil, err
	}
	const each = 4
	all := make([][]cloudStep, len(params))
	on := make([]cloudServer, len(params))
	seen := map[string]bool{}
	var ops []gateOp
	for i, p := range params {
		// The server is chosen once: after it is destroyed its name finds
		// nothing, or another.
		picked, err := r.op(ctx, c, 2*planOffset+i, func() (string, any, error) {
			s, err := pickCloudServer(p["server"], list)
			return "", s, err
		}, nil)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		m := toMap(picked)
		on[i] = cloudServer{ID: str(m["id"]), Name: str(m["name"]), Type: str(m["type"]), Status: str(m["status"])}
		if seen[on[i].ID] {
			return nil, fmt.Errorf("two items name the cloud server %s", on[i].Name)
		}
		seen[on[i].ID] = true
		all[i] = steps(on[i], p)
		for j := range all[i] {
			s := &all[i][j]
			if s.plan, err = r.cloudPlanned(ctx, c, u, i*each+j, *s); err != nil {
				return nil, fmt.Errorf("%s: %w", on[i].Name, err)
			}
			ops = append(ops, s.gate())
		}
	}
	if len(params) == 0 {
		return one(nil), nil
	}
	title := fmt.Sprintf("%s %d cloud servers", what, len(params))
	if len(params) == 1 {
		title = what + " cloud server " + on[0].Name
	}
	by, err := r.gateWith(ctx, c, u, title, ops, cloudGate)
	if err != nil {
		return nil, err
	}
	var out []Item
	for i := range all {
		var res map[string]any
		for j, s := range all[i] {
			last := j == len(all[i])-1
			if res, err = r.cloudSend(ctx, c, u, i*each+j, s, by, !last || waits(params[i])); err == nil && !last {
				err = r.cloudSettled(ctx, u, on[i].ID, str(s.body["kind"]))
			}
			if err != nil {
				break
			}
		}
		r.audit(ctx, c, u, "cloud."+op, on[i].Name, outcomeOf(err), by, map[string]any{"server": on[i].ID})
		if err != nil {
			return nil, err
		}
		out = append(out, pairedTo([]Item{{JSON: map[string]any{"operation": res, "server": map[string]any{"id": on[i].ID, "name": on[i].Name}}}}, i)...)
	}
	return one(out), nil
}

// cloudSettled waits until the provider shows a stop as made: the next
// change needs the server off.
func (r *graphRun) cloudSettled(ctx context.Context, u platform.User, id, kind string) error {
	if kind != "stop" {
		return nil
	}
	ticker := time.NewTicker(cloudPoll(r))
	defer ticker.Stop()
	for end := time.Now().Add(10 * time.Minute); ; {
		var s cloudServer
		if err := r.api(ctx, u, http.MethodGet, pathOf("api", "cloud", "servers", id), nil, &s); err != nil {
			return err
		}
		if s.Status == "off" {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("%s did not stop in 10 minutes", s.Name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (cloudDestroyNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return cloudChange(ctx, c, "Destroy", "destroy", func(s cloudServer, p map[string]any) []cloudStep {
		// The Approval, which names the server, is the confirmation.
		return []cloudStep{{path: pathOf("api", "cloud", "servers", s.ID, "destroy"), body: map[string]any{"confirm": s.Name, "snapshot": p["snapshot"] == true}}}
	})
}

// --- Resize Cloud Server ---

type cloudResizeNode struct{}

func (cloudResizeNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.cloud.resize", Version: 1, Title: "Resize Cloud Server", Group: "wmi", Mode: "once", Docs: "flow-nodes/resize-cloud-server.md",
		Description: "Gives a server WeManageIt created another size, inside the connection's rails; the server is down meanwhile. Every run asks an administrator other than whoever started it to approve the size and its price.",
		Parameters: []ParamSpec{cloudServerSpec,
			{Name: "type", Label: "New Size", Type: "string", Required: true, Description: "Such as cx32; Get Cloud Prices lists them."},
			{Name: "restart", Label: "Stop It First and Start It Again", Type: "boolean", Default: true, Description: "Off needs the server stopped already, and leaves it stopped."},
			cloudWaitSpec, gateSpec[1], lockedStepUp}}
}
func (cloudResizeNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cloudResizeNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "server", "say which cloud server")
	required(n, problem, "type", "choose the new size")
	checkGate(n, problem)
}
func (cloudResizeNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	return cloudChange(ctx, c, "Resize", "resize", func(s cloudServer, p map[string]any) []cloudStep {
		path := pathOf("api", "cloud", "servers", s.ID, "change")
		restart := p["restart"] != false && s.Status != "off"
		resize := cloudStep{path: path, body: map[string]any{"kind": "resize", "type": strings.TrimSpace(str(p["type"])), "confirm": s.Name, "restart": restart}}
		if !restart {
			return []cloudStep{resize}
		}
		return []cloudStep{{path: path, body: map[string]any{"kind": "stop", "confirm": s.Name}}, resize,
			{path: path, body: map[string]any{"kind": "start", "restart": true}}}
	})
}

// --- Snapshot Cloud Server ---

type cloudSnapshotNode struct{}

func (cloudSnapshotNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.cloud.snapshot", Version: 1, Title: "Snapshot Cloud Server", Group: "wmi", Mode: "once", Docs: "flow-nodes/snapshot-cloud-server.md",
		Description: "Takes a snapshot of a server WeManageIt created, inside the connection's monthly rail. The server keeps running.",
		Parameters: []ParamSpec{cloudServerSpec,
			{Name: "name", Label: "Name", Type: "string", Description: "Empty names it after the server and the day."},
			cloudWaitSpec}}
}
func (cloudSnapshotNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cloudSnapshotNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "server", "say which cloud server")
}
func (cloudSnapshotNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, params, err := cloudRun(ctx, c)
	if err != nil {
		return nil, err
	}
	list, err := r.cloudServers(ctx, u)
	if err != nil {
		return nil, err
	}
	var out []Item
	for i, p := range params {
		s, err := pickCloudServer(p["server"], list)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		res, err := r.cloudSend(ctx, c, u, i, cloudStep{path: pathOf("api", "cloud", "servers", s.ID, "change"), body: map[string]any{"kind": "snapshot", "name": str(p["name"])}}, approved{}, waits(p))
		r.audit(ctx, c, u, "cloud.snapshot", s.Name, outcomeOf(err), approved{}, map[string]any{"server": s.ID})
		if err != nil {
			return nil, err
		}
		out = append(out, pairedTo([]Item{{JSON: map[string]any{"operation": res, "server": map[string]any{"id": s.ID, "name": s.Name}}}}, i)...)
	}
	return one(out), nil
}

// --- Get Cloud Prices ---

type cloudPricesNode struct{}

func (cloudPricesNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.cloud.prices", Version: 1, Title: "Get Cloud Prices", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/get-cloud-prices.md",
		Description: "Lists the sizes a provider connection offers with their price, cheapest first: one item per size and location.",
		Parameters: []ParamSpec{
			{Name: "connection", Label: "Connection", Type: "string", Description: "By name or ID; empty looks at every connection."},
			{Name: "location", Label: "Location", Type: "string", Description: "Empty lists every location."},
			{Name: "minVcpus", Label: "Least vCPUs", Type: "number", Default: 0},
			{Name: "minMemoryGb", Label: "Least Memory (GB)", Type: "number", Default: 0},
			{Name: "onlyAllowed", Label: "Only Sizes the Rails Allow", Type: "boolean", Default: true},
			{Name: "limit", Label: "At Most", Type: "number", Default: 10, Description: "1 to 500."},
		}}
}
func (cloudPricesNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cloudPricesNode) Check(n *Node, problem func(string, ...any)) {
	if v, ok := num(n.Parameters["limit"]); ok && (v < 1 || v > 500) {
		problem("list 1 to 500 sizes")
	}
}

func (cloudPricesNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	var conns []cloudNamed
	if err := r.api(ctx, u, http.MethodGet, "/api/cloud/providers", nil, &conns); err != nil {
		return nil, err
	}
	if ref := strings.TrimSpace(str(p["connection"])); ref != "" {
		cn, err := pickRef("provider connection", ref, conns, func(x cloudNamed) string { return x.ID }, func(x cloudNamed) string { return x.Name })
		if err != nil {
			return nil, err
		}
		conns = []cloudNamed{cn}
	}
	vcpus, _ := num(p["minVcpus"])
	memory, _ := num(p["minMemoryGb"])
	limit, ok := num(p["limit"])
	if !ok {
		limit = 10
	}
	if limit < 1 || limit > 500 {
		return nil, errors.New("list 1 to 500 sizes")
	}
	location := strings.TrimSpace(str(p["location"]))
	type offer struct {
		price float64
		item  map[string]any
	}
	var offers []offer
	for _, cn := range conns {
		var cat struct {
			Currency string `json:"currency"`
			Types    []struct {
				ID         string            `json:"id"`
				Name       string            `json:"name"`
				VCPUs      int               `json:"vcpus"`
				MemoryMB   int               `json:"memoryMb"`
				DiskGB     int               `json:"diskGb"`
				Prices     map[string]string `json:"prices"`
				Deprecated bool              `json:"deprecated"`
				Allowed    bool              `json:"allowed"`
			} `json:"types"`
		}
		if err := r.api(ctx, u, http.MethodGet, "/api/cloud/providers/"+url.PathEscape(cn.ID)+"/catalog", nil, &cat); err != nil {
			return nil, fmt.Errorf("%s: %w", cn.Name, err)
		}
		for _, t := range cat.Types {
			if t.Deprecated || float64(t.VCPUs) < vcpus || float64(t.MemoryMB) < memory*1024 || p["onlyAllowed"] != false && !t.Allowed {
				continue
			}
			for at, price := range t.Prices {
				v, ok := num(price)
				if !ok || location != "" && at != location {
					continue
				}
				offers = append(offers, offer{v, map[string]any{"connection": cn.Name, "connectionId": cn.ID, "type": t.ID, "name": t.Name, "location": at, "vcpus": t.VCPUs, "memoryMb": t.MemoryMB, "diskGb": t.DiskGB,
					"monthly": price, "currency": cat.Currency, "allowed": t.Allowed}})
			}
		}
	}
	// Prices in different currencies are not compared: each stays with its
	// own, in the order of its name.
	slices.SortFunc(offers, func(a, b offer) int {
		if x := strings.Compare(str(a.item["currency"]), str(b.item["currency"])); x != 0 {
			return x
		}
		if a.price != b.price {
			return map[bool]int{true: -1, false: 1}[a.price < b.price]
		}
		return strings.Compare(str(a.item["type"])+" "+str(a.item["location"]), str(b.item["type"])+" "+str(b.item["location"]))
	})
	items := []Item{}
	for _, o := range offers[:min(int(limit), len(offers))] {
		items = append(items, Item{JSON: o.item})
	}
	return one(items), nil
}

// --- Report Cloud Capacity ---

type cloudReportNode struct{}

var cloudReports = []string{"server", "revenue", "queue"}

func (cloudReportNode) Spec() NodeSpec {
	number := func(name, label, on, description string) ParamSpec {
		return ParamSpec{Name: name, Label: label, Type: "number", Default: 0, ShowWhen: show("report", on), Description: description}
	}
	return NodeSpec{Type: "wmi.cloud.report", Version: 1, Title: "Report Cloud Capacity", Group: "wmi", Mode: "once", Docs: "flow-nodes/report-cloud-capacity.md",
		Description: "Tells Cloud how full a server is, what it earns, or how many orders wait for a pool, so a pool can keep room for guests. A report counts for 10 minutes, so run it on a Schedule.",
		Parameters: []ParamSpec{
			{Name: "report", Label: "Report", Type: "options", Options: cloudReports, Choices: []Choice{{Value: "server", Label: "How Full a Server Is"}, {Value: "revenue", Label: "What a Server Earns"}, {Value: "queue", Label: "Orders That Wait for a Pool"}}, Required: true, Default: "server"},
			{Name: "server", Label: "Cloud Server", Type: "string", ShowWhen: show("report", []any{"server", "revenue"}), Description: "Its name, its ID on the Cloud page, or its Server's ID."},
			{Name: "pool", Label: "Pool", Type: "string", ShowWhen: show("report", "queue"), Description: "By name or ID."},
			{Name: "panel", Label: "Panel", Type: "string", ShowWhen: show("report", "server"), Description: "What placed the guests, such as pterodactyl."},
			number("memoryMb", "Memory for Guests (MB)", "server", "What guests may use on it."),
			number("usedMb", "Memory Given Out (MB)", "server", ""),
			number("freePorts", "Free Allocations", "server", ""),
			number("guests", "Guests", "server", "A server with guests is never removed."),
			number("players", "Players", "server", ""),
			{Name: "maintenance", Label: "Takes No New Guests", Type: "boolean", Default: false, ShowWhen: show("report", "server")},
			{Name: "revenue", Label: "Revenue a Month", Type: "string", ShowWhen: show("report", "revenue"), Description: "In the connection's currency, such as 79.90."},
			number("orders", "Orders", "queue", ""),
			number("queuedMemoryMb", "Memory They Need (MB)", "queue", "Together."),
		}}
}
func (cloudReportNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (cloudReportNode) Check(n *Node, problem func(string, ...any)) {
	switch v := paramString(n, "report"); {
	case v == "queue":
		required(n, problem, "pool", "say which pool")
	case v == "" || v == "server" || v == "revenue":
		required(n, problem, "server", "say which cloud server")
	case !strings.Contains(v, "{{"):
		problem("choose what to report: %s", strings.Join(cloudReports, ", "))
	}
}
func (cloudReportNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, params, err := cloudRun(ctx, c)
	if err != nil {
		return nil, err
	}
	var list []cloudServer
	var out []Item
	for i, p := range params {
		count := func(name string) int { v, _ := num(p[name]); return int(v) }
		var path string
		var body map[string]any
		report := firstOf(str(p["report"]), "server")
		switch report {
		case "queue":
			pool, err := r.cloudNamed(ctx, u, "pool", "/api/cloud/pools", p["pool"])
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			path, body = pathOf("api", "cloud", "pools", pool.ID, "queue"), map[string]any{"orders": count("orders"), "memoryMb": count("queuedMemoryMb")}
		case "server", "revenue":
			if list == nil {
				if list, err = r.cloudServers(ctx, u); err != nil {
					return nil, err
				}
			}
			ref := strings.TrimSpace(str(p["server"]))
			var s cloudServer
			if j := slices.IndexFunc(list, func(x cloudServer) bool { return x.EnvironmentID != "" && x.EnvironmentID == ref }); j >= 0 {
				s = list[j]
			} else if s, err = pickCloudServer(ref, list); err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			path = pathOf("api", "cloud", "servers", s.ID, "report")
			if report == "revenue" {
				body = map[string]any{"revenue": strings.TrimSpace(str(p["revenue"]))}
				break
			}
			body = map[string]any{"host": map[string]any{"kind": str(p["panel"]), "memoryMb": count("memoryMb"), "usedMb": count("usedMb"), "freePorts": count("freePorts"), "guests": count("guests"),
				"players": count("players"), "maintenance": p["maintenance"] == true}}
		default:
			return nil, fmt.Errorf("item %d: choose what to report: %s", i, strings.Join(cloudReports, ", "))
		}
		if err := r.api(ctx, u, http.MethodPut, path, body, nil); err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		out = append(out, pairedTo([]Item{{JSON: map[string]any{"reported": report}}}, i)...)
	}
	return one(out), nil
}
