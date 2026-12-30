package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// scriptedModel is a stand-in Anthropic endpoint that answers with what the
// test queued, and keeps what it was asked.
type scriptedModel struct {
	*httptest.Server
	mu    sync.Mutex
	queue []modelTurn
	asked []map[string]any
}

// modelTurn is one answer: some text, then tool calls (name, then input).
type modelTurn struct {
	say   string
	calls [][2]any
	hold  chan struct{}
}

func newScriptedModel(t *testing.T) *scriptedModel {
	m := &scriptedModel{}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		m.mu.Lock()
		m.asked = append(m.asked, body)
		n := len(m.asked)
		turn := modelTurn{say: "Nothing was queued."}
		if len(m.queue) > 0 {
			turn, m.queue = m.queue[0], m.queue[1:]
		}
		m.mu.Unlock()
		if turn.hold != nil {
			select {
			case <-turn.hold:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event string, data any) {
			b, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		}
		type o = map[string]any
		send("message_start", o{"type": "message_start", "message": o{"id": "m", "type": "message", "role": "assistant", "model": "claude", "content": []any{}, "usage": o{"input_tokens": 100, "output_tokens": 1}}})
		i := 0
		if turn.say != "" {
			send("content_block_start", o{"type": "content_block_start", "index": i, "content_block": o{"type": "text", "text": ""}})
			send("content_block_delta", o{"type": "content_block_delta", "index": i, "delta": o{"type": "text_delta", "text": turn.say}})
			send("content_block_stop", o{"type": "content_block_stop", "index": i})
			i++
		}
		stop := "end_turn"
		for _, c := range turn.calls {
			stop = "tool_use"
			in, _ := json.Marshal(c[1])
			send("content_block_start", o{"type": "content_block_start", "index": i, "content_block": o{"type": "tool_use", "id": fmt.Sprintf("toolu_%d_%d", n, i), "name": c[0], "input": o{}}})
			send("content_block_delta", o{"type": "content_block_delta", "index": i, "delta": o{"type": "input_json_delta", "partial_json": string(in)}})
			send("content_block_stop", o{"type": "content_block_stop", "index": i})
			i++
		}
		send("message_delta", o{"type": "message_delta", "delta": o{"stop_reason": stop}, "usage": o{"output_tokens": 20}})
		send("message_stop", o{"type": "message_stop"})
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *scriptedModel) next(turns ...modelTurn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queue = append(m.queue, turns...)
}

// last is the last request as JSON.
func (m *scriptedModel) last() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.asked) == 0 {
		return ""
	}
	b, _ := json.Marshal(m.asked[len(m.asked)-1])
	return string(b)
}

// TestAISessions covers AI Sessions through the server against a stand-in
// model: a Script, an app and a Flow are made and changed by conversation
// in drafts that preview jobs try, and only saving touches the workspace.
func TestAISessions(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// Without Deno (as in the pipeline), Scripts and backends are still asked
	// to run, but give no result.
	_, err := exec.LookPath(os.Getenv("DENO_BIN"))
	hasDeno := err == nil
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	model := newScriptedModel(t)
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID     any
			Method string
			Params map[string]any
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		w.Header().Set("Content-Type", "application/json")
		out := any(map[string]any{})
		switch in.Method {
		case "tools/list":
			out = map[string]any{"tools": []any{
				map[string]any{"name": "find_order", "description": "Finds an order", "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "delete_order", "description": "Deletes an order"}}}
		case "tools/call":
			out = map[string]any{"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("called %v", in.Params["name"])}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": in.ID, "result": out})
	}))
	defer mcp.Close()
	var posted atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { posted.Add(1) }))
	defer hook.Close()

	// People who are no administrators run scripts in a process sandbox
	// only. This stand-in runs its command, so the test needs no bubblewrap.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/bash\ndir=.\nwhile [ $# -gt 0 ] && [ \"$1\" != -- ]; do [ \"$1\" = --chdir ] && dir=$2; shift; done\nshift\ncd \"$dir\" && exec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "aisessions", 87)
	call := core.call
	person := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	root := person()
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(root, "PUT", "/api/flows/settings", map[string]any{"privateHosts": []string{"127.0.0.1"}}, 200)
	call(root, "PUT", "/api/actions/isolation", map[string]any{"required": true, "default": map[string]any{"mode": "process", "network": "full"}}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Shop"}, 200))
	cred := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Claude", "type": "ai_anthropic",
		"value": map[string]any{"apiKey": "sk-ant-test", "baseUrl": model.URL, "allowedHosts": strings.TrimPrefix(model.URL, "http://")}}, 200))
	call(root, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 200)
	role := idOf(call(root, "POST", "/api/iam/roles", map[string]any{"name": "Uses AI", "rights": []string{"ai.use"}}, 200))
	dev, viewer := person(), person()
	for name, who := range map[string]struct {
		c    *http.Client
		role string
	}{"dana": {dev, "developer"}, "vera": {viewer, "viewer"}} {
		id := idOf(call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201))
		call(root, "POST", "/api/iam/roles/"+role+"/assignments", map[string]string{"principal": "user:" + id}, 200)
		call(who.c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": who.role}, 200)
		var invites []struct{ ID string }
		_ = json.Unmarshal(call(who.c, "GET", "/api/invitations", nil, 200), &invites)
		call(who.c, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}

	get := func(c *http.Client, id string) map[string]any {
		return decodeMap(call(c, "GET", "/api/ai-sessions/"+id, nil, 200))
	}
	settle := func(c *http.Client, id string) map[string]any {
		t.Helper()
		for i := 0; ; i++ {
			s := get(c, id)
			if s["state"] != "working" {
				return s
			}
			if i > 600 {
				t.Fatalf("still working: %v", s)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	text := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	want := func(s map[string]any, state string) {
		t.Helper()
		if s["state"] != state {
			t.Fatalf("state %v, want %s: %v\n%s", s["state"], state, s["error"], text(s["messages"]))
		}
	}

	// --- Who, and what the administrators allow ---
	call(viewer, "GET", "/api/ai-sessions?workspaceId="+ws, nil, 403)
	call(viewer, "POST", "/api/ai-sessions", map[string]any{"workspaceId": ws, "kind": "script", "text": "Hi"}, 403)
	set := decodeMap(call(viewer, "GET", "/api/ai-sessions/settings?workspaceId="+ws, nil, 200))
	if set["shown"] != true || len(set["models"].([]any)) != 0 || set["mayChange"] != false {
		t.Fatalf("settings for a viewer: %v", set)
	}
	change := map[string]any{"workspaceId": ws, "shown": true, "credentials": []string{cred}, "tokens": 5000, "preview": true, "readWorkspace": true, "webSearch": true,
		"servers": []any{map[string]any{"name": "Orders", "url": mcp.URL, "tools": []string{}, "exclude": []string{"delete_order"}, "count": 2}}, "version": 0}
	call(dev, "PUT", "/api/ai-sessions/settings", change, 403)
	call(dev, "POST", "/api/ai-sessions/skills", map[string]any{"workspaceId": ws, "name": "x", "applies": "always", "content": "x"}, 403)
	if tools := string(call(root, "POST", "/api/ai-sessions/settings/tools", map[string]any{"workspaceId": ws, "url": mcp.URL}, 200)); !strings.Contains(tools, "find_order") || !strings.Contains(tools, "delete_order") {
		t.Fatalf("tools: %s", tools)
	}
	call(root, "PUT", "/api/ai-sessions/settings", change, 200)
	call(root, "PUT", "/api/ai-sessions/settings", change, 409)
	call(root, "POST", "/api/ai-sessions/skills", map[string]any{"workspaceId": ws, "name": "Shop conventions", "applies": "always", "content": "Amounts are in euros."}, 200)
	call(root, "POST", "/api/ai-sessions/skills", map[string]any{"workspaceId": ws, "name": "Shop conventions", "applies": "always", "content": "Again"}, 409)
	call(root, "POST", "/api/ai-sessions/skills", map[string]any{"workspaceId": ws, "name": "Refunds", "applies": "asked", "description": "When it pays money back", "content": "Refunds need a reason."}, 200)
	call(root, "POST", "/api/ai-sessions/skills", map[string]any{"workspaceId": ws, "name": "App style", "applies": "app", "content": "Buttons are blue."}, 200)

	// --- A Script, by a developer ---
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	model.next(
		modelTurn{say: "I'll look at the refund rules.", calls: [][2]any{{"read_skill", map[string]any{"name": "Refunds"}}, {"s1__find_order", map[string]any{"id": 7}}, {"list_workspace", map[string]any{"kind": "credentials"}}}},
		modelTurn{calls: [][2]any{{"set_details", map[string]any{"name": "Refund Total", "description": "Adds refunds up"}},
			{"write_file", map[string]any{"path": "main.ts", "content": "export async function main(a: number, b = 2) {\n  console.log('adding');\n  return { total: a + b };\n}\n"}},
			{"edit_file", map[string]any{"path": "main.ts", "old": "nowhere", "new": "x"}}}},
		modelTurn{calls: [][2]any{{"run_preview", map[string]any{"arguments": map[string]any{"a": 40}}}}},
		modelTurn{say: "It adds refunds up. A preview gave 42."},
	)
	s := decodeMap(call(dev, "POST", "/api/ai-sessions", map[string]any{"workspaceId": ws, "kind": "script", "text": "Add two refunds up, like this sketch", "attachments": []any{
		map[string]any{"name": "sketch.png", "data": base64.StdEncoding.EncodeToString(png)}, map[string]any{"name": "notes.txt", "data": base64.StdEncoding.EncodeToString([]byte("refund-notes"))}}}, 201))
	id := s["id"].(string)
	s = settle(dev, id)
	want(s, "ready")
	runs := s["runs"].([]any)
	if s["title"] != "Refund Total" || len(runs) != 1 || hasDeno && text(runs[0].(map[string]any)["result"]) != `{"total":42}` || runs[0].(map[string]any)["byAi"] != true {
		t.Fatalf("session: %v\n%s", s["title"], text(runs))
	}
	log := text(s["messages"])
	for _, part := range []string{"sketch.png", "Read the skill Refunds", "Called find_order on Orders", "Set the name and details", "Wrote main.ts", "Ran the draft in a preview job", "gave 42"} {
		if !strings.Contains(log, part) {
			t.Fatalf("no %q in the conversation: %s", part, log)
		}
	}
	asked := model.last()
	given := []string{"Amounts are in euros", "Refunds need a reason", "called find_order", "refund-notes", `"media_type":"image/png"`, "0 times", "web_search"}
	if hasDeno {
		given = append(given, `Result: {\"total\":42}`)
	}
	for _, part := range given {
		if !strings.Contains(asked, part) {
			t.Fatalf("the model was not given %q: %.6000s", part, asked)
		}
	}
	for _, part := range []string{"sk-ant-test", "delete_order", "Buttons are blue"} {
		if strings.Contains(asked, part) {
			t.Fatalf("the model was given %q", part)
		}
	}
	// It is the developer's own, and nothing is saved yet.
	call(root, "GET", "/api/ai-sessions/"+id, nil, 404)
	if list := string(call(root, "GET", "/api/actions?workspace="+ws, nil, 200)); strings.Contains(list, "Refund Total") {
		t.Fatal("the draft was saved")
	}
	call(dev, "POST", "/api/ai-sessions/"+id+"/runs", map[string]any{"arguments": map[string]any{"a": 1, "b": 1}}, 202)
	s = decodeMap(call(dev, "POST", "/api/ai-sessions/"+id+"/save", map[string]any{}, 200))
	want(s, "saved")
	script := s["itemId"].(string)
	saved := decodeMap(call(root, "GET", "/api/actions/"+script, nil, 200))
	if saved["name"] != "Refund Total" || !strings.Contains(saved["script"].(string), "total: a + b") || s["changed"] != false {
		t.Fatalf("saved: %v", saved)
	}

	// Asking the person, then their answer, on the saved Script.
	model.next(modelTurn{calls: [][2]any{{"ask_person", map[string]any{"question": "Round it?", "options": []string{"Yes", "No"}}}}})
	call(dev, "POST", "/api/ai-sessions/"+id+"/messages", map[string]any{"text": "Handle cents"}, 202)
	s = settle(dev, id)
	want(s, "asks")
	model.next(modelTurn{calls: [][2]any{{"edit_file", map[string]any{"path": "main.ts", "old": "a + b", "new": "Math.round(a + b)"}}}}, modelTurn{say: "Rounded."})
	call(dev, "POST", "/api/ai-sessions/"+id+"/messages", map[string]any{"text": "Yes"}, 202)
	s = settle(dev, id)
	want(s, "ready")
	if c := text(s["changes"]); !strings.Contains(c, "main.ts") || s["changed"] != true {
		t.Fatalf("changes: %s", c)
	}
	// Someone saves the Script meanwhile: theirs is not lost unasked.
	saved["description"] = "Theirs"
	call(root, "PUT", "/api/actions/"+script, saved0(saved, "name", "description", "runtime", "settings", "script", "arguments", "schema", "version"), 200)
	call(dev, "POST", "/api/ai-sessions/"+id+"/save", map[string]any{}, 409)
	if got := get(dev, id); got["savedChange"] != "root" {
		t.Fatalf("savedChange: %v", got["savedChange"])
	}
	s = decodeMap(call(dev, "POST", "/api/ai-sessions/"+id+"/save", map[string]any{"replace": true}, 200))
	if s["baseVersion"] != 3.0 {
		t.Fatalf("version: %v", s["baseVersion"])
	}
	// Discarding goes back to what was saved.
	model.next(modelTurn{calls: [][2]any{{"write_file", map[string]any{"path": "main.ts", "content": "oops"}}}}, modelTurn{say: "Done."})
	call(dev, "POST", "/api/ai-sessions/"+id+"/messages", map[string]any{"text": "Break it"}, 202)
	want(settle(dev, id), "ready")
	s = decodeMap(call(dev, "POST", "/api/ai-sessions/"+id+"/discard", map[string]any{}, 200))
	if strings.Contains(text(s["draft"]), "oops") {
		t.Fatal("the change was not discarded")
	}

	// --- Two sessions at once; stopping one, and the token limit ---
	hold := make(chan struct{})
	model.next(modelTurn{say: "Late", hold: hold})
	one := idOf(call(dev, "POST", "/api/ai-sessions", map[string]any{"workspaceId": ws, "kind": "script", "text": "One"}, 201))
	time.Sleep(300 * time.Millisecond)
	model.next(modelTurn{say: "Two is done."})
	two := idOf(call(dev, "POST", "/api/ai-sessions", map[string]any{"workspaceId": ws, "kind": "script", "itemId": script, "text": "Two"}, 201))
	want(settle(dev, two), "ready")
	if got := get(dev, one); got["state"] != "working" {
		t.Fatalf("the first session: %v", got["state"])
	}
	call(dev, "POST", "/api/ai-sessions/"+one+"/messages", map[string]any{"text": "More"}, 409)
	s = decodeMap(call(dev, "POST", "/api/ai-sessions/"+one+"/stop", map[string]any{}, 200))
	close(hold)
	if want(s, "ready"); !strings.Contains(s["error"].(string), "Stopped") {
		t.Fatalf("stopped: %v", s["error"])
	}
	var list []map[string]any
	_ = json.Unmarshal(call(dev, "GET", "/api/ai-sessions?workspaceId="+ws, nil, 200), &list)
	if len(list) != 3 {
		t.Fatalf("%d sessions", len(list))
	}
	_ = json.Unmarshal(call(dev, "GET", "/api/ai-sessions?workspaceId="+ws+"&item="+script, nil, 200), &list)
	if len(list) != 2 {
		t.Fatalf("%d sessions on the Script", len(list))
	}
	change["tokens"], change["version"] = 1000, 1
	call(root, "PUT", "/api/ai-sessions/settings", change, 200)
	call(dev, "POST", "/api/ai-sessions/"+id+"/messages", map[string]any{"text": "More"}, 202)
	if s = settle(dev, id); s["state"] != "failed" || !strings.Contains(s["error"].(string), "tokens") {
		t.Fatalf("limit: %v %v", s["state"], s["error"])
	}
	change["tokens"], change["version"] = 100000, 2
	call(root, "PUT", "/api/ai-sessions/settings", change, 200)

	// --- An app, with its live preview, in a fork made for it ---
	model.next(
		modelTurn{calls: [][2]any{{"set_details", map[string]any{"name": "Orders Today"}}, {"write_file", map[string]any{"path": "src/App.tsx", "content": "export default function App() { return <h1>Orders; }"}}, {"build_preview", map[string]any{}}}},
		modelTurn{calls: [][2]any{{"write_file", map[string]any{"path": "src/main.ts", "content": "import { backend } from \"wmi\";\ndocument.body.textContent = \"orders-marker\";\nvoid backend.orders({});\n"}},
			{"write_file", map[string]any{"path": "backend/orders.ts", "content": "export async function main() { return [1, 2, 3]; }"}}, {"build_preview", map[string]any{}}, {"run_backend", map[string]any{"name": "orders"}}}},
		modelTurn{say: "Look at the preview."},
	)
	s = decodeMap(call(dev, "POST", "/api/ai-sessions", map[string]any{"workspaceId": ws, "kind": "app", "framework": "vanilla", "text": "A page of today's orders"}, 201))
	app := s["id"].(string)
	s = settle(dev, app)
	want(s, "ready")
	if !strings.Contains(model.last(), "Buttons are blue") {
		t.Fatal("the app skill was not read")
	}
	preview, _ := s["preview"].(string)
	if !strings.HasPrefix(preview, "/apps/draft-") || len(s["runs"].([]any)) != 3 && len(s["runs"].([]any)) != 2 {
		t.Fatalf("preview %q, runs %s\n%s", preview, text(s["runs"]), text(s["messages"]))
	}
	path, build, _ := strings.Cut(strings.TrimPrefix(preview, "/apps/"), "?preview=")
	call(dev, "GET", "/app-api/"+path+"/info?preview="+build, nil, 200)
	call(viewer, "GET", "/app-api/"+path+"/info?preview="+build, nil, 404)
	if hasDeno {
		if out := string(call(dev, "POST", "/app-api/"+path+"/backends/orders", map[string]any{"args": map[string]any{}, "preview": build}, 200)); !strings.Contains(out, "[1,2,3]") {
			t.Fatalf("backend: %s", out)
		}
	}
	for _, where := range []string{"/api/apps?workspace=" + ws, "/api/workspaces/" + ws + "/items"} {
		if list := string(call(root, "GET", where, nil, 200)); strings.Contains(list, "draft-") {
			t.Fatalf("%s lists the draft app: %s", where, list)
		}
	}
	s = decodeMap(call(dev, "POST", "/api/ai-sessions/"+app+"/save", map[string]any{}, 200))
	if list := string(call(root, "GET", "/api/apps?workspace="+ws, nil, 200)); !strings.Contains(list, `"path":"orders-today"`) || strings.Contains(list, `"draft":true`) {
		t.Fatalf("apps: %s", list)
	}

	// --- A Flow: the model's preview skips what changes things ---
	flow := map[string]any{"summary": "Greets and tells.", "nodes": []any{map[string]any{"id": "start", "name": "Start", "type": "trigger.manual"},
		map[string]any{"id": "tell", "name": "Tell", "type": "core.http", "parameters": map[string]any{"method": "POST", "url": hook.URL}}}, "edges": []any{map[string]any{"source": "start", "target": "tell"}}}
	model.next(
		modelTurn{calls: [][2]any{{"set_details", map[string]any{"name": "Tell the Shop"}}, {"propose_graph", flow}, {"run_preview", map[string]any{}}}},
		modelTurn{say: "It works."},
	)
	s = decodeMap(call(dev, "POST", "/api/ai-sessions", map[string]any{"workspaceId": ws, "kind": "flow", "text": "Tell the shop"}, 201))
	fl := s["id"].(string)
	s = settle(dev, fl)
	want(s, "ready")
	if r := text(s["runs"]); !strings.Contains(r, `"state":"succeeded"`) || !strings.Contains(model.last(), "Tell: ") {
		t.Fatalf("the model's preview: %s", r)
	}
	if posted.Load() != 0 {
		t.Fatalf("the model's preview posted %d times", posted.Load())
	}
	call(dev, "POST", "/api/ai-sessions/"+fl+"/runs", map[string]any{}, 202)
	for i := 0; posted.Load() == 0; i++ {
		if i > 100 {
			t.Fatalf("the person's preview posted nothing: %s", text(get(dev, fl)["runs"]))
		}
		time.Sleep(100 * time.Millisecond)
	}
	s = decodeMap(call(dev, "POST", "/api/ai-sessions/"+fl+"/save", map[string]any{}, 200))
	want(s, "saved")

	// --- A fork keeps the work apart, and follows the same settings ---
	model.next(modelTurn{calls: [][2]any{{"edit_file", map[string]any{"path": "main.ts", "old": "adding", "new": "forked"}}}}, modelTurn{say: "Changed in the fork."})
	s = decodeMap(call(root, "POST", "/api/ai-sessions", map[string]any{"workspaceId": ws, "kind": "script", "itemId": script, "fork": "Shop v2", "credential": cred, "text": "Say forked"}, 201))
	fork := s["id"].(string)
	s = settle(root, fork)
	want(s, "ready")
	if s["forkOf"] != "Shop" || s["workspaceName"] != "Shop v2" || s["itemId"] == script {
		t.Fatalf("fork: %v %v", s["forkOf"], s["workspaceName"])
	}
	call(root, "POST", "/api/ai-sessions/"+fork+"/save", map[string]any{}, 200)
	if now := decodeMap(call(root, "GET", "/api/actions/"+script, nil, 200)); strings.Contains(now["script"].(string), "forked") {
		t.Fatal("the fork's change reached the workspace")
	}
	change["shown"], change["version"], change["workspaceId"] = false, 0, s["workspaceId"]
	call(root, "PUT", "/api/ai-sessions/settings", change, 409)

	// --- Turned off: gone for everyone, the sessions kept ---
	change["version"], change["workspaceId"] = 3, ws
	call(root, "PUT", "/api/ai-sessions/settings", change, 200)
	call(dev, "GET", "/api/ai-sessions?workspaceId="+ws, nil, 403)
	call(dev, "GET", "/api/ai-sessions/"+id, nil, 403)
	call(root, "GET", "/api/ai-sessions/"+fork, nil, 403)
	change["shown"], change["version"] = true, 4
	call(root, "PUT", "/api/ai-sessions/settings", change, 200)
	get(dev, id)
	call(dev, "DELETE", "/api/ai-sessions/"+id, nil, 200)
	call(dev, "GET", "/api/ai-sessions/"+id, nil, 404)
}

// saved0 keeps the named fields of an item, to save it again.
func saved0(item map[string]any, fields ...string) map[string]any {
	out := map[string]any{}
	for _, f := range fields {
		out[f] = item[f]
	}
	return out
}
