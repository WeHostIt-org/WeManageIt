package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/sharedvalues"
)

// CheckAgentCompose is the check an agent with -docker-restricted runs on
// an inline Compose task before Compose reads anything: the definition and
// a bundle's files, with its Stack environment and bound variables
// (variables win, as in the run). Compose files from the host are refused:
// they are outside anything the agent can check. The agent then also
// checks the configuration Compose resolves (stacks.checkResolved).
func CheckAgentCompose(definition string, opts *ExecutionOptions) error {
	files := []string{definition}
	values := map[string]string{}
	if opts != nil {
		c := opts.Configuration
		if len(c.HostFiles) > 0 || c.Source == "host" {
			return &environments.Restricted{Environment: environments.AgentRestrictedName, What: "Compose files from the host", Reasons: []string{"Compose files from the host"}}
		}
		for _, f := range c.Files {
			files = append(files, f.Content)
		}
		values = parseEnv(c.EnvFile)
		for k, v := range opts.Variables {
			values[k] = v
		}
	}
	return environments.AgentRestricted.CheckCompose(environments.AgentRestrictedName, files, values)
}

// maxCheckedContainers bounds the containers one report inspects.
const maxCheckedContainers = 500

// RestrictionFindings lists what an agent with -docker-restricted would
// refuse on the server environmentID: its containers and Swarm services,
// were they created again, and its Stacks, were they deployed again. It
// asks the server's Docker engine (through its agent) and reads the Stacks
// Core keeps. A Git Stack is checked with the configuration Compose
// rendered at its last deploy; one without is reported as unchecked.
func (m *Module) RestrictionFindings(ctx context.Context, environmentID string) (environments.RestrictionFindings, error) {
	out := environments.RestrictionFindings{Containers: []environments.Finding{}, Services: []environments.Finding{}, Stacks: []environments.Finding{}}
	e, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return out, err
	}
	engine, err := containers.NewEngine(ctx, e, tls, m.Environments.AgentTransport)
	if err != nil {
		return out, err
	}
	defer engine.Close()
	policy, name := environments.AgentRestricted, environments.AgentRestrictedName

	b, err := engine.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil {
		return out, err
	}
	var list []Container
	if err = json.Unmarshal(b, &list); err != nil {
		return out, errors.New("Invalid container list from Docker")
	}
	if len(list) > maxCheckedContainers {
		list = list[:maxCheckedContainers]
	}
	for _, c := range list {
		inspect, err := engine.Call(ctx, "GET", "/containers/"+url.PathEscape(c.ID)+"/json", nil)
		if err != nil {
			// Removed since it was listed.
			continue
		}
		out.CheckedContainers++
		if err := policy.CheckInspected(name, inspect); err != nil {
			out.Containers = append(out.Containers, environments.Finding{ID: c.ID, Name: strings.TrimPrefix(strings.Join(c.Names, ","), "/"), Detail: c.Image, Reasons: environments.Reasons(err)})
		}
	}

	// Only a Swarm manager lists services; other engines answer with an
	// error, which means there are none to check.
	if b, err := engine.Call(ctx, "GET", "/services", nil); err == nil {
		var services []struct {
			ID   string
			Spec struct {
				Name string
			}
		}
		var specs []struct{ Spec json.RawMessage }
		if json.Unmarshal(b, &services) == nil && json.Unmarshal(b, &specs) == nil && len(specs) == len(services) {
			for i, s := range services {
				out.CheckedServices++
				var spec any
				_ = json.Unmarshal(specs[i].Spec, &spec)
				if err := policy.CheckService(name, spec); err != nil {
					out.Services = append(out.Services, environments.Finding{ID: s.ID, Name: s.Spec.Name, Reasons: environments.Reasons(err)})
				}
			}
		}
	}

	if m.DB == nil {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM stacks WHERE environment_id=$1 ORDER BY name`, environmentID)
	if err != nil {
		return out, err
	}
	type row struct{ id, name string }
	ids := []row{}
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.id, &r.name); err != nil {
			rows.Close()
			return out, err
		}
		ids = append(ids, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	for _, r := range ids {
		s, err := m.load(ctx, r.id)
		if err != nil {
			out.Stacks = append(out.Stacks, environments.Finding{ID: r.id, Name: r.name, Unchecked: "Its configuration could not be read"})
			continue
		}
		out.CheckedStacks++
		f := environments.Finding{ID: s.ID, Name: s.Name, Detail: stackSource(s.Configuration)}
		if s.Configuration.Source == "git" {
			f.Reasons, f.Unchecked = m.checkGitRestricted(ctx, s.ID, s.Name)
		} else {
			var opts *ExecutionOptions
			c := s.Configuration
			if c.Source != "" || len(c.Files) > 0 || len(c.HostFiles) > 0 || c.EnvFile != "" || len(c.Bindings) > 0 {
				// Only looked at here, and thrown away.
				values, err := m.resolve(sharedvalues.Checking(ctx), c)
				if err != nil {
					f.Unchecked = "Its Shared Values could not be read"
				}
				opts = &ExecutionOptions{Configuration: c, Variables: values}
			}
			if f.Unchecked == "" {
				f.Reasons = environments.Reasons(CheckAgentCompose(s.Definition, opts))
			}
		}
		if len(f.Reasons) > 0 || f.Unchecked != "" {
			out.Stacks = append(out.Stacks, f)
		}
	}
	return out, nil
}

// checkGitRestricted checks a Git Stack with the configuration Compose
// rendered at its last deploy, which has every file, include and extends
// applied (values masked, which the checks do not need).
func (m *Module) checkGitRestricted(ctx context.Context, stackID, project string) ([]string, string) {
	records, err := m.Deployments(ctx, stackID)
	if err != nil || len(records) == 0 {
		return nil, "Not deployed yet: it is checked when it is deployed"
	}
	if !records[0].Rendered || records[0].Config == "" {
		return nil, "Its last deploy kept no rendered configuration: it is checked when it is deployed again"
	}
	return m.checkGitRestrictedConfig(project, records[0].Config)
}

// checkGitRestrictedConfig checks a configuration Compose rendered (kept
// as YAML) for the Compose project project.
func (m *Module) checkGitRestrictedConfig(project, config string) ([]string, string) {
	var model any
	if err := yaml.Unmarshal([]byte(config), &model); err != nil {
		return nil, "Its rendered configuration could not be read"
	}
	raw, err := json.Marshal(model)
	if err != nil {
		return nil, "Its rendered configuration could not be read"
	}
	return environments.Reasons(environments.AgentRestricted.CheckResolved(environments.AgentRestrictedName, project, raw)), ""
}

// stackSource names where a Stack's Compose files come from.
func stackSource(c Configuration) string {
	switch c.Source {
	case "git":
		return "Git"
	case "host":
		return "Host Files"
	}
	return "Editor"
}
