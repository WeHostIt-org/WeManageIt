package observability

import (
	"testing"

	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

// Every registered kind's query language maps to the dialect its targets
// need, so a multi-value variable is formatted for that language.
func TestDialectOfKinds(t *testing.T) {
	want := map[string]query.Dialect{
		"mssql": query.DialectSQL, "clickhouse": query.DialectSQL, "sqlite": query.DialectSQL, "graphite": query.DialectGlob,
		"azuremonitor": query.DialectRaw, "cloudmonitoring": query.DialectRaw, "googlesheets": query.DialectRaw, "csv": query.DialectRaw,
		"zipkin": query.DialectRaw, "prometheus": query.DialectPromQL, "loki": query.DialectLogQL,
	}
	for id, d := range want {
		k, ok := sources.Lookup(id)
		if !ok {
			t.Errorf("%s is not registered", id)
			continue
		}
		if got := dialectOf(k.QueryLanguage); got != d {
			t.Errorf("%s: %s, want %s", id, got, d)
		}
	}
}
