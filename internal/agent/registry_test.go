package agent

import (
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
)

// TestRegistryAuthThroughAgent checks that pull credentials resolved by Core
// reach the server's Docker engine through the agent.
func TestRegistryAuthThroughAgent(t *testing.T) {
	ctx, core, client, engine := startAgent(t)
	e, err := containers.NewEngine(ctx, environments.Environment{Endpoint: "agent://" + client.identity.ID}, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for _, auth := range []string{"encoded-credentials", ""} {
		req, _ := http.NewRequestWithContext(ctx, "POST", e.Base+e.Prefix+"/images/create?fromImage=ghcr.io/team/app", nil)
		if auth != "" {
			req.Header.Set("X-Registry-Auth", auth)
		}
		res, err := e.HTTP.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	if got := strings.Join(engine.PullAuth, ","); got != "encoded-credentials," {
		t.Fatalf("engine saw %q", got)
	}
}
