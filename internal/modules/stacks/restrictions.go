package stacks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// checkRestrictions applies the environment's security restrictions to the
// Compose files a deployment uses, with the stack's env file and bound
// variables for interpolation (bound variables win, as in the run).
func checkRestrictions(in execution) error {
	s := in.Environment.Security
	if !s.Any() {
		return nil
	}
	files, values := []string{in.Definition}, map[string]string{}
	if in.Options != nil {
		c := in.Options.Configuration
		if len(in.gitFiles) > 0 {
			files = in.gitFiles
		} else if c.Source == "host" {
			files = nil
			for _, p := range c.HostFiles {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				files = append(files, string(b))
			}
		} else {
			for _, f := range c.Files {
				files = append(files, f.Content)
			}
		}
		values = parseEnv(c.EnvFile)
		for k, v := range in.Options.Variables {
			values[k] = v
		}
	}
	return s.CheckComposeProject(in.Environment.Name, in.Name, files, values)
}

// restrictionsFor is the restrictions an agent task carries: nil without
// any, so older agents see the task they always did.
func restrictionsFor(s environments.Security) *environments.Security {
	if !s.Any() {
		return nil
	}
	return &s
}

// checkResolved checks the configuration Compose resolves for a deploy:
// `docker compose config` with the deploy's own files, env files,
// environment and directory, so the check sees exactly what Compose will
// apply. It fails closed when Compose cannot render the configuration.
func (m *Module) checkResolved(ctx context.Context, in execution, base []string, dir string, env []string) error {
	command := m.command
	if command == nil {
		command = exec.CommandContext
	}
	cmd := command(ctx, "docker", append(append([]string{}, base...), "config", "--format", "json")...)
	platform.IsolateCommand(cmd)
	var stderr bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stderr = dir, env, &stderr
	model, err := cmd.Output()
	if err != nil {
		reason := strings.TrimSpace(stderr.String())
		if len(reason) > 400 {
			reason = reason[:400]
		}
		if reason == "" {
			reason = err.Error()
		}
		return fmt.Errorf("Compose could not render the configuration to check this environment's restrictions: %s", reason)
	}
	if len(bytes.TrimSpace(model)) == 0 {
		return errors.New("Compose rendered no configuration to check this environment's restrictions")
	}
	return in.Environment.Security.CheckResolved(in.Environment.Name, in.Name, model)
}
