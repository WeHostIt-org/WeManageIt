package auth

import (
	"context"
	"testing"
)

// TestPluginRights checks how a plugin's own rights (plugin API 11) are
// named, separated from administration, scoped and declared.
func TestPluginRights(t *testing.T) {
	r, ok := rightOf("plugin:dev.example.panel:power")
	if !ok || !r.Separated || r.matches("POST", "/api/plugins/{id}/call/{handler}") {
		t.Fatalf("plugin right: %+v %v", r, ok)
	}
	for _, bad := range []string{"plugin:dev.example.panel:", "plugin::power", "plugin:Dev:power", "plugin:dev.example.panel:power:x", "plugins:x:y"} {
		if _, ok := rightOf(bad); ok {
			t.Errorf("%q is not a right", bad)
		}
	}
	if ScopeOf("plugin:dev.example.panel:power") != TenantSafe || ScopeOf("plugin:x") != PlatformOnly {
		t.Fatal("scope")
	}
	m := &Module{PluginRights: func(context.Context) []Right {
		return []Right{{Name: "plugin:dev.example.panel:power", Label: "Panel: Power"}}
	}}
	all := m.allRights(context.Background())
	if last := all[len(all)-1]; last.Name != "plugin:dev.example.panel:power" || !last.Separated || len(all) != len(Rights)+1 {
		t.Fatalf("catalog: %+v", last)
	}
	if got := m.undeclaredPluginRight(context.Background(), []string{"audit.read", "plugin:dev.example.panel:power"}); got != "" {
		t.Fatalf("declared: %q", got)
	}
	if got := m.undeclaredPluginRight(context.Background(), []string{"plugin:dev.example.panel:delete"}); got != "plugin:dev.example.panel:delete" {
		t.Fatalf("undeclared: %q", got)
	}
}
