package encryption

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/platform"
)

func fixture(t *testing.T) (*pgxpool.Pool, *platform.Vault) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "encryption_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	// The tables the report reads, as their modules create them.
	_, err = db.Exec(ctx, `CREATE TABLE agents(id uuid PRIMARY KEY REFERENCES environments(id),last_seen timestamptz NOT NULL DEFAULT now(),revoked boolean NOT NULL DEFAULT false,transport text NOT NULL DEFAULT '');
CREATE TABLE workers(group_name text,name text,last_seen timestamptz NOT NULL DEFAULT now(),transport text NOT NULL DEFAULT '');
CREATE TABLE audit_destinations(name text,kind text,address text,transport text,enabled boolean);
CREATE TABLE alerters(id text,name text,destination text,enabled boolean);
CREATE TABLE plugins(id text,connection text);
CREATE TABLE auth_settings(public_url text)`)
	if err != nil {
		t.Fatal(err)
	}
	return db, vault
}

func find(r Report, id string) *Check {
	for i := range r.Checks {
		if r.Checks[i].ID == id {
			return &r.Checks[i]
		}
	}
	return nil
}

func TestReport(t *testing.T) {
	db, vault := fixture(t)
	ctx := context.Background()
	plainCore, err := certificates.New(ctx, db, vault, certificates.Options{})
	if err != nil {
		t.Fatal(err)
	}
	m := &Module{DB: db, Vault: vault, Certificates: plainCore, APIBase: func() string { return "http://127.0.0.1:8081" }, PublicURL: func(context.Context) string { return "" }}

	// A fresh plain-HTTP installation behind nothing.
	plainCore.Observe(PlainDirect)
	r := m.Report(ctx)
	if c := find(r, "web"); c == nil || c.State != Plain || c.Fix == "" {
		t.Fatalf("web: %+v", c)
	}
	if c := find(r, "database"); c == nil || (c.State != Local && c.State != Plain && c.State != Encrypted && c.State != Warning) {
		t.Fatalf("database: %+v", c)
	}
	if c := find(r, "callbacks"); c == nil || c.State != Local {
		t.Fatalf("callbacks: %+v", c)
	}
	if c := find(r, "public-url"); c == nil || c.State != Warning {
		t.Fatalf("public URL: %+v", c)
	}
	if find(r, "agents") != nil || find(r, "audit") != nil {
		t.Fatal("checks for paths that are not in use")
	}

	// HTTPS on, with agents, workers and destinations of every kind.
	tlsCore, err := certificates.New(ctx, db, vault, certificates.Options{Enabled: true, Hostnames: []string{"wmi.test"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = tlsCore.Start(ctx); err != nil {
		t.Fatal(err)
	}
	tlsCore.Serving = true
	m.Certificates = tlsCore
	seal := func(v any) string { b, _ := json.Marshal(v); return vault.Seal(string(b)) }
	_, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES('00000000-0000-0000-0000-000000000001','web-01','agent://1'),('00000000-0000-0000-0000-000000000002','old-02','agent://2');
INSERT INTO agents(id,transport) VALUES('00000000-0000-0000-0000-000000000001','mtls'),('00000000-0000-0000-0000-000000000002','tls');
INSERT INTO workers VALUES('linux','w1',now(),'tls');
INSERT INTO audit_destinations VALUES('siem','http','https://siem.example.org','',true),('syslog','syslog','logs:514','tcp',true),('off','http','http://x','',false);
INSERT INTO auth_settings VALUES('http://wmi.example.org:9387')`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO plugins VALUES('mailcow',$1),('netbird',$2)`, seal(map[string]any{"url": "http://mail.example.org"}), seal(map[string]any{"url": "https://netbird.example.org"})); err != nil {
		t.Fatal(err)
	}
	// One destination sealed the old way, one bound to its Alerter's row.
	hook, _ := json.Marshal(map[string]any{"url": "http://hooks.example.org"})
	if _, err = db.Exec(ctx, `INSERT INTO alerters VALUES('a1','mail',$1,true),('a2','hook',$2,true)`, seal(map[string]any{"host": "smtp.example.org", "security": "none"}), vault.SealFor(alerts.DestinationPurpose, "a2", string(hook))); err != nil {
		t.Fatal(err)
	}
	tlsCore.Observe(PlainRedirected)
	tlsCore.Observe(PlainProxy)
	r = m.Report(ctx)
	if c := find(r, "web"); c == nil || c.State != Encrypted || !strings.Contains(c.Detail, "Core's own authority") || !strings.Contains(c.Detail, "1 request over plain HTTP got a redirect") {
		t.Fatalf("web: %+v", c)
	}
	if c := find(r, "proxy"); c == nil || c.State != Warning {
		t.Fatalf("proxy hop: %+v", c)
	}
	if c := find(r, "agents"); c == nil || c.State != Warning || strings.Join(c.Items, ",") != "old-02" {
		t.Fatalf("agents: %+v", c)
	}
	if c := find(r, "workers"); c == nil || c.State != Encrypted {
		t.Fatalf("workers: %+v", c)
	}
	if c := find(r, "audit"); c == nil || c.State != Plain || strings.Join(c.Items, ",") != "syslog" {
		t.Fatalf("audit: %+v", c)
	}
	if c := find(r, "plugins"); c == nil || c.State != Plain || strings.Join(c.Items, ",") != "mailcow" {
		t.Fatalf("plugins: %+v", c)
	}
	if c := find(r, "alerters"); c == nil || c.State != Plain || strings.Join(c.Items, ",") != "hook,mail" {
		t.Fatalf("alerters: %+v", c)
	}
	if c := find(r, "public-url"); c == nil || c.State != Plain {
		t.Fatalf("public URL: %+v", c)
	}
	if n := m.Unencrypted(ctx); n != r.Counts[Plain] || n < 4 {
		t.Fatalf("unencrypted %d, counts %v", n, r.Counts)
	}

	// Every agent on mutual TLS.
	db.Exec(ctx, `UPDATE agents SET transport='mtls'`)
	if c := find(m.Report(ctx), "agents"); c == nil || c.State != Encrypted || !strings.Contains(c.Detail, "2 agents: mutual TLS") {
		t.Fatalf("agents on mutual TLS: %+v", c)
	}
	// A plain agent outranks everything else.
	db.Exec(ctx, `UPDATE agents SET transport='plain'`)
	if c := find(m.Report(ctx), "agents"); c == nil || c.State != Plain {
		t.Fatalf("plain agents: %+v", c)
	}

	// Administrators only.
	mux := http.NewServeMux()
	m.Register(mux)
	for role, want := range map[string]int{"operator": 403, "admin": 200} {
		req := httptest.NewRequest("GET", "/api/security/encryption", nil)
		req = req.WithContext(platform.WithUser(ctx, platform.User{Username: role, Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("%s: %d", role, w.Code)
		}
	}
}

func TestInsecureFields(t *testing.T) {
	for _, c := range []struct {
		in   map[string]any
		want bool
	}{
		{map[string]any{"url": "http://hooks.example.org"}, true},
		{map[string]any{"url": "HTTP://hooks.example.org"}, true},
		{map[string]any{"url": "http://127.0.0.1:9000"}, false},
		{map[string]any{"apiUrl": "http://api.example.org"}, true},
		{map[string]any{"url": "https://hooks.example.org"}, false},
		{map[string]any{"security": "none"}, true},
		{map[string]any{"security": "starttls"}, false},
	} {
		if insecureFields(c.in) != c.want {
			t.Errorf("%v: %v", c.in, !c.want)
		}
	}
}
