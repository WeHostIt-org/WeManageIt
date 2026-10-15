package pluginkit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// example is the API 4 example plugin, which uses every API 4 feature.
const example = "../../web/tests/fixtures/plugin-api4"

func TestAPI4Example(t *testing.T) {
	b, err := Load(os.DirFS(example))
	if err != nil {
		t.Fatal(err)
	}
	m := b.Manifest
	if m.API != 4 || m.Category != "billing" || len(m.Events) != 5 || len(m.Sources) != 2 || len(m.Contributes.FlowSteps) != 2 {
		t.Fatalf("example: %+v", m)
	}
	if s, ok := m.FlowStep("create-order"); !ok || len(s.Outputs) != 2 {
		t.Fatal("create-order")
	}
	if e, ok := m.Event("ticketAwaitingReply"); !ok || e.Alert.Level != "warning" {
		t.Fatal("ticketAwaitingReply")
	}
	if s, ok := m.Source("tickets"); !ok || s.Interval().Minutes() != 1 {
		t.Fatal("tickets source")
	}
}

func TestAPI4Problems(t *testing.T) {
	raw, err := os.ReadFile(example + "/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{"handlers/desk.ts": true}
	for name, change := range map[string]func(*Manifest){
		"api 3":      func(m *Manifest) { m.API = 3 },
		"chart kind": func(m *Manifest) { m.Page.Tabs[0].Sections[0].Chart = "pie" },
		"chart x":    func(m *Manifest) { m.Page.Tabs[0].Sections[0].X = "" },
		"three series": func(m *Manifest) {
			s := &m.Page.Tabs[0].Sections[0]
			s.Series = append(s.Series, Series{Key: "x", Label: "X"})
		},
		"duplicate series": func(m *Manifest) { s := &m.Page.Tabs[0].Sections[0]; s.Series[1].Key = s.Series[0].Key },
		"chart on a table": func(m *Manifest) { m.Page.Tabs[1].Sections[0].Chart = "line" },
		"detail on facts":  func(m *Manifest) { m.Page.Tabs[1].Sections[0].Detail.Sections[0].Detail = &Detail{} },
		"nested detail": func(m *Manifest) {
			d := m.Page.Tabs[1].Sections[0].Detail
			d.Sections[1].Detail = &Detail{Bind: map[string]string{"invoiceId": "id"}, Sections: []View{d.Sections[0]}}
		},
		"detail without bind": func(m *Manifest) { m.Page.Tabs[1].Sections[0].Detail.Bind = nil },
		"event id":            func(m *Manifest) { m.Events[0].ID = "ticket.opened" },
		"duplicate event":     func(m *Manifest) { m.Events[1].ID = m.Events[0].ID },
		"alert level":         func(m *Manifest) { m.Events[1].Alert.Level = "panic" },
		"event field type":    func(m *Manifest) { m.Events[0].Fields[0].Type = "date" },
		"poll and webhook":    func(m *Manifest) { m.Sources[0].Webhook = m.Sources[1].Webhook },
		"poll interval":       func(m *Manifest) { m.Sources[0].Every = "10s" },
		"poll write handler":  func(m *Manifest) { m.Sources[0].Poll = "reply" },
		"verify":              func(m *Manifest) { m.Sources[1].Webhook.Verify = "none" },
		"hmac header":         func(m *Manifest) { m.Sources[1].Webhook.Header = "" },
		"bad header":          func(m *Manifest) { m.Sources[1].Webhook.Header = "X Signature" },
		"sources need events": func(m *Manifest) { m.Events = nil },
		"step handler":        func(m *Manifest) { m.Contributes.FlowSteps[0].Handler = "missing" },
		"step job handler": func(m *Manifest) {
			m.Handlers["long"] = Handler{File: "handlers/desk.ts", Export: "long", Mode: "job"}
			m.Contributes.FlowSteps[0].Handler = "long"
		},
		"step output type":  func(m *Manifest) { m.Contributes.FlowSteps[0].Outputs[0].Type = "date" },
		"step options from": func(m *Manifest) { m.Contributes.FlowSteps[0].Inputs[1].OptionsFrom = "clients" },
		"step connection":   func(m *Manifest) { m.Contributes.FlowSteps[0].Inputs[0].ID = "connection" },
		"duplicate step":    func(m *Manifest) { m.Contributes.FlowSteps[1].ID = m.Contributes.FlowSteps[0].ID },
		"read action on api 3": func(m *Manifest) {
			m.API = 3
			m.Category = "other"
			m.Events, m.Sources, m.Contributes = nil, nil, nil
			m.Page.Tabs = m.Page.Tabs[2:]
			m.Page.Tabs[0].Sections[0].Detail = nil
			m.Page.Tabs[0].Sections[0].Actions = []Action{{Label: "PDF", Handler: "invoicePdf"}}
		},
	} {
		var m Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if p := m.Problems(files); len(p) != 0 {
			t.Fatalf("the example must be valid: %v", p)
		}
		change(&m)
		if p := m.Problems(files); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
}

// TestPins checks pinned egress: a fingerprint field of the connection,
// with api 4, never also via an agent.
func TestPins(t *testing.T) {
	pinned := func() Manifest {
		var m Manifest
		if err := json.Unmarshal([]byte(sample), &m); err != nil {
			t.Fatal(err)
		}
		m.API = 4
		m.Connection.Fields = append(m.Connection.Fields, Field{ID: "pin", Label: "Fingerprint", Type: "fingerprint"}, Field{ID: "server", Label: "Server", Type: "agent"})
		m.Egress = []string{"{url} pin {pin}", "api.example.com:8443"}
		return m
	}
	m := pinned()
	if p := m.Problems(nil); len(p) != 0 {
		t.Fatalf("valid: %v", p)
	}
	fp := strings.Repeat("Ab:", 31) + "Ab"
	routes := m.Routes(map[string]string{"url": "https://desk.internal:8443", "pin": fp})
	if len(routes) != 2 || routes[0] != (Route{Host: "desk.internal:8443", Pin: strings.Repeat("ab", 32)}) || routes[1].Pin != "" {
		t.Fatalf("routes: %+v", routes)
	}
	if r := m.Routes(map[string]string{"url": "https://desk.internal"}); r[0].Pin != "" {
		t.Fatalf("no fingerprint, no pin: %+v", r)
	}
	// One entry may offer both; the connection sets one of the two.
	m.Egress[0] = "{url} pin {pin} via {server}"
	if p := m.Problems(nil); len(p) != 0 {
		t.Fatalf("pin and via in one entry: %v", p)
	}
	if r := m.Routes(map[string]string{"url": "https://desk.internal", "server": "env-1"}); r[0] != (Route{Host: "desk.internal", Via: "env-1"}) {
		t.Fatalf("via: %+v", r[0])
	}
	for name, change := range map[string]func(*Manifest){
		"api 3":             func(m *Manifest) { m.API = 3 },
		"not a fingerprint": func(m *Manifest) { m.Egress[0] = "{url} pin {url}" },
		"via before pin":    func(m *Manifest) { m.Egress[0] = "{url} via {server} pin {pin}" },
		"declared twice":    func(m *Manifest) { m.Egress = append(m.Egress, "{url} via {server}") },
		"fingerprint field outside the connection": func(m *Manifest) {
			m.Page.Tabs[0].Sections[0].Actions[0].Fields = []Field{{ID: "f", Label: "F", Type: "fingerprint"}}
		},
	} {
		m := pinned()
		change(&m)
		if len(m.Problems(nil)) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
	for in, want := range map[string]string{fp: strings.Repeat("ab", 32), "ab cd": "", strings.Repeat("g", 64): ""} {
		if got := Fingerprint(in); got != want {
			t.Errorf("Fingerprint(%q) = %q", in, got)
		}
	}
}

// TestAPI4Gates checks that categories and API 4 features are refused for
// earlier API versions, so catalogs never give earlier Cores a manifest
// they cannot check.
func TestAPI4Gates(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(sample), &m); err != nil {
		t.Fatal(err)
	}
	m.Category = "support"
	if p := strings.Join(m.Problems(nil), "; "); !strings.Contains(p, "category support needs api 4") {
		t.Fatalf("support on api 1: %s", p)
	}
	m.API = 4
	if p := m.Problems(nil); len(p) != 0 {
		t.Fatalf("support on api 4: %v", p)
	}
	m.API = 2
	m.Category = "other"
	m.Page.Tabs[0].Sections = append(m.Page.Tabs[0].Sections, View{Type: "chart", Source: "items", Chart: "bar", X: "name", Series: []Series{{Key: "n", Label: "N"}}})
	if p := strings.Join(m.Problems(nil), "; "); !strings.Contains(p, "chart sections need api 4") {
		t.Fatalf("chart on api 2: %s", p)
	}
}
