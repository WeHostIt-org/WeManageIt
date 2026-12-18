package monitoring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

func reply(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestMonitoring(t *testing.T) { testMonitoring(t, false) }

// TestMonitoringWithValkey runs the same checks with the performance
// layer: samples wait in Valkey for a batched insert, the latest usage and
// the active alerts are served from Valkey, and a changed alert replaces
// the cached list at once.
func TestMonitoringWithValkey(t *testing.T) { testMonitoring(t, true) }

func testMonitoring(t *testing.T, withValkey bool) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "monitoring_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = agents.New(ctx, db, vault); err != nil {
		t.Fatal(err)
	}
	// The tenancy migration adds tenant_id in a whole Core.
	if _, err = db.Exec(ctx, `ALTER TABLE environments ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;ALTER TABLE agents ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1`); err != nil {
		t.Fatal(err)
	}
	alpha, beta, old, direct, edge := platform.ID(), platform.ID(), platform.ID(), platform.ID(), platform.ID()
	for id, name := range map[string]string{alpha: "alpha", beta: "beta", old: "old-agent", direct: "direct", edge: "edge"} {
		endpoint := "agent://" + id
		if id == direct {
			endpoint = "unix:///var/run/docker.sock"
		}
		if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, id, name, endpoint); err != nil {
			t.Fatal(err)
		}
	}
	// An asynchronous server reports at check-in; Collect must not poll it.
	if _, err = db.Exec(ctx, `INSERT INTO agents(id,mode,checkin_seconds) VALUES($1,'async',300)`, edge); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	samples := map[string]string{}
	calls := map[string]int{}
	env := &environments.Module{DB: db, Vault: vault, AgentStats: func(_ context.Context, id string) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		calls[id]++
		switch id {
		case old:
			return nil, errors.New("Unknown agent operation")
		case beta:
			if samples[beta] == "" {
				return nil, errors.New("Server is offline or revoked")
			}
		}
		return reply(samples[id]), nil
	}}
	m, err := New(ctx, db, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, env); err != nil {
		t.Fatal("migration must be repeatable", err)
	}
	if withValkey {
		m.Perf = perfLayer(t)
	}
	// flush writes the samples kept in Valkey, as the flush loop would.
	flush := func() {
		t.Helper()
		if m.Perf == nil {
			return
		}
		if _, err := m.Perf.FlushSamples(ctx, m.WriteSamples); err != nil {
			t.Fatal(err)
		}
	}
	collect := func() error { defer flush(); return m.Collect(ctx) }
	mux := http.NewServeMux()
	m.Register(mux)
	call := func(role, method, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r = r.WithContext(platform.WithUser(ctx, platform.User{Username: role + "-user", Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %s: %d %s", method, path, role, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	sample := func(cpu float64, memUsed, diskUsed int64) string {
		return fmt.Sprintf(`{"cpuPercent":%g,"memoryTotal":1000,"memoryUsed":%d,"diskTotal":1000,"diskUsed":%d,"disks":[{"mount":"/","device":"/dev/sda1","fsType":"ext4","total":1000,"used":%d}]}`, cpu, memUsed, diskUsed, diskUsed)
	}
	overview := func() map[string]Server {
		t.Helper()
		var servers []Server
		if err := json.Unmarshal(call("viewer", "GET", "/api/monitoring", "", 200), &servers); err != nil {
			t.Fatal(err)
		}
		out := map[string]Server{}
		for _, s := range servers {
			out[s.Name] = s
		}
		return out
	}
	active := func() map[string]string {
		t.Helper()
		rows, err := db.Query(ctx, `SELECT e.name||':'||a.resource, a.level FROM monitoring_alerts a JOIN environments e ON e.id=a.environment_id WHERE resolved_at IS NULL`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var k, v string
			if err = rows.Scan(&k, &v); err != nil {
				t.Fatal(err)
			}
			out[k] = v
		}
		return out
	}

	// First collection: alpha is healthy, beta offline, old agent needs an upgrade.
	samples[alpha] = sample(20, 500, 300)
	if err = collect(); err != nil {
		t.Fatal(err)
	}
	if calls[direct] != 0 || calls[edge] != 0 {
		t.Fatal("direct connections and asynchronous servers are not polled")
	}
	// Dated outside the history ranges checked below.
	m.Checkin(ctx, edge, time.Now().UTC().Add(-48*time.Hour), []byte(sample(55, 600, 100)))
	m.Checkin(ctx, edge, time.Now().UTC(), []byte(`{"cpuPercent":200}`)) // invalid samples are ignored
	flush()
	if e := overview()["edge"]; e.Latest == nil || e.Latest.CPU != 55 || e.LastError != "" {
		t.Fatalf("check-in sample: %+v", e)
	}
	servers := overview()
	if a := servers["alpha"]; !a.Supported || a.Latest == nil || a.Latest.CPU != 20 || a.Latest.MemoryUsed != 500 || len(a.Latest.Disks) != 1 || a.LastError != "" || a.Thresholds != DefaultThresholds {
		t.Fatalf("unexpected alpha: %+v", a)
	}
	if s := servers["beta"]; s.Latest != nil || s.LastError != "Server is offline or revoked" {
		t.Fatalf("unexpected beta: %+v", s)
	}
	if s := servers["old-agent"]; s.LastError != "Upgrade this server's agent to collect metrics" {
		t.Fatalf("unexpected old agent: %+v", s)
	}
	if s := servers["direct"]; s.Supported || s.LastAttempt != nil {
		t.Fatalf("unexpected direct: %+v", s)
	}
	if len(active()) != 0 {
		t.Fatal("healthy samples opened alerts")
	}
	if withValkey {
		if s := m.Perf.Stats(); s.LiveHits == 0 || s.SampleBuffered == 0 {
			t.Fatalf("Valkey was not used: %+v", s)
		}
		var kept int
		db.QueryRow(ctx, `SELECT count(*) FROM host_metrics WHERE environment_id=$1`, alpha).Scan(&kept)
		if kept != 1 {
			t.Fatalf("a batched sample was not written: %d", kept)
		}
	}

	// Thresholds: role, validation and persistence.
	thresholds := `{"cpuWarning":50,"cpuCritical":70,"memoryWarning":60,"memoryCritical":90,"diskWarning":40,"diskCritical":80}`
	call("operator", "PUT", "/api/monitoring/"+alpha+"/thresholds", thresholds, 403)
	call("admin", "PUT", "/api/monitoring/"+alpha+"/thresholds", `{"cpuWarning":80,"cpuCritical":70,"memoryWarning":60,"memoryCritical":90,"diskWarning":40,"diskCritical":80}`, 400)
	call("admin", "PUT", "/api/monitoring/"+alpha+"/thresholds", `{"cpuWarning":0,"cpuCritical":70,"memoryWarning":60,"memoryCritical":90,"diskWarning":40,"diskCritical":80}`, 400)
	call("admin", "PUT", "/api/monitoring/"+platform.ID()+"/thresholds", thresholds, 404)
	call("admin", "PUT", "/api/monitoring/"+alpha+"/thresholds", thresholds, 200)

	// Opening, escalating and resolving alerts.
	time.Sleep(10 * time.Millisecond)
	samples[alpha] = sample(55, 950, 500)
	samples[beta] = sample(99, 100, 100)
	if err = collect(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"alpha:cpu": "warning", "alpha:memory": "critical", "alpha:disk": "warning", "beta:cpu": "critical"}
	if got := active(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("alerts after spike: %v", got)
	}
	time.Sleep(10 * time.Millisecond)
	samples[alpha] = sample(75, 100, 500)
	if err = collect(); err != nil {
		t.Fatal(err)
	}
	want = map[string]string{"alpha:cpu": "critical", "alpha:disk": "warning", "beta:cpu": "critical"}
	if got := active(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("alerts after escalation: %v", got)
	}
	var alerts []Alert
	if err = json.Unmarshal(call("viewer", "GET", "/api/monitoring/alerts", "", 200), &alerts); err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 5 || alerts[0].ResolvedAt != nil || alerts[4].ResolvedAt == nil {
		t.Fatalf("active alerts must be listed first: %+v", alerts)
	}
	if a := overview()["alpha"]; len(a.Alerts) != 2 || a.Thresholds.CPUWarning != 50 {
		t.Fatalf("overview alerts/thresholds: %+v", a)
	}

	// History buckets every server's samples.
	var history History
	if err = json.Unmarshal(call("viewer", "GET", "/api/monitoring/history?range=1h", "", 200), &history); err != nil {
		t.Fatal(err)
	}
	if history.BucketSeconds != 60 || len(history.Series) != 2 {
		t.Fatalf("unexpected history: %+v", history)
	}
	for _, s := range history.Series {
		if len(s.Points) == 0 || s.Points[0].Disk == nil {
			t.Fatalf("empty series: %+v", s)
		}
	}
	call("viewer", "GET", "/api/monitoring/history?range=2y", "", 400)

	// Settings and pruning.
	call("viewer", "GET", "/api/monitoring/settings", "", 200)
	call("operator", "PUT", "/api/monitoring/settings", `{"intervalSeconds":30,"retentionDays":7}`, 403)
	call("admin", "PUT", "/api/monitoring/settings", `{"intervalSeconds":5,"retentionDays":7}`, 400)
	call("admin", "PUT", "/api/monitoring/settings", `{"intervalSeconds":30,"retentionDays":0}`, 400)
	call("admin", "PUT", "/api/monitoring/settings", `{"intervalSeconds":30,"retentionDays":1}`, 200)
	if _, err = db.Exec(ctx, `UPDATE host_metrics SET at=at-interval '2 days' WHERE environment_id=$1`, beta); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE monitoring_alerts SET resolved_at=now()-interval '2 days' WHERE resolved_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if err = m.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	var betaSamples, alphaSamples, resolved int
	db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE environment_id=$1), count(*) FILTER (WHERE environment_id=$2) FROM host_metrics`, beta, alpha).Scan(&betaSamples, &alphaSamples)
	db.QueryRow(ctx, `SELECT count(*) FROM monitoring_alerts WHERE resolved_at IS NOT NULL`).Scan(&resolved)
	if betaSamples != 0 || alphaSamples != 3 || resolved != 0 || len(active()) != 3 {
		t.Fatalf("prune: beta=%d alpha=%d resolved=%d", betaSamples, alphaSamples, resolved)
	}

	// Invalid agent data is reported, not stored.
	samples[alpha] = `{"cpuPercent":250,"memoryTotal":1000}`
	if err = collect(); err != nil {
		t.Fatal(err)
	}
	if a := overview()["alpha"]; a.LastError != "Invalid agent metrics" || a.Latest.CPU != 75 {
		t.Fatalf("invalid sample: %+v", a)
	}
	var audit int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('monitoring.settings','monitoring.thresholds')`).Scan(&audit)
	if audit != 2 {
		t.Fatalf("expected two audited changes, got %d", audit)
	}
	if _, err = db.Exec(ctx, `DELETE FROM environments WHERE id=$1`, alpha); err != nil {
		t.Fatal("monitoring data must not block forgetting an environment", err)
	}
}
