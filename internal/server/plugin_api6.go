package server

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// resolveServer finds the server a plugin alert's resource identifier
// names (plugin API 6, item 4): environment:<id>, hostname: or fqdn: (the
// server's name, or the host of its endpoint), or ip: (the host of its
// endpoint, or an address its agent reported). Only an exact, unique match
// counts, so an identifier never lands on a guessed server. The service
// map's trusted identifiers replace this once the inventory ships.
func resolveServer(ctx context.Context, db *pgxpool.Pool, identifier string) (string, error) {
	scheme, value, ok := strings.Cut(identifier, ":")
	value = strings.ToLower(strings.TrimSpace(value))
	if !ok || value == "" {
		return "", errors.New("not an identifier")
	}
	var q string
	switch scheme {
	case "environment":
		q = `SELECT id::text FROM environments WHERE id::text=$1`
	case "hostname", "fqdn":
		q = `SELECT id::text FROM environments WHERE lower(name)=$1 OR lower(split_part(split_part(split_part(endpoint,'://',2),'/',1),':',1))=$1`
	case "ip":
		q = `SELECT id::text FROM environments WHERE lower(split_part(split_part(split_part(endpoint,'://',2),'/',1),':',1))=$1
 OR (to_jsonb(environments) ? 'public_ip' AND lower(to_jsonb(environments)->>'public_ip')=$1)`
	default:
		return "", errors.New("unknown identifier scheme")
	}
	rows, err := db.Query(ctx, q+` LIMIT 2`, value)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) != 1 {
		return "", nil
	}
	return ids[0], nil
}
