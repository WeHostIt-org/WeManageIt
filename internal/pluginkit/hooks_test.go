package pluginkit

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestHookOptIns: a hook asks for what its runs may use, and the grants
// list it for consent on update.
func TestHookOptIns(t *testing.T) {
	load := func() Manifest {
		var m Manifest
		if err := json.Unmarshal([]byte(extended), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := load()
	m.Hooks[0].Authorization, m.Hooks[0].Host, m.Hooks[0].ActAs = true, []string{"secrets", "identity"}, "installer"
	if p := m.Problems(map[string]bool{"main.ts": true}); len(p) != 0 {
		t.Fatalf("valid hook opt-ins: %v", p)
	}
	want := "egress:{url}|hook:events|hook:events:actAs:installer|hook:events:authorization|hook:events:host:identity|hook:events:host:secrets|host:alerts|host:audit|host:exposure|host:identity.read|host:identity.roles"
	if got := strings.Join(m.Grants(), "|"); got != want {
		t.Fatalf("grants:\n got %s\nwant %s", got, want)
	}
	for name, change := range map[string]func(*Manifest){
		"unknown group":           func(m *Manifest) { m.Hooks[0].Host = []string{"database"} },
		"twice":                   func(m *Manifest) { m.Hooks[0].Host = []string{"secrets", "secrets"} },
		"containers without host": func(m *Manifest) { m.Hooks[0].Host = []string{"containers"} },
		"backups without host":    func(m *Manifest) { m.Hooks[0].Host = []string{"backups"} },
		"identity without host": func(m *Manifest) {
			m.Host = []string{"alerts", "audit", "exposure"}
			m.Hooks[0].Host = []string{"identity"}
		},
		"acting as someone else": func(m *Manifest) { m.Hooks[0].ActAs = "admin" },
	} {
		c := load()
		change(&c)
		if p := c.Problems(map[string]bool{"main.ts": true}); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
	// A manifest without opt-ins keeps its digest: the new fields are left
	// out of its JSON.
	plain := load()
	if b, _ := json.Marshal(plain.Hooks[0]); string(b) != `{"id":"events","handler":"ingest"}` {
		t.Fatalf("hook JSON: %s", b)
	}
}
