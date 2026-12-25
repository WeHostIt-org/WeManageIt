package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"wemanageit/internal/modules/environments"
)

// ErrOtherContent reports that a container came up with other content than
// the rules checked: its tag moved in between.
var ErrOtherContent = errors.New("The image changed while it was checked, so the container was not started. Try again")

// check asks everything that may refuse a container before it is created,
// always in this order: readiness and the vulnerability gate (Gate), the
// deploy policies (Rules), then the supply chain rules (Admit). Each of them
// can refuse on its own and none stands in for another. It returns the ID of
// the content that was checked, when the supply chain rules hold to it.
func (m *Module) check(ctx context.Context, env environments.Environment, container, image string, config map[string]any, out io.Writer) (string, error) {
	if m.Gate != nil {
		if err := m.Gate(ctx, env, container, image, out); err != nil {
			return "", err
		}
	}
	if m.Rules != nil {
		if err := m.Rules(ctx, env, container, config, out); err != nil {
			return "", err
		}
	}
	return m.admit(ctx, env, container, image, out)
}

func (m *Module) admit(ctx context.Context, env environments.Environment, container, image string, out io.Writer) (string, error) {
	if m.Admit == nil {
		return "", nil
	}
	return m.Admit(ctx, env, container, image, out)
}

// Check asks the supply chain rules about an image that is on a Server, for modules that
// create a container themselves (moves). See Verify.
func (m *Module) Check(ctx context.Context, environmentID, container, image string, out io.Writer) (string, error) {
	if m.Admit == nil {
		return "", nil
	}
	env, _, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return "", errors.New("Environment unavailable")
	}
	return m.admit(ctx, env, container, image, out)
}

// verify holds a container that was created and not started yet to the
// content that was checked, and removes it when it has other content.
func verify(ctx context.Context, e *Engine, id, content string) error {
	if content == "" {
		return nil
	}
	made, err := inspectContainer(ctx, e, id)
	if err == nil && made.Image == content {
		return nil
	}
	keep := context.WithoutCancel(ctx)
	if _, gone := e.Call(keep, "DELETE", "/containers/"+id+"?force=true&v=false", nil); gone != nil {
		return fmt.Errorf("%w. It was not removed: %v", ErrOtherContent, gone)
	}
	if err != nil {
		return err
	}
	return ErrOtherContent
}

// createVerified creates a container that has the content that was checked.
func createVerified(ctx context.Context, e *Engine, name string, config map[string]any, content string) (string, error) {
	id, err := createOnEngine(ctx, e, name, config)
	if err != nil {
		return "", err
	}
	return id, verify(ctx, e, id, content)
}

// ProjectContainer is a container of a Compose project: the name its image
// was given by, and the image's ID.
type ProjectContainer struct{ ID, Reference, ImageID string }

// ProjectContainers lists a Compose project's containers, stopped ones too.
func (m *Module) ProjectContainers(ctx context.Context, environmentID, project string) ([]ProjectContainer, error) {
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	defer e.Close()
	return projectContainers(ctx, e, project, nil)
}

func projectContainers(ctx context.Context, e *Engine, project string, skip map[string]bool) ([]ProjectContainer, error) {
	filter, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + project}})
	b, err := e.Call(ctx, "GET", "/containers/json?all=true&filters="+url.QueryEscape(string(filter)), nil)
	if err != nil {
		return nil, err
	}
	var found []struct {
		ID     string `json:"Id"`
		Labels map[string]string
	}
	if json.Unmarshal(b, &found) != nil {
		return nil, errors.New("Invalid container list")
	}
	list := []ProjectContainer{}
	for _, c := range found {
		if skip[c.ID] || c.Labels["com.docker.compose.project"] != project || !containerID.MatchString(c.ID) {
			continue
		}
		// The list names an image by its ID once its tag has moved, so the
		// name comes from the container itself.
		in, err := inspectContainer(ctx, e, c.ID)
		if err != nil {
			return nil, err
		}
		list = append(list, ProjectContainer{ID: c.ID, Reference: stringValue(in.Config["Image"]), ImageID: in.Image})
	}
	return list, nil
}

// HoldProject compares the containers a Compose run made (those not in
// before) with the content that was checked, by the image's name, and stops
// every one that has other content.
func (m *Module) HoldProject(ctx context.Context, environmentID, project string, before []ProjectContainer, content map[string]string, out io.Writer) error {
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	old := map[string]bool{}
	for _, c := range before {
		old[c.ID] = true
	}
	list, err := projectContainers(ctx, e, project, old)
	if err != nil {
		return fmt.Errorf("the new containers could not be compared with the images that were checked: %w", err)
	}
	wrong := []string{}
	for _, c := range list {
		if want := content[c.Reference]; want == "" || want == c.ImageID {
			continue
		}
		wrong = append(wrong, c.Reference)
		if _, err = e.Call(context.WithoutCancel(ctx), "POST", "/containers/"+c.ID+"/stop?t=10", nil); err != nil {
			fmt.Fprintf(out, "Could not stop %s: %v\n", c.ID, err)
		}
	}
	if len(wrong) > 0 {
		return errors.New("Stopped: the content of " + strings.Join(wrong, ", ") + " changed after it was checked. Deploy again")
	}
	return nil
}
