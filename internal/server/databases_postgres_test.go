package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

type dbSession struct {
	PID          int
	State        string
	Application  string
	Client       string
	ClientHidden bool
	BlockedBy    []int
	Waiting      string
	Query        string
	QueryMasked  bool
	Flags        []string
}

// anyClient finds a session with a client address in a response.
var anyClient = regexp.MustCompile(`"client":"[^"]`)

type dbLive struct {
	Sample *struct {
		OK       bool
		Error    string
		Gauges   map[string]float64
		Missing  []struct{ What, Grant string }
		Traffic  *struct{ Problem string }
		Postgres *struct {
			Sessions         []dbSession
			ReadsAllSessions bool
			Standbys         []struct{ PID int }
			IO               []struct{ BackendType, Context string }
			Statements       *struct {
				Installed bool
				Problem   string
				Setup     []string
				Items     []struct {
					Query       string
					QueryMasked bool
					Calls       float64
				}
			}
		}
	}
	Stale bool
}

// TestDatabasesPostgresLiveView covers DB2's acceptance against a real
// PostgreSQL: a lock wait and an idle transaction show in the activity
// list with who blocks whom and the configured thresholds, statements
// come from pg_stat_statements, a revoked pg_monitor shows as a missing
// permission, and query text and client addresses reach only people who
// may see them, in every answer and stream, never the log or the store.
func TestDatabasesPostgresLiveView(t *testing.T) {
	logs := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	f := newInfraFixture(t, "databases2", nil)
	raw, _ := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	db := f.app.Audit.DB
	id := strings.ReplaceAll(platform.ID(), "-", "")[:12]
	role, password := "wmi_mon2_"+id, "Monitor-"+id+"-pw"
	if _, err := db.Exec(f.ctx, `CREATE ROLE `+role+` LOGIN PASSWORD '`+password+`'`); err != nil {
		t.Skip("cannot create a login role: ", err)
	}
	t.Cleanup(func() { _, _ = db.Exec(context.Background(), `DROP ROLE IF EXISTS `+role) })
	if _, err := db.Exec(f.ctx, `GRANT pg_monitor TO `+role); err != nil {
		t.Fatal(err)
	}
	// pg_stat_statements, when the server can load it.
	_, extErr := db.Exec(f.ctx, `CREATE EXTENSION IF NOT EXISTS pg_stat_statements SCHEMA public`)

	port, _ := strconv.Atoi(raw.Port())
	input := map[string]any{"name": "Live", "engine": "postgres", "host": raw.Hostname(), "port": port, "tlsMode": "disable", "allowPrivate": true,
		"database": strings.TrimPrefix(raw.Path, "/"), "username": role, "password": password}
	var saved struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/databases", input, 200), &saved)
	var settings struct{ Revision int }
	f.decode(f.call(f.admin, "GET", "/api/databases/settings", nil, 200), &settings)
	f.call(f.admin, "PUT", "/api/databases/settings", map[string]int{"backgroundSeconds": 15, "longQuerySeconds": 1, "idleTransactionSeconds": 1, "revision": settings.Revision}, 200)

	// One session holds a lock in an open transaction; another waits for
	// it with a secret in its text.
	secret := "db2-secret-" + id
	table := "public.db2_lock_" + id
	connect := func() *pgx.Conn {
		c, err := pgx.Connect(f.ctx, os.Getenv("TEST_DATABASE_URL"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(context.Background()) })
		return c
	}
	holder, waiter := connect(), connect()
	if _, err := holder.Exec(f.ctx, `CREATE TABLE `+table+`(v text)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.Exec(context.Background(), `DROP TABLE IF EXISTS `+table) })
	var holderPID, waiterPID int
	_ = holder.QueryRow(f.ctx, `SELECT pg_backend_pid()`).Scan(&holderPID)
	_ = waiter.QueryRow(f.ctx, `SELECT pg_backend_pid()`).Scan(&waiterPID)
	// The waiter's address as the server sees it: 127.0.0.1 locally, the
	// runner's address when the database is reached by hostname, and none
	// over a Unix socket.
	var waiterAddr string
	if err := db.QueryRow(f.ctx, `SELECT COALESCE(host(client_addr)||':'||client_port,'') FROM pg_stat_activity WHERE pid=$1`, waiterPID).Scan(&waiterAddr); err != nil {
		t.Fatal(err)
	}
	clientJSON := `"client":"` + waiterAddr + `"`
	if _, err := holder.Exec(f.ctx, `BEGIN; LOCK TABLE `+table+` IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		_, _ = waiter.Exec(context.Background(), `SELECT count(*) FROM `+table+` WHERE v = '`+secret+`'`)
	}()
	t.Cleanup(func() {
		_, _ = holder.Exec(context.Background(), `ROLLBACK`)
		<-waitDone
	})
	time.Sleep(1500 * time.Millisecond)

	sample := func(c *http.Client, query string) (dbLive, string) {
		body := f.call(c, "GET", "/api/databases/"+saved.ID+"/sample"+query, nil, 200)
		var v dbLive
		f.decode(body, &v)
		if v.Sample == nil || !v.Sample.OK || v.Sample.Postgres == nil {
			t.Fatalf("sample: %s", body)
		}
		return v, string(body)
	}
	find := func(v dbLive, pid int) dbSession {
		for _, s := range v.Sample.Postgres.Sessions {
			if s.PID == pid {
				return s
			}
		}
		t.Fatalf("session %d missing", pid)
		return dbSession{}
	}
	adminView, adminBody := sample(f.admin, "")
	w, h := find(adminView, waiterPID), find(adminView, holderPID)
	if !slices.Contains(w.BlockedBy, holderPID) || !strings.Contains(w.Waiting, "AccessShareLock") || !strings.Contains(w.Query, secret) || w.QueryMasked {
		t.Fatalf("waiter %+v", w)
	}
	if !strings.HasPrefix(h.State, "idle in transaction") || !slices.Contains(h.Flags, "idle-in-transaction") || !slices.Contains(w.Flags, "long-query") {
		t.Fatalf("flags: holder %+v waiter %+v", h, w)
	}
	if w.Client != waiterAddr || w.ClientHidden || (waiterAddr != "" && !strings.Contains(adminBody, clientJSON)) || !adminView.Sample.Postgres.ReadsAllSessions {
		t.Fatalf("administrators see client addresses: waiter %q, want %q", w.Client, waiterAddr)
	}
	if adminView.Sample.Traffic == nil || !strings.Contains(adminView.Sample.Traffic.Problem, "not a container") {
		t.Fatalf("traffic %+v", adminView.Sample.Traffic)
	}
	// The size has a two second limit of its own: on a server with many
	// databases it may run out, and then the size is left out (Unknown),
	// never zero, while the rest of the sample stands.
	size, sized := adminView.Sample.Gauges["database_size_bytes"]
	if (sized && size <= 0) || adminView.Sample.Gauges["xid_wraparound_limit"] != 1<<31 || len(adminView.Sample.Postgres.IO) == 0 {
		t.Fatalf("overview %+v", adminView.Sample.Gauges)
	}
	st := adminView.Sample.Postgres.Statements
	switch {
	case st == nil:
		t.Fatal("no statements")
	case extErr == nil && !st.Installed && !strings.Contains(st.Problem, "shared_preload_libraries"):
		t.Fatalf("statements %+v", st)
	case !st.Installed && len(st.Setup) == 0:
		t.Fatalf("statements without setup %+v", st)
	}
	// An administrator may ask for it masked.
	if _, body := sample(f.admin, "?mask=1"); strings.Contains(body, secret) || (waiterAddr != "" && strings.Contains(body, waiterAddr)) {
		t.Fatal("mask=1 is not masked")
	}
	f.call(f.admin, "GET", "/api/databases/"+saved.ID+"/sample?mask=maybe", nil, 400)

	// A viewer with read on the database, without the sensitive right,
	// never receives the text or the address; one with the right does.
	viewer, trusted := f.user("db2-viewer", "viewer"), f.user("db2-trusted", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	var roleOut struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "Database insight", "rights": []string{"databases.sensitive"}}, 200), &roleOut)
	for _, u := range users {
		switch u.Username {
		case "db2-viewer", "db2-trusted":
			f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + u.ID, "kind": "database", "target": saved.ID, "level": "read"}, 200)
		}
		if u.Username == "db2-trusted" {
			f.call(f.admin, "POST", "/api/iam/roles/"+roleOut.ID+"/assignments", map[string]string{"principal": "user:" + u.ID}, 200)
		}
	}
	viewerView, viewerBody := sample(viewer, "")
	vw := find(viewerView, waiterPID)
	if !vw.QueryMasked || strings.Contains(vw.Query, "db2-secret") || vw.Client != "" || !vw.ClientHidden || !strings.Contains(vw.Query, "WHERE v = ?") {
		t.Fatalf("viewer's waiter %+v", vw)
	}
	live := f.stream(viewer, "/api/databases/"+saved.ID+"/live?interval=1", 2)
	for where, text := range map[string]string{"sample": viewerBody, "live": live, "list": string(f.call(viewer, "GET", "/api/databases", nil, 200)),
		"detail": string(f.call(viewer, "GET", "/api/databases/"+saved.ID, nil, 200))} {
		if strings.Contains(text, secret) || (waiterAddr != "" && strings.Contains(text, waiterAddr)) || anyClient.MatchString(text) {
			t.Errorf("the viewer receives sensitive data in the %s", where)
		}
	}
	if !strings.Contains(live, `"masked":true`) || !strings.Contains(live, `"longQuerySeconds":1`) {
		t.Fatalf("live open: %.400s", live)
	}
	if trustedView, _ := sample(trusted, ""); !strings.Contains(find(trustedView, waiterPID).Query, secret) {
		t.Fatal("the sensitive right shows raw text")
	}
	trustedLive := f.stream(trusted, "/api/databases/"+saved.ID+"/live?interval=1", 1)
	if !strings.Contains(trustedLive, `"masked":false`) || !strings.Contains(trustedLive, secret) {
		t.Fatalf("trusted live: %.400s", trustedLive)
	}

	// Raw text is audited; query text is never stored or logged.
	audit := string(f.call(f.admin, "GET", "/api/audit", nil, 200))
	if !strings.Contains(audit, "databases.query_text") || strings.Contains(audit, secret) {
		t.Fatal("raw query text views are not audited, or the audit holds the text")
	}
	var stored string
	_ = db.QueryRow(f.ctx, `SELECT string_agg(row_to_json(d)::text,'') FROM database_instances d`).Scan(&stored)
	if strings.Contains(stored, secret) || strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), password) {
		t.Fatal("query text in the store or the log")
	}

	// A revoked pg_monitor is a missing permission, not empty panels.
	if _, err := db.Exec(f.ctx, `REVOKE pg_monitor FROM `+role); err != nil {
		t.Fatal(err)
	}
	var revoked dbLive
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		revoked, _ = sample(f.admin, "")
		if !revoked.Sample.Postgres.ReadsAllSessions {
			break
		}
	}
	if revoked.Sample.Postgres.ReadsAllSessions || len(revoked.Sample.Missing) == 0 || !strings.Contains(revoked.Sample.Missing[0].Grant, "GRANT pg_monitor TO "+role) {
		t.Fatalf("revoked: %+v", revoked.Sample.Missing)
	}
}
