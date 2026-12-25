package stacks

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Operations used by declarative resource syncs. They keep the existing per-environment project identity.

// ValidProject reports whether name is an accepted Compose project name.
func ValidProject(name string) bool { return projectName.MatchString(name) }

// Saved returns the decrypted saved definition for an environment/project, if one exists.
func (m *Module) Saved(ctx context.Context, environmentID, name string) (string, bool, error) {
	var encrypted string
	err := m.DB.QueryRow(ctx, `SELECT definition FROM stacks WHERE environment_id=$1 AND name=$2`, environmentID, name).Scan(&encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	definition, err := m.Vault.Open(encrypted)
	if err != nil {
		return "", false, errors.New("Could not decrypt stack")
	}
	return definition, true, nil
}

// Lookup returns the ID of the stack saved for an environment/project, or
// "" when the project is not saved in WeManageIt.
func (m *Module) Lookup(ctx context.Context, environmentID, name string) (string, error) {
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id FROM stacks WHERE environment_id::text=$1 AND name=$2`, environmentID, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SaveDefinition creates or replaces the saved definition for an environment/project.
func (m *Module) SaveDefinition(ctx context.Context, environmentID, name, definition string, actor platform.User) error {
	if !ValidProject(name) || len(definition) == 0 || len(definition) > 256*1024 {
		return errors.New("Use a lowercase project name and a Compose definition up to 256 KiB")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO stacks(id,environment_id,name,definition,saved_by) VALUES($1,$2,$3,$4,$5) ON CONFLICT(environment_id,name) DO UPDATE SET definition=EXCLUDED.definition,saved_by=EXCLUDED.saved_by,version=stacks.version+1,updated_at=now() RETURNING id`, platform.ID(), environmentID, name, m.Vault.Seal(definition), actor.Username).Scan(&id); err != nil {
		return errors.New("Could not save stack definition")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack.save',$2,'success')`, actor.Username, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Forget deletes a saved definition. Running services are preserved.
func (m *Module) Forget(ctx context.Context, environmentID, name string, actor platform.User) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `DELETE FROM stacks WHERE environment_id=$1 AND name=$2 RETURNING id`, environmentID, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack.forget',$2,'success')`, actor.Username, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// All returns every saved definition, decrypted, ordered by environment and name.
func (m *Module) All(ctx context.Context) ([]Stack, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,environment_id,name,definition,updated_at::text FROM stacks ORDER BY environment_id,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Stack{}
	for rows.Next() {
		var s Stack
		if err = rows.Scan(&s.ID, &s.EnvironmentID, &s.Name, &s.Definition, &s.Updated); err != nil {
			return nil, err
		}
		if s.Definition, err = m.Vault.Open(s.Definition); err != nil {
			return nil, errors.New("Could not decrypt stack")
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
