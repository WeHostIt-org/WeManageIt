package platform

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDatabaseURL(t *testing.T) {
	password := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(password, []byte("s3cret\n"), 0600)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DATABASE_PASSWORD_FILE", password)
	for _, c := range []struct {
		host, mode, root     string
		wantHost, wantSocket string
		wantMode, wantRoot   string
		fails                bool
	}{
		{host: "", wantHost: "db:5432", wantMode: "prefer"},
		{host: "db.internal:6432", mode: "verify-full", root: "/etc/ssl/db-ca.pem", wantHost: "db.internal:6432", wantMode: "verify-full", wantRoot: "/etc/ssl/db-ca.pem"},
		{host: "/var/run/postgresql", wantSocket: "/var/run/postgresql", wantMode: "disable"},
		{host: "/var/run/postgresql", mode: "require", wantSocket: "/var/run/postgresql", wantMode: "require"},
		{host: "db:5432", mode: "maybe", fails: true},
	} {
		t.Setenv("DATABASE_HOST", c.host)
		t.Setenv("DATABASE_SSLMODE", c.mode)
		t.Setenv("DATABASE_SSLROOTCERT", c.root)
		raw, err := DatabaseURL()
		if c.fails {
			if err == nil {
				t.Errorf("%+v: accepted", c)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(raw)
		q := u.Query()
		if u.Host != c.wantHost || q.Get("host") != c.wantSocket || q.Get("sslmode") != c.wantMode || q.Get("sslrootcert") != c.wantRoot || u.Path != "/wemanageit" {
			t.Errorf("%+v: %s", c, raw)
		}
		if p, _ := u.User.Password(); p != "s3cret" {
			t.Errorf("password %q", p)
		}
	}
}

// TestDatabasePasswordFileErrors checks that a missing or unreadable
// password file is named, and that an unreadable one says how to fix it.
func TestDatabasePasswordFileErrors(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("DATABASE_PASSWORD_FILE", missing)
	if _, err := DatabaseURL(); err == nil || !strings.Contains(err.Error(), missing) {
		t.Errorf("missing file: %v", err)
	}
	err := passwordFileError("/run/secrets/db_password", &fs.PathError{Op: "open", Path: "/run/secrets/db_password", Err: fs.ErrPermission})
	for _, want := range []string{"/run/secrets/db_password", "chown", "WMI_RUN_AS_ROOT=true", "DATABASE_URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("unreadable file: %q lacks %q", err, want)
		}
	}
	// A real unreadable file, where permissions apply (not to root).
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	locked := filepath.Join(t.TempDir(), "db_password")
	os.WriteFile(locked, []byte("s3cret"), 0)
	t.Setenv("DATABASE_PASSWORD_FILE", locked)
	if _, err := DatabaseURL(); err == nil || !strings.Contains(err.Error(), locked) || !strings.Contains(err.Error(), "WMI_RUN_AS_ROOT") {
		t.Errorf("unreadable file: %v", err)
	}
}

// TestDatabaseTransport reads how the test connection reached PostgreSQL.
// TEST_DATABASE_SOCKET_URL (a Unix socket) and TEST_DATABASE_TLS_URL (TLS)
// are optional.
func TestDatabaseTransport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for env, want := range map[string]string{"TEST_DATABASE_URL": "", "TEST_DATABASE_SOCKET_URL": "socket", "TEST_DATABASE_TLS_URL": "tls"} {
		raw := os.Getenv(env)
		if raw == "" {
			continue
		}
		db, err := OpenDatabase(ctx, raw)
		if err != nil {
			t.Fatalf("%s: %v", env, err)
		}
		link, err := DatabaseTransport(ctx, db)
		db.Close()
		if err != nil {
			t.Fatalf("%s: %v", env, err)
		}
		if want == "" {
			// CI reaches its database over the network or loopback, in plain TCP.
			if link.Kind != "local" && link.Kind != "plain" && link.Kind != "tls" {
				t.Errorf("%s: %+v", env, link)
			}
			continue
		}
		if link.Kind != want {
			t.Errorf("%s: %+v, want %s", env, link, want)
		}
		if want == "tls" && (link.Version == "" || link.Verified != (must(url.Parse(raw)).Query().Get("sslmode") == "verify-full")) {
			t.Errorf("%s: %+v", env, link)
		}
	}
}

// TestOpenDatabaseConcurrently opens one fresh schema from many
// connections at once, as test packages and starting Core processes do:
// each creates the base tables, and none may fail on a duplicate row type.
func TestOpenDatabaseConcurrently(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root, err := OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "platform_test_" + strings.ReplaceAll(ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u := must(url.Parse(raw))
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	errs := make(chan error, 12)
	for range 12 {
		go func() {
			db, err := OpenDatabase(ctx, u.String())
			if err == nil {
				db.Close()
			}
			errs <- err
		}()
	}
	for range 12 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

func must(u *url.URL, err error) *url.URL {
	if err != nil {
		panic(err)
	}
	return u
}

func TestPoolSizeDefaultAndOverride(t *testing.T) {
	if PoolSize != 40 {
		t.Fatalf("PoolSize = %d, want 40", PoolSize)
	}
	for _, c := range []struct {
		env  string
		want int32
	}{
		{"", 40}, {"abc", 40}, {"3", 40}, {"1001", 40}, {"4", 4}, {"25", 25}, {"1000", 1000},
	} {
		t.Setenv("DATABASE_MAX_CONNS", c.env)
		if got := maxConnsFromEnv(); got != c.want {
			t.Errorf("DATABASE_MAX_CONNS=%q: %d, want %d", c.env, got, c.want)
		}
	}
}

func TestConnectionLimitError(t *testing.T) {
	full := &pgconn.PgError{Code: "53300", Message: "sorry, too many clients already"}
	err := connectionLimitError(fmt.Errorf("ping: %w", full))
	if !strings.Contains(err.Error(), "max_connections") || !strings.Contains(err.Error(), "DATABASE_MAX_CONNS") || !errors.Is(err, full) {
		t.Errorf("unclear error: %v", err)
	}
	other := errors.New("connection refused")
	if connectionLimitError(other) != other {
		t.Error("an unrelated error was changed")
	}
}

func TestOpenDatabasePoolSize(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	for _, c := range []struct {
		env, query string
		want       int32
	}{{"", "", 40}, {"12", "", 12}, {"12", "&pool_max_conns=7", 7}} {
		t.Setenv("DATABASE_MAX_CONNS", c.env)
		u := must(url.Parse(raw))
		if c.query != "" {
			u.RawQuery += c.query
		}
		db, err := OpenDatabase(ctx, u.String())
		if err != nil {
			t.Fatal(err)
		}
		if got := db.Config().MaxConns; got != c.want {
			t.Errorf("env %q query %q: MaxConns %d, want %d", c.env, c.query, got, c.want)
		}
		db.Close()
	}
}
