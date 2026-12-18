package flows

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// fakePlugins stands in for the plugins module: the example node plugin
// (pluginkit/testdata/nodes) and an API 6 plugin with a Flow step and an
// event.
type fakePlugins struct {
	mu       sync.Mutex
	list     []plugins.NodePlugin
	handlers []string
	inputs   []map[string]any
	audits   []string
	steps    []string
	result   string
	guards   []string
	guardErr error
}

func (f *fakePlugins) CheckFlowStep(context.Context, string, string) error { return nil }
func (f *fakePlugins) RunFlowStep(_ context.Context, _ platform.User, ref, conn string, args map[string]any, _ string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, ref+"@"+conn+":"+jsonString(args))
	return map[string]any{"ok": true}, nil
}
func (f *fakePlugins) NodePlugins(context.Context) ([]plugins.NodePlugin, error) { return f.list, nil }
func (f *fakePlugins) NodeConnection(context.Context, plugins.NodeAccess) (map[string]any, error) {
	return map[string]any{"url": "https://tickets.example.org"}, nil
}
func (f *fakePlugins) NodeRequest(context.Context, plugins.NodeAccess, *http.Request) (*http.Response, error) {
	return nil, io.EOF
}
func (f *fakePlugins) RunNode(_ context.Context, a plugins.NodeAccess, handler string, input map[string]any) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handlers = append(f.handlers, handler+"/"+a.Action)
	f.inputs = append(f.inputs, input)
	return json.RawMessage(f.result), nil
}
func (f *fakePlugins) AuditNodeRequest(_ context.Context, a plugins.NodeAccess, op string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, op+"/"+a.Action)
}
func (f *fakePlugins) GuardNode(_ context.Context, a plugins.NodeAccess, node, op string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.guards = append(f.guards, node+"/"+op)
	return f.guardErr
}
func (f *fakePlugins) VerifyNodeHook(pluginkit.WebhookTrigger, string, *http.Request, []byte) bool {
	return true
}

// pluginCreds sends a Credential's requests to a test server, adding the
// key as the plugin's credential type says.
type pluginCreds struct {
	target *url.URL
	typ    string
	mu     sync.Mutex
	seen   []string
}

func (f *pluginCreds) Do(ctx context.Context, _ credentials.Use, req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	b := []byte{}
	if req.Body != nil {
		b, _ = io.ReadAll(req.Body)
	}
	f.seen = append(f.seen, req.Method+" "+req.URL.Host+req.URL.Path+"?"+req.URL.RawQuery+" "+string(b))
	f.mu.Unlock()
	out := req.Clone(ctx)
	out.URL.Scheme, out.URL.Host, out.Host, out.RequestURI = f.target.Scheme, f.target.Host, "", ""
	out.Body = io.NopCloser(strings.NewReader(string(b)))
	out.Header.Set("X-API-Key", "k3y-value")
	return http.DefaultClient.Do(out)
}
func (f *pluginCreds) Describe(context.Context, credentials.Use) (credentials.Info, error) {
	return credentials.Info{ID: "cred", Name: "Example", Type: f.typ, Fields: map[string]any{"region": "eu"}}, nil
}
func (f *pluginCreds) Done(context.Context, credentials.Use, error) {}

// usePlugins installs the example plugins as node types.
func usePlugins(t *testing.T) *fakePlugins {
	t.Helper()
	b, err := os.ReadFile("../../pluginkit/testdata/nodes/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	mf, err := pluginkit.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	old := pluginkit.Manifest{ID: "dev.example.old", Name: "Old", API: 6, Summary: "An API 6 plugin.",
		Connection: pluginkit.Connection{Multiple: true},
		Events:     []pluginkit.Event{{ID: "changed", Label: "Changed"}},
		Contributes: &pluginkit.Contributes{FlowSteps: []pluginkit.FlowStep{{ID: "restart", Label: "Restart It", Handler: "restart",
			Inputs: []pluginkit.Field{{ID: "name", Label: "Name", Type: "text", Required: true}}}}}}
	f := &fakePlugins{list: []plugins.NodePlugin{{ID: mf.ID, Name: mf.Name, Version: mf.Version, Manifest: *mf}, {ID: old.ID, Name: old.Name, Version: "1.0.0", Manifest: old}}}
	(&Module{}).UsePlugins(f)
	refreshPluginNodes(true)
	t.Cleanup(func() { pluginSource.Store(nil); pluginNodes.Store(nil); pluginStamp.Store(0) })
	return f
}

// runPlugin runs a plugin node with a Credential sent to srv.
func runPlugin(t *testing.T, f *fakePlugins, srv *httptest.Server, typ string, params map[string]any, creds map[string]string, in ...Item) ([][]Item, *pluginCreds, error) {
	t.Helper()
	n := Node{ID: "node", Name: "Node", Type: typ, Parameters: params, Credentials: creds}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	r.actor = platform.User{ID: "u1", Username: "dev", Role: "admin"}
	target, _ := url.Parse("http://127.0.0.1")
	if srv != nil {
		target, _ = url.Parse(srv.URL)
	}
	fc := &pluginCreds{target: target, typ: "plugin:dev.example.tickets:apiKey"}
	r.m.Plugins, r.m.Credentials = f, fc
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	inputs := [][]Item{in}
	r.record(&g.Nodes[0], inputs)
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: inputs, All: in, creds: &nodeCreds{}}
	out, err := typeOf(typ).Run(context.Background(), c)
	return out, fc, err
}

func TestPluginNodeCatalogue(t *testing.T) {
	usePlugins(t)
	s := specOf("plugin:dev.example.tickets:ticket")
	if s.Title != "Example" || s.Plugin == nil || s.Plugin.ID != "dev.example.tickets" || s.Icon != "/api/plugins/dev.example.tickets/icons/icons/tickets.svg" {
		t.Fatalf("spec: %+v", s)
	}
	if len(s.Operations) != 3 || s.Operations[1].Action != "write" || s.Operations[0].Resource != "Ticket" {
		t.Fatalf("operations: %+v", s.Operations)
	}
	if got := s.Credentials[0].Types; strings.Join(got, ",") != "plugin:dev.example.tickets:apiKey,plugin-connection:dev.example.tickets" {
		t.Fatalf("credential slot: %v", got)
	}
	var op, title, project ParamSpec
	for _, p := range s.Parameters {
		switch p.Name {
		case "operation":
			op = p
		case "title":
			title = p
		case "project":
			project = p
		}
	}
	if len(op.Choices) != 3 || op.Choices[1].Label != "Create Ticket" || op.Choices[1].Group != "Ticket" {
		t.Fatalf("operation choices: %+v", op.Choices)
	}
	if title.ShowWhen["operation"][0] != "create" || !project.Load || !project.Search {
		t.Fatalf("operation parameters: %+v %+v", title, project)
	}
	if !specOf("plugin:dev.example.tickets:new-ticket").Trigger {
		t.Fatal("a poll node is a trigger")
	}
	// API 4–6 plugins' Flow steps and events get nodes too.
	if step := specOf("plugin:dev.example.old:step:restart"); step.Title != "Restart It" || step.Credentials[0].Types[0] != "plugin-connection:dev.example.old" {
		t.Fatalf("API 6 step node: %+v", step)
	}
	if ev := specOf("plugin:dev.example.old:events"); !ev.Trigger || ev.Parameters[0].Choices[0].Label != "Changed" {
		t.Fatalf("API 6 events node: %+v", ev)
	}
	found := 0
	for _, s := range NodeTypes() {
		if strings.HasPrefix(s.Type, "plugin:dev.example.") {
			found++
		}
	}
	// ticket, new-ticket, opened and events (its API 4 event), and the old
	// plugin's step and events.
	if found != 6 {
		t.Fatalf("catalogue has %d plugin nodes, want 6", found)
	}
	// A saved Flow whose plugin went is checked, not run.
	g := &Graph{Nodes: []Node{{ID: "a", Name: "A", Type: "plugin:dev.gone:thing"}}}
	if err := checkGraph(g); err == nil || !strings.Contains(err.Error(), "dev.gone that adds this node is not installed") {
		t.Fatalf("missing plugin: %v", err)
	}
}

func TestPluginNodeCheck(t *testing.T) {
	usePlugins(t)
	typ := "plugin:dev.example.tickets:ticket"
	n := &Node{Type: typ, TypeVersion: 1, Parameters: map[string]any{"operation": "create"}, Credentials: map[string]string{"auth": "cred"}}
	var list []string
	typeOf(typ).Check(n, func(f string, a ...any) { list = append(list, strings.TrimSpace(fmt.Sprintf(f, a...))) })
	if strings.Join(list, ";") != "Title is required" {
		t.Fatalf("problems: %v", list)
	}
	list = nil
	n = &Node{Type: typ, Parameters: map[string]any{"operation": "nope"}}
	typeOf(typ).Check(n, func(f string, a ...any) { list = append(list, fmt.Sprintf(f, a...)) })
	if j := strings.Join(list, ";"); !strings.Contains(j, "choose an operation") || !strings.Contains(j, "choose a credential") {
		t.Fatalf("problems: %v", list)
	}
}

func TestPluginNodeDeclarative(t *testing.T) {
	f := usePlugins(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/projects/p1/tickets" && r.URL.Query().Get("after") == "":
			_, _ = io.WriteString(w, `{"tickets":[{"id":1},{"id":2}],"next":"c2"}`)
		case r.URL.Path == "/v1/projects/p1/tickets":
			_, _ = io.WriteString(w, `{"tickets":[{"id":3}],"next":""}`)
		case r.URL.Path == "/v1/tickets":
			b, _ := io.ReadAll(r.Body)
			_, _ = io.WriteString(w, `{"created":`+string(b)+`}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	typ := "plugin:dev.example.tickets:ticket"
	auth := map[string]string{"auth": "cred"}

	out, fc, err := runPlugin(t, f, srv, typ, map[string]any{"operation": "list", "project": "p1", "status": "open", "returnAll": true}, auth)
	if err != nil || jsonString(jsonOf(out[0])) != `[{"id":1},{"id":2},{"id":3}]` {
		t.Fatalf("list: %v %v", out, err)
	}
	if len(fc.seen) != 2 || fc.seen[0] != "GET api.example.com/v1/projects/p1/tickets?status=open " || !strings.Contains(fc.seen[1], "after=c2") {
		t.Fatalf("requests: %q", fc.seen)
	}
	// Without returnAll, while stops after the first page.
	out, _, err = runPlugin(t, f, srv, typ, map[string]any{"operation": "list", "project": "p1"}, auth)
	if err != nil || len(out[0]) != 2 {
		t.Fatalf("one page: %v %v", out, err)
	}

	// A write sends parameters in the body, per item, and is audited.
	out, fc, err = runPlugin(t, f, srv, typ, map[string]any{"operation": "create", "title": "{{ $json.t }}"}, auth,
		Item{JSON: map[string]any{"t": "First"}}, Item{JSON: map[string]any{"t": "Second"}})
	if err != nil || jsonString(jsonOf(out[0])) != `[{"created":{"title":"First"}},{"created":{"title":"Second"}}]` {
		t.Fatalf("create: %v %v", out, err)
	}
	if out[0][1].PairedItem[0].Item != 1 || len(fc.seen) != 2 || !strings.HasPrefix(fc.seen[0], "POST api.example.com/v1/tickets") {
		t.Fatalf("create requests: %q %+v", fc.seen, out[0][1].PairedItem)
	}
	if strings.Join(f.audits, ",") != "ticket/create/write" {
		t.Fatalf("audits: %v", f.audits)
	}
}

func TestPluginNodeHandler(t *testing.T) {
	f := usePlugins(t)
	f.result = `{"items":[{"json":{"closed":"a"},"pairedItem":0},{"json":{"closed":"b"},"pairedItem":1}]}`
	out, _, err := runPlugin(t, f, nil, "plugin:dev.example.tickets:ticket", map[string]any{"operation": "close", "id": "{{ $json.id }}"},
		map[string]string{"auth": "cred"}, Item{JSON: map[string]any{"id": "a"}}, Item{JSON: map[string]any{"id": "b"}})
	if err != nil || jsonString(jsonOf(out[0])) != `[{"closed":"a"},{"closed":"b"}]` || out[0][1].PairedItem[0].Item != 1 {
		t.Fatalf("handler: %v %v", out, err)
	}
	// One call for every item, each with its own parameters.
	if len(f.handlers) != 1 || f.handlers[0] != "close/write" {
		t.Fatalf("handler calls: %v", f.handlers)
	}
	items := f.inputs[0]["items"].([]any)
	if len(items) != 2 || items[1].(map[string]any)["parameters"].(map[string]any)["id"] != "b" || f.inputs[0]["credential"].(map[string]any)["region"] != "eu" {
		t.Fatalf("handler input: %v", f.inputs[0])
	}
	if _, err := handlerOutputs(json.RawMessage(`"nope"`)); err == nil {
		t.Fatal("a handler must return {items} or {outputs}")
	}
}

func TestPluginNodeLegacyStep(t *testing.T) {
	f := usePlugins(t)
	out, _, err := runPlugin(t, f, nil, "plugin:dev.example.old:step:restart", map[string]any{"name": "web"}, map[string]string{"connection": "connection:c1"})
	if err != nil || jsonString(jsonOf(out[0])) != `[{"ok":true}]` {
		t.Fatalf("step: %v %v", out, err)
	}
	if strings.Join(f.steps, ",") != `plugin:dev.example.old:restart@c1:{"name":"web"}` {
		t.Fatalf("steps: %v", f.steps)
	}
}

func TestPluginEventTriggers(t *testing.T) {
	usePlugins(t)
	item := Item{JSON: map[string]any{"id": "7"}}
	opened := &Node{Type: "plugin:dev.example.tickets:opened"}
	if !pluginEventMatches(opened, "dev.example.tickets", "", "ticketOpened", item) || pluginEventMatches(opened, "dev.example.tickets", "", "other", item) {
		t.Fatal("API 7 event trigger")
	}
	old := &Node{Type: "plugin:dev.example.old:events", Parameters: map[string]any{"events": []any{"changed"}, "condition": "{{ $json.id == '7' }}"},
		Credentials: map[string]string{"connection": "connection:c1"}}
	if !pluginEventMatches(old, "dev.example.old", "c1", "changed", item) {
		t.Fatal("API 6 events node")
	}
	if pluginEventMatches(old, "dev.example.old", "c2", "changed", item) || pluginEventMatches(old, "dev.example.tickets", "c1", "changed", item) {
		t.Fatal("another connection's or plugin's event")
	}
	if pluginEventMatches(old, "dev.example.old", "c1", "changed", Item{JSON: map[string]any{"id": "8"}}) {
		t.Fatal("condition")
	}
	if _, kind := pluginTriggerKind(&Node{Type: "plugin:dev.example.tickets:new-ticket"}); kind != "poll" {
		t.Fatalf("kind %s", kind)
	}
}

func TestPluginPoll(t *testing.T) {
	f := usePlugins(t)
	page := `{"tickets":[{"id":1},{"id":2}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, page)
	}))
	defer srv.Close()
	n := Node{ID: "node", Name: "Poll", Type: "plugin:dev.example.tickets:new-ticket", Parameters: map[string]any{"project": "p1"},
		Credentials: map[string]string{"auth": "cred"}}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	r.actor = platform.User{ID: "u1"}
	target, _ := url.Parse(srv.URL)
	r.m.Plugins, r.m.Credentials = f, &pluginCreds{target: target, typ: "plugin:dev.example.tickets:apiKey"}
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", creds: &nodeCreds{}}
	t2, _ := pluginTriggerKind(&n)
	items, state, err := r.poll(context.Background(), c, t2, map[string]any{}, true)
	if err != nil || len(items) != 2 {
		t.Fatalf("first poll: %v %v", items, err)
	}
	page = `{"tickets":[{"id":3},{"id":2},{"id":1}]}`
	items, _, err = r.poll(context.Background(), c, t2, state, false)
	if err != nil || jsonString(jsonOf(items)) != `[{"id":3}]` {
		t.Fatalf("dedupe: %v %v", items, err)
	}
	// A run brings its items to the trigger node.
	c.Inputs = [][]Item{{{JSON: map[string]any{pluginItemsKey: []any{map[string]any{"id": 3.0}}}}}}
	out, err := r.pluginTrigger(context.Background(), c, t2)
	if err != nil || jsonString(jsonOf(out[0])) != `[{"id":3}]` {
		t.Fatalf("trigger items: %v %v", out, err)
	}
	if !laterThan("2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z") || laterThan("1", "2") {
		t.Fatal("laterThan")
	}
}

func TestPluginLinkHeader(t *testing.T) {
	base, _ := url.Parse("https://api.example.com/v1/items?page=1")
	if got := linkNext(`<https://api.example.com/v1/items?page=2>; rel="next", <https://api.example.com/v1/items?page=9>; rel="last"`, base); got != "https://api.example.com/v1/items?page=2" {
		t.Fatalf("next: %s", got)
	}
	if linkNext(`<x>; rel="prev"`, base) != "" {
		t.Fatal("no next")
	}
}

func TestPluginNodeHostsAndInfra(t *testing.T) {
	f := usePlugins(t)
	p := f.list[0]
	use := &pluginUse{fields: map[string]any{"url": "https://tickets.example.org/api"}}
	for host, ok := range map[string]bool{"api.example.com": true, "tickets.example.org": true, "evil.example.net": false} {
		u, _ := url.Parse("https://" + host + "/x")
		if err := pluginHostAllowed(&p.Manifest, use, u); (err == nil) != ok {
			t.Errorf("%s: %v", host, err)
		}
	}
	// A dns plugin's writes are infrastructure: an Approval every run.
	p.Manifest.Category = "dns"
	n, _ := p.Manifest.NodeByID("ticket")
	n.Operations = slices.Clone(n.Operations)
	n.Operations[1].Action, n.Operations[2].Action = "", ""
	s := newPluginNode(p, n).Spec()
	if s.Operations[1].Action != "infra" || s.Operations[0].Action != "read" {
		t.Fatalf("actions: %+v", s.Operations)
	}
	var approvers *ParamSpec
	for i := range s.Parameters {
		if s.Parameters[i].Name == "approvers" {
			approvers = &s.Parameters[i]
		}
	}
	if approvers == nil || strings.Join(strings.Fields(fmt.Sprint(approvers.ShowWhen["operation"])), ",") != "[create,close]" {
		t.Fatalf("approval parameters: %+v", approvers)
	}
}

// A webhook trigger that subscribes again removes its earlier
// registration first, so a service that adds a webhook per subscribe
// (GitLab, Jira) does not send each event twice.
func TestSubscriptionCalls(t *testing.T) {
	h := &pluginkit.WebhookTrigger{Subscribe: "subscribe", Unsubscribe: "unsubscribe"}
	held := []byte(`{"id":42}`)
	for _, c := range []struct {
		state string
		sub   []byte
		h     *pluginkit.WebhookTrigger
		want  []subscriptionCall
	}{
		{"subscribe", []byte("null"), h, []subscriptionCall{{"subscribe", true}}},
		{"subscribe", nil, h, []subscriptionCall{{"subscribe", true}}},
		{"subscribe", held, h, []subscriptionCall{{"unsubscribe", false}, {"subscribe", true}}},
		{"subscribe", held, &pluginkit.WebhookTrigger{Subscribe: "subscribe"}, []subscriptionCall{{"subscribe", true}}},
		{"unsubscribe", held, h, []subscriptionCall{{"unsubscribe", false}}},
		{"unsubscribe", held, &pluginkit.WebhookTrigger{Subscribe: "subscribe"}, nil},
		{"subscribe", held, nil, nil},
	} {
		if got := subscriptionCalls(c.state, c.sub, c.h); !slices.Equal(got, c.want) {
			t.Errorf("%s with %s: %+v, want %+v", c.state, c.sub, got, c.want)
		}
	}
}

// A declarative operation that answers with a file keeps it in the
// binary data store, as HTTP Request does; a poll trigger still refuses
// one, since a poll has no run to hold it.
func TestPluginNodeFiles(t *testing.T) {
	p := usePlugins(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="tickets.pdf"`)
		_, _ = io.WriteString(w, "%PDF-1.7 tickets")
	}))
	defer srv.Close()
	f := newFileRig(t)
	target, _ := url.Parse(srv.URL)
	f.m.Plugins, f.m.Credentials = p, &pluginCreds{target: target, typ: "plugin:dev.example.tickets:apiKey"}
	typ := "plugin:dev.example.tickets:ticket"
	g := &Graph{Nodes: []Node{{ID: "node", Name: "Node", Type: typ, Credentials: map[string]string{"auth": "cred"},
		Parameters: map[string]any{"operation": "list", "project": "p1", "returnAll": true}}}}
	r := f.graphRun(g)
	r.actor = platform.User{ID: "u1", Username: "dev", Role: "admin"}
	in := []Item{{JSON: map[string]any{}}}
	inputs := [][]Item{in}
	r.record(&g.Nodes[0], inputs)
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: inputs, All: in, creds: &nodeCreds{}}
	out, err := typeOf(typ).Run(context.Background(), c)
	if err != nil || len(out[0]) != 1 {
		t.Fatalf("file answer: %v %v", out, err)
	}
	it := out[0][0]
	ref := it.Binary["data"]
	if ref.FileName != "tickets.pdf" || ref.MimeType != "application/pdf" || it.JSON["fileName"] != "tickets.pdf" ||
		string(f.bytes(ref)) != "%PDF-1.7 tickets" {
		t.Fatalf("kept file: %+v", it)
	}

	// Without files (polls, loaded options), a file answer is refused.
	nt, ok := typeOf(typ).(apiNode)
	if !ok {
		t.Fatalf("%s is not a plugin node", typ)
	}
	o, _ := nt.node.Operation("list")
	base := pluginkit.MergeRequests(nt.node.Request, o.Request)
	use, err := r.pluginUse(context.Background(), c, nt, "read", "")
	if err != nil {
		t.Fatal(err)
	}
	vars := pluginVars(map[string]any{"project": "p1"}, use.fields)
	if _, err := r.pluginPages(context.Background(), c, nt, use, &base, o.Parameters, map[string]any{"project": "p1"},
		&pluginkit.Response{}, vars, 0, false); err == nil || !strings.Contains(err.Error(), "binary data store") {
		t.Fatalf("file without files: %v", err)
	}
}

// TestPluginGateBinding: an Approval of a plugin operation covers exactly
// what runs. A value past what the Approval shows, a second line of a
// value (which would read as another line of the Approval), and items past
// the twentieth all change what it names; an operation's own approvers
// replace the node's and never take whoever started the run; a later pass
// of a loop asks again.
func TestPluginGateBinding(t *testing.T) {
	op := pluginkit.Operation{ID: "command", Title: "Send Command", Parameters: []pluginkit.NodeParam{{Name: "command", Label: "Command"}}}
	node := apiNode{node: pluginkit.Node{ID: "server"}}
	long := strings.Repeat("say hello ", 20)
	a := describeParams(node, op, map[string]any{"command": long + "; stop"})
	b := describeParams(node, op, map[string]any{"command": long + "; kill"})
	if a == b {
		t.Fatalf("a long value is bound in full: %s", a)
	}
	if l := describeParams(node, op, map[string]any{"command": "ok\n- Delete every server"}); strings.Contains(l, "\n") {
		t.Fatalf("a value cannot add a line to the Approval: %q", l)
	}
	items := func(last string) []any {
		var out []any
		for i := range 25 {
			cmd := "say hi"
			if i == 24 {
				cmd = last
			}
			out = append(out, map[string]any{"parameters": map[string]any{"command": cmd}, "json": map[string]any{}})
		}
		return out
	}
	if inputDigest(items("say hi")) == inputDigest(items("stop")) {
		t.Fatal("the twenty-fifth item is bound too")
	}
	if r := pluginGateRule(op, 0); r.Fixed || r.Pass != 0 {
		t.Fatalf("without its own approval the node's settings hold: %+v", r)
	}
	op.Approval = &pluginkit.Approval{Approvers: "admins", Expires: "1h"}
	if r := pluginGateRule(op, 2); !r.Fixed || strings.Join(r.Roles, ",") != "admin" || len(r.Groups) != 0 || r.Timeout != time.Hour || r.Pass != 2 {
		t.Fatalf("admins: %+v", r)
	}
	op.Approval = &pluginkit.Approval{Approvers: "group:ops"}
	if r := pluginGateRule(op, 0); !r.Fixed || strings.Join(r.Groups, ",") != "ops" || len(r.Roles) != 0 {
		t.Fatalf("group: %+v", r)
	}
}

// TestGuardedPluginOperation: an API 12 guarded operation is checked for
// the run's owner before anyone is asked to approve it (the gate after it
// is tested with the infrastructure nodes); a refusal stops the node before
// the Approval and before the handler.
func TestGuardedPluginOperation(t *testing.T) {
	f := usePlugins(t)
	mf := pluginkit.Manifest{ID: "dev.example.panel", Name: "Panel", API: 12, Summary: "A game panel.",
		Connection: pluginkit.Connection{Multiple: true, Fields: []pluginkit.Field{{ID: "allowPower", Label: "Allow Power Actions", Type: "boolean"}}},
		Rights:     []pluginkit.PluginRight{{ID: "power", Label: "Power"}},
		Handlers:   map[string]pluginkit.Handler{"powerNode": {File: "h.ts", Export: "powerNode", Mode: "node"}},
		Nodes: []pluginkit.Node{{ID: "server", Title: "Game Server", Credentials: []pluginkit.NodeCredential{{Name: "panel", Types: []string{"connection"}, Required: true}},
			Operations: []pluginkit.Operation{{ID: "power", Title: "Power", Action: "infra", Handler: "powerNode", Right: "power", EnabledBy: "allowPower", Change: true}}}}}
	f.list = append(f.list, plugins.NodePlugin{ID: mf.ID, Name: mf.Name, Version: "1.0.0", Manifest: mf})
	refreshPluginNodes(true)
	typ := "plugin:dev.example.panel:server"
	f.guardErr = fmt.Errorf("Panel: Power needs the Power right")
	_, _, err := runPlugin(t, f, nil, typ, map[string]any{"operation": "power"}, map[string]string{"panel": "connection:c1"})
	if err == nil || !strings.Contains(err.Error(), "needs the Power right") {
		t.Fatalf("a refused guard stops the node: %v", err)
	}
	if strings.Join(f.guards, ",") != "server/power" || len(f.handlers) != 0 {
		t.Fatalf("guards %v, handlers %v", f.guards, f.handlers)
	}
}

// TestPluginNodeApprovers: a guarded plugin operation's Approval is one per
// node (keyed by the node's path and "#gate", asked again on each pass of
// a loop), and its approvers are those the approval rule names: Flows add
// no plugin right to answering it, since the right is checked for the
// run's owner, whom the run acts as. The approvals module's own rules
// still hold for it (approvals_test.go): a person signed in to the app
// answers, with their own role, never whoever started the run; as a Flow
// approval it needs no recent sign-in.
func TestPluginNodeApprovers(t *testing.T) {
	m := &Module{}
	a := approvals.Approval{Kind: "flow", Key: "panel_power#gate", RequireAuth: true, DisallowSelf: true}
	for _, u := range []platform.User{{ID: "u1", Role: "admin"}, {ID: "u2", Role: "operator"}} {
		if ok, why := m.PermitApproval(context.Background(), a, u); !ok {
			t.Fatalf("%s may answer under the approval's own rule: %s", u.Role, why)
		}
	}
	op := pluginkit.Operation{ID: "power", Right: "power", Approval: &pluginkit.Approval{Approvers: "admins"}}
	first, second := pluginGateRule(op, 0), pluginGateRule(op, 1)
	if first.Pass == second.Pass || !first.Fixed || strings.Join(first.Roles, ",") != "admin" {
		t.Fatalf("one Approval per node and pass: %+v %+v", first, second)
	}
}
