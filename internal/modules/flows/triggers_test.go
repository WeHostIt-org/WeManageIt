package flows

import (
	"strings"
	"testing"
)

func TestTriggerNodes(t *testing.T) {
	form := map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "n": map[string]any{"type": "number", "default": 2.0}}, "required": []any{"name"}}
	g := &Graph{Nodes: []Node{
		{ID: "hook", Name: "Hook", Type: "trigger.webhook", Parameters: map[string]any{"method": "post", "path": "/a/:id", "respond": "respondNode"}},
		{ID: "form", Name: "Form", Type: "trigger.form", Parameters: map[string]any{"path": "/f", "title": "T", "form": form, "afterSubmit": "redirect", "redirect": "https://example.com/done"}},
		{ID: "off", Name: "Off", Type: "trigger.webhook", Parameters: map[string]any{"path": "/off", "respond": "immediately", "responseCode": 200.0}, Settings: NodeSettings{Disabled: true}},
	}}
	mr := managedRoutes(g)
	if len(mr) != 3 || mr[0].Method != "POST" || mr[0].Mode != "sync" || mr[0].Auth != "token" || mr[1].Surface != "form" || mr[1].Reply["redirect"] != "https://example.com/done" ||
		mr[2].Enabled || mr[2].Reply["status"] != 200 {
		t.Fatalf("managed routes: %+v", mr)
	}
	item, err := triggerItem(&g.Nodes[1], map[string]any{"body": map[string]any{"name": "Ada", "other": 1.0}})
	if err != nil || item["name"] != "Ada" || item["n"] != 2.0 || item["other"] != nil || item["submittedAt"] == "" {
		t.Fatalf("form item: %v %v", item, err)
	}
	if _, err := triggerItem(&g.Nodes[1], map[string]any{"body": map[string]any{}}); err == nil {
		t.Fatal("a required field was missing")
	}
	item, _ = triggerItem(&g.Nodes[0], map[string]any{"params": map[string]any{"id": "1"}, "body": "x", "method": "POST"})
	if item["body"] != "x" || item["params"].(map[string]any)["id"] != "1" {
		t.Fatalf("webhook item: %v", item)
	}
	for typ, cases := range map[string]map[*map[string]any]string{
		"trigger.webhook": {
			{"path": "/a/../b"}:                   "give a path",
			{"path": "/a", "responseCode": 500.0}: "2xx",
			{"path": "/a", "method": "BREW"}:      "method",
			{"path": "/a", "timeout": 900.0}:      "1 to 300",
		},
		"trigger.form": {
			{"path": "/f/:x", "title": "T", "form": form}: "give a path",
			{"path": "/f", "form": form}:                  "title",
			{"path": "/f", "title": "T"}:                  "fields",
			{"path": "/f", "title": "T", "form": form, "afterSubmit": "redirect", "redirect": "http://x"}: "https",
		},
		"core.respond": {
			{"respondWith": "binary", "disposition": "x"}: "disposition",
			{"status": 700.0}:           "100 to 599",
			{"respondWith": "redirect"}: "address",
		},
	} {
		for params, want := range cases {
			if p := checkProblems(typ, *params); !strings.Contains(p, want) {
				t.Errorf("%s %v: %q, want %q", typ, *params, p, want)
			}
		}
	}
	if pathShape("/Orders/:id/") != pathShape("orders/:n") {
		t.Fatal("path shapes")
	}
}

func TestRespondNode(t *testing.T) {
	in := []Item{{JSON: map[string]any{"a": 1.0}}, {JSON: map[string]any{"a": 2.0}}}
	run := func(params map[string]any, trigger string) *graphRun {
		t.Helper()
		g := &Graph{Nodes: []Node{{ID: "t", Name: "T", Type: trigger, Parameters: map[string]any{"path": "/x", "title": "T", "form": map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}}}}, {ID: "node", Name: "Node", Type: "core.respond", Parameters: params}}}
		r := testGraphRun(t, g)
		r.p.Trigger = "t"
		r.record(&g.Nodes[1], [][]Item{in})
		c := &NodeCall{r: r, Node: &g.Nodes[1], Path: "node", Inputs: [][]Item{in}, All: in, creds: &nodeCreds{}}
		out, err := nodeTypes["core.respond"].Run(t.Context(), c)
		if err != nil || len(out[0]) != 2 {
			t.Fatalf("respond: %v %v", out, err)
		}
		return r
	}
	r := run(map[string]any{"status": 201.0, "headers": []any{map[string]any{"name": "X-A", "value": "{{ $json.a }}"}}}, "trigger.webhook")
	if resp := r.store.response; resp == nil || resp.Status != 201 || string(resp.Body) != `{"a":1}` || resp.Headers["X-A"] != "1" {
		t.Fatalf("first item: %+v", resp)
	}
	if resp := run(map[string]any{"respondWith": "allItems"}, "trigger.form").store.response; string(resp.Body) != `[{"a":1},{"a":2}]` {
		t.Fatalf("all items: %s", resp.Body)
	}
	if resp := run(map[string]any{"respondWith": "redirect", "redirect": "https://e.com"}, "trigger.webhook").store.response; resp.Status != 302 || resp.Headers["Location"] != "https://e.com" {
		t.Fatalf("redirect: %+v", resp)
	}
	if resp := run(map[string]any{"respondWith": "noData"}, "trigger.webhook").store.response; resp.Status != 204 {
		t.Fatalf("no data: %+v", resp)
	}
	r = run(map[string]any{"respondWith": "text", "text": "hi"}, "trigger.manual")
	if r.store.response != nil || !strings.Contains(r.rec("node").Note, "no one to respond to") {
		t.Fatalf("manual: %+v %q", r.store.response, r.rec("node").Note)
	}
	// A second response in a run is not sent.
	r = run(map[string]any{}, "trigger.webhook")
	if r.respond(t.Context(), *r.store.response) {
		t.Fatal("a second response was kept")
	}
}
