package server

import (
	"bytes"
	"context"
	"encoding/json"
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
	"wemanageit/internal/appbuild"

	"wemanageit/internal/cli"
	"wemanageit/internal/platform"
)

// TestAppsCLI scaffolds, pushes, deploys and pulls apps with wmi against
// the full server, and runs the dev server: the shell page, the built app,
// a backend run from the local file on Core, generated types, and a
// rebuild after an edit.
func TestAppsCLI(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "apps_cli_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{20}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	post := func(path string, body any, want int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("POST %s: %d %s", path, res.StatusCode, data)
		}
		var out map[string]any
		json.Unmarshal(data, &out)
		return out
	}
	post("/api/auth/setup", map[string]string{"username": "apps-cli", "password": "apps-cli-password", "setupToken": "setup"}, 200)
	key := post("/api/me/api-keys", map[string]any{"name": "cli", "role": "admin", "days": 1}, 201)["key"].(string)
	env := map[string]string{"WMI_CONFIG": filepath.Join(t.TempDir(), "cli.json"), "WMI_URL": srv.URL, "WMI_API_KEY": key}
	wmi := func(c context.Context, args ...string) (int, string) {
		t.Helper()
		var out bytes.Buffer
		cl := &cli.CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Getenv: func(k string) string { return env[k] }, PollInterval: 50 * time.Millisecond}
		code := cl.Run(c, args)
		return code, out.String()
	}
	work := t.TempDir()

	// A Svelte app: scaffolded locally, pushed and deployed (built on
	// Core with its npm packages), then pulled back.
	board := filepath.Join(work, "board")
	if code, out := wmi(ctx, "apps", "new", board, "--framework", "svelte", "--name", "Team Board"); code != 0 || !strings.Contains(out, "Created Team Board") {
		t.Fatalf("new: %d %s", code, out)
	}
	if code, _ := wmi(ctx, "apps", "new", board); code == 0 {
		t.Fatal("new refuses a directory with files")
	}
	if code, out := wmi(ctx, "apps", "push", board, "--deploy"); code != 0 || !strings.Contains(out, "Pushed Team Board version 1") || !strings.Contains(out, "Deployed.") {
		t.Fatalf("push: %d %s", code, out)
	}
	var m struct{ ID, Path string }
	b, _ := os.ReadFile(filepath.Join(board, "app.json"))
	json.Unmarshal(b, &m)
	if m.ID == "" || m.Path != "team-board" {
		t.Fatalf("app.json %s", b)
	}
	if code, out := wmi(ctx, "apps", "list"); code != 0 || !strings.Contains(out, "/apps/team-board") || !strings.Contains(out, "version 1") {
		t.Fatalf("list: %d %s", code, out)
	}
	copyDir := filepath.Join(work, "copy")
	if code, out := wmi(ctx, "apps", "pull", "Team Board", copyDir); code != 0 || !strings.Contains(out, "Pulled Team Board version 1") {
		t.Fatalf("pull: %d %s", code, out)
	}
	if b, err := os.ReadFile(filepath.Join(copyDir, "src", "App.svelte")); err != nil || !strings.Contains(string(b), "$state") {
		t.Fatalf("pulled App.svelte: %v", err)
	}

	// A drag-and-drop app keeps its page beside the record of which app it is.
	dragged, draggedCopy := filepath.Join(work, "dragged"), filepath.Join(work, "dragged-copy")
	if code, out := wmi(ctx, "apps", "new", dragged, "--framework", "visual", "--name", "Dragged"); code != 0 {
		t.Fatalf("new visual app: %s", out)
	}
	if code, out := wmi(ctx, "apps", "push", dragged, "--deploy"); code != 0 || !strings.Contains(out, "Deployed.") {
		t.Fatalf("push visual app: %s", out)
	}
	if code, out := wmi(ctx, "apps", "pull", "Dragged", draggedCopy); code != 0 {
		t.Fatalf("pull visual app: %s", out)
	}
	local, _ := os.ReadFile(filepath.Join(dragged, appbuild.VisualFile))
	pulled, err := os.ReadFile(filepath.Join(draggedCopy, appbuild.VisualFile))
	if err != nil || len(local) == 0 || string(local) != string(pulled) {
		t.Fatalf("pulled page: %v %.80q", err, pulled)
	}
	if b, _ := os.ReadFile(filepath.Join(draggedCopy, "app.json")); !strings.Contains(string(b), `"visual"`) {
		t.Fatalf("pulled app.json %s", b)
	}

	// The dev server, for a plain app pushed without deploying.
	plain := filepath.Join(work, "plain")
	wmi(ctx, "apps", "new", plain, "--framework", "vanilla", "--name", "Plain")
	if code, out := wmi(ctx, "apps", "push", plain); code != 0 {
		t.Fatalf("push plain: %s", out)
	}
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	devCtx, stopDev := context.WithCancel(ctx)
	devDone := make(chan string, 1)
	go func() {
		_, out := wmi(devCtx, "apps", "dev", plain, "--port", itoa(port))
		devDone <- out
	}()
	base := "http://127.0.0.1:" + itoa(port)
	get := func(p string) (int, string) {
		res, err := http.Get(base + p)
		if err != nil {
			return 0, err.Error()
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(data)
	}
	var page string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if code, body := get("/"); code == 200 {
			page = body
			break
		}
	}
	if !strings.Contains(page, `<iframe id="app" src="/app/" sandbox=`) {
		t.Fatalf("dev shell %q", page)
	}
	code, index := get("/app/")
	if code != 200 || !strings.Contains(index, `<script type="module" src="./assets/main-`) {
		t.Fatalf("dev index %d %s", code, index)
	}
	res, err := http.Post(base+"/__wmi/backend/hello", "application/json", strings.NewReader(`{"args":{"name":"dev"}}`))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(data), "Hello, dev!") {
		t.Fatalf("dev backend %d %s", res.StatusCode, data)
	}
	if types, err := os.ReadFile(filepath.Join(plain, "wmi.d.ts")); err != nil || !strings.Contains(string(types), "hello<T = unknown>(args?: {name?: string})") {
		t.Fatalf("wmi.d.ts %s %v", types, err)
	}
	// An edit rebuilds: the new script carries the change.
	main := filepath.Join(plain, "src", "main.ts")
	src, _ := os.ReadFile(main)
	os.WriteFile(main, append(src, []byte("\nconsole.log(\"edited-marker\");\n")...), 0o644)
	rebuilt := false
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && !rebuilt; time.Sleep(200 * time.Millisecond) {
		_, index = get("/app/")
		script := strings.Split(strings.Split(index, `src="./`)[1], `"`)[0]
		_, js := get("/app/" + script)
		rebuilt = strings.Contains(js, "edited-marker")
	}
	stopDev()
	out := <-devDone
	if !rebuilt {
		t.Fatalf("no rebuild after an edit:\n%s", out)
	}
	if !strings.Contains(out, "Serving Plain at") {
		t.Fatalf("dev output %s", out)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
