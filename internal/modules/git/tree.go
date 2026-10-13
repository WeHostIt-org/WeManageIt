package git

import (
	"context"
	"fmt"
	"io"
	"os"
)

// MaxTree bounds the archive of a commit deployed with its files.
const MaxTree = 1 << 30

// deployTree deploys a commit with all its files: Core fetches it, records
// the Compose file as the snapshot, and Compose runs in a project directory
// on the server holding the commit's files, so relative bind mounts,
// env_file, configs, includes and build contexts resolve.
func (m *Module) deployTree(ctx context.Context, in execution, out io.Writer) error {
	fmt.Fprintf(out, "Fetching %s (%s) with its files.\n", in.Repo.Name, in.Repo.Branch)
	tree, err := OpenTree(ctx, in.Repo, in.Credential, "")
	if err != nil {
		return err
	}
	defer tree.Close()
	content, err := tree.Read(in.Repo.ComposePath)
	if err != nil {
		return err
	}
	sha := tree.Commit()
	if err = m.RecordSync(ctx, in.Repo.ID, in.Repo.Version, sha, content); err != nil {
		return err
	}
	file, err := os.CreateTemp("", "wmi-compose-tree-*.tar")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = tree.Archive(file, MaxTree)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Resolved commit %s. Snapshot saved. Deploying with the repository's files.\n", sha)
	return m.Stacks.ExecuteTree(ctx, "deploy", in.Repo.Project, content, in.Repo.ComposePath, sha, file.Name(), in.Environment, in.TLS, out)
}
