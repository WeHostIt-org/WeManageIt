// Package collector renders telemetry collector configuration from one
// neutral plan: Grafana Alloy for the collectors WeManageIt runs, and the
// OpenTelemetry Collector for people who run their own. Both forward to
// Core's OTLP/HTTP and remote-write endpoints, where the ingest token
// scopes the data (docs/design/observability-workspace.md).
package collector

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Plan describes one collector.
type Plan struct {
	// Name is shown in a comment at the top.
	Name string
	// Core is Core's base URL, such as https://wmi.example.com.
	Core string
	// CA trusts Core's own authority: Alloy reads it from WMI_CORE_CA, the
	// OpenTelemetry Collector from CAFile.
	CA bool
	// Signals are the OTLP pipelines: metrics, logs and traces.
	Signals []string
	// Passthrough forwards each sender's Authorization header to Core, so
	// every sender's own ingest token scopes its data. Without it the
	// collector sends with its own token, from WMI_INGEST_TOKEN.
	Passthrough bool
	// Syslog receives syslog (rfc5424, rfc3164, or raw for devices whose
	// lines lack a standard header) on SyslogPort, TCP and UDP, sent with
	// the collector's own token. Empty is off. Alloy runs raw only with
	// Stability's flag.
	Syslog string
	// SelfMetrics sends the collector's own metrics with its own token.
	SelfMetrics bool
	// Profiles scrapes Core's own pprof endpoints and the Profile Targets
	// Core lists, and sends the profiles with the collector's own token.
	Profiles bool
	// StatsD and Graphite are the gateway's listeners; nil is off. StatsD
	// (with DogStatsD tags) is received by Alloy itself, which relays it to
	// the add-on's set counter for the sets it lacks, and Graphite plaintext
	// by the add-on's Graphite receiver container. Each is read every
	// FlushSeconds and sent to Core's remote-write endpoint with the
	// listener's own token (WMI_STATSD_TOKEN, WMI_GRAPHITE_TOKEN), so its
	// data lands on the server or workspace the listener is bound to.
	StatsD   *Listener
	Graphite *Listener
}

// Listener is a StatsD or Graphite listener in the gateway.
type Listener struct {
	FlushSeconds int
}

// Listener ports inside the gateway's containers, and where the mapping
// files Core renders are mounted.
const (
	StatsDPort       = 9125
	GraphitePort     = 9109
	SetsPort         = 9125
	SetsWebPort      = 9598
	SetsAddr         = "sets:9125"
	SetsWebAddr      = "sets:9598"
	GraphiteWebAddr  = "graphite:9108"
	StatsDMapping    = "/etc/alloy/statsd-mapping.yml"
	GraphiteMapping  = "/etc/graphite/mapping.yml"
	DefaultFlushSecs = 15
)

// Fixed ports the collector listens on. In the add-on, Compose publishes
// them on the ports an administrator chose.
const (
	GRPCPort   = 4317
	HTTPPort   = 4318
	SyslogPort = 1514
	// CAFile is where the OpenTelemetry Collector's configuration expects
	// Core's authority, when Core's certificate is not publicly trusted.
	CAFile = "/etc/wemanageit/core-ca.pem"
)

var allSignals = []string{"metrics", "logs", "traces"}

// Check validates a plan.
func (p Plan) Check() error {
	u, err := url.Parse(p.Core)
	switch {
	case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil:
		return errors.New("Core's address must be an http or https URL")
	case strings.ContainsAny(p.Core, "\"'\\$ \n\r\t{}"):
		return errors.New("Core's address has characters a configuration cannot hold")
	case strings.ContainsAny(p.Name, "\n\r$"):
		return errors.New("the name has characters a configuration cannot hold")
	case p.Syslog != "" && p.Syslog != "rfc5424" && p.Syslog != "rfc3164" && p.Syslog != "raw":
		return errors.New("syslog must be rfc5424, rfc3164 or raw")
	case len(p.Signals) == 0 && p.Syslog == "" && !p.SelfMetrics && !p.Profiles && p.StatsD == nil && p.Graphite == nil:
		return errors.New("choose at least one signal")
	}
	for _, l := range []*Listener{p.StatsD, p.Graphite} {
		if l != nil && l.FlushSeconds != 0 && (l.FlushSeconds < 5 || l.FlushSeconds > 300) {
			return errors.New("a listener's flush interval is 5 to 300 seconds")
		}
	}
	for _, s := range p.Signals {
		if !slices.Contains(allSignals, s) {
			return fmt.Errorf("unknown signal %q", s)
		}
	}
	return nil
}

// Stability is the value of Alloy's --stability.level flag the plan needs:
// Alloy still calls reading syslog without a standard header experimental.
func (p Plan) Stability() string {
	if p.Syslog == "raw" {
		return "experimental"
	}
	return "generally-available"
}

func (p Plan) base() string { return strings.TrimRight(p.Core, "/") }

// signals are the plan's OTLP signals in a fixed order.
func (p Plan) signals() []string {
	var out []string
	for _, s := range allSignals {
		if slices.Contains(p.Signals, s) {
			out = append(out, s)
		}
	}
	return out
}

// alloyWriter writes Alloy syntax with two-space indentation.
type alloyWriter struct {
	b     strings.Builder
	depth int
}

func (w *alloyWriter) line(format string, args ...any) {
	if format == "" {
		w.b.WriteString("\n")
		return
	}
	if strings.HasPrefix(format, "}") {
		w.depth--
	}
	w.b.WriteString(strings.Repeat("  ", w.depth))
	fmt.Fprintf(&w.b, format, args...)
	w.b.WriteString("\n")
	if strings.HasSuffix(format, "{") {
		w.depth++
	}
}

// outputs writes an output block sending each signal to one input.
func (w *alloyWriter) outputs(signals []string, to string) {
	w.line("output {")
	for _, s := range signals {
		w.line("%-7s = [%s]", s, to)
	}
	w.line("}")
}

func q(s string) string { return strconv.Quote(s) }

// Alloy renders the plan as Grafana Alloy configuration. It holds no
// secrets: tokens and Core's authority come from the environment.
func Alloy(p Plan) (string, error) {
	if err := p.Check(); err != nil {
		return "", err
	}
	w := &alloyWriter{}
	name := p.Name
	if name == "" {
		name = "a collector"
	}
	w.line("// Rendered by WeManageIt for %s. WeManageIt replaces this file when it updates the collector.", name)
	w.line("logging {")
	w.line(`level  = "info"`)
	w.line(`format = "logfmt"`)
	w.line("}")
	tls := func() {
		if p.CA {
			w.line("tls {")
			w.line(`ca_pem = sys.env("WMI_CORE_CA")`)
			w.line("}")
		}
	}
	own := func() {
		w.line("")
		w.line(`otelcol.auth.bearer "own" {`)
		w.line(`token = sys.env("WMI_INGEST_TOKEN")`)
		w.line("}")
		w.line("")
		w.line(`otelcol.exporter.otlphttp "own" {`)
		w.line("client {")
		w.line("endpoint = %s", q(p.base()+"/otlp"))
		w.line("auth     = otelcol.auth.bearer.own.handler")
		tls()
		w.line("}")
		w.line("}")
	}
	signals := p.signals()
	// OTLP: receive, protect memory, batch (per sender when passing tokens
	// through), export.
	if len(signals) > 0 {
		w.line("")
		w.line(`otelcol.receiver.otlp "default" {`)
		for _, proto := range []struct {
			name string
			port int
		}{{"grpc", GRPCPort}, {"http", HTTPPort}} {
			w.line("%s {", proto.name)
			w.line("endpoint         = %s", q("0.0.0.0:"+strconv.Itoa(proto.port)))
			w.line("include_metadata = %t", p.Passthrough)
			w.line("}")
		}
		w.outputs(signals, "otelcol.processor.memory_limiter.default.input")
		w.line("}")
		w.line("")
		w.line(`otelcol.processor.memory_limiter "default" {`)
		w.line(`check_interval         = "1s"`)
		w.line("limit_percentage       = 75")
		w.line("spike_limit_percentage = 15")
		w.outputs(signals, "otelcol.processor.batch.default.input")
		w.line("}")
		w.line("")
		w.line(`otelcol.processor.batch "default" {`)
		exporter := "otelcol.exporter.otlphttp.own.input"
		if p.Passthrough {
			// One batch per sender, so a batch never mixes tokens.
			w.line(`metadata_keys              = ["authorization"]`)
			w.line("metadata_cardinality_limit = 1000")
			exporter = "otelcol.exporter.otlphttp.senders.input"
		}
		w.outputs(signals, exporter)
		w.line("}")
		if p.Passthrough {
			w.line("")
			w.line(`otelcol.auth.headers "senders" {`)
			w.line("header {")
			w.line(`key          = "Authorization"`)
			w.line(`from_context = "authorization"`)
			w.line("}")
			w.line("}")
			w.line("")
			w.line(`otelcol.exporter.otlphttp "senders" {`)
			w.line("client {")
			w.line("endpoint = %s", q(p.base()+"/otlp"))
			w.line("auth     = otelcol.auth.headers.senders.handler")
			tls()
			w.line("}")
			w.line("}")
		}
	}
	needOwn := p.Syslog != "" || (len(signals) > 0 && !p.Passthrough)
	if p.Syslog != "" {
		w.line("")
		w.line(`loki.relabel "syslog" {`)
		w.line("forward_to = []")
		for _, r := range [][2]string{{"__syslog_message_hostname", "host"}, {"__syslog_message_app_name", "app"}, {"__syslog_message_severity", "level"}, {"__syslog_message_facility", "facility"}, {"__syslog_connection_ip_address", "sender"}} {
			w.line("rule {")
			w.line("source_labels = [%s]", q(r[0]))
			w.line("target_label  = %s", q(r[1]))
			w.line("}")
		}
		w.line("}")
		w.line("")
		w.line(`loki.source.syslog "network" {`)
		for _, proto := range []string{"tcp", "udp"} {
			w.line("listener {")
			w.line("address       = %s", q("0.0.0.0:"+strconv.Itoa(SyslogPort)))
			w.line("protocol      = %s", q(proto))
			w.line("syslog_format = %s", q(p.Syslog))
			w.line(`labels        = { service_name = "syslog" }`)
			w.line("}")
		}
		w.line("relabel_rules = loki.relabel.syslog.rules")
		w.line("forward_to    = [otelcol.receiver.loki.syslog.receiver]")
		w.line("}")
		w.line("")
		w.line(`otelcol.receiver.loki "syslog" {`)
		w.line("output {")
		w.line("logs = [otelcol.processor.batch.syslog.input]")
		w.line("}")
		w.line("}")
		w.line("")
		w.line(`otelcol.processor.batch "syslog" {`)
		w.line("output {")
		w.line("logs = [otelcol.exporter.otlphttp.own.input]")
		w.line("}")
		w.line("}")
	}
	if needOwn {
		own()
	}
	if p.SelfMetrics {
		w.line("")
		w.line(`prometheus.exporter.self "alloy" { }`)
		w.line("")
		w.line(`prometheus.scrape "self" {`)
		w.line("targets         = prometheus.exporter.self.alloy.targets")
		w.line("forward_to      = [prometheus.remote_write.core.receiver]")
		w.line(`scrape_interval = "30s"`)
		w.line("}")
		w.line("")
		w.line(`prometheus.remote_write "core" {`)
		w.line("endpoint {")
		w.line("url          = %s", q(p.base()+"/ingest/v1/write"))
		w.line(`bearer_token = sys.env("WMI_INGEST_TOKEN")`)
		if p.CA {
			w.line("tls_config {")
			w.line(`ca_pem = sys.env("WMI_CORE_CA")`)
			w.line("}")
		}
		w.line("}")
		w.line("}")
	}
	if p.StatsD != nil {
		w.line("")
		w.line("// StatsD and DogStatsD, mapped by the listener's templates.")
		w.line(`prometheus.exporter.statsd "listener" {`)
		w.line("listen_udp           = %s", q("0.0.0.0:"+strconv.Itoa(StatsDPort)))
		w.line("listen_tcp           = %s", q("0.0.0.0:"+strconv.Itoa(StatsDPort)))
		w.line("mapping_config_path  = %s", q(StatsDMapping))
		w.line("parse_dogstatsd_tags = true")
		w.line("// Sets are counted by the sets container, which gets every line.")
		w.line("relay_addr           = %s", q(SetsAddr))
		w.line("}")
		w.listenerPipeline(p, "statsd", "concat(prometheus.exporter.statsd.listener.targets, [{\"__address__\" = "+q(SetsWebAddr)+"}])", p.StatsD, "WMI_STATSD_TOKEN")
	}
	if p.Graphite != nil {
		w.line("")
		w.line("// Graphite plaintext, received by the graphite container and mapped by the listener's templates.")
		w.listenerPipeline(p, "graphite", `[{"__address__" = `+q(GraphiteWebAddr)+`}]`, p.Graphite, "WMI_GRAPHITE_TOKEN")
	}
	if p.Profiles {
		w.gatewayProfiles(p)
	}
	return w.b.String(), nil
}

// listenerPipeline reads a listener's metrics every flush interval, drops
// the receiver's own runtime metrics, and sends the rest with the
// listener's token.
func (w *alloyWriter) listenerPipeline(p Plan, name, targets string, l *Listener, tokenEnv string) {
	flush := l.FlushSeconds
	if flush == 0 {
		flush = DefaultFlushSecs
	}
	w.line("")
	w.line(`prometheus.scrape %s {`, q(name))
	w.line("targets         = %s", targets)
	w.line("forward_to      = [prometheus.relabel.%s.receiver]", name)
	w.line("scrape_interval = %s", q(strconv.Itoa(flush)+"s"))
	// Alloy refuses a timeout (10 s by default) longer than the interval.
	w.line("scrape_timeout  = %s", q(strconv.Itoa(min(flush, 10))+"s"))
	w.line("job_name        = %s", q(name))
	w.line("}")
	w.line("")
	w.line(`prometheus.relabel %s {`, q(name))
	w.line("forward_to = [prometheus.remote_write.%s.receiver]", name)
	w.line("rule {")
	w.line(`source_labels = ["__name__"]`)
	w.line(`regex         = "(go|process|promhttp)_.*"`)
	w.line(`action        = "drop"`)
	w.line("}")
	w.line("rule {")
	w.line(`regex  = "instance"`)
	w.line(`action = "labeldrop"`)
	w.line("}")
	w.line("}")
	w.line("")
	w.line(`prometheus.remote_write %s {`, q(name))
	w.line("endpoint {")
	w.line("url          = %s", q(p.base()+"/ingest/v1/write"))
	w.line("bearer_token = sys.env(%s)", q(tokenEnv))
	if p.CA {
		w.line("tls_config {")
		w.line(`ca_pem = sys.env("WMI_CORE_CA")`)
		w.line("}")
	}
	w.line("}")
	w.line("}")
}

// OTel renders the plan as OpenTelemetry Collector (contrib) YAML. The
// token comes from WMI_INGEST_TOKEN; Core's authority, when needed, from
// CAFile. Self metrics are left to the collector's own telemetry settings.
func OTel(p Plan) (string, error) {
	if err := p.Check(); err != nil {
		return "", err
	}
	var b strings.Builder
	l := func(indent int, s string) { b.WriteString(strings.Repeat("  ", indent) + s + "\n") }
	name := p.Name
	if name == "" {
		name = "your collector"
	}
	l(0, "# Rendered by WeManageIt for "+name+".")
	if !p.Passthrough {
		l(0, "# Set WMI_INGEST_TOKEN to an ingest token (Observe › Ingestion › Tokens).")
	}
	if p.CA {
		l(0, "# Save Core's authority (/agent/v1/ca.pem) as "+CAFile+".")
	}
	signals := p.signals()
	l(0, "receivers:")
	if len(signals) > 0 {
		l(1, "otlp:")
		l(2, "protocols:")
		l(3, "grpc:")
		l(4, "endpoint: 0.0.0.0:"+strconv.Itoa(GRPCPort))
		if p.Passthrough {
			l(4, "include_metadata: true")
		}
		l(3, "http:")
		l(4, "endpoint: 0.0.0.0:"+strconv.Itoa(HTTPPort))
		if p.Passthrough {
			l(4, "include_metadata: true")
		}
	}
	if p.Syslog != "" {
		for _, proto := range []string{"tcp", "udp"} {
			if p.Syslog == "raw" {
				l(1, proto+"log/syslog:")
				l(2, "listen_address: 0.0.0.0:"+strconv.Itoa(SyslogPort))
				l(2, "add_attributes: true")
				continue
			}
			l(1, "syslog/"+proto+":")
			l(2, proto+":")
			l(3, "listen_address: 0.0.0.0:"+strconv.Itoa(SyslogPort))
			l(2, "protocol: "+p.Syslog)
		}
	}
	l(0, "processors:")
	l(1, "memory_limiter:")
	l(2, "check_interval: 1s")
	l(2, "limit_percentage: 75")
	l(2, "spike_limit_percentage: 15")
	l(1, "batch: {}")
	if p.Passthrough {
		l(1, "batch/senders:")
		l(2, "metadata_keys: [authorization]")
		l(2, "metadata_cardinality_limit: 1000")
	}
	if p.Passthrough {
		l(0, "extensions:")
		l(1, "headers_setter:")
		l(2, "headers:")
		l(3, "- key: Authorization")
		l(4, "from_context: authorization")
	}
	l(0, "exporters:")
	exporter := func(id string, passthrough bool) {
		l(1, id+":")
		l(2, "endpoint: "+p.base()+"/otlp")
		if passthrough {
			l(2, "auth:")
			l(3, "authenticator: headers_setter")
		} else {
			l(2, "headers:")
			l(3, `Authorization: "Bearer ${env:WMI_INGEST_TOKEN}"`)
		}
		if p.CA {
			l(2, "tls:")
			l(3, "ca_file: "+CAFile)
		}
	}
	needOwn := p.Syslog != "" || (len(signals) > 0 && !p.Passthrough)
	if len(signals) > 0 && p.Passthrough {
		exporter("otlphttp/senders", true)
	}
	if needOwn {
		exporter("otlphttp/wemanageit", false)
	}
	l(0, "service:")
	if p.Passthrough {
		l(1, "extensions: [headers_setter]")
	}
	l(1, "pipelines:")
	for _, s := range signals {
		if p.Passthrough {
			l(2, s+":")
			l(3, "receivers: [otlp]")
			l(3, "processors: [memory_limiter, batch/senders]")
			l(3, "exporters: [otlphttp/senders]")
		} else {
			l(2, s+":")
			l(3, "receivers: [otlp]")
			l(3, "processors: [memory_limiter, batch]")
			l(3, "exporters: [otlphttp/wemanageit]")
		}
	}
	if p.Syslog != "" {
		id := "logs/syslog"
		if !slices.Contains(signals, "logs") {
			id = "logs"
		}
		l(2, id+":")
		if p.Syslog == "raw" {
			l(3, "receivers: [tcplog/syslog, udplog/syslog]")
		} else {
			l(3, "receivers: [syslog/tcp, syslog/udp]")
		}
		l(3, "processors: [memory_limiter, batch]")
		l(3, "exporters: [otlphttp/wemanageit]")
	}
	return b.String(), nil
}
