package gitops

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/BurntSushi/toml"
	"sort"
	"strings"
	"unicode"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/stacks"
)

// Document is the TOML resource-sync format. Several files are merged in path order.
// Credentials are never declared here: repositories reference saved Git accounts by name.
type Document struct {
	Repositories []RepositoryResource `toml:"repository,omitempty"`
	Deployments  []DeploymentResource `toml:"deployment,omitempty"`
	Stacks       []StackResource      `toml:"stack,omitempty"`
	Blueprints   []BlueprintResource  `toml:"pangolin_blueprint,omitempty"`
}

// BlueprintResource is a Pangolin blueprint applied to a connection: its
// YAML inline or in a repository file. The blueprint owns the resources it
// declares; Pangolin creates and updates them by identifier.
type BlueprintResource struct {
	Name       string   `toml:"name"`
	Connection string   `toml:"connection"`
	Blueprint  string   `toml:"blueprint,multiline,omitempty"`
	File       string   `toml:"file,omitempty"`
	After      []string `toml:"after,omitempty"`
}
type RepositoryResource struct {
	Name        string `toml:"name"`
	URL         string `toml:"url"`
	Provider    string `toml:"provider"`
	Account     string `toml:"account,omitempty"`
	Branch      string `toml:"branch,omitempty"`
	Commit      string `toml:"commit,omitempty"`
	ComposePath string `toml:"compose_path,omitempty"`
	Environment string `toml:"environment,omitempty"`
	Project     string `toml:"project,omitempty"`
	Webhook     bool   `toml:"webhook,omitempty"`
	AutoDeploy  bool   `toml:"auto_deploy,omitempty"`
	// RepositoryFiles deploys with the commit's files.
	RepositoryFiles bool     `toml:"repository_files,omitempty"`
	After           []string `toml:"after,omitempty"`
}
type StackResource struct {
	Name        string `toml:"name"`
	Project     string `toml:"project,omitempty"`
	Environment string `toml:"environment,omitempty"`
	// Group deploys the stack to every Docker environment in an environment
	// or Edge group, instead of one environment.
	Group string `toml:"group,omitempty"`
	// ConfigDir holds per-group and per-device variables for group stacks:
	// groups/<group>.env and devices/<environment>.env in the sync's
	// repository, substituted into the Compose file.
	ConfigDir  string   `toml:"config_dir,omitempty"`
	Compose    string   `toml:"compose,multiline,omitempty"`
	File       string   `toml:"file,omitempty"`
	Repository string   `toml:"repository,omitempty"`
	Deploy     *bool    `toml:"deploy,omitempty"`
	After      []string `toml:"after,omitempty"`
}
type DeploymentResource struct {
	Name        string            `toml:"name"`
	Container   string            `toml:"container,omitempty"`
	Environment string            `toml:"environment"`
	Image       string            `toml:"image"`
	Restart     string            `toml:"restart,omitempty"`
	Network     string            `toml:"network,omitempty"`
	Env         []string          `toml:"env,omitempty"`
	Command     []string          `toml:"command,omitempty"`
	Labels      map[string]string `toml:"labels,omitempty"`
	Bindings    map[string]string `toml:"bindings,omitempty"`
	Ports       []PortResource    `toml:"ports,omitempty"`
	Mounts      []MountResource   `toml:"mounts,omitempty"`
	Start       *bool             `toml:"start,omitempty"`
	Pull        *bool             `toml:"pull,omitempty"`
	After       []string          `toml:"after,omitempty"`
}
type PortResource struct {
	Host      int    `toml:"host"`
	Container int    `toml:"container"`
	Protocol  string `toml:"protocol,omitempty"`
	Bind      string `toml:"bind,omitempty"`
}
type MountResource struct {
	Type     string `toml:"type,omitempty"`
	Source   string `toml:"source"`
	Target   string `toml:"target"`
	ReadOnly bool   `toml:"read_only,omitempty"`
}

const (
	maxFiles     = 64
	maxTotal     = 1024 * 1024
	maxResources = 200
)

// File is one fetched TOML document.
type File struct {
	Path    string
	Content string
}

// Parse strictly decodes and merges files. Unknown keys are errors, so typos never silently drop settings.
func Parse(files []File) (Document, error) {
	var out Document
	if len(files) > maxFiles {
		return out, fmt.Errorf("A resource sync reads at most %d TOML files", maxFiles)
	}
	total := 0
	seen := map[string]string{}
	for _, f := range files {
		total += len(f.Content)
		if total > maxTotal {
			return out, errors.New("Resource files exceed 1 MiB in total")
		}
		var doc Document
		meta, err := toml.Decode(f.Content, &doc)
		if err != nil {
			return out, fmt.Errorf("%s: %s", f.Path, strings.TrimSpace(err.Error()))
		}
		if undecoded := meta.Undecoded(); len(undecoded) > 0 {
			return out, fmt.Errorf("%s: unknown key %q", f.Path, undecoded[0].String())
		}
		for _, r := range doc.Repositories {
			if err = unique(seen, "repository", r.Name, f.Path); err != nil {
				return out, err
			}
		}
		for _, d := range doc.Deployments {
			if err = unique(seen, "deployment", d.Name, f.Path); err != nil {
				return out, err
			}
		}
		for _, s := range doc.Stacks {
			if err = unique(seen, "stack", s.Name, f.Path); err != nil {
				return out, err
			}
		}
		for _, b := range doc.Blueprints {
			if err = unique(seen, "pangolin_blueprint", b.Name, f.Path); err != nil {
				return out, err
			}
		}
		out.Repositories = append(out.Repositories, doc.Repositories...)
		out.Deployments = append(out.Deployments, doc.Deployments...)
		out.Stacks = append(out.Stacks, doc.Stacks...)
		out.Blueprints = append(out.Blueprints, doc.Blueprints...)
	}
	if len(seen) > maxResources {
		return out, fmt.Errorf("A resource sync manages at most %d resources", maxResources)
	}
	return out, out.validate()
}
func unique(seen map[string]string, kind, name, file string) error {
	if strings.TrimSpace(name) != name || name == "" || len(name) > 80 || strings.Contains(name, ":") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s: %s names need 1–80 characters without surrounding spaces, colons or control characters", file, kind)
	}
	if previous, ok := seen[kind+":"+name]; ok {
		return fmt.Errorf("%s: %s %q is already declared in %s", file, kind, name, previous)
	}
	seen[kind+":"+name] = file
	return nil
}
func (d Document) validate() error {
	for _, r := range d.Repositories {
		if r.URL == "" || r.Provider == "" {
			return fmt.Errorf("repository %q: url and provider are required", r.Name)
		}
	}
	for _, dep := range d.Deployments {
		if dep.Environment == "" {
			return fmt.Errorf("deployment %q: environment is required", dep.Name)
		}
		if _, err := containers.BuildConfig(dep.Input()); err != nil {
			return fmt.Errorf("deployment %q: %s", dep.Name, err)
		}
	}
	for _, s := range d.Stacks {
		if (s.Environment == "") == (s.Group == "") {
			return fmt.Errorf("stack %q: set exactly one of environment or group", s.Name)
		}
		if s.ConfigDir != "" && (s.Group == "" || strings.Contains(s.ConfigDir, "..") || strings.HasPrefix(s.ConfigDir, "/")) {
			return fmt.Errorf("stack %q: config_dir is a relative directory, for group stacks", s.Name)
		}
		if !stacks.ValidProject(s.ProjectName()) {
			return fmt.Errorf("stack %q: use a lowercase Compose project name, or set project", s.Name)
		}
		if (s.Compose == "") == (s.File == "") {
			return fmt.Errorf("stack %q: set exactly one of compose or file", s.Name)
		}
		if s.Repository != "" && s.File == "" {
			return fmt.Errorf("stack %q: a repository source requires file", s.Name)
		}
		if len(s.Compose) > 256*1024 {
			return fmt.Errorf("stack %q: inline Compose exceeds 256 KiB", s.Name)
		}
	}
	for _, b := range d.Blueprints {
		if b.Connection == "" {
			return fmt.Errorf("pangolin_blueprint %q: connection is required", b.Name)
		}
		if (b.Blueprint == "") == (b.File == "") {
			return fmt.Errorf("pangolin_blueprint %q: set exactly one of blueprint or file", b.Name)
		}
		if b.Blueprint != "" {
			if _, err := pangolin.ParseBlueprint(b.Blueprint); err != nil {
				return fmt.Errorf("pangolin_blueprint %q: %s", b.Name, err)
			}
		}
	}
	_, err := d.Order()
	return err
}

// ProjectName is the Compose project, defaulting to the resource name.
func (s StackResource) ProjectName() string {
	if s.Project != "" {
		return s.Project
	}
	return s.Name
}

// Input converts a deployment to the container editor's model with declarative defaults.
func (d DeploymentResource) Input() containers.CreateInput {
	in := containers.CreateInput{Name: d.Container, Image: d.Image, Restart: d.Restart, Network: d.Network, Env: d.Env, Bindings: d.Bindings, Command: d.Command, Labels: d.Labels, Start: d.Start == nil || *d.Start, Pull: d.Pull == nil || *d.Pull}
	if in.Name == "" {
		in.Name = d.Name
	}
	if in.Restart == "" {
		in.Restart = "unless-stopped"
	}
	for _, p := range d.Ports {
		port := containers.Port{Host: p.Host, Container: p.Container, Protocol: p.Protocol, Bind: p.Bind}
		if port.Protocol == "" {
			port.Protocol = "tcp"
		}
		if port.Bind == "" {
			port.Bind = "0.0.0.0"
		}
		in.Ports = append(in.Ports, port)
	}
	for _, m := range d.Mounts {
		mount := containers.Mount{Type: m.Type, Source: m.Source, Target: m.Target, ReadOnly: m.ReadOnly}
		if mount.Type == "" {
			mount.Type = "volume"
		}
		in.Mounts = append(in.Mounts, mount)
	}
	return in
}

// Node is one declared resource in apply order.
type Node struct {
	Kind  string
	Name  string
	After []string // resolved kind:name dependencies
	Index int      // position within its kind's list
}

func (n Node) ID() string { return n.Kind + ":" + n.Name }

// Order resolves `after` references plus implicit repository→stack edges and sorts
// dependencies first. Ties keep declaration order: repositories, deployments, stacks.
func (d Document) Order() ([]Node, error) {
	nodes := []Node{}
	byName := map[string][]string{}
	add := func(kind, name string, index int) {
		nodes = append(nodes, Node{Kind: kind, Name: name, Index: index})
		byName[name] = append(byName[name], kind+":"+name)
	}
	for i, r := range d.Repositories {
		add("repository", r.Name, i)
	}
	for i, dep := range d.Deployments {
		add("deployment", dep.Name, i)
	}
	for i, s := range d.Stacks {
		add("stack", s.Name, i)
	}
	for i, b := range d.Blueprints {
		add("pangolin_blueprint", b.Name, i)
	}
	exists := map[string]bool{}
	for _, n := range nodes {
		exists[n.ID()] = true
	}
	resolve := func(owner Node, ref string) (string, error) {
		if _, _, qualified := strings.Cut(ref, ":"); qualified {
			if !exists[ref] {
				return "", fmt.Errorf("%s: after references unknown resource %q", owner.ID(), ref)
			}
			return ref, nil
		}
		switch len(byName[ref]) {
		case 0:
			return "", fmt.Errorf("%s: after references unknown resource %q", owner.ID(), ref)
		case 1:
			return byName[ref][0], nil
		}
		return "", fmt.Errorf("%s: %q is ambiguous; use kind:name", owner.ID(), ref)
	}
	for i := range nodes {
		n := &nodes[i]
		var refs []string
		switch n.Kind {
		case "repository":
			refs = d.Repositories[n.Index].After
		case "deployment":
			refs = d.Deployments[n.Index].After
		case "pangolin_blueprint":
			refs = d.Blueprints[n.Index].After
		case "stack":
			s := d.Stacks[n.Index]
			refs = s.After
			if s.Repository != "" && exists["repository:"+s.Repository] {
				refs = append(append([]string{}, refs...), "repository:"+s.Repository)
			}
		}
		set := map[string]bool{}
		for _, ref := range refs {
			id, err := resolve(*n, ref)
			if err != nil {
				return nil, err
			}
			if id == n.ID() {
				return nil, fmt.Errorf("%s cannot run after itself", n.ID())
			}
			if !set[id] {
				set[id] = true
				n.After = append(n.After, id)
			}
		}
		sort.Strings(n.After)
	}
	done := map[string]bool{}
	out := make([]Node, 0, len(nodes))
	for len(out) < len(nodes) {
		progressed := false
		for _, n := range nodes {
			if done[n.ID()] {
				continue
			}
			ready := true
			for _, dep := range n.After {
				ready = ready && done[dep]
			}
			if ready {
				done[n.ID()] = true
				out = append(out, n)
				progressed = true
				break // rescan so earlier declarations keep priority
			}
		}
		if !progressed {
			cycle := []string{}
			for _, n := range nodes {
				if !done[n.ID()] {
					cycle = append(cycle, n.ID())
				}
			}
			return nil, fmt.Errorf("after creates a dependency cycle among %s", strings.Join(cycle, ", "))
		}
	}
	return out, nil
}

// Encode renders a document as TOML, used to export current configuration.
func Encode(d Document) (string, error) {
	var b bytes.Buffer
	err := toml.NewEncoder(&b).Encode(d)
	return b.String(), err
}
