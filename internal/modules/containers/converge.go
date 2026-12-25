package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/sharedvalues"
)

// Converge creates the named container, or replaces it with the declared input using the
// staged replacement and bounded recovery of reviewed edits. Callers hold the endpoint's
// "containers:" job lease; this also takes the in-process lock used by direct actions.
func (m *Module) Converge(ctx context.Context, env environments.Environment, tls *environments.TLSCredentials, in CreateInput, out io.Writer) (result error) {
	var err error
	in, err = m.resolveInput(ctx, in)
	if err != nil {
		return err
	}
	config, err := BuildConfig(in)
	if err != nil {
		return err
	}
	pinBindings(in, config)
	redactor := sharedvalues.NewRedactor(out, boundValues(in, in.Env))
	out = redactor
	defer redactor.Finish(&result)
	v, _ := m.locks.LoadOrStore(containerResource(env.Endpoint), make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if in.Pull {
		fmt.Fprintf(out, "Pulling %s before changing any container.\n", in.Image)
		pull, _ := json.Marshal(imageExecution{in.Image, env, tls})
		if err = m.executePull(ctx, pull, out); err != nil {
			return err
		}
	}
	if m.Gate != nil {
		if err = m.Gate(ctx, env, in.Name, in.Image, out); err != nil {
			return err
		}
	}
	if m.Rules != nil {
		if err = m.Rules(ctx, env, in.Name, config, out); err != nil {
			return err
		}
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	return converge(ctx, e, containerExecution{Input: in, Environment: env, TLS: tls, Config: config, record: m.recorder(env.ID, in)}, out)
}

// converge inspects the current container, if any, immediately before changing it.
func converge(ctx context.Context, e *Engine, run containerExecution, out io.Writer) error {
	in := run.Input
	id, err := findContainer(ctx, e, in.Name)
	if err != nil {
		return err
	}
	if id != "" {
		old, err := inspectContainer(ctx, e, id)
		if err != nil {
			return err
		}
		if run.Config, err = replacementConfig(old, in); err != nil {
			return err
		}
		pinBindings(in, run.Config)
		run.Original = old
		run.Revision = revision(old)
	}
	return runContainer(ctx, e, run, out)
}

// findContainer returns the ID of the container with exactly this name, or "".
func findContainer(ctx context.Context, e *Engine, name string) (string, error) {
	filter, _ := json.Marshal(map[string][]string{"name": {"^/" + name + "$"}})
	b, err := e.Call(ctx, "GET", "/containers/json?all=true&filters="+url.QueryEscape(string(filter)), nil)
	if err != nil {
		return "", err
	}
	var list []struct {
		ID    string `json:"Id"`
		Names []string
	}
	if json.Unmarshal(b, &list) != nil {
		return "", errors.New("Invalid container list")
	}
	for _, c := range list {
		for _, n := range c.Names {
			if n == "/"+name && containerID.MatchString(c.ID) {
				return c.ID, nil
			}
		}
	}
	return "", nil
}
