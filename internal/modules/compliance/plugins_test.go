package compliance

import (
	"context"
	"strings"
	"testing"
)

func TestPluginBundle(t *testing.T) {
	ok := PluginBundle{Plugin: "mail", Checks: []Check{{ID: "mail.tls13", Asset: "endpoint", Severity: "medium", Title: "TLS 1.3",
		Facts: []string{"mail.tls"}, Expr: "facts.version == '1.3'", Mappings: []string{"cis-controls-v8 3.10 partial"}}},
		Benchmarks: []Benchmark{{ID: "mail.posture", Name: "Mail posture", Asset: "endpoint", Checks: []string{"mail.tls13"}}}}
	if err := ValidatePluginBundle(ok); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(b *PluginBundle){
		"prefix":        func(b *PluginBundle) { b.Checks[0].ID = "other.tls13" },
		"foreign facts": func(b *PluginBundle) { b.Checks[0].Facts = []string{"sshd"} },
		"asset kind":    func(b *PluginBundle) { b.Checks[0].Asset = "container" },
		"bad CEL":       func(b *PluginBundle) { b.Checks[0].Expr = "facts.version ==" },
		"unknown check": func(b *PluginBundle) { b.Benchmarks[0].Checks = []string{"mail.nope"} },
	} {
		b := ok
		b.Checks = append([]Check{}, ok.Checks...)
		b.Benchmarks = append([]Benchmark{}, ok.Benchmarks...)
		b.Benchmarks[0].Checks = append([]string{}, ok.Benchmarks[0].Checks...)
		change(&b)
		if err := ValidatePluginBundle(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPluginCheckEvaluation(t *testing.T) {
	m := &Module{cache: map[string]compiled{}}
	ch := Check{ID: "mail.tls13", Source: "plugin", Severity: "medium", Title: "TLS 1.3", Facts: []string{"mail.tls"}, Expr: "facts.version == '1.3'"}
	ctx := context.Background()
	if r := m.evaluateCheck(ctx, ch, map[string]any{"mail.tls": map[string]any{"version": "1.3"}}, nil, nil, AssetInfo{}); r.Status != "pass" {
		t.Fatalf("pass: %+v", r)
	}
	if r := m.evaluateCheck(ctx, ch, map[string]any{"mail.tls": map[string]any{"version": "1.2"}}, nil, nil, AssetInfo{}); r.Status != "fail" {
		t.Fatalf("fail: %+v", r)
	}
	if r := m.evaluateCheck(ctx, ch, map[string]any{}, nil, nil, AssetInfo{}); r.Status != "na" {
		t.Fatalf("no answer: %+v", r)
	}
	if r := m.evaluateCheck(ctx, ch, map[string]any{}, map[string]string{"mail.tls": "boom"}, nil, AssetInfo{}); r.Status != "error" || !strings.Contains(r.Evidence.(map[string]any)["error"].(string), "boom") {
		t.Fatalf("error: %+v", r)
	}
	pluginFamilies.Store("mail", true)
	defer pluginFamilies.Delete("mail")
	agent, plugin := splitFamilies([]string{"sshd", "mail.tls", "docker"})
	if len(agent) != 2 || len(plugin) != 1 || plugin[0] != "mail.tls" {
		t.Fatalf("split %v %v", agent, plugin)
	}
}
