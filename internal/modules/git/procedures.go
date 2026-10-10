package git

import (
	"context"
	"errors"
	"io"
	"wemanageit/internal/modules/jobs"
)

// PrepareProcedure uses the same credentials, immutable snapshots and resource locks as manual executions.
func (m *Module) PrepareProcedure(ctx context.Context, id, action string) (jobs.Prepared, error) {
	if action != "sync" && action != "deploy" {
		return jobs.Prepared{}, errors.New("Unsupported Git operation")
	}
	repo, err := m.getRepo(ctx, id)
	if err != nil {
		return jobs.Prepared{}, errors.New("Repository not found")
	}
	in, key, err := m.prepare(ctx, repo, action == "deploy")
	if err != nil {
		return jobs.Prepared{}, err
	}
	return jobs.Prepare("git."+action, key, repo.Name, in)
}

// Head returns a saved repository and the commit at the head of its branch,
// for change polling. Pinned repositories never change.
func (m *Module) Head(ctx context.Context, id string) (Repo, string, error) {
	r, err := m.getRepo(ctx, id)
	if err != nil {
		return r, "", errors.New("Repository not found")
	}
	if r.Commit != "" {
		return r, r.Commit, nil
	}
	c, err := m.credential(ctx, r)
	if err != nil {
		return r, "", err
	}
	head := m.head
	if head == nil {
		head = RemoteHead
	}
	sha, err := head(ctx, r, c)
	return r, sha, err
}

// Compose runs a Compose action (create, start, stop, down…) for a Git
// deployment, on the snapshot its last sync saved, so several actions in
// one operation use the same commit.
func (m *Module) Compose(ctx context.Context, id, action string, out io.Writer) error {
	repo, err := m.getRepo(ctx, id)
	if err != nil {
		return errors.New("Repository not found")
	}
	in, _, err := m.prepare(ctx, repo, true)
	if err != nil {
		return err
	}
	var encrypted string
	if err = m.DB.QueryRow(ctx, `SELECT snapshot FROM git_repositories WHERE id=$1`, id).Scan(&encrypted); err != nil || encrypted == "" {
		return errors.New("Sync the repository before running Compose")
	}
	content, err := m.Vault.Open(encrypted)
	if err != nil {
		return err
	}
	return m.Stacks.ExecuteDefinition(ctx, action, repo.Project, content, in.Environment, in.TLS, out)
}
