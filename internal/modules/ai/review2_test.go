package ai

import (
	"context"
	"strings"
	"testing"

	"wemanageit/internal/modules/flows/llm"
)

// TestReviewTwoPure keeps the second AI4 review's pure fixes: digest links,
// Observe queries tied to Servers, restricted Docs dropped from answers,
// sources placed in the tree, and the kill switch stopping embeddings.
func TestReviewTwoPure(t *testing.T) {
	// 10. Only links into Core survive in a digest.
	in := "See [the alert](#Alerts) and [this](https://evil.example.com/x?d=1), " +
		"![img](https://img.example.com/a.png) or javascript:alert(1) and http://example.com/raw."
	out := coreLinksOnly(in)
	for _, bad := range []string{"evil.example.com", "img.example.com", "javascript:", "http://example.com"} {
		if strings.Contains(out, bad) {
			t.Fatalf("a link out of Core survived %q: %s", bad, out)
		}
	}
	if !strings.Contains(out, "[the alert](#Alerts)") || !strings.Contains(out, "this") {
		t.Fatalf("a Core link or link text was lost: %s", out)
	}

	// 6. Observe log queries are tied to Servers by their selector.
	for q, want := range map[string]bool{
		`{wmi_environment="s1"} |= "error"`:                      true,
		`{wmi_environment="s1"} or {app="x"}`:                    false,
		`{wmi_environment="s1"} | line_format "{{.msg}}"`:        false,
		`{level="error"}`:                                        false,
		`{wmi_environment=~"s1|s2"}`:                             false,
		`{wmi_environment="s1", wmi_environment!="s2"}`:          false,
		`{wmi_environment="s1", wmi_environment="s2"}`:           false,
		`{app="x"} |= "wmi_environment=\"s1\""`:                  false,
		`sum(rate({wmi_environment="s1"}[5m]))`:                  true,
		`{job="x"} | json | wmi_environment="s1"`:                false,
		`{compose_project="web", wmi_environment = "s1"} != "x"`: true,
	} {
		if _, tied := observeServers(q); tied != want {
			t.Fatalf("%s: tied=%v, want %v", q, tied, want)
		}
	}
	if ids, _ := observeServers(`{wmi_environment="s1"}`); len(ids) != 1 || ids[0] != "s1" {
		t.Fatalf("server ids: %v", ids)
	}

	// 9. Restricted Docs pages are dropped from what goes to a cloud model.
	restricted := map[string]bool{"p-secret": true}
	answer := `{"groups":[{"type":"docs_page","items":[{"id":"p-open","title":"Open"},{"id":"p-secret","title":"Closed"}]}]}`
	kept, ok := dropRestricted(answer, restricted)
	if !ok || strings.Contains(kept, "Closed") || !strings.Contains(kept, "Open") {
		t.Fatalf("restricted page kept: %v %s", ok, kept)
	}
	if _, ok := dropRestricted(`{"id":"p-secret","body":"x"}`, restricted); ok {
		t.Fatal("a restricted page itself was kept")
	}
	if _, ok := dropRestricted("not json p-open", restricted); ok {
		t.Fatal("text that cannot be checked was kept")
	}
	if _, ok := dropRestricted("anything", map[string]bool{"*": true}); ok {
		t.Fatal("unknown restrictions kept text")
	}

	// 5. Every helper source has a place in the tree, or is not read.
	for path, node := range map[string]string{
		"/api/search?q=x":                   "overview/search",
		"/api/docs/search?q=x":              "docs/spaces",
		"/api/incidents/7/timeline":         "incidents/incidents",
		"/api/observe/query":                "observe/explore",
		"/api/backup-recovery-points?due=1": "backup-recovery/recovery",
	} {
		if got, _, ok := sourcePlace(path); !ok || got != node {
			t.Fatalf("%s placed at %q", path, got)
		}
	}
	if _, _, ok := sourcePlace("/api/users"); ok {
		t.Fatal("an unknown source was placed")
	}

	// 11. The kill switch stops embedding calls to a provider.
	var m Module
	_, err := m.embed(context.Background(), Policy{KillSwitch: true, KnowledgeEmbedder: "ai_ollama", KnowledgeModel: "e"}, []string{"x"}, llm.EmbedQuery)
	if err == nil || !strings.Contains(err.Error(), "kill switch") {
		t.Fatalf("embedding with the kill switch on: %v", err)
	}
	// The built-in embedder runs inside Core and keeps working.
	if v, err := m.embed(context.Background(), Policy{KillSwitch: true}, []string{"x"}, llm.EmbedQuery); err != nil || len(v) != 1 {
		t.Fatalf("local embedding: %v", err)
	}
}

func TestSourcePlacesKnown(t *testing.T) {
	for _, p := range sourcePlaces {
		if !knownNode(p.node) {
			t.Fatalf("%s: unknown page %s", p.prefix, p.node)
		}
	}
	for _, s := range []string{"docs", "runbook", "incident"} {
		if n, _ := knowledgePlace(s); !knownNode(n) {
			t.Fatalf("%s: unknown page %s", s, n)
		}
	}
}
