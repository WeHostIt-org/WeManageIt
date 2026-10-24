package inventory

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// migrate applies the versions not yet recorded, under the module's
// advisory lock, as resources.New does.
func migrate(ctx context.Context, db *pgxpool.Pool) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.inventory.schema'))`); err != nil {
		return err
	}
	var applied int
	if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM module_migrations WHERE module='inventory'`).Scan(&applied); err != nil {
		return err
	}
	for v := applied + 1; v <= len(migrations); v++ {
		if _, err = tx.Exec(ctx, migrations[v-1]); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('inventory',$1)`, v); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
