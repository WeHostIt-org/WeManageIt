package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// RedeployImage replaces a container with its current configuration and
// another image, pulling the image first, the way edits replace containers:
// the original is kept stopped as a backup and restored when the
// replacement cannot run. It returns the backup's name and the image the
// container ran before.
func (m *Module) RedeployImage(ctx context.Context, environmentID, name, image string, out io.Writer) (backup, previous string, err error) {
	return m.ReplaceImage(ctx, environmentID, name, image, true, out)
}

// ReplaceImage is RedeployImage, pulling the image first or not: without
// pulling, the image the reference names on the server is used, as when a
// remediation goes back to the image that ran before.
func (m *Module) ReplaceImage(ctx context.Context, environmentID, name, image string, pull bool, out io.Writer) (backup, previous string, err error) {
	if !imageTag.MatchString(image) {
		return "", "", errors.New("Invalid image reference")
	}
	p, err := m.PrepareRedeploy(ctx, environmentID, name, pull)
	if err != nil {
		return "", "", err
	}
	var in containerExecution
	if err = json.Unmarshal(p.Payload, &in); err != nil {
		return "", "", err
	}
	previous = stringValue(in.Original.Config["Image"])
	in.Input.Image = image
	in.Config["Image"] = image
	in.Suffix = strings.ReplaceAll(platform.ID(), "-", "")[:12]
	prepared, err := jobs.Prepare(p.Kind, p.Resource, p.Label, in)
	if err != nil {
		return "", previous, err
	}
	if err = m.Jobs.RunNow(ctx, prepared, out); err != nil {
		return "", previous, err
	}
	return "wmi-backup-" + in.Suffix, previous, nil
}

// WaitRunning waits until a container runs and, when it has a health
// check, reports healthy. A container that exits, restarts repeatedly or
// reports unhealthy fails at once.
func (m *Module) WaitRunning(ctx context.Context, environmentID, name string, timeout time.Duration) error {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	deadline := time.Now().Add(timeout)
	for {
		b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil)
		if err != nil {
			return err
		}
		var c struct {
			State struct {
				Running, Restarting bool
				ExitCode            int
				Health              *struct{ Status string }
			}
			RestartCount int
		}
		if err = json.Unmarshal(b, &c); err != nil {
			return errors.New("Invalid container inspection")
		}
		switch {
		case c.State.Health != nil && c.State.Health.Status == "unhealthy":
			return fmt.Errorf("%s reports unhealthy", name)
		case !c.State.Running && !c.State.Restarting:
			return fmt.Errorf("%s stopped with exit code %d", name, c.State.ExitCode)
		case c.RestartCount > 2:
			return fmt.Errorf("%s keeps restarting", name)
		case c.State.Running && (c.State.Health == nil || c.State.Health.Status == "healthy"):
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not become healthy within %s", name, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
