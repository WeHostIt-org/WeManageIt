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
	var body agentprotocol.ComposeTreeV2
	if !task.Artifact || len(task.Body) > 2<<20 || json.Unmarshal(task.Body, &body) != nil || !projectName(task.Project) {
		return errors.New("Invalid Compose task")
	}
	// A Stack with a working directory needs WMI_STACK_DIRS, not -projects.
	var options struct {
		Configuration struct {
			WorkingDirectory string `json:"workingDirectory"`
		} `json:"configuration"`
	}
	_ = json.Unmarshal(body.Options, &options)
	if c.config.Projects == "" && options.Configuration.WorkingDirectory == "" {
		return errors.New(stacks.NoProjects)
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
	m := &stacks.Module{ProjectsDir: c.config.Projects, StackDirs: c.config.StackDirs, ConfineFiles: c.config.DockerRestricted}
	return m.ExecuteAgentGit(ctx, task.Action, task.Project, body.File, body.Commit, file.Name(), body.Options, c.restrictProject(environments.Environment{Endpoint: "unix://" + c.config.Socket}), out)
}
