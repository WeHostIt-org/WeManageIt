package ingest

import (
	"testing"

	"wemanageit/internal/telemetry/model"
)

func TestRelabelTarget(t *testing.T) {
	d := DiscoveredTarget("10.0.0.5:9100", "http", "/metrics", "node", map[string]string{
		"__meta_docker_container_name":                       "web-1",
		"__meta_docker_container_label_com_example_team":     "payments",
		"__meta_docker_container_label_prometheus_io_scrape": "true",
		"container": "web-1",
	})
	// No rules: the address is the instance, meta labels go.
	rt, ok := RelabelTarget(d, nil)
	if !ok || rt.URL() != "http://10.0.0.5:9100/metrics" || rt.Labels["instance"] != "10.0.0.5:9100" || rt.Labels["job"] != "node" || rt.Labels["container"] != "web-1" {
		t.Fatalf("plain: %+v %v", rt, ok)
	}
	if _, has := rt.Labels["__meta_docker_container_name"]; has {
		t.Fatal("meta labels must not reach series")
	}
	rules := []RelabelConfig{
		// Keep only the payments team's containers.
		{SourceLabels: []string{"__meta_docker_container_label_com_example_team"}, Regex: "payments", Action: RelabelKeep},
		// Copy the team label, rewrite the path and port, set a parameter.
		{SourceLabels: []string{"__meta_docker_container_label_com_example_team"}, TargetLabel: "team", Replacement: DefaultReplacement},
		{TargetLabel: MetricsPathLabel, Replacement: "/stats"},
		{SourceLabels: []string{AddressLabel}, Regex: `(.+):\d+`, TargetLabel: AddressLabel, Replacement: "${1}:9200"},
		{TargetLabel: "__param_format", Replacement: "prometheus"},
		{TargetLabel: SchemeLabel, Replacement: "https"},
		{TargetLabel: "instance", Replacement: "web"},
	}
	if err := ValidateRelabel(rules); err != nil {
		t.Fatal(err)
	}
	rt, ok = RelabelTarget(d, rules)
	if !ok || rt.URL() != "https://10.0.0.5:9200/stats?format=prometheus" || rt.Labels["team"] != "payments" || rt.Labels["instance"] != "web" {
		t.Fatalf("relabelled: %+v %v (%s)", rt, ok, rt.URL())
	}
	// A dropped target and one left without an address are skipped.
	if _, ok := RelabelTarget(d, []RelabelConfig{{SourceLabels: []string{"container"}, Regex: "web-.*", Action: RelabelDrop}}); ok {
		t.Fatal("drop rule ignored")
	}
	if _, ok := RelabelTarget(d, []RelabelConfig{{TargetLabel: AddressLabel, Replacement: ""}}); ok {
		t.Fatal("a target without an address was kept")
	}
	if _, ok := RelabelTarget(d, []RelabelConfig{{TargetLabel: AddressLabel, Replacement: "evil@host:1"}}); ok {
		t.Fatal("an address with user information was kept")
	}
	// Relabelling never sets a reserved label.
	rt, _ = RelabelTarget(DiscoveredTarget("h:1", "http", "/metrics", "j", map[string]string{model.Environment: "x"}), nil)
	if _, has := rt.Labels[model.Environment]; has {
		t.Fatal("reserved label passed through")
	}
}

func TestApplyTarget(t *testing.T) {
	b, err := ParseExposition("text/plain", []byte("# TYPE http_requests_total counter\nhttp_requests_total{code=\"200\",job=\"inner\"} 5\nhttp_requests_total{code=\"500\"} 1\ngo_goroutines 7\n"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"job": "node", "instance": "web", "team": "payments", model.Tenant: "nope"}
	rules := []RelabelConfig{{SourceLabels: []string{"__name__"}, Regex: "go_.*", Action: RelabelDrop}}
	out := ApplyTarget(b, labels, false, rules)
	if len(out.Series) != 2 {
		t.Fatalf("%d series, want 2 (go_ dropped)", len(out.Series))
	}
	for _, s := range out.Series {
		if s.Labels.Get("instance") != "web" || s.Labels.Get("team") != "payments" || s.Labels.Get("job") != "node" || s.Labels.Has(model.Tenant) {
			t.Errorf("labels %v", s.Labels)
		}
		if s.Labels.Get("code") == "200" && s.Labels.Get("exported_job") != "inner" {
			t.Errorf("clashing job not renamed: %v", s.Labels)
		}
	}
	honored := ApplyTarget(b, labels, true, nil)
	for _, s := range honored.Series {
		if s.Labels.Get("code") == "200" && s.Labels.Get("job") != "inner" {
			t.Errorf("honor_labels: %v", s.Labels)
		}
	}
}
