package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestTelemetry sends nothing until an administrator turns telemetry on,
// previews exactly what it sends, and sends only bucketed counts, the
// build and platform and features in use, never names, addresses or
// secrets; turning it off forgets the installation ID.
func TestTelemetry(t *testing.T) {
	f := newBackupFixture(t)
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "secret-repo-name", "kind": "local", "config": map[string]any{"path": filepath.Join(f.dir, "telemetry-repo")}, "password": "hunter2-password"}, 200))
	f.policy("payroll-database", []string{f.dir}, repo)
	var received [][]byte
	collector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received = append(received, b)
	}))
	defer collector.Close()
	f.app.Versions.Client = collector.Client()
	type settings struct {
		Enabled   bool
		Collector string
		Version   int
		SentAt    *string
		Error     string
	}
	var s settings
	json.Unmarshal(f.call("GET", "/api/telemetry", nil, 200), &s)
	if s.Enabled || s.Collector != "" {
		t.Fatalf("defaults %+v", s)
	}
	// Off: sending does nothing.
	f.call("POST", "/api/telemetry/send", nil, 200)
	if err := f.app.Versions.SendTelemetry(f.ctx, true); err != nil || len(received) != 0 {
		t.Fatalf("sent while off: %v %d", err, len(received))
	}
	var preview map[string]any
	json.Unmarshal(f.call("GET", "/api/telemetry/preview", nil, 200), &preview)
	if counts, _ := preview["counts"].(map[string]any); counts["backupPolicies"] != "1" || counts["repositories"] != "1" {
		t.Fatalf("preview %v", preview)
	}
	f.call("PUT", "/api/telemetry", map[string]any{"enabled": true, "collector": "http://collector.example.org", "version": s.Version}, 400)
	// There is no collector until one is entered, and never the makers'.
	f.call("PUT", "/api/telemetry", map[string]any{"enabled": true, "collector": "", "version": s.Version}, 400)
	json.Unmarshal(f.call("PUT", "/api/telemetry", map[string]any{"enabled": true, "collector": collector.URL + "/v1", "version": s.Version}, 200), &s)
	json.Unmarshal(f.call("POST", "/api/telemetry/send", nil, 200), &s)
	if len(received) != 1 || s.SentAt == nil || s.Error != "" {
		t.Fatalf("send %d %+v", len(received), s)
	}
	body := received[0]
	if len(body) > 4096 {
		t.Fatalf("report of %d bytes", len(body))
	}
	host, _ := os.Hostname()
	for _, private := range []string{"secret-repo-name", "hunter2", "payroll", "storage-01", f.server, repo, f.dir, "backup-admin", host} {
		if private != "" && strings.Contains(string(body), private) {
			t.Fatalf("the report contains %q: %s", private, body)
		}
	}
	var report map[string]any
	json.Unmarshal(body, &report)
	keys := []string{}
	for k := range report {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != "agentPlatforms,arch,counts,database,features,installation,os,schema,version" {
		t.Fatalf("report fields %v", keys)
	}
	if features, _ := report["features"].(map[string]any); features["backups"] != true {
		t.Fatalf("features %v", report["features"])
	}
	first := report["installation"].(string)
	// Off forgets the ID; on again makes a new one.
	json.Unmarshal(f.call("PUT", "/api/telemetry", map[string]any{"enabled": false, "collector": collector.URL + "/v1", "version": s.Version}, 200), &s)
	json.Unmarshal(f.call("PUT", "/api/telemetry", map[string]any{"enabled": true, "collector": collector.URL + "/v1", "version": s.Version}, 200), &s)
	f.call("POST", "/api/telemetry/send", nil, 200)
	json.Unmarshal(received[1], &report)
	if report["installation"] == first || len(first) != 36 {
		t.Fatalf("installation IDs %s then %v", first, report["installation"])
	}
}
