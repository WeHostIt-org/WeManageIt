package uptime

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSpecRedaction keeps proxy passwords, address credentials and
// RabbitMQ node credentials out of the spec viewers see, and puts them
// back for the check.
func TestSpecRedaction(t *testing.T) {
	raw := `{"url":"https://alice:s3cret@api.example.com/x?y=1","proxy":{"protocol":"http","host":"proxy","port":3128,"username":"p","password":"proxy-pw"},
 "rabbitmq":{"nodes":["https://rmq:node-pw@rmq1.example:15672","https://rmq2.example:15672"],"username":"u"}}`
	spec := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatal(err)
	}
	secrets := splitSecrets(spec)
	shown, _ := json.Marshal(spec)
	for _, bad := range []string{"s3cret", "alice", "proxy-pw", "node-pw"} {
		if strings.Contains(string(shown), bad) {
			t.Errorf("the spec still holds %q: %s", bad, shown)
		}
	}
	if spec["url"] != "https://api.example.com/x?y=1" || secrets["proxy.password"] != "proxy-pw" || secrets["url@"] != "alice:s3cret@api.example.com" {
		t.Fatalf("spec %s, secrets %v", shown, secrets)
	}
	full := map[string]any{}
	_ = json.Unmarshal(shown, &full)
	mergeSecrets(full, secrets)
	nodes := full["rabbitmq"].(map[string]any)["nodes"].([]any)
	if full["url"] != "https://alice:s3cret@api.example.com/x?y=1" || full["proxy"].(map[string]any)["password"] != "proxy-pw" ||
		nodes[0] != "https://rmq:node-pw@rmq1.example:15672" || nodes[1] != "https://rmq2.example:15672" {
		t.Fatalf("merged %v", full)
	}
	// Credentials follow only their own host: a changed address does not
	// receive them.
	moved := map[string]any{"url": "https://elsewhere.example/x"}
	mergeSecrets(moved, secrets)
	if moved["url"] != "https://elsewhere.example/x" {
		t.Fatalf("credentials sent to another host: %v", moved["url"])
	}
	// Specs saved before, with the values in the clear, are redacted when
	// read.
	if out := string(redactSpec([]byte(raw))); strings.Contains(out, "s3cret") || strings.Contains(out, "proxy-pw") || strings.Contains(out, "node-pw") ||
		!strings.Contains(out, "api.example.com") {
		t.Fatalf("redactSpec %s", out)
	}
}
