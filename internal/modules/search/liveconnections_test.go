package search

import (
	"context"
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/pluginkit"
)

// TestLiveSearchPerConnection (plugin API 17): a live type searched per
// connection runs its handler on each of the plugin's instance
// connections (at most ten), names the connection in each group and puts
// it in every hit's link; other live types run once, as before.
func TestLiveSearchPerConnection(t *testing.T) {
	m := &Module{resting: map[string]time.Time{}}
	m.plugins.live = map[string]pluginType{
		pluginTypeName("dev.example.panel", "server"): {plugin: "dev.example.panel", name: "Panel",
			def: pluginkit.SearchType{Type: "server", Label: "Servers", Mode: "live", Handler: "find", Link: "servers?detail={id}", PerConnection: true}},
		pluginTypeName("dev.example.one", "item"): {plugin: "dev.example.one", name: "One",
			def: pluginkit.SearchType{Type: "item", Label: "Items", Mode: "live", Handler: "find"}},
	}
	var mu sync.Mutex
	var ran []string
	answer := func(id string) json.RawMessage {
		raw, _ := json.Marshal([]PluginDoc{{ID: id, Name: "Match " + id}})
		return raw
	}
	m.RunPlugin = func(_ context.Context, plugin, handler string, _ map[string]any) (json.RawMessage, error) {
		mu.Lock()
		ran = append(ran, plugin)
		mu.Unlock()
		return answer("i1"), nil
	}
	m.RunPluginOn = func(_ context.Context, plugin, conn, handler string, _ map[string]any) (json.RawMessage, error) {
		mu.Lock()
		ran = append(ran, plugin+"@"+conn)
		mu.Unlock()
		return answer("s-" + conn), nil
	}
	conns := []PluginConnection{}
	for _, id := range []string{"c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09", "c10", "c11", "c12"} {
		conns = append(conns, PluginConnection{ID: id, Name: "Panel " + id})
	}
	m.PluginConnections = func(context.Context, string) []PluginConnection { return conns[:2] }
	groups := m.liveHits(context.Background(), &Scope{All: true}, "mc")
	sort.Slice(groups, func(i, j int) bool { return groups[i].Label < groups[j].Label })
	if len(groups) != 3 || groups[1].Label != "Panel (Panel c01): Servers (live)" || groups[2].Label != "Panel (Panel c02): Servers (live)" ||
		groups[1].Hits[0].Nav.Connection != "c01" || groups[1].Hits[0].Nav.Tab != "servers?detail=s-c01" || groups[0].Hits[0].Nav.Connection != "" {
		t.Fatalf("groups %+v", groups)
	}
	ran = nil
	m.PluginConnections = func(context.Context, string) []PluginConnection { return conns }
	m.liveHits(context.Background(), &Scope{All: true}, "mc")
	if len(ran) != 1+maxLiveConnections {
		t.Fatalf("ran %d handlers, want %d: %v", len(ran), 1+maxLiveConnections, ran)
	}
	// A connection that timed out rests alone: the type still runs on the
	// others, and the next connection takes its place within the ten.
	m.resting[restKey(m.plugins.live[pluginTypeName("dev.example.panel", "server")], "c01")] = time.Now().Add(time.Minute)
	ran = nil
	m.liveHits(context.Background(), &Scope{All: true}, "mc")
	sort.Strings(ran)
	if len(ran) != 1+maxLiveConnections || slices.Contains(ran, "dev.example.panel@c01") || !slices.Contains(ran, "dev.example.panel@c11") {
		t.Fatalf("with c01 resting ran %v", ran)
	}
}
