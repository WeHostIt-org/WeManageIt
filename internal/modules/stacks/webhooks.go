package stacks

import (
	"context"
	"errors"
	"wemanageit/internal/platform"
)

func (m *Module) WebhookTarget(ctx context.Context, id string) (Stack, error) { return m.load(ctx, id) }

// RefreshDefinition changes only an editor stack's base file, preserving its saved
// overrides/settings. Version checks prevent an accepted refresh overwriting edits.
func (m *Module) RefreshDefinition(ctx context.Context, id string, version int, definition string, actor platform.User) error {
	s, err := m.load(ctx, id)
	if err != nil {
		return err
	}
	if s.Version != version || s.Configuration.Source == "host" {
		return errors.New("Stack changed or uses host files; refresh was not applied")
	}
	if err = validateConfiguration(s.Configuration, definition); err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE stacks SET definition=$3,saved_by=$4,version=version+1,updated_at=now() WHERE id=$1 AND version=$2`, id, version, m.Vault.Seal(definition), actor.Username)
	if err != nil || tag.RowsAffected() != 1 {
		return errors.New("Stack changed while refreshing; retry after reviewing it")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack.refresh',$2,'success')`, actor.Username, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
