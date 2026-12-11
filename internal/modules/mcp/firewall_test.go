package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestFirewallTools are read-only, appear only with the Firewall, and
// call the API as the client.
func TestFirewallTools(t *testing.T) {
	for _, tool := range firewallTools {
		if tool.Annotations["readOnlyHint"] != true {
			t.Errorf("%s is not read-only", tool.Name)
		}
		if strings.Contains(tool.Name, "ban") && tool.Name != "firewall_blocks" {
			t.Errorf("%s looks like a write tool", tool.Name)
		}
	}
	var asked []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/api/actions") || strings.HasPrefix(r.URL.Path, "/api/flows") {
			w.Write([]byte("[]"))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	})
	admin := httptest.NewRequest("POST", "/api/mcp", nil)
	admin = admin.WithContext(platform.WithUser(admin.Context(), platform.User{ID: "u1", Username: "ada", Role: "admin"}))
	names := func(m *Module) []string {
		list, err := m.tools(admin)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range list {
			out = append(out, x.Name)
		}
		return out
	}
	off := &Module{API: api}
	if got := strings.Join(names(off), ","); strings.Contains(got, "firewall_") {
		t.Fatalf("firewall tools without the Firewall: %s", got)
	}
	if _, err := off.call(admin, "firewall_blocks", map[string]any{}); err != errUnknownTool {
		t.Fatalf("call without the Firewall: %v", err)
	}
	on := &Module{API: api, Firewall: true}
	if got := strings.Join(names(on), ","); !strings.Contains(got, "firewall_investigate_ip") {
		t.Fatalf("tools %s", got)
	}
	asked = nil
	out, err := on.call(admin, "firewall_investigate_ip", map[string]any{"address": "203.0.113.7"})
	b, _ := json.Marshal(out)
	if err != nil || len(asked) != 1 || asked[0] != "GET /api/firewall/investigate/address?address=203.0.113.7" || !strings.Contains(string(b), "ok") {
		t.Fatalf("call %v %v %s", err, asked, b)
	}
	asked = nil
	on.call(admin, "firewall_top_attackers", map[string]any{"hours": float64(168)})
	if len(asked) != 1 || asked[0] != "GET /api/firewall/attackers?hours=168" {
		t.Fatalf("attackers %v", asked)
	}
	// Members (non-administrators outside a Flow run) do not get them.
	viewer := httptest.NewRequest("POST", "/api/mcp", nil)
	viewer = viewer.WithContext(platform.WithUser(viewer.Context(), platform.User{ID: "u2", Role: "viewer"}))
	if _, err := on.call(viewer, "firewall_blocks", map[string]any{}); err != errUnknownTool {
		t.Fatalf("member call: %v", err)
	}
}
