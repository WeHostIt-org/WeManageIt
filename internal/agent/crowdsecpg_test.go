package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

const pgConfig = "db_config:\n  type: postgresql\n  user: crowdsec\n  password: \"s3cret pw\"\n  db_name: crowdsec\n  host: db.internal\n  port: 5432\n  sslmode: require\n"

// TestPostgresConfig checks every connection value before it reaches a
// command, and never puts the password in an argument.
func TestPostgresConfig(t *testing.T) {
	c, ok, err := postgresConfig([]byte(pgConfig))
	if !ok || err != nil || c.Host != "db.internal" || c.Port != "5432" || c.User != "crowdsec" || c.SSLMode != "require" {
		t.Fatalf("%+v %v %v", c, ok, err)
	}
	for _, a := range c.args() {
		if strings.Contains(a, "s3cret") {
			t.Fatalf("password in an argument: %q", a)
		}
	}
	if _, ok, _ := postgresConfig([]byte("db_config:\n  type: sqlite\n")); ok {
		t.Fatal("SQLite read as PostgreSQL")
	}
	for _, bad := range []string{
		"host: -oProxyCommand=x", "host: a b", "host: /var/run/../../etc", "user: \"x;rm\"", "db_name: -d",
		"port: 99999", "port: \"5432 --x\"", "sslmode: whatever", "password: \"a\\nb\"",
	} {
		cfg := "db_config:\n  type: postgres\n  " + bad + "\n"
		if !strings.HasPrefix(bad, "user:") {
			cfg += "  user: u\n"
		}
		if !strings.HasPrefix(bad, "db_name:") {
			cfg += "  db_name: d\n"
		}
		if _, ok, err := postgresConfig([]byte(cfg)); !ok || err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	if c, _, err := postgresConfig([]byte("db_config:\n  type: pgx\n  user: u\n  db_name: d\n  host: /var/run/postgresql\n")); err != nil || c.Host != "/var/run/postgresql" {
		t.Fatalf("socket: %+v %v", c, err)
	}
}

// TestPostgresBackupAndRestore dumps while CrowdSec runs, restores with
// CrowdSec stopped after keeping the current database, and puts the kept
// dump back when the restore fails.
func TestPostgresBackupAndRestore(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{"crowdsecurity/sshd": true}}
	files := newMem()
	files.files["/etc/crowdsec/config.yaml"] = []byte(pgConfig)
	e := cs.engine(files)
	db := "PGDMPcurrent"
	var restored []string
	failRestore := false
	e.pgDump = func(_ context.Context, c pgConn) ([]byte, error) {
		if c.Password != "s3cret pw" {
			t.Fatalf("connection %+v", c)
		}
		return []byte(db), nil
	}
	e.pgRestore = func(_ context.Context, _ pgConn, dump []byte) error {
		if !cs.stopped {
			t.Fatal("restored with CrowdSec running")
		}
		restored = append(restored, string(dump))
		if failRestore && string(dump) != "PGDMPcurrent" {
			return errors.New("pg_restore failed: relation exists")
		}
		db = string(dump)
		return nil
	}
	b := e.backup(context.Background(), agentprotocol.CrowdSecBackupRequest{Database: true})
	if !b.OK || string(b.Database) != "PGDMPcurrent" || len(b.DatabaseWAL) != 0 || cs.starts != 0 || !strings.Contains(b.DatabaseNote, "pg_dump") {
		t.Fatalf("backup %+v starts %d", b, cs.starts)
	}
	if strings.Contains(b.DatabaseNote, "s3cret") {
		t.Fatal("password in the note")
	}
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("PGDMPbackup")})
	if !res.OK || db != "PGDMPbackup" || cs.stopped {
		t.Fatalf("%+v db %q", res, db)
	}
	// A failed restore puts the database kept first back.
	db, restored, failRestore = "PGDMPcurrent", nil, true
	res = e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("PGDMPbroken")})
	if res.OK || !res.RolledBack || db != "PGDMPcurrent" || len(restored) != 2 || restored[1] != "PGDMPcurrent" || cs.stopped {
		t.Fatalf("%+v db %q restored %v", res, db, restored)
	}
	// A dump never lands on a SQLite Local API, nor with a -wal file.
	files.files["/etc/crowdsec/config.yaml"] = []byte("db_config:\n  type: sqlite\n  db_path: /var/lib/crowdsec/data/crowdsec.db\n")
	if res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("PGDMPx")}); res.OK {
		t.Fatal("restored a PostgreSQL dump over SQLite")
	}
	if res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("PGDMPx"), DatabaseWAL: []byte("w")}); res.OK {
		t.Fatal("accepted a dump with a -wal file")
	}
	// Without pg_dump the database is left out with a note.
	files.files["/etc/crowdsec/config.yaml"] = []byte(pgConfig)
	e.pgDump, e.pgRestore = nil, nil
	if b := e.backup(context.Background(), agentprotocol.CrowdSecBackupRequest{Database: true}); !b.OK || b.Database != nil || !strings.Contains(b.DatabaseNote, "pg_dump is not available") {
		t.Fatalf("%+v", b)
	}
	if res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("PGDMPx")}); res.OK {
		t.Fatal("restored without pg_restore")
	}
}
