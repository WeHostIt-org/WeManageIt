package pluginkit

import (
	"strings"
	"testing"
)

// egressWith adds entries to the example plugin's egress.
func egressWith(entries ...any) func(map[string]any) {
	return func(m map[string]any) {
		m["egress"] = append(m["egress"].([]any), entries...)
	}
}

func TestEgressWildcard(t *testing.T) {
	aws := func(hosts ...any) func(map[string]any) {
		return func(m map[string]any) {
			egressWith("*.amazonaws.com")(m)
			credWith(nil, hosts, []any{map[string]any{"type": "bearer", "token": "{key}"}})(m)
		}
	}
	for name, change := range map[string]func(map[string]any){
		"credential *.domain":   aws("*.amazonaws.com"),
		"a narrower wildcard":   aws("*.s3.amazonaws.com"),
		"a host under it":       aws("email.us-east-1.amazonaws.com"),
		"egress wildcard alone": egressWith("*.myshopify.com"),
	} {
		if p := credProblems(t, change); p != "" {
			t.Errorf("%s: %s", name, p)
		}
	}
	for want, change := range map[string]func(map[string]any){
		"under a top-level domain": egressWith("*.com"),
		"without a port":           egressWith("*.amazonaws.com:443"),
		"takes no pin or via":      egressWith("*.amazonaws.com via {url}"),
		"must also be in egress":   credWith(nil, []any{"*.amazonaws.com"}, []any{map[string]any{"type": "bearer", "token": "{key}"}}),
	} {
		if p := credProblems(t, change); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
	m := parse6(t, func(m map[string]any) { m["egress"] = append(m["egress"].([]any), "*.example.com") })
	if p := strings.Join(m.Problems(map[string]bool{"main.ts": true}), "; "); !strings.Contains(p, "*.domain needs api 7") {
		t.Errorf("api 6: %s", p)
	}
}

func TestHostMatches(t *testing.T) {
	for _, c := range []struct {
		pattern, host string
		want          bool
	}{
		{"*.amazonaws.com", "s3.us-east-1.amazonaws.com", true},
		{"*.amazonaws.com", "EC2.amazonaws.com", true},
		{"*.amazonaws.com", "amazonaws.com", false},
		{"*.amazonaws.com", "evilamazonaws.com", false},
		{"*.amazonaws.com", "amazonaws.com.evil.com", false},
		{"api.example.com", "API.example.com", true},
		{"api.example.com", "x.api.example.com", false},
	} {
		if got := HostMatches(c.pattern, c.host); got != c.want {
			t.Errorf("%s %s: %v", c.pattern, c.host, got)
		}
	}
}
