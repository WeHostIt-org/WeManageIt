package plugins

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/pluginkit"
)

// TestAPI5 runs the API 5 example plugin (web/tests/fixtures/plugin-api5):
// paged sources, multi-select and list inputs, a file input, a secret
// shown once and audited without its value, alert levels read from
// events, and Flow step inputs with lists.
func TestAPI5(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	if _, err := db.Exec(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','admin')`, admin.ID, admin.Username); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var raised []Alert
	m.Host = Host{
		Raise: func(_ context.Context, _ string, a Alert) error {
			mu.Lock()
			defer mu.Unlock()
			raised = append(raised, a)
			return nil
		},
		Resolve: func(context.Context, string, string) error { return nil },
	}
	b, err := pluginkit.Load(os.DirFS("../../../web/tests/fixtures/plugin-api5"))
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"instance": "mesh", "edition": "cloud"}, Revision: p.Revision}, map[string]string{"id": p.ID}); w.Code != 200 {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	call := func(handler string, args map[string]any) Result {
		t.Helper()
		w := serve(t, m.call, "POST", "/", CallInput{Args: args}, map[string]string{"id": p.ID, "handler": handler})
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", handler, w.Code, w.Body)
		}
		var res Result
		json.Unmarshal(w.Body.Bytes(), &res)
		return res
	}
	ok := func(handler string, args map[string]any, into any) {
		t.Helper()
		res := call(handler, args)
		if res.Error != "" {
			t.Fatalf("%s: %s %s", handler, res.Error, res.Logs)
		}
		if into != nil {
			if err := json.Unmarshal(res.Result, into); err != nil {
				t.Fatalf("%s: %s", handler, res.Result)
			}
		}
	}
	ok("seed", nil, nil)
	var caps map[string]bool
	ok("capabilities", nil, &caps)
	if !caps["cloud"] {
		t.Fatalf("capabilities: %v", caps)
	}

	// A paged, searched source: page and pageSize in, rows and total out;
	// a cursor-paged one returns next until the end.
	var page struct {
		Rows  []map[string]any `json:"rows"`
		Total int              `json:"total"`
		Next  string           `json:"next"`
	}
	ok("peers", map[string]any{"page": 3, "pageSize": 10}, &page)
	if len(page.Rows) != 5 || page.Total != 25 || page.Rows[0]["name"] != "web-21" || page.Rows[0]["dashboard"] != "https://mesh.example/peers/p21" {
		t.Fatalf("peers page 3: %+v", page)
	}
	ok("peers", map[string]any{"page": 1, "pageSize": 10, "query": "web-1"}, &page)
	if page.Total != 10 {
		t.Fatalf("peers matching web-1: %d", page.Total)
	}
	ok("traffic", map[string]any{"pageSize": 10, "cursor": "20"}, &page)
	if len(page.Rows) != 3 || page.Next != "" {
		t.Fatalf("last traffic page: %+v", page)
	}

	// Multi-select values arrive as lists; lists of objects as such.
	var done struct{ Message string }
	ok("editPeer", map[string]any{"peerId": "p2", "name": "web-02", "groups": []string{"all", "team-03"}, "ssh": false}, &done)
	if done.Message != "Changed web-02: all, team-03" {
		t.Fatalf("editPeer: %q", done.Message)
	}
	ok("createPolicy", map[string]any{"name": "Web", "rules": []map[string]any{
		{"sources": []string{"staff"}, "destinations": []string{"servers"}, "protocol": "tcp", "ports": "443"},
		{"sources": []string{"ops"}, "destinations": []string{"all"}, "protocol": "icmp"},
	}}, &done)
	if done.Message != "Created Web with 2 rules" {
		t.Fatalf("createPolicy: %q", done.Message)
	}
	metadata := `<EntityDescriptor entityID="https://idp.example"/>`
	ok("importIdp", map[string]any{"name": "Corp", "metadata": map[string]any{"name": "idp.xml", "type": "text/xml", "size": len(metadata), "base64": base64.StdEncoding.EncodeToString([]byte(metadata))}}, &done)
	if !strings.Contains(done.Message, fmt.Sprintf("from idp.xml (%d bytes)", len(metadata))) {
		t.Fatalf("importIdp: %q", done.Message)
	}

	// A secret is shown once: its value reaches the caller and Activity
	// records only that it was shown.
	var created struct {
		Secret struct{ Label, Value string }
	}
	ok("createKey", map[string]any{"name": "Servers", "groups": []string{"servers"}, "ephemeral": false}, &created)
	if created.Secret.Label != "Setup key for Servers" || len(created.Secret.Value) != 32 {
		t.Fatalf("secret: %+v", created.Secret)
	}
	var outcome, details string
	db.QueryRow(ctx, `SELECT outcome, details::text FROM audit WHERE action='plugin.call' AND resource=$1`, p.ID+"/createKey").Scan(&outcome, &details)
	if outcome != "success; secret shown: Setup key for Servers" || strings.Contains(outcome+details, created.Secret.Value) {
		t.Fatalf("secret audit: %q %s", outcome, details)
	}
	for raw, want := range map[string]string{
		`{"secret":{"label":"Key"}}`:                    "a value",
		`{"secret":{"label":"","value":"x"}}`:           "a label",
		`{"secret":"x"}`:                                "{label, value}",
		`{"secret":{"label":"K","value":"x","more":1}}`: "{label, value}",
	} {
		if _, err := checkSecret(json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if label, err := checkSecret(json.RawMessage(`{"message":"no secret"}`)); label != "" || err != nil {
		t.Errorf("no secret: %q %v", label, err)
	}

	// Alert levels come from each event's severity: mapped, none, or the
	// fallback.
	var running sync.Map
	m.backgroundTick(ctx, map[string]bool{}, &running)
	deadline := time.Now().Add(60 * time.Second)
	for {
		var n int
		db.QueryRow(ctx, `SELECT count(*) FROM plugin_event_sources WHERE source='notifications' AND ok IS NOT NULL`).Scan(&n)
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("polling did not finish")
		}
		time.Sleep(100 * time.Millisecond)
	}
	mu.Lock()
	levels := map[string]string{}
	for _, a := range raised {
		levels[a.Title] = a.Level
	}
	mu.Unlock()
	if want := map[string]string{"Relay down": "critical", "Version behind": "warning", "Unknown severity": "info"}; !reflect.DeepEqual(levels, want) {
		t.Fatalf("alert levels: %v", levels)
	}
	var quiet string
	db.QueryRow(ctx, `SELECT outcome FROM plugin_events WHERE key='n3'`).Scan(&quiet)
	if quiet != "no alert at this level" {
		t.Fatalf("notice outcome: %q", quiet)
	}

	// Flow step inputs: a multiple select takes a list or comma-separated
	// options, a list takes objects checked against its fields.
	out, err := m.RunFlowStep(ctx, admin, "plugin:"+p.ID+":add-to-groups", "", map[string]any{
		"peerId": "p4", "groups": "ops, servers", "routes": []any{map[string]any{"network": "10.0.0.0/24"}},
	}, "run-1/a")
	if err != nil {
		t.Fatal(err)
	}
	if got := out.(map[string]any); !reflect.DeepEqual(got["groups"], []any{"all", "staff", "ops", "servers"}) || got["routes"] != float64(1) {
		t.Fatalf("step: %v", got)
	}
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"peerId": "p4", "groups": []any{"admins"}}, "list of its options"},
		{map[string]any{"peerId": "p4", "groups": []any{}}, "Groups is required"},
		{map[string]any{"peerId": "p4", "groups": "ops", "routes": "10.0.0.0/8"}, "list of objects"},
		{map[string]any{"peerId": "p4", "groups": "ops", "routes": []any{map[string]any{"metric": 1}}}, "Routes item 1: Network is required"},
		{map[string]any{"peerId": "p4", "groups": "ops", "routes": []any{map[string]any{"network": "a", "via": "b"}}}, `no input "via"`},
		{map[string]any{"peerId": "p4", "groups": "ops", "routes": make([]any, 6)}, "takes 0 to 5 items"},
	} {
		if _, err := m.RunFlowStep(ctx, admin, "plugin:"+p.ID+":add-to-groups", "", c.args, "run-1/b"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
}

// TestStepWhen checks that a step input hidden by its when is left out.
func TestStepWhen(t *testing.T) {
	fields := []pluginkit.Field{
		{ID: "protocol", Label: "Protocol", Type: "select", Options: []pluginkit.Option{{Value: "tcp", Label: "TCP"}, {Value: "icmp", Label: "ICMP"}}},
		{ID: "ports", Label: "Ports", Type: "text", Required: true, When: map[string]pluginkit.Match{"protocol": {"tcp", "udp"}}},
	}
	if in, err := stepInputs(fields, map[string]any{"protocol": "icmp", "ports": "443"}); err != nil || !reflect.DeepEqual(in, map[string]any{"protocol": "icmp"}) {
		t.Fatalf("icmp: %v %v", in, err)
	}
	if _, err := stepInputs(fields, map[string]any{"protocol": "tcp"}); err == nil || !strings.Contains(err.Error(), "Ports is required") {
		t.Fatalf("tcp without ports: %v", err)
	}
}
