package flows

import (
	"strings"
	"testing"
)

// TestParsePluginTemplate: a plugin's Flow template file is read from the
// Builder's copied-nodes form into a template, its fill list joined to the
// description; a file of another kind, with no nodes, with duplicate node
// IDs or with a connection to a node it lacks is refused. What the
// library keeps drops credentials as every template does.
func TestParsePluginTemplate(t *testing.T) {
	good := `{"kind":"wemanageit/flow-nodes","name":"Safe Restart","description":"Restarts a server.","fill":["Restart: the connection"],
 "nodes":[{"id":"start","name":"Start","type":"trigger.manual","position":[0,0],"settings":{}},
 {"id":"http","name":"HTTP","type":"core.http","position":[260,0],"parameters":{"url":"https://example.com"},"credentials":{"credential":"cred-1"},"settings":{}}],
 "edges":[{"id":"e1","source":"start","target":"http"}]}`
	in, err := parsePluginTemplate([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if in.Name != "Safe Restart" || in.Description != "Restarts a server. Set before it runs: Restart: the connection." || len(in.Graph.Nodes) != 2 || len(in.Graph.Edges) != 1 {
		t.Fatalf("parsed %+v", in)
	}
	if g := templateGraph(*in.Graph); g.Nodes[1].Credentials != nil {
		t.Fatal("a plugin's template keeps no credentials")
	}
	for name, c := range map[string]struct{ raw, want string }{
		"not json":     {`{`, "not JSON"},
		"other kind":   {`{"kind":"n8n","name":"X","nodes":[{"id":"a","name":"A","type":"trigger.manual"}]}`, "kind must be"},
		"no nodes":     {`{"kind":"wemanageit/flow-nodes","name":"X","nodes":[]}`, "at least one node"},
		"no name":      {`{"kind":"wemanageit/flow-nodes","name":"","nodes":[{"id":"a","name":"A","type":"trigger.manual"}]}`, "Give the template a name"},
		"duplicate id": {`{"kind":"wemanageit/flow-nodes","name":"X","nodes":[{"id":"a","name":"A","type":"t"},{"id":"a","name":"B","type":"t"}]}`, "its own id"},
		"loose edge":   {`{"kind":"wemanageit/flow-nodes","name":"X","nodes":[{"id":"a","name":"A","type":"t"}],"edges":[{"id":"e","source":"a","target":"z"}]}`, "does not have"},
	} {
		if _, err := parsePluginTemplate([]byte(c.raw)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
