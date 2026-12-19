package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestAIAgent runs an AI Agent through the server against a mock Anthropic
// endpoint: the key added at egress, a node as a tool, a signed-in chat
// that streams events and remembers its session, a public chat behind its
// token and allowed origins, usage counted by workspace, model and Flow,
// and a token budget that stops further calls.
func TestAIAgent(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	const key = "sk-ant-test-0123456789abcdef"
	var mu sync.Mutex
	var sent []map[string]any
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if r.Header.Get("X-Api-Key") != key {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"type":"error","error":{"type":"authentication_error","message":"no key"}}`)
			return
		}
		mu.Lock()
		sent = append(sent, body)
		mu.Unlock()
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, e := range []string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":40,"output_tokens":1}}}`,
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello "}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"there"}}`,
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}`,
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`,
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
			} {
				fmt.Fprint(w, e+"\n\n")
			}
			return
		}
		// Not streamed: the first call of a turn asks for the tool, the
		// second answers with its result.
		w.Header().Set("Content-Type", "application/json")
		msgs, _ := body["messages"].([]any)
		last, _ := msgs[len(msgs)-1].(map[string]any)
		if content, _ := last["content"].([]any); len(content) > 0 && content[0].(map[string]any)["type"] == "tool_result" {
			fmt.Fprint(w, `{"id":"m2","type":"message","role":"assistant","model":"claude-sonnet-5-5","stop_reason":"end_turn","content":[{"type":"text","text":"The sum is 5."}],"usage":{"input_tokens":120,"output_tokens":8}}`)
			return
		}
		fmt.Fprint(w, `{"id":"m1","type":"message","role":"assistant","model":"claude-sonnet-5-5","stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_1","name":"add_numbers","input":{"a":2,"b":3}}],"usage":{"input_tokens":100,"output_tokens":12}}`)
	}))
	defer model.Close()

	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "aiagent", 63)
	call, srv := core.call, core.srv
	jar, _ := cookiejar.New(nil)
	root, anonymous := &http.Client{Jar: jar}, &http.Client{}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "AI"}, 200))
	cred := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Claude", "type": "ai_anthropic",
		"value": map[string]any{"apiKey": key, "baseUrl": model.URL, "allowedHosts": strings.TrimPrefix(model.URL, "http://")}}, 200))
	// Flows' cloud calls follow the AI policy (docs/AI.md); the one action that keeps
	// workspaces' AI Credentials working as before.
	call(root, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 200)

	agent := func(stream bool) map[string]any {
		return map[string]any{"id": "agent", "name": "Agent", "type": "ai.agent", "credentials": map[string]string{"credential": cred},
			"parameters": map[string]any{"model": "claude-sonnet-5-5", "stream": stream, "memory": "conversation"}}
	}
	edge := func(id, from, to string) map[string]any {
		return map[string]any{"id": id, "source": from, "target": to}
	}
	save := func(name string, nodes, edges []map[string]any) string {
		t.Helper()
		return idOf(call(root, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": name, "kind": "graph",
			"graph": map[string]any{"nodes": nodes, "edges": edges}}, 200))
	}
	// chat posts a message and returns the stream's events by name.
	chat := func(c *http.Client, path, message, session string, want int, header ...string) (map[string][]map[string]any, string) {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"message": message, "sessionId": session})
		url := srv.URL + "/chat/" + path + "/messages"
		if strings.HasPrefix(path, "/") {
			url = srv.URL + path
		}
		req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-WMI-Request", "1")
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("chat %s: %d %s", path, res.StatusCode, data)
		}
		events := map[string][]map[string]any{}
		for _, block := range strings.Split(string(data), "\n\n") {
			var name, payload string
			for _, line := range strings.Split(block, "\n") {
				if v, ok := strings.CutPrefix(line, "event: "); ok {
					name = v
				} else if v, ok := strings.CutPrefix(line, "data: "); ok {
					payload = v
				}
			}
			if name != "" {
				var v map[string]any
				_ = json.Unmarshal([]byte(payload), &v)
				events[name] = append(events[name], v)
			}
		}
		return events, res.Header.Get("Access-Control-Allow-Origin") + "|" + string(data)
	}

	// A signed-in chat: the agent calls its tool and answers.
	ops := save("Ops Chat", []map[string]any{
		{"id": "chat", "name": "Chat", "type": "trigger.chat", "parameters": map[string]any{"path": "/ops", "auth": "user"}},
		agent(false),
		{"id": "add", "name": "Add Numbers", "type": "core.set",
			"parameters": map[string]any{"mode": "json", "include": "none", "json": "{{ { sum: $tool.input.a + $tool.input.b } }}"},
			"settings": map[string]any{"tool": map[string]any{"description": "Adds a and b.", "inputs": []map[string]any{
				{"name": "a", "type": "number", "required": true}, {"name": "b", "type": "number", "required": true}}}}},
	}, []map[string]any{edge("e1", "chat", "agent"),
		{"id": "t1", "source": "agent", "sourceHandle": "tools", "target": "add", "targetHandle": "tool"}})
	info := map[string]any{}
	_ = json.Unmarshal(call(anonymous, "GET", "/hooks/chat/ops", nil, 200), &info)
	if info["signIn"] != true || info["public"] != false {
		t.Fatalf("chat info: %v", info)
	}
	chat(anonymous, "ops", "add 2 and 3", "s1", 401)
	events, all := chat(root, "ops", "add 2 and 3", "s1", 200)
	if len(events["done"]) != 1 || events["done"][0]["output"] != "The sum is 5." || len(events["tool"]) == 0 || events["tool"][0]["tool"] != "add_numbers" {
		t.Fatalf("signed-in chat: %s", all)
	}
	if strings.Contains(all, key) {
		t.Fatal("the key reached the chat")
	}
	mu.Lock()
	tools, _ := sent[0]["tools"].([]any)
	result, _ := json.Marshal(sent[1]["messages"])
	mu.Unlock()
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "add_numbers" || !strings.Contains(string(result), `\"sum\":5`) && !strings.Contains(string(result), `"sum":5`) {
		t.Fatalf("tools %v, tool result %s", tools, result)
	}
	var sessions []map[string]any
	_ = json.Unmarshal(call(root, "GET", "/api/flows/"+ops+"/ai-sessions", nil, 200), &sessions)
	if len(sessions) != 1 {
		t.Fatalf("sessions: %v", sessions)
	}

	// A public chat needs its token and allows only its origins.
	help := save("Help Chat", []map[string]any{
		{"id": "chat", "name": "Chat", "type": "trigger.chat", "parameters": map[string]any{"path": "/help", "auth": "none", "allowedOrigins": "https://site.example"}},
		agent(true),
	}, []map[string]any{edge("e1", "chat", "agent")})
	call(anonymous, "GET", "/hooks/chat/help", nil, 404)
	chat(anonymous, "help", "hi", "p1", 404)
	var tok struct{ Token string }
	_ = json.Unmarshal(call(root, "POST", "/api/flows/"+help+"/nodes/chat/chat-token", nil, 200), &tok)
	if !strings.HasPrefix(tok.Token, "pub_") {
		t.Fatalf("token: %q", tok.Token)
	}
	call(anonymous, "GET", "/hooks/chat/help?token="+tok.Token, nil, 200)
	chat(anonymous, "help", "hi", "p1", 403, "X-Chat-Token", tok.Token, "Origin", "https://evil.example")
	events, all = chat(anonymous, "help", "hi", "p1", 200, "X-Chat-Token", tok.Token, "Origin", "https://site.example")
	var streamed strings.Builder
	for _, e := range events["token"] {
		streamed.WriteString(fmt.Sprint(e["text"]))
	}
	if !strings.HasPrefix(all, "https://site.example|") || streamed.String() != "Hello there" || events["done"][0]["output"] != "Hello there" {
		t.Fatalf("public chat: %s", all)
	}

	// Usage by model and Flow; a token budget stops the next call.
	var usage struct {
		Models []struct {
			Model              string
			Calls, InputTokens int64
		}
		Flows []struct {
			FlowID string
			Calls  int64
		}
		Providers []struct {
			Provider string
			Tokens   int64
		}
	}
	_ = json.Unmarshal(call(root, "GET", "/api/flows/ai/usage?workspaceId="+ws, nil, 200), &usage)
	if len(usage.Models) != 1 || usage.Models[0].Calls != 3 || usage.Models[0].InputTokens != 260 || len(usage.Flows) != 2 {
		t.Fatalf("usage: %+v", usage)
	}
	// The Builder's Test Chat reaches a public chat without its token, as
	// the signed-in person, and names the run first.
	chat(anonymous, "/api/flows/"+help+"/nodes/chat/test-chat", "hi", "t1", 401)
	events, _ = chat(root, "/api/flows/"+help+"/nodes/chat/test-chat", "hi", "t1", 200)
	if len(events["run"]) != 1 || events["run"][0]["jobId"] == "" || events["done"][0]["output"] != "Hello there" {
		t.Fatalf("test chat: %v", events)
	}
	call(root, "POST", "/api/flows/"+help+"/nodes/agent/test-chat", map[string]any{"message": "hi"}, 404)
	call(root, "PUT", "/api/flows/ai/limits", map[string]any{"workspaceId": ws, "provider": "ai_anthropic", "scope": "instance", "monthlyTokens": 100}, 200)
	mu.Lock()
	before := len(sent)
	mu.Unlock()
	events, all = chat(anonymous, "help", "again", "p2", 200, "X-Chat-Token", tok.Token)
	mu.Lock()
	after := len(sent)
	mu.Unlock()
	if len(events["error"]) != 1 || after != before || strings.Contains(all, "100") {
		t.Fatalf("over the budget: %d calls, %s", after-before, all)
	}
}
