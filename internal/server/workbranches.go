package server

import (
	"context"
	"slices"
	"strings"

	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/work"
)

// workBranches lets Work make branches in the repositories WeManageIt
// writes to: those with an account, at a server whose API it speaks.
type workBranches struct{ git *git.Module }

func (b workBranches) Repositories(ctx context.Context) ([]work.BranchRepository, error) {
	list, err := b.git.RepositoriesByName(ctx)
	if err != nil {
		return nil, err
	}
	out := []work.BranchRepository{}
	for _, r := range list {
		if r.AccountID != "" && slices.Contains([]string{"gitlab", "github", "gitea", "forgejo"}, r.Provider) {
			out = append(out, work.BranchRepository{ID: r.ID, Name: r.Name, Branch: r.Branch})
		}
	}
	slices.SortFunc(out, func(a, c work.BranchRepository) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(c.Name))
	})
	return out, nil
}

func (b workBranches) CreateBranch(ctx context.Context, repository, name string) (string, error) {
	return b.git.CreateBranch(ctx, repository, name)
}
