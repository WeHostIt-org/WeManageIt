package demo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
)

// Marker is the table that says a database holds a demo's sample data and
// nothing else.
const Marker = platform.DemoMarker

// ErrNotDemo refuses a database a demo did not make.
var ErrNotDemo = errors.New("this database already holds data that is not a demo's. A demo erases its database each time it starts, so give it an empty one of its own (docs/DEMO.md)")

// ErrDemoData refuses a demo's database to a Core that is not a demo.
var ErrDemoData = errors.New("this database holds a demo's sample data. Point Core at another database, or set WMI_DEMO=on (docs/DEMO.md)")

// Prepare empties the demo's database for a fresh copy of the sample data.
// It only ever empties a schema that carries the marker, or uses one with
// no tables at all: any other database is refused, untouched.
func Prepare(ctx context.Context, databaseURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// As a pool's address, which may carry the pool's own settings.
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return errors.New("the database's address could not be read")
	}
	conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var schema *string
	if err = tx.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return err
	}
	if schema == nil {
		return errors.New("the database has no schema for the demo to use")
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, *schema+":wmi.demo"); err != nil {
		return err
	}
	telemetry := *schema + "_telemetry"
	var tables int
	var marked bool
	if err = tx.QueryRow(ctx, `SELECT count(*), COALESCE(bool_or(c.relname=$2 AND n.nspname=$1),false) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname IN ($1,$3) AND c.relkind IN ('r','p','v','m','f','S')`, *schema, Marker, telemetry).Scan(&tables, &marked); err != nil {
		return err
	}
	if tables > 0 && !marked {
		return ErrNotDemo
	}
	name := pgx.Identifier{*schema}.Sanitize()
	if marked {
		if _, err = tx.Exec(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %s CASCADE; DROP SCHEMA %s CASCADE; CREATE SCHEMA %s`, pgx.Identifier{telemetry}.Sanitize(), name, name)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, fmt.Sprintf(`CREATE TABLE %s.%s (made_at timestamptz NOT NULL DEFAULT now())`, name, Marker)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Holds reports whether the database is a demo's.
func Holds(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}) (bool, error) {
	var found bool
	err := q.QueryRow(ctx, `SELECT to_regclass(quote_ident(current_schema())||'.`+Marker+`') IS NOT NULL`).Scan(&found)
	return found, err
}
