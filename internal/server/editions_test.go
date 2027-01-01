package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
)

// fullLeaderLoops is cmd/server's active-Core work in the full edition, in
// the order it always started it (before editions existed), with TLS on and
// the bundled runner configured.
var fullLeaderLoops = []string{
	"workers", "health", "worker-samples", "job-retention", "bundled-runner", "triggers", "delivery", "certificates",
	"directory-sync", "schedules", "workflows", "flow-resumes", "flow-polls", "flow-listeners", "flow-listeners",
	"flow-insights", "monitoring", "uptime", "automation", "terminals", "remote-recordings", "alerts", "incidents", "backups",
	"backup-policies", "image-updates", "update-proposals", "supply-chain", "network-inventory", "devices", "versions", "upgrades", "host-updates", "vulnerabilities", "software", "swarm",
	"plugins", "plugin-catalogs", "builders", "workspace-trash", "workspace-error-handlers", "audit", "tenant-usage", "dispatcher",
}

// fullLeaderModules is StartLeader's work in the full edition, in the order
// NewWithOptions always added it.
var fullLeaderModules = []string{
	"fleets", "kubernetes", "addons", "proxmox", "websites", "search", "fileshare", "iac", "flows", "dbt", "pipelines", "ai", "push", "fail2ban",
	"firewall", "runbooks", "docs", "work", "notify", "chatops", "appcatalog", "compliance", "inventory", "changes", "crowdsec", "cloud", "live", "secanalytics", "connresources", "secrets", "settings", "costs", "rightsizing", "app-reports", "observability", "stepca", "databases", "netquality", "deliverymetrics", "webanalytics", "advertising", "business", "errortracking", "readiness", "recovery", "teleport",
	"sampledata",
}

func loopNames(loops []Loop) []string {
	out := []string{}
	for _, l := range loops {
		out = append(out, l.Name)
	}
	return out
}

// TestLeaderLoopsByEdition needs no database: the loop list is built
// without running anything. The full edition's is exactly the list
// cmd/server ran before editions; other editions run only their modules'.
func TestLeaderLoopsByEdition(t *testing.T) {
	t.Setenv("RUNNER_TOKEN_FILE", "/run/secrets/runner")
	full := (&App{}).LeaderLoops(true, func() {})
	if got := loopNames(full); !reflect.DeepEqual(got, fullLeaderLoops) {
		t.Fatalf("full edition loops changed:\n got %v\nwant %v", got, fullLeaderLoops)
	}
	modes := map[string]LoopMode{}
	for _, l := range full {
		modes[l.Name] = l.Mode
	}
	if modes["upgrades"] != Detached || modes["workspace-trash"] != Inline || modes["dispatcher"] != Waited {
		t.Fatalf("loop modes %v", modes)
	}
	if got := loopNames((&App{edition: edition.MustGet(edition.Full)}).LeaderLoops(true, nil)); !reflect.DeepEqual(got, fullLeaderLoops) {
		t.Fatalf("explicit full edition loops %v", got)
	}
	t.Setenv("RUNNER_TOKEN_FILE", "")
	if got := loopNames((&App{}).LeaderLoops(false, nil)); len(got) != len(fullLeaderLoops)-2 {
		t.Fatalf("without TLS or runner %v", got)
	}
	for _, id := range edition.IDs()[1:] {
		e := edition.MustGet(id)
		loops := (&App{edition: e}).LeaderLoops(true, nil)
		names := map[string]bool{}
		for _, l := range loops {
			if !e.Has(l.Module) {
				t.Errorf("%s runs %s of %s", id, l.Name, l.Module)
			}
			names[l.Name] = true
		}
		// Remote Access (recording retention) is the full edition's only.
		if names["remote-recordings"] {
			t.Errorf("%s runs remote-recordings", id)
		}
		for _, platformLoop := range []string{"health", "job-retention", "schedules", "alerts", "backups", "versions", "audit", "dispatcher"} {
			if !names[platformLoop] {
				t.Errorf("%s lacks %s", id, platformLoop)
			}
		}
		if names["flow-polls"] || names["swarm"] || names["workers"] {
			t.Errorf("%s runs loops of absent modules: %v", id, loopNames(loops))
		}
	}
	if !(&App{edition: edition.MustGet(edition.Status)}).Has("uptime") {
		t.Fatal("status edition lacks uptime")
	}
}

// TestEditions builds Core in each edition on one database: the edition's
// modules answer their routes and absent modules' routes are not found,
// /api/auth/status names the edition before sign-in, and the active-Core
// work is the edition's.
func TestEditions(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	// Each edition names its product in messages; later tests expect the
	// full edition's.
	defer edition.SetRunning(edition.Edition{})
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "editions_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))

	// A sample of each module's catalog routes (GET, no parameters).
	sample := map[string]string{
		"/api/users": "auth", "/api/audit": "audit", "/api/alerters": "alerts", "/api/jobs": "jobs",
		"/api/schedules": "schedules", "/api/procedures": "procedures", "/api/environments": "environments",
		"/api/agents": "agents", "/api/uptime/monitors": "uptime", "/api/dashboards": "dashboards",
		"/api/observe/settings": "observability", "/api/vulnerabilities": "vulnerabilities",
		"/api/vulnerabilities/software": "software", "/api/registries": "registries", "/api/approvals": "approvals",
		"/api/backup-policies": "backuppolicies", "/api/flows": "flows", "/api/search": "search",
		"/api/firewall": "firewall", "/api/detections/rules": "secanalytics", "/api/assessments": "secanalytics",
		"/api/hunt/queries": "secanalytics", "/api/secret-scanning": "secanalytics", "/api/security-reports/digest": "secanalytics",
		"/api/detections/retention": "secanalytics", "/api/secrets": "secrets",
	}
	for i, id := range edition.IDs() {
		e := edition.MustGet(id)
		// HighAvailability leaves the active-Core work unstarted, so the
		// editions sharing this database do not run it side by side.
		app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{HighAvailability: true, Edition: e})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		srv := httptest.NewServer(app)
		jar, _ := cookiejar.New(nil)
		client := &http.Client{Jar: jar}
		call := func(method, path string, body any) (int, []byte) {
			t.Helper()
			var reader io.Reader
			if body != nil {
				b, _ := json.Marshal(body)
				reader = bytes.NewReader(b)
			}
			req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
			req.Header.Set("X-WMI-Request", "1")
			req.Header.Set("Content-Type", "application/json")
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			data, _ := io.ReadAll(res.Body)
			return res.StatusCode, data
		}

		// The manifest, before sign-in.
		status, body := call("GET", "/api/auth/status", nil)
		var manifest struct {
			Edition, Product, Family string
			Modules                  []string
		}
		if status != 200 || json.Unmarshal(body, &manifest) != nil {
			t.Fatalf("%s: auth status %d %s", id, status, body)
		}
		want := e.Manifest()
		if manifest.Edition != want.Edition || manifest.Product != want.Product || manifest.Family != "WeManageIt" || !reflect.DeepEqual(manifest.Modules, want.Modules) {
			t.Fatalf("%s: manifest %+v, want %+v", id, manifest, want)
		}

		if i == 0 {
			if status, body = call("POST", "/api/auth/setup", map[string]string{"username": "edition-admin", "password": "edition-long-password", "setupToken": "setup"}); status != 200 {
				t.Fatalf("setup %d %s", status, body)
			}
		} else if status, body = call("POST", "/api/auth/login", map[string]string{"username": "edition-admin", "password": "edition-long-password"}); status != 200 {
			t.Fatalf("%s: sign-in %d %s", id, status, body)
		}

		for path, module := range sample {
			status, body := call("GET", path, nil)
			if e.Has(module) && status == 404 {
				t.Errorf("%s: %s (%s) not found: %s", id, path, module, body)
			}
			if !e.Has(module) && status != 404 {
				t.Errorf("%s: %s (%s, absent) answered %d", id, path, module, status)
			}
		}
		// The edition's contract lists only what it serves.
		if status, body = call("GET", "/api/openapi.json", nil); status != 200 {
			t.Fatalf("%s: openapi %d", id, status)
		}
		var doc struct{ Paths map[string]any }
		_ = json.Unmarshal(body, &doc)
		if _, ok := doc.Paths["/api/flows"]; ok != e.Has("flows") {
			t.Errorf("%s: contract lists flows: %v", id, ok)
		}
		// Cutover and maintenance steps need plugins (docs/RECOVERY.md#cutover).
		if e.Has("recovery") {
			status, body = call("GET", "/api/recovery/catalog", nil)
			var cat struct{ StepTypes []string }
			_ = json.Unmarshal(body, &cat)
			if status != 200 || slices.Contains(cat.StepTypes, "cutover") != e.Has("plugins") || slices.Contains(cat.StepTypes, "maintenance") != e.Has("plugins") {
				t.Errorf("%s: recovery step types %d %v", id, status, cat.StepTypes)
			}
		}

		// Active-Core work: only the edition's modules, and in the full
		// edition exactly what it always was.
		for _, m := range app.LeaderModules() {
			if !e.Has(m) {
				t.Errorf("%s: StartLeader runs %s", id, m)
			}
		}
		if id == edition.Full && !reflect.DeepEqual(app.LeaderModules(), fullLeaderModules) {
			t.Errorf("full edition StartLeader work %v, want %v", app.LeaderModules(), fullLeaderModules)
		}
		for _, l := range app.LeaderLoops(true, nil) {
			if !e.Has(l.Module) {
				t.Errorf("%s: leader loop %s of %s", id, l.Name, l.Module)
			}
		}
		if app.Edition().ID != id {
			t.Errorf("app edition %q, want %q", app.Edition().ID, id)
		}
		srv.Close()
		app.Close()
	}
}
