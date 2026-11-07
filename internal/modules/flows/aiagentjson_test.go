package flows

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// replay is a mock model endpoint of any provider's shape: it answers
// with its replies in turn, each "status|body" or a body for 200, and
// keeps what it was sent. No real provider is called.
type replay struct {
	mu      sync.Mutex
	replies []string
	sent    []map[string]any
	srv     *httptest.Server
}

func newReplay(t *testing.T, replies ...string) *replay {
	s := &replay{replies: replies}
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
			fmt.Fprint(w, `{"error":{"message":"no more replies"}}`)
			return
		}
		reply, status := s.replies[n-1], 200
		if i := strings.Index(reply, "|"); i > 0 && i < 4 {
			fmt.Sscan(reply[:i], &status)
			reply = reply[i+1:]
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, reply)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func oaText(text string) string {
	return fmt.Sprintf(`{"model":"m","choices":[{"message":{"content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":40,"completion_tokens":8}}`, text)
}

func oaCallReply(name, args string) string {
	return fmt.Sprintf(`{"model":"m","choices":[{"message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":40,"completion_tokens":8}}`, name, args)
}

func geminiText(text string) string {
	return fmt.Sprintf(`{"modelVersion":"g","candidates":[{"content":{"role":"model","parts":[{"text":%q}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":30,"candidatesTokenCount":6}}`, text)
}

var hostSchema = map[string]any{"type": "object", "additionalProperties": false, "required": []any{"host", "up"},
	"properties": map[string]any{"host": map[string]any{"type": "string"}, "up": map[string]any{"type": "boolean"}}}

func jsonAgent(extra map[string]any) map[string]any {
	p := map[string]any{"output": "json", "schema": hostSchema}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func agentOut(t *testing.T, r *graphRun) map[string]any {
	t.Helper()
	rec := r.rec("agent")
	if rec == nil || len(rec.outputs) == 0 || len(rec.outputs[0]) == 0 {
		t.Fatalf("no agent output")
	}
	return rec.outputs[0][0].JSON
}

func TestAgentJSONNativeRetriesOnce(t *testing.T) {
	model := newScripted(t,
		claudeReply("end_turn", textBlock(`{"host":"web-1"}`)),
		claudeReply("end_turn", textBlock(`{"host":"web-1","up":true}`)))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	r, _, err := runAgent(t, m, agentGraph(jsonAgent(nil)), map[string]any{"chatInput": "Is web-1 up?"})
	if err != nil {
		t.Fatal(err)
	}
	got := agentOut(t, r)
	j, _ := got["json"].(map[string]any)
	if j["host"] != "web-1" || j["up"] != true || got["output"] != `{"host":"web-1","up":true}` {
		t.Fatalf("out = %v", got)
	}
	if model.sent[0]["output_config"].(map[string]any)["format"] == nil {
		t.Fatalf("no native schema: %v", model.sent[0])
	}
	if !strings.Contains(fmt.Sprint(model.sent[1]["messages"]), "needs up") {
		t.Fatalf("the retry does not say what is wrong: %v", model.sent[1]["messages"])
	}
}

func TestAgentJSONGivesUpAfterOneRetry(t *testing.T) {
	model := newScripted(t,
		claudeReply("end_turn", textBlock(`not json`)),
		claudeReply("end_turn", textBlock(`{"host":1,"up":true}`)))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	_, _, err := runAgent(t, m, agentGraph(jsonAgent(nil)), map[string]any{"chatInput": "x"})
	if err == nil || !strings.Contains(err.Error(), "does not fit its JSON schema") || !strings.Contains(err.Error(), "$.host: should be string") {
		t.Fatalf("err = %v", err)
	}
	if len(model.sent) != 2 {
		t.Fatalf("calls = %d, want 2", len(model.sent))
	}
}

func TestAgentJSONToolFallback(t *testing.T) {
	// DeepSeek has no JSON schema output, so auto asks with a tool; the
	// first answer does not fit, the second does.
	model := newReplay(t, oaCallReply("final_answer", `{"host":"db-1"}`), oaCallReply("final_answer", `{"host":"db-1","up":false}`))
	m := &Module{Credentials: &fakeCreds{typ: "ai_deepseek", base: model.srv.URL}}
	r, _, err := runAgent(t, m, agentGraph(jsonAgent(map[string]any{"model": "deepseek-chat"}), adder()), map[string]any{"chatInput": "db-1?"})
	if err != nil {
		t.Fatal(err)
	}
	got := agentOut(t, r)
	if j := got["json"].(map[string]any); j["host"] != "db-1" || j["up"] != false {
		t.Fatalf("out = %v", got)
	}
	if model.sent[0]["response_format"] != nil || !strings.Contains(fmt.Sprint(model.sent[0]["tools"]), "final_answer") || !strings.Contains(fmt.Sprint(model.sent[0]["tools"]), "add_numbers") {
		t.Fatalf("first request = %v", model.sent[0])
	}
	if !strings.Contains(fmt.Sprint(model.sent[1]["messages"]), "does not fit the schema") {
		t.Fatalf("second request = %v", model.sent[1]["messages"])
	}
	if calls := got["toolCalls"].([]map[string]any); len(calls) != 0 {
		t.Fatalf("final_answer was recorded as a tool call: %v", calls)
	}
}

func TestAgentJSONAutoFallsBackOn400(t *testing.T) {
	model := newReplay(t, `400|{"error":{"message":"response_format json_schema is not supported"}}`, oaCallReply("final_answer", `{"host":"a","up":true}`))
	m := &Module{Credentials: &fakeCreds{typ: "ai_openai", base: model.srv.URL}}
	r, out, err := runAgent(t, m, agentGraph(jsonAgent(map[string]any{"model": "gpt-x"})), map[string]any{"chatInput": "a?"})
	if err != nil {
		t.Fatal(err)
	}
	if agentOut(t, r)["json"].(map[string]any)["host"] != "a" {
		t.Fatalf("out = %v", agentOut(t, r))
	}
	if model.sent[0]["response_format"] == nil || model.sent[1]["response_format"] != nil || !strings.Contains(fmt.Sprint(model.sent[1]["tools"]), "final_answer") {
		t.Fatalf("sent = %v", model.sent)
	}
	if !strings.Contains(out, "asking with a final_answer tool instead") {
		t.Fatalf("log = %s", out)
	}
}

func TestAgentJSONNativeOn400WhenAsked(t *testing.T) {
	// native, not auto: a refusal is the node's error.
	model := newReplay(t, `400|{"error":{"message":"no schemas here"}}`)
	m := &Module{Credentials: &fakeCreds{typ: "ai_openai", base: model.srv.URL}}
	_, _, err := runAgent(t, m, agentGraph(jsonAgent(map[string]any{"model": "gpt-x", "jsonMode": "native"})), map[string]any{"chatInput": "a?"})
	if err == nil || !strings.Contains(err.Error(), "no schemas here") {
		t.Fatalf("err = %v", err)
	}
}

func TestAgentJSONPromptModeGemini(t *testing.T) {
	model := newReplay(t, geminiText("Here it is:\n```json\n[\"a\",\"b\"]\n```"))
	m := &Module{Credentials: &fakeCreds{typ: "ai_gemini", base: model.srv.URL}}
	schema := map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1}
	r, _, err := runAgent(t, m, agentGraph(map[string]any{"model": "gemini-x", "output": "json", "schema": schema, "jsonMode": "prompt"}), map[string]any{"chatInput": "list"})
	if err != nil {
		t.Fatal(err)
	}
	if got := agentOut(t, r)["json"].([]any); len(got) != 2 || got[1] != "b" {
		t.Fatalf("out = %v", agentOut(t, r))
	}
	sent := model.sent[0]
	if gc, _ := sent["generationConfig"].(map[string]any); gc != nil && gc["responseSchema"] != nil {
		t.Fatalf("prompt mode sent a schema: %v", sent)
	}
	if !strings.Contains(fmt.Sprint(sent["systemInstruction"]), `"minItems":1`) {
		t.Fatalf("the schema is not in the system prompt: %v", sent["systemInstruction"])
	}
}

func TestAgentJSONGeminiNative(t *testing.T) {
	model := newReplay(t, geminiText(`{"host":"g","up":true}`))
	m := &Module{Credentials: &fakeCreds{typ: "ai_gemini", base: model.srv.URL}}
	r, _, err := runAgent(t, m, agentGraph(jsonAgent(map[string]any{"model": "gemini-x"})), map[string]any{"chatInput": "g?"})
	if err != nil {
		t.Fatal(err)
	}
	if agentOut(t, r)["json"].(map[string]any)["host"] != "g" {
		t.Fatalf("out = %v", agentOut(t, r))
	}
	if gc := model.sent[0]["generationConfig"].(map[string]any); gc["responseMimeType"] != "application/json" {
		t.Fatalf("sent = %v", model.sent[0])
	}
}

func TestAgentJSONToolWrapsNonObjects(t *testing.T) {
	model := newReplay(t, oaCallReply("final_answer", `{"value":["x"]}`))
	m := &Module{Credentials: &fakeCreds{typ: "ai_openai_compatible", base: model.srv.URL}}
	schema := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	r, _, err := runAgent(t, m, agentGraph(map[string]any{"model": "local", "output": "json", "schema": schema}), map[string]any{"chatInput": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := agentOut(t, r)["json"].([]any); len(got) != 1 || got[0] != "x" {
		t.Fatalf("out = %v", agentOut(t, r))
	}
	if !strings.Contains(compactJSON(model.sent[0]["tools"]), `"required":["value"]`) {
		t.Fatalf("tools = %v", compactJSON(model.sent[0]["tools"]))
	}
}

func TestAgentTokenBudgetStops(t *testing.T) {
	// Each call uses 100 input tokens: the second call takes the run past
	// its 150, so the third is never made.
	model := newScripted(t,
		claudeReply("tool_use", useBlock("tu_1", "add_numbers", `{"a":1,"b":2}`)),
		claudeReply("tool_use", useBlock("tu_2", "add_numbers", `{"a":3,"b":4}`)),
		claudeReply("end_turn", textBlock("done")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	_, out, err := runAgent(t, m, agentGraph(map[string]any{"maxInputTokens": 150.0}, adder()), map[string]any{"chatInput": "x"})
	if !errors.Is(err, errTokenBudget) && (err == nil || !strings.Contains(err.Error(), "token budget reached")) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "200 input tokens of its budget of 150, over 2 model calls") {
		t.Fatalf("err = %v", err)
	}
	if len(model.sent) != 2 {
		t.Fatalf("calls = %d, want 2", len(model.sent))
	}
	if !strings.Contains(out, "token budget reached") {
		t.Fatalf("log = %s", out)
	}
}

func TestAgentTokenBudgetErrorOutput(t *testing.T) {
	model := newScripted(t,
		claudeReply("tool_use", useBlock("tu_1", "add_numbers", `{"a":1,"b":2}`)),
		claudeReply("end_turn", textBlock("done")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	g := agentGraph(map[string]any{"maxOutputTokens": 10.0}, adder())
	g.Nodes[1].Settings.OnError = "errorOutput"
	r, _, err := runAgent(t, m, g, map[string]any{"chatInput": "x"})
	if err != nil {
		t.Fatal(err)
	}
	rec := r.rec("agent")
	failed := rec.outputs[len(rec.outputs)-1]
	if len(failed) != 1 {
		t.Fatalf("outputs = %v", rec.outputs)
	}
	e := failed[0].JSON["error"].(map[string]any)
	usage, _ := e["usage"].(map[string]any)
	if !strings.Contains(fmt.Sprint(e["message"]), "10 output tokens of its budget of 10") || usage == nil || usage["outputTokens"] != int64(10) || usage["calls"] != 1 {
		t.Fatalf("error item = %v", e)
	}
	if len(model.sent) != 1 {
		t.Fatalf("calls = %d", len(model.sent))
	}
}

func TestAgentTokenBudgetClampsReply(t *testing.T) {
	model := newScripted(t,
		claudeReply("tool_use", useBlock("tu_1", "add_numbers", `{"a":1,"b":2}`)),
		claudeReply("end_turn", textBlock("3")))
	m := &Module{Credentials: &fakeCreds{typ: "ai_anthropic", base: model.srv.URL}}
	r, _, err := runAgent(t, m, agentGraph(map[string]any{"maxOutputTokens": 25.0, "maxTokens": 1000.0}, adder()), map[string]any{"chatInput": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if model.sent[0]["max_tokens"] != 25.0 || model.sent[1]["max_tokens"] != 15.0 {
		t.Fatalf("max_tokens = %v, %v", model.sent[0]["max_tokens"], model.sent[1]["max_tokens"])
	}
	usage := agentOut(t, r)["usage"].(map[string]any)
	if b := usage["budget"].(map[string]any); b["outputTokens"] != int64(25) || usage["outputTokens"] != int64(20) {
		t.Fatalf("usage = %v", usage)
	}
}

func TestAgentJSONCheck(t *testing.T) {
	var problems []string
	n := &Node{Type: agentType, Parameters: map[string]any{"output": "json", "jsonMode": "magic", "maxInputTokens": 0.0}}
	agentNode{}.Check(n, func(f string, a ...any) { problems = append(problems, fmt.Sprintf(f, a...)) })
	all := strings.Join(problems, "; ")
	for _, want := range []string{"schema", "jsonMode", "token budget"} {
		if !strings.Contains(all, want) {
			t.Errorf("problems %q lack %q", all, want)
		}
	}
}

func TestCheckJSONSchema(t *testing.T) {
	schema := map[string]any{"type": "object", "required": []any{"name", "tags"}, "additionalProperties": false, "properties": map[string]any{
		"name":  map[string]any{"type": "string", "minLength": 2, "pattern": "^[a-z]"},
		"count": map[string]any{"type": "integer", "minimum": 0, "maximum": 10},
		"kind":  map[string]any{"enum": []any{"vm", "ct"}},
		"tags":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 2, "uniqueItems": true},
		"note":  map[string]any{"type": []any{"string", "null"}},
		"port":  map[string]any{"anyOf": []any{map[string]any{"type": "integer"}, map[string]any{"type": "string", "pattern": "^\\d+$"}}},
		"one":   map[string]any{"oneOf": []any{map[string]any{"type": "number"}, map[string]any{"type": "integer"}}},
	}}
	for _, c := range []struct{ json, err string }{
		{`{"name":"ab","tags":[]}`, ""},
		{`{"name":"ab","tags":["x"],"count":3,"kind":"vm","note":null,"port":"80"}`, ""},
		{`{"tags":[]}`, "$: needs name"},
		{`{"name":"a","tags":[]}`, "$.name: should be at least 2 characters"},
		{`{"name":"Ab","tags":[]}`, "$.name: should match"},
		{`{"name":"ab","tags":[],"count":1.5}`, "$.count: should be integer, not a number"},
		{`{"name":"ab","tags":[],"count":11}`, "$.count: should be at most 10"},
		{`{"name":"ab","tags":[],"kind":"pod"}`, `$.kind: should be one of "vm", "ct"`},
		{`{"name":"ab","tags":[1]}`, "$.tags[0]: should be string"},
		{`{"name":"ab","tags":["a","a"]}`, "$.tags: should not repeat items"},
		{`{"name":"ab","tags":["a","b","c"]}`, "$.tags: should have at most 2 items"},
		{`{"name":"ab","tags":[],"extra":1}`, "$: has extra"},
		{`{"name":"ab","tags":[],"port":"http"}`, "$.port: fits none of its choices"},
		{`{"name":"ab","tags":[],"one":2}`, "$.one: should fit exactly one of its choices, not 2"},
	} {
		var v any
		if err := json.Unmarshal([]byte(c.json), &v); err != nil {
			t.Fatal(err)
		}
		err := checkJSONSchema(schema, v)
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%s: %v", c.json, err)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: err = %v, want %q", c.json, err, c.err)
		}
	}
}

func TestParseJSONReply(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":1}`:                         `{"a":1}`,
		"```json\n{\"a\":2}\n```":         `{"a":2}`,
		"Sure! {\"a\":3} Hope that helps": `{"a":3}`,
		"The list: [1,2]":                 `[1,2]`,
	} {
		v, err := parseJSONReply(in)
		if err != nil || compactJSON(v) != want {
			t.Errorf("%q = %v, %v", in, compactJSON(v), err)
		}
	}
	if _, err := parseJSONReply("no json here"); err == nil {
		t.Error("prose parsed as JSON")
	}
}
