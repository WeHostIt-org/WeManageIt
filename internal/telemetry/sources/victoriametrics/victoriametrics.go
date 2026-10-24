// Package victoriametrics is the VictoriaMetrics data source: the
// Prometheus source with MetricsQL passthrough (queries that are not PromQL
// are sent as written, and dashboard filters travel as extra_filters[]) and
// an optional extra_label tenant filter.
package victoriametrics

import (
	"errors"
	"regexp"
	"strings"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/prometheus"
)

var extraLabel = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*=.+$`)

func init() {
	sources.Register(sources.Kind{
		ID:            "victoriametrics",
		Name:          "VictoriaMetrics",
		Description:   "Query VictoriaMetrics with PromQL or MetricsQL. Queries that are not plain PromQL are sent as written. An optional extra label limits every query to one tenant's series.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true, AdHoc: true},
		QueryLanguage: "promql",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append([]sources.SettingField{
			{Name: "extraLabel", Label: "Extra label", Type: "string", Help: "Sent as extra_label with every query, in the form name=value, for example tenant=team-a."},
		}, prometheus.SettingFields()...),
		URLRequired: true,
		New:         New,
	})
}

// New builds a VictoriaMetrics source.
func New(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
	el := strings.TrimSpace(cfg.Setting("extraLabel"))
	if el != "" && !extraLabel.MatchString(el) {
		return nil, errors.New("the extra label must look like name=value")
	}
	return prometheus.New(cfg, deps, prometheus.Options{ExtraLabel: el, ExtraFilters: true}), nil
}
