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

// composeTree runs Compose for a commit deployed with its repository's files,
// kept in the -projects directory so relative paths resolve and bind mounts
// outlive the run.
func (c *Client) composeTree(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	if c.config.Projects == "" {
		return errors.New("Repository files are not enabled on this server. Restart the agent with -projects set to a directory, such as /var/lib/wemanageit-agent/projects")
	}
	var body agentprotocol.ComposeTree
	if !task.Artifact || json.Unmarshal(task.Body, &body) != nil || !projectName(task.Project) {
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
	env := environments.Environment{Endpoint: "unix://" + c.config.Socket}
	if len(body.Security) > 0 && json.Unmarshal(body.Security, &env.Security) != nil {
		return errors.New("Invalid environment restrictions")
	}
	m := &stacks.Module{ProjectsDir: c.config.Projects, ConfineFiles: c.config.DockerRestricted}
	return m.ExecuteAgentTree(ctx, task.Action, task.Project, body.File, body.Commit, file.Name(), body.DockerConfig, c.restrictProject(env), out)
}

// restrictProject adds, under -docker-restricted, the checks the agent
// runs for inline Compose definitions to a project deployed from its
// repository's files: stacks checks the configuration Compose resolves from
// the extracted files (every --file, include and extends, with the env
// files) before anything runs, and refuses one it cannot render. With
// Module.ConfineFiles, none of those files may lie outside the project.
func (c *Client) restrictProject(env environments.Environment) environments.Environment {
	if c.config.DockerRestricted {
		env.Security = env.Security.Union(strictDocker)
		env.Name = restrictedServer
	}
	return env
}

// projectName accepts Compose project names as Core validates them.
func projectName(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for i, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || i > 0 && (r == '_' || r == '-')) {
			return false
		}
	}
	return true
}
