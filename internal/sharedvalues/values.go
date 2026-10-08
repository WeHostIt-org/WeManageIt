// Package sharedvalues resolves centrally managed variables and secrets.
package sharedvalues

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"regexp"
	"wemanageit/internal/platform"
)

var name = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func Validate(bindings map[string]string) error {
	if len(bindings) > 64 {
		return errors.New("Use at most 64 shared value bindings")
	}
	for key, value := range bindings {
		if !name.MatchString(key) || !name.MatchString(value) {
			return errors.New("Bindings require valid environment and shared value names")
		}
	}
	return nil
}

// Resolve reads one consistent statement snapshot. Returned values belong only
// in encrypted execution payloads or the authorized execution environment.
func Resolve(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, bindings map[string]string) (map[string]string, error) {
	if err := Validate(bindings); err != nil {
		return nil, err
	}
	result := map[string]string{}
	if len(bindings) == 0 {
		return result, nil
	}
	if db == nil || vault == nil {
		return nil, errors.New("Shared value storage unavailable")
	}
	names := []string{}
	for _, n := range bindings {
		names = append(names, n)
	}
	rows, err := db.Query(ctx, "SELECT name,value FROM stack_values WHERE name=ANY($1)", names)
	if err != nil {
		return nil, errors.New("Could not load shared values")
	}
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var n, sealed string
		if err = rows.Scan(&n, &sealed); err != nil {
			return nil, errors.New("Could not read shared values")
		}
		value, err := vault.Open(sealed)
		if err != nil {
			return nil, errors.New("Could not decrypt shared value " + n)
		}
		values[n] = value
	}
	if rows.Err() != nil {
		return nil, errors.New("Could not read shared values")
	}
	for key, n := range bindings {
		value, ok := values[n]
		if !ok {
			return nil, fmt.Errorf("Shared value %s is missing", n)
		}
		result[key] = value
	}
	return result, nil
}
