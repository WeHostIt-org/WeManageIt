package gitops

import (
	"context"
	"errors"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Apply triggers retain the reviewed-plan boundary: a push can apply only the
// administrator-approved digest for that exact commit. Refresh never applies.
func (m *Module) PrepareWebhook(ctx context.Context, id, repository, action, commit, digest string, actor platform.User) (jobs.Prepared, int, error) {
	s, err := m.getSync(ctx, id)
	if err != nil {
		return jobs.Prepared{}, 0, err
	}
	if s.RepositoryID != repository {
		return jobs.Prepared{}, 0, errors.New("Resource sync must use the trigger's source repository")
	}
	r, err := m.Git.Repository(ctx, repository)
	if err != nil {
		return jobs.Prepared{}, 0, err
	}
	var p jobs.Prepared
	switch action {
	case "gitops.refresh":
		p, err = jobs.Prepare("gitops.plan", "gitops:"+id, s.Name+" · push refresh", planExecution{SyncID: id, Version: s.Version, Commit: commit, RepositoryVersion: r.Version})
	case "gitops.apply":
		if digest == "" || s.PlanDigest != digest || s.PlanCommit != commit {
			return jobs.Prepared{}, 0, errors.New("Refresh and review this exact commit, then save its approved plan digest on the trigger")
		}
		p, err = jobs.Prepare("gitops.apply", "gitops:"+id, s.Name+" · push apply", applyExecution{id, s.Version, digest, actor})
	default:
		return jobs.Prepared{}, 0, errors.New("Unsupported resource sync trigger")
	}
	return p, s.Version, err
}
