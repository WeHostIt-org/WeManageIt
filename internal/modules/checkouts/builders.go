package checkouts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/git"
)

// fetch writes a commit of repo (the branch head or pin when commit is
// empty) to a temporary tar archive and returns its path and commit.
func (m *Module) fetch(ctx context.Context, repo git.Repo, commit, server string, out io.Writer) (string, string, error) {
	source, err := m.Git.Resolve(ctx, repo)
	if err != nil {
		return "", "", err
	}
	ref := repo.Branch
	if repo.Commit != "" {
		ref = "pinned commit " + repo.Commit[:min(12, len(repo.Commit))]
	}
	if commit != "" {
		ref = "commit " + commit[:min(12, len(commit))]
	}
	fmt.Fprintf(out, "Fetching %s (%s).\n", repo.Name, ref)
	tree, err := git.OpenTree(ctx, source.Repo, source.Credential, commit)
	if err != nil {
		return "", "", err
	}
	defer tree.Close()
	file, err := os.CreateTemp("", "wmi-checkout-*.tar")
	if err != nil {
		return "", "", err
	}
	err = tree.Archive(file, MaxArchive)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(file.Name())
		return "", "", err
	}
	if info, err := os.Stat(file.Name()); err == nil {
		fmt.Fprintf(out, "Sending %s (%s) to %s.\n", tree.Commit()[:12], size(info.Size()), server)
	}
	return file.Name(), tree.Commit(), nil
}

// onBuilder runs a checkout operation on a server the Builder chooses: a
// fresh clone (with the on-clone script), then for run the command, and
// finally removing the directory so the next run starts clean.
func (m *Module) onBuilder(ctx context.Context, c Checkout, repo git.Repo, in execution, spec agentprotocol.Checkout, out io.Writer) error {
	if m.Builders == nil {
		return errors.New("Builders are unavailable")
	}
	if in.Action == "remove" {
		return errors.New("Checkouts on a Builder leave nothing behind to remove")
	}
	lease, err := m.Builders.Acquire(ctx, c.BuilderID, true, out)
	if err != nil {
		return err
	}
	defer lease.Release()
	archive, commit, err := m.fetch(ctx, repo, in.Commit, lease.Name, out)
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	spec.Commit = commit
	// The directory is removed even when the work fails or is cancelled.
	defer func() {
		clean, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = m.Agent(clean, lease.EnvironmentID, "remove", agentprotocol.Checkout{Name: c.Name, Repository: repo.Name}, "", io.Discard)
	}()
	if err = m.Agent(ctx, lease.EnvironmentID, "sync", spec, archive, out); err != nil {
		return err
	}
	if in.Action == "run" {
		spec.Script = in.Command
		fmt.Fprintf(out, "Running the command in %s on %s.\n", c.Name, lease.Name)
		if err = m.Agent(ctx, lease.EnvironmentID, "run", spec, "", out); err != nil {
			return err
		}
	}
	_, err = m.DB.Exec(ctx, `UPDATE checkouts SET last_commit=$2,synced_at=now() WHERE id=$1 AND version=$3`, c.ID, commit, c.Version)
	return err
}
