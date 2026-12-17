package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestGraphExpressions runs a graph Flow whose expressions use the
// Expressions v2 helpers (paired items through $(), DateTime in the Flow's
// time zone, $vars without secrets), then reads the autocomplete context
// and previews expressions against the run.
func TestGraphExpressions(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "expr_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{16}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "expr-admin", "password": "expr-admin-password", "setupToken": "setup"}, 200)
	call("PUT", "/api/stack-values/REGION", map[string]any{"value": "eu-west", "secret": false, "version": 0}, 200)
	call("PUT", "/api/stack-values/API_TOKEN", map[string]any{"value": "tok-very-secret", "secret": true, "version": 0}, 200)

	node := func(id, name, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": name, "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	edge := func(id, from, fromHandle, to string) map[string]any {
		return map[string]any{"id": id, "source": from, "sourceHandle": fromHandle, "target": to, "targetHandle": ""}
	}
	graph := map[string]any{
		"settings": map[string]any{"timezone": "Europe/Paris"},
		"nodes": []any{
			node("start", "Start", "trigger.manual", nil),
			node("people", "People", "core.splitOut", map[string]any{"list": "{{ $json.people }}"}),
			node("adult", "Adult", "core.if", map[string]any{"condition": `{{ DateTime.fromISO($json.born).diff($now, "years").years <= -18 }}`}),
			node("label", "Label", "core.aggregate", map[string]any{"field": "adults"}),
		},
		"edges": []any{edge("e1", "start", "", "people"), edge("e2", "people", "", "adult"), edge("e3", "adult", "true", "label")},
	}
	var bad struct{ Problems []string }
	graph["settings"] = map[string]any{"timezone": "Mars/Base"}
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "expr", "kind": "graph", "graph": graph}, 400), &bad)
	if !strings.Contains(strings.Join(bad.Problems, "|"), "Unknown time zone") {
		t.Fatalf("problems %v", bad.Problems)
	}
	graph["settings"] = map[string]any{"timezone": "Europe/Paris"}
	secretNode := node("leak", "Leak", "core.noop", map[string]any{"x": "{{ $secrets.API_TOKEN }}"})
	graph["nodes"] = append(graph["nodes"].([]any), secretNode)
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "expr", "kind": "graph", "graph": graph}, 400), &bad)
	if !strings.Contains(strings.Join(bad.Problems, "|"), "never readable") {
		t.Fatalf("problems %v", bad.Problems)
	}
	graph["nodes"] = graph["nodes"].([]any)[:4]
	var flow struct {
		ID      string
		Version int
	}
	json.Unmarshal(call("POST", "/api/flows", map[string]any{"name": "expr", "kind": "graph", "graph": graph}, 200), &flow)

	// Before any run, the context has the fields' names only from pinned
	// data, and the preview sees an empty item.
	var ctxOut struct {
		Job   string
		JSON  []struct{ Path, Type, Example, Expression string }
		Nodes []struct {
			ID, Name string
			Ran      bool
			Items    int
			Fields   []struct{ Path, Expression string }
		}
		Vars      []string
		Execution []string
	}
	json.Unmarshal(call("GET", "/api/flows/"+flow.ID+"/expressions/context?node=label", nil, 200), &ctxOut)
	if ctxOut.Job != "" || len(ctxOut.Nodes) != 3 || ctxOut.Nodes[0].Name != "Adult" || ctxOut.Nodes[0].Ran {
		t.Fatalf("context before a run %+v", ctxOut)
	}
	if strings.Join(ctxOut.Vars, ",") != "REGION" {
		t.Fatalf("vars %v", ctxOut.Vars)
	}

	people := []any{
		map[string]any{"name": "Ann", "born": "1980-02-01", "address": map[string]any{"city": "Lyon", "post code": "69001"}},
		map[string]any{"name": "Bo", "born": time.Now().AddDate(-5, 0, 0).Format("2006-01-02")},
	}
	var job struct{ ID string }
	json.Unmarshal(call("POST", "/api/flows/"+flow.ID+"/run", map[string]any{"version": flow.Version, "input": map[string]any{"people": people}}, 202), &job)
	var run struct {
		State  string
		Result json.RawMessage
	}
	// A run has no record until it starts.
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/flow-runs/"+job.ID, nil)
		if res, err := admin.Do(req); err == nil {
			json.NewDecoder(res.Body).Decode(&run)
			res.Body.Close()
		}
		if run.State == "succeeded" || run.State == "failed" {
			break
		}
	}
	if run.State != "succeeded" {
		var j struct{ Output string }
		json.Unmarshal(call("GET", "/api/jobs/"+job.ID, nil, 200), &j)
		t.Fatalf("run %s: %s", run.State, j.Output)
	}
	var result map[string][]map[string]any
	json.Unmarshal(run.Result, &result)
	if len(result["adults"]) != 1 || result["adults"][0]["name"] != "Ann" {
		t.Fatalf("result %s", run.Result)
	}

	// The context has $json and the earlier nodes' fields from the run.
	json.Unmarshal(call("GET", "/api/flows/"+flow.ID+"/expressions/context?node=adult", nil, 200), &ctxOut)
	if ctxOut.Job != job.ID || len(ctxOut.Nodes) != 2 || !ctxOut.Nodes[0].Ran || ctxOut.Nodes[0].Items != 2 {
		t.Fatalf("context %+v", ctxOut)
	}
	exprs := map[string]string{}
	for _, f := range ctxOut.JSON {
		exprs[f.Path] = f.Expression + " " + f.Type + " " + f.Example
	}
	if exprs["name"] != "$json.name string Ann" || exprs["address.post code"] != `$json.address["post code"] string 69001` {
		t.Fatalf("$json fields %v", exprs)
	}
	if f := ctxOut.Nodes[0].Fields; len(f) == 0 || f[0].Expression != `$("People").item.json.address` {
		t.Fatalf("People fields %+v", f)
	}
	if strings.Join(ctxOut.Execution, ",") != "id,test,mode" {
		t.Fatalf("execution keys %v", ctxOut.Execution)
	}
	call("GET", "/api/flows/"+flow.ID+"/expressions/context?node=nope", nil, 400)

	// Previews use the run's items, with paired items, dates and $vars.
	type preview struct {
		Value any
		Error string
		Items int
	}
	eval := func(template, node string, index int) preview {
		var p preview
		json.Unmarshal(call("POST", "/api/flows/"+flow.ID+"/expressions/evaluate", map[string]any{"template": template, "node": node, "itemIndex": index}, 200), &p)
		return p
	}
	if p := eval(`{{ $json.name }} lives in {{ $("People").item.json.address.city }}`, "adult", 0); p.Value != "Ann lives in Lyon" || p.Items != 2 {
		t.Fatalf("preview %+v", p)
	}
	if p := eval(`{{ $json.name + " " + $itemIndex }}`, "adult", 1); p.Value != "Bo 1" {
		t.Fatalf("preview item 1 %+v", p)
	}
	if p := eval(`{{ $now.zoneName }} {{ $vars.REGION }} {{ $vars.API_TOKEN }}`, "adult", 0); p.Value != "Europe/Paris eu-west " {
		t.Fatalf("preview zone and vars %+v", p)
	}
	if p := eval(`{{ $secrets.API_TOKEN }}`, "adult", 0); !strings.Contains(p.Error, "never readable") {
		t.Fatalf("preview secrets %+v", p)
	}
	if p := eval(`{{ (function () { while (true) {} })() }}`, "adult", 0); !strings.Contains(p.Error, "took over a second") {
		t.Fatalf("preview loop %+v", p)
	}
	call("POST", "/api/flows/"+flow.ID+"/expressions/evaluate", map[string]any{"template": "{{ 1 }}", "node": "adult", "itemIndex": 5}, 400)

	var helpers []struct{ Name, Kind, Insert string }
	json.Unmarshal(call("GET", "/api/flows/expressions/helpers", nil, 200), &helpers)
	found := map[string]string{}
	for _, h := range helpers {
		found[h.Name] = h.Kind + " " + h.Insert
	}
	if found["$json"] != "variable $json" || found["DateTime.fromISO"] != "function DateTime.fromISO()" || found["DateTime.toFormat"] != "method toFormat()" {
		t.Fatalf("helpers %v", found)
	}
}
