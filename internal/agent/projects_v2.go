package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/stacks"
)

// composeTreeV2 runs a Git Stack: the commit's files go to the -projects
// directory as for composeTree, and Compose runs with the Stack's settings.
func (c *Client) composeTreeV2(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	if c.config.Projects == "" {
		return errors.New("Git Stacks are not enabled on this server. Restart the agent with -projects set to a directory, such as /var/lib/wemanageit-agent/projects")
	}
	var body agentprotocol.ComposeTreeV2
	if !task.Artifact || len(task.Body) > 2<<20 || json.Unmarshal(task.Body, &body) != nil || !projectName(task.Project) {
		return errors.New("Invalid Compose task")
	}
	archive, err := c.download(ctx, task.ID)
	if err != nil {
		return err
	}
	defer archive.Close()
	file, err := os.CreateTemp("", "wmi-project-*.tar")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = io.Copy(file, archive)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	m := &stacks.Module{ProjectsDir: c.config.Projects}
	return m.ExecuteAgentGit(ctx, task.Action, task.Project, body.File, body.Commit, file.Name(), body.Options, environments.Environment{Endpoint: "unix://" + c.config.Socket}, out)
}
