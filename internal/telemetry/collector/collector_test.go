package collector

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestAlloyGateway(t *testing.T) {
	out, err := Alloy(Plan{Name: "wmi-alloy-gateway", Core: "https://wmi.example.com/", CA: true, Signals: []string{"traces", "metrics", "logs"}, Passthrough: true, Syslog: "rfc5424", SelfMetrics: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`endpoint         = "0.0.0.0:4317"`,
		"include_metadata = true",
		`metadata_keys              = ["authorization"]`,
		`from_context = "authorization"`,
		`endpoint = "https://wmi.example.com/otlp"`,
		`ca_pem = sys.env("WMI_CORE_CA")`,
		`token = sys.env("WMI_INGEST_TOKEN")`,
		`syslog_format = "rfc5424"`,
		`protocol      = "udp"`,
		`url          = "https://wmi.example.com/ingest/v1/write"`,
		"metrics = [otelcol.processor.memory_limiter.default.input]",
		"traces  = [otelcol.exporter.otlphttp.senders.input]",
		"logs = [otelcol.exporter.otlphttp.own.input]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// Balanced blocks, no secrets and nothing Compose would interpolate.
	if strings.Count(out, "{") != strings.Count(out, "}") {
		t.Errorf("unbalanced:\n%s", out)
	}
	if strings.Contains(out, "$") || strings.Contains(out, "wmi_ingest_") {
		t.Errorf("config holds $ or a token:\n%s", out)
	}
	// The order of signals is fixed, so the same plan gives the same bytes.
	again, _ := Alloy(Plan{Name: "wmi-alloy-gateway", Core: "https://wmi.example.com/", CA: true, Signals: []string{"logs", "metrics", "traces"}, Passthrough: true, Syslog: "rfc5424", SelfMetrics: true})
	if again != out {
		t.Error("rendering depends on the order of signals")
	}
}

func TestAlloyOwnToken(t *testing.T) {
	out, err := Alloy(Plan{Core: "http://127.0.0.1:8080", Signals: []string{"logs"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "senders") || strings.Contains(out, "tls {") || strings.Contains(out, "syslog") || strings.Contains(out, "prometheus.") || strings.Contains(out, "metrics =") {
		t.Errorf("unexpected parts:\n%s", out)
	}
	if !strings.Contains(out, "logs    = [otelcol.exporter.otlphttp.own.input]") || !strings.Contains(out, "include_metadata = false") {
		t.Errorf("own token pipeline:\n%s", out)
	}
}

func TestOTel(t *testing.T) {
	for _, p := range []Plan{
		{Core: "https://wmi.example.com", Signals: []string{"metrics", "logs", "traces"}, Syslog: "rfc3164", CA: true},
		{Core: "https://wmi.example.com", Signals: []string{"traces"}, Passthrough: true},
		{Core: "https://wmi.example.com", Syslog: "rfc5424"},
		{Core: "https://wmi.example.com", Syslog: "raw"},
	} {
		out, err := OTel(p)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Receivers  map[string]any `yaml:"receivers"`
			Processors map[string]any `yaml:"processors"`
			Exporters  map[string]struct {
				Endpoint string            `yaml:"endpoint"`
				Headers  map[string]string `yaml:"headers"`
			} `yaml:"exporters"`
			Service struct {
				Pipelines map[string]struct {
					Receivers, Processors, Exporters []string
				} `yaml:"pipelines"`
			} `yaml:"service"`
		}
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		// Every pipeline names components that are defined.
		for id, pl := range doc.Service.Pipelines {
			for _, r := range pl.Receivers {
				if _, ok := doc.Receivers[r]; !ok {
					t.Errorf("%s: receiver %s undefined\n%s", id, r, out)
				}
			}
			for _, x := range pl.Processors {
				if _, ok := doc.Processors[x]; !ok {
					t.Errorf("%s: processor %s undefined", id, x)
				}
			}
			for _, x := range pl.Exporters {
				e, ok := doc.Exporters[x]
				if !ok || e.Endpoint != "https://wmi.example.com/otlp" {
					t.Errorf("%s: exporter %s %+v", id, x, e)
				}
			}
		}
		if len(doc.Service.Pipelines) == 0 {
			t.Errorf("no pipelines:\n%s", out)
		}
	}
}

func TestCheck(t *testing.T) {
	for _, p := range []Plan{
		{Core: "ftp://x", Signals: []string{"logs"}},
		{Core: "https://x/$y", Signals: []string{"logs"}},
		{Core: "https://user:pw@x", Signals: []string{"logs"}},
		{Core: "https://x", Signals: []string{"profiles"}},
		{Core: "https://x", Syslog: "cisco"},
		{Core: "https://x"},
		{Core: "https://x", Name: "a\nb", Signals: []string{"logs"}},
	} {
		if _, err := Alloy(p); err == nil {
			t.Errorf("accepted %+v", p)
		}
	}
}

func TestAlloyGatewayProfiles(t *testing.T) {
	p := Plan{Name: "wmi-alloy-gateway", Core: "https://wmi.example.com/sub", CA: true, Signals: []string{"metrics", "logs", "traces"}, Passthrough: true, Syslog: "rfc3164", SelfMetrics: true, Profiles: true}
	out, err := Alloy(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`url              = "https://wmi.example.com/sub/ingest/v1/profile-targets?kind=core"`,
		`url              = "https://wmi.example.com/sub/ingest/v1/profile-targets?kind=http"`,
		`url              = "https://wmi.example.com/sub/ingest/v1/profile-targets?kind=https"`,
		"targets    = discovery.http.profile_core.targets",
		`scheme     = "https"`,
		"forward_to = [pyroscope.write.core.receiver]",
		`url          = "https://wmi.example.com/sub"`,
		"profile.mutex {",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Count(out, "{") != strings.Count(out, "}") || strings.Contains(out, "$") {
		t.Errorf("unbalanced or $:\n%s", out)
	}
	// The whole gateway configuration, with everything on, fits in its
	// parameter (maxLength 16384).
	if len(out) > 16384 {
		t.Errorf("%d bytes", len(out))
	}
	// Only the Core scrape authenticates: Profile Targets get no token.
	if n := strings.Count(out, "bearer_token = sys.env"); n != 3 { // the Core scrape, pyroscope.write and remote_write
		t.Errorf("%d scrape/write tokens", n)
	}
}

func TestProfiler(t *testing.T) {
	out, err := Profiler(Plan{Name: "wmi-profiler", Core: "http://10.0.0.5:8080", Signals: []string{"logs"}, Syslog: "rfc5424"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`url              = "http://10.0.0.5:8080/ingest/v1/profile-targets?kind=containers"`,
		`url              = "http://10.0.0.5:8080/ingest/v1/profile-targets?kind=scrape"`,
		`discovery.process "host" { }`,
		`replacement   = "host/$$1"`,
		"targets    = array.concat(discovery.http.containers.targets, discovery.relabel.host.output)",
		`pyroscope.ebpf "host" {`,
		`pyroscope.write "core" {`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	// Nothing else: no OTLP, syslog, metrics; no TLS without a CA.
	for _, not := range []string{"otelcol", "syslog", "prometheus.", "tls_config"} {
		if strings.Contains(out, not) {
			t.Errorf("unexpected %q", not)
		}
	}
	// Every $ is doubled for Compose.
	if strings.Contains(strings.ReplaceAll(out, "$$", ""), "$") || strings.Count(out, "{") != strings.Count(out, "}") {
		t.Errorf("bad escaping:\n%s", out)
	}
	if len(out) > 4096 {
		t.Errorf("%d bytes", len(out))
	}
}

func TestListeners(t *testing.T) {
	p := Plan{Name: "gw", Core: "https://wmi.example.com", CA: true, StatsD: &Listener{FlushSeconds: 10}, Graphite: &Listener{}}
	cfg, err := Alloy(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`prometheus.exporter.statsd "listener"`, `mapping_config_path  = "/etc/alloy/statsd-mapping.yml"`, `parse_dogstatsd_tags = true`,
		`relay_addr           = "sets:9125"`, `concat(prometheus.exporter.statsd.listener.targets, [{"__address__" = "sets:9598"}])`,
		`scrape_interval = "10s"`, `scrape_interval = "15s"`, `bearer_token = sys.env("WMI_STATSD_TOKEN")`, `bearer_token = sys.env("WMI_GRAPHITE_TOKEN")`,
		`targets         = [{"__address__" = "graphite:9108"}]`, `url          = "https://wmi.example.com/ingest/v1/write"`, `regex         = "(go|process|promhttp)_.*"`} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("missing %q in\n%s", want, cfg)
		}
	}
	if strings.Count(cfg, "{") != strings.Count(cfg, "}") {
		t.Fatal("unbalanced braces")
	}
	if _, err := Alloy(Plan{Core: "https://x.example", StatsD: &Listener{FlushSeconds: 1}}); err == nil {
		t.Fatal("a 1 s flush accepted")
	}
}
