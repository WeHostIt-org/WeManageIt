package server

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/telemetry/model"
)

func TestPluginBatch(t *testing.T) {
	at := time.Unix(1700000000, 0)
	b := pluginBatch(plugins.TelemetryBatch{Source: "plugin:x", Labels: map[string]string{"plugin": "x", "connection": "c"},
		Logs:   []plugins.LogLine{{T: at, Level: "WARN", Body: "disk", Labels: map[string]string{"host": "a"}}},
		Series: []plugins.MetricSample{{Name: "up", Type: "gauge", Value: 1, T: at}, {Name: "up", Type: "gauge", Value: 0, T: at}}})
	if len(b.Logs) != 1 || b.Logs[0].Severity != "warn" || b.Logs[0].T != at.UnixNano() || b.Logs[0].Labels.Get("host") != "a" || b.Logs[0].Labels.Get("plugin") != "x" {
		t.Fatalf("logs %+v", b.Logs)
	}
	if len(b.Series) != 2 || b.Series[0].Labels.Get(model.MetricName) != "up" || b.Series[0].Samples[0].T != at.UnixMilli() || b.Series[0].Labels.Get("connection") != "c" {
		t.Fatalf("series %+v", b.Series)
	}
	if len(b.Metadata) != 1 || b.Metadata[0].Type != "gauge" {
		t.Fatalf("metadata %+v", b.Metadata)
	}
}

func TestPluginAssetsContribution(t *testing.T) {
	// The plugins module's JSON (pluginkit types, a time.Duration interval)
	// must read as the inventory's contribution and pass its checks.
	raw := []byte(`{"plugin":"unifi","types":[{"id":"device","label":"Device","category":"network","icon":"router","facts":[{"key":"model","label":"Model","track":true}],"identifiers":["mac","serial"]}],"relations":[{"id":"uplink","type":"depends-on","label":"Uplink"}],"interval":900000000000}`)
	a := pluginAssets{}
	c, err := a.contribution(raw)
	if err != nil || c.Interval != 15*time.Minute || len(c.Types) != 1 || !c.Types[0].Facts[0].Tracked {
		t.Fatalf("%+v %v", c, err)
	}
	if err := a.ValidateAssets(raw); err != nil {
		t.Fatal(err)
	}
}

func TestObserveLogsForSearch(t *testing.T) {
	o := observeLogs{}
	le, err := o.expr(context.Background(), search.LogQuery{Text: []string{"Disk.full"}, Exclude: []string{"debug"}, Labels: map[string]string{"container": "web", "level": "error"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(le.Matchers) != 1 || le.Matchers[0].Name != "container" || len(le.Pipeline) != 2 {
		t.Fatalf("%+v", le)
	}
	body := "é disk.FULL"
	l := searchLine(model.LogLine{T: 5, Body: body, Severity: "ERROR", Labels: model.Labels{{Name: model.Environment, Value: "env1"}, {Name: model.Tenant, Value: "w"}, {Name: "container", Value: "web"}},
		Matches: []model.Match{{Start: 3, End: len(body)}}})
	if l.Labels["server"] != "env1" || l.Labels["wmi_tenant"] != "" || l.Level != "error" || l.Matches[0] != [2]int{2, 11} {
		t.Fatalf("%+v", l)
	}
	if !levelMatches("WARNING", "warn") || !levelMatches("error", "warn") || levelMatches("info", "error") {
		t.Fatal("levels")
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, to := window(search.LogQuery{From: at.Add(-time.Hour), To: at.Add(time.Hour), Cursor: at.Format(time.RFC3339Nano) + "|1"}); !to.Before(at) {
		t.Fatalf("cursor %v", to)
	}
	if _, err := o.scope(&search.Scope{}); err == nil {
		t.Fatal("a scope without a request read logs")
	}
}
