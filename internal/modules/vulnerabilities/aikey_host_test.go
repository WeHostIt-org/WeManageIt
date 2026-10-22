package vulnerabilities

import "testing"

func TestAIKeyKeptForNewHost(t *testing.T) {
	const anthropic = "https://api.anthropic.com"
	for _, c := range []struct {
		name          string
		newURL        string
		hasKey, clear bool
		key           string
		want          bool
	}{
		{"same host", "https://api.anthropic.com/", true, false, "", false},
		{"new host keeps the key", "https://evil.example.net", true, false, "", true},
		{"new host with a new key", "https://proxy.example.org", true, false, "sk-new", false},
		{"new host, key cleared", "https://proxy.example.org", true, true, "", false},
		{"no saved key", "https://proxy.example.org", false, false, "", false},
		{"other port", "https://api.anthropic.com:8443", true, false, "", true},
	} {
		if got := aiKeyKeptForNewHost(anthropic, c.newURL, c.hasKey, c.key, c.clear); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
