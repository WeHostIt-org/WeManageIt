package server

import (
	"context"
	"strings"
	"time"

	"wemanageit/internal/modules/observability"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// coreFeatures connects the features that were built side by side
// (plugin API 6, the inventory, compliance, incidents, search and the
// Observe workspace). Each left hooks for the others; wire sets them once
// every module exists, before any of them starts.
type coreFeatures struct {
	plugins       *plugins.Module
	observability *observability.Module
}

func (f coreFeatures) wire() {
	f.pluginsObservability()
}

// pluginsObservability lets plugins write logs and metrics to the Observe
// workspace (API 6 items 7 and 16), and lets a Core data source use a
// plugin connection's credentials (item 18, Observability decision Q6).
func (f coreFeatures) pluginsObservability() {
	p, o := f.plugins, f.observability
	p.Links = o.LinkedTo
	p.Host.Telemetry = func(ctx context.Context, b plugins.TelemetryBatch) error {
		return o.WriteFor(ctx, b.Source, b.Workspace, pluginBatch(b))
	}
	o.PluginSecret = p.SharedSecret
	o.PluginCanUse = p.CanUseConnection
}

// pluginBatch converts what a plugin wrote into the writer's batch; the
// writer stamps the reserved labels (source and tenant) itself.
func pluginBatch(b plugins.TelemetryBatch) ingest.Batch {
	var out ingest.Batch
	labels := func(own map[string]string) model.Labels {
		all := make(map[string]string, len(own)+len(b.Labels))
		for k, v := range own {
			all[k] = v
		}
		for k, v := range b.Labels {
			all[k] = v
		}
		return model.FromMap(all)
	}
	for _, l := range b.Logs {
		at := l.T
		if at.IsZero() {
			at = time.Now()
		}
		out.Logs = append(out.Logs, model.LogLine{T: at.UnixNano(), Labels: labels(l.Labels), Severity: strings.ToLower(l.Level), Body: l.Body})
	}
	typed := map[string]bool{}
	for _, s := range b.Series {
		at := s.T
		if at.IsZero() {
			at = time.Now()
		}
		ls := labels(s.Labels).With(model.MetricName, s.Name)
		out.Series = append(out.Series, model.Series{Labels: ls, Samples: []model.Sample{{T: at.UnixMilli(), V: s.Value}}})
		if s.Type != "" && !typed[s.Name] {
			typed[s.Name] = true
			out.Metadata = append(out.Metadata, ingest.Metadata{Metric: s.Name, Type: s.Type})
		}
	}
	return out
}
