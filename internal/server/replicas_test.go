package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/replicas"
	"wemanageit/internal/platform"
)

// TestHighAvailability runs two Cores on one database, as WMI_HA=on does:
// one becomes active, the other is a standby that forwards requests to it,
// and the standby takes over once the active Core stops.
func TestHighAvailability(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "ha_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))

	type core struct {
		app  *App
		srv  *httptest.Server
		stop context.CancelFunc
		done chan struct{}
	}
	start := func() *core {
		db, err := platform.OpenDatabase(ctx, u.String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{HighAvailability: true})
		if err != nil {
			t.Fatal(err)
		}
		app.Jobs.PollInterval = 20 * time.Millisecond
		c := &core{app: app, srv: httptest.NewServer(app), done: make(chan struct{})}
		t.Cleanup(c.srv.Close)
		app.Replicas.URL = c.srv.URL
		run, stop := context.WithCancel(ctx)
		c.stop = stop
		t.Cleanup(stop)
		go app.Replicas.Run(run)
		go func() {
			defer close(c.done)
			platform.Lead(run, db, 100*time.Millisecond, app.Replicas.SetRole, func(ctx context.Context) {
				app.Replicas.Beat(ctx)
				if err := app.StartLeader(ctx); err != nil {
					t.Error(err)
				}
				jobsDone := make(chan struct{})
				go func() { defer close(jobsDone); _ = app.Jobs.Run(ctx) }()
				schedulesDone := make(chan struct{})
				go func() { defer close(schedulesDone); app.Schedules.Run(ctx) }()
				<-ctx.Done()
				<-jobsDone
				<-schedulesDone
				app.Fleets.Wait()
				app.Kubernetes.Wait()
			})
		}()
		return c
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 20 * time.Second}
	call := func(base, method, path string, body any, header http.Header) (int, []byte) {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req, _ := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-WMI-Request", "1")
		for k, v := range header {
			req.Header[k] = v
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out bytes.Buffer
		_, _ = out.ReadFrom(res.Body)
		return res.StatusCode, out.Bytes()
	}

	a := start()
	until("the first Core did not become active", func() bool { return a.app.Replicas.Role() == platform.RoleActive })
	b := start()
	until("the second Core did not register as a standby", func() bool { return b.app.Replicas.Role() == platform.RoleStandby })
	until("the standby did not find the active Core", func() bool { return b.app.Replicas.Active(ctx) == a.srv.URL })

	// The standby forwards: setting up and signing in through it reaches
	// the active Core, which answers the replicas list as itself.
	if code, body := call(b.srv.URL, "POST", "/api/auth/setup", map[string]string{"username": "ha-admin", "password": "ha-long-password", "setupToken": "setup"}, nil); code != 200 {
		t.Fatalf("setup through the standby %d %s", code, body)
	}
	var list struct {
		Replicas         []replicas.Replica
		Current          string
		HighAvailability bool
	}
	code, body := call(b.srv.URL, "GET", "/api/instance/replicas", nil, nil)
	if code != 200 || json.Unmarshal(body, &list) != nil {
		t.Fatalf("replicas %d %s", code, body)
	}
	if list.Current != a.app.Replicas.ID || !list.HighAvailability || len(list.Replicas) != 2 || list.Replicas[0].Role != "active" || list.Replicas[0].ID != a.app.Replicas.ID || list.Replicas[1].Role != "standby" {
		t.Fatalf("replicas %+v", list)
	}
	// The active Core records the client, not the standby, in the audit trail.
	var addr string
	if err = rootDB.QueryRow(ctx, `SELECT address FROM `+schema+`.audit WHERE action='auth.setup' ORDER BY id DESC LIMIT 1`).Scan(&addr); err != nil || addr != "127.0.0.1" {
		t.Fatalf("setup audited from %q (%v)", addr, err)
	}

	// The standby is ready to serve, but not the active Core.
	if code, body = call(b.srv.URL, "GET", "/readyz", nil, nil); code != 200 || !strings.Contains(string(body), `"standby"`) {
		t.Fatalf("standby readyz %d %s", code, body)
	}
	if code, body = call(b.srv.URL, "GET", "/readyz?active", nil, nil); code != 503 {
		t.Fatalf("standby readyz?active %d %s", code, body)
	}
	until("the active Core was not ready", func() bool { c, _ := call(a.srv.URL, "GET", "/readyz?active", nil, nil); return c == 200 })

	// A forwarded request needs the Cores' shared key.
	forged := http.Header{"X-Wmi-Replica": {"x " + time.Now().Format("20060102") + " 10.0.0.1:1 https bad"}}
	if code, body = call(a.srv.URL, "GET", "/api/instance/replicas", nil, forged); code != 403 {
		t.Fatalf("forged forward %d %s", code, body)
	}

	// A Core with another master key is refused.
	other, _ := platform.NewVault(bytes.Repeat([]byte{8}, 32))
	if _, err := replicas.New(ctx, a.app.Replicas.DB, other, true); err == nil || !strings.Contains(err.Error(), "master.key") {
		t.Fatalf("another master key: %v", err)
	}
	if _, err := replicas.New(ctx, a.app.Replicas.DB, other, false); err != nil {
		t.Fatalf("another master key without WMI_HA: %v", err)
	}

	// The active Core stops: the standby takes over.
	a.stop()
	<-a.done
	until("the standby did not take over", func() bool { return b.app.Replicas.Role() == platform.RoleActive })
	until("the new active Core was not ready", func() bool { c, _ := call(b.srv.URL, "GET", "/readyz?active", nil, nil); return c == 200 })
	if code, body = call(b.srv.URL, "GET", "/api/instance/replicas", nil, nil); code != 200 || json.Unmarshal(body, &list) != nil || list.Current != b.app.Replicas.ID {
		t.Fatalf("replicas after takeover %d %s", code, body)
	}
	for _, r := range list.Replicas {
		if r.ID == a.app.Replicas.ID {
			t.Fatalf("the stopped Core is still listed: %+v", list)
		}
	}
	// A Core that starts again at the stopped one's address replaces any
	// entry it left.
	if _, err = rootDB.Exec(ctx, `INSERT INTO `+schema+`.core_replicas VALUES('gone',$1,'active','dev',now()-interval '10 minutes',now()-interval '5 minutes')`, b.srv.URL); err != nil {
		t.Fatal(err)
	}
	until("the old entry at the same address stayed", func() bool {
		var n int
		_ = rootDB.QueryRow(ctx, `SELECT count(*) FROM `+schema+`.core_replicas WHERE id='gone'`).Scan(&n)
		return n == 0
	})
}
