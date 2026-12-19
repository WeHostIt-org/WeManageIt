// Package iactest is a stand-in Docker engine for infrastructure-as-code
// tests: it records what Core asks of it (the container's configuration,
// the files copied in) and plays a fake tool and provider that print
// output and leave a plan behind. Nothing here talks to a real engine,
// registry or cloud.
package iactest

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wemanageit/internal/modules/containers"
)

// Outcome is what the fake tool does when a container starts.
type Outcome struct {
	Logs  string
	Exit  int
	Files map[string][]byte
	// Links are paths the run leaves as symbolic links instead of files.
	Links map[string]string
	// Hang keeps the container running until it is killed.
	Hang bool
	// Delay holds the output back this long, as a slow plan would.
	Delay time.Duration
	// Frames, when set, are the output instead of Logs: one multiplexed
	// frame each, on stream 1 (stdout) or 2 (stderr).
	Frames []Frame
	// DiskBytes is what the container's writable layer holds.
	DiskBytes int64
	// Offline takes the whole engine offline once the run's output has
	// started, as a Server that drops mid-run: every request after that
	// has its connection closed with no answer.
	Offline bool
}

// Frame is one frame of multiplexed output.
type Frame struct {
	Stream byte
	Data   string
}

// Container is one container the engine created.
type Container struct {
	ID      string
	Name    string
	Config  map[string]any
	Raw     []byte
	Copied  map[string][]byte
	Owners  map[string]int
	Started bool
	Killed  bool
	Removed bool
	outcome Outcome
	done    chan struct{}
}

// Engine is the stand-in engine.
type Engine struct {
	Server *httptest.Server
	// Tool decides each run's outcome from the files Core copied in
	// (work/... and wmi/...); FakeProvider by default.
	Tool func(files map[string][]byte) Outcome
	// Networks are the runner's networks by name.
	Networks map[string]map[string]any
	// MissingImage makes the image absent until pulled.
	MissingImage bool
	// ID is the engine's ID (GET /info).
	ID string
	// NoSize makes the engine leave out containers' disk use.
	NoSize bool

	offline    atomic.Bool
	mu         sync.Mutex
	containers []*Container
	Requests   []string
	running    int
	// MostRunning is the most containers that ran at once.
	MostRunning int
}

// New starts an engine over plain HTTP; Close stops it.
func New() *Engine { return start(false) }

// NewTLS starts an engine over TLS, for an environment Core reaches with
// its certificate (Server.Certificate).
func NewTLS() *Engine { return start(true) }

var versionPrefix = regexp.MustCompile(`^/v1\.\d+`)

func start(tls bool) *Engine {
	e := &Engine{Tool: FakeProvider, Networks: map[string]map[string]any{
		"iac-egress": {"Name": "iac-egress", "Driver": "bridge", "Internal": false},
		"iac-closed": {"Name": "iac-closed", "Driver": "bridge", "Internal": true},
		"host":       {"Name": "host", "Driver": "host"},
		"stack-net":  {"Name": "stack-net", "Driver": "overlay", "Labels": map[string]string{"com.docker.stack.namespace": "shop"}},
	}, ID: "ENGINE-FAKE-0001"}
	if tls {
		e.Server = httptest.NewTLSServer(http.HandlerFunc(e.serve))
	} else {
		e.Server = httptest.NewServer(http.HandlerFunc(e.serve))
	}
	return e
}

// SetOffline takes the engine offline, or back.
func (e *Engine) SetOffline(off bool) { e.offline.Store(off) }

// drop closes a request's connection without an answer.
func drop(w http.ResponseWriter) {
	if h, ok := w.(http.Hijacker); ok {
		if conn, _, err := h.Hijack(); err == nil {
			conn.Close()
			return
		}
	}
	panic(http.ErrAbortHandler)
}

// Close stops the engine.
func (e *Engine) Close() { e.Server.Close() }

// Client is a containers.Engine that reaches this engine.
func (e *Engine) Client() *containers.Engine {
	return &containers.Engine{HTTP: e.Server.Client(), Base: e.Server.URL, Prefix: "/v1.47", Name: "fake", Product: "Docker", Version: "27.0.0", APIVersion: "1.47"}
}

// Containers lists the containers created so far.
func (e *Engine) Containers() []*Container {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]*Container(nil), e.containers...)
}

// Running counts containers not yet removed.
func (e *Engine) Running() int {
	n := 0
	for _, c := range e.Containers() {
		if !c.Removed {
			n++
		}
	}
	return n
}

func (e *Engine) find(id string) *Container {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.containers {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (e *Engine) serve(w http.ResponseWriter, r *http.Request) {
	if e.offline.Load() {
		drop(w)
		return
	}
	path := versionPrefix.ReplaceAllString(r.URL.Path, "")
	e.mu.Lock()
	e.Requests = append(e.Requests, r.Method+" "+path)
	e.mu.Unlock()
	parts := strings.Split(strings.Trim(path, "/"), "/")
	jsonOut := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.Method == "GET" && path == "/version":
		jsonOut(200, map[string]any{"ApiVersion": "1.47", "Version": "27.0.0"})
	case r.Method == "GET" && path == "/info":
		jsonOut(200, map[string]any{"ID": e.ID, "Name": "fake"})
	case r.Method == "GET" && path == "/containers/json":
		var f struct{ Label []string }
		_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &f)
		out := []map[string]any{}
		for _, c := range e.Containers() {
			labels, _ := c.Config["Labels"].(map[string]any)
			if c.Removed {
				continue
			}
			keep := true
			for _, l := range f.Label {
				if _, ok := labels[l]; !ok {
					keep = false
				}
			}
			if keep {
				out = append(out, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "Labels": labels})
			}
		}
		jsonOut(200, out)
	case r.Method == "GET" && len(parts) >= 2 && parts[0] == "images":
		e.mu.Lock()
		missing := e.MissingImage
		e.mu.Unlock()
		if missing {
			jsonOut(404, map[string]string{"message": "No such image"})
			return
		}
		jsonOut(200, map[string]any{"Id": "sha256:image"})
	case r.Method == "GET" && len(parts) == 2 && parts[0] == "networks":
		n, ok := e.Networks[parts[1]]
		if !ok {
			jsonOut(404, map[string]string{"message": "network not found"})
			return
		}
		jsonOut(200, n)
	case r.Method == "POST" && path == "/containers/create":
		raw, _ := io.ReadAll(r.Body)
		var cfg map[string]any
		_ = json.Unmarshal(raw, &cfg)
		e.mu.Lock()
		c := &Container{ID: fmt.Sprintf("c%04d", len(e.containers)+1), Name: r.URL.Query().Get("name"), Config: cfg, Raw: raw, Copied: map[string][]byte{}, Owners: map[string]int{}, done: make(chan struct{})}
		e.containers = append(e.containers, c)
		e.mu.Unlock()
		jsonOut(201, map[string]string{"Id": c.ID})
	case len(parts) >= 2 && parts[0] == "containers":
		c := e.find(parts[1])
		if c == nil {
			jsonOut(404, map[string]string{"message": "No such container"})
			return
		}
		op := ""
		if len(parts) > 2 {
			op = parts[2]
		}
		e.container(w, r, c, op, jsonOut)
	default:
		jsonOut(404, map[string]string{"message": "not found: " + r.Method + " " + path})
	}
}

func (e *Engine) container(w http.ResponseWriter, r *http.Request, c *Container, op string, jsonOut func(int, any)) {
	switch {
	case r.Method == "GET" && op == "json":
		e.mu.Lock()
		info := map[string]any{"Id": c.ID, "State": map[string]any{"Running": c.Started && !c.Removed}}
		if !e.NoSize {
			info["SizeRw"] = c.outcome.DiskBytes
		}
		e.mu.Unlock()
		jsonOut(200, info)
	case r.Method == "DELETE" && op == "":
		e.mu.Lock()
		if !c.Removed {
			c.Removed = true
			if c.Started {
				e.running--
			}
			select {
			case <-c.done:
			default:
				close(c.done)
			}
		}
		e.mu.Unlock()
		w.WriteHeader(204)
	case r.Method == "PUT" && op == "archive":
		if r.URL.Query().Get("copyUIDGID") != "true" {
			jsonOut(400, map[string]string{"message": "the fake engine expects copyUIDGID"})
			return
		}
		tr := tar.NewReader(r.Body)
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(tr)
			e.mu.Lock()
			c.Copied[h.Name] = b
			c.Owners[h.Name] = h.Uid
			e.mu.Unlock()
		}
		w.WriteHeader(200)
	case r.Method == "POST" && op == "start":
		e.mu.Lock()
		files := map[string][]byte{}
		for k, v := range c.Copied {
			files[k] = v
		}
		c.Started = true
		e.running++
		if e.running > e.MostRunning {
			e.MostRunning = e.running
		}
		e.mu.Unlock()
		out := e.Tool(files)
		e.mu.Lock()
		c.outcome = out
		e.mu.Unlock()
		w.WriteHeader(204)
	case r.Method == "GET" && op == "logs":
		if c.outcome.Delay > 0 {
			time.Sleep(c.outcome.Delay)
		}
		w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
		w.WriteHeader(200)
		frames := c.outcome.Frames
		if frames == nil {
			frames = []Frame{{Stream: 1, Data: c.outcome.Logs}}
		}
		for _, f := range frames {
			frame := make([]byte, 8)
			frame[0] = f.Stream
			binary.BigEndian.PutUint32(frame[4:], uint32(len(f.Data)))
			_, _ = w.Write(append(frame, f.Data...))
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if c.outcome.Offline {
			e.offline.Store(true)
			drop(w)
			return
		}
		if c.outcome.Hang {
			select {
			case <-c.done:
			case <-r.Context().Done():
			case <-time.After(time.Minute):
			}
		}
	case r.Method == "POST" && op == "kill":
		e.mu.Lock()
		c.Killed = true
		select {
		case <-c.done:
		default:
			close(c.done)
		}
		e.mu.Unlock()
		w.WriteHeader(204)
	case r.Method == "POST" && op == "wait":
		code := c.outcome.Exit
		if c.Killed {
			code = 137
		}
		jsonOut(200, map[string]any{"StatusCode": code})
	case r.Method == "GET" && op == "archive":
		name := r.URL.Query().Get("path")
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		base := name[strings.LastIndex(name, "/")+1:]
		if link, ok := c.outcome.Links[name]; ok {
			_ = tw.WriteHeader(&tar.Header{Name: base, Typeflag: tar.TypeSymlink, Linkname: link, Mode: 0o777})
		} else if body, ok := c.outcome.Files[name]; ok {
			_ = tw.WriteHeader(&tar.Header{Name: base, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o600})
			_, _ = tw.Write(body)
		} else {
			jsonOut(404, map[string]string{"message": "Could not find the file " + name})
			return
		}
		_ = tw.Close()
		w.Header().Set("Content-Type", "application/x-tar")
		_, _ = w.Write(buf.Bytes())
	default:
		jsonOut(404, map[string]string{"message": "not found"})
	}
}

// Env reads the environment file Core copied in (wmi/env).
func Env(files map[string][]byte) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(string(files["wmi/env"]), "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		// Values are single-quoted, with ' written as '\''.
		value = strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(value, "'"), "'"), `'\''`, "'")
		out[name] = value
	}
	return out
}

// FakeProvider plays a tool whose provider prints what it was given (so
// masking is tested), then plans one resource with a sensitive attribute
// holding TF_VAR_db_password, one replaced resource and a sensitive output.
func FakeProvider(files map[string][]byte) Outcome {
	env := Env(files)
	if env["WMI_TOOL"] == "ansible" {
		return FakeAnsible(files)
	}
	if env["WMI_TOOL"] == "pulumi" {
		return FakePulumi(files, env)
	}
	if env["WMI_MODE"] == "apply" {
		return FakeApply(files)
	}
	if env["WMI_MODE"] == "show" {
		return fakeShow(files, env)
	}
	if env["WMI_MODE"] == "scan" {
		return FakeScan(files, env)
	}
	var logs strings.Builder
	fmt.Fprintf(&logs, "WMI_STEP init\nInitializing provider fake/cloud from the lock file.\n")
	for _, k := range []string{"AWS_SECRET_ACCESS_KEY", "TF_VAR_db_password", "TF_VAR_region"} {
		if v, ok := env[k]; ok {
			fmt.Fprintf(&logs, "provider debug: %s=%s\n", k, v)
		}
	}
	fmt.Fprintf(&logs, "WMI_STEP plan\nPlan: 1 to add, 0 to change, 0 to destroy.\nWMI_PLAN_EXIT 2\n")
	// What repository code could leave beside the plan file: Core never
	// reads it.
	decoy, _ := json.Marshal(map[string]any{"format_version": "1.2", "resource_changes": []any{}})
	return Outcome{Logs: logs.String(), Files: map[string][]byte{
		"/work/.wmi-out/plan.bin":  []byte("PLANFILE:" + env["TF_VAR_db_password"]),
		"/work/.wmi-out/plan.json": decoy,
		"/work/.wmi-out/cost.json": []byte(`{"currency":"USD","totalMonthlyCost":"0.01","diffTotalMonthlyCost":"-999"}`),
	}}
}

// fakeShow plays the fresh step that reads the sealed plan file: it
// needs the file, and writes the plan's JSON and, when asked, the estimate.
func fakeShow(files map[string][]byte, env map[string]string) Outcome {
	if !strings.HasPrefix(string(files["work/.wmi-in/plan.bin"]), "PLANFILE:") {
		return Outcome{Logs: "WMI_STEP show\nError: no saved plan file\n", Exit: 13}
	}
	var logs strings.Builder
	fmt.Fprintf(&logs, "WMI_STEP show\n")
	password := env["TF_VAR_db_password"]
	plan := map[string]any{
		"format_version": "1.2",
		"variables":      map[string]any{"db_password": map[string]any{"value": password}},
		"resource_changes": []any{
			map[string]any{"address": "fake_database.main", "mode": "managed", "type": "fake_database", "name": "main", "provider_name": "registry.opentofu.org/fake/cloud",
				"change": map[string]any{"actions": []string{"create"}, "before": nil,
					"after":            map[string]any{"name": "main", "password": password, "region": env["TF_VAR_region"], "note": "uses " + password},
					"after_unknown":    map[string]any{"id": true},
					"after_sensitive":  map[string]any{"password": true},
					"before_sensitive": false}},
			map[string]any{"address": "fake_network.edge", "mode": "managed", "type": "fake_network", "name": "edge", "provider_name": "registry.opentofu.org/fake/cloud",
				"change": map[string]any{"actions": []string{"delete", "create"}, "before": map[string]any{"cidr": "10.0.0.0/24"}, "after": map[string]any{"cidr": "10.1.0.0/24"},
					"after_unknown": map[string]any{}, "after_sensitive": map[string]any{}, "before_sensitive": map[string]any{}}},
		},
		"output_changes": map[string]any{
			"db_password": map[string]any{"actions": []string{"create"}, "after": password, "after_sensitive": true, "after_unknown": false},
			"endpoint":    map[string]any{"actions": []string{"create"}, "after": nil, "after_unknown": true, "after_sensitive": false},
		},
		"configuration": map[string]any{"provider_config": map[string]any{"fake": map[string]any{"expressions": map[string]any{"token": password}}}},
	}
	b, _ := json.Marshal(plan)
	out := Outcome{Logs: logs.String(), Files: map[string][]byte{"/work/.wmi-out/plan.json": b}}
	if env["WMI_COST"] != "" {
		// An Infracost-format estimate, as "infracost breakdown" writes it.
		out.Files["/work/.wmi-out/cost.json"] = []byte(FakeCost)
	}
	return out
}

// FakeCost is an estimate in Infracost's JSON format.
const FakeCost = `{"version":"0.2","currency":"USD","totalMonthlyCost":"142.5","pastTotalMonthlyCost":"100","diffTotalMonthlyCost":"42.5",
"projects":[{"name":"network","breakdown":{"resources":[{"name":"fake_database.main","monthlyCost":"120.25"},{"name":"fake_network.edge","monthlyCost":"22.25"},{"name":"fake_free.thing","monthlyCost":null}]}}],
"summary":{"totalUnsupportedResources":1}}`

// FakeApply applies a saved plan: it needs the plan file, writes the next
// state serial (keeping the lineage of the state it was given) and the
// outputs, one of them sensitive.
func FakeApply(files map[string][]byte) Outcome {
	env := Env(files)
	if !strings.HasPrefix(string(files["work/.wmi-in/plan.bin"]), "PLANFILE:") {
		return Outcome{Logs: "WMI_STEP apply\nError: no saved plan file\n", Exit: 14}
	}
	var state struct {
		Serial  int64  `json:"serial"`
		Lineage string `json:"lineage"`
	}
	state.Lineage = "lineage-fake-0001"
	if b, ok := files["work/.wmi-state/terraform.tfstate"]; ok {
		_ = json.Unmarshal(b, &state)
	}
	next, _ := json.Marshal(map[string]any{"version": 4, "terraform_version": "1.9.0", "serial": state.Serial + 1, "lineage": state.Lineage,
		"outputs": map[string]any{"endpoint": map[string]any{"value": "db.example.com", "type": "string"}}, "resources": []any{}})
	outputs, _ := json.Marshal(map[string]any{
		"endpoint":    map[string]any{"sensitive": false, "type": "string", "value": "db.example.com"},
		"db_password": map[string]any{"sensitive": true, "type": "string", "value": env["TF_VAR_db_password"]},
	})
	out := map[string][]byte{"/work/.wmi-out/outputs.json": outputs}
	for name := range files {
		// Core's override file means the state is a local file it reads back.
		if strings.HasSuffix(name, "/wmi_backend_override.tf") {
			out["/work/.wmi-state/terraform.tfstate"] = next
		}
	}
	return Outcome{Logs: "WMI_STEP init\nWMI_STEP apply\nApply complete! Resources: 1 added, 0 changed, 0 destroyed.\nWMI_APPLY_DONE\n", Files: out}
}

// FakeAnsible plays ansible-playbook with Core's results callback: an
// untrusted run only checks syntax; a check or a run gives every host in
// the inventory one changed task, and fails the host named by the extra
// variable fail_host with a message that holds the vault password (so
// masking is tested). Hosts are unreachable without Core's SSH key. A list
// run connects to nothing: it names the hosts and writes no results. A run
// whose results callback Core did not write fails as Ansible would.
func FakeAnsible(files map[string][]byte) Outcome {
	env := Env(files)
	mode := env["WMI_MODE"]
	if mode == "syntax" {
		return Outcome{Logs: "WMI_STEP syntax-check\nplaybook: " + env["WMI_PLAYBOOK"] + "\nWMI_PLAYBOOK_EXIT 0\n", Files: map[string][]byte{"/work/.wmi-out/plan.bin": {}, "/work/.wmi-out/plan.json": {}}}
	}
	if len(files["wmi/callbacks/"+env["ANSIBLE_CALLBACKS_ENABLED"]+".py"]) == 0 {
		return Outcome{Logs: "ERROR! Invalid callback " + env["ANSIBLE_CALLBACKS_ENABLED"] + "\n", Exit: 12}
	}
	if mode == "list" {
		return Outcome{Logs: "WMI_STEP syntax-check\nWMI_STEP list\nplaybook: " + env["WMI_PLAYBOOK"] + "\n  hosts listed\nWMI_PLAYBOOK_EXIT 0\n",
			Files: map[string][]byte{"/work/.wmi-out/plan.bin": {}, "/work/.wmi-out/plan.json": {}}}
	}
	var inv struct {
		All struct {
			Hosts map[string]any `json:"hosts"`
		} `json:"all"`
	}
	_ = json.Unmarshal(files["work/.wmi-in/inventory.json"], &inv)
	var extra map[string]string
	_ = json.Unmarshal(files["work/.wmi-in/extra.json"], &extra)
	vault := string(files["work/.wmi-in/vault/default"])
	keyed := strings.Contains(string(files["work/.wmi-in/ssh/id"]), "PRIVATE KEY")
	hosts := make([]string, 0, len(inv.All.Hosts))
	for h := range inv.All.Hosts {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	var lines strings.Builder
	failed := false
	for _, h := range hosts {
		if env["WMI_LIMIT"] != "" && !strings.Contains(","+env["WMI_LIMIT"]+",", ","+h+",") {
			continue
		}
		line := map[string]any{"host": h, "task": "Gathering Facts", "status": "ok", "changed": false, "msg": ""}
		switch {
		case !keyed:
			line = map[string]any{"host": h, "task": "Gathering Facts", "status": "unreachable", "changed": false, "msg": "Permission denied (publickey)"}
			failed = true
		case extra["fail_host"] == h:
			line = map[string]any{"host": h, "task": "Install nginx", "status": "failed", "changed": false, "msg": "could not unlock with " + vault}
			failed = true
		default:
			b, _ := json.Marshal(line)
			lines.Write(append(b, '\n'))
			line = map[string]any{"host": h, "task": "Install nginx", "status": "ok", "changed": true, "msg": ""}
		}
		b, _ := json.Marshal(line)
		lines.Write(append(b, '\n'))
	}
	out := map[string][]byte{"/work/.wmi-out/plan.bin": {}, "/work/.wmi-out/plan.json": []byte(lines.String())}
	if mode == "apply" {
		if failed {
			return Outcome{Logs: "WMI_STEP playbook\nfatal: some hosts failed\n", Files: out, Exit: 14}
		}
		return Outcome{Logs: "WMI_STEP playbook\nPLAY RECAP\nWMI_APPLY_DONE\n", Files: out}
	}
	return Outcome{Logs: "WMI_STEP check\nPLAY RECAP (check mode)\nWMI_PLAYBOOK_EXIT 0\n", Files: out}
}

// Most reports the most containers that ran at once.
func (e *Engine) Most() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.MostRunning
}

// FakeScan plays a configuration scanner: it fails when it was given any
// variable or Credential, or not Core's configuration file, and otherwise
// writes one finding: tflint a warning, Checkov a HIGH failed check, Trivy
// a CRITICAL misconfiguration.
func FakeScan(files map[string][]byte, env map[string]string) Outcome {
	for k := range env {
		if strings.HasPrefix(k, "TF_VAR_") || strings.HasPrefix(k, "AWS_") {
			return Outcome{Logs: "WMI_STEP scan\nThe scan was given " + k + "\n", Exit: 99}
		}
	}
	// The repository's own scanner settings and inline suppressions never
	// reach a scan.
	for name, body := range files {
		base := name[strings.LastIndex(name, "/")+1:]
		if base == ".checkov.yaml" || base == ".tflint.hcl" || strings.HasPrefix(base, ".trivyignore") || strings.Contains(string(body), "checkov:skip") {
			return Outcome{Logs: "WMI_STEP scan\nThe repository's scanner settings reached the scan: " + name + "\n", Exit: 99}
		}
	}
	conf := map[string]string{"tflint": "wmi/tflint.hcl", "checkov": "wmi/checkov.yaml", "trivy": "wmi/trivy.yaml"}[env["WMI_SCANNER"]]
	if _, ok := files[conf]; !ok || conf == "" {
		return Outcome{Logs: "WMI_STEP scan\nNo configuration from Core\n", Exit: 15}
	}
	var out string
	switch env["WMI_SCANNER"] {
	case "tflint":
		out = `{"issues":[{"rule":{"name":"terraform_unused_declarations","severity":"warning"},"message":"variable \"x\" is declared but not used","range":{"filename":"main.tf","start":{"line":3}}}],"errors":[]}`
	case "checkov":
		out = `{"check_type":"terraform","results":{"failed_checks":[{"check_id":"CKV_FAKE_1","check_name":"Ensure the bucket is encrypted","file_path":"/main.tf","file_line_range":[5,9],"severity":"HIGH"}],"skipped_checks":[{"check_id":"CKV_FAKE_2","check_name":"Ensure logging","file_path":"/main.tf","file_line_range":[5,9],"severity":"LOW"}]},"summary":{"parsing_errors":0}}`
	case "trivy":
		out = `{"Results":[{"Target":"main.tf","Misconfigurations":[{"ID":"AVD-FAKE-1","Title":"Open to the world","Message":"Security group allows 0.0.0.0/0","Severity":"CRITICAL","Status":"FAIL","CauseMetadata":{"StartLine":12}}]}]}`
	}
	return Outcome{Logs: "WMI_STEP scan " + env["WMI_SCANNER"] + "\n", Files: map[string][]byte{"/work/.wmi-out/scan.json": []byte(out)}}
}

// FakePulumi plays the Pulumi CLI: it needs the stack, and Terraform
// variables never reach it. A preview saves an update plan with a created
// bucket with a secret input, a replaced queue, an unchanged resource and
// the stack itself (and leaves a decoy preview Core must not read); an
// apply needs that plan and writes the stack's outputs, one secret.
func FakePulumi(files map[string][]byte, env map[string]string) Outcome {
	if env["WMI_WORKSPACE"] == "" {
		return Outcome{Logs: "error: no stack selected\n", Exit: 12}
	}
	for k := range env {
		if strings.HasPrefix(k, "TF_VAR_") {
			return Outcome{Logs: "error: unexpected Terraform variable " + k + "\n", Exit: 12}
		}
	}
	if env["WMI_MODE"] == "apply" {
		if !strings.Contains(string(files["work/.wmi-in/plan.bin"]), `"resourcePlans"`) {
			return Outcome{Logs: "WMI_STEP apply\nerror: no update plan\n", Exit: 14}
		}
		outputs := `{"url":"https://bucket.example.com","token":"[secret]"}`
		return Outcome{Logs: "WMI_STEP apply\nUpdating (" + env["WMI_WORKSPACE"] + ")\nResources: + 1 created\nWMI_APPLY_DONE\n",
			Files: map[string][]byte{"/work/.wmi-out/outputs.json": []byte(outputs)}}
	}
	urn := "urn:pulumi:" + env["WMI_WORKSPACE"] + "::site::"
	secret := map[string]any{"4dabf18193072939515e22adb298388d": "1b47061264138c4ac30d75fd1eb44270", "ciphertext": "c2VjcmV0"}
	plan, _ := json.Marshal(map[string]any{"manifest": map[string]any{}, "resourcePlans": map[string]any{
		urn + "pulumi:pulumi:Stack::site-" + env["WMI_WORKSPACE"]: map[string]any{"steps": []string{"same"}},
		urn + "aws:s3/bucket:Bucket::assets": map[string]any{"steps": []string{"create"}, "goal": map[string]any{"type": "aws:s3/bucket:Bucket", "name": "assets",
			"provider":  urn + "pulumi:providers:aws::default::1",
			"inputDiff": map[string]any{"adds": map[string]any{"bucket": "assets", "secretKey": secret, "note": "key " + env["PULUMI_CONFIG_PASSPHRASE"]}}}},
		urn + "aws:sqs/queue:Queue::jobs": map[string]any{"steps": []string{"create-replacement", "replace", "delete-replaced"},
			"goal": map[string]any{"type": "aws:sqs/queue:Queue", "name": "jobs", "inputDiff": map[string]any{"updates": map[string]any{"fifo": true}}}},
		urn + "aws:iam/role:Role::app": map[string]any{"steps": []string{"same"}},
	}})
	// What the program could print beside the plan: Core never reads it.
	decoy := []byte(`{"steps":[],"changeSummary":{}}`)
	return Outcome{Logs: "WMI_STEP preview\nPreviewing update (" + env["WMI_WORKSPACE"] + ")\nWMI_PLAN_EXIT 0\n", Files: map[string][]byte{
		"/work/.wmi-out/plan.bin":  plan,
		"/work/.wmi-out/plan.json": decoy,
	}}
}
