package sharedvalues

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// Hand-offs: a credential another module creates (a CrowdSec bouncer key,
// a machine's credentials) saved straight into a secret Shared Value, so
// a stack or a deployment binds it by name and no person needs to see it.

// ErrExists says the Shared Value exists and replacing it was not asked for.
var ErrExists = errors.New("exists")

// CheckSecretName says whether a secret can be saved under name: a valid
// name, and either free or (with replace) an existing secret that is not
// an OpenBao reference.
func CheckSecretName(ctx context.Context, db *pgxpool.Pool, name string, replace bool) error {
	if !ValidName(name) {
		return errors.New("Name the Shared Value in letters, digits and underscores, starting with a letter or underscore")
	}
	if db == nil {
		return errors.New("Shared value storage unavailable")
	}
	var secret, reference bool
	err := db.QueryRow(ctx, `SELECT secret,reference FROM stack_values WHERE name=$1`, name).Scan(&secret, &reference)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return errors.New("Could not load shared values")
	case !replace:
		return ErrExists
	case !secret || reference:
		return errors.New("Shared Value " + name + " is not a plain secret; choose another name")
	}
	return nil
}

// ValidName reports whether name is a Shared Value name.
func ValidName(s string) bool { return name.MatchString(s) }

// StoreSecret saves value as a secret Shared Value, sealed: created, or
// replacing an existing secret when replace is true. Only the name is
// audited (stack-value.save), never the value.
func StoreSecret(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, name, value, actor string, replace bool) error {
	if err := CheckSecretName(ctx, db, name, replace); err != nil {
		return err
	}
	if vault == nil {
		return errors.New("Shared value storage unavailable")
	}
	if len(value) > 16384 || strings.ContainsRune(value, 0) {
		return errors.New("The value does not fit a Shared Value")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return errors.New("Shared value storage unavailable")
	}
	defer tx.Rollback(ctx)
	sealed := vault.Seal(value)
	updated := false
	if replace {
		tag, uerr := tx.Exec(ctx, `UPDATE stack_values SET value=$2,version=version+1 WHERE name=$1 AND secret AND NOT reference`, name, sealed)
		err, updated = uerr, uerr == nil && tag.RowsAffected() == 1
	}
	if err == nil && !updated {
		// Created only: a value made meanwhile is never overwritten.
		_, err = tx.Exec(ctx, `INSERT INTO stack_values(name,value,secret,reference) VALUES($1,$2,true,false)`, name, sealed)
	}
	if err != nil {
		return errors.New("Could not save Shared Value " + name)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack-value.save',$2,'success')`, actor, name); err != nil {
		return errors.New("Could not audit the Shared Value")
	}
	if tx.Commit(ctx) != nil {
		return errors.New("Could not save Shared Value " + name)
	}
	return nil
}
