package appcatalog

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"wemanageit/internal/appmanifest"
)

func TestDatabaseName(t *testing.T) {
	long := strings.Repeat("a-long-name-", 5)
	for in, want := range map[string]string{"notes": "app_notes", "my-notes_2": "app_my_notes_2"} {
		if got := databaseName(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	if a, b := databaseName(long), databaseName(long+"b"); len(a) != 32 || a == b {
		t.Errorf("long names: %s, %s", a, b)
	}
	if v, _ := literal("mariadb", `a'b\c`); v != `a''b\\c` {
		t.Errorf("a quoted password: %s", v)
	}
	if v, err := literal("postgres", "secret-word"); err != nil || strings.Contains(v, "secret") {
		t.Errorf("PostgreSQL is sent the password: %s %v", v, err)
	}
}

// TestSharedServerLive runs the statements as they run in a container, with
// the engine's own client, against a server of the environment:
// WMI_TEST_SHARED=mariadb with MARIADB_ROOT_PASSWORD and the client's own
// settings, or postgres with POSTGRES_USER and PGHOST and PGPASSWORD.
func TestSharedServerLive(t *testing.T) {
	engine := os.Getenv("WMI_TEST_SHARED")
	if engine == "" {
		t.Skip("WMI_TEST_SHARED not set")
	}
	m := &Module{RunIn: func(ctx context.Context, _, _, _ string, command, env []string, out io.Writer) error {
		c := exec.CommandContext(ctx, command[0], command[1:]...)
		c.Env, c.Stdout, c.Stderr = append(os.Environ(), env...), out, out
		return c.Run()
	}}
	s := &install{name: "server", manifest: &appmanifest.Manifest{Serves: &appmanifest.Serves{Engine: engine, Service: "db"}}}
	i := &install{id: "00000000-0000-4000-8000-000000000001", options: Options{Database: DatabaseOption{Name: "app_live_test"}}}
	e, ctx := sqlEngines[engine], context.Background()
	there := func(want bool) {
		t.Helper()
		if got, err := m.ours(ctx, s, i); err != nil || got != want {
			t.Fatalf("there: %v %v", got, err)
		}
	}
	do := func(text, password string) {
		t.Helper()
		if _, err := m.sql(ctx, s, i, text, password); err != nil {
			t.Fatal(err)
		}
	}
	there(false)
	defer m.sql(ctx, s, i, e.drop, "")
	do(e.create+"\n"+e.password, `first' or \ "one`)
	there(true)
	do(e.lock, "")
	do(e.password, `second' or \ "one`)
	for password, want := range map[string]bool{`first' or \ "one`: false, `second' or \ "one`: true} {
		c := exec.Command("mariadb", "-uapp_live_test", "-N", "-e", "CREATE TABLE IF NOT EXISTS app_live_test.x(n int); SELECT count(*) FROM app_live_test.x")
		if engine == "postgres" {
			c = exec.Command("psql", "-U", "app_live_test", "-d", "app_live_test", "-c", "CREATE TABLE IF NOT EXISTS x(n int)")
		}
		c.Env = append(os.Environ(), "MYSQL_PWD="+password, "PGPASSWORD="+password)
		if out, err := c.CombinedOutput(); (err == nil) != want {
			t.Fatalf("signing in: %v %s", err, out)
		}
	}
	if _, err := m.sql(ctx, s, i, "NOT SQL '{password}';", "a-secret-password"); err == nil || strings.Contains(err.Error(), "a-secret-password") {
		t.Fatalf("a refused statement: %v", err)
	}
	do(e.drop, "")
	there(false)
}
