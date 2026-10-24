package search

import (
	"slices"
	"testing"

	"wemanageit/internal/pluginkit"
)

// A workspace connection's documents are for that workspace's members:
// without an access kind, instead of administrators only; with one, as
// well as the access target.
func TestPluginDocWorkspace(t *testing.T) {
	m := &Module{}
	pt := pluginType{plugin: "netbird", name: "NetBird", def: pluginkit.SearchType{Type: "peers", Label: "Peers"}}
	d := m.pluginDoc("plugin:netbird:peers", pt, PluginDoc{ID: "p1", Name: "laptop", Workspace: "ws1"})
	if !slices.Equal(d.ACLAny, []string{"workspace/ws1"}) || !slices.Contains(d.ACLAll, "workspace/ws1") || d.MinRole != "viewer" || d.Facets["workspace"] != "ws1" {
		t.Fatalf("%+v", d)
	}
	if d := m.pluginDoc("plugin:netbird:peers", pt, PluginDoc{ID: "p2", Name: "router"}); !slices.Equal(d.ACLAny, []string{"role/admin"}) || len(d.ACLAll) != 0 {
		t.Fatalf("instance connection %+v", d)
	}
	pt.def.Access = &pluginkit.SearchAccess{Kind: "server", From: "server"}
	d = m.pluginDoc("plugin:netbird:peers", pt, PluginDoc{ID: "p3", Name: "db", Fields: map[string]string{"server": "env1"}, Workspace: "ws1"})
	if !slices.Equal(d.ACLAny, []string{"server/env1"}) || !slices.Contains(d.ACLAll, "workspace/ws1") {
		t.Fatalf("with access %+v", d)
	}
}
