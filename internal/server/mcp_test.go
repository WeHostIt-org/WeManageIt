package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMCP drives the MCP endpoint as an AI client with an API key: it runs
// a deployed Action as a tool, develops a Flow with the management tools,
// and is held to production protection.
func TestMCP(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "mcp", 33)
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := core.call
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "mcp", "password": "mcp-password", "setupToken": "setup"}, 200)
	var key struct{ Key string }
	json.Unmarshal(call(admin, "POST", "/api/me/api-keys", map[string]any{"name": "claude", "role": "admin", "days": 1}, 201), &key)
	ws := idOf(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Agents"}, 200))
	call(admin, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "Add numbers", "description": "Adds two numbers",
		"script": "export function main(a: number, b: number = 1) { return { sum: a + b }; }\n"}, 200)

	id := 0
	rpc := func(method string, params any, notification bool) (int, map[string]any) {
		t.Helper()
		msg := map[string]any{"jsonrpc": "2.0", "method": method}
		if params != nil {
			msg["params"] = params
		}
		if !notification {
			id++
			msg["id"] = id
		}
		b, _ := json.Marshal(msg)
		req, _ := http.NewRequestWithContext(ctx, "POST", core.srv.URL+"/api/mcp?workspace="+ws, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+key.Key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("X-WMI-Request", "1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		var out map[string]any
		json.Unmarshal(data, &out)
		return res.StatusCode, out
	}
	toolCall := func(name string, args map[string]any) (bool, string) {
		t.Helper()
		_, out := rpc("tools/call", map[string]any{"name": name, "arguments": args}, false)
		res, ok := out["result"].(map[string]any)
		if !ok {
			t.Fatalf("%s: %v", name, out)
		}
		text := res["content"].([]any)[0].(map[string]any)["text"].(string)
		isErr, _ := res["isError"].(bool)
		return isErr, text
	}

	_, init := rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test"}}, false)
	result := init["result"].(map[string]any)
	if result["protocolVersion"] != "2025-06-18" || result["serverInfo"].(map[string]any)["name"] != "wemanageit" {
		t.Fatalf("initialize %v", init)
	}
	if code, _ := rpc("notifications/initialized", nil, true); code != 202 {
		t.Fatalf("notification answered %d", code)
	}
	_, list := rpc("tools/list", nil, false)
	tools := map[string]map[string]any{}
	for _, x := range list["result"].(map[string]any)["tools"].([]any) {
		tool := x.(map[string]any)
		tools[tool["name"].(string)] = tool
	}
	add, ok := tools["run_action_add_numbers"]
	if !ok || add["description"] != "Adds two numbers" || tools["save_item"] == nil {
		t.Fatalf("tools %v", tools)
	}
	if req := add["inputSchema"].(map[string]any)["required"]; req == nil || req.([]any)[0] != "a" {
		t.Fatalf("schema %v", add["inputSchema"])
	}
	if isErr, text := toolCall("run_action_add_numbers", map[string]any{"a": 40, "b": 2}); isErr || !strings.Contains(text, `"sum": 42`) {
		t.Fatalf("run %v %s", isErr, text)
	}

	// Developing a Flow: validate, save, read back, run, delete.
	spec := map[string]any{"definition": map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "add", "value": map[string]any{"type": "script", "path": "Add numbers",
			"input_transforms": map[string]any{"a": map[string]any{"type": "static", "value": 5}}}}}}}}
	if isErr, text := toolCall("validate_item", map[string]any{"workspace": ws, "kind": "flow", "name": "five", "spec": spec}); isErr || !strings.Contains(text, `"op": "create"`) {
		t.Fatalf("validate %v %s", isErr, text)
	}
	if isErr, text := toolCall("save_item", map[string]any{"workspace": ws, "kind": "flow", "name": "five", "spec": spec, "message": "From Claude"}); isErr {
		t.Fatal(text)
	}
	if isErr, text := toolCall("get_item", map[string]any{"workspace": ws, "kind": "flow", "name": "five"}); isErr || !strings.Contains(text, "path: Add numbers") {
		t.Fatalf("get %v %s", isErr, text)
	}
	if _, text := toolCall("list_versions", map[string]any{"workspace": ws, "kind": "flow", "name": "five"}); !strings.Contains(text, "From Claude") {
		t.Fatalf("versions %s", text)
	}
	if isErr, text := toolCall("run_flow_five", map[string]any{}); isErr || !strings.Contains(text, `"sum": 6`) {
		t.Fatalf("flow run %v %s", isErr, text)
	}
	if isErr, text := toolCall("save_item", map[string]any{"workspace": ws, "kind": "flow", "name": "broken", "spec": map[string]any{"definition": map[string]any{"value": map[string]any{"modules": []any{map[string]any{"id": "x", "value": map[string]any{"type": "script"}}}}}}}); !isErr {
		t.Fatalf("a broken flow saved: %s", text)
	}
	if isErr, text := toolCall("delete_item", map[string]any{"workspace": ws, "kind": "flow", "name": "five"}); isErr {
		t.Fatal(text)
	}
	if _, text := toolCall("list_items", map[string]any{"workspace": ws}); strings.Contains(text, "five") || !strings.Contains(text, "Add numbers") {
		t.Fatalf("items %s", text)
	}

	// Protected workspaces refuse changes from AI clients too.
	var rules map[string]any
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+ws+"/delivery", nil, 200), &rules)
	call(admin, "PUT", "/api/workspaces/"+ws+"/delivery", map[string]any{"protected": true, "version": rules["version"], "git": map[string]any{}}, 200)
	if isErr, text := toolCall("save_item", map[string]any{"workspace": ws, "kind": "flow", "name": "five", "spec": spec}); !isErr || !strings.Contains(text, "protected") {
		t.Fatalf("protected save %v %s", isErr, text)
	}
	if _, out := rpc("tools/call", map[string]any{"name": "nope"}, false); out["error"] == nil {
		t.Fatalf("unknown tool %v", out)
	}
	if _, out := rpc("resources/list", nil, false); out["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("unknown method %v", out)
	}
}
