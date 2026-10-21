package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 stores objects written with signed requests, and fails while
// fail is set.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	fail    int
}

func (s *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=archive-key/") {
		w.WriteHeader(403)
		io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>unsigned</Message></Error>")
		return
	}
	if s.fail != 0 {
		w.WriteHeader(s.fail)
		io.WriteString(w, "<Error><Code>InternalError</Code><Message>storage down</Message></Error>")
		return
	}
	switch r.Method {
	case "PUT":
		b, _ := io.ReadAll(r.Body)
		s.objects[r.URL.Path] = b
	case "DELETE":
		delete(s.objects, r.URL.Path)
		w.WriteHeader(204)
	}
}

// TestServiceLogArchive writes each complete hour of service logs to
// S3-compatible storage as gzip-compressed JSON lines, once, checks the
// storage before it is turned on, keeps the secret key sealed, records
// failures without losing its place, and keeps lines that are not
// archived yet past their retention.
func TestServiceLogArchive(t *testing.T) {
	f := newInfraFixture(t, "logarchive", nil)
	db := f.app.ServiceLogs.DB
	store := &fakeS3{objects: map[string][]byte{}}
	srv := httptest.NewServer(store)
	defer srv.Close()
	base := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	now := base.Add(2*time.Hour + 5*time.Minute)
	f.app.ServiceLogs.Now = func() time.Time { return now }
	db.Exec(f.ctx, `DELETE FROM service_logs`)
	for _, l := range []struct {
		at      time.Time
		message string
	}{{base.Add(10 * time.Minute), "first line"}, {base.Add(50 * time.Minute), "second \"quoted\" line"}, {base.Add(70 * time.Minute), "next hour"}, {base.Add(125 * time.Minute), "current hour"}} {
		db.Exec(f.ctx, `INSERT INTO service_logs(at,source,level,message) VALUES($1,'core','info',$2)`, l.at, l.message)
	}
	type archive struct {
		Enabled, HasSecret, PathStyle bool
		Endpoint, Bucket, Prefix      string
		Through, LastRun              *time.Time
		Objects, Version              int
		Error                         string
	}
	var a archive
	f.decode(f.call(f.admin, "GET", "/api/service-logs/archive", nil, 200), &a)
	if a.Enabled || a.HasSecret || a.Version != 1 {
		t.Fatalf("defaults %+v", a)
	}
	in := map[string]any{"enabled": true, "endpoint": srv.URL, "region": "eu-west-1", "bucket": "logs", "prefix": "/wmi/prod/", "pathStyle": true,
		"accessKey": "archive-key", "secretKey": "archive-secret-value", "version": a.Version}
	bad := map[string]any{}
	for k, v := range in {
		bad[k] = v
	}
	bad["endpoint"] = "ftp://example.org"
	f.call(f.admin, "PUT", "/api/service-logs/archive", bad, 400)
	bad["endpoint"], bad["accessKey"] = srv.URL, "wrong-key"
	if !strings.Contains(string(f.call(f.admin, "PUT", "/api/service-logs/archive", bad, 400)), "refused a test write") {
		t.Fatal("probe")
	}
	f.decode(f.call(f.admin, "PUT", "/api/service-logs/archive", in, 200), &a)
	if !a.Enabled || !a.HasSecret || a.Prefix != "wmi/prod" || a.Through == nil || !a.Through.Equal(base) || len(store.objects) != 0 {
		t.Fatalf("enabled %+v %v", a, store.objects)
	}
	var raw string
	db.QueryRow(f.ctx, `SELECT value::text FROM settings WHERE key='service_log_archive'`).Scan(&raw)
	if strings.Contains(raw, "archive-secret-value") {
		t.Fatal("secret key stored in the clear")
	}

	// The two complete hours are written; the current one waits.
	f.decode(f.call(f.admin, "POST", "/api/service-logs/archive/run", nil, 200), &a)
	if a.Objects != 2 || a.Error != "" || !a.Through.Equal(base.Add(2*time.Hour)) || len(store.objects) != 2 {
		t.Fatalf("after run %+v %v", a, store.objects)
	}
	read := func(path string) []map[string]any {
		t.Helper()
		zr, err := gzip.NewReader(bytes.NewReader(store.objects[path]))
		if err != nil {
			t.Fatalf("%s: %v (%v)", path, err, store.objects)
		}
		var out []map[string]any
		dec := json.NewDecoder(zr)
		for dec.More() {
			var l map[string]any
			if err = dec.Decode(&l); err != nil {
				t.Fatal(err)
			}
			out = append(out, l)
		}
		return out
	}
	first := read("/logs/wmi/prod/service-logs/2026/10/01/09.jsonl.gz")
	if len(first) != 2 || first[0]["message"] != "first line" || first[1]["message"] != `second "quoted" line` || first[0]["source"] != "core" || first[0]["level"] != "info" {
		t.Fatalf("first hour %v", first)
	}
	if second := read("/logs/wmi/prod/service-logs/2026/10/01/10.jsonl.gz"); len(second) != 1 {
		t.Fatalf("second hour %v", second)
	}
	f.decode(f.call(f.admin, "POST", "/api/service-logs/archive/run", nil, 200), &a)
	if a.Objects != 2 {
		t.Fatalf("archived again: %+v", a)
	}

	// A failing storage leaves the place and says why.
	now = now.Add(time.Hour)
	store.mu.Lock()
	store.fail = 500
	store.mu.Unlock()
	f.decode(f.call(f.admin, "POST", "/api/service-logs/archive/run", nil, 200), &a)
	if !strings.Contains(a.Error, "storage down") || !a.Through.Equal(base.Add(2*time.Hour)) {
		t.Fatalf("failed run %+v", a)
	}
	store.mu.Lock()
	store.fail = 0
	store.mu.Unlock()
	f.decode(f.call(f.admin, "POST", "/api/service-logs/archive/run", nil, 200), &a)
	if a.Error != "" || a.Objects != 3 || len(read("/logs/wmi/prod/service-logs/2026/10/01/11.jsonl.gz")) != 1 {
		t.Fatalf("recovered %+v", a)
	}

	// Retention never removes lines not archived yet.
	db.Exec(f.ctx, `DELETE FROM service_logs`)
	db.Exec(f.ctx, `INSERT INTO service_logs(at,source,level,message) VALUES(now()-interval '10 days','core','info','archived'),(now()-interval '8 days','core','info','not archived')`)
	db.Exec(f.ctx, `UPDATE settings SET value=jsonb_set(value,'{through}',to_jsonb(now()-interval '9 days')) WHERE key='service_log_archive'`)
	f.app.ServiceLogs.Prune(f.ctx)
	var kept []string
	rows, _ := db.Query(f.ctx, `SELECT message FROM service_logs ORDER BY at`)
	for rows.Next() {
		var m string
		rows.Scan(&m)
		kept = append(kept, m)
	}
	rows.Close()
	if len(kept) != 1 || kept[0] != "not archived" {
		t.Fatalf("kept %v", kept)
	}

	// Off: nothing is written, and retention applies as before.
	f.decode(f.call(f.admin, "GET", "/api/service-logs/archive", nil, 200), &a)
	f.decode(f.call(f.admin, "PUT", "/api/service-logs/archive", map[string]any{"enabled": false, "endpoint": srv.URL, "bucket": "logs", "accessKey": "archive-key", "version": a.Version}, 200), &a)
	f.app.ServiceLogs.Prune(f.ctx)
	var left int
	db.QueryRow(f.ctx, `SELECT count(*) FROM service_logs`).Scan(&left)
	if left != 0 || !a.HasSecret {
		t.Fatalf("off: %d lines left, %+v", left, a)
	}
	viewer := f.user("archive-viewer", "viewer")
	f.call(viewer, "GET", "/api/service-logs/archive", nil, 403)
	f.call(viewer, "POST", "/api/service-logs/archive/run", nil, 403)
	var audited int
	db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='service_logs.archive'`).Scan(&audited)
	if audited != 2 {
		t.Fatalf("%d audit entries", audited)
	}
}
