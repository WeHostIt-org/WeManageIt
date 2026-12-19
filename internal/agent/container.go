package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/selfupgrade"
)

// inContainerHint reports the files Docker and Podman put in a
// container's root; tests replace it.
var inContainerHint = func() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}

// identifyContainer tells Core, with every request, which container this
// agent runs in and its image, so an administrator can upgrade an agent on
// :latest from Core. It stays unreported when the engine cannot say.
func (c *Client) identifyContainer() {
	if c.config.Kubernetes {
		return
	}
	id := selfupgrade.OwnContainer()
	c.inContainer = id != "" || inContainerHint()
	if id == "" {
		agentprotocol.SetInfo(&agentprotocol.Container, "none")
		agentprotocol.SetInfo(&agentprotocol.Image, "")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://docker/containers/"+id+"/json", nil)
	if err != nil {
		return
	}
	res, err := c.docker.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	var in struct {
		Name   string
		Config struct{ Image string }
	}
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&in) != nil {
		return
	}
	agentprotocol.SetInfo(&agentprotocol.Container, id)
	agentprotocol.SetInfo(&agentprotocol.Image, in.Config.Image)
	c.ownName = strings.TrimPrefix(in.Name, "/")
}
