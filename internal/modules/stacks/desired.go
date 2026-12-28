package stacks

import (
	"context"
	"slices"

	"wemanageit/internal/secretref"
)

// Desired is what a Stack should run, as far as Core knows it: what its
// drift check compares the containers with.
type Desired struct {
	// Rendered is the configuration the last deploy rendered on the
	// Server, its values masked (Masked); empty when none is kept.
	Rendered string
	// Files are the Compose files, a later one over an earlier one; empty
	// for host files, which Core does not read here.
	Files []string
	// Env holds the variables the files may use; one whose value Core does
	// not have here is Masked.
	Env map[string]string
	// Complete says that Env names every variable there is, so that one it
	// leaves out is unset.
	Complete bool
}

// Desired reads what a saved Stack should run.
func (m *Module) Desired(ctx context.Context, id string) (Desired, error) {
	s, err := m.load(ctx, id)
	if err != nil {
		return Desired{}, err
	}
	c := s.Configuration
	out := Desired{Env: parseEnv(c.EnvFile), Complete: true}
	for name, v := range out.Env {
		if secretref.Is(v) {
			out.Env[name] = Masked
		}
	}
	for name := range c.Bindings {
		out.Env[name] = Masked
	}
	switch c.Source {
	case "host":
		return Desired{}, nil
	case "git":
		out.Files, out.Complete = []string{s.Definition}, false
		list, err := m.Deployments(ctx, id)
		if err != nil || len(list) == 0 || list[0].Commit != s.GitCommit {
			return out, err
		}
		out.Rendered, out.Complete = list[0].Config, true
		if len(list[0].Files) > 0 {
			out.Files = []string{}
			for _, f := range list[0].Files {
				out.Files = append(out.Files, f.Content)
			}
		}
		// The record keeps the names of the repository's env files.
		for _, f := range list[0].Env {
			for name := range parseEnv(f.Content) {
				if _, known := out.Env[name]; !known {
					out.Env[name] = Masked
				}
			}
		}
	default:
		out.Files = []string{s.Definition}
		for _, f := range c.Files {
			out.Files = append(out.Files, f.Content)
		}
	}
	out.Files = slices.DeleteFunc(out.Files, func(f string) bool { return f == "" })
	return out, nil
}
