package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/filechannel"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

type fileChannelFixture struct {
	t      *testing.T
	ctx    context.Context
	app    *App
	srv    *httptest.Server
	admin  *http.Client
	server string
	root   string
}

// newFileChannelFixture runs Core with a real agent whose host root is a
// temporary folder, with Host Management and Allow File Changes on.
func newFileChannelFixture(t *testing.T, options ...func(*agent.Config)) *fileChannelFixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	t.Cleanup(cancel)
	dir := t.TempDir()
	f := &fileChannelFixture{t: t, ctx: ctx, root: filepath.Join(dir, "host")}
	os.MkdirAll(filepath.Join(f.root, "srv"), 0o755)
	socket := filepath.Join(dir, "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	docker := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/version") {
			json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.45"})
			return
		}
		w.Write([]byte("[]"))
	})}
	go docker.Serve(listener)
	t.Cleanup(func() { docker.Close() })
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "filechannel_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{43}, 32))
	if f.app, err = New(db, vault, "setup", t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewTLSServer(f.app)
	jar, _ := cookiejar.New(nil)
	c := *f.srv.Client()
	c.Jar = jar
	f.admin = &c
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	t.Cleanup(func() {
		stopAgent()
		select {
		case <-agentDone:
		case <-time.After(15 * time.Second):
		}
		f.app.FileShare.Close()
		f.srv.Close()
		f.app.Close()
		db.Close()
		rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		rootDB.Close()
	})
	f.call("POST", "/api/auth/setup", map[string]string{"username": "files-admin", "password": "files-long-password", "setupToken": "setup"}, 200)
	var key struct{ Key string }
	json.Unmarshal(f.call("POST", "/api/agent-keys", map[string]any{"name": "files", "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{}}, 201), &key)
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0o600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw}), 0o600)
	config := agent.Config{Core: f.srv.URL, Name: "files-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "agent", "identity.json"),
		Socket: socket, CAFile: filepath.Join(dir, "ca.pem"), HostRoot: f.root}
	for _, o := range options {
		o(&config)
	}
	worker, err := agent.New(config)
	if err != nil {
		t.Fatal(err)
	}
	go func() { agentDone <- worker.Run(agentCtx) }()
	for deadline := time.Now().Add(20 * time.Second); f.server == "" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var servers []struct {
			ID     string
			Online bool
		}
		json.Unmarshal(f.call("GET", "/api/agents", nil, 200), &servers)
		if len(servers) == 1 && servers[0].Online {
			f.server = servers[0].ID
		}
	}
	if f.server == "" {
		t.Fatal("agent did not enroll")
	}
	f.call("PUT", "/api/environments/"+f.server+"/host/settings", map[string]any{"enabled": true}, 200)
	f.call("PUT", "/api/environments/"+f.server+"/host/files/settings", map[string]any{"allowChanges": true}, 200)
	return f
}

func (f *fileChannelFixture) call(method, path string, body any, want int) []byte {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	return f.raw(method, path, reader, "application/json", want)
}

func (f *fileChannelFixture) raw(method, path string, body io.Reader, contentType string, want int) []byte {
	f.t.Helper()
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, body)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", contentType)
	res, err := f.admin.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		if len(data) > 300 {
			data = data[:300]
		}
		f.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
	}
	return data
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// TestFileChannelLargeTransfers moves a file larger than the host task's
// 64 MiB write limit (and 8 MiB read limit) to and from a real agent
// through Core, in one piece and as a resumable upload.
func TestFileChannelLargeTransfers(t *testing.T) {
	f := newFileChannelFixture(t)
	base := "/api/environments/" + f.server + "/host/files"
	content := make([]byte, 70<<20+4321)
	rand.Read(content)

	started := time.Now()
	var out struct{ Entry *hostinfo.Entry }
	json.Unmarshal(f.raw("PUT", base+"/content?path=/srv/big.bin&create=1", bytes.NewReader(content), "application/octet-stream", 200), &out)
	if out.Entry == nil || out.Entry.Size != int64(len(content)) {
		t.Fatalf("upload entry %+v", out.Entry)
	}
	t.Logf("70 MiB upload in %v", time.Since(started))
	if got, err := os.ReadFile(filepath.Join(f.root, "srv", "big.bin")); err != nil || sha(got) != sha(content) {
		t.Fatalf("stored file differs: %v", err)
	}
	started = time.Now()
	got := f.raw("GET", base+"/download?path=/srv/big.bin", nil, "", 200)
	t.Logf("70 MiB download in %v", time.Since(started))
	if sha(got) != sha(content) {
		t.Fatalf("downloaded %d bytes, differing", len(got))
	}

	// Resumable, in 16 MiB pieces, with a piece sent again after a
	// pretended network drop (409 tells where to continue).
	start := map[string]any{"path": "/srv/resumed.bin", "size": len(content), "create": true}
	var up struct {
		ID       string
		Received int64
	}
	json.Unmarshal(f.call("POST", base+"/uploads", start, 200), &up)
	const piece = 16 << 20
	for at := 0; at < len(content); at += piece {
		end := min(at+piece, len(content))
		f.raw("PATCH", fmt.Sprintf("%s/uploads/%s?offset=%d", base, up.ID, at), bytes.NewReader(content[at:end]), "application/octet-stream", 200)
		if at == piece {
			f.raw("PATCH", fmt.Sprintf("%s/uploads/%s?offset=%d", base, up.ID, at), bytes.NewReader(content[at:end]), "application/octet-stream", 409)
			json.Unmarshal(f.call("POST", base+"/uploads", start, 200), &up)
			if up.Received != int64(end) {
				t.Fatalf("resumed at %d, want %d", up.Received, end)
			}
		}
	}
	f.call("POST", base+"/uploads/"+up.ID+"/commit", map[string]string{"sha256": sha(content)}, 200)
	if got, err := os.ReadFile(filepath.Join(f.root, "srv", "resumed.bin")); err != nil || sha(got) != sha(content) {
		t.Fatalf("resumed file differs: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(f.root, "srv"))
	for _, e := range entries {
		if hostinfo.IsPart(e.Name()) {
			t.Fatalf("part left: %s", e.Name())
		}
	}
	// Changes go through the channel with the host checks.
	f.call("POST", base+"/change", map[string]any{"action": "rename", "path": "/srv/resumed.bin", "target": "/srv/renamed.bin"}, 200)
	f.call("POST", base+"/change", map[string]any{"action": "mkdir", "path": "/proc/x"}, 400)
	var n int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('files.upload','host.download') AND outcome='success'`).Scan(&n)
	if n != 3 {
		t.Errorf("audit entries %d", n)
	}
}

// TestFileChannelFallback: an agent that does not know the file channel
// (it answers "Unknown terminal mode", as agents before it do) keeps the
// host task path and its limits.
func TestFileChannelFallback(t *testing.T) {
	f := newFileChannelFixture(t)
	f.app.FileShare.Open = func(ctx context.Context, agent string, readOnly bool) (*filechannel.Client, error) {
		_, err := f.app.Agents.Terminal(ctx, agent, terminal.Spec{Mode: "files-next", Files: &terminal.FilesSpec{Root: "/", ReadOnly: readOnly}})
		if err == nil || !strings.Contains(err.Error(), "Unknown terminal mode") {
			t.Errorf("an unknown mode: %v", err)
		}
		return nil, filechannel.ErrUnsupported
	}
	base := "/api/environments/" + f.server + "/host/files"
	small := []byte("small file\n")
	f.raw("PUT", base+"/content?path=/srv/small.txt&create=1", bytes.NewReader(small), "application/octet-stream", 200)
	if got := f.raw("GET", base+"/download?path=/srv/small.txt", nil, "", 200); !bytes.Equal(got, small) {
		t.Fatalf("download %q", got)
	}
	f.call("POST", base+"/uploads", map[string]any{"path": "/srv/x.bin", "size": 10}, 501)
	os.WriteFile(filepath.Join(f.root, "srv", "nine.bin"), make([]byte, 9<<20), 0o644)
	if b := f.raw("GET", base+"/download?path=/srv/nine.bin", nil, "", 400); !strings.Contains(string(b), "8 MiB") {
		t.Fatalf("large download by task: %s", b)
	}
	if b := f.raw("PUT", base+"/content?path=/srv/big.bin", bytes.NewReader(make([]byte, 64<<20+1)), "application/octet-stream", 413); !strings.Contains(string(b), "64 MiB") {
		t.Fatalf("large upload by task: %s", b)
	}
	f.call("POST", base+"/change", map[string]any{"action": "mkdir", "path": "/srv/dir"}, 200)
	if info, err := os.Stat(filepath.Join(f.root, "srv", "dir")); err != nil || !info.IsDir() {
		t.Fatal("mkdir by task")
	}
}
