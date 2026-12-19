package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestUndeployedFindings checks that findings of images no server uses any
// more are resolved as No Longer Deployed: a replaced image resolves, an
// image another server still runs does not, a failed or partial scan
// resolves nothing, a redeployed image reopens its findings with the same
// first-seen and due dates, plans leave unlinked images out, and the
// watcher reconciles findings left open before.
func TestUndeployedFindings(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	old, replacement, shared := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("c", 64)
	shopImages := &fakeImages{exports: map[string]int{}, images: map[string][]string{
		old: {"openssl@3.0.9-1"}, replacement: {"curl@8.0.0"}, shared: {"zlib@1.2.13"},
	}}
	shopImages.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "web:1", "ImageID": old, "State": "running"},
		{"Id": strings.Repeat("2", 64), "Names": []string{"/api"}, "Image": "lib:1", "ImageID": shared, "State": "running"},
	}
	blogImages := &fakeImages{exports: map[string]int{}, images: map[string][]string{shared: {"zlib@1.2.13"}}}
	blogImages.containers = []map[string]any{
		{"Id": strings.Repeat("3", 64), "Names": []string{"/app"}, "Image": "lib:1", "ImageID": shared, "State": "running"},
	}
	// The blog engine can be made unreachable.
	var blogDown atomic.Bool
	shopEngine := httptest.NewTLSServer(shopImages)
	defer shopEngine.Close()
	blogEngine := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blogDown.Load() && strings.Contains(r.URL.Path, "/containers/json") {
			w.WriteHeader(500)
			return
		}
		blogImages.ServeHTTP(w, r)
	}))
	defer blogEngine.Close()

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "undeployed_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Ecosystem: "debian"}},
		"curl":    {{Advisory: "CVE-2023-38545", Fixed: "8.4.0", Status: "fixed", Severity: "HIGH", Score: 7.5, Ecosystem: "debian"}},
		"zlib":    {{Advisory: "CVE-2022-37434", Fixed: "1.2.13.1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Ecosystem: "debian"}},
	}}
	app.Vulns.Dir = filepath.Join(t.TempDir(), "work")
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(job string) (string, string) {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("execution did not finish")
		return "", ""
	}
	scan := func(env string) (string, string) {
		t.Helper()
		return wait(id(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": env}, 202)))
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "undeployed-admin", "password": "undeployed-long-password", "setupToken": "setup"}, 200)
	server := func(name string, engine *httptest.Server) string {
		cert := engine.TLS.Certificates[0]
		ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
		keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		return id(call("POST", "/api/environments", map[string]any{"name": name, "endpoint": engine.URL, "tags": []string{},
			"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	}
	shop, blog := server("shop", shopEngine), server("blog", blogEngine)
	type finding struct {
		ID, Advisory string
		ResolvedAt   *time.Time
		FirstSeen    time.Time
		DueAt        *time.Time
		Overdue      bool
	}
	find := func(advisory string) finding {
		t.Helper()
		var page struct{ Items []finding }
		json.Unmarshal(call("GET", "/api/vulnerabilities/findings?state=all", nil, 200), &page)
		for _, f := range page.Items {
			if f.Advisory == advisory {
				return f
			}
		}
		t.Fatalf("%s not found", advisory)
		return finding{}
	}
	lastEvent := func(id string) struct{ Kind, Detail string } {
		t.Helper()
		var d struct {
			Events []struct{ Kind, Detail string }
		}
		json.Unmarshal(call("GET", "/api/vulnerabilities/findings/"+id, nil, 200), &d)
		return d.Events[len(d.Events)-1]
	}
	for _, env := range []string{shop, blog} {
		if state, output := scan(env); state != "succeeded" {
			t.Fatal(output)
		}
	}
	openssl, zlib := find("CVE-2023-5363"), find("CVE-2022-37434")
	// First found long ago, so it is overdue.
	if _, err = db.Exec(ctx, `UPDATE vuln_findings SET first_seen=now()-interval '400 days' WHERE id=$1`, openssl.ID); err != nil {
		t.Fatal(err)
	}
	if state, output := scan(shop); state != "succeeded" {
		t.Fatal(output)
	}
	openssl = find(openssl.Advisory)
	if !openssl.Overdue || openssl.DueAt == nil {
		t.Fatalf("not overdue %+v", openssl)
	}

	// web now runs the replacement and api is gone from shop: the old image
	// runs nowhere, the shared one still runs on blog.
	shopImages.mu.Lock()
	shopImages.containers = []map[string]any{{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "web:1", "ImageID": replacement, "State": "running"}}
	shopImages.mu.Unlock()
	state, output := scan(shop)
	if state != "succeeded" || !strings.Contains(output, "no longer deployed on any Server") {
		t.Fatalf("%s\n%s", state, output)
	}
	if f := find(openssl.Advisory); f.ResolvedAt == nil {
		t.Fatalf("replaced image still open %+v", f)
	}
	if e := lastEvent(openssl.ID); e.Kind != "resolved" || !strings.HasPrefix(e.Detail, "No Longer Deployed") {
		t.Fatalf("event %+v", e)
	}
	if f := find(zlib.Advisory); f.ResolvedAt != nil {
		t.Fatalf("image still used on blog resolved %+v", f)
	}
	var overview struct{ Overdue int }
	json.Unmarshal(call("GET", "/api/vulnerabilities", nil, 200), &overview)
	if overview.Overdue != 0 {
		t.Fatalf("overdue %d after the image went", overview.Overdue)
	}

	// blog is unreachable and its app gone: a failed scan changes nothing.
	blogDown.Store(true)
	blogImages.mu.Lock()
	blogImages.containers = []map[string]any{}
	blogImages.mu.Unlock()
	if state, _ := scan(blog); state != "failed" {
		t.Fatalf("scan of an unreachable server %s", state)
	}
	if state, _ := scan(shop); state != "succeeded" {
		t.Fatal("shop scan")
	}
	if f := find(zlib.Advisory); f.ResolvedAt != nil {
		t.Fatalf("resolved after a failed scan %+v", f)
	}
	// blog is back, but the shared image's SBOM cannot be read: a partial
	// scan keeps its link.
	blogDown.Store(false)
	blogImages.mu.Lock()
	blogImages.containers = []map[string]any{{"Id": strings.Repeat("3", 64), "Names": []string{"/app"}, "Image": "lib:1", "ImageID": shared, "State": "running"}}
	delete(blogImages.images, shared)
	blogImages.mu.Unlock()
	if state, _ := scan(blog); state != "failed" {
		t.Fatalf("partial scan %s", state)
	}
	var links int
	db.QueryRow(ctx, `SELECT count(*) FROM vuln_links l JOIN vuln_artifacts a ON a.id=l.artifact_id WHERE a.identity=$1`, shared).Scan(&links)
	if f := find(zlib.Advisory); f.ResolvedAt != nil || links != 1 {
		t.Fatalf("partial scan resolved %+v (%d links)", f, links)
	}

	// Plans leave out images no server uses: reopen the old finding by hand.
	if _, err = db.Exec(ctx, `UPDATE vuln_findings SET resolved_at=NULL WHERE id=$1`, openssl.ID); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Items []struct{ Findings []struct{ ID string } }
	}
	json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Everything", "filter": map[string]any{}}, 200), &plan)
	for _, item := range plan.Items {
		for _, f := range item.Findings {
			if f.ID == openssl.ID {
				t.Fatalf("plan targets an image no server runs: %+v", plan)
			}
		}
	}
	// The watcher reconciles it. It leaves the findings alone while a scan
	// or a remediation run is under way, so a round that meets one (a
	// scheduled full scan the watcher itself queued, on a slow machine) is
	// followed by another.
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(250 * time.Millisecond) {
		if err = app.Vulns.Check(ctx); err != nil {
			t.Fatal(err)
		}
		f := find(openssl.Advisory)
		if f.ResolvedAt != nil {
			break
		}
		if time.Now().After(deadline) {
			var running []string
			rows, _ := db.Query(ctx, `SELECT kind||' '||resource FROM jobs WHERE state='running'`)
			for rows.Next() {
				var s string
				rows.Scan(&s)
				running = append(running, s)
			}
			rows.Close()
			t.Fatalf("not reconciled %+v (running jobs: %v)", f, running)
		}
	}
	if err = app.Vulns.Check(ctx); err != nil {
		t.Fatal(err)
	}
	var events int
	db.QueryRow(ctx, `SELECT count(*) FROM vuln_events WHERE finding_id=$1 AND kind='resolved'`, openssl.ID).Scan(&events)
	if events != 2 {
		t.Fatalf("%d resolved events: reconciliation is not idempotent", events)
	}

	// Matching SBOMs again (the database refresh the watcher queued, or one
	// that matches the old image's SBOM by name) does not reopen findings of
	// an image no server uses: before, a refresh reopened them and the next
	// round resolved them again, one more resolved event each time.
	var owner platform.User
	if err = db.QueryRow(ctx, `SELECT id,username,role FROM users WHERE username='undeployed-admin'`).Scan(&owner.ID, &owner.Username, &owner.Role); err != nil {
		t.Fatal(err)
	}
	var oldArtifact string
	if err = db.QueryRow(ctx, `SELECT artifact_id::text FROM vuln_findings WHERE id=$1`, openssl.ID).Scan(&oldArtifact); err != nil {
		t.Fatal(err)
	}
	for _, job := range []struct {
		kind, resource string
		payload        any
	}{
		{"vulnerability.refresh", "vulnerability-database", struct{}{}},
		{"vulnerability.rescan", "vulnerability-sbom:" + oldArtifact, struct{ Artifacts []string }{[]string{oldArtifact}}},
	} {
		var queued string
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
			j, err := app.Jobs.Enqueue(ctx, owner, job.kind, job.resource, job.kind, job.payload)
			if err == nil {
				queued = j.ID
				break
			}
			// The watcher's own refresh may still be running.
			if time.Now().After(deadline) {
				t.Fatalf("%s: %v", job.kind, err)
			}
		}
		if state, output := wait(queued); state != "succeeded" {
			t.Fatalf("%s %s\n%s", job.kind, state, output)
		}
		if err = app.Vulns.Check(ctx); err != nil {
			t.Fatal(err)
		}
		if f := find(openssl.Advisory); f.ResolvedAt == nil {
			t.Fatalf("%s reopened a finding of an image no server uses %+v", job.kind, f)
		}
		db.QueryRow(ctx, `SELECT count(*) FROM vuln_events WHERE finding_id=$1 AND kind IN ('resolved','reopened')`, openssl.ID).Scan(&events)
		if events != 2 {
			t.Fatalf("%d resolved or reopened events after %s", events, job.kind)
		}
	}

	// Deployed again: the finding reopens, first seen and overdue as before.
	shopImages.mu.Lock()
	shopImages.containers[0]["ImageID"] = old
	shopImages.mu.Unlock()
	if state, output := scan(shop); state != "succeeded" {
		t.Fatal(output)
	}
	f := find(openssl.Advisory)
	if f.ResolvedAt != nil || f.FirstSeen.Sub(openssl.FirstSeen).Abs() > time.Second || !f.Overdue || f.DueAt == nil || !f.DueAt.Equal(*openssl.DueAt) {
		t.Fatalf("redeployed %+v, before %+v", f, openssl)
	}
	if e := lastEvent(openssl.ID); e.Kind != "reopened" {
		t.Fatalf("event %+v", e)
	}
}
