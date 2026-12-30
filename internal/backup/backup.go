// Package backup writes and restores snapshots of Core's PostgreSQL schema.
//
// A snapshot is a plain SQL script, normally gzip-compressed: sequences and
// tables, their rows as COPY blocks, then constraints, indexes and sequence
// positions, in the order pg_dump uses. Restore reads the same script, so a
// snapshot also loads with `gunzip -c file | psql`. Only the objects Core
// creates are covered (tables, sequences, constraints and indexes); a schema
// with views, functions or triggers is refused rather than copied partly,
// except the few Core installs again on every start (see recreated).
package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Header identifies a snapshot. It is the first line of every script.
const Header = "-- WeManageIt database snapshot"

// Summary describes a snapshot. Dump writes it as the script's last line,
// which Inspect and Restore use to tell a complete snapshot from a cut one.
type Summary struct {
	Format  int       `json:"format"`
	Version string    `json:"version"`
	Created time.Time `json:"created"`
	Tables  int       `json:"tables"`
	Rows    int64     `json:"rows"`
}

type column struct {
	name, kind, def string
	notNull         bool
	generated       bool
}

type table struct {
	name    string
	columns []column
}

type sequence struct {
	name, kind, owner, column  string
	start, increment, min, max int64
	cache                      int64
	cycle                      bool
}

func ident(name string) string { return pgx.Identifier{name}.Sanitize() }

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// recreated are the functions, triggers and views Core installs again on every
// start (the auth module's case-insensitive usernames, the approvals
// module's record of administrators who stop being one, and the live
// module's change notifications). Snapshots leave them out; Core puts them
// back when it starts after a restore.
var recreated = map[string]bool{
	// The Owners and Admins of resellers (internal/tenancy).
	"view tenant_reseller_managers": true,
	"function wmi_username_unique":  true,
	"trigger users_username_unique": true,
	"function wmi_admin_changed":    true,
	"trigger users_admin_changed":   true,
	"function wmi_live_row":         true,
	"function wmi_live_table":       true,
	"function wmi_live_job":         true,
	"trigger jobs_live":             true,
	"trigger vuln_plans_live":       true,
	"trigger vuln_runs_live":        true,
	"trigger vuln_findings_live":    true,
	"trigger vuln_links_live":       true,
}

// quotaObject reports the tenant quota functions and triggers (wmi_quota_*,
// docs/TENANCY.md "Quotas"), which Core also installs again on every start.
// A snapshot leaves them out, so a restore loads every row without counting
// it against a limit (a snapshot may hold more than a limit lowered since),
// and Core puts them back when it next starts.
func quotaObject(kind, name string) bool {
	return (kind == "function" || kind == "trigger") && strings.HasPrefix(name, "wmi_quota_")
}

// TenancyPolicies are the row-level security policies internal/tenancy
// puts on the tables it registers (tenancy_tables), again on every start.
// A snapshot leaves policies out; Core puts these back when it starts after
// a restore. Any other policy would be lost, so the schema may not hold
// one (unsupported). internal/tenancy's tests keep this list in step.
var TenancyPolicies = map[string]bool{
	"tenant_audit": true, "tenant_enforce": true, "tenant_shared_audit": true, "tenant_shared_enforce": true,
}

// derived are tables Core rebuilds from the others (the search index):
// snapshots leave them out, with their sequences and indexes, and Core
// recreates them empty on start and rebuilds them.
var derived = map[string]bool{
	"search_docs": true, "search_outbox": true, "search_state": true, "search_recent": true, "search_blind": true,
}

// rebuiltIndex reports an index Core creates again: the _wmi_trgm indexes
// name pg_trgm's schema and the _wmi_vec indexes (a vector store's, built
// on its next use) pgvector's, which the database a snapshot is restored
// into may not have.
func rebuiltIndex(name string) bool {
	return strings.HasSuffix(name, "_wmi_trgm") || strings.HasSuffix(name, "_wmi_vec")
}

// skipped lists the derived tables and rebuilt indexes, for the queries
// below.
func skipped() (tables string, suffixes []string) {
	names := make([]string, 0, len(derived))
	for n := range derived {
		names = append(names, literal(n))
	}
	return "(" + strings.Join(names, ",") + ")", []string{"%\\_wmi\\_trgm", "%\\_wmi\\_vec"}
}

// unsupported reports objects in the schema that a snapshot would not carry.
// Objects that belong to an extension (pg_trgm's functions when it was
// created in Core's schema) are the extension's, not the schema's.
func unsupported(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT kind,name FROM (
 SELECT 'view' AS kind,c.relname::text AS name FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('v','m','f','p')
 UNION ALL SELECT 'function',p.proname::text FROM pg_proc p WHERE p.pronamespace=current_schema()::regnamespace
  AND NOT EXISTS(SELECT 1 FROM pg_depend d WHERE d.classid='pg_proc'::regclass AND d.objid=p.oid AND d.deptype='e')
 UNION ALL SELECT 'trigger',t.tgname::text FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid WHERE c.relnamespace=current_schema()::regnamespace AND NOT t.tgisinternal
 UNION ALL SELECT 'type',t.typname::text FROM pg_type t WHERE t.typnamespace=current_schema()::regnamespace AND t.typtype IN ('e','d','c') AND t.typrelid=0
  AND NOT EXISTS(SELECT 1 FROM pg_depend d WHERE d.classid='pg_type'::regclass AND d.objid=t.oid AND d.deptype='e')
 UNION ALL SELECT 'generated column',c.relname||'.'||a.attname FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid
  WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r' AND a.attnum>0 AND NOT a.attisdropped AND (a.attidentity<>'' OR a.attgenerated NOT IN ('','s'))
) o ORDER BY 1,2`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name string
		if err = rows.Scan(&kind, &name); err != nil {
			return err
		}
		if !recreated[kind+" "+name] && !quotaObject(kind, name) {
			return fmt.Errorf("the schema contains a %s (%s), which snapshots do not cover", kind, name)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	return policies(ctx, tx)
}

// policies reports a row-level security policy that internal/tenancy would
// not put back after a restore: one it does not name, or one on a table it
// has not registered.
func policies(ctx context.Context, tx pgx.Tx) error {
	var registry bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('tenancy_tables') IS NOT NULL`).Scan(&registry); err != nil {
		return err
	}
	registered := `true`
	if registry {
		registered = `EXISTS(SELECT 1 FROM tenancy_tables r WHERE r.name=c.relname)`
	}
	rows, err := tx.Query(ctx, `SELECT c.relname::text,p.polname::text,`+registered+` FROM pg_policy p JOIN pg_class c ON c.oid=p.polrelid
 WHERE c.relnamespace=current_schema()::regnamespace ORDER BY 1,2`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var table, name string
		var ok bool
		if err = rows.Scan(&table, &name, &ok); err != nil {
			return err
		}
		if !TenancyPolicies[name] || !ok {
			return fmt.Errorf("the schema contains a policy (%s on %s), which snapshots do not cover", name, table)
		}
	}
	return rows.Err()
}

func tables(ctx context.Context, tx pgx.Tx) ([]table, error) {
	rows, err := tx.Query(ctx, `SELECT c.relname,a.attname,format_type(a.atttypid,a.atttypmod),a.attnotnull,COALESCE(pg_get_expr(d.adbin,d.adrelid),''),a.attgenerated='s'
 FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
 LEFT JOIN pg_attrdef d ON d.adrelid=c.oid AND d.adnum=a.attnum
 WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r' ORDER BY c.relname,a.attnum`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []table{}
	for rows.Next() {
		var name string
		var c column
		if err = rows.Scan(&name, &c.name, &c.kind, &c.notNull, &c.def, &c.generated); err != nil {
			return nil, err
		}
		if derived[name] {
			continue
		}
		if len(out) == 0 || out[len(out)-1].name != name {
			out = append(out, table{name: name})
		}
		out[len(out)-1].columns = append(out[len(out)-1].columns, c)
	}
	return out, rows.Err()
}

func sequences(ctx context.Context, tx pgx.Tx) ([]sequence, error) {
	rows, err := tx.Query(ctx, `SELECT c.relname,format_type(s.seqtypid,NULL),s.seqstart,s.seqincrement,s.seqmin,s.seqmax,s.seqcache,s.seqcycle,
 COALESCE(t.relname::text,''),COALESCE(a.attname::text,'')
 FROM pg_class c JOIN pg_sequence s ON s.seqrelid=c.oid
 LEFT JOIN pg_depend d ON d.objid=c.oid AND d.classid='pg_class'::regclass AND d.refclassid='pg_class'::regclass AND d.deptype='a'
 LEFT JOIN pg_class t ON t.oid=d.refobjid LEFT JOIN pg_attribute a ON a.attrelid=d.refobjid AND a.attnum=d.refobjsubid
 WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='S' ORDER BY c.relname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sequence{}
	for rows.Next() {
		var s sequence
		if err = rows.Scan(&s.name, &s.kind, &s.start, &s.increment, &s.min, &s.max, &s.cache, &s.cycle, &s.owner, &s.column); err != nil {
			return nil, err
		}
		if derived[s.owner] {
			continue
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// definitions returns constraints (primary, unique, check and exclusion),
// then unique indexes that back no constraint, then foreign keys, then the
// other indexes. A foreign key may reference columns whose uniqueness comes
// from a plain unique index (sessions.id), so those indexes come first.
func definitions(ctx context.Context, tx pgx.Tx) ([]string, error) {
	tables, suffixes := skipped()
	rows, err := tx.Query(ctx, `SELECT stmt FROM (
 SELECT CASE WHEN co.contype='f' THEN 3 ELSE 1 END AS phase,c.relname AS rel,co.conname AS name,
  'ALTER TABLE ONLY '||quote_ident(c.relname)||' ADD CONSTRAINT '||quote_ident(co.conname)||' '||pg_get_constraintdef(co.oid)||';' AS stmt
  FROM pg_constraint co JOIN pg_class c ON c.oid=co.conrelid
  WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r' AND co.contype IN ('p','u','c','x','f')
 UNION ALL
 -- Index definitions always name the table with its schema; snapshots
 -- restore into whatever schema is current.
 SELECT CASE WHEN x.indisunique THEN 2 ELSE 4 END,c.relname,i.relname,replace(pg_get_indexdef(x.indexrelid),' ON '||quote_ident(current_schema())||'.',' ON ')||';'
  FROM pg_index x JOIN pg_class i ON i.oid=x.indexrelid JOIN pg_class c ON c.oid=x.indrelid
  WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r'
  AND NOT EXISTS(SELECT 1 FROM pg_constraint co WHERE co.conindid=x.indexrelid AND co.contype IN ('p','u','x'))
  AND i.relname NOT LIKE '`+suffixes[0]+`' AND i.relname NOT LIKE '`+suffixes[1]+`'
) d WHERE rel NOT IN `+tables+` ORDER BY phase,rel,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Dump writes a snapshot of the connection's current schema to w as plain
// SQL. It reads everything in one repeatable-read transaction, so the
// snapshot is consistent while Core keeps running.
func Dump(ctx context.Context, conn *pgx.Conn, w io.Writer, version string) (Summary, error) {
	summary := Summary{Format: 1, Version: version, Created: time.Now().UTC().Truncate(time.Second)}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return summary, err
	}
	defer tx.Rollback(ctx)
	if err = unsupported(ctx, tx); err != nil {
		return summary, err
	}
	list, err := tables(ctx, tx)
	if err != nil {
		return summary, err
	}
	if len(list) == 0 {
		return summary, errors.New("the database has no tables to back up")
	}
	seqs, err := sequences(ctx, tx)
	if err != nil {
		return summary, err
	}
	defs, err := definitions(ctx, tx)
	if err != nil {
		return summary, err
	}
	summary.Tables = len(list)
	out := bufio.NewWriterSize(w, 64<<10)
	fmt.Fprintf(out, "%s\n-- format: %d\n-- version: %s\n-- created: %s\n-- tables: %d\n\n", Header, summary.Format, version, summary.Created.Format(time.RFC3339), summary.Tables)
	fmt.Fprint(out, "SET client_encoding = 'UTF8';\nSET standard_conforming_strings = on;\nSET check_function_bodies = false;\n\n")
	for _, s := range seqs {
		cycle := "NO CYCLE"
		if s.cycle {
			cycle = "CYCLE"
		}
		fmt.Fprintf(out, "CREATE SEQUENCE %s AS %s START WITH %d INCREMENT BY %d MINVALUE %d MAXVALUE %d CACHE %d %s;\n", ident(s.name), s.kind, s.start, s.increment, s.min, s.max, s.cache, cycle)
	}
	for _, t := range list {
		cols := make([]string, len(t.columns))
		for i, c := range t.columns {
			cols[i] = "    " + ident(c.name) + " " + c.kind
			if c.generated {
				cols[i] += " GENERATED ALWAYS AS (" + c.def + ") STORED"
			} else if c.def != "" {
				cols[i] += " DEFAULT " + c.def
			}
			if c.notNull {
				cols[i] += " NOT NULL"
			}
		}
		fmt.Fprintf(out, "\nCREATE TABLE %s (\n%s\n);\n", ident(t.name), strings.Join(cols, ",\n"))
	}
	for _, t := range list {
		names := make([]string, 0, len(t.columns))
		for _, c := range t.columns {
			if !c.generated {
				names = append(names, ident(c.name))
			}
		}
		copy := fmt.Sprintf("COPY %s (%s)", ident(t.name), strings.Join(names, ", "))
		fmt.Fprintf(out, "\n%s FROM stdin;\n", copy)
		if err = out.Flush(); err != nil {
			return summary, err
		}
		tag, err := tx.Conn().PgConn().CopyTo(ctx, out, copy+" TO STDOUT")
		if err != nil {
			return summary, fmt.Errorf("copy %s: %w", t.name, err)
		}
		summary.Rows += tag.RowsAffected()
		fmt.Fprint(out, "\\.\n")
	}
	fmt.Fprintln(out)
	for _, s := range seqs {
		var last int64
		var called bool
		if err = tx.QueryRow(ctx, `SELECT last_value,is_called FROM `+ident(s.name)).Scan(&last, &called); err != nil {
			return summary, err
		}
		if s.owner != "" {
			fmt.Fprintf(out, "ALTER SEQUENCE %s OWNED BY %s.%s;\n", ident(s.name), ident(s.owner), ident(s.column))
		}
		fmt.Fprintf(out, "SELECT pg_catalog.setval(%s, %d, %t);\n", literal(ident(s.name)), last, called)
	}
	for _, d := range defs {
		fmt.Fprintln(out, d)
	}
	meta, _ := json.Marshal(summary)
	fmt.Fprintf(out, "\n-- summary: %s\n", meta)
	if err = out.Flush(); err != nil {
		return summary, err
	}
	return summary, tx.Commit(ctx)
}

// WriteGzip writes a gzip-compressed snapshot.
func WriteGzip(ctx context.Context, conn *pgx.Conn, w io.Writer, version string) (Summary, error) {
	zw := gzip.NewWriter(w)
	zw.Name = "wemanageit.sql"
	zw.ModTime = time.Now().UTC()
	summary, err := Dump(ctx, conn, zw, version)
	if err != nil {
		return summary, err
	}
	return summary, zw.Close()
}

// Reader returns a reader for a snapshot that may be gzip-compressed.
func Reader(r io.Reader) (io.Reader, error) {
	b := bufio.NewReaderSize(r, 64<<10)
	magic, err := b.Peek(2)
	if err != nil {
		return nil, errors.New("the file is not a WeManageIt snapshot")
	}
	if magic[0] == 0x1f && magic[1] == 0x8b {
		z, err := gzip.NewReader(b)
		if err != nil {
			return nil, err
		}
		return z, nil
	}
	return b, nil
}

// Inspect reads a snapshot's header and the summary from its last line,
// verifying the whole stream (and its gzip checksum) on the way.
func Inspect(r io.Reader) (Summary, error) {
	var s Summary
	plain, err := Reader(r)
	if err != nil {
		return s, err
	}
	in := bufio.NewReaderSize(plain, 64<<10)
	first, err := in.ReadString('\n')
	if err != nil || strings.TrimRight(first, "\r\n") != Header {
		return s, errors.New("the file is not a WeManageIt snapshot")
	}
	last := ""
	for {
		line, err := in.ReadString('\n')
		if strings.HasPrefix(line, "-- summary: ") {
			last = line
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return s, err
		}
	}
	if last == "" || json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(last), "-- summary: ")), &s) != nil {
		return s, errors.New("the snapshot is incomplete")
	}
	return s, nil
}

// copyData yields the rows of one COPY block and stops at its terminator.
type copyData struct {
	in   *bufio.Reader
	buf  []byte
	done bool
}

func (c *copyData) Read(p []byte) (int, error) {
	for len(c.buf) == 0 {
		if c.done {
			return 0, io.EOF
		}
		line, err := c.in.ReadBytes('\n')
		if bytes.Equal(bytes.TrimRight(line, "\r\n"), []byte(`\.`)) {
			c.done = true
			return 0, io.EOF
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return 0, errors.New("the snapshot ends inside a table's rows")
			}
			return 0, err
		}
		c.buf = line
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

// drain skips the rest of a COPY block, for example after a failed copy.
func (c *copyData) drain() {
	for !c.done {
		if _, err := c.Read(make([]byte, 32<<10)); err != nil {
			return
		}
	}
}

// Restore replaces every table and sequence in the connection's current
// schema with the snapshot's, in one transaction: on any error nothing
// changes. The caller must make sure Core is not running. Dropping and
// creating every table holds about 18,000 locks for Core's full schema, more
// than PostgreSQL's default lock table (64 per transaction times 100
// connections) holds, so max_locks_per_transaction must be raised. Whatever
// still uses the tables (a standby Core, a report) can deadlock with the
// drop; it is then given way to and the drop tried again.
func Restore(ctx context.Context, conn *pgx.Conn, r io.Reader) (Summary, error) {
	summary, err := restore(ctx, conn, r)
	if tooManyLocks(err) {
		err = fmt.Errorf("%w. The restore replaces every table in one transaction, which holds more locks than PostgreSQL allows by default. Raise max_locks_per_transaction to 256 or more on the PostgreSQL server, restart it and restore again", err)
	}
	if deadlocked(err) {
		err = fmt.Errorf("%w. Another program keeps using these tables. Stop every Core on this database, standby ones too, and restore again", err)
	}
	return summary, err
}

// tooManyLocks reports PostgreSQL running out of lock table space
// (max_locks_per_transaction), as opposed to running out of memory.
func tooManyLocks(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "53200" && strings.Contains(pgErr.Hint, "max_locks_per_transaction")
}

// deadlocked reports a transaction PostgreSQL ended to resolve a deadlock.
func deadlocked(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

// dropAttempts is how often the drop of the old tables may lose a deadlock,
// with a growing pause of 100 ms to 1 s between attempts.
const dropAttempts = 10

// dropAll drops every table and sequence of the current schema. A drop takes
// its locks one table at a time, so it can deadlock with a transaction that
// uses several of them. Each attempt is a savepoint: undoing it frees its
// locks, so the other transaction can finish. Once it succeeds, tx holds
// every table and nothing can deadlock with the rest of the restore.
func dropAll(ctx context.Context, tx pgx.Tx) error {
	for attempt := 1; ; attempt++ {
		err := pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) error { return drop(ctx, tx) })
		if err == nil || !deadlocked(err) || attempt == dropAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(time.Duration(attempt)*100*time.Millisecond, time.Second)):
		}
	}
}

func drop(ctx context.Context, tx pgx.Tx) error {
	for _, o := range []struct{ kind, sql, options string }{{"r", "DROP TABLE ", " CASCADE"}, {"S", "DROP SEQUENCE ", ""}} {
		rows, err := tx.Query(ctx, `SELECT quote_ident(relname) FROM pg_class WHERE relnamespace=current_schema()::regnamespace AND relkind::text=$1 ORDER BY relname`, o.kind)
		if err != nil {
			return err
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(names) == 0 {
			continue
		}
		if _, err = tx.Exec(ctx, o.sql+strings.Join(names, ",")+o.options); err != nil {
			return err
		}
	}
	return nil
}

func restore(ctx context.Context, conn *pgx.Conn, r io.Reader) (Summary, error) {
	var summary Summary
	plain, err := Reader(r)
	if err != nil {
		return summary, err
	}
	in := bufio.NewReaderSize(plain, 256<<10)
	first, err := in.ReadString('\n')
	if err != nil || strings.TrimRight(first, "\r\n") != Header {
		return summary, errors.New("the file is not a WeManageIt snapshot")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return summary, err
	}
	defer tx.Rollback(ctx)
	if err = unsupported(ctx, tx); err != nil {
		return summary, fmt.Errorf("cannot replace the current schema: %w", err)
	}
	if err = dropAll(ctx, tx); err != nil {
		return summary, err
	}
	var statement strings.Builder
	complete := false
	for {
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return summary, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		switch {
		case statement.Len() == 0 && strings.HasPrefix(trimmed, "-- summary: "):
			if json.Unmarshal([]byte(strings.TrimPrefix(trimmed, "-- summary: ")), &summary) == nil {
				complete = true
			}
		case statement.Len() == 0 && (trimmed == "" || strings.HasPrefix(trimmed, "--")):
		default:
			statement.WriteString(line)
			if !strings.HasSuffix(strings.TrimSpace(trimmed), ";") {
				break
			}
			sql := strings.TrimSpace(statement.String())
			statement.Reset()
			if strings.HasPrefix(sql, "COPY ") && strings.HasSuffix(sql, " FROM stdin;") {
				data := &copyData{in: in}
				_, copyErr := tx.Conn().PgConn().CopyFrom(ctx, data, strings.TrimSuffix(sql, " FROM stdin;")+" FROM STDIN")
				if copyErr != nil {
					data.drain()
					return summary, fmt.Errorf("%s: %w", strings.Fields(sql)[1], copyErr)
				}
				continue
			}
			if _, err := tx.Exec(ctx, sql); err != nil {
				return summary, fmt.Errorf("%s: %w", firstLine(sql), err)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	if statement.Len() > 0 || !complete {
		return summary, errors.New("the snapshot is incomplete")
	}
	return summary, tx.Commit(ctx)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}

// Copy replaces the destination's current schema with the source's.
func Copy(ctx context.Context, source, destination *pgx.Conn, version string) (Summary, error) {
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := Dump(ctx, source, writer, version)
		writer.CloseWithError(err)
		done <- err
	}()
	summary, err := Restore(ctx, destination, reader)
	reader.CloseWithError(errors.New("restore stopped"))
	if dumpErr := <-done; dumpErr != nil && err != nil {
		return summary, fmt.Errorf("read the source: %w", dumpErr)
	}
	return summary, err
}
