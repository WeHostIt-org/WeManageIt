package server

import (
	"testing"
	"time"

	"wemanageit/internal/modules/plugins"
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
