// Package pgstore keeps WeManageIt's own metrics, logs and traces in
// Postgres (docs/design/observability-workspace.md §4.2): new samples in
// an hourly-partitioned head table, packed every 15 minutes into
// Gorilla-compressed two-hour chunks with 5-minute and 1-hour rollups;
// logs and spans in daily partitions. Retention drops whole partitions, so
// no table bloats and no long delete holds the pool.
package pgstore

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schema = `
CREATE TABLE obs_series(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 metric text NOT NULL,
 labels jsonb NOT NULL,
 labels_hash bytea NOT NULL UNIQUE,
 environment_id text NOT NULL DEFAULT '',
 tenant text NOT NULL DEFAULT '',
 first_seen timestamptz NOT NULL DEFAULT now(),
 last_seen timestamptz NOT NULL DEFAULT now());
CREATE INDEX obs_series_metric ON obs_series(metric);
CREATE INDEX obs_series_labels ON obs_series USING gin(labels jsonb_path_ops);
CREATE INDEX obs_series_last_seen ON obs_series(last_seen);
CREATE TABLE obs_metric_meta(metric text PRIMARY KEY, type text NOT NULL DEFAULT '', unit text NOT NULL DEFAULT '', help text NOT NULL DEFAULT '');
CREATE TABLE obs_samples_head(series_id bigint NOT NULL, ts_ms bigint NOT NULL, value float8 NOT NULL) PARTITION BY RANGE (ts_ms);
CREATE TABLE obs_exemplars(series_id bigint NOT NULL, ts_ms bigint NOT NULL, value float8 NOT NULL, labels jsonb NOT NULL) PARTITION BY RANGE (ts_ms);
CREATE TABLE obs_chunks(series_id bigint NOT NULL, start_ms bigint NOT NULL, end_ms bigint NOT NULL, n int NOT NULL, data bytea NOT NULL, PRIMARY KEY(series_id, start_ms)) PARTITION BY RANGE (start_ms);
CREATE TABLE obs_rollups(series_id bigint NOT NULL, res text NOT NULL, agg text NOT NULL, start_ms bigint NOT NULL, data bytea NOT NULL, PRIMARY KEY(series_id, res, agg, start_ms)) PARTITION BY RANGE (start_ms);
CREATE TABLE obs_compaction(signal text PRIMARY KEY, through_ms bigint NOT NULL);
CREATE TABLE obs_log_streams(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 labels jsonb NOT NULL,
 labels_hash bytea NOT NULL UNIQUE,
 environment_id text NOT NULL DEFAULT '',
 tenant text NOT NULL DEFAULT '',
 first_seen timestamptz NOT NULL DEFAULT now(),
 last_seen timestamptz NOT NULL DEFAULT now());
CREATE INDEX obs_log_streams_labels ON obs_log_streams USING gin(labels jsonb_path_ops);
CREATE SEQUENCE obs_logs_id;
CREATE TABLE obs_logs(id bigint NOT NULL DEFAULT nextval('obs_logs_id'), ts_ns bigint NOT NULL, stream_id bigint NOT NULL, severity smallint NOT NULL DEFAULT 0,
 body text NOT NULL, attrs jsonb, trace_id text NOT NULL DEFAULT '', span_id text NOT NULL DEFAULT '') PARTITION BY RANGE (ts_ns);
CREATE TABLE obs_spans(trace_id text NOT NULL, span_id text NOT NULL, parent_span_id text NOT NULL DEFAULT '', service text NOT NULL, name text NOT NULL,
 kind smallint NOT NULL DEFAULT 0, start_ns bigint NOT NULL, duration_ns bigint NOT NULL, status smallint NOT NULL DEFAULT 0, status_message text NOT NULL DEFAULT '',
 attrs jsonb, resource jsonb, events jsonb, links jsonb, environment_id text NOT NULL DEFAULT '', tenant text NOT NULL DEFAULT '') PARTITION BY RANGE (start_ns);
CREATE TABLE obs_traces(trace_id text NOT NULL, day bigint NOT NULL, start_ns bigint NOT NULL, end_ns bigint NOT NULL, root_service text NOT NULL DEFAULT '',
 root_name text NOT NULL DEFAULT '', spans int NOT NULL DEFAULT 0, errors int NOT NULL DEFAULT 0, services text[] NOT NULL DEFAULT '{}',
 environment_id text NOT NULL DEFAULT '', tenant text NOT NULL DEFAULT '', PRIMARY KEY(trace_id, day)) PARTITION BY RANGE (day);
`

// partitioned describes a partitioned table and its unit.
type partitioned struct {
	table string
	unit  time.Duration
	scale int64 // value units per millisecond: 1 for ms, 1e6 for ns
}

var (
	headParts     = partitioned{"obs_samples_head", time.Hour, 1}
	exemplarParts = partitioned{"obs_exemplars", 24 * time.Hour, 1}
	chunkParts    = partitioned{"obs_chunks", 24 * time.Hour, 1}
	rollupParts   = partitioned{"obs_rollups", 30 * 24 * time.Hour, 1}
	logParts      = partitioned{"obs_logs", 24 * time.Hour, 1e6}
	spanParts     = partitioned{"obs_spans", 24 * time.Hour, 1e6}
	traceParts    = partitioned{"obs_traces", 24 * time.Hour, 1}
)

// name returns the partition holding t.
func (p partitioned) bounds(t time.Time) (string, int64, int64) {
	start := t.UTC().Truncate(p.unit)
	if p.unit == 30*24*time.Hour {
		start = time.Date(t.UTC().Year(), t.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	end := start.Add(p.unit)
	if p.unit == 30*24*time.Hour {
		end = start.AddDate(0, 1, 0)
	}
	suffix := start.Format("20060102")
	if p.unit == time.Hour {
		suffix = start.Format("2006010215")
	}
	lo, hi := start.UnixMilli()*p.scale, end.UnixMilli()*p.scale
	if p.table == "obs_traces" {
		lo, hi = start.UnixMilli(), end.UnixMilli()
	}
	return p.table + "_p" + suffix, lo, hi
}

var partName = regexp.MustCompile(`_p(\d{8,10})$`)

// next returns the start of the partition after the one holding t.
func (p partitioned) next(t time.Time) time.Time {
	t = t.UTC()
	if p.unit == 30*24*time.Hour {
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	}
	return t.Truncate(p.unit).Add(p.unit)
}

// Migrate creates the telemetry schema and tables once (module
// observability-telemetry); module_migrations stays in Core's schema.
func Migrate(ctx context.Context, db *pgxpool.Pool) error {
	c, err := Open(ctx, db)
	if err != nil {
		return err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.observability.telemetry'))`); err != nil {
		return err
	}
	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='observability-telemetry' AND version=1)`).Scan(&applied); err != nil {
		return err
	}
	// A restored Core (a new schema) has the migration recorded but no
	// telemetry schema yet: telemetry is not part of Core's snapshots.
	var present bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_namespace WHERE nspname=$1)`, c.Schema).Scan(&present); err != nil {
		return err
	}
	if !applied || !present {
		sql := ""
		if !present {
			// Not CREATE SCHEMA IF NOT EXISTS: it needs the right to make
			// schemas even when there is nothing to make (sample data's role
			// has its schema made for it).
			sql = `CREATE SCHEMA ` + pgx.Identifier{c.Schema}.Sanitize() + `;`
		}
		sql += c.SQL(schema) + `INSERT INTO module_migrations VALUES('observability-telemetry',1) ON CONFLICT DO NOTHING;`
		if _, err := tx.Exec(ctx, sql); err != nil {
			return fmt.Errorf("telemetry schema: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// ensure creates the partitions covering [from, to].
func ensure(ctx context.Context, db *Conn, p partitioned, from, to time.Time) error {
	for t := from; !t.After(to); t = p.next(t) {
		name, lo, hi := p.bounds(t)
		q := db.Table(name)
		extra := ""
		switch p.table {
		case "obs_samples_head", "obs_exemplars":
			extra = fmt.Sprintf(`; CREATE INDEX IF NOT EXISTS %s_s ON %s(series_id, ts_ms)`, name, q)
		case "obs_logs":
			extra = fmt.Sprintf(`; CREATE INDEX IF NOT EXISTS %s_st ON %s(stream_id, ts_ns DESC, id DESC); CREATE INDEX IF NOT EXISTS %s_t ON %s(ts_ns DESC, id DESC); CREATE INDEX IF NOT EXISTS %s_tr ON %s(trace_id) WHERE trace_id <> ''`, name, q, name, q, name, q)
		case "obs_spans":
			extra = fmt.Sprintf(`; CREATE INDEX IF NOT EXISTS %s_t ON %s(trace_id); CREATE INDEX IF NOT EXISTS %s_sv ON %s(service, start_ns DESC)`, name, q, name, q)
		case "obs_traces":
			extra = fmt.Sprintf(`; CREATE INDEX IF NOT EXISTS %s_s ON %s(start_ns DESC); CREATE INDEX IF NOT EXISTS %s_r ON %s(root_service, start_ns DESC)`, name, q, name, q)
		}
		sql := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM (%d) TO (%d)%s`, q, db.Table(p.table), lo, hi, extra)
		if _, err := db.Pool.Exec(ctx, sql); err != nil {
			// Another Core may have created it at the same moment.
			if !strings.Contains(err.Error(), "already exists") {
				return fmt.Errorf("partition %s: %w", name, err)
			}
		}
	}
	return nil
}

type partition struct {
	name   string
	lo, hi int64
}

// partitions lists a table's partitions with their bounds, oldest first.
func partitions(ctx context.Context, db *Conn, table string) ([]partition, error) {
	rows, err := db.Pool.Query(ctx, `SELECT c.relname, pg_get_expr(c.relpartbound, c.oid) FROM pg_inherits i
		JOIN pg_class c ON c.oid=i.inhrelid JOIN pg_class p ON p.oid=i.inhparent
		WHERE p.relname=$1 AND p.relnamespace=(SELECT oid FROM pg_namespace WHERE nspname=$2)`, table, db.Schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []partition
	bound := regexp.MustCompile(`FROM \('?(-?\d+)'?\) TO \('?(-?\d+)'?\)`)
	for rows.Next() {
		var name, expr string
		if err := rows.Scan(&name, &expr); err != nil {
			return nil, err
		}
		m := bound.FindStringSubmatch(expr)
		if m == nil {
			continue
		}
		lo, _ := strconv.ParseInt(m[1], 10, 64)
		hi, _ := strconv.ParseInt(m[2], 10, 64)
		out = append(out, partition{name, lo, hi})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].lo < out[j].lo })
	return out, rows.Err()
}

// dropBefore drops partitions entirely older than cutoff (in the table's
// units) and returns how many it dropped.
func dropBefore(ctx context.Context, db *Conn, table string, cutoff int64) (int, error) {
	parts, err := partitions(ctx, db, table)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range parts {
		if p.hi > cutoff || !partName.MatchString(p.name) {
			continue
		}
		if _, err := db.Pool.Exec(ctx, `DROP TABLE IF EXISTS `+db.Table(p.name)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// TrigramState says whether pg_trgm could be used for log search.
type TrigramState struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Schema holds the extension's operator classes.
	Schema string `json:"-"`
}

// EnsureTrigram creates pg_trgm in the telemetry schema when possible (an
// existing installation elsewhere is used as it is).
func EnsureTrigram(ctx context.Context, db *Conn) TrigramState {
	where := func() string {
		var s string
		_ = db.Pool.QueryRow(ctx, `SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='pg_trgm' AND has_schema_privilege(n.oid,'USAGE')`).Scan(&s)
		return s
	}
	if s := where(); s != "" {
		return TrigramState{Available: true, Schema: s}
	}
	if _, err := db.Pool.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA `+pgx.Identifier{db.Schema}.Sanitize()); err != nil {
		if s := where(); s != "" {
			return TrigramState{Available: true, Schema: s}
		}
		return TrigramState{Reason: "pg_trgm could not be created (" + err.Error() + "); log search scans bounded time ranges instead"}
	}
	return TrigramState{Available: true, Schema: db.Schema}
}

// indexBodies adds the trigram index to log partitions inside the hot
// window and drops it from older ones.
func indexBodies(ctx context.Context, db *Conn, trgm string, hot time.Duration, now time.Time) error {
	parts, err := partitions(ctx, db, "obs_logs")
	if err != nil {
		return err
	}
	edge := now.Add(-hot).UnixNano()
	for _, p := range parts {
		idx := pgx.Identifier{p.name + "_b"}.Sanitize()
		if p.hi > edge {
			_, err = db.Pool.Exec(ctx, fmt.Sprintf(`CREATE INDEX IF NOT EXISTS %s ON %s USING gin(body %s.gin_trgm_ops)`, idx, db.Table(p.name), pgx.Identifier{trgm}.Sanitize()))
		} else {
			_, err = db.Pool.Exec(ctx, `DROP INDEX IF EXISTS `+db.Table(p.name+"_b"))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// IndexBodies keeps the trigram index on log partitions inside the hot
// window (at most 30 days) and removes it from older ones.
func IndexBodies(ctx context.Context, db *Conn, t TrigramState, hot time.Duration, now time.Time) error {
	if !t.Available {
		return nil
	}
	if hot > 30*24*time.Hour {
		hot = 30 * 24 * time.Hour
	}
	return indexBodies(ctx, db, t.Schema, hot, now)
}
