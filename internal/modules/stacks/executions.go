package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type execution struct {
	Action      string
	Name        string
	Definition  string
	Environment environments.Environment
	TLS         *environments.TLSCredentials
}

func composeArgs(action string) ([]string, error) {
	switch action {
	case "validate":
		return []string{"config", "--quiet"}, nil
	case "deploy":
		return []string{"up", "-d", "--remove-orphans"}, nil
	case "start", "stop":
		return []string{action}, nil
	case "down":
		return []string{"down"}, nil
	}
	return nil, errors.New("Unsupported stack operation")
}
func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	action := r.PathValue("action")
	if _, err := composeArgs(action); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var s Stack
	if err := m.DB.QueryRow(r.Context(), `SELECT id,environment_id,name,definition FROM stacks WHERE id=$1`, r.PathValue("id")).Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition); err != nil {
		platform.Error(w, 404, "Stack not found")
		return
	}
	definition, err := m.Vault.Open(s.Definition)
	if err != nil {
		platform.Error(w, 500, "Could not decrypt stack")
		return
	}
	e, c, err := m.Environments.Get(r.Context(), s.EnvironmentID)
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	// Lock by endpoint/project so recreating a saved stack cannot bypass the lock.
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "compose."+action, "compose:"+strings.TrimRight(e.Endpoint, "/")+":"+s.Name, s.Name+" · "+e.Name, execution{action, s.Name, definition, e, c})
	jobs.Accepted(w, j, err)
}
func (m *Module) execute(ctx context.Context, raw json.RawMessage, output io.Writer) error {
	var in execution
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("Invalid saved Compose execution")
	}
	if strings.HasPrefix(in.Environment.Endpoint, "agent://") {
		if m.Environments == nil || m.Environments.AgentCompose == nil {
			return errors.New("Agent transport unavailable")
		}
		return m.Environments.AgentCompose(ctx, strings.TrimPrefix(in.Environment.Endpoint, "agent://"), in.Action, in.Name, in.Definition, output)
	}
	args, err := composeArgs(in.Action)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "wmi-compose-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "compose.yaml")
	if err = os.WriteFile(file, []byte(in.Definition), 0600); err != nil {
		return err
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "DOCKER_CONFIG=" + dir, "DOCKER_HOST=" + in.Environment.Endpoint, "COMPOSE_DISABLE_ENV_FILE=1"}
	if strings.HasPrefix(in.Environment.Endpoint, "https://") {
		env[3] = "DOCKER_HOST=tcp://" + strings.TrimPrefix(in.Environment.Endpoint, "https://")
	}
	if in.TLS != nil {
		for name, value := range map[string]string{"ca.pem": in.TLS.CA, "cert.pem": in.TLS.Certificate, "key.pem": in.TLS.Key} {
			if err = os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
				return err
			}
		}
		env = append(env, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+dir)
	}
	base := []string{"compose", "--ansi", "never", "--project-name", in.Name, "--file", file}
	fmt.Fprintf(output, "Running Compose %s for %s.\n", in.Action, in.Name)
	command := m.command
	if command == nil {
		command = exec.CommandContext
	}
	cmd := command(ctx, "docker", append(base, args...)...)
	platform.IsolateCommand(cmd)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.WaitDelay = 5 * time.Second
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("Compose was stopped. Remote engine operations may still complete; verify the project before retrying")
		}
		return fmt.Errorf("Compose %s failed: %w", in.Action, err)
	}
	return nil
}

// ExecuteDefinition runs an already-authorized, job-locked immutable Git snapshot.
func (m *Module) ExecuteDefinition(ctx context.Context, action, name, definition string, environment environments.Environment, tls *environments.TLSCredentials, out io.Writer) error {
	raw, err := json.Marshal(execution{action, name, definition, environment, tls})
	if err != nil {
		return err
	}
	return m.execute(ctx, raw, out)
}
