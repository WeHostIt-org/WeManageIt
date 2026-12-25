package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// What a Stack runs decides where the values it is given go: another image
// or command could hand them on. So a secret that needs a second
// administrator needs one for each Stack, and again when what it runs
// changes, however it changed: in the editor, by a Resource Sync, by a
// refresh or by another repository. That is asked when a person saves
// (workspaces.NewBindings) and checked at every deployment.

// Consumer is a Stack as what gets its shared values. A Git Stack's Compose
// files are its repository's, so there the repository and the branch count
// instead of the definition of the last deployment.
func (m *Module) Consumer(ctx context.Context, s Stack) (sharedvalues.Consumer, error) {
	c, definition, from := Configuration{}, s.Definition, []string{}
	// As it is read back, whoever wrote it.
	raw, _ := json.Marshal(s.Configuration)
	if err := json.Unmarshal(raw, &c); err != nil {
		return sharedvalues.Consumer{}, errors.New("The Stack's configuration could not be read")
	}
	// These say nothing about what runs.
	c.Links, c.IgnoredServices, c.Webhook = nil, nil, nil
	// None is none, whichever way a client writes it.
	if len(c.Arguments) == 0 {
		c.Arguments = nil
	}
	if len(c.HostFiles) == 0 {
		c.HostFiles = nil
	}
	if len(c.Files) == 0 {
		c.Files = nil
	}
	if len(c.Bindings) == 0 {
		c.Bindings = nil
	}
	out := sharedvalues.Consumer{Kind: "stack", ID: s.ID, Name: s.Name}
	if m.DB != nil {
		var server string
		if m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, s.EnvironmentID).Scan(&server) == nil {
			out.Name += " on " + server
		}
	}
	switch {
	case c.Source == "git" && c.Git != nil:
		if m.GitPlace == nil {
			return out, errors.New("Git Stacks are unavailable")
		}
		url, branch, err := m.GitPlace(ctx, *c.Git)
		if err != nil {
			return out, err
		}
		definition, c.WorkingDirectory, from = "", "", []string{url, branch}
		out.Note = "It is deployed from Git: whoever may write to the branch " + branch + " of " + url + " decides what gets the values, now and later, and counts as somebody who has them."
	case c.Source == "host":
		out.Note = "Its files are on the Server: whoever may change them there decides what gets the values, now and later, and counts as somebody who has them."
	}
	if s.SavedBy != "" {
		out.Editors = []string{s.SavedBy}
	} else {
		// Saved before that was kept.
		out.Note = strings.TrimSpace(out.Note + " WeManageIt does not know who last changed it: do not agree to a change of your own.")
	}
	out.Print = sharedvalues.Print(s.EnvironmentID, s.Name, definition, c, from)
	return out, nil
}

// ConsumerOn is a saved Stack's Consumer once it is on a Server.
func (m *Module) ConsumerOn(ctx context.Context, id, server string) (sharedvalues.Consumer, error) {
	s, err := m.load(ctx, id)
	if err != nil {
		return sharedvalues.Consumer{}, errors.New("Stack not found or configuration unavailable")
	}
	s.EnvironmentID = server
	return m.Consumer(ctx, s)
}

// given says that the secrets read with ctx go to this Stack, whatever
// asked for the run: a Flow that deploys it does not get the values itself.
func (m *Module) given(ctx context.Context, s Stack) (context.Context, sharedvalues.Consumer, error) {
	if len(s.Configuration.References()) == 0 {
		return ctx, sharedvalues.Consumer{}, nil
	}
	c, err := m.Consumer(ctx, s)
	if err != nil {
		return ctx, c, err
	}
	if before, ok := sharedvalues.ConsumerOf(ctx); ok {
		c.User, c.Job = before.User, before.Job
	}
	return sharedvalues.WithConsumer(ctx, c), c, nil
}

// givenTo keeps the consumer for the files an execution places.
func (o *ExecutionOptions) givenTo(c sharedvalues.Consumer) {
	if c.Kind != "" && len(o.Configuration.Deliveries) > 0 {
		c.User, c.Editors, c.Note = platform.User{}, nil, ""
		o.Consumer = &c
	}
}

// Agreed checks that a Stack may be given its secrets now, without reading
// one. A rotation asks before it changes anything.
func (m *Module) Agreed(ctx context.Context, id string) error {
	s, err := m.load(ctx, id)
	if err != nil {
		return errors.New("Stack not found or configuration unavailable")
	}
	if ctx, _, err = m.given(ctx, s); err != nil {
		return err
	}
	names := []string{}
	for _, n := range s.Configuration.References() {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return sharedvalues.Handover(ctx, names...)
}

// withheld stands for the values of a Stack nobody agreed to, so that it
// can be stopped and taken down all the same. Compose needs its variables
// set to read the files, and nothing that is created or pulled gets them.
func withheld(c Configuration) map[string]string {
	out := map[string]string{}
	for k := range c.Bindings {
		out[k] = "withheld"
	}
	for k := range envReferences(c.EnvFile) {
		out[k] = "withheld"
	}
	c.deliver(out)
	return out
}

// harmless are the actions that create, pull and run nothing.
func harmless(action string, c Configuration) bool {
	_, script := c.script(action)
	return !script && slices.Contains([]string{"stop", "down", "start", "restart", "pause", "unpause"}, action)
}
