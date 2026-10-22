package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
	"wemanageit/internal/terminal/dockertest"
)

func readTerminal(t *testing.T, s io.Reader, want string) string {
	t.Helper()
	var got bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for !strings.Contains(got.String(), want) {
			n, err := s.Read(buf)
			got.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for %q; got %q", want, got.String())
	}
	if !strings.Contains(got.String(), want) {
		t.Fatalf("output %q lacks %q", got.String(), want)
	}
	return got.String()
}

// startAgent enrols a real agent with Core over TLS, with a fake engine behind
// its Docker socket. Cleanup stops the agent and checks that it shuts down.
func startAgent(t *testing.T, configure ...func(*Client, *agents.Module)) (context.Context, *agents.Module, *Client, *dockertest.Engine) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	engine := dockertest.New(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "agent_terminal_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{8}, 32))
	core, err := agents.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	core.Register(mux, mux)
	r := httptest.NewRequest("POST", "/api/agent-keys", strings.NewReader(`{"Name":"terminal","Days":1,"MaxUses":1,"AutoApprove":true}`))
	r = r.WithContext(platform.WithUser(ctx, platform.User{Username: "test", Role: "admin"}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var key map[string]string
	json.Unmarshal(w.Body.Bytes(), &key)
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	os.WriteFile(keyFile, []byte(key["key"]), 0600)
	client, err := New(Config{Core: server.URL, Name: "terminal-agent", KeyFile: keyFile, StateFile: filepath.Join(dir, "identity.json"), Socket: filepath.Join(dir, "docker.sock")})
	if err != nil {
		t.Fatal(err)
	}
	client.http = server.Client()
	client.http.Timeout = 30 * time.Second
	address := strings.TrimPrefix(engine.URL, "http://")
	client.docker = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}}}
	for _, f := range configure {
		f(client, core)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- client.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("agent did not shut down")
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	// Enrollment saves the identity on the agent goroutine, under client.mu.
	enrolled := func() bool {
		client.mu.RLock()
		defer client.mu.RUnlock()
		return client.identity.ID != ""
	}
	for !enrolled() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	return ctx, core, client, engine
}

// TestTerminalsThroughAgent opens container and host terminals through a real
// enrolled agent: the task arrives by poll and the agent dials back over a
// signed WebSocket.
func TestTerminalsThroughAgent(t *testing.T) {
	ctx, core, client, engine := startAgent(t)
	id := client.identity.ID

	// Container exec through the agent's Docker socket.
	s, err := core.Terminal(ctx, id, terminal.Spec{Mode: "exec", Container: "web", Command: []string{"sh"}, Cols: 90, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("echo via-$((1+1))-agent\n"))
	readTerminal(t, s, "via-2-agent")
	if err = s.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("exit 6\n"))
	io.Copy(io.Discard, s)
	if code := s.ExitCode(); code != 6 {
		t.Fatalf("exit code %d", code)
	}
	s.Close()
	if x := engine.Last(); x.Container != "web" {
		t.Fatalf("exec %+v", x)
	}
	if _, err = core.Terminal(ctx, id, terminal.Spec{Mode: "exec", Container: "missing", Command: []string{"sh"}}); err == nil || !strings.Contains(err.Error(), "No such container") {
		t.Fatalf("missing container: %v", err)
	}

	// Long-lived terminals must not occupy the agent's four operation slots.
	var open []terminal.Session
	for i := 0; i < 5; i++ {
		s, err := core.Terminal(ctx, id, terminal.Spec{Mode: "exec", Container: "web", Command: []string{"sh"}})
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, s)
	}
	remote, err := containers.NewEngine(ctx, environments.Environment{Endpoint: "agent://" + id}, nil, core)
	if err != nil {
		t.Fatalf("engine call with five open terminals: %v", err)
	}
	remote.Close()
	for _, s := range open {
		s.Close()
	}

	// Host shells need the agent's -terminal switch.
	if _, err = core.Terminal(ctx, id, terminal.Spec{Mode: "shell", Command: []string{"sh"}}); err == nil || !strings.Contains(err.Error(), "-terminal") {
		t.Fatalf("host shell without -terminal: %v", err)
	}
	client.config.Terminal = true
	s, err = core.Terminal(ctx, id, terminal.Spec{Mode: "shell", Command: []string{"sh"}})
	if runtime.GOOS == "windows" {
		if err == nil || !strings.Contains(err.Error(), "Linux agent") {
			t.Fatalf("host shell on Windows: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("test -t 0 && echo host-tty\n"))
	readTerminal(t, s, "host-tty")
	s.Close()
}
