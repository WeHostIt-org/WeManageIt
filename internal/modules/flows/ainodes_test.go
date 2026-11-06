package flows

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/credentials"
)

// fakeCreds stands in for the Credentials service: it describes one
// model Credential and adds its key at egress.
type fakeCreds struct {
	typ, base string
	mu        sync.Mutex
	sent      int
}

func (f *fakeCreds) Do(ctx context.Context, use credentials.Use, req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.sent++
	f.mu.Unlock()
	req.Header.Set("X-Api-Key", "credential-key")
	return http.DefaultClient.Do(req)
}
func (f *fakeCreds) Describe(ctx context.Context, use credentials.Use) (credentials.Info, error) {
	return credentials.Info{ID: use.Credential, Name: "Model", Type: f.typ, BaseURL: f.base, Status: "ready"}, nil
}
func (f *fakeCreds) Done(context.Context, credentials.Use, error) {}

// scripted is a mock Anthropic Messages endpoint that gives its replies
// in turn and keeps what it was sent.
type scripted struct {
	mu      sync.Mutex
	replies []string
	sent    []map[string]any
	srv     *httptest.Server
}

func newScripted(t *testing.T, replies ...string) *scripted {
	s := &scripted{replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if r.Header.Get("X-Api-Key") != "credential-key" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"type":"error","error":{"type":"authentication_error","message":"no key"}}`)
			return
		}
		s.mu.Lock()
		s.sent = append(s.sent, body)
		n := len(s.sent)
		s.mu.Unlock()
		if n > len(s.replies) {
			w.WriteHeader(500)
			fmt.Fprint(w, `{"type":"error","error":{"type":"api_error","message":"no more replies"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, s.replies[n-1])
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func claudeReply(stop string, blocks ...string) string {
	return fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":%q,"content":[%s],"usage":{"input_tokens":100,"output_tokens":10}}`,
		stop, strings.Join(blocks, ","))
}

func textBlock(s string) string { return fmt.Sprintf(`{"type":"text","text":%q}`, s) }
func useBlock(id, name, input string) string {
	return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s}`, id, name, input)
}

// agentGraph is Start → AI Agent, with tool nodes on its Tools handle.
func agentGraph(agentParams map[string]any, tools ...Node) *Graph {
	params := map[string]any{"model": "claude-opus-5-5", "stream": false, "prompt": "{{ $json.chatInput }}"}
	for k, v := range agentParams {
		params[k] = v
	}
	g := &Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "agent", Name: "Agent", Type: agentType, Parameters: params, Credentials: map[string]string{"credential": "cred-1"}},
	}, Edges: []Edge{{ID: "e1", Source: "start", Target: "agent"}}}
	for i, t := range tools {
		g.Nodes = append(g.Nodes, t)
		g.Edges = append(g.Edges, Edge{ID: fmt.Sprintf("t%d", i), Source: "agent", SourceHandle: toolsHandle, Target: t.ID, TargetHandle: toolHandle})
	}
	return g
}

// runs numbers the test runs: each has its own agent state.
var runs int

func runAgent(t *testing.T, m *Module, g *Graph, input map[string]any) (*graphRun, string, error) {
	t.Helper()
	if err := checkGraph(g); err != nil {
		t.Fatalf("checkGraph: %v", err)
	}
	var out bytes.Buffer
	r := newGraphRun(m, plan{Name: "Test", FlowID: "flow", WorkspaceID: "ws", Graph: g}, g, "", input, &graphStore{recs: map[string]*nodeRec{}})
	runs++
	id := fmt.Sprintf("00000000-0000-0000-0000-%012d", runs)
	r.id, r.parent, r.out, r.logMu = id, id, &out, &sync.Mutex{}
	err := r.execute(context.Background(), startTrigger(g, ""), Item{JSON: input})
	return r, out.String(), err
}

func adder() Node {
	return Node{ID: "add", Name: "Add Numbers", Type: "core.set",
		Parameters: map[string]any{"mode": "json", "include": "none", "json": "{{ { sum: $tool.input.a + $tool.input.b, asked: $json.chatInput } }}"},
		Settings: NodeSettings{Tool: &ToolSettings{Description: "Adds a and b.", Inputs: []ToolInput{
			{Name: "a", Type: "number", Required: true}, {Name: "b", Type: "number", Required: true}}}}}
}

func TestAgentCallsTools(t *testing.T) {
	model := newScripted(t,
		claudeReply("tool_use", `{"type":"thinking","thinking":"","signature":"s1"}`, textBlock("Let me add."), useBlock("tu_1", "add_numbers", `{"a":2,"b":3}`)),
		claudeReply("tool_use", useBlock("tu_2", "add_numbers", `{"a":"x"}`), useBlock("tu_3", "nope", `{}`)),
		claudeReply("end_turn", textBlock("2 + 3 is 5.")))
	creds := &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}
	m := &Module{Credentials: creds}
	r, _, err := runAgent(t, m, agentGraph(nil, adder()), map[string]any{"chatInput": "What is 2+3?"})
	if err != nil {
		t.Fatal(err)
	}
	got := r.rec("agent").outputs[0][0].JSON
	if got["output"] != "2 + 3 is 5." || got["stopReason"] != "end" {
		t.Fatalf("output = %v", got)
	}
	calls := got["toolCalls"].([]map[string]any)
	if len(calls) != 3 || calls[0]["output"] != `{"asked":"What is 2+3?","sum":5}` || calls[1]["error"] == nil || calls[2]["error"] == nil {
		t.Fatalf("tool calls = %v", calls)
	}
	usage := got["usage"].(map[string]any)
	// Three calls of 100 in and 10 out at $4 and $20 per million.
	if usage["calls"] != 3 || usage["inputTokens"] != int64(300) || usage["costUsd"] != 0.0018 {
		t.Fatalf("usage = %v", usage)
	}
	// The model saw the tool with its schema, and the thinking block went
	// back with the tool result.
	first := model.sent[0]
	tool := first["tools"].([]any)[0].(map[string]any)
	if tool["name"] != "add_numbers" || tool["description"] != "Adds a and b." {
		t.Fatalf("tool = %v", tool)
	}
	second := model.sent[1]["messages"].([]any)
	asst := second[1].(map[string]any)["content"].([]any)
	if asst[0].(map[string]any)["type"] != "thinking" {
		t.Fatalf("assistant turn = %v", asst)
	}
	result := second[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["tool_use_id"] != "tu_1" || !strings.Contains(fmt.Sprint(result["content"]), `"sum":5`) {
		t.Fatalf("tool result = %v", result)
	}
	third := model.sent[2]["messages"].([]any)
	bad := third[4].(map[string]any)["content"].([]any)
	if !strings.Contains(fmt.Sprint(bad[0]), "Invalid arguments") || !strings.Contains(fmt.Sprint(bad[1]), "no tool called nope") {
		t.Fatalf("bad calls = %v", bad)
	}
	// Each call is a record of its own below the agent.
	if rec := r.recAt("agent[0]>add"); rec == nil || rec.State != "succeeded" {
		t.Fatalf("tool record = %+v", rec)
	}
	// The tool node never ran as a step of its own.
	if r.rec("add") != nil {
		t.Fatal("tool nodes are not scheduled")
	}
}

func TestAgentRoundsAndRefusal(t *testing.T) {
	loop := claudeReply("tool_use", useBlock("tu", "add_numbers", `{"a":1,"b":1}`))
	model := newScripted(t, loop, strings.Replace(loop, `"tu"`, `"tu2"`, 1))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	r, _, err := runAgent(t, m, agentGraph(map[string]any{"maxRounds": 2.0}, adder()), map[string]any{"chatInput": "loop"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.rec("agent").outputs[0][0].JSON; got["stopReason"] != "max_rounds" || len(model.sent) != 2 {
		t.Fatalf("got %v after %d calls", got, len(model.sent))
	}
	refuse := newScripted(t, claudeReply("refusal"))
	m = &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: refuse.srv.URL}}
	if _, _, err := runAgent(t, m, agentGraph(nil), map[string]any{"chatInput": "x"}); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("err = %v", err)
	}
}

func TestAgentMemory(t *testing.T) {
	model := newScripted(t,
		claudeReply("end_turn", `{"type":"thinking","thinking":"","signature":"s1"}`, textBlock("Hello Ann.")),
		claudeReply("end_turn", textBlock("Your name is Ann.")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	g := agentGraph(map[string]any{"memory": "conversation", "sessionKey": "{{ $json.sessionId }}"})
	if _, _, err := runAgent(t, m, g, map[string]any{"chatInput": "I am Ann.", "sessionId": "s-1"}); err != nil {
		t.Fatal(err)
	}
	r, _, err := runAgent(t, m, g, map[string]any{"chatInput": "What is my name?", "sessionId": "s-1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.rec("agent").outputs[0][0].JSON; got["output"] != "Your name is Ann." || got["sessionId"] != "s-1" {
		t.Fatalf("got %v", got)
	}
	msgs := model.sent[1]["messages"].([]any)
	if len(msgs) != 3 || !strings.Contains(fmt.Sprint(msgs[0]), "I am Ann.") || !strings.Contains(fmt.Sprint(msgs[1]), "Hello Ann.") {
		t.Fatalf("remembered = %v", msgs)
	}
	// Memory keeps no thinking: dropping turns never edits a provider's.
	if strings.Contains(fmt.Sprint(msgs[1]), "thinking") {
		t.Fatalf("memory kept thinking: %v", msgs[1])
	}
	// Another session starts afresh.
	other := newScripted(t, claudeReply("end_turn", textBlock("Hi.")))
	m.Credentials = &fakeCreds{typ: "ai_anthropic", base: other.srv.URL}
	if _, _, err := runAgent(t, m, g, map[string]any{"chatInput": "Hi", "sessionId": "s-2"}); err != nil {
		t.Fatal(err)
	}
	if n := len(other.sent[0]["messages"].([]any)); n != 1 {
		t.Fatalf("a new session saw %d messages", n)
	}
}

func TestAgentToolApprovalNeedsApprovals(t *testing.T) {
	model := newScripted(t,
		claudeReply("tool_use", useBlock("tu_1", "add_numbers", `{"a":2,"b":3}`)),
		claudeReply("end_turn", textBlock("I could not add them.")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	tool := adder()
	tool.Settings.Tool.RequireApproval = true
	r, _, err := runAgent(t, m, agentGraph(nil, tool), map[string]any{"chatInput": "2+3"})
	if err != nil {
		t.Fatal(err)
	}
	calls := r.rec("agent").outputs[0][0].JSON["toolCalls"].([]map[string]any)
	if len(calls) != 1 || !strings.Contains(fmt.Sprint(calls[0]["error"]), "approvals are unavailable") {
		t.Fatalf("calls = %v", calls)
	}
	if r.recAt("agent[0]>add") != nil {
		t.Fatal("an unapproved tool does not run")
	}
}

func TestAgentStreamsTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []string{`{"choices":[{"delta":{"content":"Hello "}}]}`, `{"choices":[{"delta":{"content":"there."},"finish_reason":"stop"}]}`, `[DONE]`} {
			fmt.Fprintf(w, "data: %s\n\n", c)
		}
	}))
	defer srv.Close()
	m := &Module{Credentials: &fakeCreds{typ: "ai_openai_compatible", base: srv.URL}}
	r, out, err := runAgent(t, m, agentGraph(map[string]any{"stream": true, "model": "local-model"}), map[string]any{"chatInput": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.rec("agent").outputs[0][0].JSON; got["output"] != "Hello there." {
		t.Fatalf("got %v", got)
	}
	if !strings.Contains(out, `WMI_EVENT {"node":"Agent","text":"Hello `) {
		t.Fatalf("no token events in %q", out)
	}
	// A model without a price counts tokens only.
	if _, ok := r.rec("agent").outputs[0][0].JSON["usage"].(map[string]any)["costUsd"]; ok {
		t.Fatal("unpriced models have no cost")
	}
}

func TestToolConnections(t *testing.T) {
	g := agentGraph(nil, adder())
	// A tool has no other connections.
	g.Edges = append(g.Edges, Edge{ID: "x", Source: "start", Target: "add"})
	if err := checkGraph(g); err == nil || !strings.Contains(err.Error(), "no other connections") {
		t.Fatalf("err = %v", err)
	}
	g = agentGraph(nil, Node{ID: "t2", Name: "Trigger", Type: "trigger.manual"})
	if err := checkGraph(g); err == nil || !strings.Contains(err.Error(), "cannot be a tool") {
		t.Fatalf("err = %v", err)
	}
	two := adder()
	two.ID, two.Name = "add2", "Add Again"
	two.Settings.Tool = &ToolSettings{Name: "add_numbers"}
	g = agentGraph(nil, adder(), two)
	if err := checkGraph(g); err == nil || !strings.Contains(err.Error(), "both tools called add_numbers") {
		t.Fatalf("err = %v", err)
	}
	bad := adder()
	bad.Settings.Tool.Inputs = append(bad.Settings.Tool.Inputs, ToolInput{Name: "c", Type: "date"})
	if err := checkGraph(agentGraph(nil, bad)); err == nil || !strings.Contains(err.Error(), "input c is a") {
		t.Fatalf("err = %v", err)
	}
	// An agent with only tools after it is an end node: its output is the
	// run's result.
	model := newScripted(t, claudeReply("end_turn", textBlock("Done.")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	r, _, err := runAgent(t, m, agentGraph(nil, adder()), map[string]any{"chatInput": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := r.result().(map[string]any); res["output"] != "Done." {
		t.Fatalf("result = %v", r.result())
	}
}

func TestToolInputChecks(t *testing.T) {
	s := toolSchema(&Node{Settings: NodeSettings{Tool: &ToolSettings{Inputs: []ToolInput{{Name: "n", Type: "integer", Required: true}, {Name: "tags", Type: "array"}}}}})
	if _, err := checkToolInput(s, json.RawMessage(`{"n":1.5}`)); err == nil {
		t.Fatal("1.5 is not an integer")
	}
	if _, err := checkToolInput(s, json.RawMessage(`{"tags":[]}`)); err == nil {
		t.Fatal("n is required")
	}
	// Streamed arguments cut short do not run.
	if _, err := checkToolInput(s, json.RawMessage(`{"n":1,"tags":[`)); err == nil {
		t.Fatal("cut-short arguments are refused")
	}
	if in, err := checkToolInput(s, json.RawMessage(`{"n":3,"tags":["a"]}`)); err != nil || in["n"] != 3.0 {
		t.Fatalf("in %v err %v", in, err)
	}
	if toolNameOf(&Node{Name: "Restart the Web Server!"}) != "restart_the_web_server" {
		t.Fatal(toolNameOf(&Node{Name: "Restart the Web Server!"}))
	}
	if got := clipResult(strings.Repeat("é", 100), 51); !strings.HasPrefix(got, strings.Repeat("é", 25)+"\n[cut") {
		t.Fatalf("clip = %q", got)
	}
}

func TestLLMCallNode(t *testing.T) {
	model := newScripted(t, claudeReply("end_turn", textBlock(`{"priority":"high"}`)), claudeReply("end_turn", textBlock(`{"priority":"low"}`)))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	g := &Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual"},
		{ID: "split", Name: "Split", Type: "core.splitOut", Parameters: map[string]any{"field": "tickets"}},
		{ID: "llm", Name: "Classify", Type: "ai.llm", Credentials: map[string]string{"credential": "c"},
			Parameters: map[string]any{"model": "claude-haiku-5-5", "prompt": "Classify: {{ $json.text }}", "output": "json",
				"schema": map[string]any{"type": "object", "properties": map[string]any{"priority": map[string]any{"type": "string"}}}}},
	}, Edges: []Edge{{ID: "a", Source: "start", Target: "split"}, {ID: "b", Source: "split", Target: "llm"}}}
	r, _, err := runAgent(t, m, g, map[string]any{"tickets": []any{map[string]any{"text": "down"}, map[string]any{"text": "typo"}}})
	if err != nil {
		t.Fatal(err)
	}
	out := r.rec("llm").outputs[0]
	if len(out) != 2 || out[0].JSON["json"].(map[string]any)["priority"] != "high" || out[1].JSON["json"].(map[string]any)["priority"] != "low" {
		t.Fatalf("out = %v", jsonOf(out))
	}
	if model.sent[0]["output_config"].(map[string]any)["format"] == nil {
		t.Fatalf("sent = %v", model.sent[0])
	}
	if !strings.Contains(fmt.Sprint(model.sent[1]["messages"]), "Classify: typo") {
		t.Fatalf("sent = %v", model.sent[1])
	}
}

// mcpServer is a mock MCP server over Streamable HTTP: a session ID from
// initialize, tools/list as JSON, tools/call as an event stream.
func mcpServer(t *testing.T) (*httptest.Server, *[]string) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		seen = append(seen, msg.Method+" "+r.Header.Get("Mcp-Session-Id"))
		id, _ := json.Marshal(msg.ID)
		switch msg.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-1")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"mock"}}}`, id)
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"lookup","description":"Looks up a host.","inputSchema":{"type":"object","properties":{"host":{"type":"string"}},"required":["host"]}},
{"name":"wipe","description":"Wipes.","inputSchema":{"type":"object"}}]}}`, id)
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n")
			fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"%v is up\"}]}}\n\n", id, msg.Params["arguments"].(map[string]any)["host"])
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestAgentMCPClient(t *testing.T) {
	srv, seen := mcpServer(t)
	model := newScripted(t,
		claudeReply("tool_use", useBlock("tu_1", "lookup", `{"host":"web-1"}`)),
		claudeReply("end_turn", textBlock("web-1 is up.")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}, testClient: srv.Client()}
	mcp := Node{ID: "mcp", Name: "Monitoring", Type: mcpType, Parameters: map[string]any{"server": "url", "url": srv.URL, "tools": []any{"lookup"}}}
	r, _, err := runAgent(t, m, agentGraph(nil, mcp), map[string]any{"chatInput": "Is web-1 up?"})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.rec("agent").outputs[0][0].JSON; got["output"] != "web-1 is up." {
		t.Fatalf("got %v", got)
	}
	// Only the allowed tool was offered.
	tools := model.sent[0]["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "lookup" {
		t.Fatalf("tools = %v", tools)
	}
	result := model.sent[1]["messages"].([]any)[2].(map[string]any)["content"].([]any)[0]
	if !strings.Contains(fmt.Sprint(result), "web-1 is up") {
		t.Fatalf("result = %v", result)
	}
	// One session for the run: initialize once, then its ID on each call.
	if strings.Join(*seen, ",") != "initialize ,notifications/initialized sess-1,tools/list sess-1,tools/call sess-1" {
		t.Fatalf("seen = %v", *seen)
	}
	if err := checkGraph(&Graph{Nodes: []Node{{ID: "m", Name: "M", Type: mcpType, Parameters: map[string]any{"url": "ftp://x"}}}}); err == nil {
		t.Fatal("an MCP server is reached over http or https")
	}
}
