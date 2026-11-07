package flows

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/credentials"
)

func TestPostgresTriggerCheck(t *testing.T) {
	for params, want := range map[string]string{
		`{}`:                                   "name a channel",
		`{"channels":["ok_1","bad name"]}`:     `channel "bad name"`,
		`{"channels":"orders, {{ $vars.x }}"}`: "choose the database",
	} {
		if p := checkProblemsJSON(t, "trigger.postgres", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
	many := make([]any, pgMaxChannels+1)
	for i := range many {
		many[i] = "c" + strings.Repeat("x", i%5)
	}
	if p := checkProblems("trigger.postgres", map[string]any{"channels": many}); !strings.Contains(p, "at most") {
		t.Errorf("too many channels: %q", p)
	}
}

// TestPostgresTrigger listens on a real server: WMI_TEST_POSTGRES_DSN, or
// TEST_DATABASE_URL.
func TestPostgresTrigger(t *testing.T) {
	dsn := os.Getenv("WMI_TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = os.Getenv("TEST_DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("no PostgreSQL server: set WMI_TEST_POSTGRES_DSN or TEST_DATABASE_URL")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeResources{dsn: dsn, res: map[string]credentials.Resource{"res": {ID: "res", Name: "db", Type: "postgresql",
		Values: map[string]any{"host": cfg.Host, "password": "pg-secret-pw"}, AdminSaved: true}}}
	tl := startListener(t, f, "trigger.postgres", map[string]any{"channels": []any{"wmi_orders", "Mixed.Case"}})
	tl.ready()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SELECT pg_notify('wmi_orders', '{"id": 5}')`); err != nil {
		t.Fatal(err)
	}
	if it := tl.next(); it["channel"] != "wmi_orders" || it["payload"].(map[string]any)["id"] != 5.0 || it["pid"] == nil {
		t.Fatalf("a JSON notification: %v", it)
	}
	_, _ = conn.Exec(ctx, `NOTIFY "Mixed.Case", 'plain'`)
	if it := tl.next(); it["channel"] != "Mixed.Case" || it["payload"] != "plain" {
		t.Fatalf("a quoted channel: %v", it)
	}
	_, _ = conn.Exec(ctx, `NOTIFY other`)
	tl.none(200 * time.Millisecond)
	// While the Flow's slots are taken, notifications wait in order.
	tl.mu.Lock()
	tl.busy = 3
	tl.mu.Unlock()
	_, _ = conn.Exec(ctx, `NOTIFY wmi_orders, 'a'; NOTIFY wmi_orders, 'b'`)
	if a, b := tl.next(), tl.next(); a["payload"] != "a" || b["payload"] != "b" {
		t.Fatalf("waiting notifications: %v %v", a, b)
	}
	// The server ending the connection ends the listener with an error.
	_, _ = conn.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name='WeManageIt Flows'`)
	if err := tl.ended(); err == nil || strings.Contains(err.Error(), "pg-secret-pw") {
		t.Fatalf("a lost connection: %v", err)
	}
	if len(f.done) != 1 {
		t.Fatalf("%d audit entries for one connection", len(f.done))
	}
}
