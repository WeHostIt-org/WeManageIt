package git

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// branchHistoryDepth bounds how far behind the branch head a pushed commit
// may be: a delivery arrives shortly after its push, so its commit is the
// head or one of the newest commits. Anything older is rejected.
const branchHistoryDepth = 200

// ErrCommitNotOnBranch rejects a webhook commit that is not the configured
// branch's head or one of its ancestors.
var ErrCommitNotOnBranch = errors.New("The pushed commit is not on the configured branch")

// VerifyPushedCommit checks that a commit named by a webhook delivery is the
// head of the repository's configured branch or an ancestor of it. Webhook
// authentication (a GitLab token, or an HMAC key) only proves the sender
// knows the secret, not that the commit was pushed: without this check a
// secret holder could have any commit reachable on the server, such as one
// from an unmerged fork branch, deployed.
func (m *Module) VerifyPushedCommit(ctx context.Context, repositoryID, commit string) error {
	commit = strings.ToLower(commit)
	if !fullSHA.MatchString(commit) {
		return errors.New("A full push commit is required")
	}
	r, err := m.getRepo(ctx, repositoryID)
	if err != nil {
		return err
	}
	c, err := m.credential(ctx, r)
	if err != nil {
		return err
	}
	// Most deliveries name the current head: ls-remote fetches no objects.
	if head, err := RemoteHead(ctx, r, c); err == nil && head == commit {
		return nil
	}
	t, err := newTree(ctx, c)
	if err != nil {
		return err
	}
	defer t.Close()
	if _, err = t.run(4096, "init", "--bare", "."); err != nil {
		return err
	}
	return branchContains(t.run, r.URL, r.Branch, commit)
}

// branchContains fetches the branch's recent history with run (a hardened
// Git runner in an empty bare repository) and checks with
// "git merge-base --is-ancestor" that commit is on it. A commit that is not
// an ancestor, or not in the fetched history at all, is rejected.
func branchContains(run func(limit int, args ...string) (string, error), url, branch, commit string) error {
	if _, err := run(4096, "fetch", "--no-tags", fmt.Sprintf("--depth=%d", branchHistoryDepth), "--", url, "refs/heads/"+branch); err != nil {
		return err
	}
	head, err := run(128, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return err
	}
	if strings.TrimSpace(head) == commit {
		return nil
	}
	if _, err = run(4096, "merge-base", "--is-ancestor", commit, strings.TrimSpace(head)); err != nil {
		return ErrCommitNotOnBranch
	}
	return nil
}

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
