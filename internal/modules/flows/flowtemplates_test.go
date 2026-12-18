package flows

import (
	"slices"
	"strings"
	"testing"
)

// Built-in templates are complete apart from what they ask people to
// fill in: every problem the graph check finds names a node their Fill
// list names, and nothing else is wrong.
func TestBuiltInTemplates(t *testing.T) {
	list, err := builtInTemplates()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 13 {
		t.Fatalf("%d built-in templates, want 13", len(list))
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for _, tpl := range list {
		if !strings.HasPrefix(tpl.ID, builtInPrefix) || ids[tpl.ID] || names[tpl.Name] {
			t.Errorf("%s: duplicate or bad ID or name", tpl.ID)
		}
		ids[tpl.ID], names[tpl.Name] = true, true
		in := TemplateInput{Name: tpl.Name, Description: tpl.Description, Category: tpl.Category, Graph: &tpl.Graph}
		if msg := checkTemplateInput(&in); msg != "" || tpl.Category == "" || len(tpl.Fill) == 0 {
			t.Errorf("%s: %q, category %q, fill %q", tpl.ID, msg, tpl.Category, tpl.Fill)
		}
		g := tpl.Graph
		if err := checkGraph(&g); err != nil {
			for _, p := range problems(err) {
				if !slices.ContainsFunc(tpl.Fill, func(f string) bool {
					node, _, _ := strings.Cut(f, ":")
					return strings.HasPrefix(p, "Node "+node+":")
				}) {
					t.Errorf("%s: %s", tpl.ID, p)
				}
			}
		}
		if g := templateGraph(tpl.Graph); jsonString(g) != jsonString(tpl.Graph) {
			t.Errorf("%s keeps something a template drops", tpl.ID)
		}
	}
	approve := list[0]
	if approve.ID != "builtin:approve-then-run-action" || len(approve.Needs) != 1 || approve.Needs[0] != (TemplateNeed{Kind: "infrastructure", Label: "Run Action", Installed: true}) {
		t.Errorf("approve template needs %+v", approve.Needs)
	}
}

func TestTemplateGraphDropsSecrets(t *testing.T) {
	g := Graph{
		Nodes: []Node{
			{ID: "http", Name: "HTTP", Type: "core.http", Credentials: map[string]string{"credential": "cred-1"}, Parameters: map[string]any{"url": "https://example.com"}},
			{ID: "sign", Name: "Sign", Type: "core.crypto", Parameters: map[string]any{"action": "hmac", "key": "hunter2", "value": "x"}},
		},
		PinData:  map[string][]Item{"http": items(map[string]any{"a": 1.0})},
		Settings: GraphSettings{ErrorFlow: "flow-9", Concurrency: 2},
	}
	out := templateGraph(g)
	s := jsonString(out)
	for _, leaked := range []string{"cred-1", "hunter2", "flow-9", "pinData"} {
		if strings.Contains(s, leaked) {
			t.Errorf("template keeps %s: %s", leaked, s)
		}
	}
	if out.Settings.Concurrency != 2 || out.Nodes[0].Parameters["url"] != "https://example.com" || g.Nodes[1].Parameters["key"] != "hunter2" {
		t.Errorf("template graph %s, original %v", s, g.Nodes[1].Parameters)
	}
}

func TestTemplateNeeds(t *testing.T) {
	g := Graph{Nodes: []Node{
		{Type: "trigger.manual"}, {Type: "wmi.stack"}, {Type: "wmi.stack"}, {Type: "wmi.procedure"},
		{Type: "plugin:gone:thing"}, {Type: "wmi.alert"},
	}}
	want := []TemplateNeed{
		{Kind: "infrastructure", Label: "Stack", Installed: true},
		{Kind: "infrastructure", Label: "Run Procedure", Installed: true},
		{Kind: "plugin", Label: "plugin:gone:thing", Installed: false},
	}
	if got := templateNeeds(&g); !slices.Equal(got, want) {
		t.Errorf("needs %+v, want %+v", got, want)
	}
}

func TestCheckTemplateInput(t *testing.T) {
	one := &Graph{Nodes: []Node{{ID: "a", Name: "A", Type: "core.noop"}}}
	for _, tc := range []struct {
		in   TemplateInput
		want string
	}{
		{TemplateInput{Name: "  Fine  ", Graph: one}, ""},
		{TemplateInput{Name: " "}, "Give the template a name of up to 80 characters"},
		{TemplateInput{Name: strings.Repeat("n", 81)}, "Give the template a name of up to 80 characters"},
		{TemplateInput{Name: "A", Description: strings.Repeat("d", 1001)}, "Keep the description to 1000 characters"},
		{TemplateInput{Name: "A", Category: strings.Repeat("c", 41)}, "Keep the category to 40 characters"},
		{TemplateInput{Name: "A", Graph: &Graph{}}, "A template needs at least one node"},
	} {
		if got := checkTemplateInput(&tc.in); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.in, got, tc.want)
		}
	}
}
