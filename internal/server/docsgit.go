package server

import (
	"context"
	"errors"
	"strings"

	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/docs"
	gitmodule "wemanageit/internal/modules/git"
)

// wireDocsSources gives Docs the repositories of the Git integration (for
// imports and Git sync) and stored Credentials (for imports from the
// Wiki.js API). Repositories are fetched without a checkout, so hooks,
// filters and submodules never run, and only regular files are read.
func wireDocsSources(d *docs.Module, g *gitmodule.Module, c *connresources.Module) {
	d.Credentials = c
	d.GitFiles = func(ctx context.Context, repoID, dir string, maxFile int64, maxFiles int) (map[string][]byte, []string, error) {
		repo, cred, err := g.Credentials(ctx, repoID)
		if err != nil {
			return nil, nil, err
		}
		tree, err := gitmodule.OpenTree(ctx, repo, cred, "")
		if err != nil {
			return nil, nil, err
		}
		defer tree.Close()
		dir = strings.Trim(dir, "/")
		if dir != "" && !gitmodule.ValidPath(dir) {
			return nil, nil, errors.New("Use a folder inside the repository, without ..")
		}
		names, err := tree.List(dir)
		if err != nil {
			return nil, nil, err
		}
		if len(names) > maxFiles {
			return nil, nil, errors.New("The folder holds too many files; choose a smaller one")
		}
		files := map[string][]byte{}
		var skipped []string
		var total int64
		for _, name := range names {
			b, err := tree.ReadBytes(name, int(maxFile))
			if err != nil {
				skipped = append(skipped, name)
				continue
			}
			total += int64(len(b))
			if total > 512<<20 {
				return nil, nil, errors.New("The folder holds more than 512 MB")
			}
			rel := name
			if dir != "" {
				rel = strings.TrimPrefix(name, dir+"/")
			}
			files[rel] = b
		}
		return files, skipped, nil
	}
	d.GitCommit = func(ctx context.Context, repoID string, owned []string, files map[string][]byte, message, author string) (string, bool, error) {
		repo, cred, err := g.Credentials(ctx, repoID)
		if err != nil {
			return "", false, err
		}
		var commit string
		var changed bool
		for attempt := 0; attempt < 3; attempt++ {
			commit, changed, err = gitmodule.Commit(ctx, repo, cred, owned, files, message, author, author+"@wemanageit")
			if !errors.Is(err, gitmodule.ErrMoved) {
				break
			}
		}
		return commit, changed, err
	}
	d.GitBranch = func(ctx context.Context, repoID string) string {
		repo, _, err := g.Credentials(ctx, repoID)
		if err != nil {
			return ""
		}
		return repo.Branch
	}
	d.GitDeploys = func(ctx context.Context, repoID string) []string {
		u, err := g.RepositoryUsages(ctx, repoID, func(string, string) bool { return true })
		if err != nil {
			return []string{"(the repository's users could not be read)"}
		}
		var out []string
		for _, it := range u.Items {
			if it.Kind != "webhook" {
				out = append(out, it.Kind+" "+it.Name)
			}
		}
		return out
	}
	d.GitHead = func(ctx context.Context, repoID string) (string, error) {
		repo, cred, err := g.Credentials(ctx, repoID)
		if err != nil {
			return "", err
		}
		return gitmodule.RemoteHead(ctx, repo, cred)
	}
}
