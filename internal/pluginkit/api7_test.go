package pluginkit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// nodesFiles are the example node plugin's files.
var nodesFiles = map[string]bool{"handlers/main.ts": true, "icons/tickets.svg": true}

// parse7 reads the example node plugin, changed by change.
func parse7(t *testing.T, change func(m map[string]any)) *Manifest {
	t.Helper()
	b, err := os.ReadFile("testdata/nodes/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(raw)
	}
	b, _ = json.Marshal(raw)
	m, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAPI7Valid(t *testing.T) {
	m := parse7(t, nil)
	if p := m.Problems(nodesFiles); len(p) != 0 {
		t.Fatalf("valid API 7 manifest: %v", p)
	}
	n, ok := m.NodeByID("ticket")
	if !ok || n.NodeVersion() != 1 || len(n.Operations) != 3 {
		t.Fatalf("node: %+v", n)
	}
	o, _ := n.Operation("create")
	if m.DefaultAction(o) != "write" || o.Parameters[1].Options[0].Label != "Low" {
		t.Fatalf("operation: %+v", o)
	}
	if o, _ := n.Operation("list"); o.Parameters[1].Options[0] != (NodeOption{Value: "open"}) {
		t.Fatalf("plain options: %+v", o.Parameters[1].Options)
	}
	if NodeType(m.ID, "ticket") != "plugin:dev.example.tickets:ticket" {
		t.Fatal("node type name")
	}
	if p, id, ok := ParseNodeType("plugin:dev.example.tickets:ticket"); !ok || p != m.ID || id != "ticket" {
		t.Fatal("parse node type")
	}
	if _, _, ok := ParseNodeType("http.request"); ok {
		t.Fatal("a Core node is not a plugin node")
	}
}

// TestAPI7Compatibility checks API 7's fields need api 7, and that API 6
// manifests are unchanged.
func TestAPI7Compatibility(t *testing.T) {
	if p := parse6(t, nil).Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("API 6 manifest under API 7 Core: %v", p)
	}
	for name, change := range map[string]func(map[string]any){
		"nodes":       func(m map[string]any) { m["api"] = 6; delete(m, "icon"); delete(m, "credentials") },
		"credentials": func(m map[string]any) { m["api"] = 6; delete(m, "icon"); delete(m, "nodes") },
		"icon":        func(m map[string]any) { m["api"] = 6; delete(m, "nodes"); delete(m, "credentials") },
		"node mode": func(m map[string]any) {
			m["api"] = 6
			delete(m, "icon")
			delete(m, "nodes")
			delete(m, "credentials")
		},
	} {
		p := strings.Join(parse7(t, change).Problems(nodesFiles), "; ")
		if !strings.Contains(p, "need api 7") {
			t.Errorf("%s with api 6: %s", name, p)
		}
	}
	if API != 7 {
		t.Fatalf("API is %d", API)
	}
}

func TestAPI7Problems(t *testing.T) {
	node := func(m map[string]any) map[string]any { return m["nodes"].([]any)[0].(map[string]any) }
	op := func(m map[string]any, i int) map[string]any { return node(m)["operations"].([]any)[i].(map[string]any) }
	cred := func(m map[string]any) map[string]any { return m["credentials"].([]any)[0].(map[string]any) }
	for want, change := range map[string]func(map[string]any){
		"is not in the plugin":           func(m map[string]any) { m["icon"] = "icons/missing.svg" },
		"an .svg file inside the plugin": func(m map[string]any) { m["icon"] = "../x.svg" },
		"must also be in egress":         func(m map[string]any) { cred(m)["hosts"] = []any{"other.example.com"} },
		"which must be a secret field": func(m map[string]any) {
			cred(m)["fields"] = []any{map[string]any{"id": "key", "label": "Key", "type": "text"}}
		},
		"give auth or oauth2, not both": func(m map[string]any) {
			cred(m)["oauth2"] = map[string]any{"tokenUrl": "https://a.example.com/t", "authUrl": "https://a.example.com/a"}
		},
		"is an absolute https address": func(m map[string]any) {
			delete(cred(m), "auth")
			cred(m)["oauth2"] = map[string]any{"tokenUrl": "http://a/t", "grant": "client_credentials"}
		},
		"is not one of the plugin's credential": func(m map[string]any) {
			node(m)["credentials"] = []any{map[string]any{"name": "auth", "types": []any{"nope"}}}
		},
		"declare 1-100 operations":              func(m map[string]any) { node(m)["operations"] = []any{} },
		"give a handler or a request, not both": func(m map[string]any) { op(m, 2)["request"] = map[string]any{"url": "/x"} },
		"must be a node handler":                func(m map[string]any) { op(m, 2)["handler"] = "projects" },
		"is a secret; Core adds secrets":        func(m map[string]any) { op(m, 0)["request"] = map[string]any{"url": "/t?k={{ $credential.key }}"} },
		"unbalanced {{ }}":                      func(m map[string]any) { op(m, 0)["request"] = map[string]any{"url": "/t/{{ $parameter.project"} },
		"send in path needs {id} in the url": func(m map[string]any) {
			op(m, 1)["parameters"].([]any)[0].(map[string]any)["send"] = map[string]any{"in": "path", "name": "id"}
		},
		"a GET request has no body": func(m map[string]any) { op(m, 1)["request"] = map[string]any{"method": "GET", "url": "/tickets"} },
		"cursor is the path": func(m map[string]any) {
			delete(op(m, 0)["response"].(map[string]any)["pagination"].(map[string]any), "cursor")
		},
		"showWhen names \"nope\"": func(m map[string]any) {
			op(m, 1)["parameters"].([]any)[1].(map[string]any)["showWhen"] = map[string]any{"nope": []any{true}}
		},
		"not operation or a node setting": func(m map[string]any) { op(m, 1)["parameters"].([]any)[0].(map[string]any)["name"] = "operation" },
		"action is read, write or infra":  func(m map[string]any) { op(m, 1)["action"] = "delete" },
		"approval is for write and infra": func(m map[string]any) { op(m, 0)["approval"] = "required" },
		"is not in egress":                func(m map[string]any) { node(m)["request"] = map[string]any{"baseUrl": "https://evil.example.net/v1"} },
		"Core sets Host, Authorization": func(m map[string]any) {
			node(m)["request"] = map[string]any{"baseUrl": "https://api.example.com/v1", "headers": map[string]any{"Authorization": "x"}}
		},
		"give exactly one of poll, webhook or": func(m map[string]any) { m["nodes"].([]any)[2].(map[string]any)["trigger"] = map[string]any{} },
		"is not one of the plugin's events": func(m map[string]any) {
			m["nodes"].([]any)[2].(map[string]any)["trigger"] = map[string]any{"event": "nope"}
		},
		"dedupe or since tells new items": func(m map[string]any) {
			delete(m["nodes"].([]any)[1].(map[string]any)["trigger"].(map[string]any)["poll"].(map[string]any), "dedupe")
		},
		"subscribe and unsubscribe go together": func(m map[string]any) {
			m["nodes"].([]any)[2].(map[string]any)["trigger"] = map[string]any{"webhook": map[string]any{"verify": "token", "subscribe": "close"}}
		},
		"ids are unique, start with a lowercase": func(m map[string]any) { m["nodes"].([]any)[1].(map[string]any)["id"] = "ticket" },
	} {
		p := strings.Join(parse7(t, change).Problems(nodesFiles), "; ")
		if !strings.Contains(p, want) {
			t.Errorf("want %q in: %s", want, p)
		}
	}
}

func TestAPI7DefaultAction(t *testing.T) {
	m := &Manifest{Category: "dns", Handlers: map[string]Handler{"r": {Mode: "read"}, "n": {Mode: "node"}}}
	for _, c := range []struct {
		o    Operation
		want string
	}{
		{Operation{Request: &Request{}}, "read"},
		{Operation{Request: &Request{Method: "DELETE"}}, "infra"},
		{Operation{Handler: "n"}, "infra"},
		{Operation{Handler: "r"}, "read"},
		{Operation{Handler: "n", Action: "write"}, "write"},
	} {
		if got := m.DefaultAction(c.o); got != c.want {
			t.Errorf("%+v: %s, want %s", c.o, got, c.want)
		}
	}
	m.Category = "support"
	if m.DefaultAction(Operation{Request: &Request{Method: "POST"}}) != "write" {
		t.Fatal("a support plugin's write is a write")
	}
}

func TestAPI7MergeRequests(t *testing.T) {
	r := MergeRequests(&Request{BaseURL: "https://a", Headers: map[string]string{"A": "1"}, Query: map[string]any{"x": 1}},
		&Request{URL: "/b", Method: "POST", Headers: map[string]string{"B": "2"}})
	if r.BaseURL != "https://a" || r.URL != "/b" || r.Method != "POST" || len(r.Headers) != 2 || r.Query["x"] != 1 {
		t.Fatalf("merged: %+v", r)
	}
}

func TestCheckIcon(t *testing.T) {
	good, _ := os.ReadFile("testdata/nodes/icons/tickets.svg")
	if err := CheckIcon(good); err != nil {
		t.Fatalf("good icon: %v", err)
	}
	for _, bad := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><image href="https://evil.example/x.png"/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><foreignObject/></svg>`,
		`<svg xmlns="http://www.w3.org/2000/svg"><a href="javascript:alert(1)"><path d=""/></a></svg>`,
		`<!DOCTYPE svg [<!ENTITY x "y">]><svg/>`,
		`<html/>`,
		strings.Repeat(" ", 70000),
	} {
		if CheckIcon([]byte(bad)) == nil {
			t.Errorf("accepted %.60q", bad)
		}
	}
}

func TestAPI7Bundle(t *testing.T) {
	b, err := Load(os.DirFS("testdata/nodes"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	b.Files["icons/tickets.svg"] = []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="x()"/>`)
	if _, err := fromFiles(b.Files); err == nil || !strings.Contains(err.Error(), "event handlers") {
		t.Fatalf("unsafe icon packed: %v", err)
	}
}

func TestAPI7Grants(t *testing.T) {
	g := strings.Join(parse7(t, nil).Grants(), " ")
	for _, want := range []string{"credential:apiKey:api.example.com", "node:ticket:create:write", "node:ticket:close:write"} {
		if !strings.Contains(g, want) {
			t.Errorf("grants lack %s: %s", want, g)
		}
	}
	if strings.Contains(g, "node:ticket:list") {
		t.Errorf("a read is not a grant: %s", g)
	}
}
