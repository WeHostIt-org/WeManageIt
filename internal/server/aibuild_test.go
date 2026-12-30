package server

import (
	"bufio"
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

// TestAIBuildAndEvaluations covers Automation v2 MR 18 through the server
// against a mock Anthropic endpoint: Build with AI streams a checked
// proposal and saves nothing, and an Evaluation runs its cases as test
// runs that skip what changes things, scores them with plain checks and
// an AI Judge, and keeps the run per Flow version.
func TestAIBuildAndEvaluations(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	const key = "sk-ant-test-0123456789abcdef"
	var mu sync.Mutex
	var sent []map[string]any
	posted := 0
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
			// Build with AI: a plan, then the graph.
			graph := `{"summary":"Greets the caller.","nodes":[{"id":"start","name":"Start","type":"trigger.manual"},{"id":"greet","name":"Greet","type":"core.set","parameters":{"mode":"json","json":"{{ { reply: 'Hi ' + $json.name } }}"}}],"edges":[{"source":"start","target":"greet"}]}`
			w.Header().Set("Content-Type", "text/event-stream")
			for _, e := range []string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":400,"output_tokens":1}}}`,
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"A Start and a Set."}}`,
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}`,
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"propose_graph","input":{}}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":` + fmt.Sprintf("%q", graph) + `}}`,
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":1}`,
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":90}}`,
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
			} {
				fmt.Fprint(w, e+"\n\n")
			}
			return
		}
		// The AI Judge.
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"j","type":"message","role":"assistant","model":"claude-haiku-5-5","stop_reason":"end_turn","content":[{"type":"text","text":"{\"score\":0.5,\"reason\":\"Polite but short.\"}"}],"usage":{"input_tokens":50,"output_tokens":10}}`)
	}))
	defer model.Close()
	// A POST the evaluation must skip.
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		posted++
		mu.Unlock()
	}))
	defer hook.Close()

	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "aibuild", 81)
	call, srv := core.call, core.srv
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "AI"}, 200))
	cred := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Claude", "type": "ai_anthropic",
		"value": map[string]any{"apiKey": key, "baseUrl": model.URL, "allowedHosts": strings.TrimPrefix(model.URL, "http://")}}, 200))
	// Flows' cloud calls follow the AI policy (docs/AI.md); the one action that keeps
	// workspaces' AI Credentials working as before.
	call(root, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 200)

	// --- Build with AI ---
	buildBody, _ := json.Marshal(map[string]any{"workspaceId": ws, "credential": cred, "mode": "create", "prompt": "Greet whoever calls"})
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/flows/ai/build", bytes.NewReader(buildBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	res, err := root.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := res.Header.Get("Content-Type"); res.StatusCode != 200 || ct != "text/event-stream" {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("build: %d %s %s", res.StatusCode, ct, b)
	}
	events := map[string][]map[string]any{}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	name := ""
	for sc.Scan() {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			name = v
		} else if v, ok := strings.CutPrefix(line, "data: "); ok {
			var d map[string]any
			_ = json.Unmarshal([]byte(v), &d)
			events[name] = append(events[name], d)
		}
	}
	res.Body.Close()
	if len(events["proposal"]) != 1 || len(events["text"]) == 0 {
		t.Fatalf("build events: %v", events)
	}
	prop := events["proposal"][0]
	if prop["summary"] != "Greets the caller." || len(prop["problems"].([]any)) != 0 || len(prop["changes"].([]any)) != 2 {
		t.Fatalf("proposal: %v", prop)
	}
	if usage, _ := prop["usage"].(map[string]any); usage["inputTokens"] == nil {
		t.Fatalf("usage: %v", prop["usage"])
	}
	if first := sent[0]; first["model"] != "claude-opus-5-5" || first["stream"] != true {
		t.Fatalf("build request: %v", first)
	}
	var audit []map[string]any
	_ = json.Unmarshal(call(root, "GET", "/api/audit?action=ai.build", nil, 200), &audit)
	if b, _ := json.Marshal(audit); !bytes.Contains(b, []byte("ai.build")) || bytes.Contains(b, []byte("Greet whoever calls")) {
		t.Fatalf("audit: %s", b)
	}
	// Viewers and people outside the workspace may not build.
	call(&http.Client{}, "POST", "/api/flows/ai/build", map[string]any{"workspaceId": ws}, 401)

	// --- Evaluations ---
	graph := prop["graph"].(map[string]any)
	nodes := graph["nodes"].([]any)
	nodes = append(nodes, map[string]any{"id": "notify", "name": "Notify", "type": "core.http", "parameters": map[string]any{"method": "POST", "url": hook.URL}})
	graph["nodes"] = nodes
	graph["edges"] = append(graph["edges"].([]any), map[string]any{"id": "e9", "source": "greet", "target": "notify"})
	flow := idOf(call(root, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": "Greeter", "kind": "graph", "graph": graph}, 200))
	base := "/api/flows/" + flow + "/evaluations"
	call(root, "POST", base, map[string]any{"name": "Bad", "checks": []any{map[string]any{"kind": "nope"}}}, 400)
	ev := decodeMap(call(root, "POST", base, map[string]any{"name": "Greetings", "checks": []any{
		map[string]any{"kind": "equals", "field": "reply", "weight": 2},
		map[string]any{"kind": "judge", "value": "Is the reply friendly?", "weight": 1},
	}, "judge": map[string]any{"credential": cred}}, 201))
	evID := ev["id"].(string)
	call(root, "POST", base+"/"+evID+"/cases/import", map[string]any{"cases": []any{
		map[string]any{"name": "Ada", "input": map[string]any{"name": "Ada"}, "expected": map[string]any{"reply": "Hi Ada"}},
		map[string]any{"name": "Bob", "input": map[string]any{"name": "Bob"}, "expected": map[string]any{"reply": "Hello Bob"}},
	}}, 201)
	run := decodeMap(call(root, "POST", base+"/"+evID+"/runs", map[string]any{}, 202))
	runID := run["id"].(string)
	var got map[string]any
	for i := 0; ; i++ {
		got = decodeMap(call(root, "GET", "/api/flows/"+flow+"/evaluation-runs/"+runID, nil, 200))
		if got["state"] != "running" {
			break
		}
		if i > 150 {
			t.Fatalf("still running: %v", got)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got["state"] != "done" || got["total"] != 2.0 || got["passed"] != 1.0 || got["version"] != 1.0 {
		t.Fatalf("run: %v", got)
	}
	// Ada: equals 1 (weight 2) and judge 0.5 → 0.833; Bob: 0.5/3 → 0.167.
	if s := got["score"].(float64); s < 0.49 || s > 0.51 {
		t.Fatalf("score %v: %v", s, got)
	}
	if got["costUsd"] == nil || got["costUsd"].(float64) <= 0 {
		t.Fatalf("judge cost: %v", got["costUsd"])
	}
	mu.Lock()
	if posted != 0 {
		t.Fatalf("the evaluation posted %d times", posted)
	}
	mu.Unlock()
	results := got["results"].([]any)
	first := results[0].(map[string]any)
	if first["jobId"] == "" || len(first["checks"].([]any)) != 2 {
		t.Fatalf("result: %v", first)
	}
	// The run is listed with the Evaluation, and the Evaluation can be archived.
	var runs []map[string]any
	_ = json.Unmarshal(call(root, "GET", base+"/"+evID+"/runs", nil, 200), &runs)
	if len(runs) != 1 {
		t.Fatalf("runs: %v", runs)
	}
	// The editor's unsaved graph runs the same way, scored by the
	// evaluation's own script; the saved Flow stays as it was.
	call(root, "PUT", base+"/"+evID, map[string]any{"name": "Greetings", "checks": []any{map[string]any{"kind": "code", "value": "return {"}}}, 400)
	call(root, "PUT", base+"/"+evID, map[string]any{"name": "Greetings", "checks": []any{
		map[string]any{"kind": "code", "value": `return {score: output.reply === "Howdy " + input.name ? 1 : 0, reason: output.reply}`},
	}}, 200)
	for _, n := range nodes {
		if n := n.(map[string]any); n["id"] == "greet" {
			n["type"], n["parameters"] = "core.code", map[string]any{"code": `return {reply: "Howdy " + $json.name};`}
		}
	}
	draft := decodeMap(call(root, "POST", base+"/"+evID+"/runs", map[string]any{"graph": graph}, 202))
	if draft["unsaved"] != true || draft["version"] != 1.0 {
		t.Fatalf("draft run: %v", draft)
	}
	for i := 0; ; i++ {
		got = decodeMap(call(root, "GET", "/api/flows/"+flow+"/evaluation-runs/"+draft["id"].(string), nil, 200))
		if got["state"] != "running" {
			break
		}
		if i > 150 {
			t.Fatalf("still running: %v", got)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got["state"] != "done" || got["passed"] != 2.0 {
		t.Fatalf("draft run: %v", got)
	}
	if d := got["results"].([]any)[0].(map[string]any)["checks"].([]any)[0].(map[string]any)["detail"]; d != "Howdy Ada" {
		t.Fatalf("the script's reason: %v", d)
	}
	if f := decodeMap(call(root, "GET", "/api/flows/"+flow, nil, 200)); f["version"] != 1.0 {
		t.Fatalf("the Flow changed: %v", f["version"])
	}
	call(root, "POST", base+"/"+evID+"/archive", nil, 200)
	var list []map[string]any
	_ = json.Unmarshal(call(root, "GET", base, nil, 200), &list)
	if len(list) != 0 {
		t.Fatalf("archived evaluation listed: %v", list)
	}
}

func decodeMap(b []byte) map[string]any {
	out := map[string]any{}
	_ = json.Unmarshal(b, &out)
	return out
}
