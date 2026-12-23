package platform

import (
	"context"
	"sync/atomic"
)

// A Core running in demo mode (internal/demo, docs/DEMO.md) makes its whole
// database read-only once the sample data is in place: every session the
// pool hands out runs with default_transaction_read_only on, so PostgreSQL
// itself refuses a write whichever handler tries it. Only work that carries
// AllowWrites (the demo's own upkeep of its sample data) still writes; a
// request never carries it.

var databaseReadOnly atomic.Bool

type writesKey struct{}

// SetDatabaseReadOnly turns the read-only database on or off for every
// connection the pool hands out from now on.
func SetDatabaseReadOnly(on bool) { databaseReadOnly.Store(on) }

// DatabaseReadOnly reports whether the database is read-only for ctx.
func DatabaseReadOnly(ctx context.Context) bool {
	return databaseReadOnly.Load() && ctx.Value(writesKey{}) == nil
}

// AllowWrites marks work that may write to a read-only database.
func AllowWrites(ctx context.Context) context.Context {
	return context.WithValue(ctx, writesKey{}, true)
}

// readOnlyKey is where a pooled connection remembers whether its session is
// read-only.
const readOnlyKey = "wmi.readonly"

// DemoMarker is the table that marks a database (or a schema) as holding
// only a demo's or the sample data view's invented data, which may be
// erased. An ordinary Core refuses such a database.
const DemoMarker = "demo_instance"
