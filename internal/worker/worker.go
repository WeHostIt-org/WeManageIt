// Package worker is the WeManageIt worker: it connects to Core over HTTPS
// with a worker group's token, runs the Action executions Core assigns to
// its tags natively on this host, and sends their output and results back.
package worker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/servicelogs"
	"wemanageit/internal/modules/workers"
	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
	"wemanageit/internal/version"
)

// Options configure a worker.
type Options struct {
	// URL is Core's address; Token is the worker group's token.
	URL, Token string
	// Name identifies the worker in its group (default: the host name).
	Name string
	// Dir holds executions' files while they run (default: the system's
	// temporary directory).
	Dir string
	// Insecure skips TLS verification, for testing only.
	Insecure bool
	// CAFile adds a certificate authority for Core's HTTPS, such as Core's own
	// (Settings → HTTPS → Download authority).
	CAFile string
	// Heartbeat is how often the worker reports in (default 10 seconds).
	Heartbeat time.Duration
	// Poll is how often an idle worker asks for work (default 1 second).
	Poll time.Duration
	// SecretFile keeps the worker's own secret, which Core issues at its
	// first heartbeat and requires from then on (default: WMI_WORKER_SECRET_FILE,
	// else worker-<name>-<core>.secret in the user's configuration
	// directory, else in Dir).
	SecretFile string
	// Sandbox, when set, is the process sandbox every execution runs in
	// unless its package brings its own: the bundled runner sets it
	// (--sandbox process), so no script runs unsandboxed there. Without
	// working process sandboxes such a worker runs nothing.
	Sandbox *sandbox.Profile
	Log     io.Writer
}

// RunnerSandbox is the bundled runner's sandbox (--sandbox process): a
// process sandbox with outbound network, the run's directory and the
// system's programs read-only.
func RunnerSandbox() *sandbox.Profile {
	p := sandbox.Profile{Mode: "process", Network: "full"}
	_ = p.Normalize()
	return &p
}

// Worker runs executions for Core.
type Worker struct {
	o      Options
	client *http.Client
	logger *log.Logger
	mu     sync.Mutex
	config workers.Config
	// running counts executions in progress.
	running int
	lines   []servicelogs.Line
	// secret is the worker's own secret from Core (see Options.SecretFile).
	secret string
}

// defaultSecretFile is where a worker keeps its own secret when no file is
// given: one file per worker name and Core address.
func defaultSecretFile(o Options) string {
	if f := os.Getenv("WMI_WORKER_SECRET_FILE"); f != "" {
		return f
	}
	sum := sha256.Sum256([]byte(o.URL))
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, o.Name)
	file := "worker-" + strings.Trim(safe, ".") + "-" + hex.EncodeToString(sum[:4]) + ".secret"
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "wemanageit", file)
	}
	base := o.Dir
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, file)
}

// loadSecret reads the worker's kept secret; none when the file is missing.
func loadSecret(file string) (string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

// saveSecret keeps the worker's secret readable only by its user.
func saveSecret(file, secret string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(secret+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// New prepares a worker.
func New(o Options) *Worker {
	if o.Name == "" {
		o.Name, _ = os.Hostname()
	}
	if o.Heartbeat == 0 {
		o.Heartbeat = 10 * time.Second
	}
	if o.Poll == 0 {
		o.Poll = time.Second
	}
	if o.Log == nil {
		o.Log = os.Stderr
	}
	o.URL = strings.TrimRight(o.URL, "/")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	var caErr error
	if o.CAFile != "" {
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		pem, err := os.ReadFile(o.CAFile)
		if err == nil && !pool.AppendCertsFromPEM(pem) {
			err = errors.New("no certificates in it")
		}
		if err != nil {
			caErr = err
		} else {
			transport.TLSClientConfig.RootCAs = pool
		}
	}
	if o.Insecure {
		transport.TLSClientConfig.InsecureSkipVerify = true // #nosec G402 -- --insecure, announced below and to Core
	}
	w := &Worker{o: o, client: &http.Client{Transport: transport, Timeout: 60 * time.Second}}
	w.logger = log.New(io.MultiWriter(o.Log, lineWriter{w}), "", log.LstdFlags)
	// Insecure settings are never silent: they go to the log and to Core.
	if caErr != nil {
		w.logger.Printf("warning: could not read the CA file %s (%v); using the system's authorities", o.CAFile, caErr)
	}
	if w.o.SecretFile == "" {
		w.o.SecretFile = defaultSecretFile(o)
	}
	if secret, err := loadSecret(w.o.SecretFile); err != nil {
		w.logger.Printf("warning: could not read the worker's secret from %s (%v)", w.o.SecretFile, err)
	} else {
		w.secret = secret
	}
	if o.Insecure {
		w.logger.Printf("warning: --insecure turns TLS verification off; anyone on the network path can impersonate Core. Use --ca-file instead")
	}
	if u, err := url.Parse(o.URL); err == nil && u.Scheme == "http" {
		if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			w.logger.Printf("warning: %s is plain HTTP, so the worker's token and jobs travel unencrypted; use Core's https:// address", o.URL)
		}
	}
	return w
}

// lineWriter keeps the worker's log lines to send to Core.
type lineWriter struct{ w *Worker }

func (l lineWriter) Write(p []byte) (int, error) {
	l.w.mu.Lock()
	defer l.w.mu.Unlock()
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if len(line) > 20 && line[4] == '/' {
			line = line[20:]
		}
		if len(l.w.lines) < 5000 {
			l.w.lines = append(l.w.lines, servicelogs.Line{At: time.Now(), Message: line})
		}
	}
	return len(p), nil
}

func (w *Worker) call(ctx context.Context, path string, in, out any) (int, error) {
	raw, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, "POST", w.o.URL+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+w.o.Token)
	w.mu.Lock()
	secret := w.secret
	w.mu.Unlock()
	if secret != "" {
		req.Header.Set(workers.SecretHeader, secret)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "wemanageit-worker/"+version.Version)
	res, err := w.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if res.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(body, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return res.StatusCode, errors.New(e.Error)
	}
	if out != nil && res.StatusCode != http.StatusNoContent {
		if err = json.Unmarshal(body, out); err != nil {
			return res.StatusCode, err
		}
	}
	return res.StatusCode, nil
}

// runtimes lists the interpreters this host has, for Core's records.
func runtimes() []string {
	out := []string{}
	for id, names := range map[string][]string{
		"deno": {"deno"}, "node": {"node"}, "bun": {"bun"}, "python": {"python3", "python", "py"}, "bash": {"bash"},
		"powershell": {"pwsh", "powershell"}, "php": {"php"}, "ruby": {"ruby"}, "go": {"go"},
		"sh": {"sh"}, "perl": {"perl"}, "lua": {"lua", "lua5.4"},
	} {
		for _, n := range names {
			if has(n) {
				out = append(out, id)
				break
			}
		}
	}
	return out
}

var (
	aliasMu sync.Mutex
	aliases = map[string]bool{}
)

// has reports whether this host can run the program name. On Windows, an
// App Execution Alias in WindowsApps may be the Store's stub that only
// offers to install Python: it is tried once and remembered.
func has(name string) bool {
	path, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	if runtime.GOOS != "windows" || !strings.Contains(strings.ToLower(path), `\windowsapps\`) {
		return true
	}
	aliasMu.Lock()
	defer aliasMu.Unlock()
	if ok, seen := aliases[path]; seen {
		return ok
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ok := exec.CommandContext(ctx, path, "--version").Run() == nil
	aliases[path] = ok
	return ok
}

// heartbeat reports in and refreshes the group's configuration.
func (w *Worker) heartbeat(ctx context.Context) error {
	host, _ := os.Hostname()
	w.mu.Lock()
	running := w.running
	w.mu.Unlock()
	var c workers.Config
	if _, err := w.call(ctx, "/worker-api/heartbeat", workers.Hello{Name: w.o.Name, Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Version: version.Version, Runtimes: runtimes(), Running: running}, &c); err != nil {
		return err
	}
	if c.WorkerSecret != "" {
		// Core issues the secret once; keep it before anything else.
		if err := saveSecret(w.o.SecretFile, c.WorkerSecret); err != nil {
			w.logger.Printf("warning: could not keep the worker's secret in %s (%v); after a restart, issue a new group token to register again", w.o.SecretFile, err)
		}
	}
	w.mu.Lock()
	if c.WorkerSecret != "" {
		w.secret = c.WorkerSecret
		c.WorkerSecret = ""
	}
	w.config = c
	w.mu.Unlock()
	return nil
}

// Run works until ctx ends: it reports in, runs the init script once and
// the periodic script on schedule, and runs executions up to the group's
// concurrency. It waits for running executions before returning.
func (w *Worker) Run(ctx context.Context) error {
	for {
		err := w.heartbeat(ctx)
		if err == nil {
			break
		}
		w.logger.Printf("Could not reach Core: %v; retrying", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	w.logger.Printf("Worker %s in group %s for tags %q (%d at once)", w.o.Name, w.config.Group, w.config.Tags, w.config.Concurrency)
	// Init and periodic scripts run unsandboxed, so a worker that sandboxes
	// every run (the bundled runner) skips them.
	if w.o.Sandbox != nil && (w.config.InitScript != "" || w.config.PeriodicScript != "") {
		w.logger.Printf("This worker sandboxes every run, so it skips its group's init and periodic scripts")
	} else if w.config.InitScript != "" {
		w.script(ctx, "init", w.config.InitScript)
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	beat := time.NewTicker(w.o.Heartbeat)
	defer beat.Stop()
	poll := time.NewTicker(w.o.Poll)
	defer poll.Stop()
	lastPeriodic := time.Now()
	for {
		select {
		case <-ctx.Done():
			w.flushLogs(context.Background())
			return nil
		case <-beat.C:
			if err := w.heartbeat(ctx); err != nil {
				w.logger.Printf("Heartbeat failed: %v", err)
			}
			w.flushLogs(ctx)
			w.mu.Lock()
			c := w.config
			w.mu.Unlock()
			if w.o.Sandbox == nil && c.PeriodicScript != "" && c.PeriodicMinutes > 0 && time.Since(lastPeriodic) >= time.Duration(c.PeriodicMinutes)*time.Minute {
				lastPeriodic = time.Now()
				go w.script(ctx, "periodic", c.PeriodicScript)
			}
		case <-poll.C:
			for {
				w.mu.Lock()
				free := !w.config.Paused && w.running < w.config.Concurrency
				w.mu.Unlock()
				if !free {
					break
				}
				var a workers.Assignment
				status, err := w.call(ctx, "/worker-api/claim", workers.ClaimInput{WorkerID: w.config.WorkerID}, &a)
				if err != nil {
					if ctx.Err() == nil {
						w.logger.Printf("Claiming work failed: %v", err)
					}
					break
				}
				if status == http.StatusNoContent {
					break
				}
				w.mu.Lock()
				w.running++
				w.mu.Unlock()
				wg.Add(1)
				go func() {
					defer wg.Done()
					w.execute(ctx, a)
					w.mu.Lock()
					w.running--
					w.mu.Unlock()
				}()
			}
		}
	}
}

func (w *Worker) flushLogs(ctx context.Context) {
	w.mu.Lock()
	lines := w.lines
	w.lines = nil
	id := w.config.WorkerID
	w.mu.Unlock()
	if len(lines) == 0 || id == "" {
		return
	}
	_, _ = w.call(ctx, "/worker-api/logs", workers.LogsInput{WorkerID: id, Lines: lines}, nil)
}

// shell returns how this host runs a script: sh, or PowerShell on Windows.
func shell(script string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		name := "pwsh"
		if _, err := exec.LookPath(name); err != nil {
			name = "powershell"
		}
		return exec.Command(name, "-NoLogo", "-NonInteractive", "-Command", script)
	}
	return exec.Command("sh", "-c", script)
}

// script runs the init or periodic script and sends its output to Core.
func (w *Worker) script(ctx context.Context, kind, script string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cmd := shell(script)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	go func() {
		<-ctx.Done()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()
	err := cmd.Run()
	status := "succeeded"
	if err != nil {
		status = "failed: " + err.Error()
	}
	lines := []servicelogs.Line{}
	for _, l := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		if l != "" {
			lines = append(lines, servicelogs.Line{At: time.Now(), Message: kind + " script: " + l})
		}
	}
	lines = append(lines, servicelogs.Line{At: time.Now(), Message: fmt.Sprintf("The %s script %s", kind, status)})
	_, _ = w.call(context.WithoutCancel(ctx), "/worker-api/logs", workers.LogsInput{WorkerID: w.config.WorkerID, Lines: lines, Kind: kind}, nil)
}

// alternatives are interpreters to try when a command's is missing.
var alternatives = map[string][]string{"python": {"python3", "py"}, "python3": {"python", "py"}, "pwsh": {"powershell"}, "lua": {"lua5.4"}}

// output collects an execution's output for Core.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// execute runs one assignment natively and reports it.
func (w *Worker) execute(ctx context.Context, a workers.Assignment) {
	out := &output{}
	fmt.Fprintf(out, "Execution started on worker %s (%s/%s).\n", w.o.Name, runtime.GOOS, runtime.GOARCH)
	succeeded, result, flow, peak := w.run(ctx, a.Package, a.JobID, out)
	finish := workers.FinishInput{WorkerID: w.config.WorkerID, Succeeded: succeeded, Output: out.String(), PeakMemory: peak}
	if json.Valid(result) {
		finish.Result = result
	}
	if json.Valid(flow) {
		finish.Workflow = flow
	}
	for attempt := 0; attempt < 5; attempt++ {
		if _, err := w.call(context.WithoutCancel(ctx), "/worker-api/jobs/"+a.JobID+"/finish", finish, nil); err == nil {
			return
		} else if attempt == 4 {
			w.logger.Printf("Could not report execution %s: %v", a.JobID, err)
		}
		time.Sleep(2 * time.Second)
	}
}

// inside resolves a package file's slash-separated name under dir; it
// refuses absolute names, volume names and any that leave dir.
func inside(dir, name string) (string, bool) {
	local := filepath.FromSlash(name)
	if name == "" || filepath.IsAbs(local) || filepath.VolumeName(local) != "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return "", false
	}
	full := filepath.Join(dir, local)
	rel, err := filepath.Rel(dir, full)
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return full, true
}

func (w *Worker) run(ctx context.Context, p actions.Package, job string, out *output) (bool, []byte, []byte, int64) {
	base := w.o.Dir
	if base == "" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "wmi-worker-")
	if err != nil {
		fmt.Fprintln(out, err)
		return false, nil, nil, 0
	}
	defer os.RemoveAll(dir)
	slash := filepath.ToSlash(dir)
	for _, name := range p.Templates {
		if body, ok := p.Files[name]; ok {
			p.Files[name] = bytes.ReplaceAll(body, []byte("{dir}"), []byte(slash))
		}
	}
	for name, body := range p.Files {
		full, ok := inside(dir, name)
		if !ok {
			fmt.Fprintf(out, "Refusing package file %q outside the execution's directory\n", name)
			return false, nil, nil, 0
		}
		_ = os.MkdirAll(filepath.Dir(full), 0o700)
		if err := os.WriteFile(full, body, 0o600); err != nil {
			fmt.Fprintln(out, err)
			return false, nil, nil, 0
		}
	}
	command, prof := p.Command, p.Sandbox
	if prof != nil {
		command = p.SandboxedCommand
	} else if w.o.Sandbox != nil {
		// This worker sandboxes every run (the bundled runner).
		own := *w.o.Sandbox
		prof = &own
	}
	if prof != nil {
		if err := sandbox.Available(); err != nil {
			fmt.Fprintln(out, "This Action must run in a process sandbox. "+err.Error()+".")
			return false, nil, nil, 0
		}
	}
	if len(command) == 0 {
		fmt.Fprintln(out, "Nothing to run")
		return false, nil, nil, 0
	}
	args := make([]string, len(command))
	for i, c := range command {
		args[i] = strings.ReplaceAll(c, "{dir}", slash)
	}
	name := args[0]
	if !has(name) {
		for _, alt := range alternatives[name] {
			if has(alt) {
				name = alt
				break
			}
		}
	}
	if !has(name) {
		fmt.Fprintf(out, "This worker has no %s. Install it on the worker (or in its image), or route the Action to another tag.\n", args[0])
		return false, nil, nil, 0
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if p.TimeoutSeconds > 0 {
		runCtx, cancel = context.WithTimeout(runCtx, time.Duration(p.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	own := make([]string, 0, len(p.Env))
	for _, e := range p.Env {
		own = append(own, strings.ReplaceAll(e, "{dir}", slash))
	}
	env := append(os.Environ(), own...)
	if prof != nil {
		// The interpreter's directory is visible read-only; nothing from
		// the worker's environment but PATH and the locale goes in.
		resolved, err := exec.LookPath(name)
		if err == nil {
			resolved, err = filepath.Abs(resolved)
		}
		if err != nil {
			fmt.Fprintln(out, err)
			return false, nil, nil, 0
		}
		wrapped := sandbox.Wrap(*prof, dir, map[string]bool{filepath.Dir(resolved): false}, append([]string{resolved}, args[1:]...), filepath.Base(name) != "deno")
		name, args = wrapped[0], wrapped
		env = sandbox.Env(os.Environ(), dir, own)
		fmt.Fprintln(out, prof.Describe())
	}
	cmd := exec.CommandContext(runCtx, name, args[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	platform.IsolateCommand(cmd)
	fmt.Fprintf(out, "Running Action %q with %s\n", p.Name, name)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(out, err)
		return false, nil, nil, 0
	}
	peak := platform.TrackMemory(cmd)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var waitErr error
wait:
	for {
		select {
		case waitErr = <-done:
			break wait
		case <-tick.C:
			var resp struct{ Cancel bool }
			if _, err := w.call(ctx, "/worker-api/jobs/"+job+"/output", workers.OutputInput{WorkerID: w.config.WorkerID, Output: out.String()}, &resp); err == nil && resp.Cancel {
				fmt.Fprintln(out, "Stopping: cancellation requested.")
				cancel()
			}
		}
	}
	var result, flow []byte
	if f, ok := inside(dir, p.Result); ok {
		result, _ = os.ReadFile(f)
	}
	if f, ok := inside(dir, p.Workflow); ok && p.Workflow != "" {
		flow, _ = os.ReadFile(f)
	}
	if waitErr != nil {
		var exit *exec.ExitError
		if errors.As(waitErr, &exit) {
			fmt.Fprintf(out, "Action exited with status %d\n", exit.ExitCode())
		} else {
			fmt.Fprintln(out, waitErr)
		}
	}
	return waitErr == nil, result, flow, peak()
}
