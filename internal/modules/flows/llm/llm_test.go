package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mock is a provider endpoint that records requests and answers with
// reply.
type mock struct {
	t      *testing.T
	srv    *httptest.Server
	bodies []map[string]any
	paths  []string
	heads  []http.Header
	reply  func(w http.ResponseWriter, body map[string]any)
}

func newMock(t *testing.T, reply func(w http.ResponseWriter, body map[string]any)) *mock {
	m := &mock{t: t, reply: reply}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		m.bodies, m.paths, m.heads = append(m.bodies, body), append(m.paths, r.URL.RequestURI()), append(m.heads, r.Header.Clone())
		m.reply(w, body)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

// egress stands in for Core's Credentials service: it adds the key.
func egress(header, value string) Doer {
	return DoerFunc(func(r *http.Request) (*http.Response, error) {
		r.Header.Set(header, value)
		return http.DefaultClient.Do(r)
	})
}

func sse(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		fmt.Fprint(w, e+"\n\n")
	}
}

func provider(t *testing.T, name string) Provider {
	p, ok := ProviderOf(name)
	if !ok {
		t.Fatalf("no provider %s", name)
	}
	return p
}

var addTool = Tool{Name: "add", Description: "Adds two numbers", Schema: map[string]any{"type": "object",
	"properties": map[string]any{"a": map[string]any{"type": "number"}, "b": map[string]any{"type": "number"}}, "required": []string{"a", "b"}}}

func TestAnthropicToolsAndKeys(t *testing.T) {
	// The SDK's own environment is never used: only the Credential's key
	// reaches Anthropic.
	t.Setenv("ANTHROPIC_API_KEY", "env-key-must-not-leak")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token-must-not-leak")
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"tool_use",
"content":[{"type":"thinking","thinking":"","signature":"sig-1"},{"type":"text","text":"Adding."},{"type":"tool_use","id":"tu_1","name":"add","input":{"a":2,"b":3}}],
"usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":50,"cache_creation_input_tokens":10}}`)
	})
	model, err := New(provider(t, "ai_anthropic"), m.srv.URL, "claude-opus-5-5", egress("X-Api-Key", "credential-key"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := model.Chat(context.Background(), Request{System: "Be brief.", Messages: []Message{Text("user", "2+3?")}, Tools: []Tool{addTool}, Effort: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.heads[0].Get("X-Api-Key"); got != "credential-key" {
		t.Fatalf("key = %q", got)
	}
	if got := m.heads[0].Get("Authorization"); got != "" {
		t.Fatalf("Authorization leaked: %q", got)
	}
	if m.paths[0] != "/v1/messages" {
		t.Fatalf("path = %s", m.paths[0])
	}
	b := m.bodies[0]
	if b["model"] != "claude-opus-5-5" || b["system"] == nil || b["output_config"].(map[string]any)["effort"] != "low" {
		t.Fatalf("body = %v", b)
	}
	if _, ok := b["temperature"]; ok {
		t.Fatal("Claude models get no temperature")
	}
	if b["cache_control"] == nil {
		t.Fatal("tools and system are cached")
	}
	tools := b["tools"].([]any)
	if tools[0].(map[string]any)["name"] != "add" || tools[0].(map[string]any)["eager_input_streaming"] != nil {
		t.Fatalf("tools = %v", tools)
	}
	if res.StopReason != StopToolUse || res.Message.TextOf() != "Adding." || res.Usage != (Usage{Input: 100, Output: 20, CacheRead: 50, CacheWrite: 10}) {
		t.Fatalf("res = %+v", res)
	}
	calls := res.Message.ToolCalls()
	if len(calls) != 1 || calls[0].ID != "tu_1" || string(calls[0].Input) != `{"a":2,"b":3}` {
		t.Fatalf("calls = %+v", calls)
	}
	// The thinking block goes back as it came, before the tool result.
	next := []Message{Text("user", "2+3?"), res.Message, {Role: "user", Content: []Part{{Type: PartToolResult, ToolUseID: "tu_1", Text: "5"}}}}
	if _, err := model.Chat(context.Background(), Request{Messages: next, Tools: []Tool{addTool}}); err != nil {
		t.Fatal(err)
	}
	msgs := m.bodies[1]["messages"].([]any)
	asst := msgs[1].(map[string]any)["content"].([]any)
	if asst[0].(map[string]any)["type"] != "thinking" || asst[0].(map[string]any)["signature"] != "sig-1" || asst[2].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("assistant turn = %v", asst)
	}
	result := msgs[2].(map[string]any)["content"].([]any)[0].(map[string]any)
	if result["type"] != "tool_result" || result["tool_use_id"] != "tu_1" {
		t.Fatalf("tool result = %v", result)
	}
	// Memory never keeps thinking.
	if kept := WithoutOpaque(next); len(kept[1].Content) != 2 {
		t.Fatalf("kept = %+v", kept[1])
	}
}

func TestAnthropicStreaming(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		sse(w,
			`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":12,"output_tokens":1}}}`,
			`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hel"}}`,
			`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lo"}}`,
			`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
			`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`event: message_stop`+"\n"+`data: {"type":"message_stop"}`)
	})
	model, _ := New(provider(t, "ai_anthropic"), m.srv.URL, "claude-haiku-5-5", egress("X-Api-Key", "k"))
	var got strings.Builder
	res, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "hi")}, Tools: []Tool{addTool}, Stream: true, OnText: func(s string) { got.WriteString(s) }})
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "Hello" || res.Message.TextOf() != "Hello" || res.StopReason != StopEnd || res.Usage.Output != 5 {
		t.Fatalf("got %q, res %+v", got.String(), res)
	}
	if m.bodies[0]["stream"] != true {
		t.Fatalf("body = %v", m.bodies[0])
	}
	if m.bodies[0]["tools"].([]any)[0].(map[string]any)["eager_input_streaming"] != true {
		t.Fatal("streamed tool inputs are eager")
	}
}

func TestAnthropicErrors(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		fmt.Fprint(w, `{"type":"error","error":{"type":"invalid_request_error","message":"model: not found"}}`)
	})
	model, _ := New(provider(t, "ai_anthropic"), m.srv.URL, "claude-nope", egress("X-Api-Key", "k"))
	_, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "hi")}})
	if err == nil || !strings.Contains(err.Error(), "model: not found") || Retryable(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestAnthropicRefusal(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"refusal","content":[],"usage":{"input_tokens":1,"output_tokens":0}}`)
	})
	model, _ := New(provider(t, "ai_anthropic"), m.srv.URL, "claude-opus-5-5", egress("X-Api-Key", "k"))
	res, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "hi")}})
	if err != nil || res.StopReason != StopRefusal {
		t.Fatalf("res %+v, err %v", res, err)
	}
}

func TestOpenAIToolCalls(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"model":"grok-x","choices":[{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"add","arguments":"{\"a\":2,\"b\":3}"}}]},"finish_reason":"tool_calls"}],
"usage":{"prompt_tokens":30,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":10}}}`)
	})
	model, _ := New(provider(t, "ai_xai"), m.srv.URL, "grok-x", egress("Authorization", "Bearer k"))
	temp := 0.2
	res, err := model.Chat(context.Background(), Request{System: "sys", Messages: []Message{Text("user", "2+3?")}, Tools: []Tool{addTool}, Temperature: &temp, MaxTokens: 100})
	if err != nil {
		t.Fatal(err)
	}
	if m.paths[0] != "/chat/completions" || m.heads[0].Get("Authorization") != "Bearer k" {
		t.Fatalf("path %s", m.paths[0])
	}
	b := m.bodies[0]
	msgs := b["messages"].([]any)
	if msgs[0].(map[string]any)["role"] != "system" || b["temperature"] != 0.2 || b["max_tokens"] != float64(100) {
		t.Fatalf("body = %v", b)
	}
	fn := b["tools"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "add" || fn["parameters"] == nil {
		t.Fatalf("tools = %v", fn)
	}
	if res.StopReason != StopToolUse || res.Usage != (Usage{Input: 20, Output: 7, CacheRead: 10}) {
		t.Fatalf("res = %+v", res)
	}
	call := res.Message.ToolCalls()[0]
	next := []Message{Text("user", "2+3?"), res.Message, {Role: "user", Content: []Part{{Type: PartToolResult, ToolUseID: call.ID, Text: "5"}}}}
	if _, err := model.Chat(context.Background(), Request{Messages: next}); err != nil {
		t.Fatal(err)
	}
	sent := m.bodies[1]["messages"].([]any)
	asst, tool := sent[1].(map[string]any), sent[2].(map[string]any)
	if asst["tool_calls"].([]any)[0].(map[string]any)["id"] != "call_1" || tool["role"] != "tool" || tool["tool_call_id"] != "call_1" || tool["content"] != "5" {
		t.Fatalf("sent = %v", sent)
	}
}

func TestOpenAIStreaming(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		sse(w,
			`data: {"model":"deepseek-chat","choices":[{"delta":{"content":"Let me "}}]}`,
			`data: {"choices":[{"delta":{"content":"add."}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"add","arguments":"{\"a\":"}}]}}]}`,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"2,\"b\":3}"}}]}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`data: {"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4}}`,
			`data: [DONE]`)
	})
	model, _ := New(provider(t, "ai_deepseek"), m.srv.URL, "deepseek-chat", egress("Authorization", "Bearer k"))
	var got strings.Builder
	res, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "2+3?")}, Tools: []Tool{addTool}, Stream: true, OnText: func(s string) { got.WriteString(s) }})
	if err != nil {
		t.Fatal(err)
	}
	call := res.Message.ToolCalls()
	if got.String() != "Let me add." || len(call) != 1 || string(call[0].Input) != `{"a":2,"b":3}` || res.StopReason != StopToolUse || res.Usage.Output != 4 || res.Model != "deepseek-chat" {
		t.Fatalf("got %q res %+v", got.String(), res)
	}
	if m.bodies[0]["stream"] != true || m.bodies[0]["stream_options"] == nil {
		t.Fatalf("body = %v", m.bodies[0])
	}
}

func TestOpenAIErrors(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":{"message":"Rate limit reached","type":"requests"}}`)
	})
	model, _ := New(provider(t, "ai_openai"), m.srv.URL, "gpt-x", egress("Authorization", "Bearer k"))
	_, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "hi")}})
	if err == nil || !strings.Contains(err.Error(), "Rate limit reached") || !Retryable(err) {
		t.Fatalf("err = %v", err)
	}
	if _, err := New(provider(t, "ai_openai_compatible"), "", "m", nil); err == nil {
		t.Fatal("a compatible endpoint needs a base URL")
	}
}

func TestOpenAIJSONAndImages(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"ok\":true}"},"finish_reason":"stop"}]}`)
	})
	model, _ := New(provider(t, "ai_ollama"), m.srv.URL, "llama", egress("X-None", ""))
	msg := Message{Role: "user", Content: []Part{{Type: PartText, Text: "What is this?"}, {Type: PartImage, MediaType: "image/png", Data: "AAAA"}}}
	res, err := model.Chat(context.Background(), Request{Messages: []Message{msg}, JSONSchema: map[string]any{"type": "object"}})
	if err != nil || res.Message.TextOf() != `{"ok":true}` || res.StopReason != StopEnd {
		t.Fatalf("res %+v err %v", res, err)
	}
	b := m.bodies[0]
	if b["response_format"].(map[string]any)["type"] != "json_schema" {
		t.Fatalf("body = %v", b)
	}
	parts := b["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if parts[1].(map[string]any)["image_url"].(map[string]any)["url"] != "data:image/png;base64,AAAA" {
		t.Fatalf("parts = %v", parts)
	}
}

func TestGeminiFunctionCalls(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		fmt.Fprint(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"Adding."},{"functionCall":{"name":"add","args":{"a":2,"b":3}},"thoughtSignature":"ts1"}]},"finishReason":"STOP"}],
"usageMetadata":{"promptTokenCount":40,"candidatesTokenCount":8,"thoughtsTokenCount":2},"modelVersion":"gemini-x"}`)
	})
	model, _ := New(provider(t, "ai_gemini"), m.srv.URL, "gemini-x", egress("X-Goog-Api-Key", "gk"))
	res, err := model.Chat(context.Background(), Request{System: "sys", Messages: []Message{Text("user", "2+3?")}, Tools: []Tool{addTool}})
	if err != nil {
		t.Fatal(err)
	}
	if m.paths[0] != "/models/gemini-x:generateContent" || m.heads[0].Get("X-Goog-Api-Key") != "gk" {
		t.Fatalf("path %s", m.paths[0])
	}
	b := m.bodies[0]
	if b["systemInstruction"] == nil || b["tools"].([]any)[0].(map[string]any)["functionDeclarations"] == nil {
		t.Fatalf("body = %v", b)
	}
	call := res.Message.ToolCalls()
	if res.StopReason != StopToolUse || len(call) != 1 || call[0].Name != "add" || res.Message.TextOf() != "Adding." || res.Usage.Output != 10 {
		t.Fatalf("res = %+v", res)
	}
	next := []Message{Text("user", "2+3?"), res.Message, {Role: "user", Content: []Part{{Type: PartToolResult, ToolUseID: call[0].ID, Text: "5"}}}}
	if _, err := model.Chat(context.Background(), Request{Messages: next}); err != nil {
		t.Fatal(err)
	}
	contents := m.bodies[1]["contents"].([]any)
	modelTurn := contents[1].(map[string]any)["parts"].([]any)
	if modelTurn[1].(map[string]any)["thoughtSignature"] != "ts1" {
		t.Fatalf("model turn = %v", modelTurn)
	}
	fr := contents[2].(map[string]any)["parts"].([]any)[0].(map[string]any)["functionResponse"].(map[string]any)
	if fr["name"] != "add" || fr["response"].(map[string]any)["result"] != float64(5) {
		t.Fatalf("function response = %v", fr)
	}
}

func TestGeminiStreamingAndSafety(t *testing.T) {
	m := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		sse(w,
			`data: {"candidates":[{"content":{"parts":[{"text":"Hi "}]}}]}`,
			`data: {"candidates":[{"content":{"parts":[{"text":"there"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2}}`)
	})
	model, _ := New(provider(t, "ai_gemini"), m.srv.URL, "gemini-x", egress("X-Goog-Api-Key", "gk"))
	var got strings.Builder
	res, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "hi")}, Stream: true, OnText: func(s string) { got.WriteString(s) }})
	if err != nil || got.String() != "Hi there" || res.Message.TextOf() != "Hi there" || res.Usage.Input != 3 {
		t.Fatalf("got %q res %+v err %v", got.String(), res, err)
	}
	if !strings.HasSuffix(m.paths[0], ":streamGenerateContent?alt=sse") {
		t.Fatalf("path %s", m.paths[0])
	}
	blocked := newMock(t, func(w http.ResponseWriter, body map[string]any) {
		fmt.Fprint(w, `{"promptFeedback":{"blockReason":"SAFETY"}}`)
	})
	model, _ = New(provider(t, "ai_gemini"), blocked.srv.URL, "gemini-x", egress("X-Goog-Api-Key", "gk"))
	if res, err := model.Chat(context.Background(), Request{Messages: []Message{Text("user", "hi")}}); err != nil || res.StopReason != StopRefusal {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestPrices(t *testing.T) {
	p, ok := BuiltinPrice("claude-opus-5-5")
	if !ok {
		t.Fatal("Opus 5.5 is priced")
	}
	// 1M input at $4 and 100k output at $20 is $6.
	if got := p.Cost(Usage{Input: 1_000_000, Output: 100_000}); got != 6_000_000 {
		t.Fatalf("cost = %d", got)
	}
	h, _ := BuiltinPrice("claude-haiku-5-5")
	if h.Cost(Usage{Input: 1000, Output: 1000}) != 600 || h.Cost(Usage{Input: 200_000}) != 100_000 {
		t.Fatalf("haiku = %d, %d", h.Cost(Usage{Input: 1000, Output: 1000}), h.Cost(Usage{Input: 200_000}))
	}
	if got := h.Cost(Usage{CacheRead: 200_000, CacheWrite: 1_000_000}); got != 635_000 {
		t.Fatalf("haiku's cache over 100k tokens = %d", got)
	}
	if _, ok := BuiltinPrice("gpt-x"); ok {
		t.Fatal("other providers' models are priced by administrators")
	}
}
