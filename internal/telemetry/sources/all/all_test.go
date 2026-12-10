package all

import (
	"testing"

	"wemanageit/internal/telemetry/sources"
)

func TestEveryKindComplete(t *testing.T) {
	want := []string{"cloudwatch", "elasticsearch", "influxdb", "jaeger", "json", "loki", "mysql", "postgres", "prometheus", "pyroscope", "tempo", "victoriametrics", "zabbix",
		"azuremonitor", "clickhouse", "cloudmonitoring", "csv", "googlesheets", "graphite", "mssql", "sqlite", "zipkin"}
	for _, id := range want {
		k, ok := sources.Lookup(id)
		if !ok {
			t.Errorf("%s not registered", id)
			continue
		}
		if k.Name == "" || k.Description == "" || k.QueryLanguage == "" || k.New == nil {
			t.Errorf("%s incomplete: %+v", id, k)
		}
		for _, f := range k.SettingFields {
			for _, s := range k.SecretFields {
				if f.Name == s {
					t.Errorf("%s: %s is both a setting and a secret", id, s)
				}
			}
		}
	}
}
