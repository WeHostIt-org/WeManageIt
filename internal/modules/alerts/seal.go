package alerts

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// DestinationPurpose binds an Alerter's (a Channel's) sealed destination to
// its row: a destination copied into another Alerter no longer opens.
const DestinationPurpose = "alerts.destination"

// OpenDestination opens an Alerter's sealed destination. It also opens one
// sealed before destinations were bound to their row, reporting it as legacy.
func OpenDestination(v *platform.Vault, id, sealed string) (plain string, legacy bool, err error) {
	return v.OpenFor(DestinationPurpose, id, sealed)
}

// resealDestinations binds every destination still sealed the old way to its
// Alerter. It runs at start-up, so values restored from an older backup are
// bound the next time Core starts; until then OpenDestination still opens
// them. A value that does not open is left as it is: the Alerter reports it
// as unreadable, exactly as before.
func resealDestinations(ctx context.Context, tx pgx.Tx, v *platform.Vault) error {
	if v == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT id::text,destination FROM alerters WHERE destination NOT LIKE 'v2:%'`)
	if err != nil {
		return err
	}
	type row struct{ id, sealed string }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.id, &x.sealed)
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		plain, legacy, err := OpenDestination(v, x.id, x.sealed)
		if err != nil || !legacy {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE alerters SET destination=$2 WHERE id::text=$1 AND destination=$3`, x.id, v.SealFor(DestinationPurpose, x.id, plain), x.sealed); err != nil {
			return fmt.Errorf("re-seal Alerter %s: %w", x.id, err)
		}
	}
	return nil
}
