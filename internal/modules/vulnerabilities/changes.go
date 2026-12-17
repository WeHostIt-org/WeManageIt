package vulnerabilities

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// PlanChange is one change an update-image step makes on a server:
//   - container: recreate a container with the new image;
//   - stack-pull: redeploy a saved stack's services with a fresh pull (the
//     same tag, rebuilt);
//   - stack: change services' images in a saved stack's Compose file, then
//     redeploy them;
//   - git: propose the same change to the repository that owns the stack,
//     as a merge request;
//   - app: run the update step of the plugin that manages the app;
//   - plugin: update the plugin that runs the image from its catalog;
//   - manual: what a person has to do, because WeManageIt cannot.
type PlanChange struct {
	Kind           string            `json:"kind"`
	EnvironmentID  string            `json:"environmentId"`
	Target         string            `json:"target"`
	StackID        string            `json:"stackId,omitempty"`
	Services       []string          `json:"services,omitempty"`
	Images         map[string]string `json:"images,omitempty"`
	Repository     string            `json:"repository,omitempty"`
	RepositoryName string            `json:"repositoryName,omitempty"`
	Path           string            `json:"path,omitempty"`
	Detail         string            `json:"detail"`
}

// rewrite changes services' images in a Compose file. A service whose
// image comes from a variable, or that cannot be changed, is a problem
// for a person.
func rewrite(definition string, images map[string]string) (string, []string) {
	problems := []string{}
	services := make([]string, 0, len(images))
	for s := range images {
		services = append(services, s)
	}
	sort.Strings(services)
	for _, service := range services {
		out, edit, err := setComposeImage(definition, service, images[service])
		switch {
		case err != nil:
			problems = append(problems, err.Error())
		case edit.Variable != "":
			problems = append(problems, fmt.Sprintf("set %s to %s, which service %s takes its image from", edit.Variable, edit.Value, service))
		default:
			definition = out
		}
	}
	return definition, problems
}

// stackChange is how services' images in a Compose project change: in the
// saved stack, through the repository that owns it, or by a person.
func (m *Module) stackChange(ctx context.Context, environmentID, project string, images map[string]string) PlanChange {
	c := PlanChange{Kind: "manual", EnvironmentID: environmentID, Target: project, Images: images}
	for s := range images {
		c.Services = append(c.Services, s)
	}
	sort.Strings(c.Services)
	describe := func() string {
		parts := []string{}
		for _, s := range c.Services {
			parts = append(parts, s+" → "+images[s])
		}
		return strings.Join(parts, ", ")
	}
	if m.Stack == nil {
		c.Detail = fmt.Sprintf("Change %s where %s is defined", describe(), project)
		return c
	}
	sf, err := m.Stack(ctx, environmentID, project)
	switch {
	case err != nil:
		c.Detail = fmt.Sprintf("%s is not a saved stack, so %s cannot change it: change %s where it is defined", project, product(), describe())
		return c
	case sf.HostFiles:
		c.Detail = fmt.Sprintf("%s uses files on the server: change %s there", project, describe())
		return c
	case sf.Owner != nil && sf.Owner.Kind == "repository":
		c.Kind, c.Repository, c.RepositoryName, c.Path = "git", sf.Owner.RepositoryID, sf.Owner.Repository, sf.Owner.Path
		c.Detail = fmt.Sprintf("Open a merge request in %s changing %s: %s", sf.Owner.Repository, sf.Owner.Path, describe())
		if m.ReadGitFile != nil {
			if body, err := m.ReadGitFile(ctx, c.Repository, c.Path); err != nil {
				c.Detail += " (it could not be read now: " + err.Error() + ")"
			} else if _, problems := rewrite(string(body), images); len(problems) > 0 {
				c.Kind, c.Detail = "manual", fmt.Sprintf("In %s, %s: %s", sf.Owner.Repository, sf.Owner.Path, strings.Join(problems, "; "))
			}
		}
		return c
	case sf.Owner != nil:
		c.Detail = fmt.Sprintf("%s comes from the Resource Sync %s in %s: change %s there", project, sf.Owner.Name, sf.Owner.Repository, describe())
		return c
	}
	if _, problems := rewrite(sf.Definition, images); len(problems) > 0 {
		c.Detail = fmt.Sprintf("In the stack %s, %s", project, strings.Join(problems, "; "))
		return c
	}
	c.Kind, c.StackID = "stack", sf.ID
	c.Detail = fmt.Sprintf("Change the stack %s's Compose file (%s), then redeploy those services", project, describe())
	return c
}

// planChanges says what updating to a candidate changes on each server it
// was checked on.
func (m *Module) planChanges(ctx context.Context, u bestUpdate) []PlanChange {
	out := []PlanChange{}
	index := map[string]int{}
	add := func(c PlanChange) {
		key := c.Kind + "\x00" + c.EnvironmentID + "\x00" + c.Target
		if i, ok := index[key]; ok {
			for s, ref := range c.Images {
				if out[i].Images == nil {
					out[i].Images = map[string]string{}
				}
				out[i].Images[s] = ref
			}
			for _, s := range c.Services {
				if !containsString(out[i].Services, s) {
					out[i].Services = append(out[i].Services, s)
				}
			}
			return
		}
		index[key] = len(out)
		out = append(out, c)
	}
	for _, row := range u.rows {
		env := row.EnvironmentID
		switch {
		case u.app != nil && u.app.Update:
			add(PlanChange{Kind: "app", EnvironmentID: env, Target: u.app.Project, Detail: fmt.Sprintf("Run %s's update of %s to %s", u.app.PluginName, u.app.Label, u.app.Version)})
		case u.app != nil:
			// The whole release, not only the vulnerable services.
			images := map[string]string{}
			if sf, err := m.stackFile(ctx, env, u.app.Project); err == nil {
				for s, ref := range u.app.Images {
					if _, _, err := setComposeImage(sf, s, ref); err == nil {
						images[s] = ref
					}
				}
			}
			for _, c := range row.Detail.Containers {
				if ref := u.app.Images[c.Service]; ref != "" {
					images[c.Service] = ref
				}
			}
			c := m.stackChange(ctx, env, u.app.Project, images)
			if c.Kind == "manual" {
				c.Detail = fmt.Sprintf("Update %s to %s with its own update path (%s)", u.app.Label, u.app.Version, c.Detail)
			}
			add(c)
		case u.plugin != nil:
			add(PlanChange{Kind: "plugin", EnvironmentID: env, Target: u.plugin.Name, Detail: fmt.Sprintf("Update the %s plugin from %s to %s from its catalog", u.plugin.Name, u.plugin.Current, u.plugin.Version)})
		default:
			for _, ct := range row.Detail.Containers {
				switch {
				case ct.Project == "":
					add(PlanChange{Kind: "container", EnvironmentID: env, Target: ct.Name, Detail: "Recreate " + ct.Name + " with " + u.reference})
				case u.source == "image-digest":
					c := PlanChange{Kind: "stack-pull", EnvironmentID: env, Target: ct.Project, Services: []string{ct.Service}, Detail: "Redeploy " + ct.Project + "'s services with a fresh pull of " + u.reference}
					if m.Stack != nil {
						if sf, err := m.Stack(ctx, env, ct.Project); err == nil {
							c.StackID = sf.ID
						}
					}
					if c.StackID == "" {
						c.Kind, c.Detail = "manual", ct.Project+" is not a saved stack: pull "+u.reference+" and recreate its "+ct.Service+" service"
					}
					add(c)
				default:
					add(m.stackChange(ctx, env, ct.Project, map[string]string{ct.Service: u.reference}))
				}
			}
		}
	}
	return out
}

func (m *Module) stackFile(ctx context.Context, environmentID, project string) (string, error) {
	if m.Stack == nil {
		return "", errors.New("Stacks are unavailable")
	}
	sf, err := m.Stack(ctx, environmentID, project)
	return sf.Definition, err
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// stackBackup is a saved stack's Compose file before a step changed it.
type stackBackup struct {
	id, definition string
	version        int
	services       []string
}

// changeState is what applying a step's changes on a server did, to go
// back from.
type changeState struct {
	replaced []replacement
	stacks   []stackBackup
	pulled   []Target
	// ran are app updates and plugin updates, which are not undone
	// automatically.
	ran      []string
	proposed []GitChange
	changed  bool
}

// applyChanges makes a step's changes on one server.
func (m *Module) applyChanges(ctx context.Context, run Run, step int, item PlanItem, env environments.Environment, actor platform.User, out io.Writer) (*changeState, error) {
	st := &changeState{}
	for _, c := range item.Changes {
		if c.EnvironmentID != env.ID {
			continue
		}
		fmt.Fprintf(out, "  %s\n", c.Detail)
		switch c.Kind {
		case "manual":
			return st, errors.New("A person has to do this: " + c.Detail)
		case "container":
			if m.ReplaceImage == nil {
				return st, errors.New("Redeploys are unavailable")
			}
			var r replacement
			var err error
			r.name = c.Target
			r.backup, r.previous, err = m.ReplaceImage(ctx, env.ID, c.Target, item.FixedImage, true, out)
			if err == nil || r.previous != "" {
				st.replaced = append(st.replaced, r)
				st.changed = true
			}
			if err != nil {
				return st, fmt.Errorf("Updating %s failed: %w", c.Target, err)
			}
		case "stack-pull":
			t := Target{Kind: "stack", Name: c.Target, StackID: c.StackID, Services: c.Services}
			st.pulled, st.changed = append(st.pulled, t), true
			w, done := pullOutput(ctx, out)
			err := m.Redeploy(ctx, env, t, true, w)
			done()
			if err != nil {
				return st, fmt.Errorf("Redeploying %s failed: %w", c.Target, err)
			}
		case "stack":
			sf, err := m.Stack(ctx, env.ID, c.Target)
			if err != nil || sf.ID != c.StackID {
				return st, fmt.Errorf("The stack %s is gone or was replaced", c.Target)
			}
			if sf.Owner != nil {
				return st, fmt.Errorf("Git owns the stack %s now; make the plan again", c.Target)
			}
			definition, problems := rewrite(sf.Definition, c.Images)
			if len(problems) > 0 {
				return st, fmt.Errorf("The stack %s changed: %s", c.Target, strings.Join(problems, "; "))
			}
			if err = m.SaveStack(ctx, sf.ID, sf.Version, definition, actor); err != nil {
				return st, fmt.Errorf("Saving %s failed: %w", c.Target, err)
			}
			st.stacks, st.changed = append(st.stacks, stackBackup{sf.ID, sf.Definition, sf.Version + 1, c.Services}), true
			w, done := pullOutput(ctx, out)
			err = m.Redeploy(ctx, env, Target{Kind: "stack", Name: c.Target, StackID: sf.ID, Services: c.Services}, true, w)
			done()
			if err != nil {
				return st, fmt.Errorf("Redeploying %s failed: %w", c.Target, err)
			}
		case "git":
			if m.ReadGitFile == nil || m.ProposeGit == nil {
				return st, errors.New("Git is unavailable")
			}
			body, err := m.ReadGitFile(ctx, c.Repository, c.Path)
			if err != nil {
				return st, fmt.Errorf("Reading %s from %s failed: %w", c.Path, c.RepositoryName, err)
			}
			definition, problems := rewrite(string(body), c.Images)
			if len(problems) > 0 {
				return st, fmt.Errorf("%s in %s changed: %s", c.Path, c.RepositoryName, strings.Join(problems, "; "))
			}
			advisories := []string{}
			for _, f := range item.Findings {
				if !containsString(advisories, f.Advisory) {
					advisories = append(advisories, f.Advisory)
				}
			}
			title := "Update " + c.Target + " to fix " + strings.Join(advisories[:min(len(advisories), 3)], ", ")
			if len(advisories) > 3 {
				title += fmt.Sprintf(" and %d more", len(advisories)-3)
			}
			description := fmt.Sprintf("WeManageIt remediation run %s, step %d.\n\n%s\n\nThe new images were pulled and scanned and no longer have: %s.\n\nThe findings are verified once this is merged, applied and scanned.",
				run.ID[:8], step+1, c.Detail, strings.Join(advisories, ", "))
			change, err := m.ProposeGit(ctx, c.Repository, fmt.Sprintf("wmi/patch/%s-%d", run.ID[:8], step+1), map[string][]byte{c.Path: []byte(definition)}, title, description)
			if err != nil {
				return st, fmt.Errorf("Proposing the change to %s failed: %w", c.RepositoryName, err)
			}
			if change.Request {
				fmt.Fprintf(out, "  Opened %s.\n", change.URL)
			} else {
				fmt.Fprintf(out, "  Pushed %s; %s Open the request at %s.\n", change.Branch, change.Note, change.URL)
			}
			st.proposed = append(st.proposed, change)
		case "app", "plugin":
			if m.Apps == nil {
				return st, errors.New("Plugins are unavailable")
			}
			var err error
			if c.Kind == "app" {
				p, perr := m.Apps.PrepareAppUpdate(ctx, AppSpec{Plugin: item.App.Plugin, PluginName: item.App.PluginName, Connection: item.App.Connection, ID: item.App.App, Label: item.App.Label, Update: true}, env.ID, item.App.Project, item.App.Version)
				if err = perr; err == nil {
					err = m.Jobs.RunNow(ctx, p, out)
				}
			} else {
				p, perr := m.Apps.PrepareCatalogUpdate(ctx, item.Plugin.Plugin, item.Plugin.Source, item.Plugin.Version, item.Plugin.Digest, actor.Username)
				if err = perr; err == nil {
					err = m.Jobs.RunNow(ctx, p, out)
				}
			}
			st.ran, st.changed = append(st.ran, c.Detail), true
			if err != nil {
				return st, fmt.Errorf("%s failed: %w", c.Detail, err)
			}
		}
	}
	return st, nil
}

// rollbackChanges undoes a step's changes on a server: containers and
// stacks go back to the images that ran before, without pulling. App and
// plugin updates are not undone; the result says to restore them.
func (m *Module) rollbackChanges(ctx context.Context, e *containers.Engine, env environments.Environment, st *changeState, before []ContainerState, actor platform.User, out io.Writer) string {
	ctx, cancel := detached(ctx)
	defer cancel()
	if len(st.ran) > 0 && len(st.stacks) == 0 && len(st.replaced) == 0 && len(st.pulled) == 0 {
		return "Not rolled back: " + strings.Join(st.ran, ", ") + " is not undone automatically; restore from the step's backup"
	}
	for _, s := range st.stacks {
		if err := m.SaveStack(ctx, s.id, s.version, s.definition, actor); err != nil {
			return "Rollback failed: restoring the stack's Compose file: " + err.Error()
		}
		st.pulled = append(st.pulled, Target{Kind: "stack", StackID: s.id, Services: s.services, Name: s.id})
	}
	result := m.rollbackReplaced(ctx, e, env, st.pulled, st.replaced, before, out)
	if len(st.ran) > 0 && strings.HasPrefix(result, "Restored") {
		result += "; " + strings.Join(st.ran, ", ") + " is not undone automatically: restore it from the step's backup"
	}
	return result
}
