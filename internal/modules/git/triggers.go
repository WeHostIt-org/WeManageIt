package git

import (
	"context"
	"errors"
	"regexp"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// PrepareWebhook pins the fetched source to the authenticated push's exact commit.
func (m *Module) PrepareWebhook(ctx context.Context, id, action, commit, target string, actor platform.User) (jobs.Prepared, int, error) {
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(commit) {
		return jobs.Prepared{}, 0, errors.New("A full push commit is required")
	}
	if action != "git.sync" && action != "git.deploy" && action != "stack.refresh" {
		return jobs.Prepared{}, 0, errors.New("Unsupported Git trigger action")
	}
	r, err := m.getRepo(ctx, id)
	if err != nil {
		return jobs.Prepared{}, 0, err
	}
	if r.Commit != "" {
		return jobs.Prepared{}, 0, errors.New("Pinned repositories do not accept push triggers")
	}
	in, key, err := m.prepare(ctx, r, action == "git.deploy")
	if err != nil {
		return jobs.Prepared{}, 0, err
	}
	in.Repo.Commit = commit
	kind := action
	version := 0
	if action == "stack.refresh" {
		s, err := m.Stacks.WebhookTarget(ctx, target)
		if err != nil {
			return jobs.Prepared{}, 0, err
		}
		if r.ComposePath == "" || r.EnvironmentID != s.EnvironmentID || r.Project != s.Name || s.Configuration.Source == "host" {
			return jobs.Prepared{}, 0, errors.New("Choose an editor stack matching the source repository's Compose file, environment and project")
		}
		in.RefreshStackID, in.StackVersion, in.Actor = s.ID, s.Version, actor
		version = s.Version
		kind = "git.refresh"
	}
	p, err := jobs.Prepare(kind, key, r.Name+" · push "+commit[:12], in)
	return p, version, err
}
