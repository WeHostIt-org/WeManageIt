package inventory

import (
	"context"
	"testing"
	"time"
)

func TestPluginIntake(t *testing.T) {
	c := PluginContribution{Plugin: "wemanageit.unifi", Interval: 15 * time.Minute,
		Types: []PluginAssetType{{ID: "switch", Label: "Switch", Category: "network", Class: "network.switch", Hardware: true,
			Facts:         []PluginFact{{Key: "model"}, {Key: "firmware", Tracked: true}, {Key: "state"}},
			Identifiers:   []string{"mac", "serial"},
			HardwareFacts: map[string]string{"manufacturer": "Ubiquiti", "model": "model"},
			Health:        &PluginHealth{Key: "state", Map: map[string]string{"connected": "ok", "disconnected": "down"}}}},
		Relations: []PluginRelationType{{ID: "uplinks-to", Type: DependsOn, Label: "uplinks to"}, {ID: "contains", Type: PartOf, Reverse: true}, {ID: "runs-as", Type: SameAs}}}
	if err := ValidateContribution(c); err != nil {
		t.Fatal(err)
	}
	bad := c
	bad.Types = []PluginAssetType{{ID: "x", Facts: []PluginFact{{Key: "adminPassword"}}}}
	if ValidateContribution(bad) == nil {
		t.Fatal("a secret-looking fact was accepted")
	}
	bad = c
	bad.Relations = []PluginRelationType{{ID: "zaps", Type: "zaps"}}
	if ValidateContribution(bad) == nil {
		t.Fatal("an unknown edge type was accepted")
	}
	pages := []PluginReport{
		{Assets: []PluginAsset{
			{Type: "switch", ID: "sw1", Name: "core", Facts: map[string]any{"model": "USW-24", "firmware": "7.1", "state": "connected", "secret": "x", "extra": 1},
				Identifiers: map[string]any{"mac": []any{"74:AC:B9:00:00:01"}, "serial": "F09F", "ip": "10.0.0.2"}},
			{Type: "unknown", ID: "u1"},
		}, Relations: []PluginRelation{
			{From: PluginRef{Type: "switch", ID: "sw2"}, To: PluginRef{Type: "switch", ID: "sw1"}, Relation: "uplinks-to", Detail: map[string]any{"port": 7.0, "token": "t"}},
			{From: PluginRef{Identifier: "mac:bc:24:11:aa:bb:cc"}, To: PluginRef{Type: "switch", ID: "sw1"}, Relation: "uplinks-to"},
			{From: PluginRef{Type: "switch", ID: "sw1"}, To: PluginRef{Type: "switch", ID: "site"}, Relation: "contains"},
			{From: PluginRef{Type: "switch", ID: "sw1"}, To: PluginRef{Identifier: "hostname:core-sw"}, Relation: "runs-as"},
			{From: PluginRef{Type: "switch", ID: "sw1"}, To: PluginRef{Type: "switch", ID: "sw2"}, Relation: "undeclared"},
		}, Complete: true, Cursor: "2"},
		{Assets: []PluginAsset{{Type: "switch", ID: "sw2", Name: "access"}}, Removed: []PluginRef{{Type: "switch", ID: "old"}}, Complete: true},
	}
	calls := 0
	b, err := (&Module{}).pluginBatch(context.Background(), c, "c1", func(ctx context.Context, cursor string) (PluginReport, error) {
		calls++
		if cursor == "2" {
			return pages[1], nil
		}
		return pages[0], nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("%v after %d calls", err, calls)
	}
	if len(b.Assets) != 2 {
		t.Fatalf("assets %+v", b.Assets)
	}
	sw := b.Assets[0]
	if sw.Key != "wemanageit.unifi:switch:c1/sw1" || sw.Kind != "wemanageit.unifi:switch" || sw.PermKind != "plugin" {
		t.Fatalf("asset %+v", sw)
	}
	if _, ok := sw.Facts["secret"]; ok || sw.Facts["state"] != "ok" || sw.Facts["vendor"] != "Ubiquiti" || sw.Facts["model"] != "USW-24" || sw.Facts["class"] != "network.switch" {
		t.Fatalf("facts %v", sw.Facts)
	}
	schemes := map[string]bool{}
	for _, i := range sw.Identifiers {
		schemes[i.Scheme] = true
	}
	if schemes["ip"] || !schemes["mac"] || !schemes["serial"] || !schemes["hostname"] {
		t.Fatalf("identifiers %+v", sw.Identifiers)
	}
	if len(b.Edges) != 3 {
		t.Fatalf("edges %+v", b.Edges)
	}
	if e := b.Edges[0]; e.Type != DependsOn || e.Label != "uplinks to" || e.Evidence["port"] != 7.0 || e.Evidence["token"] != nil {
		t.Fatalf("uplink %+v", e)
	}
	if e := b.Edges[1]; e.FromIdent != "mac:bc:24:11:aa:bb:cc" {
		t.Fatalf("identifier edge %+v", e)
	}
	if e := b.Edges[2]; e.Type != PartOf || e.From != "wemanageit.unifi:switch:c1/site" || e.To != "wemanageit.unifi:switch:c1/sw1" {
		t.Fatalf("reversed %+v", e)
	}
	if len(b.Removed) != 1 || b.Removed[0] != "wemanageit.unifi:switch:c1/old" {
		t.Fatalf("removed %v", b.Removed)
	}
}
