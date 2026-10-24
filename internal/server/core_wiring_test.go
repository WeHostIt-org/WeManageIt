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
