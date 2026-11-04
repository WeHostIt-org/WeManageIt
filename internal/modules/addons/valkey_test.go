package addons

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/templates"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/shared"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// valkeyFixture is an add-on module on a fresh schema with the deployment
// tables it reads, reduced to the columns it uses.
func valkeyFixture(t *testing.T) (*Module, *platform.Vault) {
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
	schema := "addons_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	t.Cleanup(func() { db.Close(); _, _ = root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); root.Close() })
	if _, err = db.Exec(ctx, `CREATE TABLE app_deployments(id uuid PRIMARY KEY,template_id text NOT NULL,environment_id uuid NOT NULL,state text NOT NULL,parameters text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS core_replicas(id text PRIMARY KEY,url text NOT NULL,role text NOT NULL);`); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m, err := New(ctx, db, &templates.Module{Vault: vault}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.CoreID = func() string { return "core-a" }
	return m, vault
}

func (m *Module) installValkey(t *testing.T, vault *platform.Vault, addr, password string) {
	t.Helper()
	host, port, _ := net.SplitHostPort(addr)
	// Stored the way templates.DeployAddon seals a deployment.
	params, _ := json.Marshal(map[string]any{"values": map[string]string{"BIND_ADDRESS": host, "PORT": port, "PASSWORD": password}, "rendered": ""})
	env := platform.ID()
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'docker-1','tcp://10.0.0.9:2376')`, env); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO app_deployments(id,template_id,environment_id,state,parameters) VALUES($1,'addon:valkey',$2,'active',$3)`, platform.ID(), env, vault.Seal(string(params))); err != nil {
		t.Fatal(err)
	}
}

func (m *Module) turnValkey(t *testing.T, on bool) {
	t.Helper()
	if _, err := m.DB.Exec(context.Background(), `INSERT INTO addon_valkey(id,enabled) VALUES(true,$1) ON CONFLICT(id) DO UPDATE SET enabled=$1`, on); err != nil {
		t.Fatal(err)
	}
	m.kickValkey()
}

func waitValkey(t *testing.T, m *Module, state string) ValkeyStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := m.ValkeyStatus(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if st.State == state {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("wanted %s, got %+v", state, st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Core uses Valkey only when it is installed and turned on, shows its
// memory and connected Cores, and falls back to in-process state as soon
// as it is unreachable.
func TestValkeyConnection(t *testing.T) {
	t.Cleanup(func() { shared.Set(nil) })
	old := valkeyCheck
	valkeyCheck = 50 * time.Millisecond
	t.Cleanup(func() { valkeyCheck = old })
	m, vault := valkeyFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.RunValkey(ctx)

	waitValkey(t, m, "off")
	m.turnValkey(t, true)
	waitValkey(t, m, "not-installed")
	if shared.Current() != nil {
		t.Fatal("a shared store without an installation")
	}

	srv := valkeytest.Start(t, "secret-0123456789abcdef")
	m.installValkey(t, vault, srv.Addr, srv.Password)
	st := waitValkey(t, m, "connected")
	if shared.Current() == nil {
		t.Fatal("connected without a shared store")
	}
	if st.Address != srv.Addr || st.MemoryUsed != 1048576 || st.MemoryLimit != 268435456 || !st.AppendOnly || st.Version != "9.1.3" {
		t.Fatalf("status %+v", st)
	}
	if len(st.Cores) != 1 || st.Cores[0].ID != "core-a" || st.Current != "core-a" {
		t.Fatalf("cores %+v", st.Cores)
	}
	if srv.Count("SUBSCRIBE") == 0 || srv.Count("AUTH") == 0 {
		t.Fatal("did not sign in and subscribe")
	}

	// Valkey goes away: Core stops using it at once.
	srv.Close()
	waitValkey(t, m, "unreachable")
	for deadline := time.Now().Add(10 * time.Second); shared.Current() != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still using an unreachable Valkey")
		}
	}
	if over, ok := shared.Limit("k", 1, time.Minute); over || ok {
		t.Fatal("an unreachable Valkey answered a limit")
	}

	// Turned off: no connection, and no shared store.
	m.turnValkey(t, false)
	waitValkey(t, m, "off")
	if shared.Current() != nil {
		t.Fatal("a shared store while turned off")
	}
}
