package flows

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// The samples in testdata/n8n are workflows we wrote in the export
// format, to cover the conversions; none is copied from n8n.

func importSample(t *testing.T, name string) N8nImport {
	t.Helper()
	b, err := os.ReadFile("testdata/n8n/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ImportN8n(b)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return r
}

// importedEdges lists edges as "source[handle]->target[handle]" by node
// name, sorted.
func importedEdges(g Graph) []string {
	names := map[string]string{}
	for _, n := range g.Nodes {
		names[n.ID] = n.Name
	}
	var out []string
	for _, e := range g.Edges {
		out = append(out, fmt.Sprintf("%s[%s]->%s[%s]", names[e.Source], e.SourceHandle, names[e.Target], e.TargetHandle))
	}
	slices.Sort(out)
	return out
}

func importedNode(t *testing.T, r N8nImport, name string) (Node, ImportedNode) {
	t.Helper()
	for i, n := range r.Graph.Nodes {
		if n.Name == name {
			return n, r.Nodes[i]
		}
	}
	t.Fatalf("no node %q", name)
	return Node{}, ImportedNode{}
}

func TestImportN8nSamples(t *testing.T) {
	cases := []struct {
		sample      string
		types       map[string]string
		results     map[string]string
		edges       []string
		credentials int
		warnings    []string
		problems    []string
	}{{
		sample: "ticket-triage",
		types: map[string]string{"Incoming ticket": "trigger.webhook", "Is it urgent?": "core.if", "Tag as urgent": "core.set", "Open desk ticket": "core.http",
			"Post to chat": placeholderType, "Reply": "core.respond", "Log failure": "core.noop", "Every 15 minutes": "trigger.schedule"},
		results: map[string]string{"Incoming ticket": importNote, "Is it urgent?": importConverted, "Tag as urgent": importConverted, "Open desk ticket": importNote,
			"Post to chat": importUnconverted, "Reply": importConverted, "Log failure": importConverted, "Every 15 minutes": importNote},
		edges: []string{
			"Incoming ticket[]->Is it urgent?[]",
			"Is it urgent?[]->Tag as urgent[]",
			"Is it urgent?[false]->Reply[]",
			"Open desk ticket[]->Post to chat[]",
			"Open desk ticket[error]->Log failure[]",
			"Tag as urgent[]->Open desk ticket[]",
		},
		credentials: 3,
		problems:    []string{"Node Open desk ticket: choose the Credential"},
	}, {
		sample: "batch-loop",
		types: map[string]string{"Start": "trigger.manual", "List hosts": "core.code", "In batches": "core.loop", "Ping": "core.code", "Pause": "core.wait",
			"Collect": "core.aggregate", "Only failures": "core.filter", "First five": "core.limit", "By host": "core.sort"},
		edges: []string{
			"Collect[]->Only failures[]",
			"First five[]->By host[]",
			"In batches[]->Ping[]",
			"In batches[done]->Collect[]",
			"List hosts[]->In batches[]",
			"Only failures[]->First five[]",
			"Pause[]->In batches[back]",
			"Ping[]->Pause[]",
			"Start[]->List hosts[]",
		},
	}, {
		sample: "routing",
		types: map[string]string{"Request form": "trigger.form", "Which system": "core.switch", "Grant VPN": "core.subflow", "Grant Git": "core.code",
			"Draft reply": placeholderType, "Model": placeholderType, "Unknown system": "core.stopAndError", "Join": "core.merge",
			"Count by system": "core.summarize", "Community thing": placeholderType},
		results: map[string]string{"Draft reply": importUnconverted, "Model": importUnconverted, "Community thing": importUnconverted, "Unknown system": importConverted},
		edges: []string{
			"Count by system[]->Community thing[]",
			"Grant Git[]->Join[in1]",
			"Grant VPN[]->Join[]",
			"Join[]->Count by system[]",
			"Request form[]->Which system[]",
			"Which system[]->Grant VPN[]",
			"Which system[fallback]->Unknown system[]",
			"Which system[out1]->Grant Git[]",
			"Which system[out2]->Draft reply[]",
		},
		credentials: 1,
		warnings:    []string{"Connections of these kinds were left out, as AI sub-nodes are not imported: ai_languageModel"},
		problems:    []string{"Node Grant VPN: choose the Flow to run"},
	}, {
		sample: "older-nodes",
		types: map[string]string{"Go": "trigger.manual", "Check size": "core.if", "Mark": "core.set", "Double": "core.code", "Stamp": "core.code",
			"Pair up": "core.merge", "Route": "core.switch"},
		edges: []string{
			"Check size[]->Mark[]",
			"Check size[false]->Double[]",
			"Double[]->Stamp[]",
			"Go[]->Check size[]",
			"Mark[]->Pair up[]",
			"Pair up[]->Route[]",
			"Stamp[]->Pair up[in1]",
		},
	}}
	for _, tc := range cases {
		t.Run(tc.sample, func(t *testing.T) {
			r := importSample(t, tc.sample)
			if len(r.Graph.Nodes) != len(tc.types) || len(r.Nodes) != len(tc.types) {
				t.Fatalf("%d nodes, want %d", len(r.Graph.Nodes), len(tc.types))
			}
			for name, typ := range tc.types {
				n, rec := importedNode(t, r, name)
				if n.Type != typ {
					t.Errorf("%s is %s, want %s", name, n.Type, typ)
				}
				if want := tc.results[name]; want != "" && rec.Result != want {
					t.Errorf("%s: %s %v, want %s", name, rec.Result, rec.Notes, want)
				}
				if (n.Type == placeholderType && rec.Result == importUnconverted) != n.Settings.Disabled && name != "Log failure" {
					t.Errorf("%s: disabled %v with result %s", name, n.Settings.Disabled, rec.Result)
				}
			}
			if got := importedEdges(r.Graph); !slices.Equal(got, tc.edges) {
				t.Errorf("edges\n got %q\nwant %q", got, tc.edges)
			}
			if len(r.Credentials) != tc.credentials {
				t.Errorf("credentials %q, want %d", r.Credentials, tc.credentials)
			}
			if !slices.Equal(r.Warnings, append([]string{}, tc.warnings...)) {
				t.Errorf("warnings %q, want %q", r.Warnings, tc.warnings)
			}
			if !slices.Equal(r.Problems, append([]string{}, tc.problems...)) {
				t.Errorf("problems %q, want %q", r.Problems, tc.problems)
			}
		})
	}
}

func TestImportN8nParameters(t *testing.T) {
	r := importSample(t, "ticket-triage")
	if r.Name != "Ticket triage" {
		t.Errorf("name %q", r.Name)
	}
	hook, rec := importedNode(t, r, "Incoming ticket")
	if jsonString(hook.Parameters) != `{"auth":"token","method":"POST","path":"/tickets/new","respond":"respondNode"}` {
		t.Errorf("webhook %s", jsonString(hook.Parameters))
	}
	if len(rec.Notes) != 2 || !strings.Contains(hook.Settings.Notes, "Imported: Its address changes") {
		t.Errorf("webhook notes %q / %q", rec.Notes, hook.Settings.Notes)
	}
	test, _ := importedNode(t, r, "Is it urgent?")
	if want := `{"conditions":{"combinator":"or","conditions":[{"left":"{{ $json.body.priority }}","operator":"string:equals","right":"high"},{"left":"{{ $json.body.customers }}","operator":"number:gte","right":100}],"ignoreCase":true,"looseTypes":true},"mode":"conditions"}`; jsonString(test.Parameters) != want {
		t.Errorf("if\n got %s\nwant %s", jsonString(test.Parameters), want)
	}
	set, _ := importedNode(t, r, "Tag as urgent")
	if want := `{"fields":[{"name":"queue","type":"string","value":"on-call"},{"name":"summary","type":"string","value":"{{ $json.body.title }} ({{ $('Incoming ticket').item.json.body.id }})"},{"name":"score","type":"number","value":"9"}],"include":"all","mode":"manual"}`; jsonString(set.Parameters) != want {
		t.Errorf("set\n got %s\nwant %s", jsonString(set.Parameters), want)
	}
	http, _ := importedNode(t, r, "Open desk ticket")
	if want := `{"authentication":"credential","bodyType":"json","headers":[{"name":"X-Source","value":"flows"}],"json":"{{ ({\"queue\": $json.queue, \"notify\": \"yes\"}) }}","method":"POST","timeout":15,"url":"https://desk.example.com/api/tickets/{{ $json.body.id }}"}`; jsonString(http.Parameters) != want {
		t.Errorf("http\n got %s\nwant %s", jsonString(http.Parameters), want)
	}
	if s := http.Settings; s.OnError != "errorOutput" || s.Retry == nil || s.Retry.Attempts != 3 || s.Retry.Seconds != 2 || len(http.Credentials) != 0 {
		t.Errorf("http settings %+v %v credentials %v", s, s.Retry, http.Credentials)
	}
	reply, _ := importedNode(t, r, "Reply")
	if want := `{"headers":[{"name":"Content-Type","value":"application/json"}],"respondWith":"text","status":202,"text":"{\"accepted\": true}"}`; jsonString(reply.Parameters) != want {
		t.Errorf("respond\n got %s\nwant %s", jsonString(reply.Parameters), want)
	}
	if len(r.Graph.Notes) != 1 || r.Graph.Notes[0].Text != "## Triage\nUrgent tickets page on-call." || r.Graph.Notes[0].Width != 320 {
		t.Errorf("notes %+v", r.Graph.Notes)
	}
	if want := []string{"Incoming ticket: Ticket desk header (httpHeaderAuth)", "Open desk ticket: Desk API key (httpHeaderAuth)", "Post to chat: Ops chat (slackApi)"}; !slices.Equal(r.Credentials, want) {
		t.Errorf("credentials %q", r.Credentials)
	}

	r = importSample(t, "routing")
	form, rec := importedNode(t, r, "Request form")
	if want := `{"description":"Ask for access to a system.","form":{"properties":{"Badge_photo":{"title":"Badge photo","type":"string"},"Days_needed":{"title":"Days needed","type":"number"},"Email":{"format":"email","title":"Email","type":"string"},"System":{"enum":["VPN","Git","Mail"],"title":"System","type":"string"}},"required":["Email","System"],"type":"object","x-wmi-order":["Email","System","Days_needed","Badge_photo"]},"path":"/access-request","title":"Access request"}`; jsonString(form.Parameters) != want {
		t.Errorf("form\n got %s\nwant %s", jsonString(form.Parameters), want)
	}
	if len(rec.Notes) != 3 {
		t.Errorf("form notes %q", rec.Notes)
	}
	sw, _ := importedNode(t, r, "Which system")
	rules, _ := sw.Parameters["rules"].([]any)
	if len(rules) != 3 || sw.Parameters["fallback"] != true || rules[0].(map[string]any)["name"] != "VPN" {
		t.Errorf("switch %s", jsonString(sw.Parameters))
	}
	py, _ := importedNode(t, r, "Grant Git")
	if py.Parameters["mode"] != "runtime" || py.Parameters["language"] != "python3" {
		t.Errorf("python %s", jsonString(py.Parameters))
	}
	join, _ := importedNode(t, r, "Join")
	if want := `{"field1":"Email","field2":"","join":"outer","mode":"combineByKey"}`; jsonString(join.Parameters) != want {
		t.Errorf("merge %s", jsonString(join.Parameters))
	}
	stop, _ := importedNode(t, r, "Unknown system")
	if stop.Parameters["message"] != "No system called {{ $json.System }}" {
		t.Errorf("stop %s", jsonString(stop.Parameters))
	}

	r = importSample(t, "older-nodes")
	test, _ = importedNode(t, r, "Check size")
	if want := `{"conditions":{"combinator":"or","conditions":[{"left":"{{ $json.kind }}","operator":"string:notEquals","right":"temp"},{"left":"{{ $json.size }}","operator":"number:gt","right":10}]},"mode":"conditions"}`; jsonString(test.Parameters) != want {
		t.Errorf("if v1\n got %s\nwant %s", jsonString(test.Parameters), want)
	}
	mark, _ := importedNode(t, r, "Mark")
	if want := `{"fields":[{"name":"label","type":"string","value":"big"},{"name":"rank","type":"number","value":"1"}],"include":"none","mode":"manual"}`; jsonString(mark.Parameters) != want {
		t.Errorf("set v2 %s", jsonString(mark.Parameters))
	}
	_, rec = importedNode(t, r, "Stamp")
	if !slices.ContainsFunc(rec.Notes, func(n string) bool { return strings.Contains(n, "$workflow") }) {
		t.Errorf("stamp notes %q", rec.Notes)
	}
	pair, _ := importedNode(t, r, "Pair up")
	if want := `{"field1":"id","field2":"ref","mode":"combineByKey"}`; jsonString(pair.Parameters) != want {
		t.Errorf("merge v2 %s", jsonString(pair.Parameters))
	}
}

func TestImportN8nSettings(t *testing.T) {
	r, err := ImportN8n([]byte(`{"nodes": [
		{"name": "A", "type": "n8n-nodes-base.manualTrigger", "position": [1, 2]},
		{"name": "B", "type": "n8n-nodes-base.noOp", "disabled": true, "notes": "keep me", "alwaysOutputData": true, "executeOnce": true, "continueOnFail": true},
		{"name": "C", "type": "n8n-nodes-base.noOp", "onError": "continueRegularOutput", "retryOnFail": true},
		{"name": "C", "type": "n8n-nodes-base.noOp"},
		{"name": "9 lives", "type": "n8n-nodes-base.jira", "onError": "continueErrorOutput"}
	], "connections": {
		"A": {"main": [[{"node": "B", "type": "main", "index": 0}, {"node": "Gone", "type": "main", "index": 0}], [{"node": "C", "type": "main", "index": 0}]]},
		"Nobody": {"main": [[{"node": "B", "type": "main", "index": 0}]]},
		"B": {"main": [[{"node": "C", "type": "main", "index": 3}]]}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	g := r.Graph
	if g.Nodes[0].Position != [2]float64{1, 2} || g.Nodes[0].ID != "a" {
		t.Errorf("A %+v", g.Nodes[0])
	}
	if s := g.Nodes[1].Settings; !s.Disabled || s.Notes != "keep me" || !s.AlwaysOutputData || !s.ExecuteOnce || s.OnError != "continue" {
		t.Errorf("B settings %+v", s)
	}
	if s := g.Nodes[2].Settings; s.OnError != "continue" || s.Retry == nil || s.Retry.Attempts != 2 {
		t.Errorf("C settings %+v", s)
	}
	if g.Nodes[3].Name != "C 2" || g.Nodes[3].ID != "c_2" {
		t.Errorf("duplicate name became %q / %q", g.Nodes[3].Name, g.Nodes[3].ID)
	}
	if n := g.Nodes[4]; n.ID != "n_9_lives" || n.Type != placeholderType || !n.Settings.Disabled || n.Settings.OnError != "" {
		t.Errorf("placeholder %+v", n)
	}
	want := []string{
		`Connections from "Nobody" were left out: there is no node with that name`,
		`A connection from A to "Gone" was left out: there is no node with that name`,
		"A: output 2 has no equivalent, so its connections were left out",
		"A connection from B into input 4 of C was left out: C has 1",
	}
	got := slices.Clone(r.Warnings)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("warnings\n got %q\nwant %q", got, want)
	}
	if e := importedEdges(g); !slices.Equal(e, []string{"A[]->B[]"}) {
		t.Errorf("edges %q", e)
	}
}

func TestImportN8nRejects(t *testing.T) {
	big := `{"nodes":[` + strings.Repeat(`{"name":"x","type":"n8n-nodes-base.noOp"},`, maxNodes) + `{"name":"x","type":"n8n-nodes-base.noOp"}]}`
	for _, tc := range []struct{ in, want string }{
		{"not json", "paste the JSON of one exported workflow"},
		{`[{"name": "a list"}]`, "paste the JSON of one exported workflow"},
		{`{"name": "empty"}`, "this JSON has no nodes; export one workflow and paste all of it"},
		{big, fmt.Sprintf("a Flow has at most %d nodes; this workflow has %d", maxNodes, maxNodes+1)},
		{`{"nodes": [], "pad": "` + strings.Repeat("x", maxImportSize) + `"}`, "the workflow is larger than 2 MB"},
	} {
		if _, err := ImportN8n([]byte(tc.in)); err == nil || err.Error() != tc.want {
			t.Errorf("%.30s: %v, want %s", tc.in, err, tc.want)
		}
	}
	r, err := ImportN8n([]byte(`{"nodes": []}`))
	if err != nil || len(r.Graph.Nodes) != 0 || r.Nodes == nil || r.Warnings == nil {
		t.Errorf("empty workflow %+v %v", r, err)
	}
}

// An export may hold credential data when someone exported it decrypted;
// none of it may reach the import.
func TestImportN8nDropsCredentialData(t *testing.T) {
	r, err := ImportN8n([]byte(`{"nodes": [{"name": "Call", "type": "n8n-nodes-base.httpRequest", "typeVersion": 4,
		"parameters": {"url": "https://example.com", "authentication": "genericCredentialType"},
		"credentials": {"httpHeaderAuth": {"id": "1", "name": "Key", "data": {"value": "s3cr3t-token"}}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "s3cr3t") {
		t.Fatalf("credential data leaked: %s", b)
	}
	if !slices.Equal(r.Credentials, []string{"Call: Key (httpHeaderAuth)"}) {
		t.Errorf("credentials %q", r.Credentials)
	}
}

func TestN8nImportersMapToNodeTypes(t *testing.T) {
	n8nMu.RLock()
	defer n8nMu.RUnlock()
	if len(n8nImporters) < 30 {
		t.Errorf("only %d importers", len(n8nImporters))
	}
	for exported, imp := range n8nImporters {
		if _, ok := nodeType(imp.typ); !ok {
			t.Errorf("%s maps to unknown node type %s", exported, imp.typ)
		}
	}
}
