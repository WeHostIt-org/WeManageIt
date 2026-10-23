package pgstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Telemetry lives in its own Postgres schema, <Core's schema>_telemetry, so
// Core's database snapshots (which cover Core's schema only and refuse
// partitioned tables, identity columns and extension functions) stay
// valid and small; telemetry has its own retention, and the optional
// engines have their own backups.

// Conn is the Core pool with telemetry table names qualified by schema.
type Conn struct {
	Pool   *pgxpool.Pool
	Schema string
}

var tableRe = regexp.MustCompile(`\bobs_(series|metric_meta|samples_head|exemplars|chunks|rollups|compaction|log_streams|logs_id|logs|spans|traces)\b`)

// SQL qualifies the telemetry tables a statement names.
func (c *Conn) SQL(s string) string {
	return tableRe.ReplaceAllString(s, pgx.Identifier{c.Schema}.Sanitize()+".obs_$1")
}

// Table is a qualified table name.
func (c *Conn) Table(name string) string { return pgx.Identifier{c.Schema, name}.Sanitize() }

func (c *Conn) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return c.Pool.Exec(ctx, c.SQL(sql), args...)
}

func (c *Conn) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return c.Pool.Query(ctx, c.SQL(sql), args...)
}

func (c *Conn) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return c.Pool.QueryRow(ctx, c.SQL(sql), args...)
}

func (c *Conn) CopyFrom(ctx context.Context, t pgx.Identifier, cols []string, src pgx.CopyFromSource) (int64, error) {
	if len(t) == 1 {
		t = pgx.Identifier{c.Schema, t[0]}
	}
	return c.Pool.CopyFrom(ctx, t, cols, src)
}

func (c *Conn) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	for _, q := range b.QueuedQueries {
		q.SQL = c.SQL(q.SQL)
	}
	return c.Pool.SendBatch(ctx, b)
}

// TelemetrySchema names the telemetry schema of a Core schema, within
// Postgres' 63-byte identifier limit.
func TelemetrySchema(core string) string {
	name := core + "_telemetry"
	if len(name) <= 63 {
		return name
	}
	sum := sha256.Sum256([]byte(core))
	return core[:40] + "_" + hex.EncodeToString(sum[:4]) + "_telemetry"
}

// Open finds the telemetry schema for db (Core's schema + "_telemetry").
func Open(ctx context.Context, db *pgxpool.Pool) (*Conn, error) {
	var schema string
	if err := db.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return nil, err
	}
	return &Conn{Pool: db, Schema: TelemetrySchema(schema)}, nil
}
