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

// streamedClaude is a mock Anthropic Messages endpoint that streams its
// replies (claudeReply messages) in turn as server-sent events.
type streamedClaude struct {
	mu      sync.Mutex
	replies []string
	sent    []map[string]any
	srv     *httptest.Server
}

func newStreamedClaude(t *testing.T, replies ...string) *streamedClaude {
	s := &streamedClaude{replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.sent = append(s.sent, body)
		n := len(s.sent)
		s.mu.Unlock()
		if n > len(s.replies) {
			w.WriteHeader(500)
			fmt.Fprint(w, `{"type":"error","error":{"type":"api_error","message":"no more replies"}}`)
			return
		}
		var msg struct {
			StopReason string           `json:"stop_reason"`
			Content    []map[string]any `json:"content"`
		}
		_ = json.Unmarshal([]byte(s.replies[n-1]), &msg)
		w.Header().Set("Content-Type", "text/event-stream")
		ev := func(name string, data any) {
			b, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
		}
		ev("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "m", "type": "message", "role": "assistant",
			"model": "claude-opus-5-5", "content": []any{}, "usage": map[string]any{"input_tokens": 100, "output_tokens": 1}}})
		for i, b := range msg.Content {
			switch b["type"] {
			case "text":
				ev("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "text", "text": ""}})
				ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": b["text"]}})
			case "tool_use":
				ev("content_block_start", map[string]any{"type": "content_block_start", "index": i,
					"content_block": map[string]any{"type": "tool_use", "id": b["id"], "name": b["name"], "input": map[string]any{}}})
				in, _ := json.Marshal(b["input"])
				ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(in)}})
			}
			ev("content_block_stop", map[string]any{"type": "content_block_stop", "index": i})
		}
		ev("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": msg.StopReason}, "usage": map[string]any{"output_tokens": 10}})
		ev("message_stop", map[string]any{"type": "message_stop"})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// build runs the build loop as the handler does and returns its proposal
// and the events it streamed.
func build(t *testing.T, model *streamedClaude, in BuildInput, refs []buildRef) (*BuildProposal, string, error) {
	t.Helper()
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	ctx := context.Background()
	am, err := m.useModel(ctx, credentials.Use{Workspace: "ws", Credential: "cred-1", Node: "Build With AI"}, defaultBuildModel)
	if err != nil {
		t.Fatal(err)
	}
	current := Graph{Nodes: []Node{}, Edges: []Edge{}}
	if in.Graph != nil {
		current = *in.Graph
	}
	var fixing *Node
	if in.Mode == "fix" {
		fixing = current.node(in.Node)
	}
	rec := httptest.NewRecorder()
	prop, err := m.buildLoop(ctx, in, current, fixing, refs, am, &aiTally{}, &sse{w: rec})
	return prop, rec.Body.String(), err
}

func proposeBlock(id string, g map[string]any) string {
	b, _ := json.Marshal(g)
	return useBlock(id, "propose_graph", string(b))
}

func TestBuildCreatesAndRepairs(t *testing.T) {
	bad := map[string]any{"summary": "Posts a greeting.", "nodes": []any{
		map[string]any{"id": "Start!", "name": "Start", "type": "trigger.manual"},
		map[string]any{"id": "greet", "name": "Greet", "type": "core.nope"},
	}, "edges": []any{map[string]any{"source": "Start!", "target": "greet"}}}
	good := map[string]any{"summary": "Sets a greeting.", "nodes": []any{
		map[string]any{"id": "Start!", "name": "Start", "type": "trigger.manual"},
		map[string]any{"id": "greet", "name": "Greet", "type": "core.set", "parameters": map[string]any{"mode": "json", "json": `{{ { hello: "world" } }}`},
			"credentials": map[string]any{"credential": "cred-other"}},
	}, "edges": []any{map[string]any{"source": "Start!", "target": "greet"}}}
	model := newStreamedClaude(t,
		claudeReply("tool_use", textBlock("I'll read Set first."), useBlock("u1", "node_type", `{"type":"core.set"}`)),
		claudeReply("tool_use", proposeBlock("u2", bad)),
		claudeReply("tool_use", proposeBlock("u3", good)),
	)
	prop, events, err := build(t, model, BuildInput{Mode: "create", Prompt: "Say hello", Effort: "high"}, []buildRef{{ID: "cred-1", Name: "Slack", Type: "slack"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(prop.Problems) != 0 || prop.Checks != 2 || prop.Summary != "Sets a greeting." {
		t.Fatalf("proposal = %+v", prop)
	}
	if len(prop.Graph.Nodes) != 2 || prop.Graph.Nodes[0].ID != "start" || prop.Graph.Edges[0].Source != "start" || prop.Graph.Edges[0].ID == "" {
		t.Fatalf("graph = %+v", prop.Graph)
	}
	if prop.Graph.Nodes[1].Credentials != nil {
		t.Fatalf("a Credential the person may not use was kept: %v", prop.Graph.Nodes[1].Credentials)
	}
	if prop.Graph.Nodes[1].Position[0] <= prop.Graph.Nodes[0].Position[0] {
		t.Fatalf("new nodes are placed after what feeds them: %v", prop.Graph.Nodes)
	}
	if len(prop.Changes) != 2 || prop.Changes[0].Kind != "added" {
		t.Fatalf("changes = %+v", prop.Changes)
	}
	if !strings.Contains(events, `event: text`) || !strings.Contains(events, `"check":2`) {
		t.Fatalf("events = %s", events)
	}
	// The model read the node index, was told what node_type says and what
	// the check found, and streamed with effort high.
	first := model.sent[0]
	if !strings.Contains(fmt.Sprint(first["system"]), "core.set: ") || first["stream"] != true {
		t.Fatalf("first request = %v", first)
	}
	if !strings.Contains(fmt.Sprint(model.sent[1]["messages"]), `"type":"core.set"`) && !strings.Contains(fmt.Sprint(model.sent[1]["messages"]), "core.set") {
		t.Fatalf("node_type result missing: %v", model.sent[1]["messages"])
	}
	if !strings.Contains(fmt.Sprint(model.sent[2]["messages"]), "core.nope") {
		t.Fatalf("problems not returned: %v", model.sent[2]["messages"])
	}
}

func TestBuildChangesKeepPositionsAndFixesOneNode(t *testing.T) {
	current := &Graph{Nodes: []Node{
		{ID: "start", Name: "Start", Type: "trigger.manual", Position: [2]float64{10, 20}},
		{ID: "set", Name: "Set", Type: "core.set", Position: [2]float64{300, 20}, Parameters: map[string]any{"mode": "json", "json": `{{ { a: 1 } }}`}},
	}, Edges: []Edge{{ID: "e1", Source: "start", Target: "set"}}, PinData: map[string][]Item{"set": {{JSON: map[string]any{"a": 1}}}}}
	changed := map[string]any{"summary": "Adds a No Op.", "nodes": []any{
		map[string]any{"id": "start", "name": "Start", "type": "trigger.manual"},
		map[string]any{"id": "set", "name": "Set", "type": "core.set", "parameters": map[string]any{"mode": "json", "json": `{{ { a: 2 } }}`}},
		map[string]any{"id": "done", "name": "Done", "type": "core.noop"},
	}, "edges": []any{map[string]any{"source": "start", "target": "set"}, map[string]any{"source": "set", "target": "done"}}}
	model := newStreamedClaude(t, claudeReply("tool_use", proposeBlock("u1", changed)))
	prop, _, err := build(t, model, BuildInput{Mode: "change", Prompt: "Add a step", Graph: current}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := prop.Graph.node("set").Position; p != [2]float64{300, 20} {
		t.Fatalf("existing position moved: %v", p)
	}
	if len(prop.Graph.PinData["set"]) != 1 {
		t.Fatalf("pinned data dropped: %v", prop.Graph.PinData)
	}
	kinds := map[string]string{}
	for _, c := range prop.Changes {
		kinds[c.Node] = c.Kind
	}
	if kinds["done"] != "added" || kinds["set"] != "changed" || kinds["start"] != "" {
		t.Fatalf("changes = %+v", prop.Changes)
	}

	// A fix takes only the node's parameters, whatever else the model sends.
	fixed := map[string]any{"summary": "Fixes the JSON.", "nodes": []any{
		map[string]any{"id": "start", "name": "Renamed", "type": "trigger.manual"},
		map[string]any{"id": "set", "name": "Set", "type": "core.set", "parameters": map[string]any{"mode": "json", "json": `{{ { a: 3 } }}`}},
	}, "edges": []any{}}
	model = newStreamedClaude(t, claudeReply("tool_use", proposeBlock("u1", fixed)))
	prop, _, err = build(t, model, BuildInput{Mode: "fix", Node: "set", Error: "Unexpected token", Graph: current,
		Items: []map[string]any{{"a": 1}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if prop.Graph.node("start").Name != "Start" || len(prop.Graph.Edges) != 1 || prop.Graph.node("set").Parameters["json"] != `{{ { a: 3 } }}` {
		t.Fatalf("fix = %+v", prop.Graph)
	}
	if len(prop.Changes) != 1 || prop.Changes[0].Fields[0] != "json" {
		t.Fatalf("changes = %+v", prop.Changes)
	}
	msgs := fmt.Sprint(model.sent[0]["messages"])
	if !strings.Contains(msgs, "Unexpected token") || !strings.Contains(msgs, `[{"a":1}]`) {
		t.Fatalf("fix context = %s", msgs)
	}
}

func TestBuildRefusalAndNoProposal(t *testing.T) {
	model := newStreamedClaude(t, claudeReply("refusal", textBlock("No.")))
	if _, _, err := build(t, model, BuildInput{Mode: "create", Prompt: "x"}, nil); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("err = %v", err)
	}
	model = newStreamedClaude(t, claudeReply("end_turn", textBlock("Here is a plan.")))
	if _, _, err := build(t, model, BuildInput{Mode: "create", Prompt: "x"}, nil); err == nil || !strings.Contains(err.Error(), "without proposing") {
		t.Fatalf("err = %v", err)
	}
}

func TestCleanIDAndNodeIndex(t *testing.T) {
	for in, want := range map[string]string{"Post To Slack": "post_to_slack", "1st": "n_1st", "": "n_", "a--b": "a_b"} {
		if got := cleanID(in); got != want {
			t.Errorf("cleanID(%q) = %q, want %q", in, got, want)
		}
	}
	if idx := nodeIndex(); !strings.Contains(idx, "trigger.manual: ") || !strings.Contains(idx, "trigger)") {
		t.Fatalf("index = %s", idx[:min(400, len(idx))])
	}
	if s, ok := nodeTypeText("core.http"); !ok || !bytes.Contains([]byte(s), []byte(`"parameters"`)) {
		t.Fatalf("node_type = %s", s)
	}
	if _, ok := nodeTypeText("core.nope"); ok {
		t.Fatal("unknown types are errors")
	}
}
