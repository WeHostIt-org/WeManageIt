// Package sharedvalues resolves centrally managed variables and secrets.
// A Shared Value of type Reference holds a bao:// reference, read from
// OpenBao whenever the value is resolved (internal/secretref); a binding
// may also name a bao:// reference directly where its caller allows it.
package sharedvalues

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
)

var name = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// Validate checks bindings: environment names to Shared Value names or
// bao:// references.
func Validate(bindings map[string]string) error {
	if len(bindings) > 64 {
		return errors.New("Use at most 64 shared value bindings")
	}
	for key, value := range bindings {
		if !name.MatchString(key) {
			return errors.New("Bindings require valid environment and shared value names")
		}
		if secretref.Is(value) {
			if _, err := secretref.Parse(value); err != nil {
				return err
			}
			continue
		}
		if !name.MatchString(value) {
			return errors.New("Bindings require valid environment and shared value names")
		}
	}
	return nil
}

// onUse hears the names of values a caller resolved, for Secrets
// Management's last use. It never sees a value.
var onUse atomic.Pointer[func(db *pgxpool.Pool, names []string)]

// OnUse sets who hears which values are resolved; it must not block.
func OnUse(f func(db *pgxpool.Pool, names []string)) { onUse.Store(&f) }

// Value is a resolved Shared Value; Secret is set for secrets and
// references, whose values are hidden.
type Value struct {
	Value  string
	Secret bool
}

// Lookup reads Shared Values by name in one statement snapshot and
// resolves those of type Reference from OpenBao.
func Lookup(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, names []string) (map[string]Value, error) {
	out := map[string]Value{}
	if len(names) == 0 {
		return out, nil
	}
	if err := Handover(ctx, names...); err != nil {
		return nil, err
	}
	if db == nil || vault == nil {
		return nil, errors.New("Shared value storage unavailable")
	}
	rows, err := db.Query(ctx, "SELECT name,value,secret,reference FROM stack_values WHERE name=ANY($1)", names)
	if err != nil {
		return nil, errors.New("Could not load shared values")
	}
	defer rows.Close()
	references := map[string]string{}
	for rows.Next() {
		var n, sealed string
		var secret, reference bool
		if err = rows.Scan(&n, &sealed, &secret, &reference); err != nil {
			return nil, errors.New("Could not read shared values")
		}
		value, err := vault.Open(sealed)
		if err != nil {
			return nil, errors.New("Could not decrypt shared value " + n)
		}
		if reference {
			references[n] = value
			continue
		}
		out[n] = Value{value, secret}
	}
	if rows.Err() != nil {
		return nil, errors.New("Could not read shared values")
	}
	if len(references) > 0 {
		list := []string{}
		for _, r := range references {
			list = append(list, r)
		}
		values, err := secretref.Resolve(ctx, db, vault, list)
		if err != nil {
			return nil, err
		}
		for n, r := range references {
			out[n] = Value{values[r], true}
		}
	}
	for _, n := range names {
		if _, ok := out[n]; !ok {
			return nil, fmt.Errorf("Shared value %s is missing", n)
		}
	}
	if f := onUse.Load(); f != nil {
		(*f)(db, names)
	}
	return out, nil
}

// Resolve reads one consistent statement snapshot. Returned values belong only
// in encrypted execution payloads or the authorized execution environment.
// Bindings to bao:// references read OpenBao; the caller checks that the
// workspace may use them (secretref.Allowed).
func Resolve(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, bindings map[string]string) (map[string]string, error) {
	if err := Validate(bindings); err != nil {
		return nil, err
	}
	result := map[string]string{}
	if len(bindings) == 0 {
		return result, nil
	}
	names, refs := []string{}, []string{}
	for _, n := range bindings {
		if secretref.Is(n) {
			refs = append(refs, n)
		} else {
			names = append(names, n)
		}
	}
	values, err := Lookup(ctx, db, vault, names)
	if err != nil {
		return nil, err
	}
	if err = Handover(ctx, refs...); err != nil {
		return nil, err
	}
	resolved, err := secretref.Resolve(ctx, db, vault, refs)
	if err != nil {
		return nil, err
	}
	for key, n := range bindings {
		if secretref.Is(n) {
			result[key] = resolved[n]
			continue
		}
		result[key] = values[n].Value
	}
	return result, nil
}

// Check is what saving a binding needs: valid bindings, and Shared Values
// that exist. References are only parsed, so saving never needs OpenBao.
func Check(ctx context.Context, db *pgxpool.Pool, bindings map[string]string) error {
	if err := Validate(bindings); err != nil {
		return err
	}
	names := []string{}
	for _, n := range bindings {
		if !secretref.Is(n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	if db == nil {
		return errors.New("Shared value storage unavailable")
	}
	var found []string
	if err := db.QueryRow(ctx, "SELECT coalesce(array_agg(name),'{}') FROM stack_values WHERE name=ANY($1)", names).Scan(&found); err != nil {
		return errors.New("Could not load shared values")
	}
	for _, n := range names {
		if !slices.Contains(found, n) {
			return fmt.Errorf("Shared value %s is missing", n)
		}
	}
	return nil
}
