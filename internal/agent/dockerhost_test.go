package agent

import "testing"

func TestDockerHost(t *testing.T) {
	for socket, want := range map[string]string{
		"/var/run/docker.sock":   "unix:///var/run/docker.sock",
		`\\.\pipe\docker_engine`: "npipe:////./pipe/docker_engine",
	} {
		if got := (&Client{config: Config{Socket: socket}}).dockerHost(); got != want {
			t.Errorf("%s: %s", socket, got)
		}
	}
}
