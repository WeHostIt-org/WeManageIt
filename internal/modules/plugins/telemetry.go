package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Plugin log streams and metrics (API 6, items 16 and 7). With host
// "logs" a handler writes lines with ctx.logs.write (also ctx.wmi.logs.
// write), and with host "metrics" samples with ctx.metrics.write. Core
// labels everything with plugin=<id> and connection=<id>, refuses the
// reserved wmi_* labels and limits each plugin's rate, then hands the
// batch to the Observability writer through Host.Telemetry, which the
// server wires to observability.Module.Write(ctx, "plugin:"+id, batch).

// LogLine is one line a plugin writes.
type LogLine struct {
	T      time.Time         `json:"t"`
	Level  string            `json:"level"`
	Body   string            `json:"body"`
	Labels map[string]string `json:"labels"`
}

// MetricSample is one sample a plugin writes.
type MetricSample struct {
	Name   string            `json:"name"`
	Type   string            `json:"type"`
	Value  float64           `json:"value"`
	T      time.Time         `json:"t"`
	Labels map[string]string `json:"labels"`
}

// TelemetryBatch is what Core hands the Observability writer: the source
// is "plugin:<id>", and Labels are on every line and sample.
type TelemetryBatch struct {
	Source    string
	Workspace string
	Labels    map[string]string
	Logs      []LogLine
	Series    []MetricSample
}

// Telemetry writes a plugin's batch (observability.Module.Write behind an
// adapter, so neither module imports the other).
type Telemetry func(ctx context.Context, b TelemetryBatch) error

// Limits of what a plugin writes.
const (
	maxLogLines      = 5000
	maxLogBody       = 16 << 10
	maxSamples       = 2000
	maxLabels        = 16
	logsPerMinute    = 20000
	samplesPerMinute = 20000
)

var (
	labelName    = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)
	metricName   = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]{0,199}$`)
	logLevels    = map[string]bool{"": true, "trace": true, "debug": true, "info": true, "warn": true, "warning": true, "error": true, "fatal": true}
	sampleTypes  = map[string]bool{"": true, "gauge": true, "counter": true}
	telemetryMu  sync.Mutex
	telemetryUse = map[string]*rateWindow{}
)

// allowTelemetry counts n items against a plugin's per-minute budget.
func allowTelemetry(key string, n, per int) bool {
	telemetryMu.Lock()
	defer telemetryMu.Unlock()
	w, ok := telemetryUse[key]
	now := time.Now()
	if !ok || now.Sub(w.start) >= time.Minute {
		w = &rateWindow{start: now}
		telemetryUse[key] = w
	}
	if w.count+n > per {
		return false
	}
	w.count += n
	return true
}

func checkLabels(labels map[string]string) error {
	if len(labels) > maxLabels {
		return fmt.Errorf("up to %d labels", maxLabels)
	}
	for k, v := range labels {
		switch {
		case !labelName.MatchString(k):
			return fmt.Errorf("label %q is not a label name", k)
		case strings.HasPrefix(strings.ToLower(k), "wmi_") || k == "plugin" || k == "connection":
			return fmt.Errorf("label %q is set by WeManageIt", k)
		case len(v) > 256:
			return fmt.Errorf("label %q is longer than 256 characters", k)
		}
	}
	return nil
}

// writeTelemetry serves logs.write and metrics.write.
func (m *Module) writeTelemetry(ctx context.Context, inv invocation, fn string, raw json.RawMessage) (any, error) {
	if m.Host.Telemetry == nil {
		return nil, errors.New("The Observability store is unavailable")
	}
	plugin := inv.Plugin.ID
	b := TelemetryBatch{Source: "plugin:" + plugin, Workspace: inv.Workspace, Labels: map[string]string{"plugin": plugin, "connection": inv.Connection}}
	if fn == "logs.write" {
		if err := json.Unmarshal(raw, &b.Logs); err != nil {
			return nil, errors.New("logs.write takes [{t, level, body, labels}]")
		}
		if len(b.Logs) > maxLogLines {
			return nil, fmt.Errorf("logs.write takes up to %d lines", maxLogLines)
		}
		for i := range b.Logs {
			l := &b.Logs[i]
			if !logLevels[strings.ToLower(l.Level)] {
				return nil, fmt.Errorf("line %d: level is trace, debug, info, warn, error or fatal", i+1)
			}
			if len(l.Body) > maxLogBody {
				l.Body = l.Body[:maxLogBody]
			}
			if err := checkLabels(l.Labels); err != nil {
				return nil, fmt.Errorf("line %d: %v", i+1, err)
			}
			if l.T.IsZero() {
				l.T = time.Now().UTC()
			}
		}
		if !allowTelemetry("logs:"+plugin, len(b.Logs), logsPerMinute) {
			return nil, errors.New("The plugin writes too many log lines; try again in a minute")
		}
	} else {
		if err := json.Unmarshal(raw, &b.Series); err != nil {
			return nil, errors.New("metrics.write takes [{name, type, value, t, labels}]")
		}
		if len(b.Series) > maxSamples {
			return nil, fmt.Errorf("metrics.write takes up to %d samples", maxSamples)
		}
		for i := range b.Series {
			s := &b.Series[i]
			if !metricName.MatchString(s.Name) || strings.HasPrefix(s.Name, "wmi_") || !sampleTypes[s.Type] {
				return nil, fmt.Errorf("sample %d: a metric name not starting with wmi_, and type gauge or counter", i+1)
			}
			if err := checkLabels(s.Labels); err != nil {
				return nil, fmt.Errorf("sample %d: %v", i+1, err)
			}
			if s.T.IsZero() {
				s.T = time.Now().UTC()
			}
		}
		if !allowTelemetry("metrics:"+plugin, len(b.Series), samplesPerMinute) {
			return nil, errors.New("The plugin writes too many samples; try again in a minute")
		}
	}
	return map[string]int{"written": len(b.Logs) + len(b.Series)}, m.Host.Telemetry(ctx, b)
}
