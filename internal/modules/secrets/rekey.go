package secrets

import (
	"context"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// rekeySchema is migration 10: which master key the fingerprints of a
// secret, and of delivered files, were made with. Empty is the first.
const rekeySchema = `
ALTER TABLE secret_inventory ADD COLUMN key_id text NOT NULL DEFAULT '';
ALTER TABLE config_deliveries ADD COLUMN key_id text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('secrets',10);`

// firstKeyMark is what key_id holds besides the current key's ID when a
// mark is under the current key: empty while that is the first key.
func (m *Module) firstKeyMark() string {
	if m.Vault.ID() == m.Vault.FirstID() {
		return ""
	}
	return m.Vault.ID()
}

// Rekey makes the fingerprints again with the master key in charge
// (keyring.Module.Derived), so an old key does not let anyone test guesses
// against them.
func (m *Module) Rekey(ctx context.Context, dry bool) (int, error) {
	if tenant.Of(ctx) != tenant.Platform {
		return 0, nil
	}
	now, first := m.Vault.ID(), m.firstKeyMark()
	left := func() (n int, err error) {
		err = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM secret_inventory s WHERE s.key_id NOT IN ($1,$2) AND (s.change_mark<>'' OR EXISTS(SELECT 1 FROM secret_fingerprints f WHERE f.secret_id=s.id)))
 +(SELECT count(*) FROM config_deliveries WHERE key_id NOT IN ($1,$2) AND digest<>'')`, now, first).Scan(&n)
		return n, err
	}
	n, err := left()
	if dry || err != nil || n == 0 {
		return n, err
	}
	// The next check of a Server fills its digests in again.
	if _, err = m.DB.Exec(ctx, `UPDATE config_deliveries SET digest='',key_id=$1 WHERE key_id NOT IN ($1,$2)`, now, first); err != nil {
		return n, err
	}
	if err = m.Scan(ctx); err != nil {
		return n, err
	}
	// Secrets the scan did not see are gone, or their source could not be
	// read. They get a fingerprint when they are seen again.
	return 0, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM secret_fingerprints f USING secret_inventory s WHERE s.id=f.secret_id AND s.key_id NOT IN ($1,$2)`, now, first); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE secret_inventory SET change_mark='',key_id=$1 WHERE key_id NOT IN ($1,$2)`, now, first)
		return err
	})
}
