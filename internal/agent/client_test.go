package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOutboundAgentEngineAndIdentityPersistence(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "agent_client_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	core, err := agents.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	core.Register(mux, mux)
	r := httptest.NewRequest("POST", "/api/agent-keys", strings.NewReader(`{"Name":"test","Days":1,"MaxUses":1,"AutoApprove":true}`))
	r = r.WithContext(platform.WithUser(ctx, platform.User{Username: "test", Role: "admin"}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	var key map[string]string
	json.Unmarshal(w.Body.Bytes(), &key)
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err = os.WriteFile(keyFile, []byte(key["key"]), 0600); err != nil {
		t.Fatal(err)
	}
	config := Config{Core: server.URL, Name: "linux-agent", KeyFile: keyFile, StateFile: filepath.Join(dir, "identity.json"), Socket: filepath.Join(dir, "docker.sock")}
	client, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	client.http = server.Client()
	client.http.Timeout = 30 * time.Second
	var uploaded []byte
	client.docker = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		body := `[{"Id":"remote-container"}]`
		if r.Method == "PUT" {
			uploaded, _ = io.ReadAll(r.Body)
			body = `{}`
		}
		if r.URL.Path == "/version" {
			body = `{"ApiVersion":"1.47"}`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	// Enroll once; Run uses the persisted identity without the onboarding key.
	if err = client.enroll(ctx); err != nil {
		t.Fatal(err)
	}
	// Move this test identity into the renewal window using the fixture CA,
	// then exercise the client's automatic key rotation and atomic persistence.
	var caEncoded, caSecret string
	if err = db.QueryRow(ctx, `SELECT certificate,secret FROM agent_ca`).Scan(&caEncoded, &caSecret); err != nil {
		t.Fatal(err)
	}
	caDER, _ := base64.StdEncoding.DecodeString(caEncoded)
	caCert, _ := x509.ParseCertificate(caDER)
	caPlain, _, err := vault.OpenFor("agents.ca", "agent_ca", caSecret)
	if err != nil {
		t.Fatal(err)
	}
	caKey, _ := base64.StdEncoding.DecodeString(caPlain)
	leafDER, _ := base64.StdEncoding.DecodeString(client.identity.Certificate)
	leaf, _ := x509.ParseCertificate(leafDER)
	leaf.NotAfter = time.Now().Add(5 * 24 * time.Hour)
	leafDER, err = x509.CreateCertificate(rand.Reader, leaf, caCert, leaf.PublicKey, ed25519.PrivateKey(caKey))
	if err != nil {
		t.Fatal(err)
	}
	client.identity.Certificate = base64.StdEncoding.EncodeToString(leafDER)
	oldKey := client.identity.PrivateKey
	if err = client.save(client.identity); err != nil {
		t.Fatal(err)
	}
	if err = client.renew(ctx); err != nil {
		t.Fatal(err)
	}
	if client.identity.PrivateKey == oldKey {
		t.Fatal("renewal reused the private key")
	}
	if err = os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(config)
	if err != nil || reloaded.identity.ID != client.identity.ID {
		t.Fatal("identity was not persisted", err)
	}
	hostRoot := t.TempDir()
	if err = os.WriteFile(filepath.Join(hostRoot, "hostname"), []byte("linux-agent\n"), 0644); err != nil {
		t.Fatal(err)
	}
	client.config.HostRoot = hostRoot
	procRoot := t.TempDir()
	for name, content := range map[string]string{"stat": "cpu  10 0 10 80 0 0 0 0\n", "meminfo": "MemTotal: 2048 kB\nMemAvailable: 1024 kB\n", "mounts": ""} {
		if err = os.MkdirAll(filepath.Join(procRoot, "proc"), 0755); err == nil {
			err = os.WriteFile(filepath.Join(procRoot, "proc", name), []byte(content), 0644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	client.procRoot = procRoot
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- client.Run(runCtx) }()
	// shutdown stops the agent and waits until Run returns, which is after
	// every task it started has finished.
	running := true
	shutdown := func() {
		if !running {
			return
		}
		running = false
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("agent did not shut down")
		}
	}
	defer shutdown()
	engine, err := containers.NewEngine(ctx, environments.Environment{Endpoint: "agent://" + client.identity.ID}, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	result, err := engine.Call(ctx, "GET", "/containers/json", nil)
	if err != nil || !bytes.Contains(result, []byte("remote-container")) {
		t.Fatalf("remote engine failed: %s %v", result, err)
	}
	var composeOutput bytes.Buffer
	err = core.ComposeV2(ctx, client.identity.ID, "validate", "app", "", []byte(`{"configuration":{"source":"host","hostFiles":["relative.yaml"]}}`), &composeOutput)
	if err == nil || !strings.Contains(err.Error(), "absolute Linux paths") {
		t.Fatalf("Compose v2 did not reach agent validation: %v", err)
	}
	// Bodies too large for a task, such as volume archives, travel as artifacts.
	archive := filepath.Join(t.TempDir(), "volume.tar")
	payload := bytes.Repeat([]byte("volume data "), 400000)
	if err = os.WriteFile(archive, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	upload, err := core.Upload(ctx, client.identity.ID, "PUT", "/v1.47/containers/abc/archive?path=%2Fdata", "application/x-tar", archive)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, upload.Body)
	upload.Body.Close()
	if upload.StatusCode != 200 || !bytes.Equal(uploaded, payload) {
		t.Fatalf("upload: %d, %d of %d bytes", upload.StatusCode, len(uploaded), len(payload))
	}
	hostCall := func(action, path string) (int, string) {
		t.Helper()
		res, err := core.Host(ctx, client.identity.ID, action, path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if status, body := hostCall("list", "/"); status != 200 || !strings.Contains(body, `"name":"hostname"`) {
		t.Fatalf("host listing failed: %d %s", status, body)
	}
	if status, body := hostCall("read", "/missing"); status != 404 {
		t.Fatalf("missing host file: %d %s", status, body)
	}
	statsResponse, err := core.Stats(ctx, client.identity.ID)
	if err != nil {
		t.Fatal(err)
	}
	statsBody, _ := io.ReadAll(statsResponse.Body)
	statsResponse.Body.Close()
	if statsResponse.StatusCode != 200 || !strings.Contains(string(statsBody), `"memoryTotal":2097152,"memoryUsed":1048576`) {
		t.Fatalf("stats over agent transport: %d %s", statsResponse.StatusCode, statsBody)
	}
	// Plugin relays are off until the agent opts in, then reach the
	// server's own services without following redirects.
	if _, err = core.Relay(ctx, client.identity.ID, "GET", "http://127.0.0.1:1/x", nil, nil); err == nil || !strings.Contains(err.Error(), "-plugin-relay") {
		t.Fatalf("relay without -plugin-relay: %v", err)
	}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		w.Write([]byte(`{"method":"` + r.Method + `","auth":"` + r.Header.Get("X-Api-Key") + `","body":"` + string(b) + `"}`))
	}))
	defer local.Close()
	client.config.PluginRelay = true
	relayed, err := core.Relay(ctx, client.identity.ID, "POST", local.URL+"/api", http.Header{"X-Api-Key": {"k1"}}, []byte("hi"))
	if err != nil {
		t.Fatal(err)
	}
	relayBody, _ := io.ReadAll(relayed.Body)
	relayed.Body.Close()
	if relayed.StatusCode != 201 || relayed.Header.Get("Content-Type") != "application/json" || string(relayBody) != `{"method":"POST","auth":"k1","body":"hi"}` {
		t.Fatalf("relay: %d %s", relayed.StatusCode, relayBody)
	}
	moved, err := core.Relay(ctx, client.identity.ID, "GET", local.URL+"/moved", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	moved.Body.Close()
	if moved.StatusCode != http.StatusFound {
		t.Fatalf("relays must not follow redirects: %d", moved.StatusCode)
	}
	if _, err = core.Relay(ctx, client.identity.ID, "GET", "file:///etc/passwd", nil, nil); err == nil {
		t.Fatal("relays must only make http and https requests")
	}
	// Every task above was signed, so the agent now requires signatures,
	// and remembers it across restarts.
	if client.identity.TaskKey != core.TaskKey() || !client.signedTasks {
		t.Fatalf("task key %q, signed tasks %v", client.identity.TaskKey, client.signedTasks)
	}
	// New sets what every request tells Core about the agent (its install,
	// restrictions and options) for the whole process, as an agent starts
	// once; the running agent may still be sending a task's result, so it
	// stops first.
	shutdown()
	if reloaded, err = New(config); err != nil || !reloaded.signedTasks || reloaded.identity.TaskKey != core.TaskKey() {
		t.Fatalf("signed-task state not persisted: %v", err)
	}
	config.Core = "https://different.example"
	if _, err = New(config); err == nil {
		t.Fatal("identity reused against another Core")
	}
}

func TestRejectInsecureCore(t *testing.T) {
	for _, origin := range []string{"http://example.com", "https://user:pass@example.com", "https://example.com/path", "https://example.com?token=x"} {
		if _, err := New(Config{Core: origin}); err == nil {
			t.Fatalf("accepted %s", origin)
		}
	}
}
