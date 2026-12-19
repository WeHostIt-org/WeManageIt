package pluginkit

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func api12Manifest() Manifest {
	m := api11Manifest()
	m.API = 12
	m.Connection.Fields = append(m.Connection.Fields, Field{ID: "allowConsole", Label: "Allow Consoles", Type: "boolean"})
	m.Rights = append(m.Rights, PluginRight{ID: "console", Label: "Watch consoles"})
	m.Handlers["open"] = Handler{File: "h.ts", Export: "open", Mode: "read"}
	m.Consoles = []Console{{ID: "server", Label: "Console", Open: "open", Right: "console", EnabledBy: "allowConsole", Audit: []string{"server"},
		Input: &ConsoleInput{Right: "power", EnabledBy: "allowPower", Max: 100, PerMinute: 10, Change: true}}}
	return m
}

func TestAPI12Problems(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := api12Manifest()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	if g := strings.Join(good.Grants(), " "); !strings.Contains(g, "console:server") {
		t.Fatalf("a console needs consent: %s", g)
	}
	for want, change := range map[string]func(m *Manifest){
		"consoles need api 12":            func(m *Manifest) { m.API = 11 },
		"open names a read handler":       func(m *Manifest) { m.Consoles[0].Open = "power" },
		"takes no guards of its own":      func(m *Manifest) { h := m.Handlers["open"]; h.StepUp = true; m.Handlers["open"] = h },
		"watching a console needs one":    func(m *Manifest) { m.Consoles[0].Right = "" },
		"enabledBy names a boolean field": func(m *Manifest) { m.Consoles[0].EnabledBy = "url" },
		"input.right names":               func(m *Manifest) { m.Consoles[0].Input.Right = "nope" },
		"input.enabledBy names":           func(m *Manifest) { m.Consoles[0].Input.EnabledBy = "" },
		"input.max is 1 to 1000":          func(m *Manifest) { m.Consoles[0].Input.Max = 5000 },
		"input.perMinute is 1 to 60":      func(m *Manifest) { m.Consoles[0].Input.PerMinute = 600 },
		"ids are unique":                  func(m *Manifest) { m.Consoles = append(m.Consoles, m.Consoles[0]) },
		"ports are unique, 1 to 65535":    func(m *Manifest) { m.Consoles[0].Ports = []int{8080, 8080} },
		"ports names up to 8":             func(m *Manifest) { m.Consoles[0].Ports = []int{1, 2, 3, 4, 5, 6, 7, 8, 9} },
		"Core alone runs it":              func(m *Manifest) { m.Schedules = []Schedule{{Handler: "open", Every: "5m"}} },
		"names a declared console": func(m *Manifest) {
			m.Page = &Page{Title: "P", Tabs: []Tab{{ID: "t", Label: "T", Sections: []View{{Type: "console", Console: "nope"}}}}}
		},
	} {
		m := api12Manifest()
		change(&m)
		p := m.Problems(files)
		if !strings.Contains(strings.Join(p, "\n"), want) {
			t.Errorf("%s: got %v", want, p)
		}
	}
}

// TestConsoleReaches: a hostile open handler cannot turn a console into a
// tunnel to any port: only the connection's own address and port, or a
// declared port, and each declared port is a grant of its own.
func TestConsoleReaches(t *testing.T) {
	c := Console{ID: "server", Ports: []int{8080}}
	own := []string{"https://panel.example.test", "http://10.0.0.5:8000"}
	for raw, ok := range map[string]bool{
		"wss://panel.example.test/ws":          true,  // the connection's host, 443
		"wss://PANEL.example.test:443/ws":      true,  // the same, spelled otherwise
		"ws://10.0.0.5:8000/ws":                true,  // the second address, its port
		"wss://node.example.test:8080/ws":      true,  // a declared port
		"wss://panel.example.test:22/ws":       false, // the connection's host, another port
		"ws://10.0.0.5:5432/ws":                false, // a database next to it
		"wss://node.example.test/ws":           false, // 443 is not declared
		"wss://169.254.169.254:8081/latest":    false,
		"ws://[::ffff:10.0.0.5]:6379/ws":       false,
		"wss://node.example.test:99999/ws":     false,
		"wss://node.example.test:08080/ws":     true, // the dialer reads 08080 as 8080
		"wss://node.example.test:8080x/ws":     false,
		"wss://user@node.example.test:8080/ws": true, // Core refuses user info before this check
	} {
		u, err := url.Parse(raw)
		if err != nil {
			if ok {
				t.Errorf("%s: %v", raw, err)
			}
			continue
		}
		if err := c.Reaches(u, own, nil); (err == nil) != ok {
			t.Errorf("%s: want allowed %v, got %v", raw, ok, err)
		}
	}
	m := api12Manifest()
	m.Consoles[0].Ports = []int{8080, 443}
	g := strings.Join(m.Grants(), " ")
	if !strings.Contains(g, "console:server:port:8080") || !strings.Contains(g, "console:server:port:443") {
		t.Fatalf("each port needs consent: %s", g)
	}
}

func TestConsoleSpec(t *testing.T) {
	good := ConsoleSpec{Socket: "wss://node.example.test:8080/ws", Auth: json.RawMessage(`{"event":"auth"}`),
		Input: json.RawMessage(`{"event":"send command","args":["{line}"]}`), Output: []ConsoleMatch{{When: map[string]string{"event": "console output"}, Text: "args.0"}}}
	if err := good.CheckSpec(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(s *ConsoleSpec){
		func(s *ConsoleSpec) { s.Socket = "https://node.example.test" },
		func(s *ConsoleSpec) { s.Origin = "https://x\r\nCookie: a" },
		func(s *ConsoleSpec) { s.Protocols = []string{"a b"} },
		func(s *ConsoleSpec) { s.Auth = json.RawMessage(`{`) },
		func(s *ConsoleSpec) { s.Output = nil },
		func(s *ConsoleSpec) {
			s.Output = []ConsoleMatch{{When: map[string]string{"e": "x"}, Text: "a", Status: "b"}}
		},
		func(s *ConsoleSpec) { s.Output = []ConsoleMatch{{When: map[string]string{"e": "x"}, Text: "a..b"}} },
	} {
		s := good
		bad(&s)
		if s.CheckSpec() == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	// A line stays a string inside the message, whatever it holds.
	got, err := WithLine(good.Input, `x"],"event":"auth`)
	if err != nil || string(got) != `{"args":["x\"],\"event\":\"auth"],"event":"send command"}` {
		t.Fatalf("%s %v", got, err)
	}
	msg := map[string]any{"event": "console output", "args": []any{"hi"}}
	if v, ok := At(msg, "args.0"); !ok || v != "hi" || !Matches(msg, map[string]string{"event": "console output"}) || Matches(msg, map[string]string{"event": "status"}) {
		t.Fatal("matching")
	}
	if _, ok := At(msg, "args.5"); ok {
		t.Fatal("out of range")
	}
}
