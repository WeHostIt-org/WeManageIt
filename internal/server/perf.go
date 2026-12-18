package server

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/performance"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/valkey"
)

// newPerfLayer is Core's performance layer on Valkey (docs/PERFORMANCE.md):
// nil without Valkey (tests, and tools that build a Core without serving
// it), which leaves every path as it was. Batched writes always go to
// Core's Valkey; cached answers and live state go to the cache instance
// when one is configured (Options.ValkeyCache), and to the same Valkey
// otherwise.
func newPerfLayer(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, opts Options, settings func() perfcache.Settings) (*perfcache.Layer, performance.Connection, error) {
	conn := performance.Connection{}
	if opts.Valkey == nil {
		return nil, conn, nil
	}
	var schema string
	if err := db.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return nil, conn, err
	}
	prefix := "wmi:" + schema + ":"
	pool := func(o valkey.Options, name string) *valkey.Pool {
		// A Valkey that does not answer quickly costs a page at most this
		// before Core takes the direct path.
		o.Timeout = time.Second
		o.Name = prefix + name
		return valkey.NewPool(o, 4)
	}
	l := &perfcache.Layer{
		Prefix:   prefix,
		Data:     pool(*opts.Valkey, "perf"),
		Seal:     vault.SealFor,
		Open:     vault.OpenFor,
		KeyMAC:   vault.Derive("perfcache.keys"),
		Settings: settings,
	}
	l.Cache = l.Data
	conn = performance.Connection{Configured: true, Password: opts.Valkey.Password != "", TLS: opts.Valkey.TLS != nil}
	if opts.ValkeyCache != nil {
		l.Cache, l.Separate = pool(*opts.ValkeyCache, "perf-cache"), true
		conn.Separate, conn.CachePassword, conn.CacheTLS = true, opts.ValkeyCache.Password != "", opts.ValkeyCache.TLS != nil
	}
	return l, conn, nil
}
