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

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/pangolin/pangolintest"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// cveFixture is a server with two vulnerable running containers on a
// stand-in engine (shop-web-1 with openssl, db-1 with busybox), scanned,
// and a Pangolin stand-in publishing them: Shop behind sign-in, DB as raw
// TCP.
type cveFixture struct {
	t        *testing.T
	ctx      context.Context
	app      *App
	db       *pgxpool.Pool
	images   *fakeImages
	scanner  *fakeScanner
	p        *pangolintest.Server
	shop     string
	conn     string
	admin    *http.Client
	approver *http.Client
	srv      *httptest.Server
}

type cveFinding struct {
	ID, Advisory, Ingress, Workflow string
	Priority                        int
	Rationale                       []struct {
		Factor, Detail, Source string
		Points                 float64
	}
}

func (f *cveFixture) as(c *http.Client, method, path string, body any, want int) []byte {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		f.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	return data
}

func (f *cveFixture) call(method, path string, body any, want int) []byte {
	f.t.Helper()
	return f.as(f.admin, method, path, body, want)
}

// scan scans the shop server and waits for it.
func (f *cveFixture) scan() {
	f.t.Helper()
	job := idFrom(f.call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": f.shop}, 202))
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var j struct{ State, Output string }
		json.Unmarshal(f.call("GET", "/api/jobs/"+job, nil, 200), &j)
		if j.State == "succeeded" {
			return
		}
		if j.State == "failed" || time.Now().After(deadline) {
			f.t.Fatalf("scan %s: %s", j.State, j.Output)
		}
	}
}

func (f *cveFixture) findings(query string) map[string]cveFinding {
	var page struct{ Items []cveFinding }
	json.Unmarshal(f.call("GET", "/api/vulnerabilities/findings?"+query, nil, 200), &page)
	out := map[string]cveFinding{}
	for _, x := range page.Items {
		out[x.Advisory] = x
	}
	return out
}

func ingressFactor(x cveFinding) string {
	for _, r := range x.Rationale {
		if r.Factor == "Ingress" {
			return fmt.Sprintf("%s [%s] %g", r.Detail, r.Source, r.Points)
		}
	}
	return ""
}

// linkPangolin connects the Pangolin stand-in and links its site to shop.
func (f *cveFixture) linkPangolin() {
	f.t.Helper()
	f.p.Contract(f.t)
	f.conn = idFrom(f.call("POST", "/api/pangolin/connections", map[string]any{"name": "Edge", "url": f.p.API(), "orgId": "acme", "apiKey": "org-key", "caPem": f.p.CA()}, 200))
	f.call("POST", "/api/pangolin/connections/"+f.conn+"/sync", nil, 200)
	f.call("PUT", "/api/pangolin/connections/"+f.conn+"/sites/1/link", map[string]string{"environmentId": f.shop}, 200)
}

func newCVEFixture(t *testing.T) *cveFixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)
	f := &cveFixture{t: t, ctx: ctx}
	web, db := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	f.images = &fakeImages{exports: map[string]int{}, names: map[string]string{}, images: map[string][]string{web: {"openssl@3.0.9-1"}, db: {"busybox@1.36.0"}}}
	f.images.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/shop-web-1"}, "Image": "ghcr.io/team/web:1", "ImageID": web, "State": "running", "Ports": []map[string]any{{"PrivatePort": 80, "Type": "tcp"}}},
		{"Id": strings.Repeat("2", 64), "Names": []string{"/db-1"}, "Image": "busybox:1", "ImageID": db, "State": "running", "Ports": []map[string]any{}},
	}
	engine := httptest.NewTLSServer(f.images)
	t.Cleanup(engine.Close)
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "pangolincve_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	if f.db, err = platform.OpenDatabase(ctx, u.String()); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	if f.app, err = New(f.db, vault, "setup", t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	f.scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"busybox": {{Advisory: "CVE-2022-48174", Fixed: "1.36.1-r1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Source: "Alpine", Ecosystem: "alpine"}},
	}}
	f.app.Vulns.Scanner = f.scanner
	f.app.Vulns.Dir = filepath.Join(t.TempDir(), "work")
	f.srv = httptest.NewServer(f.app)
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() {
		stopWorker()
		<-workerDone
		f.srv.Close()
		f.db.Close()
		rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		rootDB.Close()
	})
	jar, _ := cookiejar.New(nil)
	f.admin = &http.Client{Jar: jar}
	f.call("POST", "/api/auth/setup", map[string]string{"username": "cve-admin", "password": "cve-long-password", "setupToken": "setup"}, 200)
	f.call("POST", "/api/users", map[string]string{"username": "cve-approver", "password": "cve-approver-password", "role": "admin"}, 201)
	approverJar, _ := cookiejar.New(nil)
	f.approver = &http.Client{Jar: approverJar}
	f.as(f.approver, "POST", "/api/auth/login", map[string]string{"username": "cve-approver", "password": "cve-approver-password"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	f.shop = idFrom(f.call("POST", "/api/environments", map[string]any{"name": "shop", "endpoint": engine.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	f.scan()
	f.p = pangolintest.New()
	t.Cleanup(f.p.Close)
	f.p.Lock()
	f.p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}}
	f.p.RoleList = []*pangolintest.Role{{RoleID: 2, Name: "Member", Org: "acme"}, {RoleID: 3, Name: "Security", Org: "acme"}}
	f.p.Resources = []*pangolintest.Resource{
		{ResourceID: 1, NiceID: "shop", Name: "Shop", Mode: "http", FullDomain: pangolinPtr("shop.example.com"), SSO: true, Enabled: true, Org: "acme", Roles: []int{2}},
		{ResourceID: 2, NiceID: "db", Name: "DB", Mode: "tcp", ProxyPort: pangolinPtr(15432), Enabled: true, Org: "acme"},
	}
	f.p.Targets = []*pangolintest.Target{
		{TargetID: 10, ResourceID: 1, SiteID: 1, IP: "shop-web-1", Port: 80, Mode: "http", Enabled: true},
		{TargetID: 20, ResourceID: 2, SiteID: 1, IP: "db-1", Port: 5432, Mode: "tcp", Enabled: true},
	}
	f.p.Unlock()
	return f
}

// TestPangolinVulnerabilityExposure feeds Pangolin ingress into
// vulnerability priorities and reports for the exact images running behind
// each resource: raw TCP counts as unauthenticated, stale evidence still
// counts, and incomplete evidence is shown as unknown, never as isolation.
func TestPangolinVulnerabilityExposure(t *testing.T) {
	f := newCVEFixture(t)
	before := f.findings("")
	if len(before) != 2 || before["CVE-2023-5363"].Ingress != "" || ingressFactor(before["CVE-2023-5363"]) != "" {
		t.Fatalf("before Pangolin %+v", before)
	}
	f.linkPangolin()
	after := f.findings("")
	webF, dbF := after["CVE-2023-5363"], after["CVE-2022-48174"]
	if webF.Ingress != "authenticated" || ingressFactor(webF) != "Public: Shop (shop.example.com) behind Pangolin sign-in [Pangolin Edge] 8" || webF.Priority != before["CVE-2023-5363"].Priority+8 {
		t.Fatalf("web %d→%d %q %q", before["CVE-2023-5363"].Priority, webF.Priority, webF.Ingress, ingressFactor(webF))
	}
	if dbF.Ingress != "unauthenticated" || !strings.Contains(ingressFactor(dbF), "raw TCP with no Pangolin authentication [Pangolin Edge] 15") {
		t.Fatalf("db %q %q", dbF.Ingress, ingressFactor(dbF))
	}
	if got := f.findings("ingress=public"); len(got) != 2 {
		t.Fatalf("public %d", len(got))
	}
	if got := f.findings("ingress=unauthenticated"); len(got) != 1 || got["CVE-2022-48174"].Advisory == "" {
		t.Fatalf("unauthenticated %+v", got)
	}
	f.call("GET", "/api/vulnerabilities/findings?ingress=everywhere", nil, 400)
	var report struct {
		Columns []string
		Rows    [][]string
	}
	json.Unmarshal(f.call("GET", "/api/vulnerabilities/reports/vulnerabilities", nil, 200), &report)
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
	f.db.Exec(f.ctx, `UPDATE pangolin_connections SET synced_at=now()-interval '2 hours'`)
	if err := f.app.Vulns.Reprioritize(f.ctx); err != nil {
		t.Fatal(err)
	}
	if x := f.findings("")["CVE-2023-5363"]; x.Ingress != "authenticated" || !strings.Contains(ingressFactor(x), "stale evidence, still counted") {
		t.Fatalf("stale %q", ingressFactor(x))
	}
	// Without the web route and with a failed import, its exposure is
	// unknown: no points either way, and said plainly.
	f.p.Lock()
	f.p.Resources[0].Enabled = false
	f.p.Unlock()
	f.call("POST", "/api/pangolin/connections/"+f.conn+"/sync", nil, 200)
	f.p.Lock()
	f.p.Fail["/org/acme/sites"] = 5
	f.p.Unlock()
	f.call("POST", "/api/pangolin/connections/"+f.conn+"/sync", nil, 502)
	f.app.Vulns.Reprioritize(f.ctx)
	x := f.findings("")["CVE-2023-5363"]
	if x.Ingress != "" || !strings.Contains(ingressFactor(x), "Unknown: shop: Edge's last import failed; not treated as unreachable") || x.Priority != before["CVE-2023-5363"].Priority {
		t.Fatalf("incomplete %q %q %d", x.Ingress, ingressFactor(x), x.Priority)
	}
}
