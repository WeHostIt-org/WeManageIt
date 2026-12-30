package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/appbuild"
)

// Full-code apps: scaffold one, develop it locally with hot reload against
// Core's backends and tables, and push, deploy and pull it.
//
//	wmi apps new dashboard --framework react
//	wmi apps dev dashboard
//	wmi apps push dashboard --deploy

// manifest is app.json: which app a directory is.
type manifest struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Framework string `json:"framework"`
	Workspace string `json:"workspace,omitempty"`
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	raw, err := os.ReadFile(filepath.Join(dir, "app.json"))
	if err != nil {
		return m, fmt.Errorf("%s has no app.json; create one with wmi apps new or wmi apps pull", dir)
	}
	if err = json.Unmarshal(raw, &m); err != nil {
		return m, errors.New("app.json is not valid JSON")
	}
	return m, nil
}

func writeManifest(dir string, m manifest) error {
	raw, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(filepath.Join(dir, "app.json"), append(raw, '\n'), 0o644)
}

type remoteApp struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId"`
	Name        string            `json:"name"`
	Path        string            `json:"path"`
	Framework   string            `json:"framework"`
	Version     int               `json:"version"`
	Access      string            `json:"access"`
	RunAs       string            `json:"runAs"`
	Settings    json.RawMessage   `json:"settings"`
	Tables      []json.RawMessage `json:"tables"`
	Files       map[string]string `json:"files"`
	Deployed    *struct {
		Version int `json:"version"`
	} `json:"deployed"`
}

func (c *CLI) apps(ctx context.Context, args []string) error {
	var framework, name, appPath, workspace string
	var deploy, asJSON bool
	port := 5173
	set := flag.NewFlagSet("apps", flag.ContinueOnError)
	set.StringVar(&framework, "framework", "react", "react, svelte, vanilla or visual (drag and drop)")
	set.StringVar(&name, "name", "", "app name (default: the directory name)")
	set.StringVar(&appPath, "path", "", "where the app is served, /apps/<path> (default from the name)")
	set.StringVar(&workspace, "workspace", "", "workspace name or ID")
	set.BoolVar(&deploy, "deploy", false, "deploy after pushing")
	set.IntVar(&port, "port", 5173, "dev server port")
	set.BoolVar(&asJSON, "json", false, "print JSON")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	const usage = "usage: wmi apps list | new <dir> [--framework react|svelte|vanilla] [--name N] [--path P] [--workspace W]\n" +
		"       wmi apps dev <dir> [--port 5173] | push <dir> [--deploy] | pull <app> <dir>"
	if len(rest) == 0 {
		return usageError(usage)
	}
	switch rest[0] {
	case "list", "ls":
		var list []remoteApp
		if err := c.api(ctx, "GET", "/api/apps", nil, &list); err != nil {
			return err
		}
		if asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, a := range list {
			deployed := "not deployed"
			if a.Deployed != nil {
				deployed = fmt.Sprintf("version %d", a.Deployed.Version)
			}
			rows = append(rows, []string{a.Name, a.Framework, "/apps/" + a.Path, deployed})
		}
		c.table("NAME\tFRAMEWORK\tPATH\tDEPLOYED", rows)
		return nil
	case "new":
		if len(rest) != 2 {
			return usageError(usage)
		}
		dir := rest[1]
		if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
			return fmt.Errorf("%s is not empty", dir)
		}
		if name == "" {
			name = filepath.Base(filepath.Clean(dir))
		}
		files, err := appbuild.Template(framework, name)
		if err != nil {
			return usageError(err.Error())
		}
		if appPath == "" {
			appPath = slug(name)
		}
		if err = appbuild.Write(dir, files); err != nil {
			return err
		}
		if err = writeManifest(dir, manifest{Name: name, Path: appPath, Framework: framework, Workspace: workspace}); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Created %s in %s. Next: npm install (or deno install), then wmi apps push %s and wmi apps dev %s.\n", name, dir, dir, dir)
		return nil
	case "push":
		if len(rest) != 2 {
			return usageError(usage)
		}
		return c.pushApp(ctx, rest[1], deploy)
	case "pull":
		if len(rest) != 3 {
			return usageError(usage)
		}
		a, err := c.findApp(ctx, rest[1])
		if err != nil {
			return err
		}
		if err = appbuild.Write(rest[2], a.Files); err != nil {
			return err
		}
		if err = writeManifest(rest[2], manifest{ID: a.ID, Name: a.Name, Path: a.Path, Framework: a.Framework, Workspace: a.WorkspaceID}); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Pulled %s version %d into %s.\n", a.Name, a.Version, rest[2])
		return nil
	case "dev":
		if len(rest) != 2 {
			return usageError(usage)
		}
		return c.devApp(ctx, rest[1], port)
	}
	return usageError(usage)
}

func slug(s string) string {
	out := strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return '-'
	}, s), "-")
	if out == "" {
		return "app"
	}
	return out
}

// findApp finds an app by ID or name, with its files.
func (c *CLI) findApp(ctx context.Context, ref string) (remoteApp, error) {
	var a remoteApp
	if err := c.api(ctx, "GET", "/api/apps/"+ref, nil, &a); err == nil {
		return a, nil
	}
	var list []remoteApp
	if err := c.api(ctx, "GET", "/api/apps", nil, &list); err != nil {
		return a, err
	}
	for _, x := range list {
		if x.Name == ref || x.Path == ref {
			return a, c.api(ctx, "GET", "/api/apps/"+x.ID, nil, &a)
		}
	}
	return a, fmt.Errorf("no app named %s", ref)
}

// pushApp creates or updates the app a directory holds, and deploys it.
func (c *CLI) pushApp(ctx context.Context, dir string, deploy bool) error {
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	files, err := appbuild.Read(dir)
	if err != nil {
		return err
	}
	if err = appbuild.Validate(files); err != nil {
		return err
	}
	workspace := ""
	if m.Workspace != "" {
		workspace = m.Workspace
		for id, n := range c.workspaceNames(ctx) {
			if n == m.Workspace {
				workspace = id
			}
		}
	}
	var a remoteApp
	if m.ID != "" && c.api(ctx, "GET", "/api/apps/"+m.ID, nil, &a) == nil {
		body := map[string]any{"name": m.Name, "path": m.Path, "files": files, "access": a.Access, "runAs": a.RunAs, "settings": a.Settings, "tables": a.Tables, "version": a.Version}
		if err = c.api(ctx, "PUT", "/api/apps/"+a.ID, body, &a); err != nil {
			return err
		}
	} else {
		body := map[string]any{"workspaceId": workspace, "name": m.Name, "path": m.Path, "framework": m.Framework, "files": files}
		if err = c.api(ctx, "POST", "/api/apps", body, &a); err != nil {
			return err
		}
		m.ID = a.ID
		if err = writeManifest(dir, m); err != nil {
			return err
		}
	}
	fmt.Fprintf(c.Stdout, "Pushed %s version %d (%d files).\n", a.Name, a.Version, len(files))
	if !deploy {
		return nil
	}
	var j job
	if err = c.api(ctx, "POST", "/api/apps/"+a.ID+"/deploy", map[string]int{"version": a.Version}, &j); err != nil {
		return err
	}
	return c.queued(ctx, j, false)
}

// devShell is the page around the app in development: it relays the app's
// calls to the dev server, which calls Core, and reloads on changes.
const devShell = `<!doctype html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>%s · wmi apps dev</title>
<style>html,body{margin:0;height:100%%}iframe{border:0;width:100%%;height:100%%;display:block}</style></head>
<body><iframe id="app" src="/app/" sandbox="allow-scripts allow-forms allow-popups allow-modals allow-downloads" title="%s"></iframe>
<script>
const frame = document.getElementById("app");
addEventListener("message", async (e) => {
  const d = e.data;
  if (e.source !== frame.contentWindow || !d || d.wmi !== 1) return;
  let reply;
  try {
    if (d.op === "url") {
      const next = new URLSearchParams(d.query).toString();
      history.replaceState(null, "", next ? "/?" + next : "/");
      return frame.contentWindow.postMessage({ wmi: 1, id: d.id, ok: true }, "*");
    }
    if (d.op === "link") {
      if (!/^(https?:|mailto:)/i.test(d.href)) throw new Error("This link opens in WeManageIt only: " + d.href);
      open(d.href, "_blank", "noopener,noreferrer");
      return frame.contentWindow.postMessage({ wmi: 1, id: d.id, ok: true }, "*");
    }
    const url = d.op === "query" ? "/__wmi/query/" + encodeURIComponent(d.name) : d.op === "context" ? "/__wmi/context" : d.op === "backend" ? "/__wmi/backend/" + encodeURIComponent(d.name) : d.op === "table" ? "/__wmi/table/" + encodeURIComponent(d.table) : "/__wmi/user";
    const body = d.op === "backend" || d.op === "query" ? { args: d.args } : d.op === "table" ? { action: d.action, query: d.query } : undefined;
    const res = await fetch(url, { method: body ? "POST" : "GET", headers: { "Content-Type": "application/json" }, body: body && JSON.stringify(body) });
    const out = await res.json();
    if (d.op === "context" && res.ok) out.url = { path: "/", query: Object.fromEntries(new URLSearchParams(location.search)) };
    reply = res.ok ? { ok: true, result: d.op === "user" || d.op === "context" ? out : out.result } : { ok: false, error: out.error || res.statusText };
  } catch (err) {
    reply = { ok: false, error: String(err) };
  }
  frame.contentWindow.postMessage({ wmi: 1, id: d.id, ...reply }, "*");
});
new EventSource("/__wmi/events").onmessage = () => { frame.src = "/app/?" + Date.now(); };
</script></body></html>
`

// devApp serves a local app with hot reload: it rebuilds on changes,
// reloads the page, runs backends from the local files on Core and uses
// the app's tables there.
func (c *CLI) devApp(ctx context.Context, dir string, port int) error {
	m, err := readManifest(dir)
	if err != nil {
		return err
	}
	cfg, err := c.target()
	if err != nil {
		return err
	}
	var remote remoteApp
	if m.ID == "" || c.api(ctx, "GET", "/api/apps/"+m.ID, nil, &remote) != nil {
		fmt.Fprintln(c.Stderr, "This app is not on WeManageIt yet: push it to call its backends and tables.")
		remote = remoteApp{}
	}
	node, _ := exec.LookPath("node")
	deno, _ := exec.LookPath("deno")
	var mu sync.Mutex
	var current map[string][]byte
	var buildErr string
	clients := map[chan struct{}]bool{}
	tables := []string{}
	for _, t := range remote.Tables {
		var x struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(t, &x) == nil {
			tables = append(tables, x.Name)
		}
	}
	rebuild := func() {
		files, err := appbuild.Read(dir)
		if err != nil {
			return
		}
		backends := appbuild.Backends(files)
		names := make([]string, len(backends))
		for i, b := range backends {
			names[i] = b.Name
		}
		// Editors see the backends' and tables' types.
		if m.ID != "" {
			var types struct {
				Types string `json:"types"`
			}
			if _, err := c.do(ctx, cfg, "POST", "/api/apps/types", nil, map[string]any{"files": files, "tables": tables}, &types); err == nil {
				target := filepath.Join(dir, "wmi.d.ts")
				if old, _ := os.ReadFile(target); string(old) != types.Types {
					_ = os.WriteFile(target, []byte(types.Types), 0o644)
				}
			}
		}
		start := time.Now()
		out, err := appbuild.Build(ctx, appbuild.Options{Dir: dir, Name: m.Name, Client: appbuild.Client(names), Node: node, Deno: deno, Development: true})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			buildErr = err.Error()
			fmt.Fprintln(c.Stderr, err.Error())
		} else {
			current, buildErr = out.Files, ""
			fmt.Fprintf(c.Stdout, "Built in %s.\n", time.Since(start).Round(time.Millisecond))
		}
		for ch := range clients {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	rebuild()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, devShell, m.Name, m.Name)
	})
	mux.HandleFunc("GET /app/{file...}", func(w http.ResponseWriter, r *http.Request) {
		p := r.PathValue("file")
		if p == "" {
			p = "index.html"
		}
		mu.Lock()
		data, ok := current[p]
		failure := buildErr
		mu.Unlock()
		if p == "index.html" && failure != "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<!doctype html><pre style=\"color:#b00;white-space:pre-wrap;padding:16px\">%s</pre>", htmlEscape(failure))
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", devContentType(p))
		w.Header().Set("Cache-Control", "no-store")
		w.Write(data)
	})
	mux.HandleFunc("GET /__wmi/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		ch := make(chan struct{}, 1)
		mu.Lock()
		clients[ch] = true
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(clients, ch)
			mu.Unlock()
		}()
		fmt.Fprint(w, ": connected\n\n")
		flusher.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-ch:
				fmt.Fprint(w, "data: reload\n\n")
				flusher.Flush()
			}
		}
	})
	relay := func(w http.ResponseWriter, method, apiPath string, body any) {
		var out json.RawMessage
		status, err := c.do(ctx, cfg, method, apiPath, nil, body, &out)
		w.Header().Set("Content-Type", "application/json")
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			w.WriteHeader(apiErr.Status)
			json.NewEncoder(w).Encode(map[string]string{"error": apiErr.Message})
			return
		}
		if err != nil {
			w.WriteHeader(502)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		w.WriteHeader(status)
		w.Write(out)
	}
	mux.HandleFunc("POST /__wmi/backend/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Args map[string]any `json:"args"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
		name := r.PathValue("name")
		if m.ID == "" {
			w.WriteHeader(409)
			json.NewEncoder(w).Encode(map[string]string{"error": "Push the app first: wmi apps push " + dir})
			return
		}
		for _, ext := range []string{".ts", ".js", ".py"} {
			file := "backend/" + name + ext
			if script, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file))); err == nil {
				relay(w, "POST", "/api/apps/"+m.ID+"/backends/"+name+"/test", map[string]any{"script": string(script), "file": file, "args": in.Args})
				return
			}
		}
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]string{"error": "No backend/" + name + ".ts"})
	})
	mux.HandleFunc("POST /__wmi/table/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in json.RawMessage
		json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in)
		relay(w, "POST", "/app-api/"+remote.Path+"/tables/"+r.PathValue("name"), in)
	})
	// A drag-and-drop app's queries run the scripts and Flows the local
	// page.json names.
	mux.HandleFunc("POST /__wmi/query/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Args map[string]any `json:"args"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in)
		fail := func(status int, text string) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": text})
		}
		if m.ID == "" {
			fail(409, "Push the app first: wmi apps push "+dir)
			return
		}
		raw, _ := os.ReadFile(filepath.Join(dir, appbuild.VisualFile))
		queries, _ := appbuild.VisualQueries(map[string]string{appbuild.VisualFile: string(raw)})
		for _, q := range queries {
			if q.ID == r.PathValue("name") {
				relay(w, "POST", "/api/apps/"+m.ID+"/query", map[string]any{"kind": q.Kind, "target": q.Target, "args": in.Args})
				return
			}
		}
		fail(404, "page.json has no query named "+r.PathValue("name"))
	})
	mux.HandleFunc("GET /__wmi/context", func(w http.ResponseWriter, r *http.Request) {
		var me struct {
			Username string `json:"username"`
			Role     string `json:"role"`
		}
		_ = c.api(ctx, "GET", "/api/me", nil, &me)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"user":      map[string]any{"username": me.Username, "anonymous": false, "groups": []string{}, "role": me.Role},
			"workspace": map[string]string{"id": "", "name": m.Workspace},
		})
	})
	mux.HandleFunc("GET /__wmi/user", func(w http.ResponseWriter, r *http.Request) {
		var me struct {
			Username string `json:"username"`
		}
		_ = c.api(ctx, "GET", "/api/me", nil, &me)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"username": me.Username, "anonymous": false})
	})
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(listener)
	fmt.Fprintf(c.Stdout, "Serving %s at http://%s/ — edits rebuild and reload it. Ctrl+C stops.\n", m.Name, listener.Addr())
	// Watch the files: rebuild when they change.
	last := fingerprint(dir)
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return srv.Shutdown(shutdown)
		case <-ticker.C:
			if f := fingerprint(dir); f != last {
				last = f
				rebuild()
			}
		}
	}
}

// fingerprint summarizes a directory's files, without node_modules,
// hidden files and the generated wmi.d.ts.
func fingerprint(dir string) string {
	var parts []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != dir && (name == "node_modules" || name == "dist" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || name == "wmi.d.ts" {
			return nil
		}
		if info, err := d.Info(); err == nil {
			parts = append(parts, fmt.Sprintf("%s:%d:%d", p, info.Size(), info.ModTime().UnixNano()))
		}
		return nil
	})
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return fmt.Sprintf("%x", sum)
}

func devContentType(p string) string {
	switch path.Ext(p) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json"
	}
	return "application/octet-stream"
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
