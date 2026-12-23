package mcp

import "testing"

// TestPluginToolsReadOnly: a read-tier client may run a plugin's tools,
// which are read handlers, and no other plugin route.
func TestPluginToolsReadOnly(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/plugins/dev.example.proxy/tools/explain":   true,
		"/api/plugins/dev.example.proxy/tools/explain/x": false,
		"/api/plugins/dev.example.proxy/call/apply":      false,
		"/api/plugins/install":                           false,
	} {
		if readOnlyPost(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
	found := 0
	for _, s := range (&Module{}).catalog() {
		if s.Domain == "plugins" {
			found++
			if s.Tier != "read" || s.read == nil || s.exec != nil {
				t.Errorf("%s is not a read tool", s.Name)
			}
		}
	}
	if found != 2 || !ValidDomain("plugins") {
		t.Fatalf("%d plugin tools", found)
	}
}
