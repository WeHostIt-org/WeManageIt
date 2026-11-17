package pluginkit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

var notifyFiles = map[string]bool{"handlers/main.ts": true, "docs/setup.md": true}

// parse8 reads the example notify plugin, changed by change.
func parse8(t *testing.T, change func(m map[string]any)) *Manifest {
	t.Helper()
	b, err := os.ReadFile("testdata/notify/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(raw)
	}
	b, _ = json.Marshal(raw)
	m, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAPI8Valid(t *testing.T) {
	m := parse8(t, nil)
	if p := m.Problems(notifyFiles); len(p) != 0 {
		t.Fatalf("valid API 8 manifest: %v", p)
	}
	s, ok := m.NotifySourceByID("panel")
	if !ok || s.Poll.Interval() != 60 || len(s.Settings) != 2 {
		t.Fatalf("source: %+v", s)
	}
	if p, ok := m.NotifyProviderByID("relay"); !ok || p.Send != "send" {
		t.Fatalf("provider: %+v", p)
	}
	if NotifyKind(m.ID, "relay") != "plugin:dev.example.panel:relay" {
		t.Fatal("kind name")
	}
	if p, id, ok := ParseNotifyKind("plugin:dev.example.panel:relay"); !ok || p != m.ID || id != "relay" {
		t.Fatal("parse kind")
	}
	if _, _, ok := ParseNotifyKind("slack"); ok {
		t.Fatal("a built-in kind is not a plugin's")
	}
	if (NotifyPoll{IntervalSec: 5}).Interval() != 30 {
		t.Fatal("polls run at most every 30 seconds")
	}
}

func TestAPI8Problems(t *testing.T) {
	notify := func(m map[string]any) map[string]any {
		return m["contributes"].(map[string]any)["notify"].(map[string]any)
	}
	first := func(m map[string]any, list string) map[string]any { return notify(m)[list].([]any)[0].(map[string]any) }
	for want, change := range map[string]func(map[string]any){
		"contributes.notify needs api 8":        func(m map[string]any) { m["api"] = 7 },
		"keys are unique, lowercase and dotted": func(m map[string]any) { first(m, "eventTypes")["key"] = "Offline" },
		"are WeManageIt's own":                  func(m map[string]any) { first(m, "eventTypes")["key"] = "alert.backup" },
		"severity is info, warning or critical": func(m map[string]any) { first(m, "eventTypes")["severity"] = "fatal" },
		"mode is poll or webhook":               func(m map[string]any) { first(m, "sources")["mode"] = "push" },
		`handler "nope" is not declared`:        func(m map[string]any) { first(m, "sources")["poll"].(map[string]any)["handler"] = "nope" },
		"must be a read handler":                func(m map[string]any) { first(m, "sources")["poll"].(map[string]any)["handler"] = "send" },
		"poll.intervalSec is 30 to 86400":       func(m map[string]any) { first(m, "sources")["poll"].(map[string]any)["intervalSec"] = 5 },
		"is not in notify.eventTypes":           func(m map[string]any) { first(m, "sources")["eventTypes"] = []any{"panel.other"} },
		"docs/missing.md is not in the plugin":  func(m map[string]any) { first(m, "sources")["setup"] = "docs/missing.md" },
		"must be a write handler":               func(m map[string]any) { first(m, "providers")["send"] = "poll" },
		"group is one of":                       func(m map[string]any) { first(m, "providers")["group"] = "pager" },
		`format "rtf" is not one of`:            func(m map[string]any) { first(m, "providers")["formats"] = []any{"rtf"} },
		"mark the setting holding the address":  func(m map[string]any) { delete(first(m, "providers")["fields"].([]any)[0].(map[string]any), "egress") },
		"only url and text settings may be egress": func(m map[string]any) {
			first(m, "providers")["fields"].([]any)[1].(map[string]any)["egress"] = true
		},
		"one template per event type and format": func(m map[string]any) {
			notify(m)["templates"] = append(notify(m)["templates"].([]any), first(m, "templates"))
		},
		"webhook.verification.method is one of": func(m map[string]any) {
			notify(m)["sources"].([]any)[1].(map[string]any)["webhook"].(map[string]any)["verification"] = map[string]any{"method": "magic"}
		},
		"needs a mapping or a handler": func(m map[string]any) {
			delete(notify(m)["sources"].([]any)[1].(map[string]any)["webhook"].(map[string]any), "mapping")
		},
	} {
		p := strings.Join(parse8(t, change).Problems(notifyFiles), "; ")
		if !strings.Contains(p, want) {
			t.Errorf("want %q, got: %s", want, p)
		}
	}
}

// A manifest's digest must survive Postgres jsonb, which stores object keys
// in its own order: plugin uploads are staged as jsonb and checked by
// digest when installed.
func TestAPI8DigestKeyOrder(t *testing.T) {
	raw, err := os.ReadFile("testdata/notify/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := json.Marshal(m)
	// Reverse the mapping's keys, as jsonb's shorter-key-first order does.
	reordered := strings.Replace(string(stored), `"mapping":{"title":"{{.body.title}}","type":"panel.server.{{.body.state}}"}`,
		`"mapping":{"type":"panel.server.{{.body.state}}","title":"{{.body.title}}"}`, 1)
	if reordered == string(stored) {
		t.Fatalf("the test did not reorder the mapping: %s", stored)
	}
	var back Manifest
	if err := json.Unmarshal([]byte(reordered), &back); err != nil {
		t.Fatal(err)
	}
	if back.Digest() != m.Digest() {
		t.Fatal("the digest depends on key order")
	}
}
