package pluginkit

import (
	"slices"
	"strings"
	"testing"
)

func guardedNodeManifest() Manifest {
	m := api12Manifest()
	m.Handlers["powerNode"] = Handler{File: "h.ts", Export: "powerNode", Mode: "node"}
	m.Nodes = []Node{{ID: "server", Title: "Game Server", Credentials: []NodeCredential{{Name: "panel", Types: []string{"connection"}, Required: true}},
		Operations: []Operation{{ID: "power", Title: "Power", Action: "infra", Handler: "powerNode", Right: "power", EnabledBy: "allowPower", Change: true}}}}
	return m
}

// TestNodeGuardProblems: a guarded node operation is infra, runs a handler
// of its own, names a declared right and a boolean switch, and reaches the
// service only through the plugin's connection.
func TestNodeGuardProblems(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := guardedNodeManifest()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	if _, o, ok := good.GuardedOperation("powerNode"); !ok || o.ID != "power" {
		t.Fatal("GuardedOperation finds the operation by its handler")
	}
	op := func(m *Manifest) *Operation { return &m.Nodes[0].Operations[0] }
	for want, change := range map[string]func(m *Manifest){
		"need api 12":                     func(m *Manifest) { m.API = 11; m.Consoles = nil },
		"every run is approved":           func(m *Manifest) { op(m).Action = "write" },
		"is not declared in rights":       func(m *Manifest) { op(m).Right = "nope" },
		"enabledBy names a boolean field": func(m *Manifest) { op(m).EnabledBy = "url" },
		"named elsewhere too": func(m *Manifest) {
			m.Nodes[0].Operations = append(m.Nodes[0].Operations, Operation{ID: "again", Title: "Again", Action: "write", Handler: "powerNode"})
		},
		"not a Credential": func(m *Manifest) { m.Nodes[0].Credentials[0].Types = []string{"connection", "api_key"} },
		"takes the plugin's connection": func(m *Manifest) {
			m.Nodes[0].Credentials = nil
		},
		"operations that run a handler": func(m *Manifest) {
			op(m).Handler = ""
			op(m).Request = &Request{Method: "POST", URL: "https://panel.example.test/x"}
		},
		"approval approvers are": func(m *Manifest) { op(m).Approval = &Approval{Approvers: "anyone"} },
		"has no when":            func(m *Manifest) { op(m).Approval = &Approval{Approvers: "admins", When: "check"} },
	} {
		m := guardedNodeManifest()
		change(&m)
		p := m.Problems(files)
		if !strings.Contains(strings.Join(p, "\n"), want) {
			t.Errorf("%s: got %v", want, p)
		}
	}
}

// TestNodeGuardGrants: an update that takes a guard or its own approval
// off a Flow operation asks for more than the installed version, so it is
// installed only with an administrator's consent.
func TestNodeGuardGrants(t *testing.T) {
	prev := guardedNodeManifest()
	prev.Nodes[0].Operations[0].Approval = &Approval{Approvers: "admins"}
	if g := strings.Join(prev.Grants(), " "); strings.Contains(g, "unguarded:node:") {
		t.Fatalf("a fully guarded operation goes without nothing: %s", g)
	}
	for want, drop := range map[string]func(o *Operation){
		"right":    func(o *Operation) { o.Right = "" },
		"switch":   func(o *Operation) { o.EnabledBy = "" },
		"change":   func(o *Operation) { o.Change = false },
		"approval": func(o *Operation) { o.Approval = nil },
	} {
		next := guardedNodeManifest()
		next.Nodes[0].Operations[0].Approval = &Approval{Approvers: "admins"}
		drop(&next.Nodes[0].Operations[0])
		var added []string
		for _, g := range next.Grants() {
			if !slices.Contains(prev.Grants(), g) {
				added = append(added, g)
			}
		}
		if len(added) != 1 || added[0] != "unguarded:node:server/power:"+want {
			t.Errorf("dropping %s: %v", want, added)
		}
	}
}
