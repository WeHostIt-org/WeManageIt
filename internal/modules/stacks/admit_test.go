package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
)

// TestAdmission: the supply chain rules hold for a Stack that is created
// stopped or started later, not only for a deploy, and what came up is
// compared afterwards.
func TestAdmission(t *testing.T) {
	var ran, asked []string
	refuse, wrong := true, false
	m := &Module{
		command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			ran = append(ran, strings.Join(args, " "))
			return exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
		},
		Admit: func(_ context.Context, _ environments.Environment, project, action string, _ func(string, io.Writer) error, _ io.Writer) (func(context.Context, io.Writer) error, error) {
			asked = append(asked, action)
			if refuse {
				return nil, errors.New("Blocked by the supply chain rules")
			}
			return func(context.Context, io.Writer) error {
				if wrong {
					return errors.New("Stopped: other content")
				}
				return nil
			}, nil
		},
	}
	run := func(action string, options *ExecutionOptions) error {
		ran, asked = nil, nil
		raw, _ := json.Marshal(execution{Action: action, Name: "shop", Definition: "services: {web: {image: x}}", Environment: environments.Environment{Endpoint: "unix:///var/run/docker.sock"}, Options: options})
		return m.execute(context.Background(), raw, io.Discard)
	}
	for _, action := range []string{"deploy", "create", "start"} {
		if err := run(action, nil); err == nil || len(ran) != 0 || !slices.Equal(asked, []string{action}) {
			t.Errorf("%s: %v, ran %v, asked %v", action, err, ran, asked)
		}
	}
	if err := run("stop", nil); err != nil || len(asked) != 0 {
		t.Errorf("stop: %v %v", err, asked)
	}
	refuse = false
	// The images were pulled for the check; Compose must not pull again.
	if err := run("deploy", &ExecutionOptions{Pull: true}); err != nil || len(ran) != 1 || strings.Contains(ran[0], "--pull") {
		t.Errorf("deploy: %v %v", err, ran)
	}
	wrong = true
	if err := run("deploy", nil); err == nil || !strings.Contains(err.Error(), "other content") {
		t.Errorf("other content: %v", err)
	}
}
