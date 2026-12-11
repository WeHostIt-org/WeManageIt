package pluginkit

import (
	"strings"
	"testing"
)

func api11Manifest() Manifest {
	return Manifest{ID: "dev.example.panel", Name: "Panel", Version: "1.0.0", Publisher: "Example", Summary: "A game panel with actions guarded by Core for every call.",
		Category: "cloud", License: "MIT", API: 11,
		Connection: Connection{Fields: []Field{{ID: "url", Label: "Address", Type: "url", Required: true}, {ID: "allowPower", Label: "Allow Power Actions", Type: "boolean"}}},
		Egress:     []string{"{url}"},
		Rights:     []PluginRight{{ID: "power", Label: "Game server power", Description: "Start, stop and restart game servers."}},
		Handlers: map[string]Handler{
			"power": {File: "h.ts", Export: "power", Mode: "write", Label: "Power", Right: "power", EnabledBy: "allowPower", Change: true,
				Audit: []string{"server", "signal"}, Bulk: &Bulk{Arg: "servers", Max: 10}},
			"read": {File: "h.ts", Export: "read", Mode: "read"},
		},
	}
}

func TestAPI11Problems(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	good := api11Manifest()
	if p := good.Problems(files); len(p) != 0 {
		t.Fatalf("the example must be valid: %v", p)
	}
	for want, change := range map[string]func(m *Manifest){
		"rights need api 11":        func(m *Manifest) { m.API = 10; m.Handlers = map[string]Handler{"read": m.Handlers["read"]} },
		"need api 11":               func(m *Manifest) { m.API = 10; m.Rights = nil },
		"is not declared in rights": func(m *Manifest) { h := m.Handlers["power"]; h.Right = "nope"; m.Handlers["power"] = h },
		"enabledBy names a boolean": func(m *Manifest) { h := m.Handlers["power"]; h.EnabledBy = "url"; m.Handlers["power"] = h },
		"are for write and job":     func(m *Manifest) { h := m.Handlers["read"]; h.Change = true; m.Handlers["read"] = h },
		"bulk.max is 1 to 100": func(m *Manifest) {
			h := m.Handlers["power"]
			h.Bulk = &Bulk{Arg: "servers", Max: 500}
			m.Handlers["power"] = h
		},
		"audit names inputs":         func(m *Manifest) { h := m.Handlers["power"]; h.Audit = []string{"a b"}; m.Handlers["power"] = h },
		"declared twice":             func(m *Manifest) { m.Rights = append(m.Rights, m.Rights[0]) },
		"id is 1-32 lowercase":       func(m *Manifest) { m.Rights[0].ID = "Power!" },
		"without a person to hold":   func(m *Manifest) { m.Schedules = []Schedule{{Handler: "power", Every: "5m"}}; m.API = 11 },
		"a label of 1-60 characters": func(m *Manifest) { m.Rights[0].Label = "" },
		"up to 8 inputs": func(m *Manifest) {
			h := m.Handlers["power"]
			h.Audit = strings.Split("a,b,c,d,e,f,g,h,i", ",")
			m.Handlers["power"] = h
		},
		"description of up to 300": func(m *Manifest) { m.Rights[0].Description = strings.Repeat("x", 301) },
		"bulk.arg names an input":  func(m *Manifest) { h := m.Handlers["power"]; h.Bulk = &Bulk{Arg: "", Max: 5}; m.Handlers["power"] = h },
	} {
		m := api11Manifest()
		change(&m)
		p := m.Problems(files)
		if !strings.Contains(strings.Join(p, "\n"), want) {
			t.Errorf("%s: got %v", want, p)
		}
	}
}

// TestAPI11PersonlessPaths refuses a guarded handler that Core would also
// run from one of its own features, where no person's right, switch or
// Change Calendar answer is checked.
func TestAPI11PersonlessPaths(t *testing.T) {
	files := map[string]bool{"h.ts": true}
	for name, change := range map[string]func(m *Manifest){
		"provisioner": func(m *Manifest) {
			m.Contributes = &Contributes{Provisioners: []Provisioner{{ID: "bucket", Handler: "power"}}}
		},
		"import": func(m *Manifest) {
			m.Contributes = &Contributes{Imports: []ImportProvider{{ID: "legacy", Scan: "power"}}}
		},
		"notify": func(m *Manifest) {
			m.Contributes = &Contributes{Notify: &Notify{Providers: []NotifyProvider{{ID: "chat", Send: "power"}}}}
		},
		"node subscribe": func(m *Manifest) {
			m.Nodes = []Node{{ID: "hook", Trigger: &NodeTrigger{Webhook: &WebhookTrigger{Subscribe: "power", Unsubscribe: "read"}}}}
		},
		"flow step": func(m *Manifest) {
			m.Contributes = &Contributes{FlowSteps: []FlowStep{{ID: "power", Handler: "power"}}}
		},
	} {
		m := api11Manifest()
		change(&m)
		if p := strings.Join(m.Problems(files), "\n"); !strings.Contains(p, `handler "power" runs from`) {
			t.Errorf("%s: a guarded handler Core runs by itself was allowed: %s", name, p)
		}
	}
}

// TestAPI11GuardDropNeedsConsent: an update that takes a guard off an
// action asks for more than the installed version, so it needs an
// administrator's consent, as one that adds a host does.
func TestAPI11GuardDropNeedsConsent(t *testing.T) {
	old := api11Manifest()
	if g := strings.Join(old.Grants(), " "); strings.Contains(g, "unguarded:") {
		t.Fatalf("a fully guarded action or a read handler is listed: %s", g)
	}
	for guard, drop := range map[string]func(h *Handler){
		"right":  func(h *Handler) { h.Right = "" },
		"switch": func(h *Handler) { h.EnabledBy = "" },
		"change": func(h *Handler) { h.Change = false },
	} {
		next := api11Manifest()
		h := next.Handlers["power"]
		drop(&h)
		next.Handlers["power"] = h
		had := map[string]bool{}
		for _, g := range old.Grants() {
			had[g] = true
		}
		added := []string{}
		for _, g := range next.Grants() {
			if !had[g] {
				added = append(added, g)
			}
		}
		if len(added) != 1 || added[0] != "unguarded:power:"+guard {
			t.Errorf("dropping %s: the update adds %v", guard, added)
		}
	}
}

func TestAPI11Guards(t *testing.T) {
	h := api11Manifest().Handlers["power"]
	if err := h.CheckBulk(map[string]any{"servers": make([]any, 10)}); err != nil {
		t.Fatalf("ten is the cap: %v", err)
	}
	if err := h.CheckBulk(map[string]any{"servers": make([]any, 11)}); err == nil || !strings.Contains(err.Error(), "at most 10") {
		t.Fatalf("eleven: %v", err)
	}
	if err := h.CheckBulk(map[string]any{"servers": "a,b"}); err == nil {
		t.Fatal("a string is not a list")
	}
	got := h.AuditDetail(map[string]any{"server": "abc‮def\nx", "signal": "restart", "other": "not recorded"})
	if got != "server=abc_def_x signal=restart" {
		t.Fatalf("audit detail: %q", got)
	}
	list := make([]any, 12)
	for i := range list {
		list[i] = "s"
	}
	h.Audit = []string{"servers"}
	if got := h.AuditDetail(map[string]any{"servers": list}); !strings.Contains(got, "… 12 in all") {
		t.Fatalf("lists: %q", got)
	}
	h.Audit = []string{"server"}
	if got := h.AuditDetail(map[string]any{"server": strings.Repeat("x", 300)}); len(got) > 120 {
		t.Fatalf("cut: %d", len(got))
	}
	if RightName("dev.example.panel", "power") != "plugin:dev.example.panel:power" {
		t.Fatal("right name")
	}
}
