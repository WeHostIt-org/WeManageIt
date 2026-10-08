package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/imagebuild"
)

// build runs an image build on this server: in the source archive Core
// sends, or in a context already on the server.
func (c *Client) build(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	if !c.config.Builds {
		return errors.New("Image builds are not enabled on this server. Restart the agent with -builds")
	}
	var body agentprotocol.Build
	var spec imagebuild.Spec
	if json.Unmarshal(task.Body, &body) != nil || json.Unmarshal(body.Spec, &spec) != nil {
		return errors.New("Invalid build")
	}
	if spec.HostContext == task.Artifact {
		return errors.New("Invalid build source")
	}
	home, err := os.MkdirTemp("", "wmi-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	if len(body.DockerConfig) > 0 {
		if len(body.DockerConfig) > 256<<10 || !json.Valid(body.DockerConfig) {
			return errors.New("Invalid registry credentials")
		}
		if err = os.WriteFile(filepath.Join(home, "config.json"), body.DockerConfig, 0600); err != nil {
			return err
		}
	}
	source := ""
	if task.Artifact {
		archive, err := c.download(ctx, task.ID)
		if err != nil {
			return err
		}
		defer archive.Close()
		source = filepath.Join(home, "source")
		if err = os.Mkdir(source, 0700); err != nil {
			return err
		}
		if err = imagebuild.Extract(source, archive); err != nil {
			return err
		}
	}
	env := append(imagebuild.BaseEnv(home), "DOCKER_HOST=unix://"+c.config.Socket)
	return imagebuild.Run(ctx, spec, source, env, c.buildCommand, out)
}
