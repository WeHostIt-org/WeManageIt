package pluginkit

import (
	"encoding/json"
	"testing"
	"time"
)

const extended = `{
  "id": "dev.example.edge", "name": "Edge", "version": "1.0.0", "publisher": "Example", "summary": "Routes",
  "category": "other", "license": "MIT", "api": 3,
  "connection": {"multiple": true, "test": "ping", "fields": [
    {"id": "url", "label": "Address", "type": "url", "required": true},
    {"id": "key", "label": "Key", "type": "secret"},
    {"id": "keyValue", "label": "Shared value holding the key", "type": "sharedValue"},
    {"id": "ca", "label": "CA certificate", "type": "certificate"}]},
  "egress": ["{url}"],
  "host": ["alerts", "audit", "exposure", "identity.read", "identity.roles"],
  "schedules": [{"handler": "sync", "every": "15m"}],
  "startup": "recover",
  "install": "recover",
  "hooks": [{"id": "events", "handler": "ingest"}],
  "handlers": {
    "ping": {"file": "main.ts", "export": "ping", "mode": "read"},
    "overview": {"file": "main.ts", "export": "overview", "mode": "read"},
    "sync": {"file": "main.ts", "export": "sync", "mode": "job", "timeout": 600},
    "recover": {"file": "main.ts", "export": "recover", "mode": "write"},
    "ingest": {"file": "main.ts", "export": "ingest", "mode": "write"},
    "publish": {"file": "main.ts", "export": "publish", "mode": "job", "stepUp": true},
    "release": {"file": "main.ts", "export": "release", "mode": "write"},
    "targets": {"file": "main.ts", "export": "targets", "mode": "read"},
    "exposure": {"file": "main.ts", "export": "exposure", "mode": "read"}
  },
  "page": {"title": "Edge", "tabs": [{"id": "overview", "label": "Overview", "sections": [{"type": "view", "source": "overview"}]}]},
  "contributes": {
    "alerts": [{"type": "health", "label": "Edge health"}],
    "containerPanel": {"label": "Networking & access", "source": "overview"},
    "identityTab": {"label": "Edge roles", "source": "overview"},
    "procedureSteps": [{"id": "change", "label": "Run an approved change", "targets": "targets", "run": "publish"}],
    "syncKinds": [{"kind": "edge_blueprint", "label": "Edge blueprint", "plan": "targets", "apply": "publish", "release": "release"}],
    "exposure": {"source": "exposure"},
    "containment": {"label": "Restrict access", "fields": [{"id": "mode", "label": "Mode", "type": "select", "options": [{"value": "block", "label": "Block"}]},
      {"id": "resource", "label": "Resource", "type": "select", "optionsFrom": "targets"}],
      "validate": "targets", "apply": "release", "release": "release"}
  }
}`

func TestExtensions(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(extended), &m); err != nil {
		t.Fatal(err)
	}
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("valid API 3 manifest: %v", p)
	}
	if m.Schedules[0].Interval() != 15*time.Minute || !m.HostAllowed("audit") || m.HostAllowed("legacy") {
		t.Fatal("schedule interval or host functions")
	}
	if _, err := Parse([]byte(extended)); err != nil {
		t.Fatalf("parse: %v", err)
	}
	for name, change := range map[string]func(*Manifest){
		"api 2":           func(m *Manifest) { m.API = 2 },
		"unknown host":    func(m *Manifest) { m.Host = append(m.Host, "database") },
		"duplicate host":  func(m *Manifest) { m.Host = append(m.Host, "audit") },
		"short schedule":  func(m *Manifest) { m.Schedules[0].Every = "10s" },
		"write schedule":  func(m *Manifest) { m.Schedules[0].Handler = "release" },
		"unknown startup": func(m *Manifest) { m.Startup = "nope" },
		"hook id":         func(m *Manifest) { m.Hooks[0].ID = "Events!" },
		"read timeout": func(m *Manifest) {
			m.Handlers["ping"] = Handler{File: "main.ts", Export: "ping", Mode: "read", Timeout: 60}
		},
		"long timeout":        func(m *Manifest) { h := m.Handlers["sync"]; h.Timeout = 7200; m.Handlers["sync"] = h },
		"alerts without host": func(m *Manifest) { m.Host = []string{"exposure"} },
		"panel source":        func(m *Manifest) { m.Contributes.ContainerPanel.Source = "release" },
		"step run not a job":  func(m *Manifest) { m.Contributes.ProcedureSteps[0].Run = "release" },
		"reserved sync kind":  func(m *Manifest) { m.Contributes.SyncKinds[0].Kind = "stack" },
		"containment apply":   func(m *Manifest) { m.Contributes.Containment.Apply = "ping" },
		"options from write":  func(m *Manifest) { m.Contributes.Containment.Fields[1].OptionsFrom = "release" },
		"options on text":     func(m *Manifest) { m.Contributes.Containment.Fields[1].Type = "text" },
		"page field type": func(m *Manifest) {
			m.Page.Tabs[0].Sections = []View{{Type: "form", Handler: "release", Fields: []Field{{ID: "x", Label: "X", Type: "certificate"}}}}
		},
	} {
		var c Manifest
		_ = json.Unmarshal([]byte(extended), &c)
		change(&c)
		if p := c.Problems(map[string]bool{"main.ts": true}); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
	// API 1 and 2 manifests stay valid without any of it.
	var old Manifest
	_ = json.Unmarshal([]byte(sample), &old)
	for _, api := range []int{1, 2} {
		old.API = api
		if p := old.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
			t.Fatalf("api %d manifest: %v", api, p)
		}
	}
}

// TestWorkIssuePanel: an issue panel needs API 13 and a read handler.
func TestWorkIssuePanel(t *testing.T) {
	load := func(api int, source string) Manifest {
		var m Manifest
		_ = json.Unmarshal([]byte(extended), &m)
		m.API = api
		m.Contributes.ProcedureSteps, m.Contributes.SyncKinds = nil, nil
		m.Contributes.WorkIssuePanel = &Panel{Label: "Deployments", Source: source}
		return m
	}
	m := load(13, "overview")
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("a valid issue panel: %v", p)
	}
	for name, m := range map[string]Manifest{"api 12": load(12, "overview"), "write handler": load(13, "release"), "no handler": load(13, "nope")} {
		if p := m.Problems(map[string]bool{"main.ts": true}); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
}
