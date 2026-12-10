// Package all registers every external data source kind; Core imports it
// once for its side effects.
package all

import (
	_ "wemanageit/internal/telemetry/sources/azuremonitor"
	_ "wemanageit/internal/telemetry/sources/clickhouse"
	_ "wemanageit/internal/telemetry/sources/cloudmonitoring"
	_ "wemanageit/internal/telemetry/sources/cloudwatch"
	_ "wemanageit/internal/telemetry/sources/elasticsearch"
	_ "wemanageit/internal/telemetry/sources/files"
	_ "wemanageit/internal/telemetry/sources/googlesheets"
	_ "wemanageit/internal/telemetry/sources/graphite"
	_ "wemanageit/internal/telemetry/sources/influxdb"
	_ "wemanageit/internal/telemetry/sources/jaeger"
	_ "wemanageit/internal/telemetry/sources/jsonhttp"
	_ "wemanageit/internal/telemetry/sources/loki"
	_ "wemanageit/internal/telemetry/sources/mssql"
	_ "wemanageit/internal/telemetry/sources/mysql"
	_ "wemanageit/internal/telemetry/sources/postgres"
	_ "wemanageit/internal/telemetry/sources/prometheus"
	_ "wemanageit/internal/telemetry/sources/pyroscope"
	_ "wemanageit/internal/telemetry/sources/tempo"
	_ "wemanageit/internal/telemetry/sources/victoriametrics"
	_ "wemanageit/internal/telemetry/sources/zabbix"
	_ "wemanageit/internal/telemetry/sources/zipkin"
)
