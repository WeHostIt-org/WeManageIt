package containers

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	"wemanageit/internal/modules/jobs"
)

// Images lists an environment's local images with their registry digests.
func (m *Module) Images(ctx context.Context, environmentID string) ([]Image, error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return nil, err
	}
	defer e.Close()
	return images(ctx, e)
}

// PrepareUpdate prepares pulling a container's image again and replacing the
// container with its current configuration, for automatic image updates.
// The replacement keeps the usual revision check, so a container changed in
// the meantime is left alone.
func (m *Module) PrepareUpdate(ctx context.Context, environmentID, name string) (jobs.Prepared, error) {
	return m.PrepareRedeploy(ctx, environmentID, name, true)
}

// PrepareRedeploy recreates a container with its configuration, pulling
// its image first or using the image its reference names locally (as for
// rollbacks to a previous image).
func (m *Module) PrepareRedeploy(ctx context.Context, environmentID, name string, pull bool) (jobs.Prepared, error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return jobs.Prepared{}, errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return jobs.Prepared{}, err
	}
	defer e.Close()
	id, err := findContainer(ctx, e, name)
	if err != nil {
		return jobs.Prepared{}, err
	}
	if id == "" {
		return jobs.Prepared{}, errors.New("Container " + name + " no longer exists")
	}
	old, err := m.inspectBound(ctx, e, environmentID, id)
	if err != nil {
		return jobs.Prepared{}, err
	}
	if old.unconfirmed() != nil {
		return jobs.Prepared{}, ErrUnconfirmed
	}
	in, err := inputFromInspection(old)
	if err != nil {
		return jobs.Prepared{}, err
	}
	in, err = m.resolveInput(ctx, in)
	if err != nil {
		return jobs.Prepared{}, err
	}
	in.Pull = pull
	config, err := replacementConfig(old, in)
	if err != nil {
		return jobs.Prepared{}, err
	}
	pinBindings(in, config)
	payload := containerExecution{Input: in, Environment: env, TLS: tls, Config: config, Original: old, Revision: revision(old)}
	return jobs.Prepare("container.replace", containerResource(env.Endpoint), name+" · "+env.Name, payload)
}

// UsedImage is an image, under the name a container uses it by.
type UsedImage struct {
	ID, Reference string
	Digests       []string
	Labels        map[string]string
}

// ImagesInUse lists the images an environment's containers use, once per
// name.
func (m *Module) ImagesInUse(ctx context.Context, environmentID string) ([]UsedImage, error) {
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	defer e.Close()
	b, err := e.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil {
		return nil, err
	}
	var list []struct{ Image, ImageID string }
	if json.Unmarshal(b, &list) != nil {
		return nil, errors.New("Invalid engine response")
	}
	type name struct{ id, reference string }
	seen, read, out := map[name]bool{}, map[string]UsedImage{}, []UsedImage{}
	for _, c := range list {
		if c.ImageID == "" || seen[name{c.ImageID, c.Image}] {
			continue
		}
		seen[name{c.ImageID, c.Image}] = true
		image, ok := read[c.ImageID]
		if !ok {
			// An image removed since the list was made is left out.
			if image, err = inspectImage(ctx, e, c.ImageID); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			read[c.ImageID] = image
		}
		image.Reference = c.Image
		out = append(out, image)
	}
	return out, nil
}

// InspectImage reads an image an environment has by its reference or ID.
func (m *Module) InspectImage(ctx context.Context, environmentID, reference string) (UsedImage, error) {
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return UsedImage{}, err
	}
	defer e.Close()
	return inspectImage(ctx, e, reference)
}

func inspectImage(ctx context.Context, e *Engine, reference string) (UsedImage, error) {
	b, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(reference)+"/json", nil)
	if err != nil {
		return UsedImage{}, err
	}
	var i struct {
		ID          string `json:"Id"`
		RepoDigests []string
		Config      struct{ Labels map[string]string }
	}
	if json.Unmarshal(b, &i) != nil || i.ID == "" {
		return UsedImage{}, errors.New("Invalid image inspection")
	}
	if i.RepoDigests == nil {
		i.RepoDigests = []string{}
	}
	return UsedImage{ID: i.ID, Reference: reference, Digests: i.RepoDigests, Labels: i.Config.Labels}, nil
}
