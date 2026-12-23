package swarm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"time"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/imageref"
	"wemanageit/internal/platform"
)

// refused is what a rule said no to.
type refused struct{ error }

// specImage is the image a service specification runs.
func specImage(spec map[string]any) string {
	tt, _ := spec["TaskTemplate"].(map[string]any)
	cs, _ := tt["ContainerSpec"].(map[string]any)
	return str(cs["Image"])
}

// admit asks the supply chain rules about the image of a service and pins
// the digest they checked, which every node then pulls. was is the image the
// service has: exactly that content may stay as it is, so that a registry
// that is down does not stand in the way of scaling.
func (m *Module) admit(ctx context.Context, c *Conn, spec map[string]any, was string) error {
	image := specImage(spec)
	if m.Admit == nil || image == "" {
		return nil
	}
	name, tag, digest := imageref.Split(image)
	if digest != "" && image == was {
		return nil
	}
	held, err := m.Admit(ctx, c.Manager.EnvironmentID, c.Swarm.ID, "service "+str(spec["Name"]), []string{image}, io.Discard)
	if err != nil {
		return refused{err}
	}
	if d := held[image]; d != "" {
		obj(obj(spec, "TaskTemplate"), "ContainerSpec")["Image"] = imageref.Join(name, tag, d)
	}
	return nil
}

// admitStack asks the rules about a stack's images, in the definition
// Docker resolves from its file and variables, and returns the file to
// deploy: with each checked image pinned, or the one given.
func (m *Module) admitStack(ctx context.Context, c *Conn, stack, file, dir string, env []string, out io.Writer) (string, error) {
	if m.Admit == nil || m.Enforced == nil {
		return file, nil
	}
	if on, err := m.Enforced(ctx); err != nil || !on {
		return file, err
	}
	command := m.Command
	if command == nil {
		command = exec.CommandContext
	}
	var resolved, problems bytes.Buffer
	cmd := command(ctx, "docker", "stack", "config", "--compose-file", file)
	platform.IsolateCommand(cmd)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, &resolved, &problems
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		_, _ = io.Copy(out, &problems)
		return "", fmt.Errorf("the stack's images could not be listed for the supply chain rules: %w", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(resolved.Bytes(), &doc); err != nil {
		return "", errors.New("the stack's images could not be read for the supply chain rules")
	}
	services, _ := doc["services"].(map[string]any)
	refs := []string{}
	for _, v := range services {
		if s, ok := v.(map[string]any); ok && str(s["image"]) != "" && !slices.Contains(refs, str(s["image"])) {
			refs = append(refs, str(s["image"]))
		}
	}
	slices.Sort(refs)
	held, err := m.Admit(ctx, c.Manager.EnvironmentID, c.Swarm.ID, "stack "+stack, refs, out)
	if err != nil || len(held) == 0 {
		return file, err
	}
	for _, v := range services {
		s, _ := v.(map[string]any)
		image := str(s["image"])
		if d := held[image]; d != "" {
			name, tag, _ := imageref.Split(image)
			s["image"] = imageref.Join(name, tag, d)
		}
	}
	pinned, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}
	file += ".checked.yaml"
	return file, os.WriteFile(file, pinned, 0o600)
}
