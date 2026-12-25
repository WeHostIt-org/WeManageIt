package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/modules/stacks"
)

// secretSettle is how long a container has to keep running before it
// counts; secretHealthy how long it may take to report healthy.
const (
	secretSettle  = 2 * time.Second
	secretHealthy = 5 * time.Minute
)

// redeployForSecret deploys a Stack or container again, inside a rotation's
// execution, so that it gets the value now in Shared Configuration, and
// waits until what was running runs and is healthy. It reports false for
// one that is not running, which gets the value when it is next deployed.
func redeployForSecret(queue *jobs.Module, stackModule *stacks.Module, containerModule *containers.Module) func(ctx context.Context, u secrets.Usage, out io.Writer) (bool, error) {
	return func(ctx context.Context, u secrets.Usage, out io.Writer) (bool, error) {
		rows, err := containerModule.ListLive(ctx, u.ServerID)
		if err != nil {
			return false, errors.New("the Server did not answer")
		}
		running := []string{}
		for _, row := range rows {
			names, _ := row["Names"].([]any)
			labels, _ := row["Labels"].(map[string]any)
			if row["State"] != "running" || len(names) == 0 {
				continue
			}
			name := strings.TrimPrefix(fmt.Sprint(names[0]), "/")
			if u.Kind == "container" && name == u.Name || u.Kind == "stack" && labels["com.docker.compose.project"] == u.Name {
				running = append(running, name)
			}
		}
		if len(running) == 0 {
			return false, nil
		}
		var p jobs.Prepared
		for deadline := time.Now().Add(5 * time.Minute); ; {
			if u.Kind == "stack" {
				p, err = stackModule.PrepareRedeploy(ctx, u.Ref, nil)
			} else {
				p, err = containerModule.PrepareRedeploy(ctx, u.ServerID, u.Name, false)
			}
			if errors.Is(err, containers.ErrUnconfirmed) {
				// Anybody on the Server can make such a container, so it must
				// not keep a rotation from running.
				fmt.Fprintf(out, "%s on %s was not deployed again and keeps the old value, if it has it: %s\n", u.Name, u.Server, err)
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if err = queue.Lease(ctx, p.Resource); err == nil {
				break
			}
			if !errors.Is(err, jobs.ErrBusy) || time.Now().After(deadline) {
				return false, errors.New("another execution is using it")
			}
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		defer queue.Release(ctx, p.Resource)
		if err = queue.RunNow(ctx, p, out); err != nil {
			return true, err
		}
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-time.After(secretSettle):
		}
		for _, name := range running {
			if err = containerModule.WaitRunning(ctx, u.ServerID, name, secretHealthy); err != nil {
				return true, err
			}
		}
		return true, nil
	}
}
