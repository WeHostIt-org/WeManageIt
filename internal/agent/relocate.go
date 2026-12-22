package agent

import (
	"context"
	"encoding/json"
	"errors"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/stacks"
)

// relocateStack runs one step of Relocate Stack: it moves a Stack from the
// directory another tool kept it in to the -projects directory. Under
// -docker-restricted only a directory below WMI_STACK_DIRS is copied.
func (c *Client) relocateStack(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	var in agentprotocol.RelocateRequest
	if len(task.Body) > 4<<20 || json.Unmarshal(task.Body, &in) != nil {
		return errors.New("Invalid request to relocate a Stack")
	}
	// An agent's projects belong to its own Server: no per-Server subdirectory.
	in.EnvironmentID = ""
	m := &stacks.Module{ProjectsDir: c.config.Projects, StackDirs: c.config.StackDirs, ConfineFiles: c.config.DockerRestricted}
	env := c.restrictProject(environments.Environment{Endpoint: "unix://" + c.config.Socket})
	preview, err := m.Relocate(ctx, task.Action, in, env, out)
	if err != nil || preview == nil {
		return err
	}
	body, err := json.Marshal(preview)
	if err != nil {
		return err
	}
	out.header.Set("Content-Type", "application/json")
	_, err = out.Write(body)
	return err
}
