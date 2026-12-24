package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"testing"

	"wemanageit/internal/modules/environments"
)

// TestReadyHoldsEveryStart: creating a project and starting it afterwards
// is no way around a rule that holds its deployment back.
func TestReadyHoldsEveryStart(t *testing.T) {
	held := errors.New("held back")
	asked := 0
	m := &Module{command: func(context.Context, string, ...string) *exec.Cmd {
		t.Error("Compose ran")
		return exec.Command("false")
	}, Ready: func(_ context.Context, e environments.Environment, project string) error {
		if e.ID != "env-1" || project != "shop" {
			t.Errorf("asked about %s on %s", project, e.ID)
		}
		asked++
		return held
	}}
	for _, action := range []string{"deploy", "create", "start", "restart"} {
		raw, _ := json.Marshal(execution{Action: action, Name: "shop", Definition: "services: {web: {image: nginx}}", Environment: environments.Environment{ID: "env-1", Endpoint: "unix:///var/run/docker.sock"}})
		if err := m.execute(context.Background(), raw, io.Discard); !errors.Is(err, held) {
			t.Errorf("%s: %v", action, err)
		}
	}
	if asked != 4 {
		t.Errorf("asked %d times", asked)
	}
}
