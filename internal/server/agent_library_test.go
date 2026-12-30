package server

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/objectstore/fakestore"
	"wemanageit/internal/platform"
)

// shellEngine is a stand-in Docker engine that really runs a container's
// command, in a folder of its own, with its volumes linked into it.
type shellEngine struct {
	*httptest.Server
	mu    sync.Mutex
	dir   string
	bin   string // first on every container's PATH
	boxes map[string]*shellBox
	made  []map[string]any
	hold  chan struct{} // when set, containers of agents wait for it
}

type shellBox struct {
	config map[string]any
	root   string
	out    []byte
	code   int
	done   chan struct{}
}

var boxPath = regexp.MustCompile(`(^|[^A-Za-z0-9_./$}-])/(workspace|work|volume|tmp)\b`)

func newShellEngine(t *testing.T, bin string) *shellEngine {
	e := &shellEngine{dir: t.TempDir(), bin: bin, boxes: map[string]*shellBox{}}
	e.Server = httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.Close)
	return e
}

// lastRun is the configuration of the last container that ran a job.
func (e *shellEngine) lastRun() map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.made) - 1; i >= 0; i-- {
		if labels, _ := e.made[i]["Labels"].(map[string]any); labels["wemanageit.job"] != nil {
			return e.made[i]
		}
	}
	return map[string]any{}
}

func (e *shellEngine) inside(b *shellBox, s string) string {
	return boxPath.ReplaceAllString(s, "${1}"+b.root+"/${2}")
}

func (e *shellEngine) serve(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"message": msg})
	}
	switch {
	case parts[0] == "images":
		fmt.Fprint(w, `{}`)
	case r.URL.Path == "/system/df":
		list := []map[string]any{}
		dirs, _ := os.ReadDir(filepath.Join(e.dir, "volumes"))
		for _, d := range dirs {
			var n int64
			filepath.WalkDir(filepath.Join(e.dir, "volumes", d.Name()), func(p string, x fs.DirEntry, err error) error {
				if info, err := x.Info(); err == nil && !x.IsDir() {
					n += info.Size()
				}
				return nil
			})
			list = append(list, map[string]any{"Name": d.Name(), "UsageData": map[string]any{"Size": n}})
		}
		json.NewEncoder(w).Encode(map[string]any{"Volumes": list})
	case parts[0] == "volumes" && r.Method == "DELETE":
		dir := filepath.Join(e.dir, "volumes", parts[1])
		if _, err := os.Stat(dir); err != nil {
			fail(404, "no such volume")
			return
		}
		os.RemoveAll(dir)
		w.WriteHeader(204)
	case r.URL.Path == "/containers/create":
		b := &shellBox{done: make(chan struct{})}
		json.NewDecoder(r.Body).Decode(&b.config)
		id := strings.ReplaceAll(platform.ID(), "-", "")
		b.root = filepath.Join(e.dir, "box", id)
		os.MkdirAll(filepath.Join(b.root, "work"), 0o755)
		os.MkdirAll(filepath.Join(b.root, "tmp"), 0o755)
		host, _ := b.config["HostConfig"].(map[string]any)
		list, _ := host["Mounts"].([]any)
		for _, x := range list {
			mt := x.(map[string]any)
			if mt["Source"] == nil {
				continue
			}
			vol := filepath.Join(e.dir, "volumes", mt["Source"].(string))
			os.MkdirAll(vol, 0o755)
			target := filepath.Join(b.root, mt["Target"].(string))
			os.MkdirAll(filepath.Dir(target), 0o755)
			os.Symlink(vol, target)
		}
		e.mu.Lock()
		e.boxes[id] = b
		e.made = append(e.made, b.config)
		e.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"Id": id})
	case parts[0] == "containers":
		e.mu.Lock()
		b := e.boxes[parts[1]]
		e.mu.Unlock()
		if b == nil {
			fail(404, "no such container")
			return
		}
		e.box(w, r, b, parts, fail)
	default:
		fail(404, "not found")
	}
}

func (e *shellEngine) box(w http.ResponseWriter, r *http.Request, b *shellBox, parts []string, fail func(int, string)) {
	op := ""
	if len(parts) > 2 {
		op = parts[2]
	}
	switch {
	case r.Method == "DELETE":
		w.WriteHeader(204)
	case op == "archive" && r.Method == "PUT":
		host := b.config["HostConfig"].(map[string]any)
		if host["ReadonlyRootfs"] == true && r.URL.Query().Get("path") == "/" {
			fail(400, "container rootfs is marked read-only")
			return
		}
		tr := tar.NewReader(r.Body)
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			target := filepath.Join(b.root, r.URL.Query().Get("path"), h.Name)
			if h.Typeflag == tar.TypeDir {
				os.MkdirAll(target, 0o777)
				os.Chmod(target, h.FileInfo().Mode())
				continue
			}
			body, _ := io.ReadAll(tr)
			os.WriteFile(target, body, 0o644)
		}
	case op == "archive":
		from := filepath.Join(b.root, r.URL.Query().Get("path"))
		real, err := filepath.EvalSymlinks(from)
		if err != nil {
			fail(404, "no such path")
			return
		}
		tw := tar.NewWriter(w)
		filepath.WalkDir(real, func(p string, d fs.DirEntry, err error) error {
			info, _ := d.Info()
			rel, _ := filepath.Rel(real, p)
			h, _ := tar.FileInfoHeader(info, "")
			h.Name = filepath.Join(filepath.Base(from), rel)
			tw.WriteHeader(h)
			if info.Mode().IsRegular() {
				body, _ := os.ReadFile(p)
				tw.Write(body)
			}
			return nil
		})
		tw.Close()
	case op == "start":
		go e.run(b)
		w.WriteHeader(204)
	case op == "logs":
		<-b.done
		var head [8]byte
		head[0] = 1
		binary.BigEndian.PutUint32(head[4:], uint32(len(b.out)))
		w.Write(head[:])
		w.Write(b.out)
	case op == "wait":
		<-b.done
		json.NewEncoder(w).Encode(map[string]int{"StatusCode": b.code})
	default:
		w.WriteHeader(204)
	}
}

func (e *shellEngine) run(b *shellBox) {
	defer close(b.done)
	labels, _ := b.config["Labels"].(map[string]any)
	e.mu.Lock()
	hold := e.hold
	e.mu.Unlock()
	if hold != nil && labels["wemanageit.job"] != nil {
		<-hold
	}
	args := []string{}
	for _, k := range []string{"Entrypoint", "Cmd"} {
		list, _ := b.config[k].([]any)
		for _, a := range list {
			args = append(args, e.inside(b, a.(string)))
		}
	}
	filepath.WalkDir(filepath.Join(b.root, "work"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			body, _ := os.ReadFile(p)
			os.WriteFile(p, []byte(e.inside(b, string(body))), 0o644)
		}
		return nil
	})
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = filepath.Join(b.root, "work")
	cmd.Env = []string{"PATH=" + e.bin + ":" + os.Getenv("PATH"), "NO_PROXY=127.0.0.1"}
	for _, v := range b.config["Env"].([]any) {
		k, val, _ := strings.Cut(v.(string), "=")
		cmd.Env = append(cmd.Env, k+"="+e.inside(b, val))
	}
	b.out, _ = cmd.CombinedOutput()
	b.code = cmd.ProcessState.ExitCode()
}

// fakeClaude stands in for Claude Code: it calls the model once with the
// token it was given, writes files and prints the events Claude Code does.
const fakeClaude = `#!/bin/sh
case "$*" in *--continue*) said="Continued" ;; *) said="Started" ;; esac
task=$(cat)
echo "$*" >> "$CLAUDE_CONFIG_DIR/calls"
printf '%s\n' '{"type":"system","subtype":"init","model":"claude-opus-5-6","session_id":"s-1"}'
answer=$(curl -s -N "$ANTHROPIC_BASE_URL/v1/messages?beta=true" -H "Authorization: Bearer $ANTHROPIC_AUTH_TOKEN" -H "anthropic-version: 2023-06-01" -H "content-type: application/json" -d "{\"model\":\"${ANTHROPIC_MODEL:-claude-opus-5-6}\",\"stream\":true,\"max_tokens\":10,\"messages\":[]}")
case "$answer" in *message_stop*) ;; *) printf '{"type":"result","is_error":true,"result":%s}\n' "$(printf '%s' "$answer" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read()))')"; exit 1 ;; esac
api=$(curl -s -o /dev/null -w '%{http_code}' "$WMI_API_URL/api/flows" -H "Authorization: Bearer $WMI_TOKEN")
echo "$said: $task" >> notes.txt
echo "token $WMI_TOKEN"
mkdir -p "$WMI_ARTIFACTS/reports" && echo "report $api" > "$WMI_ARTIFACTS/reports/out.txt"
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"make test"}},{"type":"text","text":"All tests pass."}]}}'
printf '{"type":"result","subtype":"success","is_error":false,"num_turns":3,"result":"%s. API %s","session_id":"s-1"}\n' "$said" "$api"
`

// TestAgentLibrary covers saved agent configurations, sandbox templates,
// volumes, artifacts and the Coding Agent step end to end: who may change
// them, a script and a Flow that run in a template as it is when they
// start, an agent whose model key stays in Core, a session that continues
// on its volume, and files that reach the workspace's storage.
func TestAgentLibrary(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	for _, tool := range []string{"curl", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " required")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	const key = "sk-ant-secret-key-0042"
	var mu sync.Mutex
	calls := []string{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		mu.Unlock()
		if r.Header.Get("X-Api-Key") != key || r.Header.Get("Authorization") != "" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":100,\"cache_read_input_tokens\":50,\"output_tokens\":1}}}\n\n")
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":25}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer model.Close()
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaude), 0o755)
	engine := newShellEngine(t, bin)
	s3URL, _ := fakestore.S3(t)

	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "agentlib", 83)
	core.app.Actions.Engine = func(context.Context, string) (*containers.Engine, error) {
		return &containers.Engine{HTTP: &http.Client{}, Base: engine.URL}, nil
	}
	call := core.call
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Agents"}, 200))
	env := idOf(call(root, "POST", "/api/environments", map[string]any{"name": "builders", "endpoint": "unix:///var/run/docker.sock"}, 200))
	people := map[string]*http.Client{}
	for name, role := range map[string]string{"dana": "developer", "vic": "viewer"} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		people[name] = core.login(t, name)
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	dana, vic := people["dana"], people["vic"]
	store := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Bucket", "type": "s3",
		"value": map[string]any{"endpoint": s3URL, "bucket": "bucket", "accessKeyId": "access", "secretAccessKey": "secret", "pathStyle": true}}, 200))
	call(root, "PUT", "/api/workspaces/"+ws+"/storage", map[string]any{"resourceId": store}, 200)
	cred := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "Claude", "type": "ai_anthropic",
		"value": map[string]any{"apiKey": key, "baseUrl": model.URL, "allowedHosts": strings.TrimPrefix(model.URL, "http://")}}, 200))
	call(root, "POST", "/api/ai/policy/flows", map[string]any{"mode": "credentials"}, 200)

	// --- Sandbox templates ---
	const boxes, vols = "/api/agent-library/sandboxes", "/api/agent-library/volumes"
	limits := map[string]any{"network": "full", "memoryMb": 2048, "cpus": 2, "pids": 256}
	tmpl := map[string]any{"workspaceId": ws, "name": "Node", "image": "node:24", "environmentId": env, "timeoutSeconds": 600, "profile": limits}
	call(vic, "POST", boxes, tmpl, 403)
	call(dana, "POST", boxes, tmpl, 400) // no access to that server
	type box struct {
		ID, Name, Environment string
		Version               int
	}
	var node box
	json.Unmarshal(call(root, "POST", boxes, tmpl, 201), &node)
	if node.Environment != "builders" || node.Version != 1 {
		t.Fatalf("template %+v", node)
	}
	call(root, "POST", boxes, tmpl, 409)
	call(root, "POST", boxes, map[string]any{"workspaceId": ws, "name": "Bad", "profile": map[string]any{"network": "allowlist", "hosts": []string{"a.example"}}}, 400)
	// A developer changes limits, never the host's folders.
	call(dana, "PUT", boxes+"/"+node.ID, map[string]any{"name": "Node", "image": "node:24", "environmentId": env, "profile": map[string]any{"writePaths": []string{"/srv/data"}}, "version": 1}, 400)
	json.Unmarshal(call(dana, "PUT", boxes+"/"+node.ID, map[string]any{"name": "Node", "image": "node:24", "environmentId": env, "timeoutSeconds": 300, "profile": limits, "version": 1}, 200), &node)
	call(root, "PUT", boxes+"/"+node.ID, map[string]any{"name": "Node", "profile": limits, "version": 1}, 409)
	var seen []box
	json.Unmarshal(call(vic, "GET", boxes+"?workspaceId="+ws, nil, 200), &seen)
	if len(seen) != 1 || seen[0].Version != 2 {
		t.Fatalf("templates %+v", seen)
	}

	// --- Volumes ---
	vol := map[string]any{"workspaceId": ws, "name": "checkout", "description": "The repository", "environmentId": env, "limitMb": 1, "copyTo": "backups/checkout"}
	call(vic, "POST", vols, vol, 403)
	call(root, "POST", vols, map[string]any{"workspaceId": ws, "name": "x", "environmentId": env, "copyTo": "../x"}, 400)
	volume := idOf(call(root, "POST", vols, vol, 201))
	call(root, "POST", vols, vol, 409)

	// --- A script in a template ---
	wait := func(job string) (string, string) {
		t.Helper()
		for {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State != "pending" && j.State != "running" {
				return j.State, j.Output
			}
			select {
			case <-ctx.Done():
				t.Fatal("timed out")
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	script := map[string]any{"workspaceId": ws, "name": "In a box", "runtime": "sh", "script": "echo hello >> /work/data/log.txt\nwc -l < /work/data/log.txt\necho built > \"$WMI_ARTIFACTS/app.txt\"\n",
		"settings": map[string]any{"sandboxTemplate": node.ID, "volumes": []map[string]string{{"name": "checkout", "path": "data"}}, "artifacts": map[string]string{"to": "builds"}}}
	bad := func(settings map[string]any) {
		t.Helper()
		call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "Bad", "runtime": "sh", "script": "true", "settings": settings}, 400)
	}
	bad(map[string]any{"sandboxTemplate": platform.ID()})
	bad(map[string]any{"sandboxTemplate": node.ID, "tag": "gpu"})
	bad(map[string]any{"sandboxTemplate": node.ID, "volumes": []map[string]string{{"name": "checkout", "path": "/etc"}}})
	bad(map[string]any{"sandboxTemplate": node.ID, "volumes": []map[string]string{{"name": "missing", "path": "/data"}}})
	action := idOf(call(dana, "POST", "/api/actions", script, 200))
	runScript := func(who *http.Client, want string) string {
		t.Helper()
		var a struct{ Version int }
		json.Unmarshal(call(root, "GET", "/api/actions/"+action, nil, 200), &a)
		job := idOf(call(who, "POST", "/api/actions/"+action+"/run", map[string]any{"version": a.Version, "arguments": map[string]any{}}, 202))
		state, out := wait(job)
		if state != want {
			t.Fatalf("%s: %s", state, out)
		}
		return out
	}
	if out := runScript(dana, "succeeded"); !strings.Contains(out, "Sandbox template: Node.") || !strings.Contains(out, "Volume checkout copied to backups/checkout/: 1 file(s) written") || !strings.Contains(out, "Artifacts copied to builds/") {
		t.Fatal(out)
	}
	host, image := engine.lastRun()["HostConfig"].(map[string]any), engine.lastRun()["Image"]
	if image != "node:24" || host["Memory"] != float64(2048<<20) || host["PidsLimit"] != float64(256) || host["CapDrop"] == nil {
		t.Fatalf("container %v %v", image, host)
	}
	// The template changes; the script's next run follows, with a
	// read-only root that takes files through its volumes only.
	call(root, "PUT", boxes+"/"+node.ID, map[string]any{"name": "Node", "image": "node:25", "environmentId": env, "profile": map[string]any{"memoryMb": 512, "readOnlyRoot": true}, "version": 2}, 200)
	if out := runScript(root, "succeeded"); !strings.Contains(out, "\n2\n") {
		t.Fatal(out)
	}
	last := engine.lastRun()
	if last["Image"] != "node:25" || last["HostConfig"].(map[string]any)["ReadonlyRootfs"] != true {
		t.Fatalf("container %v", last)
	}
	call(root, "PUT", boxes+"/"+node.ID, map[string]any{"name": "Node", "image": "node:24", "environmentId": env, "profile": limits, "version": 3}, 200)
	call(root, "POST", boxes+"/"+node.ID+"/archive", nil, 409)

	// --- The files of a volume ---
	var files struct {
		Entries []struct {
			Name string
			Dir  bool
			Size int64
		}
	}
	json.Unmarshal(call(dana, "GET", vols+"/"+volume+"/files", nil, 200), &files)
	if len(files.Entries) != 1 || files.Entries[0].Name != "log.txt" || files.Entries[0].Size != 12 {
		t.Fatalf("files %+v", files)
	}
	if b := call(dana, "GET", vols+"/"+volume+"/file?path=log.txt", nil, 200); string(b) != "hello\nhello\n" {
		t.Fatalf("file %q", b)
	}
	call(dana, "GET", vols+"/"+volume+"/file?path=../../work/args.json", nil, 404)
	call(dana, "GET", vols+"/"+volume+"/files?path=nothing", nil, 404)
	call(vic, "GET", vols+"/"+volume+"/files", nil, 403)
	// One run uses a volume at a time; the next one waits.
	script["name"] = "In the same box"
	other := idOf(call(dana, "POST", "/api/actions", script, 200))
	hold := make(chan struct{})
	engine.mu.Lock()
	engine.hold = hold
	engine.mu.Unlock()
	until := func(what string, ok func() bool) {
		t.Helper()
		for !ok() {
			select {
			case <-ctx.Done():
				t.Fatal("timed out: " + what)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	first := idOf(call(root, "POST", "/api/actions/"+action+"/run", map[string]any{"version": 1, "arguments": map[string]any{}}, 202))
	until("the first run has the volume", func() bool {
		var list []struct{ InUse string }
		json.Unmarshal(call(vic, "GET", vols+"?workspaceId="+ws, nil, 200), &list)
		return len(list) == 1 && list[0].InUse == first
	})
	call(root, "DELETE", vols+"/"+volume, nil, 409)
	second := idOf(call(root, "POST", "/api/actions/"+other+"/run", map[string]any{"version": 1, "arguments": map[string]any{}}, 202))
	until("the second run waits", func() bool {
		return bytes.Contains(call(root, "GET", "/api/jobs/"+second, nil, 200), []byte("Waiting for volume checkout"))
	})
	engine.mu.Lock()
	engine.hold = nil
	engine.mu.Unlock()
	close(hold)
	for _, id := range []string{first, second} {
		if state, out := wait(id); state != "succeeded" {
			t.Fatalf("%s: %s", state, out)
		}
	}

	// --- A Coding Agent in a Flow ---
	agent := map[string]any{"sandbox": node.ID, "task": "{{ $json.task }}", "volume": "checkout", "session": "issue-7", "artifacts": "agent-files", "model": "claude-opus-5-6"}
	flow := func(name string, params map[string]any) string {
		return idOf(call(root, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": name, "kind": "graph", "graph": map[string]any{
			"nodes": []map[string]any{{"id": "start", "name": "Start", "type": "trigger.manual"},
				{"id": "code", "name": "Coder", "type": "ai.coder", "parameters": params, "credentials": map[string]string{"credential": cred}}},
			"edges": []map[string]any{{"id": "e", "source": "start", "target": "code"}}}}, 200))
	}
	runFlow := func(id, task, want string) (map[string]any, string) {
		t.Helper()
		var f struct{ Version int }
		json.Unmarshal(call(root, "GET", "/api/flows/"+id, nil, 200), &f)
		job := idOf(call(root, "POST", "/api/flows/"+id+"/run", map[string]any{"version": f.Version, "input": map[string]any{"task": task}}, 202))
		state, out := wait(job)
		if state != want {
			t.Fatalf("%s: %s", state, out)
		}
		var run struct {
			Nodes []struct {
				NodeID string
				JobIDs []string `json:"jobIds"`
			}
			Result any
		}
		json.Unmarshal(call(root, "GET", "/api/flow-runs/"+job, nil, 200), &run)
		for _, n := range run.Nodes {
			for _, id := range n.JobIDs {
				_, childOut := wait(id)
				out += childOut
			}
		}
		res, _ := run.Result.(map[string]any)
		if list, ok := run.Result.([]any); ok && len(list) > 0 {
			res, _ = list[0].(map[string]any)
		}
		return res, out
	}
	coder := flow("Coder", agent)
	res, out := runFlow(coder, "Fix the bug", "succeeded")
	if res["result"] != "Started. API 401" || res["session"] != "s-1" || res["turns"] != float64(3) {
		t.Fatalf("result %v\n%s", res, out)
	}
	usage, _ := res["usage"].(map[string]any)
	if usage["calls"] != float64(1) || usage["inputTokens"] != float64(100) || usage["outputTokens"] != float64(25) || usage["cacheReadTokens"] != float64(50) {
		t.Fatalf("usage %v", usage)
	}
	arts, _ := res["artifacts"].([]any)
	if len(arts) != 1 || !strings.HasSuffix(arts[0].(map[string]any)["key"].(string), "/reports/out.txt") {
		t.Fatalf("artifacts %v", arts)
	}
	for _, want := range []string{"Agent started with claude-opus-5-6.", "> Bash make test", "All tests pass.", "Agent finished after 3 turns."} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in %s", want, out)
		}
	}
	if strings.Contains(out, "token wmia_") || strings.Contains(out, key) {
		t.Fatal("a secret is in the output")
	}
	engine.mu.Lock()
	made, _ := json.Marshal(engine.made)
	engine.mu.Unlock()
	user := engine.lastRun()["User"]
	if bytes.Contains(made, []byte(key)) || user != "1000:1000" {
		t.Fatalf("the key is in a container, or the user is %v", user)
	}
	mu.Lock()
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "POST /v1/messages?beta=true ") {
		t.Fatalf("model calls %v", calls)
	}
	mu.Unlock()
	// The same key continues, with the files of the last run.
	if res, _ = runFlow(coder, "Now the docs", "succeeded"); res["result"] != "Continued. API 401" {
		t.Fatalf("second run %v", res)
	}
	if b := call(root, "GET", vols+"/"+volume+"/file?path=notes.txt", nil, 200); !strings.Contains(string(b), "Started: Fix the bug") || !strings.Contains(string(b), "Continued: Now the docs") {
		t.Fatalf("notes %s", b)
	}
	// Let into the API, its token opens it as the Flow's runner.
	open := map[string]any{"sandbox": node.ID, "task": "Look around", "artifacts": "agent-files", "api": true}
	if res, _ = runFlow(flow("Open", open), "", "succeeded"); res["result"] != "Started. API 200" {
		t.Fatalf("open run %v", res)
	}
	// It uses the model the step names, within the step's tokens.
	engineCall := func(params map[string]any, want string) {
		t.Helper()
		if _, out := runFlow(flow("Coder "+platform.ID()[:8], params), "x", "failed"); !strings.Contains(out, want) {
			t.Fatalf("no %q in %s", want, out)
		}
	}
	custom := func(command string) map[string]any {
		return map[string]any{"agent": "command", "sandbox": node.ID, "task": "x", "model": "claude-opus-5-6", "maxTokens": 100, "command": command}
	}
	ask := `ask() { curl -s "$ANTHROPIC_BASE_URL/v1/$1" -H "x-api-key: $ANTHROPIC_AUTH_TOKEN" -H "anthropic-version: 2023-06-01" -H "content-type: application/json" -d "{\"model\":\"$2\",\"stream\":true}"; }` + "\n"
	engineCall(custom(ask+"ask messages claude-haiku-5-5; exit 1"), "This agent may only use claude-opus-5-6")
	engineCall(custom(ask+"ask messages claude-opus-5-6 >/dev/null; ask messages claude-opus-5-6; exit 1"), "used the most tokens")
	engineCall(custom(ask+"ask files claude-opus-5-6; exit 1"), "Coding agents cannot make this call")
	// A program of one's own, and what it prints as its result.
	res, _ = runFlow(flow("Own", map[string]any{"agent": "code", "sandbox": node.ID, "task": "Count", "setup": "echo prepared > ready.txt",
		"code": "import os\nprint(open(os.environ['WMI_TASK_FILE']).read().strip(), os.path.exists('ready.txt'), os.environ['OPENAI_BASE_URL'].endswith('/hooks/agent-models/v1'))\n"}), "", "succeeded")
	if s, _ := res["result"].(string); !strings.HasSuffix(s, "Count True True") {
		t.Fatalf("own code %v", res)
	}
	// Outside a run the address takes nothing.
	call(root, "POST", "/hooks/agent-models/v1/messages", map[string]any{"model": "x"}, 401, "Authorization", "Bearer wmia_"+strings.Repeat("0", 64))
	// Settings that cannot work are refused before anything runs.
	noVolume := map[string]any{"sandbox": node.ID, "task": "x", "session": "a"}
	call(root, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": "No volume", "kind": "graph", "graph": map[string]any{
		"nodes": []map[string]any{{"id": "code", "name": "Coder", "type": "ai.coder", "parameters": noVolume, "credentials": map[string]string{"credential": cred}}}, "edges": []any{}}}, 400)

	// The volume filled up: the next run says so and does not start.
	if _, err := core.db.Exec(ctx, `UPDATE agent_volumes SET used_bytes=2000000 WHERE id=$1`, volume); err != nil {
		t.Fatal(err)
	}
	if out := runScript(root, "failed"); !strings.Contains(out, "Volume checkout is full") {
		t.Fatal(out)
	}
	call(vic, "DELETE", vols+"/"+volume, nil, 403)
	call(root, "DELETE", vols+"/"+volume, nil, 200)

	// --- Saved configurations ---
	const configs = "/api/agent-library/configurations"
	config := map[string]any{"workspaceId": ws, "name": "Support", "config": map[string]any{"credential": cred, "parameters": map[string]any{"model": "claude-opus-5-6", "system": "Be brief."}, "tools": []any{}, "edges": []any{}}}
	call(vic, "POST", configs, config, 403)
	saved := idOf(call(dana, "POST", configs, config, 201))
	call(dana, "POST", configs, config, 409)
	user2 := idOf(call(root, "POST", "/api/flows", map[string]any{"workspaceId": ws, "name": "Answers", "kind": "graph", "graph": map[string]any{
		"nodes": []map[string]any{{"id": "start", "name": "Start", "type": "trigger.manual"}, {"id": "a", "name": "Agent", "type": "ai.agent", "parameters": map[string]any{"configuration": saved, "prompt": "Hi"}}},
		"edges": []map[string]any{{"id": "e", "source": "start", "target": "a"}}}}, 200))
	var one struct {
		Version int
		UsedBy  []struct{ FlowID, Name string }
	}
	json.Unmarshal(call(vic, "GET", configs+"/"+saved, nil, 200), &one)
	if one.Version != 1 || len(one.UsedBy) != 1 || one.UsedBy[0].FlowID != user2 {
		t.Fatalf("configuration %+v", one)
	}
	config["version"] = 1
	config["config"].(map[string]any)["parameters"].(map[string]any)["system"] = "Be kind."
	delete(config, "workspaceId")
	json.Unmarshal(call(dana, "PUT", configs+"/"+saved, config, 200), &one)
	if one.Version != 2 {
		t.Fatalf("saved %+v", one)
	}
	call(dana, "PUT", configs+"/"+saved, config, 409)
	call(root, "POST", configs+"/"+saved+"/archive", nil, 409)
}
