package registries

import (
	"bytes"
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"wemanageit/internal/platform"
)

// zotAnswers are what zot 2.1.24 answered for an image it had scanned, a
// clean one and one still waiting.
const zotAnswers = `{"data":{"ImageList":{"Results":[
{"Tag":"latest","Digest":"sha256:ac","PushTimestamp":"2026-12-28T20:33:59.146240551Z","LastPullTimestamp":"1970-01-01T00:00:00Z","Vulnerabilities":{"MaxSeverity":"","Count":0,"CriticalCount":0,"HighCount":0,"MediumCount":0,"LowCount":0,"UnknownCount":0}},
{"Tag":"clean","Digest":"sha256:bd","PushTimestamp":"2026-12-28T20:34:02Z","LastPullTimestamp":"2026-12-28T21:00:00Z","Vulnerabilities":{"MaxSeverity":"NONE","Count":0,"CriticalCount":0,"HighCount":0,"MediumCount":0,"LowCount":0,"UnknownCount":0}},
{"Tag":"tc","Digest":"sha256:5b","PushTimestamp":"2026-12-28T20:34:04Z","LastPullTimestamp":"1970-01-01T00:00:00Z","Vulnerabilities":{"MaxSeverity":"CRITICAL","Count":1,"CriticalCount":1,"HighCount":0,"MediumCount":0,"LowCount":0,"UnknownCount":0}}]}}}`

const zotFindings = `{"data":{"CVEListForImage":{"Page":{"TotalCount":1},"CVEList":[{"Id":"CVE-2022-37434","Title":"zlib: heap-based buffer over-read","Severity":"CRITICAL","Reference":"https://www.cve.org/CVERecord?id=CVE-2022-37434","PackageList":[{"Name":"zlib","PackagePath":"Not Specified","InstalledVersion":"1.2.12-r0","FixedVersion":"1.2.12-r2"}]}]}}}`

// TestRegistryScans reads what the Registry add-on's own scanner found, and
// says so of a registry that scans nothing (WMI-3558).
func TestRegistryScans(t *testing.T) {
	zot := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "wemanageit" || p != "0123456789abcdef" {
			w.Header().Set("WWW-Authenticate", `Basic realm="zot"`)
			w.WriteHeader(401)
			return
		}
		q := r.URL.Query().Get("query")
		switch {
		case r.URL.Path != searchPath:
			w.WriteHeader(404)
		case strings.HasPrefix(q, `{ImageList(repo:"team/app")`):
			fmt.Fprint(w, zotAnswers)
		case strings.HasPrefix(q, `{CVEListForImage(image:"team/app:tc",`):
			fmt.Fprint(w, zotFindings)
		default:
			fmt.Fprint(w, `{"errors":[{"message":"repo metadata not found for given repo name"}],"data":null}`)
		}
	}))
	defer zot.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: zot.Certificate().Raw}))
	plain, plainCA, _ := fakeRegistry(t, true)
	m := &Module{}
	of := func(srv *httptest.Server, ca, user, pass string) *credential {
		c := &credential{ca: ca, password: pass}
		c.ID, c.Address, c.Username, c.Provider = "r1", strings.TrimPrefix(srv.URL, "https://"), user, "custom"
		return c
	}
	c := of(zot, ca, "wemanageit", "0123456789abcdef")
	got, err := m.readScans(t.Context(), c, "team/app")
	if err != nil || !got.Supported || len(got.Scans) != 3 {
		t.Fatal(got, err)
	}
	if s := got.Scans[0]; s.State != "waiting" || s.Severity != "unknown" || s.Pulled != nil {
		t.Fatalf("an image not scanned yet looks clean: %+v", s)
	}
	if s := got.Scans[1]; s.State != "scanned" || s.Severity != "none" || s.Pulled == nil {
		t.Fatalf("%+v", s)
	}
	if s := got.Scans[2]; s.Severity != "critical" || s.Critical != 1 || s.Total != 1 {
		t.Fatalf("%+v", s)
	}
	f, err := m.readFindings(t.Context(), c, "team/app", "tc")
	if err != nil || f.Total != 1 || f.Findings[0].ID != "CVE-2022-37434" || f.Findings[0].Packages[0].Fixed != "1.2.12-r2" || f.Findings[0].Packages[0].Path != "" || f.Findings[0].URL == "" {
		t.Fatal(f, err)
	}
	if _, err = m.readFindings(t.Context(), c, "team/nope", "x"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatal(err)
	}
	if got, err = m.readScans(t.Context(), of(plain, plainCA, "robot", "s3cret"), "team/app"); err != nil || got.Supported || got.Scans == nil {
		t.Fatal(got, err)
	}
}

// TestSaveAddon saves the Registry add-on's account once, follows its
// changes, leaves someone's own entry alone and forgets it when it goes.
func TestSaveAddon(t *testing.T) {
	m := testModule(t)
	ctx := t.Context()
	read := func() string {
		t.Helper()
		rows, err := m.DB.Query(ctx, `SELECT name || '|' || address || '|' || addon FROM registries ORDER BY name`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := []string{}
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	save := func(deployment, address, password string) {
		t.Helper()
		if err := m.SaveAddon(ctx, deployment, "wmi-registry", address, "wemanageit", password); err != nil {
			t.Fatal(err)
		}
	}
	save("d1", "r.example.com", "first")
	save("d1", "new.example.com", "second")
	if got := read(); got != "wmi-registry|new.example.com|d1" {
		t.Fatal(got)
	}
	c, err := m.credentialFor(ctx, orAny(""), "new.example.com")
	if err != nil || c.password != "second" {
		t.Fatal(c, err)
	}
	save("d2", "new.example.com", "other")
	if got := read(); got != "wmi-registry|new.example.com|d1" {
		t.Fatal("a second entry for one address: " + got)
	}
	m.RemoveAddon(ctx, "")
	m.RemoveAddon(ctx, "d1")
	if got := read(); got != "" {
		t.Fatal(got)
	}
}

// testModule is the module on a schema of its own.
func testModule(t *testing.T) *Module {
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
	schema := "registries_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		root.Close()
	})
	vault, _ := platform.NewVault(bytes.Repeat([]byte{4}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
