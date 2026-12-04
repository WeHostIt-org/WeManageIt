package backuppolicies

import (
	"context"
	"errors"
)

// schemaImmutable (version 7) keeps whether repositories refuse deletions.
const schemaImmutable = `ALTER TABLE backup_repositories ADD COLUMN immutability text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('backuppolicies',7);`

// Immutabilities are the choices for a repository's Immutability: none,
// append-only (a REST server started with --append-only, or other storage
// that accepts new data but no deletions) and object-lock (S3 Object Lock
// or other write-once storage that keeps objects for a retention period).
// The flag describes the storage; it does not configure it.
var Immutabilities = []string{"", "append-only", "object-lock"}

// effectiveImmutability is the chosen immutability, or append-only for an
// append-only REST server.
func effectiveImmutability(chosen string, d destination) string {
	if chosen == "" && d.appendOnly {
		return "append-only"
	}
	return chosen
}

// deletable refuses forgetting or pruning in a repository whose storage
// refuses deletions: restic would fail there, and on write-once storage a
// prune could rewrite the index while the packs it drops stay locked.
func (m *Module) deletable(ctx context.Context, id string) error {
	dest, _, err := m.destination(ctx, id)
	if err != nil {
		return err
	}
	return immutableError(dest.Name, dest.Immutability)
}

func immutableError(name, immutability string) error {
	switch immutability {
	case "append-only":
		return errors.New(name + " is append-only: " + product() + " never forgets or prunes snapshots there. Clean it up on the storage server instead")
	case "object-lock":
		return errors.New(name + " uses object lock: " + product() + " never forgets or prunes snapshots there. Objects expire with the bucket's retention")
	}
	return nil
}
