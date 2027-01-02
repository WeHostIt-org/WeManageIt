package audit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
)

type fixture struct {
	m       *Module
	db      *pgxpool.Pool
	handler http.Handler
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := "audit_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); root.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	m.Operations = func() []Operation {
		return []Operation{{"PUT", "/api/things/{id}", "Change a thing"}, {"GET", "/api/things/{id}/logs", "Read a thing's logs"}}
	}
	private := http.NewServeMux()
	m.Register(private)
	private.HandleFunc("PUT /api/things/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		if !platform.Decode(w, r, &in) {
			return
		}
		if in["fail"] == true {
			platform.Error(w, 409, "The thing is busy")
			return
		}
		platform.JSON(w, 200, in)
	})
	private.HandleFunc("GET /api/things/{id}/logs", func(w http.ResponseWriter, r *http.Request) { platform.JSON(w, 200, []string{"line"}) })
	private.HandleFunc("GET /api/things", func(w http.ResponseWriter, r *http.Request) { platform.JSON(w, 200, []string{}) })
	private.HandleFunc("GET /api/forbidden", func(w http.ResponseWriter, r *http.Request) {
		platform.Error(w, 403, "You do not have permission for this operation")
	})
	private.HandleFunc("GET /api/self-recorded", func(w http.ResponseWriter, r *http.Request) {
		platform.Audit(db, r, "thing.refused", "x", "refused")
		platform.Error(w, 403, "Refused")
	})
	// A stand-in for authentication: the user comes from a header, and
	// requests without one are refused.
	protect := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name := r.Header.Get("X-Test-User")
			if name == "" {
				platform.Error(w, 401, "Please sign in")
				return
			}
			next.ServeHTTP(w, r.WithContext(platform.WithUser(r.Context(), platform.User{ID: platform.ID(), Username: name, Role: r.Header.Get("X-Test-Role")})))
		})
	}
	return fixture{m: m, db: db, handler: m.Outer(protect(m.Inner(private)))}
}

func (f fixture) call(t *testing.T, user, method, path, body string, status int) []byte {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = "192.0.2.7:4000"
	if user != "" {
		req.Header.Set("X-Test-User", user)
		req.Header.Set("X-Test-Role", "admin")
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func (f fixture) events(t *testing.T, query string) []Event {
	t.Helper()
	var out []Event
	if err := json.Unmarshal(f.call(t, "auditor", "GET", "/api/audit?"+query, "", 200), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRequestsAreRecordedBeforeTheyRun(t *testing.T) {
	f := newFixture(t)
	f.call(t, "ada", "PUT", "/api/things/7", `{"name":"web","password":"hunter2","nested":{"apiToken":"t"}}`, 200)
	f.call(t, "ada", "PUT", "/api/things/8", `{"fail":true}`, 409)
	f.call(t, "ada", "GET", "/api/things/7/logs", "", 200)
	f.call(t, "ada", "GET", "/api/things", "", 200)
	list := f.events(t, "category=request")
	if len(list) != 2 {
		t.Fatalf("%+v", list)
	}
	ok, busy := list[1], list[0]
	if ok.Outcome != "success" || ok.Actor != "ada" || ok.Action != "api.request" || ok.Resource != "PUT /api/things/7" || ok.Address != "192.0.2.7" {
		t.Fatalf("%+v", ok)
	}
	var d map[string]any
	_ = json.Unmarshal(ok.Details, &d)
	body := d["body"].(map[string]any)
	if d["route"] != "PUT /api/things/{id}" || d["operation"] != "Change a thing" || body["name"] != "web" || body["password"] != "[redacted]" || body["nested"].(map[string]any)["apiToken"] != "[redacted]" || d["status"] != float64(200) {
		t.Fatalf("%v", d)
	}
	_ = json.Unmarshal(busy.Details, &d)
	if busy.Outcome != "rejected" || d["error"] != "The thing is busy" {
		t.Fatalf("%+v %v", busy, d)
	}
	// Sensitive reads are access entries; ordinary reads are not recorded.
	if access := f.events(t, "category=access"); len(access) != 1 || access[0].Resource != "GET /api/things/7/logs" {
		t.Fatalf("%+v", access)
	}
	// Turning reads off stops access entries.
	var s Settings
	_ = json.Unmarshal(f.call(t, "ada", "GET", "/api/audit/settings", "", 200), &s)
	f.call(t, "ada", "PUT", "/api/audit/settings", `{"retentionDays":0,"recordReads":false,"version":`+strconv.Itoa(s.Version)+`}`, 200)
	f.call(t, "ada", "GET", "/api/things/7/logs", "", 200)
	if access := f.events(t, "category=access"); len(access) != 1 {
		t.Fatalf("%+v", access)
	}
	f.call(t, "ada", "PUT", "/api/audit/settings", `{"retentionDays":0,"recordReads":false,"version":`+strconv.Itoa(s.Version)+`}`, 409)
	f.call(t, "ada", "PUT", "/api/audit/settings", `{"retentionDays":5,"recordReads":false,"version":`+strconv.Itoa(s.Version+1)+`}`, 400)
	// The settings change itself carries before and after.
	changed := f.events(t, "action=audit.settings")
	if len(changed) != 1 || !strings.Contains(string(changed[0].Details), `"before":{"recordReads":true`) {
		t.Fatalf("%+v %s", changed, changed[0].Details)
	}
}

func TestOperationsAreRefusedWithoutTheTrail(t *testing.T) {
	f := newFixture(t)
	// Simulate an unavailable trail: the audit table refuses inserts.
	if _, err := f.db.Exec(context.Background(), `ALTER TABLE audit ADD CONSTRAINT refuse CHECK(action<>'api.request') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	out := f.call(t, "ada", "PUT", "/api/things/7", `{"name":"web"}`, 503)
	if !strings.Contains(string(out), "not started") {
		t.Fatal(string(out))
	}
}

func TestDenialsAreRecordedOnceAndLimited(t *testing.T) {
	f := newFixture(t)
	f.call(t, "", "GET", "/api/things", "", 401)
	f.call(t, "bob", "GET", "/api/forbidden", "", 403)
	// A handler that recorded its own refusal is not recorded twice.
	f.call(t, "bob", "GET", "/api/self-recorded", "", 403)
	failed := f.events(t, "category=authentication")
	if len(failed) != 1 || failed[0].Actor != "anonymous" || failed[0].Action != "auth.failed" || failed[0].Outcome != "denied" || !strings.Contains(string(failed[0].Details), "Please sign in") {
		t.Fatalf("%+v", failed)
	}
	refused := f.events(t, "category=authorization")
	if len(refused) != 1 || refused[0].Actor != "bob" || refused[0].Resource != "GET /api/forbidden" {
		t.Fatalf("%+v", refused)
	}
	if own := f.events(t, "action=thing.refused"); len(own) != 1 {
		t.Fatalf("%+v", own)
	}
	for range 30 {
		f.call(t, "", "GET", "/api/things", "", 401)
	}
	if n := len(f.events(t, "category=authentication&limit=500")); n != 20 {
		t.Fatalf("expected 20 recorded failures in a minute, got %d", n)
	}
	var l limiter
	now := time.Now()
	for range 25 {
		l.allow("k", now)
	}
	if skipped, ok := l.allow("k", now.Add(2*time.Minute)); !ok || skipped != 5 {
		t.Fatalf("%d %v", skipped, ok)
	}
}

func TestFilters(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, e := range []platform.AuditEntry{
		{Actor: "ada", Action: "stack.deploy", Resource: "stack-1", Outcome: "success"},
		{Actor: "bob", Action: "stack.delete", Resource: "stack-2", Outcome: "failed: busy"},
		{Actor: "ada", Action: "auth.login", Resource: "ada", Outcome: "success"},
		{Actor: "carol", Action: "job.queued", Resource: "job-9", Outcome: "pending", Details: map[string]string{"note": "nightly backup"}},
	} {
		if err := platform.WriteAudit(ctx, f.db, e); err != nil {
			t.Fatal(err)
		}
	}
	// A row written the old way gets its category from the action.
	if _, err := f.db.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('dan','user.disable','u1','success')`); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{
		"actor=ADA": 2, "action=stack.": 2, "action=stack.deploy": 1, "action=stack*": 2, "resource=stack": 2,
		"outcome=failed": 1, "outcome=failure": 2, "category=identity": 2, "category=execution": 1, "q=nightly": 1,
		"from=2000-01-01&to=2999-01-01": 5, "to=2000-01-01": 0, "actor=ada&category=identity": 1,
	} {
		if got := len(f.events(t, query)); got != want {
			t.Errorf("%s: %d entries, want %d", query, got, want)
		}
	}
	all := f.events(t, "limit=2")
	if len(all) != 2 || len(f.events(t, "before="+strconv.FormatInt(all[1].ID, 10))) != 3 {
		t.Fatalf("%+v", all)
	}
	f.call(t, "ada", "GET", "/api/audit?category=nope", "", 400)
	f.call(t, "ada", "GET", "/api/audit?from=yesterday", "", 400)
	f.call(t, "ada", "GET", "/api/audit?limit=501", "", 400)
	var facets Facets
	_ = json.Unmarshal(f.call(t, "ada", "GET", "/api/audit/facets", "", 200), &facets)
	if len(facets.Actors) != 4 || len(facets.Categories) != len(Categories) {
		t.Fatalf("%+v", facets)
	}
	// Exports are oldest first, carry digests once sealed, and are audited.
	if _, err := f.m.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(f.call(t, "auditor", "GET", "/api/audit/export?actor=ada", "", 200))), "\n")
	var first Event
	if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &first) != nil || first.Action != "stack.deploy" || first.Digest == "" || first.Seq == nil {
		t.Fatalf("%v", lines)
	}
	if !strings.HasPrefix(lines[0], `{"schema":"wemanageit.audit/1","product":"WeManageIt","id":`) {
		t.Fatal(lines[0])
	}
	csv := string(f.call(t, "auditor", "GET", "/api/audit/export?format=csv&action=user.disable", "", 200))
	if !strings.HasPrefix(csv, "id,seq,at,") || !strings.Contains(csv, "user.disable") {
		t.Fatal(csv)
	}
	if len(f.events(t, "action=audit.export")) != 2 {
		t.Fatal("exports must be audited")
	}
	f.call(t, "ada", "GET", "/api/audit/export?format=xml", "", 400)
	if csvSafe("=cmd()") != "'=cmd()" {
		t.Fatal("formula not neutralised")
	}
}

func TestChainRevealsChangesAndRemovals(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i := range 6 {
		_ = platform.WriteAudit(ctx, f.db, platform.AuditEntry{Actor: "ada", Action: "thing.change", Resource: strconv.Itoa(i), Outcome: "success", Details: map[string]int{"n": i}})
	}
	// An entry still running is not sealed until it finishes.
	var running int64
	_ = f.db.QueryRow(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('ada','api.request','x','started') RETURNING id`).Scan(&running)
	if n, err := f.m.Seal(ctx); err != nil || n != 6 {
		t.Fatalf("%d %v", n, err)
	}
	v, err := f.m.Verify(ctx)
	if err != nil || !v.OK || v.Verified != 6 || v.Unsealed != 1 || v.HeadSeq != 6 {
		t.Fatalf("%+v %v", v, err)
	}
	_, _ = f.db.Exec(ctx, `UPDATE audit SET outcome='success' WHERE id=$1`, running)
	if n, _ := f.m.Seal(ctx); n != 1 {
		t.Fatal("finished entry not sealed")
	}
	// Changing an entry is found, once.
	_, _ = f.db.Exec(ctx, `UPDATE audit SET actor='mallory' WHERE seq=3`)
	v, _ = f.m.Verify(ctx)
	if v.OK || len(v.Problems) != 1 || v.Problems[0].Seq != 3 || v.Verified != 6 {
		t.Fatalf("%+v", v)
	}
	_, _ = f.db.Exec(ctx, `UPDATE audit SET actor='ada' WHERE seq=3`)
	// So is removing one, even if its successor's digest were rewritten.
	_, _ = f.db.Exec(ctx, `DELETE FROM audit WHERE seq=5`)
	v, _ = f.m.Verify(ctx)
	if v.OK || len(v.Problems) != 2 || !strings.Contains(v.Problems[0].Reason, "missing") {
		t.Fatalf("%+v", v)
	}
	// Recomputing digests needs the master key: another key does not match.
	other, _ := platform.NewVault(bytes.Repeat([]byte{6}, 32))
	var e Event
	e, _ = scanEvent(f.db.QueryRow(ctx, `SELECT `+eventColumns+` FROM audit WHERE seq=1`))
	if digestOf(other.Derive("audit-chain"), "", 1, e) == e.Digest || digestOf(f.m.Vault.Derive(chainPurpose), "", 1, e) != e.Digest {
		t.Fatal("digest must depend on the key")
	}
	var out Verification
	_ = json.Unmarshal(f.call(t, "ada", "GET", "/api/audit/verify", "", 200), &out)
	if out.OK {
		t.Fatal("tampered chain reported intact")
	}
	if got := f.events(t, "action=audit.verify"); len(got) != 1 || !strings.HasPrefix(got[0].Outcome, "broken") {
		t.Fatalf("%+v", got)
	}
}

func TestRetentionKeepsTheChainVerifiable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i := range 5 {
		_ = platform.WriteAudit(ctx, f.db, platform.AuditEntry{Actor: "ada", Action: "thing.change", Resource: strconv.Itoa(i), Outcome: "success"})
	}
	_, _ = f.m.Seal(ctx)
	_, _ = f.db.Exec(ctx, `UPDATE audit SET created_at=now()-interval '400 days' WHERE seq<=3`)
	// Resealing is not needed for the test: the digest covers the old time,
	// so put the original digests back over the changed timestamps.
	rows, _ := f.db.Query(ctx, `SELECT `+eventColumns+` FROM audit ORDER BY seq`)
	prev := ""
	list := []Event{}
	for rows.Next() {
		e, _ := scanEvent(rows)
		list = append(list, e)
	}
	rows.Close()
	for _, e := range list {
		prev = digestOf(f.m.Vault.Derive(chainPurpose), prev, *e.Seq, e)
		_, _ = f.db.Exec(ctx, `UPDATE audit SET digest=$2 WHERE id=$1`, e.ID, prev)
	}
	_, _ = f.db.Exec(ctx, `UPDATE audit_settings SET retention_days=365`)
	// A destination that has not forwarded them holds them back.
	_, _ = f.db.Exec(ctx, `INSERT INTO audit_destinations(id,name,kind,address,format,audit_cursor) VALUES($1,'siem','http','http://127.0.0.1:1','json',1)`, platform.ID())
	if n, err := f.m.Prune(ctx); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	_, _ = f.db.Exec(ctx, `UPDATE audit_destinations SET audit_cursor=100`)
	if n, err := f.m.Prune(ctx); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	_, _ = f.m.Seal(ctx)
	v, err := f.m.Verify(ctx)
	if err != nil || !v.OK || v.Anchor != 3 || v.Verified != 4 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestForwarding(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// An HTTP collector that fails first, then accepts.
	var mu sync.Mutex
	var bodies []string
	var headers []string
	fail := true
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			w.WriteHeader(503)
			return
		}
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		headers = append(headers, r.Header.Get("Authorization"))
	}))
	defer collector.Close()
	_ = platform.WriteAudit(ctx, f.db, platform.AuditEntry{Actor: "ada", Action: "old.entry", Resource: "r", Outcome: "success"})
	_, _ = f.m.Seal(ctx)
	var d Destination
	_ = json.Unmarshal(f.call(t, "ada", "POST", "/api/audit/destinations", `{"name":"Splunk","kind":"http","address":"`+collector.URL+`","format":"splunk","headerName":"Authorization","headerValue":"Splunk s3cret","categories":["identity"],"enabled":true}`, 200), &d)
	if !d.HasHeader || d.AuditCursor == 0 || strings.Contains(string(f.call(t, "ada", "GET", "/api/audit/destinations", "", 200)), "s3cret") {
		t.Fatalf("%+v", d)
	}
	_ = platform.WriteAudit(ctx, f.db, platform.AuditEntry{Actor: "ada", Action: "auth.login", Resource: "ada", Outcome: "success"})
	_ = platform.WriteAudit(ctx, f.db, platform.AuditEntry{Actor: "ada", Action: "stack.deploy", Resource: "s", Outcome: "success"})
	_, _ = f.m.Seal(ctx)
	f.m.Forward(ctx)
	var lastErr string
	var cursor int64
	_ = f.db.QueryRow(ctx, `SELECT last_error,audit_cursor FROM audit_destinations`).Scan(&lastErr, &cursor)
	if !strings.Contains(lastErr, "503") || cursor != d.AuditCursor {
		t.Fatalf("cursor must stay while the collector fails: %q %d", lastErr, cursor)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	_, _ = f.db.Exec(ctx, `UPDATE audit_destinations SET retry_at=NULL`)
	f.m.Forward(ctx)
	mu.Lock()
	if len(bodies) != 1 || headers[0] != "Splunk s3cret" || !strings.Contains(bodies[0], `"sourcetype":"wemanageit:audit"`) || !strings.Contains(bodies[0], `"event":{"schema":"wemanageit.audit/1","product":"WeManageIt","source":"audit",`) || !strings.Contains(bodies[0], "auth.login") || strings.Contains(bodies[0], "stack.deploy") || strings.Contains(bodies[0], "old.entry") {
		t.Fatalf("%v %v", bodies, headers)
	}
	mu.Unlock()
	// A syslog server over TCP, in CEF, with the full history.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					n, err := r.ReadString(' ')
					if err != nil {
						return
					}
					size, _ := strconv.Atoi(strings.TrimSpace(n))
					buf := make([]byte, size)
					if _, err = io.ReadFull(r, buf); err != nil {
						return
					}
					got <- string(buf)
				}
			}()
		}
	}()
	f.call(t, "ada", "POST", "/api/audit/destinations", `{"name":"syslog","kind":"syslog","address":"`+ln.Addr().String()+`","transport":"tcp","format":"cef","enabled":true,"backfill":true}`, 200)
	f.m.Forward(ctx)
	lines := []string{}
	for len(lines) < 4 {
		select {
		case l := <-got:
			lines = append(lines, l)
		case <-time.After(5 * time.Second):
			t.Fatalf("syslog received %v", lines)
		}
	}
	if !strings.HasPrefix(lines[0], "<85>1 ") || !strings.Contains(lines[0], "CEF:0|WeManageIt|WeManageIt|") || !strings.Contains(lines[0], "old.entry") {
		t.Fatal(lines[0])
	}
	// Bad input is refused.
	for _, body := range []string{
		`{"name":"x","kind":"syslog","address":"nohost","enabled":true}`,
		`{"name":"x","kind":"http","address":"ftp://x","enabled":true}`,
		`{"name":"x","kind":"http","address":"https://u:p@x","enabled":true}`,
		`{"name":"x","kind":"http","address":"https://x","categories":["nope"]}`,
		`{"name":"x","kind":"syslog","address":"h:1","headerName":"A","headerValue":"b"}`,
		`{"name":"x","kind":"http","address":"https://x","ca":"not pem"}`,
	} {
		f.call(t, "ada", "POST", "/api/audit/destinations", body, 400)
	}
	f.call(t, "ada", "POST", "/api/audit/destinations", `{"name":"SPLUNK","kind":"http","address":"https://x","enabled":false}`, 409)
	// The test button sends one entry; updates keep the header unless cleared.
	f.call(t, "ada", "POST", "/api/audit/destinations/"+d.ID+"/test", "", 200)
	var updated Destination
	_ = json.Unmarshal(f.call(t, "ada", "PUT", "/api/audit/destinations/"+d.ID, `{"name":"Splunk","kind":"http","address":"`+collector.URL+`","format":"json","headerName":"Authorization","enabled":true,"version":1}`, 200), &updated)
	if !updated.HasHeader || updated.Version != 2 {
		t.Fatalf("%+v", updated)
	}
	f.call(t, "ada", "PUT", "/api/audit/destinations/"+d.ID, `{"name":"Splunk","kind":"http","address":"`+collector.URL+`","enabled":true,"version":1}`, 409)
	f.call(t, "ada", "DELETE", "/api/audit/destinations/"+d.ID, "", 200)
	f.call(t, "ada", "DELETE", "/api/audit/destinations/"+d.ID, "", 404)
	if n := len(f.events(t, "action=audit.destination.")); n != 5 {
		t.Fatalf("%d destination entries", n)
	}
}

func TestSyslogFormats(t *testing.T) {
	rec := record{Source: "audit", Seq: 4, At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Category: "authorization", Actor: "bob", Action: "access.denied", Resource: "GET /api/x", Outcome: "denied", Address: "10.0.0.1", Details: json.RawMessage(`{"a":"b=c"}`)}
	line := syslogLine("rfc5424", rec)
	if !strings.HasPrefix(line, "<84>1 2026-01-02T03:04:05.000000Z ") || !strings.Contains(line, `[wmi@32473 seq="4" category="authorization" outcome="denied"]`) || !strings.HasSuffix(line, `"details":{"a":"b=c"}}`) {
		t.Fatal(line)
	}
	seq := int64(4)
	for _, format := range []string{"rfc5424", "json"} {
		if line := syslogLine(format, fromEvent(Event{Seq: &seq, At: rec.At, Action: "access.denied"})); !strings.Contains(line, ` {"schema":"wemanageit.audit/1","product":"WeManageIt","source":"audit",`) {
			t.Fatal(line)
		}
	}
	if c := cef(rec); !strings.Contains(c, `cs3={"a":"b\=c"}`) || !strings.Contains(c, "suser=bob") || !strings.Contains(c, "|6|") {
		t.Fatal(c)
	}
	log := syslogLine("json", record{Source: "service", At: rec.At, Level: "error", Origin: "core", Message: "boom"})
	if !strings.HasPrefix(log, "<27>1 ") || !strings.Contains(log, " log - ") || strings.Contains(log, "schema") {
		t.Fatal(log)
	}
}
