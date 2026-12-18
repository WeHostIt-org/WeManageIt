package agent

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/crowdsecconf"
	"wemanageit/internal/platform"
)

// A Local API that keeps its data in PostgreSQL is backed up with pg_dump
// (custom format, while CrowdSec keeps running) and restored with
// pg_restore in one transaction, after a dump of the database as it was is
// kept in the change's journal. Only on the host (-host-root) where
// pg_dump and pg_restore are installed; the connection comes from
// CrowdSec's own config.yaml, each value checked, the password passed in
// the environment and never as an argument, logged or returned.

// pgDumpHeader starts every custom-format dump.
var pgDumpHeader = []byte("PGDMP")

// pgConn is how CrowdSec reaches its PostgreSQL database.
type pgConn struct {
	Host, Port, User, Password, DB, SSLMode string
	// SSLCert, SSLKey and SSLRootCert are CrowdSec's own TLS file
	// settings; root's own client certificates are never used.
	SSLCert, SSLKey, SSLRootCert string
}

var (
	pgHostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
	pgSocket   = regexp.MustCompile(`^/[A-Za-z0-9/_.-]{1,200}$`)
	pgIdent    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,62}$`)
	pgSSLModes = map[string]bool{"": true, "disable": true, "allow": true, "prefer": true, "require": true, "verify-ca": true, "verify-full": true}
)

// postgresConfig reads the PostgreSQL connection from config.yaml: ok is
// false when the Local API does not use PostgreSQL. Every value is checked
// before it goes near a command.
func postgresConfig(config []byte) (c pgConn, ok bool, err error) {
	var doc struct {
		DB struct {
			Type     string `yaml:"type"`
			User     string `yaml:"user"`
			Password string `yaml:"password"`
			DBName   string `yaml:"db_name"`
			Host     string `yaml:"host"`
			Port     any    `yaml:"port"`
			SSLMode  string `yaml:"sslmode"`
			SSLCert  string `yaml:"sslcert"`
			SSLKey   string `yaml:"sslkey"`
			SSLRoot  string `yaml:"sslrootcert"`
		} `yaml:"db_config"`
	}
	if yaml.Unmarshal(config, &doc) != nil {
		return c, false, nil
	}
	switch strings.ToLower(doc.DB.Type) {
	case "postgres", "postgresql", "pgx":
	default:
		return c, false, nil
	}
	d := doc.DB
	c = pgConn{Host: d.Host, User: d.User, Password: d.Password, DB: d.DBName, SSLMode: d.SSLMode, Port: "5432", SSLCert: d.SSLCert, SSLKey: d.SSLKey, SSLRootCert: d.SSLRoot}
	for _, f := range []string{c.SSLCert, c.SSLKey, c.SSLRootCert} {
		if f != "" && (!pgSocket.MatchString(f) || strings.Contains(f, "..")) {
			return c, true, errors.New("A PostgreSQL TLS file in config.yaml is not a plain absolute path")
		}
	}
	switch p := d.Port.(type) {
	case nil:
	case int:
		c.Port = strconv.Itoa(p)
	case string:
		if p != "" {
			c.Port = p
		}
	default:
		return c, true, errors.New("The PostgreSQL port in config.yaml is not a number")
	}
	if n, err := strconv.Atoi(c.Port); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != c.Port {
		return c, true, errors.New("The PostgreSQL port in config.yaml is not a port number")
	}
	if c.Host == "" {
		c.Host = "localhost"
	}
	switch {
	case strings.HasPrefix(c.Host, "/"):
		if !pgSocket.MatchString(c.Host) || strings.Contains(c.Host, "..") {
			return c, true, errors.New("The PostgreSQL socket directory in config.yaml is not a plain path")
		}
	case !pgHostName.MatchString(c.Host) || strings.Contains(c.Host, ".."):
		return c, true, errors.New("The PostgreSQL host in config.yaml is not a plain host name or address")
	}
	if !pgIdent.MatchString(c.User) || !pgIdent.MatchString(c.DB) {
		return c, true, errors.New("The PostgreSQL user or database name in config.yaml is not a plain name")
	}
	if !pgSSLModes[c.SSLMode] {
		return c, true, errors.New("The PostgreSQL sslmode in config.yaml is not one PostgreSQL knows")
	}
	if len(c.Password) > 1024 || strings.ContainsAny(c.Password, "\x00\r\n") {
		return c, true, errors.New("The PostgreSQL password in config.yaml cannot be passed on")
	}
	return c, true, nil
}

// pgArgs are the connection arguments, each its own argument with its
// value attached, never the password.
func (c pgConn) args() []string {
	return []string{"--host=" + c.Host, "--port=" + c.Port, "--username=" + c.User, "--dbname=" + c.DB, "--no-password"}
}

// pgTime bounds one pg_dump or pg_restore; pgReplaceTime a whole
// PostgreSQL restore (stop, keep the current database, restore, start).
const (
	pgTime        = 5 * time.Minute
	pgReplaceTime = 3*pgTime + 2*time.Minute
)

// pgNoFile is where libpq looks for files root may have (~/.pgpass,
// ~/.postgresql client certificates, a service file) instead: nowhere.
const pgNoFile = "/nonexistent/wemanageit-no-file"

// hostPG gives a host engine its pg_dump and pg_restore when the host has
// them.
func (c *Client) hostPG(e *csEngine, root string) {
	if bin, ok := hostBinaryPath(root, "pg_dump"); ok {
		e.pgDump = func(ctx context.Context, conn pgConn) ([]byte, error) {
			args := append([]string{"--format=custom", "--no-owner", "--no-privileges"}, conn.args()...)
			out, err := c.runPG(ctx, root, bin, conn, args, nil)
			if err != nil {
				return nil, err
			}
			if !bytes.HasPrefix(out, pgDumpHeader) {
				return nil, errors.New("pg_dump did not write a custom-format dump")
			}
			return out, nil
		}
	}
	if bin, ok := hostBinaryPath(root, "pg_restore"); ok {
		e.pgRestore = func(ctx context.Context, conn pgConn, dump []byte) error {
			args := append([]string{"--clean", "--if-exists", "--no-owner", "--no-privileges", "--single-transaction", "--exit-on-error"}, conn.args()...)
			_, err := c.runPG(ctx, root, bin, conn, args, dump)
			return err
		}
	}
	if bin, ok := hostBinaryPath(root, "psql"); ok {
		e.pgSuper = func(ctx context.Context, conn pgConn) (bool, error) {
			args := append([]string{"--no-psqlrc", "--tuples-only", "--no-align", "--command=SELECT rolsuper FROM pg_roles WHERE rolname = current_user"}, conn.args()...)
			out, err := c.runPG(ctx, root, bin, conn, args, nil)
			if err != nil {
				return false, err
			}
			switch strings.TrimSpace(string(out)) {
			case "f":
				return false, nil
			case "t":
				return true, nil
			}
			return false, errors.New("psql gave no answer")
		}
	}
}

// runPG runs pg_dump, pg_restore or psql on the host by its absolute path:
// never through a shell, the password in PGPASSWORD, no HOME (root's
// ~/.pgpass, client certificates and service files are not used; only
// CrowdSec's own TLS file settings), standard output bounded by
// csDatabaseMax, and errors one line with the password taken out.
func (c *Client) runPG(ctx context.Context, root, binary string, conn pgConn, args []string, stdin []byte) ([]byte, error) {
	argv := append([]string{binary}, args...)
	if root != "/" {
		argv = append([]string{"chroot", root}, argv...)
	}
	start := c.osCommand
	if start == nil {
		start = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, pgTime)
	defer cancel()
	cmd := start(ctx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	env := []string{"LANG=C", "LC_ALL=C", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "PGPASSWORD=" + conn.Password, "PGCONNECT_TIMEOUT=15"}
	if conn.SSLMode != "" {
		env = append(env, "PGSSLMODE="+conn.SSLMode)
	}
	env = append(env, pgEnv(conn)...)
	cmd.Env = env
	out := &capped{max: csDatabaseMax + 1}
	errOut := &capped{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = out, errOut
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if out.buf.Len() > csDatabaseMax {
		return nil, errors.New("The Local API database is larger than 48 MiB")
	}
	if err != nil {
		msg := strings.TrimSpace(errOut.buf.String())
		if conn.Password != "" {
			msg = strings.ReplaceAll(msg, conn.Password, "[password]")
		}
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(path.Base(binary) + " failed: " + csText(msg, 300))
	}
	return out.buf.Bytes(), nil
}

// pgEnv points libpq at CrowdSec's own TLS files and away from root's.
func pgEnv(conn pgConn) []string {
	pick := func(v string) string {
		if v == "" {
			return pgNoFile
		}
		return v
	}
	env := []string{"PGPASSFILE=" + pgNoFile, "PGSERVICEFILE=" + pgNoFile, "PGSYSCONFDIR=" + pgNoFile, "PGSSLCERT=" + pick(conn.SSLCert), "PGSSLKEY=" + pick(conn.SSLKey)}
	if conn.SSLRootCert != "" {
		env = append(env, "PGSSLROOTCERT="+conn.SSLRootCert)
	}
	return env
}

// dumpPostgres backs the Local API's PostgreSQL database up.
func (e *csEngine) dumpPostgres(ctx context.Context, conn pgConn) ([]byte, string) {
	if e.pgDump == nil {
		return nil, "The Local API keeps its data in PostgreSQL and pg_dump is not available to the agent on this host, so the database was left out"
	}
	started := time.Now()
	b, err := e.pgDump(ctx, conn)
	if err != nil {
		return nil, "The Local API's PostgreSQL database was left out: " + err.Error()
	}
	return b, "The Local API's PostgreSQL database was dumped with pg_dump in " + strconv.Itoa(int(time.Since(started).Seconds()+0.5)) + " seconds while CrowdSec kept running"
}

// replacePostgres restores a PostgreSQL dump: CrowdSec is stopped, the
// database as it is now is dumped into the journal, the dump restored in
// one transaction and CrowdSec started again.
func (e *csEngine) replacePostgres(ctx context.Context, rec *csRecord, conn pgConn, dump []byte, save func()) error {
	// Its own budget, longer than the other steps': a dump and a restore,
	// each up to pgTime, between stopping and starting CrowdSec.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pgReplaceTime)
	defer cancel()
	rec.DB.Stopped = true
	save()
	err := e.stop(ctx)
	var before []byte
	if err == nil {
		if before, err = e.pgDump(ctx, conn); err != nil {
			err = errors.New("Could not keep the current database, so it was not restored: " + err.Error())
		}
	}
	if err == nil {
		if err = e.journal.keep(pgKept, before); err == nil {
			rec.DB.Kept[pgKept] = csMeta{}
			rec.DB.Written = true
			save()
			err = e.pgRestore(ctx, conn, dump)
		}
	}
	if serr := e.start(ctx); err == nil {
		err = serr
	}
	return err
}

// pgKept is the journal's copy of a PostgreSQL database before a restore.
const pgKept = "postgres.dump"

// undoPostgres puts the PostgreSQL database back from the journal, with
// the connection read again from config.yaml as it is now (the password
// is never kept in the journal).
func (e *csEngine) undoPostgres(ctx context.Context) error {
	if e.files == nil {
		return errors.New("could not read config.yaml")
	}
	if e.pgRestore == nil {
		return errors.New("pg_restore is not available to the agent")
	}
	config, err := e.files.read(crowdsecconf.ConfigDir, "config.yaml", csFileMax)
	if err != nil {
		return errors.New("could not read config.yaml")
	}
	conn, isPG, err := postgresConfig(config)
	if err != nil || !isPG {
		return errors.New("config.yaml no longer names a PostgreSQL database")
	}
	b, err := e.journal.kept(pgKept)
	if err != nil {
		return err
	}
	return e.pgRestore(ctx, conn, b)
}
