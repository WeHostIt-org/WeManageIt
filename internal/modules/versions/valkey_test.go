package versions

import (
	"os"
	"strings"
	"testing"

	"wemanageit/internal/selfupgrade"
)

// The notice offers the shipped compose.yaml's valkey service, word for word.
func TestValkeyComposeServiceMatchesComposeFile(t *testing.T) {
	b, err := os.ReadFile("../../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	start := strings.Index(s, "\n  valkey:\n")
	end := strings.Index(s, "\nvolumes:\n")
	if start < 0 || end < start {
		t.Fatal("no valkey service in compose.yaml")
	}
	if got := s[start+1 : end+1]; got != ValkeyComposeService {
		t.Errorf("compose.yaml's valkey service:\n%s\nValkeyComposeService:\n%s", got, ValkeyComposeService)
	}
}

func TestValkeyPreflight(t *testing.T) {
	core := selfupgrade.Core{Name: "wemanageit-app-1", Labels: map[string]string{"com.docker.compose.project": "wemanageit", "com.docker.compose.service": "app"},
		NetworkMode: "wemanageit_default", Networks: []string{"wemanageit_default"}}
	got, err := valkeyPreflight(core)
	if err != nil || !strings.Contains(got, "wemanageit-valkey-1") || !strings.Contains(got, "No data is moved") || !strings.Contains(got, "wemanageit_default") {
		t.Errorf("preflight %q %v", got, err)
	}
	core.Env = []string{"VALKEY_ADDR=valkey:6379"}
	if got, err := valkeyPreflight(core); got != "" || err != nil {
		t.Errorf("configured: %q %v", got, err)
	}
	core.Env = nil
	core.Labels["com.docker.swarm.service.id"] = "x"
	if _, err := valkeyPreflight(core); err == nil {
		t.Error("Swarm should be refused up front")
	}
}
