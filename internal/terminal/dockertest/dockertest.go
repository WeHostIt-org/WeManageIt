// Package dockertest is a fake Docker engine for terminal tests. Exec
// sessions use Docker's real upgrade handshake and run a local sh on pipes
// (no TTY, so input is not echoed).
package dockertest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

type Engine struct {
	*httptest.Server
	Shell   string
	mu      sync.Mutex
	execs   map[string]*Exec
	nextID  int
	Resizes []string
	// PullAuth records the X-Registry-Auth header of each image pull.
	PullAuth []string
	// Requests records every request path, so tests can tell live calls apart.
	Requests []string
}

type Exec struct {
	Container string
	Cmd       []string
	Env       []string
	Running   bool
	ExitCode  int
}

// New starts a fake engine. It skips the test when no sh is available.
func New(t testing.TB) *Engine {
	t.Helper()
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh required for the fake Docker exec")
	}
	e := &Engine{Shell: shell, execs: map[string]*Exec{}}
	e.Server = httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.Close)
	return e
}

// Exec returns a copy of an exec instance's recorded state.
func (e *Engine) Exec(id string) Exec {
	e.mu.Lock()
	defer e.mu.Unlock()
	if x := e.execs[id]; x != nil {
		return *x
	}
	return Exec{}
}

// Last returns the most recently created exec instance.
func (e *Engine) Last() Exec {
	e.mu.Lock()
	defer e.mu.Unlock()
	return *e.execs[fmt.Sprint(e.nextID)]
}

func (e *Engine) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	e.mu.Lock()
	e.Requests = append(e.Requests, r.Method+" "+r.URL.Path)
	e.mu.Unlock()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/version" || strings.HasSuffix(r.URL.Path, "/version"):
		fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
	case strings.HasSuffix(r.URL.Path, "/info"):
		fmt.Fprint(w, `{"Name":"fixture","ServerVersion":"27.1","OperatingSystem":"Linux fixture","NCPU":2,"MemTotal":4294967296,"Containers":1,"ContainersRunning":1}`)
	case strings.HasSuffix(r.URL.Path, "/containers/json"):
		fmt.Fprint(w, `[{"Id":"abc123","Names":["/web"],"Image":"nginx:alpine","State":"running","Status":"Up","Ports":[],"Labels":{}}]`)
	case strings.HasSuffix(r.URL.Path, "/images/json"):
		fmt.Fprint(w, `[]`)
	case strings.HasSuffix(r.URL.Path, "/images/create") && r.Method == "POST":
		e.mu.Lock()
		e.PullAuth = append(e.PullAuth, r.Header.Get("X-Registry-Auth"))
		e.mu.Unlock()
		fmt.Fprintln(w, `{"status":"Downloaded newer image"}`)
	case len(parts) == 3 && parts[0] == "containers" && parts[2] == "exec" && r.Method == "POST":
		if parts[1] == "missing" {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"message":"No such container: missing"}`)
			return
		}
		var in struct {
			Cmd, Env []string
			Tty      bool
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		e.mu.Lock()
		e.nextID++
		id := fmt.Sprint(e.nextID)
		e.execs[id] = &Exec{Container: parts[1], Cmd: in.Cmd, Env: in.Env}
		e.mu.Unlock()
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":%q}`, id)
	case len(parts) == 3 && parts[0] == "exec" && parts[2] == "resize":
		e.mu.Lock()
		e.Resizes = append(e.Resizes, r.URL.Query().Get("w")+"x"+r.URL.Query().Get("h"))
		e.mu.Unlock()
		w.WriteHeader(200)
	case len(parts) == 3 && parts[0] == "exec" && parts[2] == "json":
		x := e.Exec(parts[1])
		json.NewEncoder(w).Encode(map[string]any{"Running": x.Running, "ExitCode": x.ExitCode})
	case len(parts) == 3 && parts[0] == "exec" && parts[2] == "start":
		e.start(w, r, parts[1])
	default:
		w.WriteHeader(404)
		fmt.Fprint(w, `{"message":"not found"}`)
	}
}

func (e *Engine) start(w http.ResponseWriter, r *http.Request, id string) {
	if r.Header.Get("Upgrade") != "tcp" {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"message":"upgrade required"}`)
		return
	}
	io.Copy(io.Discard, r.Body) // the start options precede the stream
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	fmt.Fprint(rw, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
	rw.Flush()
	e.mu.Lock()
	x := e.execs[id]
	x.Running = true
	e.mu.Unlock()
	cmd := exec.Command(e.Shell)
	stdin, _ := cmd.StdinPipe()
	out := &flusher{w: rw}
	cmd.Stdout, cmd.Stderr = out, out
	code := 0
	err = cmd.Start()
	if err == nil {
		// Not cmd.Stdin: Wait would block on the copy until the client hangs up.
		// A closed attachment hangs up the shell, as a TTY hangup would.
		go func() { io.Copy(stdin, rw); stdin.Close() }()
		err = cmd.Wait()
	}
	if err != nil {
		code = -1
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		}
	}
	e.mu.Lock()
	x.Running, x.ExitCode = false, code
	e.mu.Unlock()
}

type flusher struct {
	mu sync.Mutex
	w  *bufio.ReadWriter
}

func (f *flusher) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.w.Write(p)
	if err == nil {
		err = f.w.Flush()
	}
	return n, err
}

// Seen returns the requests made so far.
func (e *Engine) Seen() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.Requests...)
}
