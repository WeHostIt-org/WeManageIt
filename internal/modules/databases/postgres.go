package databases

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// PostgresDetail is what a watched Postgres sample adds to the overview's
// numbers: sessions, standbys, I/O and statements. It is live only: older
// samples in a viewer's history carry none of it, and it is never stored.
type PostgresDetail struct {
	// Sessions are rows of pg_stat_activity (Core's own reading left out),
	// longest running first, at most SessionsMax. SessionsTotal counts them
	// all.
	Sessions      []Session `json:"sessions"`
	SessionsTotal int       `json:"sessionsTotal"`
	// ReadsAllSessions is false when the login lacks pg_read_all_stats:
	// other users' sessions then show no state, wait or query.
	ReadsAllSessions bool `json:"readsAllSessions"`
	// Standbys are the standbys streaming from this server (primary).
	Standbys []Standby `json:"standbys"`
	// Receiver is this server's replication from its primary (standby).
	Receiver *Receiver `json:"receiver,omitempty"`
	// IO is pg_stat_io (Postgres 16 and later) by backend type and context,
	// per second; null rates are gaps.
	IO []IORow `json:"io,omitempty"`
	// Statements is pg_stat_statements, read at most every 10 seconds.
	Statements *Statements `json:"statements,omitempty"`
}

// Session is one server process.
type Session struct {
	PID         int    `json:"pid"`
	User        string `json:"user"`
	Database    string `json:"database"`
	Application string `json:"application"`
	// Client is the client's address and port, empty for local sockets;
	// shown only to people who may see client addresses (ClientHidden
	// says one was hidden).
	Client       string `json:"client,omitempty"`
	ClientHidden bool   `json:"clientHidden,omitempty"`
	BackendType  string `json:"backendType"`
	// State is active, idle, idle in transaction, idle in transaction
	// (aborted), fastpath function call or disabled; empty when the login
	// may not read it.
	State         string `json:"state"`
	WaitEventType string `json:"waitEventType,omitempty"`
	WaitEvent     string `json:"waitEvent,omitempty"`
	// QuerySeconds is how long the current (or last) query has run,
	// TransactionSeconds the open transaction, StateSeconds the state.
	QuerySeconds       *float64 `json:"querySeconds"`
	TransactionSeconds *float64 `json:"transactionSeconds"`
	StateSeconds       *float64 `json:"stateSeconds"`
	// BlockedBy are the sessions holding the lock this one waits for.
	BlockedBy []int `json:"blockedBy,omitempty"`
	// Waiting is the lock it waits for (mode and object).
	Waiting string `json:"waiting,omitempty"`
	// Query is the query text: raw for people who may see it, otherwise
	// with every literal masked and cut short (QueryMasked).
	Query       string `json:"query"`
	QueryMasked bool   `json:"queryMasked,omitempty"`
	// WeManageIt marks sessions a WeManageIt opened (application_name
	// starting with wemanageit, any case).
	WeManageIt bool `json:"weManageIt,omitempty"`
	// Flags are the configured thresholds the session is over:
	// long-query and idle-in-transaction.
	Flags []string `json:"flags,omitempty"`
}

// Standby is a standby streaming from this primary.
type Standby struct {
	PID          int    `json:"pid"`
	Application  string `json:"application"`
	Client       string `json:"client,omitempty"`
	ClientHidden bool   `json:"clientHidden,omitempty"`
	State        string `json:"state"`
	SyncState    string `json:"syncState"`
	// LagBytes is how far its replay is behind this server's WAL.
	LagBytes *float64 `json:"lagBytes"`
	// Lag times in seconds, as the standby reported them.
	WriteLag  *float64 `json:"writeLagSeconds"`
	FlushLag  *float64 `json:"flushLagSeconds"`
	ReplayLag *float64 `json:"replayLagSeconds"`
}

// Receiver is a standby's replication from its primary.
type Receiver struct {
	Status string `json:"status"`
	// ReplayDelaySeconds is the time since the last replayed transaction
	// committed on the primary (it grows while the primary is idle too).
	ReplayDelaySeconds *float64 `json:"replayDelaySeconds"`
	// ReplayLagBytes is how far replay is behind what was received.
	ReplayLagBytes *float64 `json:"replayLagBytes"`
}

// IORow is pg_stat_io for one backend type and context, per second.
type IORow struct {
	BackendType string   `json:"backendType"`
	Context     string   `json:"context"`
	Reads       *float64 `json:"reads"`
	Writes      *float64 `json:"writes"`
	Extends     *float64 `json:"extends"`
	Hits        *float64 `json:"hits"`
	Evictions   *float64 `json:"evictions"`
}

// Statements is pg_stat_statements.
type Statements struct {
	// Installed is false when the extension is not usable; Problem says
	// why and Setup lists the steps (never run by WeManageIt).
	Installed bool      `json:"installed"`
	Problem   string    `json:"problem,omitempty"`
	Setup     []string  `json:"setup,omitempty"`
	At        time.Time `json:"at"`
	// Items are the top statements by total time, mean time and calls
	// (up to StatementsTop of each).
	Items []Statement `json:"items"`
}

// Statement is one normalized statement of pg_stat_statements.
type Statement struct {
	ID       string  `json:"id"`
	Database string  `json:"database"`
	User     string  `json:"user"`
	Calls    float64 `json:"calls"`
	// TotalMs and MeanMs are execution time in milliseconds.
	TotalMs float64 `json:"totalMs"`
	MeanMs  float64 `json:"meanMs"`
	Rows    float64 `json:"rows"`
	// CallsPerSecond and TimeMsPerSecond are the change since the previous
	// reading; null for the first and after a reset.
	CallsPerSecond  *float64 `json:"callsPerSecond"`
	TimeMsPerSecond *float64 `json:"timeMsPerSecond"`
	Query           string   `json:"query"`
	QueryMasked     bool     `json:"queryMasked,omitempty"`
}

// Limits of the live Postgres view.
const (
	SessionsMax   = 150
	StandbysMax   = 32
	StatementsTop = 25
	ioRowsMax     = 60
	// statementsEvery and sizeEvery space out the readings that cost more
	// than the catalog counters.
	statementsEvery = 10 * time.Second
	sizeEvery       = 30 * time.Second
)

// Thresholds mark long queries and long idle transactions.
type Thresholds struct {
	LongQuery     time.Duration
	IdleInTxLimit time.Duration
}

// readOptions tell a reader what to read this time.
type readOptions struct {
	// Detail asks for sessions, standbys, I/O and statements: someone is
	// watching.
	Detail     bool
	Thresholds Thresholds
}

// pgSessions lists sessions; the blocking PIDs and the awaited lock are
// read only for sessions waiting on a lock, since pg_blocking_pids takes
// the lock manager's locks.
var pgSessions = `SELECT a.pid,COALESCE(a.usename::text,''),COALESCE(a.datname::text,''),COALESCE(a.application_name,''),
 COALESCE(host(a.client_addr)||':'||a.client_port,''),COALESCE(a.backend_type,''),COALESCE(a.state,''),COALESCE(a.wait_event_type,''),COALESCE(a.wait_event,''),
 extract(epoch FROM clock_timestamp()-a.query_start)::float8,extract(epoch FROM clock_timestamp()-a.xact_start)::float8,extract(epoch FROM clock_timestamp()-a.state_change)::float8,
 CASE WHEN a.wait_event_type='Lock' THEN pg_blocking_pids(a.pid) END,
 CASE WHEN a.wait_event_type='Lock' THEN (SELECT l.mode||' on '||CASE WHEN l.relation IS NOT NULL AND l.database=(SELECT oid FROM pg_database WHERE datname=current_database()) THEN l.relation::regclass::text ELSE l.locktype END
   FROM pg_locks l WHERE l.pid=a.pid AND NOT l.granted LIMIT 1) END,
 left(COALESCE(a.query,''),` + strconv.Itoa(rawQueryMax) + `),count(*) OVER ()
 FROM pg_stat_activity a
 WHERE a.pid<>pg_backend_pid() AND COALESCE(a.backend_type,'') NOT IN ('checkpointer','background writer','walwriter','startup','archiver','autovacuum launcher','logical replication launcher','io worker','walsummarizer','walreceiver')
 ORDER BY a.state IS NULL,a.state='idle',a.xact_start NULLS LAST,a.query_start NULLS LAST,a.pid
 LIMIT ` + strconv.Itoa(SessionsMax)

// pgOverview reads the facts every sample carries beyond pgActivity.
const pgOverview = `SELECT current_setting('server_version_num')::int,
 count(*) FILTER (WHERE backend_type='autovacuum worker'),current_setting('autovacuum_max_workers')::int,
 (SELECT max(age(datfrozenxid)) FROM pg_database)::float8,current_setting('autovacuum_freeze_max_age')::float8
 FROM pg_stat_activity`

const pgDatabaseSize = `SELECT COALESCE(sum(CASE WHEN has_database_privilege(oid,'CONNECT') THEN pg_database_size(oid) END),0)::float8,
 bool_and(has_database_privilege(oid,'CONNECT')) FROM pg_database WHERE datallowconn`

// pgConflicts and temp files come from pg_stat_database too.
const pgDatabaseMore = `SELECT COALESCE(sum(conflicts),0)::float8,COALESCE(sum(temp_files),0)::float8 FROM pg_stat_database`

// Checkpointer and background writer: Postgres 17 moved checkpoints to
// pg_stat_checkpointer.
const (
	pgCheckpointer17 = `SELECT c.num_timed::float8,c.num_requested::float8,c.write_time::float8,c.sync_time::float8,c.buffers_written::float8,
 b.buffers_clean::float8,b.maxwritten_clean::float8,b.buffers_alloc::float8 FROM pg_stat_checkpointer c,pg_stat_bgwriter b`
	pgCheckpointerOld = `SELECT checkpoints_timed::float8,checkpoints_req::float8,checkpoint_write_time::float8,checkpoint_sync_time::float8,buffers_checkpoint::float8,
 buffers_clean::float8,maxwritten_clean::float8,buffers_alloc::float8 FROM pg_stat_bgwriter`
	pgWAL = `SELECT wal_records::float8,wal_fpi::float8,wal_bytes::float8 FROM pg_stat_wal`
	pgIO  = `SELECT backend_type,context,COALESCE(sum(reads),0)::float8,COALESCE(sum(writes),0)::float8,COALESCE(sum(extends),0)::float8,COALESCE(sum(hits),0)::float8,COALESCE(sum(evictions),0)::float8
 FROM pg_stat_io GROUP BY backend_type,context
 HAVING COALESCE(sum(reads),0)+COALESCE(sum(writes),0)+COALESCE(sum(extends),0)+COALESCE(sum(hits),0)+COALESCE(sum(evictions),0)>0
 ORDER BY backend_type,context LIMIT 60`
	pgStandbys = `SELECT pid,COALESCE(application_name,''),COALESCE(host(client_addr)||':'||client_port,''),COALESCE(state,''),COALESCE(sync_state,''),
 pg_wal_lsn_diff(pg_current_wal_lsn(),replay_lsn)::float8,extract(epoch FROM write_lag)::float8,extract(epoch FROM flush_lag)::float8,extract(epoch FROM replay_lag)::float8
 FROM pg_stat_replication ORDER BY application_name,pid LIMIT 32`
	pgReceiver = `SELECT COALESCE((SELECT status FROM pg_stat_wal_receiver LIMIT 1),'not streaming'),
 extract(epoch FROM clock_timestamp()-pg_last_xact_replay_timestamp())::float8,pg_wal_lsn_diff(pg_last_wal_receive_lsn(),pg_last_wal_replay_lsn())::float8`
)

// pgStatementsSetup are the steps that make pg_stat_statements available;
// WeManageIt never changes a database setting itself.
var pgStatementsSetup = []string{
	"Add pg_stat_statements to shared_preload_libraries in postgresql.conf (for example shared_preload_libraries = 'pg_stat_statements'), or ALTER SYSTEM SET shared_preload_libraries = 'pg_stat_statements'; as a superuser.",
	"Restart PostgreSQL.",
	"In the database WeManageIt connects to, run as a superuser: CREATE EXTENSION IF NOT EXISTS pg_stat_statements;",
}

// pgState is what a Postgres reader remembers between readings.
type pgState struct {
	sizeAt     time.Time
	size       float64
	sizeAll    bool
	sizeKnown  bool
	stmtAt     time.Time
	statements *Statements
	// stmtPrev is the previous statements reading's calls and time by key.
	stmtPrev   map[string][2]float64
	stmtPrevAt time.Time
}

// readDetail reads the watched-only parts. Errors in an optional part
// (a view the server does not have, a permission) leave that part out;
// the caller still has the overview.
func (p *pgReader) readDetail(ctx context.Context, tx pgx.Tx, s *Sample, version int, readsAll bool, opt readOptions) error {
	d := &PostgresDetail{ReadsAllSessions: readsAll, Sessions: []Session{}, Standbys: []Standby{}}
	rows, err := tx.Query(ctx, pgSessions)
	if err != nil {
		return err
	}
	for rows.Next() {
		var x Session
		var blocked []int32
		var waiting *string
		var total int
		if err = rows.Scan(&x.PID, &x.User, &x.Database, &x.Application, &x.Client, &x.BackendType, &x.State, &x.WaitEventType, &x.WaitEvent,
			&x.QuerySeconds, &x.TransactionSeconds, &x.StateSeconds, &blocked, &waiting, &x.Query, &total); err != nil {
			rows.Close()
			return err
		}
		d.SessionsTotal = total
		for _, b := range blocked {
			x.BlockedBy = append(x.BlockedBy, int(b))
		}
		if waiting != nil {
			x.Waiting = *waiting
		}
		x.WeManageIt = strings.HasPrefix(strings.ToLower(x.Application), "wemanageit")
		x.Flags = sessionFlags(x, opt.Thresholds)
		d.Sessions = append(d.Sessions, x)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	if s.Role == "standby" {
		var r Receiver
		if err = tx.QueryRow(ctx, pgReceiver).Scan(&r.Status, &r.ReplayDelaySeconds, &r.ReplayLagBytes); err != nil {
			return err
		}
		d.Receiver = &r
	} else {
		rows, err = tx.Query(ctx, pgStandbys)
		if err != nil {
			return err
		}
		for rows.Next() {
			var x Standby
			if err = rows.Scan(&x.PID, &x.Application, &x.Client, &x.State, &x.SyncState, &x.LagBytes, &x.WriteLag, &x.FlushLag, &x.ReplayLag); err != nil {
				rows.Close()
				return err
			}
			d.Standbys = append(d.Standbys, x)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	if version >= 160000 {
		rows, err = tx.Query(ctx, pgIO)
		if err != nil {
			return err
		}
		for rows.Next() {
			var backend, context string
			v := make([]float64, 5)
			if err = rows.Scan(&backend, &context, &v[0], &v[1], &v[2], &v[3], &v[4]); err != nil {
				rows.Close()
				return err
			}
			for i, k := range ioOps {
				s.counters[ioKey(backend, context, k)] = v[i]
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	s.Postgres = d
	return nil
}

var ioOps = []string{"reads", "writes", "extends", "hits", "evictions"}

func ioKey(backend, context, op string) string { return "io|" + backend + "|" + context + "|" + op }

// sessionFlags marks a session over the thresholds.
func sessionFlags(x Session, t Thresholds) []string {
	var out []string
	if t.LongQuery > 0 && x.State == "active" && x.QuerySeconds != nil && *x.QuerySeconds >= t.LongQuery.Seconds() && x.BackendType == "client backend" {
		out = append(out, "long-query")
	}
	if t.IdleInTxLimit > 0 && strings.HasPrefix(x.State, "idle in transaction") && x.StateSeconds != nil && *x.StateSeconds >= t.IdleInTxLimit.Seconds() {
		out = append(out, "idle-in-transaction")
	}
	return out
}

// readStatements reads pg_stat_statements when it is time to. It runs
// last in the reading's transaction: an error there (the library not
// preloaded) ends the transaction.
func (p *pgReader) readStatements(ctx context.Context, tx pgx.Tx, now time.Time, version int) *Statements {
	st := &p.state
	if st.statements != nil && now.Sub(st.stmtAt) < statementsEvery {
		return st.statements
	}
	out := &Statements{At: now, Items: []Statement{}}
	st.stmtAt, st.statements = now, out
	if version < 130000 {
		out.Problem = "Statements need PostgreSQL 13 or later."
		return out
	}
	var schema string
	err := tx.QueryRow(ctx, `SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='pg_stat_statements'`).Scan(&schema)
	if errors.Is(err, pgx.ErrNoRows) {
		out.Problem, out.Setup = "pg_stat_statements is not installed in the database WeManageIt connects to.", pgStatementsSetup
		return out
	}
	if err != nil {
		out.Problem = "Could not check for pg_stat_statements."
		return out
	}
	q := `SELECT s.dbid::text||'.'||s.userid::text||'.'||COALESCE(s.queryid::text,''),COALESCE(d.datname::text,''),COALESCE(r.rolname::text,''),
 s.calls::float8,s.total_exec_time,s.mean_exec_time,s.rows::float8,left(COALESCE(s.query,''),2048)
 FROM (SELECT *,rank() OVER (ORDER BY total_exec_time DESC) rt,rank() OVER (ORDER BY mean_exec_time DESC) rm,rank() OVER (ORDER BY calls DESC) rc
   FROM ` + pgx.Identifier{schema, "pg_stat_statements"}.Sanitize() + `) s
 LEFT JOIN pg_database d ON d.oid=s.dbid LEFT JOIN pg_roles r ON r.oid=s.userid
 WHERE s.rt<=` + strconv.Itoa(StatementsTop) + ` OR s.rm<=` + strconv.Itoa(StatementsTop) + ` OR s.rc<=` + strconv.Itoa(StatementsTop) + `
 ORDER BY s.total_exec_time DESC LIMIT ` + strconv.Itoa(3*StatementsTop)
	rows, err := tx.Query(ctx, q)
	if err == nil {
		prev, prevAt := st.stmtPrev, st.stmtPrevAt
		next := map[string][2]float64{}
		for rows.Next() {
			var x Statement
			if err = rows.Scan(&x.ID, &x.Database, &x.User, &x.Calls, &x.TotalMs, &x.MeanMs, &x.Rows, &x.Query); err != nil {
				break
			}
			next[x.ID] = [2]float64{x.Calls, x.TotalMs}
			if before, ok := prev[x.ID]; ok && !prevAt.IsZero() {
				if dt := now.Sub(prevAt).Seconds(); dt > 0 && x.Calls >= before[0] && x.TotalMs >= before[1] {
					c, t := (x.Calls-before[0])/dt, (x.TotalMs-before[1])/dt
					x.CallsPerSecond, x.TimeMsPerSecond = &c, &t
				}
			}
			out.Items = append(out.Items, x)
		}
		rows.Close()
		if err == nil {
			err = rows.Err()
		}
		if err == nil {
			st.stmtPrev, st.stmtPrevAt = next, now
		}
	}
	if err != nil {
		out.Items = []Statement{}
		var pe *pgconn.PgError
		if errors.As(err, &pe) && strings.Contains(pe.Message, "shared_preload_libraries") {
			out.Problem, out.Setup = "pg_stat_statements is installed but not loaded: it must be in shared_preload_libraries.", pgStatementsSetup[:2]
		} else {
			out.Problem = "Could not read pg_stat_statements: " + pgMessage(err)
		}
		return out
	}
	out.Installed = true
	return out
}

// pgMessage is an error's message without its query text or values.
func pgMessage(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return fmt.Sprintf("%s (%s)", strings.TrimSuffix(pe.Message, "."), pe.Code)
	}
	return scrub(err)
}

// ioRows turns the I/O rates into rows and takes them out of the rates.
func ioRows(s *Sample) []IORow {
	byKey := map[string]*IORow{}
	var order []string
	for k, v := range s.Rates {
		if !strings.HasPrefix(k, "io|") {
			continue
		}
		parts := strings.Split(k, "|")
		delete(s.Rates, k)
		if len(parts) != 4 {
			continue
		}
		key := parts[1] + "|" + parts[2]
		row := byKey[key]
		if row == nil {
			row = &IORow{BackendType: parts[1], Context: parts[2]}
			byKey[key] = row
			order = append(order, key)
		}
		switch parts[3] {
		case "reads":
			row.Reads = v
		case "writes":
			row.Writes = v
		case "extends":
			row.Extends = v
		case "hits":
			row.Hits = v
		case "evictions":
			row.Evictions = v
		}
	}
	sort.Strings(order)
	out := make([]IORow, 0, len(order))
	for _, k := range order {
		if len(out) == ioRowsMax {
			break
		}
		out = append(out, *byKey[k])
	}
	return out
}
