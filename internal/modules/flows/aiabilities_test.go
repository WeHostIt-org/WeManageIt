package flows

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/flows/llm"
)

// nested is Start → Lead, whose tool is the Helper agent, whose tool is
// Add Numbers.
func nested() *Graph {
	g := agentGraph(nil, Node{ID: "helper", Name: "Helper", Type: agentType,
		Parameters: map[string]any{"model": "claude-haiku-5-5"}, Credentials: map[string]string{"credential": "cred-1"}})
	g.Nodes = append(g.Nodes, adder())
	g.Edges = append(g.Edges, Edge{ID: "n1", Source: "helper", SourceHandle: toolsHandle, Target: "add", TargetHandle: toolHandle})
	return g
}

func TestAgentAsATool(t *testing.T) {
	model := newScripted(t,
		claudeReply("tool_use", useBlock("a1", "helper", `{"task":"Add 2 and 3"}`), useBlock("a2", "helper", `{"task":"Say hi"}`)),
		claudeReply("tool_use", useBlock("b1", "add_numbers", `{"a":2,"b":3}`)),
		claudeReply("end_turn", textBlock("It is 5.")),
		claudeReply("end_turn", textBlock("Hi.")),
		claudeReply("end_turn", textBlock("Done: 5, hi.")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	r, _, err := runAgent(t, m, nested(), map[string]any{"chatInput": "go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.rec("agent").outputs[0][0].JSON; got["output"] != "Done: 5, hi." {
		t.Fatalf("output = %v", got)
	}
	// The helper is offered with a task, and works on that alone.
	tool := model.sent[0]["tools"].([]any)[0].(map[string]any)
	if tool["name"] != "helper" || !strings.Contains(fmt.Sprint(tool["input_schema"]), "task") {
		t.Fatalf("tool = %v", tool)
	}
	msgs := model.sent[1]["messages"].([]any)
	if len(msgs) != 1 || !strings.Contains(fmt.Sprint(msgs[0]), "Add 2 and 3") || strings.Contains(fmt.Sprint(msgs[0]), "go]") {
		t.Fatalf("helper's messages = %v", msgs)
	}
	// Its second call is a conversation of its own, not the first's answer.
	if msgs := model.sent[3]["messages"].([]any); len(msgs) != 1 || !strings.Contains(fmt.Sprint(msgs[0]), "Say hi") {
		t.Fatalf("second call's messages = %v", msgs)
	}
	// The caller reads the replies alone.
	back := fmt.Sprint(model.sent[4]["messages"].([]any)[2])
	if !strings.Contains(back, `{"output":"It is 5."}`) || !strings.Contains(back, `{"output":"Hi."}`) || strings.Contains(back, "toolCalls") {
		t.Fatalf("results = %s", back)
	}
	if rec := r.recAt("agent[0]>helper[0]>add"); rec == nil || rec.State != "succeeded" {
		t.Fatalf("the nested tool's record: %+v", rec)
	}
}

func TestAgentNesting(t *testing.T) {
	chain := func(n int) *Graph {
		g := &Graph{Nodes: []Node{{ID: "start", Name: "Start", Type: "trigger.manual"}}, Edges: []Edge{{ID: "e", Source: "start", Target: "a1"}}}
		for i := 1; i <= n; i++ {
			g.Nodes = append(g.Nodes, Node{ID: fmt.Sprint("a", i), Name: fmt.Sprint("Agent ", i), Type: agentType,
				Parameters: map[string]any{"model": "m", "prompt": "x"}, Credentials: map[string]string{"credential": "c"}})
			if i > 1 {
				g.Edges = append(g.Edges, Edge{ID: fmt.Sprint("t", i), Source: fmt.Sprint("a", i-1), SourceHandle: toolsHandle, Target: fmt.Sprint("a", i), TargetHandle: toolHandle})
			}
		}
		return g
	}
	if err := checkGraph(chain(maxAgentDepth)); err != nil {
		t.Fatal(err)
	}
	if err := checkGraph(chain(maxAgentDepth + 1)); err == nil || !strings.Contains(strings.Join(problems(err), " "), "agents deep") {
		t.Fatalf("too deep: %v", err)
	}
	// Two agents that are each other's tool.
	g := chain(3)
	g.Edges = append(g.Edges[:1:1], Edge{ID: "x", Source: "a2", SourceHandle: toolsHandle, Target: "a3", TargetHandle: toolHandle},
		Edge{ID: "y", Source: "a3", SourceHandle: toolsHandle, Target: "a2", TargetHandle: toolHandle})
	if err := checkGraph(g); err == nil || !strings.Contains(strings.Join(problems(err), " "), "a tool of itself") {
		t.Fatalf("a circle: %v", err)
	}
	// An agent that is a tool has no place in the Flow's order.
	g = chain(2)
	g.Nodes = append(g.Nodes, Node{ID: "set", Name: "Set", Type: "core.set", Parameters: map[string]any{"mode": "json", "json": "{}"}})
	g.Edges = append(g.Edges, Edge{ID: "z", Source: "a2", Target: "set"})
	if err := checkGraph(g); err == nil || !strings.Contains(strings.Join(problems(err), " "), "no other connections") {
		t.Fatalf("a tool with a next step: %v", err)
	}
}

func TestAgentEnabledTools(t *testing.T) {
	other := adder()
	other.ID, other.Name = "sub", "Subtract"
	names := func(t *testing.T, value any, input map[string]any) (string, error) {
		model := newScripted(t, claudeReply("end_turn", textBlock("ok")))
		m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
		_, _, err := runAgent(t, m, agentGraph(map[string]any{"enabledTools": value}, adder(), other), input)
		if err != nil {
			return "", err
		}
		var out []string
		list, _ := model.sent[0]["tools"].([]any)
		for _, x := range list {
			out = append(out, str(x.(map[string]any)["name"]))
		}
		return strings.Join(out, " "), nil
	}
	in := map[string]any{"chatInput": "x", "tools": []any{"subtract"}, "none": []any{}}
	for value, want := range map[string]string{"": "add_numbers subtract", "{{ $json.tools }}": "subtract", "add_numbers, subtract": "add_numbers subtract", "{{ $json.none }}": "", "{{ $json.missing }}": "add_numbers subtract"} {
		if got, err := names(t, value, in); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", value, got, err, want)
		}
	}
	if _, err := names(t, "nope", in); err == nil || !strings.Contains(err.Error(), "nope, which is not one") {
		t.Errorf("an unknown tool: %v", err)
	}
}

func TestMCPToolFilters(t *testing.T) {
	srv, _ := mcpServer(t)
	offered := func(t *testing.T, params map[string]any) string {
		model := newScripted(t, claudeReply("end_turn", textBlock("ok")))
		m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}, testClient: srv.Client()}
		p := map[string]any{"url": srv.URL}
		for k, v := range params {
			p[k] = v
		}
		if _, _, err := runAgent(t, m, agentGraph(nil, Node{ID: "mcp", Name: "Docs", Type: mcpType, Parameters: p}), map[string]any{"chatInput": "x"}); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(model.sent[0]["tools"])
		return string(b)
	}
	all := offered(t, nil)
	if !strings.Contains(all, `"lookup"`) {
		t.Fatalf("all = %s", all)
	}
	if got := offered(t, map[string]any{"excludeTools": []any{"lookup", "gone"}}); strings.Contains(got, `"lookup"`) {
		t.Fatalf("lookup was left out, but offered: %s", got)
	}
	g := agentGraph(nil, Node{ID: "mcp", Name: "Docs", Type: mcpType, Parameters: map[string]any{"url": srv.URL, "tools": []any{"a"}, "excludeTools": []any{"b"}}})
	if err := checkGraph(g); err == nil || !strings.Contains(strings.Join(problems(err), " "), "not both") {
		t.Fatalf("both lists: %v", err)
	}
}

func TestAgentWebSearch(t *testing.T) {
	cited := `{"type":"text","text":"It is 5.","citations":[{"type":"web_search_result_location","url":"https://example.com/a","title":"A","encrypted_index":"idx","cited_text":"five"}]}`
	paused := strings.Replace(claudeReply("pause_turn", `{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"five"}}`,
		`{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://example.com/a","title":"A","encrypted_content":"enc","page_age":null}]}`),
		`"output_tokens":10`, `"output_tokens":10,"server_tool_use":{"web_search_requests":2}`, 1)
	model := newScripted(t, paused, claudeReply("tool_use", textBlock("Adding."), useBlock("tu", "add_numbers", `{"a":2,"b":3}`)), claudeReply("end_turn", cited))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	r, _, err := runAgent(t, m, agentGraph(map[string]any{"webSearch": true, "webSearches": 3.0, "searchDomains": []any{"example.com"}}, adder()), map[string]any{"chatInput": "x"})
	if err != nil {
		t.Fatal(err)
	}
	tools, _ := json.Marshal(model.sent[0]["tools"])
	if !strings.Contains(string(tools), `"web_search_20250305"`) || !strings.Contains(string(tools), `"max_uses":3`) || !strings.Contains(string(tools), `"example.com"`) {
		t.Fatalf("tools = %s", tools)
	}
	// The paused turn went back as it came, and so did the search results
	// with the tool's result after them.
	for _, i := range []int{1, 2} {
		b, _ := json.Marshal(model.sent[i]["messages"])
		if !strings.Contains(string(b), `"encrypted_content":"enc"`) || !strings.Contains(string(b), `"server_tool_use"`) {
			t.Fatalf("request %d = %s", i, b)
		}
	}
	got := r.rec("agent").outputs[0][0].JSON
	usage := got["usage"].(map[string]any)
	// Three calls at $4 and $20 per million, and two searches at $10 a
	// thousand.
	if fmt.Sprint(got["sources"]) != "[map[title:A url:https://example.com/a]]" || usage["webSearches"] != int64(2) || usage["costUsd"] != 0.0218 {
		t.Fatalf("got = %v", got)
	}
	// A provider without a search of its own says so.
	m = &Module{Credentials: &fakeCreds{typ: "ai_mistral", base: model.srv.URL}}
	if _, _, err := runAgent(t, m, agentGraph(map[string]any{"webSearch": true}), map[string]any{"chatInput": "x"}); err == nil || !strings.Contains(err.Error(), "no web search of its own") {
		t.Fatalf("err = %v", err)
	}
	if llm.CanSearch("ai_ollama") {
		t.Fatal("Ollama has no web search")
	}
}

func TestGenerateImageNode(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))
	reply := fmt.Sprintf(`{"data":[{"b64_json":%q},{"b64_json":%q}],"usage":{"input_tokens":10,"output_tokens":200}}`, png, png)
	model := newScripted(t, reply, reply)
	fs := &fakeS3{bucket: "files", objects: map[string]fakeObject{}}
	bucket := httptest.NewServer(fs)
	defer bucket.Close()
	rig := newFileRig(t)
	rig.m.Credentials = &fakeCreds{typ: "ai_openai", base: model.srv.URL}
	rig.m.Resources = &fakeResources{res: map[string]credentials.Resource{"b": {ID: "b", Name: "Pictures", Type: "s3", Values: map[string]any{
		"bucket": "files", "endpoint": bucket.URL, "accessKeyId": "AKIDTEST", "secretAccessKey": "s3-secret-key", "pathStyle": true}, AdminSaved: true}}}
	g := &Graph{Nodes: []Node{{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "img", Name: "Picture", Type: "ai.image", Credentials: map[string]string{"credential": "c"}, Parameters: map[string]any{"count": 2.0, "size": "1024x1024"}}},
		Edges: []Edge{{ID: "e", Source: "start", Target: "img"}}}
	r, _, err := runAgent(t, rig.m, g, map[string]any{"prompt": "a cat"})
	if err != nil {
		t.Fatal(err)
	}
	if body := model.sent[0]; body["prompt"] != "a cat" || body["n"] != 2.0 || body["size"] != "1024x1024" || body["response_format"] != nil {
		t.Fatalf("sent %v", body)
	}
	// Each picture is an item with a file of the run.
	items := r.rec("img").outputs[0]
	if len(items) != 2 || items[1].Binary["image"].FileName != "image-1-2.png" || items[0].Binary["image"].MimeType != "image/png" {
		t.Fatalf("items = %+v", items)
	}
	// With a bucket nothing is kept in the run.
	g.Nodes[1].Parameters["store"] = "bucket"
	if err := checkGraph(g); err == nil || !strings.Contains(strings.Join(problems(err), " "), "S3 bucket") {
		t.Fatalf("no bucket: %v", err)
	}
	if !changesThings(&g.Nodes[1]) {
		t.Fatal("an evaluation must not write to a bucket")
	}
	g.Nodes[1].Credentials["storage"], g.Nodes[1].Parameters["folder"] = "b", "cats/{{ $json.prompt }}"
	if r, _, err = runAgent(t, rig.m, g, map[string]any{"prompt": "tabby"}); err != nil {
		t.Fatal(err)
	}
	items = r.rec("img").outputs[0]
	info, _ := items[0].JSON["image"].(map[string]any)
	if o := fs.objects["cats/tabby/image-1-1.png"]; o.ctype != "image/png" || len(fs.objects) != 2 || info["key"] != "cats/tabby/image-1-1.png" || len(items[0].Binary) != 0 {
		t.Fatalf("objects %v, item %+v", fs.objects, items[0])
	}
}
