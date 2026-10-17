package versions

import "testing"

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"1.4.0", "1.3.9", 1, true},
		{"v1.4.0", "1.4.0", 0, true},
		{"1.4.0", "1.10.0", -1, true},
		{"2.0.0-rc.1", "1.9.9", 1, true},
		{"dev", "1.0.0", 0, false},
		{"0.0.0-git.abc123", "1.0.0", 0, false},
		{"1.4", "1.4.0", 0, false},
	} {
		if got, ok := Compare(c.a, c.b); got != c.want || ok != c.ok {
			t.Errorf("Compare(%q, %q) = %d %v", c.a, c.b, got, ok)
		}
	}
}

func TestAgentEligibility(t *testing.T) {
	id := "3f4e1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7"
	for _, c := range []struct {
		kind, container, image string
		want                   bool
	}{
		{"docker", id, "registry.example/wemanageit/agent:latest", true},
		{"docker", id, "registry.example/wemanageit/agent:1.4.0", false},
		{"docker", "none", "", false},
		{"kubernetes", id, "registry.example/wemanageit/agent:latest", false},
		// Agents from before in-app upgrades are checked when upgraded.
		{"docker", "", "", true},
	} {
		if got := agentEligibility(c.kind, c.container, c.image); got.Eligible != c.want || (!got.Eligible && got.Reason == "") {
			t.Errorf("agentEligibility(%q, %q, %q) = %+v", c.kind, c.container, c.image, got)
		}
	}
}
