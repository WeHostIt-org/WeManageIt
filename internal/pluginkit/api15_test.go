package pluginkit

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func api15Manifest() Manifest {
	m := api12Manifest()
	m.API = 15
	m.Connection.Fields = append(m.Connection.Fields,
		Field{ID: "consolePorts", Label: "Console Ports", Type: "text"},
		Field{ID: "mapping", Label: "Field Mapping", Type: "textarea", Guards: []string{"power"}})
	m.Consoles[0].Ports = []int{8080, 8443}
	m.Consoles[0].PortsField = "consolePorts"
	return m
}

func TestAPI15Problems(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := api15Manifest()
	for i := range 30 {
		good.Rights = append(good.Rights, PluginRight{ID: fmt.Sprintf("r%d", i), Label: fmt.Sprintf("Right %d", i)})
	}
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid with 32 rights: %v", p)
	}
	for want, change := range map[string]func(m *Manifest){
		"rights: up to 32": func(m *Manifest) { m.Rights = append(m.Rights, PluginRight{ID: "more", Label: "More"}) },
		"rights: up to 16": func(m *Manifest) {
			m.API = 12
			m.Consoles[0].PortsField = ""
			m.Connection.Fields[len(m.Connection.Fields)-1].Guards = nil
		},
		"portsField needs api 15":       func(m *Manifest) { m.API = 12 },
		"portsField names a text field": func(m *Manifest) { m.Consoles[0].PortsField = "allowConsole" },
		"so declare them":               func(m *Manifest) { m.Consoles[0].Ports = nil },
		"guards needs api 15":           func(m *Manifest) { m.API = 12 },
		"guards names write handlers":   func(m *Manifest) { m.Connection.Fields[len(m.Connection.Fields)-1].Guards = []string{"read"} },
		"a secret is never shown":       func(m *Manifest) { m.Connection.Fields[len(m.Connection.Fields)-1].Type = "secret" },
		"guards names up to 8 handlers": func(m *Manifest) { m.Connection.Fields[len(m.Connection.Fields)-1].Guards = make([]string, 9) },
	} {
		m := good
		m.Rights = append([]PluginRight(nil), good.Rights...)
		m.Consoles = append([]Console(nil), good.Consoles...)
		m.Connection.Fields = append([]Field(nil), good.Connection.Fields...)
		change(&m)
		if p := strings.Join(m.Problems(files), "\n"); !strings.Contains(p, want) {
			t.Errorf("%s: got %v", want, p)
		}
	}
}

// TestConsolePortsPerConnection: a connection narrows its console to the
// ports it lists, never beyond the ports the plugin declares.
func TestConsolePortsPerConnection(t *testing.T) {
	m := api15Manifest()
	c := m.Consoles[0]
	own := []string{"https://panel.example.test"}
	reach := func(raw, listed string) error {
		u, _ := url.Parse(raw)
		return c.Reaches(u, own, map[string]string{"consolePorts": listed})
	}
	if err := reach("wss://node.example.test:8080/ws", "8080"); err != nil {
		t.Fatalf("a listed port: %v", err)
	}
	if err := reach("wss://node.example.test:8443/ws", "8080"); err == nil {
		t.Fatal("a declared port the connection does not list was allowed")
	}
	if err := reach("wss://node.example.test:8443/ws", ""); err == nil {
		t.Fatal("a connection listing no ports allowed a declared one")
	}
	if err := reach("wss://panel.example.test/ws", ""); err != nil {
		t.Fatalf("the connection's own address needs no listed port: %v", err)
	}
	if err := reach("wss://node.example.test:8080/ws", "80x"); err == nil {
		t.Fatal("an unreadable list was taken")
	}
	if err := m.CheckConsolePorts(map[string]string{"consolePorts": "8080, 9000"}); err == nil {
		t.Fatal("a connection listed a port the plugin never declared")
	}
	if err := m.CheckConsolePorts(map[string]string{"consolePorts": "8080, 8443"}); err != nil {
		t.Fatal(err)
	}
}

// TestChangedFieldGuard: changing a guarded field asks for the strongest
// guards of what it steers; other changes ask for nothing.
func TestChangedFieldGuard(t *testing.T) {
	m := api15Manifest()
	old := map[string]string{"url": "https://a", "mapping": "{}"}
	if g := m.ChangedFieldGuard(old, map[string]string{"url": "https://b", "mapping": " {} "}); g != nil {
		t.Fatalf("an unguarded change was guarded: %+v", g)
	}
	g := m.ChangedFieldGuard(old, map[string]string{"url": "https://a", "mapping": `{"suspend":"terminate"}`})
	if g == nil || g.Approval || len(g.Fields) != 1 || g.Fields[0] != "Field Mapping" {
		t.Fatalf("guard %+v", g)
	}
	h := m.Handlers["power"]
	h.Approval = &Approval{Approvers: "admins"}
	m.Handlers["power"] = h
	if g := m.ChangedFieldGuard(old, map[string]string{"mapping": "x"}); g == nil || !g.Approval {
		t.Fatalf("a field steering an approved action did not ask for an approval: %+v", g)
	}
	m.API = 12
	if g := m.ChangedFieldGuard(old, map[string]string{"mapping": "x"}); g != nil {
		t.Fatal("an older plugin's field was guarded")
	}
}

// TestCallerEmailProblems: callerEmail is API 15's, on guarded write
// handlers only, and asks for consent per handler.
func TestCallerEmailProblems(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	m := api15Manifest()
	h := m.Handlers["power"]
	h.CallerEmail = true
	m.Handlers["power"] = h
	if p := m.Problems(files); len(p) != 0 {
		t.Fatalf("a guarded write handler may ask: %v", p)
	}
	if g := strings.Join(m.Grants(), " "); !strings.Contains(g, "caller-email:power") {
		t.Fatalf("grants: %s", g)
	}
	r := m.Handlers["read"]
	r.CallerEmail = true
	m.Handlers["read"] = r
	if p := strings.Join(m.Problems(files), "\n"); !strings.Contains(p, `handler "read": callerEmail is for guarded write handlers`) {
		t.Fatalf("a read handler asked: %s", p)
	}
}

// TestApprovalHide: approval.hide is API 15's, names input keys, and the
// approval's description shows those values as dots.
func TestApprovalHide(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	m := api15Manifest()
	h := m.Handlers["power"]
	h.Approval = &Approval{Approvers: "admins", Hide: []string{"confirmEmail"}}
	m.Handlers["power"] = h
	if p := m.Problems(files); len(p) != 0 {
		t.Fatalf("a valid hide: %v", p)
	}
	h.Approval.Hide = []string{"a.b"}
	if p := strings.Join(m.Problems(files), "\n"); !strings.Contains(p, `approval.hide: "a.b" is not an input key`) {
		t.Fatalf("a bad key: %s", p)
	}
	h.Approval.Hide = []string{"confirmEmail"}
	m.API = 14
	if p := strings.Join(m.Problems(files), "\n"); !strings.Contains(p, "approval.hide needs api 15") {
		t.Fatalf("api 14: %s", p)
	}
}
