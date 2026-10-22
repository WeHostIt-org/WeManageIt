package containers

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// State is a container's image, whether it runs, its health (empty without
// a health check; missing when the container is gone) and how many volumes
// and bind mounts it can write data to.
type State struct {
	Name       string `json:"name"`
	Image      string `json:"image"`
	ImageID    string `json:"imageId"`
	Running    bool   `json:"running"`
	Health     string `json:"health"`
	DataMounts int    `json:"dataMounts"`
}

// States inspects an environment's containers by name.
func (m *Module) States(ctx context.Context, environmentID string, names []string) ([]State, error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return nil, err
	}
	defer e.Close()
	out := []State{}
	for _, name := range names {
		s := State{Name: name}
		b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil)
		var c struct {
			Image  string
			Config struct{ Image string }
			State  struct {
				Running bool
				Health  *struct{ Status string }
			}
			Mounts []struct {
				Type, Destination string
				RW                bool
			}
		}
		if err == nil && json.Unmarshal(b, &c) == nil {
			s.ImageID, s.Image, s.Running = c.Image, c.Config.Image, c.State.Running
			if c.State.Health != nil {
				s.Health = c.State.Health.Status
			}
			for _, mt := range c.Mounts {
				if (mt.Type == "volume" || mt.Type == "bind") && mt.RW && mt.Destination != "/var/run/docker.sock" {
					s.DataMounts++
				}
			}
		} else {
			s.Health = "missing"
		}
		out = append(out, s)
	}
	return out, nil
}

// ComposeService reports the Compose project and service a container
// belongs to; both are empty for a standalone container.
func (m *Module) ComposeService(ctx context.Context, environmentID, name string) (project, service string, err error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return "", "", errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return "", "", err
	}
	defer e.Close()
	b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil)
	if err != nil {
		return "", "", err
	}
	var c struct {
		Config struct{ Labels map[string]string }
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return "", "", errors.New("Invalid container inspection")
	}
	return c.Config.Labels["com.docker.compose.project"], c.Config.Labels["com.docker.compose.service"], nil
}

// TagImage tags a local image (by ID) with a reference again, as before a
// rollback to it.
func (m *Module) TagImage(ctx context.Context, environmentID, imageID, reference string) error {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	repo, tag := reference, "latest"
	if i := strings.LastIndex(reference, ":"); i > strings.LastIndex(reference, "/") {
		repo, tag = reference[:i], reference[i+1:]
	}
	_, err = e.Call(ctx, "POST", "/images/"+url.PathEscape(imageID)+"/tag?repo="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag), nil)
	return err
}
