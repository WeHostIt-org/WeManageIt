package swarm

import (
	"context"
	"io"
	"slices"
	"strings"
)

// Deployment is a stack or a service about to be deployed.
type Deployment struct {
	Swarm Swarm
	// Stack is the stack, or the stack a service belongs to.
	Stack string
	// Compose and Variables are a stack's file and what fills it in.
	Compose   string
	Variables map[string]string
	// Service and Spec are a service's name and Docker specification, and
	// Networks the shared networks it joins, by name.
	Service  string
	Spec     map[string]any
	Networks []string
}

// ManagerIDs are the servers of a Swarm's managers, in order.
func (s Swarm) ManagerIDs() []string {
	out := []string{}
	for _, m := range s.Managers {
		out = append(out, m.EnvironmentID)
	}
	return out
}

// held is a change that a readiness rule or a deploy policy holds back.
type held struct{ error }

func (h *held) Unwrap() error { return h.error }

func (m *Module) admitStack(ctx context.Context, c *Conn, in StackInput, out io.Writer) error {
	if m.Admit == nil {
		return nil
	}
	if err := m.Admit(ctx, Deployment{Swarm: c.Swarm, Stack: in.Name, Compose: in.Compose, Variables: in.Variables}, out); err != nil {
		return &held{err}
	}
	return nil
}

// admitService asks whether a service may be created or changed to spec,
// and returns what was warned about.
func (m *Module) admitService(ctx context.Context, c *Conn, name string, spec map[string]any) ([]string, error) {
	notes := []string{}
	if m.Admit == nil {
		return notes, nil
	}
	stack := ""
	switch l := spec["Labels"].(type) {
	case map[string]string:
		stack = l[StackLabel]
	case map[string]any:
		stack = str(l[StackLabel])
	}
	networks, err := m.sharedNetworks(ctx, c, spec, stack)
	if err != nil {
		return notes, err
	}
	var out strings.Builder
	if err := m.Admit(ctx, Deployment{Swarm: c.Swarm, Stack: stack, Service: name, Spec: spec, Networks: networks}, &out); err != nil {
		return notes, &held{err}
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			notes = append(notes, line)
		}
	}
	return notes, nil
}

// sharedNetworks names the networks a service joins, except those of its
// own stack. Docker keeps them by ID once a service exists.
func (m *Module) sharedNetworks(ctx context.Context, c *Conn, spec map[string]any, stack string) ([]string, error) {
	if len(networkRefs(spec)) == 0 {
		return []string{}, nil
	}
	known, err := knownNetworks(ctx, c)
	if err != nil {
		return nil, err
	}
	return sharedOf(known, spec, stack), nil
}

type knownNetwork struct {
	ID     string `json:"Id"`
	Name   string
	Labels map[string]string
}

func knownNetworks(ctx context.Context, c *Conn) ([]knownNetwork, error) {
	var known []knownNetwork
	err := call(ctx, c.Engine, "GET", "/networks", nil, &known)
	return known, err
}

func networkRefs(spec map[string]any) []map[string]any {
	tt, _ := spec["TaskTemplate"].(map[string]any)
	if refs := anyList(tt["Networks"]); len(refs) > 0 {
		return refs
	}
	return anyList(spec["Networks"])
}

func sharedOf(known []knownNetwork, spec map[string]any, stack string) []string {
	out := []string{}
	for _, ref := range networkRefs(spec) {
		name, own := str(ref["Target"]), false
		for _, n := range known {
			if n.ID == name || n.Name == name {
				name, own = n.Name, stack != "" && n.Labels[StackLabel] == stack
				break
			}
		}
		if !own && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
