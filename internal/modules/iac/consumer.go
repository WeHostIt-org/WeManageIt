package iac

import (
	"context"

	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// consumer makes a run's environment the consumer of the secrets it gets:
// the plan's code at its commit, the image, the runner and the variables
// decide where they go.
func consumer(ctx context.Context, l loaded, variables map[string]Variable, actor platform.User) context.Context {
	given := map[string][]any{}
	for key, v := range variables {
		value := v.Value
		if v.Sensitive {
			value = ""
		}
		given[key] = []any{v.Source, v.Reference, v.Sensitive, value}
	}
	p, e := l.Project, l.Environment
	return sharedvalues.WithConsumer(ctx, sharedvalues.Consumer{Kind: "infrastructure", ID: e.ID, Name: e.Name + " of " + p.Name, User: actor,
		Print: sharedvalues.Print(p.RepositoryID, p.Path, p.Playbook, l.Run.Commit, l.Tool, l.Image, e.RunnerKind, e.RunnerID, e.Network, e.ProxyURL, e.WorkspaceName, given)})
}
