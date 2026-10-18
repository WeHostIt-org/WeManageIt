package platform

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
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

func must(u *url.URL, err error) *url.URL {
	if err != nil {
		panic(err)
	}
	return u
}
