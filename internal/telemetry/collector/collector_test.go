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
