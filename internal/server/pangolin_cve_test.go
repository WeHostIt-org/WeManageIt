package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/pangolin/pangolintest"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestPangolinVulnerabilityExposure feeds Pangolin ingress into
// vulnerability priorities and reports for the exact images running behind
// each resource: raw TCP counts as unauthenticated, stale evidence still
// counts, and incomplete evidence is shown as unknown, never as isolation.
func TestPangolinVulnerabilityExposure(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	web, db := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	images := &fakeImages{exports: map[string]int{}, names: map[string]string{}, images: map[string][]string{web: {"openssl@3.0.9-1"}, db: {"busybox@1.36.0"}}}
	images.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/shop-web-1"}, "Image": "ghcr.io/team/web:1", "ImageID": web, "State": "running", "Ports": []map[string]any{{"PrivatePort": 80, "Type": "tcp"}}},
		{"Id": strings.Repeat("2", 64), "Names": []string{"/db-1"}, "Image": "busybox:1", "ImageID": db, "State": "running", "Ports": []map[string]any{}},
	}
	engine := httptest.NewTLSServer(images)
	defer engine.Close()

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "pangolincve_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	dbPool, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer dbPool.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	app, err := New(dbPool, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"busybox": {{Advisory: "CVE-2022-48174", Fixed: "1.36.1-r1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Source: "Alpine", Ecosystem: "alpine"}},
	}}
	app.Vulns.Dir = filepath.Join(t.TempDir(), "work")
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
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
	call("POST", "/api/auth/setup", map[string]string{"username": "cve-admin", "password": "cve-long-password", "setupToken": "setup"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	shop := idFrom(call("POST", "/api/environments", map[string]any{"name": "shop", "endpoint": engine.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	job := idFrom(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202))
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var j struct{ State, Output string }
		json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
		if j.State == "succeeded" {
			break
		}
		if j.State == "failed" || time.Now().After(deadline) {
			t.Fatalf("scan %s: %s", j.State, j.Output)
		}
	}
	type finding struct {
		Advisory, Ingress string
		Priority          int
		Rationale         []struct {
			Factor, Detail, Source string
			Points                 float64
		}
	}
	findings := func(query string) map[string]finding {
		var page struct{ Items []finding }
		json.Unmarshal(call("GET", "/api/vulnerabilities/findings?"+query, nil, 200), &page)
		out := map[string]finding{}
		for _, f := range page.Items {
			out[f.Advisory] = f
		}
		return out
	}
	factor := func(f finding) string {
		for _, x := range f.Rationale {
			if x.Factor == "Ingress" {
				return fmt.Sprintf("%s [%s] %g", x.Detail, x.Source, x.Points)
			}
		}
		return ""
	}
	before := findings("")
	if len(before) != 2 || before["CVE-2023-5363"].Ingress != "" || factor(before["CVE-2023-5363"]) != "" {
		t.Fatalf("before Pangolin %+v", before)
	}

	// Pangolin publishes the web container behind sign-in and the database
	// as a raw TCP port.
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}}
	p.Resources = []*pangolintest.Resource{
		{ResourceID: 1, NiceID: "shop", Name: "Shop", Mode: "http", FullDomain: pangolinPtr("shop.example.com"), SSO: true, Enabled: true, Org: "acme"},
		{ResourceID: 2, NiceID: "db", Name: "DB", Mode: "tcp", ProxyPort: pangolinPtr(15432), Enabled: true, Org: "acme"},
	}
	p.Targets = []*pangolintest.Target{
		{TargetID: 10, ResourceID: 1, SiteID: 1, IP: "shop-web-1", Port: 80, Mode: "http", Enabled: true},
		{TargetID: 20, ResourceID: 2, SiteID: 1, IP: "db-1", Port: 5432, Mode: "tcp", Enabled: true},
	}
	p.Unlock()
	conn := idFrom(call("POST", "/api/pangolin/connections", map[string]any{"name": "Edge", "url": p.API(), "orgId": "acme", "apiKey": "org-key", "caPem": p.CA()}, 200))
	call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	call("PUT", "/api/pangolin/connections/"+conn+"/sites/1/link", map[string]string{"environmentId": shop}, 200)

	after := findings("")
	webF, dbF := after["CVE-2023-5363"], after["CVE-2022-48174"]
	if webF.Ingress != "authenticated" || factor(webF) != "Public: Shop (shop.example.com) behind Pangolin sign-in [Pangolin Edge] 8" || webF.Priority != before["CVE-2023-5363"].Priority+8 {
		t.Fatalf("web %d→%d %q %q", before["CVE-2023-5363"].Priority, webF.Priority, webF.Ingress, factor(webF))
	}
	if dbF.Ingress != "unauthenticated" || !strings.Contains(factor(dbF), "raw TCP with no Pangolin authentication [Pangolin Edge] 15") {
		t.Fatalf("db %q %q", dbF.Ingress, factor(dbF))
	}
	if got := findings("ingress=public"); len(got) != 2 {
		t.Fatalf("public %d", len(got))
	}
	if got := findings("ingress=unauthenticated"); len(got) != 1 || got["CVE-2022-48174"].Advisory == "" {
		t.Fatalf("unauthenticated %+v", got)
	}
	call("GET", "/api/vulnerabilities/findings?ingress=everywhere", nil, 400)
	var report struct {
		Columns []string
		Rows    [][]string
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/reports/vulnerabilities", nil, 200), &report)
	col := -1
	for i, c := range report.Columns {
		if c == "Ingress" {
			col = i
		}
	}
	if col < 0 || len(report.Rows) != 2 || report.Rows[0][col] == "" {
		t.Fatalf("report %v %v", report.Columns, report.Rows)
	}

	// Stale evidence still counts, and says so.
	dbPool.Exec(ctx, `UPDATE pangolin_connections SET synced_at=now()-interval '2 hours'`)
	if err = app.Vulns.Reprioritize(ctx); err != nil {
		t.Fatal(err)
	}
	if f := findings("")["CVE-2023-5363"]; f.Ingress != "authenticated" || !strings.Contains(factor(f), "stale evidence, still counted") {
		t.Fatalf("stale %q", factor(f))
	}
	// Without the web route and with a failed import, its exposure is
	// unknown: no points either way, and said plainly.
	p.Lock()
	p.Resources[0].Enabled = false
	p.Unlock()
	call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 200)
	p.Lock()
	p.Fail["/org/acme/sites"] = 5
	p.Unlock()
	call("POST", "/api/pangolin/connections/"+conn+"/sync", nil, 502)
	app.Vulns.Reprioritize(ctx)
	f := findings("")["CVE-2023-5363"]
	if f.Ingress != "" || !strings.Contains(factor(f), "Unknown: shop: Edge's last import failed; not treated as unreachable") || f.Priority != before["CVE-2023-5363"].Priority {
		t.Fatalf("incomplete %q %q %d", f.Ingress, factor(f), f.Priority)
	}
}
