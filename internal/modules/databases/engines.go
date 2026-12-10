package databases

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/telemetry/guard"
)

// reader takes one reading of an instance: gauges, counters and facts.
// Rates are the sampler's.
type reader interface {
	read(ctx context.Context, opt readOptions) (*Sample, error)
	close()
}

// Safety limits of every Postgres reading.
const (
	pgStatementTimeout = "2000"
	pgLockTimeout      = "1000"
	pgSizeTimeout      = "2000"
	readTimeout        = 5 * time.Second
)

// open makes a reader for an instance.
func (m *Module) open(ctx context.Context, i Instance) (reader, error) {
	switch {
	case i.Source == "core" && i.Engine == "postgres":
		return &pgReader{pool: m.DB, core: true}, nil
	case i.Source == "core":
		if m.CoreValkey == nil {
			return nil, errors.New("Core runs without Valkey")
		}
		opts := *m.CoreValkey
		opts.Name = monitorClientName
		opts.Timeout = 2 * time.Second
		return &valkeyReader{client: valkey.New(opts), engine: i.Engine}, nil
	case !i.HasLogin:
		return nil, errNoLogin
	}
	password := ""
	if i.password != "" {
		p, _, err := m.Vault.OpenFor(sealPurpose, i.ID, i.password)
		if err != nil {
			return nil, errors.New("The saved login could not be decrypted; enter it again")
		}
		password = p
	}
	host, port := i.Host, i.Port
	dial := guard.DialContext(guard.Options{AllowPrivate: i.AllowPrivate})
	if i.ThroughAgent {
		if m.Tunnel == nil {
			return nil, errors.New("Connecting through an agent is not available")
		}
		env := i.EnvironmentID
		host = "127.0.0.1"
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) { return m.Tunnel(ctx, env, port) }
	}
	if i.Engine == "postgres" {
		pool, err := pgPool(ctx, host, port, i, password, dial)
		if err != nil {
			return nil, err
		}
		return &pgReader{pool: pool, user: i.Username}, nil
	}
	opts := valkey.Options{Address: net.JoinHostPort(host, strconv.Itoa(port)), Username: i.Username, Password: password,
		Dial: dial, Name: monitorClientName, Timeout: 2 * time.Second}
	if i.TLSMode != "disable" {
		// require encrypts without checking the certificate, as libpq's
		// sslmode=require does; verify-full checks it and its name.
		opts.TLS = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: i.TLSMode == "require", ServerName: i.Host} //nolint:gosec
	}
	return &valkeyReader{client: valkey.New(opts), engine: i.Engine}, nil
}

var errNoLogin = errors.New("No monitoring login yet: add one to start sampling")

func pgQuote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// pgPool opens one connection, named WeManageIt Monitor, read-only, with
// short statement and lock timeouts. Every libpq setting that could come
// from Core's environment is set explicitly.
func pgPool(ctx context.Context, host string, port int, i Instance, password string, dial func(context.Context, string, string) (net.Conn, error)) (*pgxpool.Pool, error) {
	dbname := i.Database
	if dbname == "" {
		dbname = "postgres"
	}
	conn := strings.Join([]string{"host=" + pgQuote(host), "port=" + strconv.Itoa(port), "dbname=" + pgQuote(dbname), "user=" + pgQuote(i.Username),
		"sslmode=" + i.TLSMode, "sslcert=''", "sslkey=''", "sslrootcert=''", "sslpassword=''", "passfile=''", "target_session_attrs=any", "connect_timeout=5"}, " ")
	cc, err := pgx.ParseConfig(conn)
	if err != nil {
		// Parse errors quote the connection string: keep them out.
		return nil, errors.New("the connection settings are not valid")
	}
	cc.Password = password
	cc.Fallbacks = nil
	cc.DialFunc = dial
	cc.RuntimeParams = map[string]string{"application_name": MonitorName, "default_transaction_read_only": "on",
		"statement_timeout": pgStatementTimeout, "lock_timeout": pgLockTimeout, "idle_in_transaction_session_timeout": "10000"}
	cc.DefaultQueryExecMode = pgx.QueryExecModeExec
	cc.StatementCacheCapacity, cc.DescriptionCacheCapacity = 0, 0
	pc, err := pgxpool.ParseConfig("")
	if err != nil {
		return nil, err
	}
	pc.ConnConfig = cc
	pc.MaxConns, pc.MinConns = 1, 0
	pc.MaxConnIdleTime = 2 * time.Minute
	return pgxpool.NewWithConfig(ctx, pc)
}

type pgReader struct {
	pool *pgxpool.Pool
	// core is Core's own pool, which is never closed here.
	core  bool
	user  string
	state pgState
	now   func() time.Time
}

func (p *pgReader) close() {
	if !p.core {
		p.pool.Close()
	}
}

// pgActivity reads the server and its sessions in one statement; without
// pg_read_all_stats (part of pg_monitor) other users' sessions show no
// state, which unknown counts.
const pgActivity = `SELECT current_setting('server_version'),COALESCE(extract(epoch FROM now()-pg_postmaster_start_time()),0)::bigint,pg_is_in_recovery(),
 current_setting('max_connections')::int,current_user::text,
 COALESCE((SELECT rolsuper FROM pg_roles WHERE rolname=current_user),false) OR pg_has_role(current_user,'pg_read_all_stats','USAGE'),
 count(*) FILTER (WHERE backend_type='client backend'),count(*) FILTER (WHERE backend_type='client backend' AND state='active'),
 count(*) FILTER (WHERE backend_type='client backend' AND state='idle'),count(*) FILTER (WHERE backend_type='client backend' AND state LIKE 'idle in transaction%'),
 count(*) FILTER (WHERE backend_type='client backend' AND state IS NULL)
 FROM pg_stat_activity`

const pgDatabaseStats = `SELECT COALESCE(sum(xact_commit),0)::float8,COALESCE(sum(xact_rollback),0)::float8,COALESCE(sum(blks_read),0)::float8,COALESCE(sum(blks_hit),0)::float8,
 COALESCE(sum(tup_returned),0)::float8,COALESCE(sum(tup_fetched),0)::float8,COALESCE(sum(tup_inserted),0)::float8,COALESCE(sum(tup_updated),0)::float8,
 COALESCE(sum(tup_deleted),0)::float8,COALESCE(sum(deadlocks),0)::float8,COALESCE(sum(temp_bytes),0)::float8 FROM pg_stat_database`

func (p *pgReader) read(ctx context.Context, opt readOptions) (*Sample, error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout=`+pgStatementTimeout+`; SET LOCAL lock_timeout=`+pgLockTimeout); err != nil && p.core {
		return nil, err
	}
	s := &Sample{Engine: "postgres", Gauges: map[string]float64{}, Info: map[string]string{}, counters: map[string]float64{}}
	var recovery, readsAll bool
	var maxConn int
	var user string
	var total, active, idle, idleTx, hidden int64
	if err = tx.QueryRow(ctx, pgActivity).Scan(&s.Version, &s.UptimeSeconds, &recovery, &maxConn, &user, &readsAll, &total, &active, &idle, &idleTx, &hidden); err != nil {
		return nil, err
	}
	s.Role = "primary"
	if recovery {
		s.Role = "standby"
	}
	s.Gauges["connections"] = float64(total)
	s.Gauges["max_connections"] = float64(maxConn)
	s.Gauges["active"] = float64(active)
	s.Gauges["idle"] = float64(idle)
	s.Gauges["idle_in_transaction"] = float64(idleTx)
	s.Gauges["state_hidden"] = float64(hidden)
	s.Info["user"] = user
	if !readsAll {
		s.Missing = append(s.Missing, Missing{What: "Other sessions' state, wait events and query text, and other users' statement text", Grant: "GRANT pg_monitor TO " + quoteIdent(user) + ";"})
	}
	v := make([]float64, 11)
	if err = tx.QueryRow(ctx, pgDatabaseStats).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9], &v[10]); err != nil {
		return nil, err
	}
	for i, k := range []string{"xact_commit", "xact_rollback", "blks_read", "blks_hit", "tup_returned", "tup_fetched", "tup_inserted", "tup_updated", "tup_deleted", "deadlocks", "temp_bytes"} {
		s.counters[k] = v[i]
	}
	if err = p.readOverview(ctx, tx, s, readsAll, opt); err != nil {
		return nil, err
	}
	return s, nil
}

// readSize sums the database sizes in a savepoint with a timeout of its own:
// on a server with many or large databases it can be slow, and a slow or
// refused size must not cost the rest of the sample. On failure the last
// size read stays and the next try waits for sizeEvery.
func (p *pgReader) readSize(ctx context.Context, tx pgx.Tx) (size float64, all, ok bool) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return 0, false, false
	}
	if _, err = sp.Exec(ctx, `SET LOCAL statement_timeout=`+pgSizeTimeout); err == nil {
		err = sp.QueryRow(ctx, pgDatabaseSize).Scan(&size, &all)
	}
	if err != nil {
		_ = sp.Rollback(ctx)
		return 0, false, false
	}
	// Releasing the savepoint keeps its SET LOCAL until the transaction
	// ends, so the usual timeout goes back on for the readings after it.
	if err = sp.Commit(ctx); err != nil {
		return 0, false, false
	}
	_, _ = tx.Exec(ctx, `SET LOCAL statement_timeout=`+pgStatementTimeout)
	return size, all, true
}

// readOverview reads the rest of the overview, then, while someone
// watches, the detail.
func (p *pgReader) readOverview(ctx context.Context, tx pgx.Tx, s *Sample, readsAll bool, opt readOptions) error {
	now := time.Now
	if p.now != nil {
		now = p.now
	}
	var version, avWorkers, avMax int
	var xidAge *float64
	var freezeMax float64
	if err := tx.QueryRow(ctx, pgOverview).Scan(&version, &avWorkers, &avMax, &xidAge, &freezeMax); err != nil {
		return err
	}
	s.Gauges["autovacuum_workers"] = float64(avWorkers)
	s.Gauges["autovacuum_max_workers"] = float64(avMax)
	if xidAge != nil {
		s.Gauges["xid_age"] = *xidAge
	}
	s.Gauges["autovacuum_freeze_max_age"] = freezeMax
	// Transaction IDs wrap around after 2^31; Postgres stops accepting
	// writes shortly before.
	s.Gauges["xid_wraparound_limit"] = 1 << 31
	if p.state.sizeAt.IsZero() || now().Sub(p.state.sizeAt) >= sizeEvery {
		p.state.sizeAt = now()
		if size, all, ok := p.readSize(ctx, tx); ok {
			p.state.size, p.state.sizeAll, p.state.sizeKnown = size, all, true
		}
	}
	if p.state.sizeKnown {
		s.Gauges["database_size_bytes"] = p.state.size
		if !p.state.sizeAll {
			s.Info["database_size_partial"] = "true"
		}
	}
	v := make([]float64, 8)
	if err := tx.QueryRow(ctx, pgDatabaseMore).Scan(&v[0], &v[1]); err != nil {
		return err
	}
	s.counters["conflicts"], s.counters["temp_files"] = v[0], v[1]
	q := pgCheckpointerOld
	if version >= 170000 {
		q = pgCheckpointer17
	}
	if err := tx.QueryRow(ctx, q).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7]); err != nil {
		return err
	}
	for i, k := range []string{"checkpoints_timed", "checkpoints_requested", "checkpoint_write_ms", "checkpoint_sync_ms", "buffers_checkpoint", "buffers_clean", "maxwritten_clean", "buffers_alloc"} {
		s.counters[k] = v[i]
	}
	if version >= 140000 {
		if err := tx.QueryRow(ctx, pgWAL).Scan(&v[0], &v[1], &v[2]); err != nil {
			return err
		}
		s.counters["wal_records"], s.counters["wal_fpi"], s.counters["wal_bytes"] = v[0], v[1], v[2]
	}
	if !opt.Detail {
		return nil
	}
	if err := p.readDetail(ctx, tx, s, version, readsAll, opt); err != nil {
		return err
	}
	s.Postgres.Statements = p.readStatements(ctx, tx, now(), version)
	return nil
}

// pgDerived adds the rates that combine counters.
func pgDerived(s *Sample) {
	c, r := s.Rates["xact_commit"], s.Rates["xact_rollback"]
	if c != nil && r != nil {
		tps := *c + *r
		s.Rates["transactions"] = &tps
	} else {
		s.Rates["transactions"] = nil
	}
	s.Rates["cache_hit_ratio"] = ratio(s.Rates["blks_hit"], s.Rates["blks_read"])
	if s.Postgres != nil {
		s.Postgres.IO = ioRows(s)
	} else {
		for k := range s.Rates {
			if strings.HasPrefix(k, "io|") {
				delete(s.Rates, k)
			}
		}
	}
}

type valkeyReader struct {
	client *valkey.Client
	engine string
}

func (v *valkeyReader) close() { _ = v.client.Close() }

// Gauges and counters read from INFO.
var (
	valkeyGauges   = []string{"connected_clients", "blocked_clients", "used_memory", "maxmemory", "mem_fragmentation_ratio", "instantaneous_ops_per_sec", "instantaneous_input_kbps", "instantaneous_output_kbps"}
	valkeyCounters = []string{"total_commands_processed", "total_net_input_bytes", "total_net_output_bytes", "keyspace_hits", "keyspace_misses", "evicted_keys", "expired_keys", "rejected_connections"}
)

func (v *valkeyReader) read(ctx context.Context, _ readOptions) (*Sample, error) {
	raw, err := v.client.Monitor(ctx, "INFO")
	if err != nil {
		var refused valkey.Error
		if errors.As(err, &refused) && strings.HasPrefix(string(refused), "NOPERM") {
			return &Sample{Engine: v.engine, Missing: []Missing{{What: "INFO, which every reading needs", Grant: "ACL SETUSER <user> " + valkey.MonitorACL}}}, fmt.Errorf("the login may not run INFO: %w", err)
		}
		return nil, err
	}
	text, _ := raw.(string)
	return valkeySample(v.engine, valkey.Info(text)), nil
}

// valkeySample reads an INFO reply.
func valkeySample(engine string, info map[string]string) *Sample {
	s := &Sample{Engine: engine, Gauges: map[string]float64{}, Info: map[string]string{}, counters: map[string]float64{}}
	if ver := info["valkey_version"]; ver != "" {
		s.Engine, s.Version = "valkey", ver
	} else {
		s.Version = info["redis_version"]
	}
	s.Role = info["role"]
	s.UptimeSeconds, _ = strconv.ParseInt(info["uptime_in_seconds"], 10, 64)
	for _, k := range valkeyGauges {
		if f, err := strconv.ParseFloat(info[k], 64); err == nil {
			s.Gauges[k] = f
		}
	}
	for _, k := range valkeyCounters {
		if f, err := strconv.ParseFloat(info[k], 64); err == nil {
			s.counters[k] = f
		}
	}
	keys, expires := 0.0, 0.0
	for k, val := range info {
		if !strings.HasPrefix(k, "db") {
			continue
		}
		if _, err := strconv.Atoi(k[2:]); err != nil {
			continue
		}
		for _, part := range strings.Split(val, ",") {
			name, n, _ := strings.Cut(part, "=")
			f, _ := strconv.ParseFloat(n, 64)
			switch name {
			case "keys":
				keys += f
			case "expires":
				expires += f
			}
		}
	}
	s.Gauges["keys"] = keys
	s.Gauges["keys_with_expiry"] = expires
	for _, k := range []string{"maxmemory_policy", "aof_enabled"} {
		if val, ok := info[k]; ok {
			s.Info[k] = val
		}
	}
	return s
}

// valkeyDerived adds the hit ratio over the interval.
func valkeyDerived(s *Sample) {
	s.Rates["hit_ratio"] = ratio(s.Rates["keyspace_hits"], s.Rates["keyspace_misses"])
}
