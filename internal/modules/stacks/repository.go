package stacks

import (
	"context"
	"encoding/json"
	"errors"

	"wemanageit/internal/platform"
)

// RepositoryMove points a Git Stack at another saved repository: the
// repository, branch ("" for the repository's own) and run directory.
// KeepCommit keeps the deployed commit, which the new repository has;
// otherwise the Stack shows as needing a deploy. Nothing is redeployed:
// the Stack keeps running as it is.
type RepositoryMove struct {
	RepositoryID, Branch, RunDirectory string
	KeepCommit                         bool
}

// MoveRepository saves a Git Stack's move to another repository, as one
// new version of the Stack.
func (m *Module) MoveRepository(ctx context.Context, id string, mv RepositoryMove) error {
	s, err := m.load(ctx, id)
	if err != nil || s.Configuration.Source != "git" || s.Configuration.Git == nil {
		return errors.New("Git Stack not found")
	}
	c := s.Configuration
	g := *c.Git
	g.RepositoryID, g.Branch, g.RunDirectory = mv.RepositoryID, mv.Branch, mv.RunDirectory
	c.Git = &g
	if err := validateConfiguration(c, s.Definition); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tag, err := m.DB.Exec(ctx, `UPDATE stacks SET configuration=$2,saved_by=COALESCE(NULLIF($6,''),saved_by),repository_id=$3::uuid,version=version+1,updated_at=now(),
 git_commit=CASE WHEN $4 THEN git_commit ELSE '' END,git_latest=CASE WHEN $4 THEN git_latest ELSE '' END WHERE id::text=$1 AND version=$5`,
		id, m.Vault.Seal(string(raw)), mv.RepositoryID, mv.KeepCommit, s.Version, platform.ContextUser(ctx).Username)
	if err != nil {
		return errors.New("Could not save the Stack's repository")
	}
	if tag.RowsAffected() != 1 {
		return errors.New("The Stack changed while moving it; preview again")
	}
	return nil
}
