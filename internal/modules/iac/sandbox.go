package iac

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/containers"
)

// containerSpec is one run's container.
type containerSpec struct {
	RunID     string
	Image     string
	Network   string
	ProxyURL  string
	CPUs      float64
	MemoryMB  int
	DiskMB    int
	Pids      int
	DiskQuota bool
	// Untrusted plans are refused where disk use can be neither limited
	// nor watched.
	Untrusted bool
	Timeout   time.Duration
	// Source is the prepared repository archive (prepareSource); Files is
	// Core's script, CLI configuration and environment (runFiles).
	Source io.Reader
	Files  []byte
	// ReadPlan reads the plan's JSON as it streams out of the container.
	ReadPlan func(io.Reader) error
	// Apply runs the saved plan file; ReadBack are the files read back
	// after it ends, applied or failed partway (missing ones are skipped).
	Apply    bool
	ReadBack []string
	// Cost reads the plan's cost estimate back, when there is one.
	Cost bool
	// Step is "" (one container: an Ansible check), "plan" (the plan
	// file only: its JSON is never taken from where repository code ran)
	// or "show" (a fresh container that turns the sealed plan file into
	// JSON and the cost estimate, running no repository code) or "scan"
	// (a configuration scan by Scanner: only its findings come back, as
	// Files["scan"]).
	Step    string
	Scanner string
}

// runLabel marks a run's container with the run's ID, so containers are
// found and removed by it.
const runLabel = "wemanageit.iac-run"

// containerResult is what a finished run left: the plan file (its JSON
// went to ReadPlan), or an apply's files. Started says the container
// started, Exited that its exit status was read: an apply that started and
// was not seen to exit may have changed anything.
type containerResult struct {
	Plan     []byte
	Files    map[string][]byte
	Started  bool
	Exited   bool
	ExitCode int
	// ReadErrors are why files to read back could not be read.
	ReadErrors map[string]error
	// Cost is the plan's cost estimate; CostNote why there is none.
	Cost     *CostEstimate
	CostNote string
}

// errNoFile is a file a run did not leave.
var errNoFile = errors.New("no such file")

// maxStateFile bounds a state file read back or uploaded.
const maxStateFile = 32 << 20

// Bounds of what Core reads back from a run.
const (
	maxPlanFile = 32 << 20
	maxPlanJSON = 64 << 20
)

// containerConfig is the run's container: Core's script as the
// entrypoint, as nobody, with no host mounts or devices, every capability
// dropped, no privilege escalation, limits on memory, CPU, processes,
// file size and open files, a private /tmp, and the environment's network
// (none unless one is chosen). It names no secret: those travel in
// /wmi/env.
func containerConfig(s containerSpec) map[string]any {
	disk := int64(s.DiskMB) << 20
	host := map[string]any{
		"Init":           true,
		"Privileged":     false,
		"CapDrop":        []string{"ALL"},
		"CapAdd":         []string{},
		"SecurityOpt":    []string{"no-new-privileges"},
		"NetworkMode":    s.Network,
		"Memory":         int64(s.MemoryMB) << 20,
		"MemorySwap":     int64(s.MemoryMB) << 20,
		"NanoCpus":       int64(s.CPUs * 1e9),
		"PidsLimit":      s.Pids,
		"Mounts":         []any{},
		"Binds":          []string{},
		"Devices":        []any{},
		"IpcMode":        "private",
		"ReadonlyRootfs": false,
		"RestartPolicy":  map[string]any{"Name": "no"},
		"AutoRemove":     false,
		"Tmpfs":          map[string]string{"/tmp": "rw,nosuid,nodev,noexec,size=256m", "/var/tmp": "rw,nosuid,nodev,noexec,size=16m"},
		"Ulimits": []map[string]any{
			{"Name": "fsize", "Soft": disk, "Hard": disk},
			{"Name": "nofile", "Soft": 4096, "Hard": 4096},
			{"Name": "core", "Soft": 0, "Hard": 0},
		},
		"LogConfig": map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "20m", "max-file": "1"}},
	}
	if s.DiskQuota {
		host["StorageOpt"] = map[string]string{"size": fmt.Sprintf("%dM", s.DiskMB)}
	}
	env := []string{"HOME=/tmp/home", "TF_IN_AUTOMATION=1", "TF_INPUT=0", "CHECKPOINT_DISABLE=1", "TF_CLI_CONFIG_FILE=/wmi/cli.tfrc", "TF_DATA_DIR=/work/.wmi-data"}
	if s.ProxyURL != "" {
		env = append(env, "HTTPS_PROXY="+s.ProxyURL, "HTTP_PROXY="+s.ProxyURL, "https_proxy="+s.ProxyURL, "http_proxy="+s.ProxyURL)
	}
	return map[string]any{
		"Image":           s.Image,
		"User":            fmt.Sprintf("%d:%d", RunUID, RunUID),
		"WorkingDir":      "/work",
		"Entrypoint":      []string{"/bin/sh"},
		"Cmd":             []string{"/wmi/run.sh"},
		"Env":             env,
		"Labels":          map[string]string{runLabel: s.RunID},
		"NetworkDisabled": s.Network == "none",
		"AttachStdin":     false,
		"OpenStdin":       false,
		"Tty":             false,
		"StopTimeout":     10,
		"HostConfig":      host,
	}
}

// engineRequest sends a raw request to the engine, for bodies and
// streams Call does not handle.
func engineRequest(ctx context.Context, e *containers.Engine, client *http.Client, method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, e.Base+e.Prefix+path, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		defer res.Body.Close()
		var msg struct {
			Message string `json:"message"`
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		_ = json.Unmarshal(b, &msg)
		if msg.Message == "" {
			msg.Message = http.StatusText(res.StatusCode)
		}
		return nil, &containers.EngineError{Status: res.StatusCode, Message: msg.Message}
	}
	return res, nil
}

// checkNetwork makes sure a chosen network exists on the runner and is not
// the host's, and says when it has outside access.
func checkNetwork(ctx context.Context, e *containers.Engine, name string, out io.Writer) error {
	if name == "none" {
		fmt.Fprintln(out, "The plan runs with no network: providers and modules must come from the commit.")
		return nil
	}
	b, err := e.Call(ctx, "GET", "/networks/"+url.PathEscape(name), nil)
	if err != nil {
		return fmt.Errorf("The network %s is not on the runner", name)
	}
	var n struct {
		Driver   string
		Internal bool
		Labels   map[string]string
	}
	if json.Unmarshal(b, &n) != nil {
		return errors.New("Docker did not describe the network")
	}
	if n.Driver == "host" || n.Driver == "null" {
		return fmt.Errorf("The network %s is the host's; choose another", name)
	}
	for _, l := range stackLabels {
		if _, ok := n.Labels[l]; ok {
			return fmt.Errorf("The network %s belongs to a stack or Compose project; plans never join one", name)
		}
	}
	if n.Internal {
		fmt.Fprintf(out, "The plan runs on the internal network %s.\n", name)
	} else {
		fmt.Fprintf(out, "The plan runs on %s, which reaches outside the runner. Its firewall decides what the plan can reach.\n", name)
	}
	return nil
}

// runContainer runs one plan: pull the pinned image if the runner lacks
// it, create the container, copy the source and Core's files in, start
// it, stream its output, wait within the time limit, read the plan back
// and remove the container whatever happens. created is told the
// container's ID as soon as it exists, removed once it is gone.
//
// An apply's files (ReadBack) are read back on every path once it has
// started: after it ends, and after it is stopped (time limit, cancel,
// lost output), from the stopped container, before it is removed.
func runContainer(ctx context.Context, e *containers.Engine, pull func(context.Context, string, io.Writer) error, s containerSpec, created, removed func(string), out io.Writer) (res containerResult, runErr error) {
	stream := *e.HTTP
	stream.Timeout = 0
	if _, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(s.Image)+"/json", nil); err != nil {
		var engineErr *containers.EngineError
		if !errors.As(err, &engineErr) || engineErr.Status != 404 || pull == nil {
			return res, err
		}
		fmt.Fprintf(out, "Pulling %s.\n", s.Image)
		if err = pull(ctx, s.Image, out); err != nil {
			return res, fmt.Errorf("Could not pull the runner image: %w", err)
		}
	}
	if err := checkNetwork(ctx, e, s.Network, out); err != nil {
		return res, err
	}
	b, err := e.Call(ctx, "POST", "/containers/create?name="+url.QueryEscape("wmi-iac-"+shortID(s.RunID)+map[bool]string{true: "-show"}[s.Step == "show"]+map[bool]string{true: "-scan-" + s.Scanner}[s.Step == "scan"]), containerConfig(s))
	if err != nil {
		return res, fmt.Errorf("Could not create the run's container: %w", err)
	}
	var c struct{ ID string }
	if err = json.Unmarshal(b, &c); err != nil || c.ID == "" {
		return res, errors.New("Docker did not return the container")
	}
	if created != nil {
		created(c.ID)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := e.Call(cleanup, "DELETE", "/containers/"+c.ID+"?force=true&v=true", nil); err == nil || isMissing(err) {
			if removed != nil {
				removed(c.ID)
			}
		}
	}()
	for _, part := range []io.Reader{s.Source, strings.NewReader(string(s.Files))} {
		r, err := engineRequest(ctx, e, &stream, "PUT", "/containers/"+c.ID+"/archive?path=%2F&copyUIDGID=true", "application/x-tar", part)
		if err != nil {
			return res, fmt.Errorf("Could not copy the source into the container: %w", err)
		}
		r.Body.Close()
	}
	// From here on an apply may change things: the start request may have
	// reached the runner even when its answer did not.
	res.Started = true
	if s.Apply {
		defer func() {
			if res.Files == nil {
				res.Files, res.ReadErrors = readBack(e, &stream, c.ID, s.ReadBack, !res.Exited)
			}
		}()
	}
	if _, err = e.Call(ctx, "POST", "/containers/"+c.ID+"/start", nil); err != nil {
		return res, fmt.Errorf("Could not start the container: %w", err)
	}
	limited, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	// Disk: watched on the writable layer whether or not the runner has
	// quotas, and the run is stopped past its limit.
	// It warns in the output while the log is streamed, and the masking
	// writer takes one write at a time.
	out = &lockedWriter{w: out}
	watchCtx, stopWatch := context.WithCancel(limited)
	diskErr := make(chan error, 1)
	go func() { diskErr <- watchDisk(watchCtx, e, c.ID, s, out, cancel) }()
	defer stopWatch()
	logs, err := engineRequest(limited, e, &stream, "GET", "/containers/"+c.ID+"/logs?follow=true&stdout=true&stderr=true", "", nil)
	if err == nil {
		err = streamLogs(logs.Body, out)
		logs.Body.Close()
	}
	if limited.Err() != nil {
		stop, done := context.WithTimeout(context.Background(), 15*time.Second)
		_, _ = e.Call(stop, "POST", "/containers/"+c.ID+"/kill", nil)
		done()
		stopWatch()
		if werr := <-diskErr; werr != nil {
			return res, werr
		}
		if ctx.Err() != nil {
			return res, errors.New("Run stopped")
		}
		return res, fmt.Errorf("The plan reached its time limit of %s and was stopped", s.Timeout)
	}
	stopWatch()
	if werr := <-diskErr; werr != nil {
		stop, done := context.WithTimeout(context.Background(), 15*time.Second)
		_, _ = e.Call(stop, "POST", "/containers/"+c.ID+"/kill", nil)
		done()
		return res, werr
	}
	if err != nil {
		return res, fmt.Errorf("Output interrupted: %w", err)
	}
	w, err := engineRequest(limited, e, &stream, "POST", "/containers/"+c.ID+"/wait", "", nil)
	if err != nil {
		return res, fmt.Errorf("Could not read the exit status: %w", err)
	}
	var waited struct {
		StatusCode int
		Error      *struct{ Message string }
	}
	err = json.NewDecoder(io.LimitReader(w.Body, 1<<16)).Decode(&waited)
	w.Body.Close()
	switch {
	case err != nil:
		return res, errors.New("Could not read the exit status")
	case waited.Error != nil && waited.Error.Message != "":
		return res, errors.New("Docker: " + waited.Error.Message)
	}
	res.Exited, res.ExitCode = true, waited.StatusCode
	if s.Apply {
		res.Files, res.ReadErrors = readBack(e, &stream, c.ID, s.ReadBack, false)
		if waited.StatusCode != 0 {
			return res, exitError(waited.StatusCode)
		}
		return res, nil
	}
	if waited.StatusCode != 0 {
		return res, exitError(waited.StatusCode)
	}
	if s.Step == "scan" {
		b, err := readFile(ctx, e, &stream, c.ID, "/work/.wmi-out/scan.json", maxScanFile)
		if err != nil {
			return res, err
		}
		res.Files = map[string][]byte{"scan": b}
		return res, nil
	}
	if s.Step != "show" {
		if res.Plan, err = readFile(ctx, e, &stream, c.ID, "/work/.wmi-out/plan.bin", maxPlanFile); err != nil {
			return res, err
		}
	}
	if s.Step == "plan" {
		return res, nil
	}
	plan, err := openFile(ctx, e, &stream, c.ID, "/work/.wmi-out/plan.json", maxPlanJSON)
	if err != nil {
		return res, err
	}
	defer plan.Close()
	if s.ReadPlan != nil {
		if err = s.ReadPlan(plan); err != nil {
			return res, err
		}
	}
	if s.Cost {
		// An estimate that is missing or unreadable never fails the plan.
		b, err := readFile(ctx, e, &stream, c.ID, "/work/.wmi-out/cost.json", maxCostFile)
		if err == nil {
			res.Cost, err = parseCost(b)
		}
		if err != nil {
			res.CostNote = clip(err.Error(), 200)
		}
	}
	return res, nil
}

// readBack reads an apply's files from its container, stopping it first
// when it may still run. A file over the limit is an error, never cut.
func readBack(e *containers.Engine, stream *http.Client, id string, names []string, stop bool) (map[string][]byte, map[string]error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if stop {
		_, _ = e.Call(ctx, "POST", "/containers/"+id+"/kill", nil)
		wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
		if w, err := engineRequest(wctx, e, stream, "POST", "/containers/"+id+"/wait", "", nil); err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(w.Body, 1<<16))
			w.Body.Close()
		}
		wcancel()
	}
	files, errs := map[string][]byte{}, map[string]error{}
	for _, name := range names {
		b, err := readFile(ctx, e, stream, id, name, maxStateFile)
		if err != nil {
			errs[name] = err
			continue
		}
		files[name] = b
	}
	return files, errs
}

// lockedWriter lets goroutines share a writer, one write at a time.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// diskPoll is how often a run's disk use is read.
var diskPoll = 5 * time.Second

// watchDisk reads a running container's writable layer and stops the run
// (stop) once it holds more than the environment's disk limit. Where the
// size cannot be read and the runner has no quota, a trusted plan goes on
// with a warning and an untrusted one is stopped.
func watchDisk(ctx context.Context, e *containers.Engine, id string, s containerSpec, out io.Writer, stop func()) error {
	limit := int64(s.DiskMB) << 20
	warned := false
	for {
		b, err := e.Call(ctx, "GET", "/containers/"+id+"/json?size=true", nil)
		var info struct{ SizeRw *int64 }
		if err == nil {
			err = json.Unmarshal(b, &info)
		}
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil || info.SizeRw == nil:
			if !s.DiskQuota && s.Untrusted {
				stop()
				return errors.New("The runner can neither limit nor report this plan's disk use, so an untrusted plan does not run on it")
			}
			if !warned && !s.DiskQuota {
				fmt.Fprintln(out, "The runner did not report the plan's disk use; only the file size limit applies.")
				warned = true
			}
		case *info.SizeRw > limit:
			stop()
			return fmt.Errorf("The plan used more than its disk limit of %d MB and was stopped", s.DiskMB)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(diskPoll):
		}
	}
}

// exitError says which step of the script failed.
func exitError(code int) error {
	switch code {
	case 3:
		return errors.New("The project folder is not in the commit")
	case 10:
		return errors.New("init failed: see the output (providers must match the lock file)")
	case 11:
		return errors.New("The workspace does not exist in the backend; plans never create one")
	case 12:
		return errors.New("plan failed: see the output")
	case 13:
		return errors.New("Could not read the plan as JSON")
	case 14:
		return errors.New("The apply failed partway: see the output. What it changed is in the state it saved")
	case 16:
		return errors.New("The playbook did not start: Ansible refused its options or could not parse it (see the output); nothing ran")
	case 137:
		return errors.New("The run was stopped: it ran out of memory or was killed")
	}
	return fmt.Errorf("The run exited with status %d", code)
}

// openFile streams one regular file out of a container, up to limit
// bytes.
func openFile(ctx context.Context, e *containers.Engine, client *http.Client, id, name string, limit int64) (io.ReadCloser, error) {
	r, err := engineRequest(ctx, e, client, "GET", "/containers/"+id+"/archive?path="+url.QueryEscape(name), "", nil)
	if err != nil {
		if isMissing(err) {
			return nil, fmt.Errorf("The run left no %s: %w", name[strings.LastIndex(name, "/")+1:], errNoFile)
		}
		return nil, fmt.Errorf("Could not read %s from the run: %w", name[strings.LastIndex(name, "/")+1:], err)
	}
	tr := tar.NewReader(io.LimitReader(r.Body, limit+1<<20))
	h, err := tr.Next()
	switch {
	case err != nil:
		r.Body.Close()
		return nil, fmt.Errorf("The run left no %s", name[strings.LastIndex(name, "/")+1:])
	case h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA:
		r.Body.Close()
		return nil, fmt.Errorf("%s is not a file", name)
	case h.Size > limit:
		r.Body.Close()
		return nil, fmt.Errorf("%s is larger than %d MB", name, limit>>20)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(tr, limit), r.Body}, nil
}

// readFile copies one regular file out of a container, up to limit bytes.
func readFile(ctx context.Context, e *containers.Engine, client *http.Client, id, name string, limit int64) ([]byte, error) {
	r, err := engineRequest(ctx, e, client, "GET", "/containers/"+id+"/archive?path="+url.QueryEscape(name), "", nil)
	if err != nil {
		if isMissing(err) {
			return nil, fmt.Errorf("The run left no %s: %w", name[strings.LastIndex(name, "/")+1:], errNoFile)
		}
		return nil, fmt.Errorf("Could not read %s from the run: %w", name[strings.LastIndex(name, "/")+1:], err)
	}
	defer r.Body.Close()
	tr := tar.NewReader(io.LimitReader(r.Body, limit+1<<20))
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("The run left no %s", name[strings.LastIndex(name, "/")+1:])
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			// A link or folder in place of the file is never followed.
			return nil, fmt.Errorf("%s is not a file", name)
		}
		if h.Size > limit {
			return nil, fmt.Errorf("%s is larger than %d MB", name, limit>>20)
		}
		return io.ReadAll(io.LimitReader(tr, limit))
	}
}

// streamLogs copies a container's multiplexed stdout and stderr to out
// whole lines at a time, each stream on its own: a value split across
// frames, or with the other stream's frames between its parts, reaches
// the masking writer whole.
func streamLogs(r io.Reader, out io.Writer) error {
	header := make([]byte, 8)
	var pending [3]bytes.Buffer
	flush := func(b *bytes.Buffer, all bool) error {
		for {
			i := bytes.IndexByte(b.Bytes(), '\n')
			if i < 0 {
				if all || b.Len() >= maxLogLine {
					_, err := out.Write(b.Next(b.Len()))
					return err
				}
				return nil
			}
			if _, err := out.Write(b.Next(i + 1)); err != nil {
				return err
			}
		}
	}
	end := func() error {
		for i := range pending {
			if err := flush(&pending[i], true); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return end()
			}
			return err
		}
		if header[0] > 2 || header[1] != 0 {
			// Not multiplexed: plain output.
			if err := end(); err != nil {
				return err
			}
			if _, err := out.Write(header); err != nil {
				return err
			}
			_, err := io.Copy(out, r)
			return err
		}
		b := &pending[header[0]]
		if _, err := io.CopyN(b, r, int64(binary.BigEndian.Uint32(header[4:8]))); err != nil {
			return err
		}
		if err := flush(b, false); err != nil {
			return err
		}
	}
}

// maxLogLine is the longest line held back before it is written anyway.
const maxLogLine = 64 << 10

func isMissing(err error) bool {
	var engineErr *containers.EngineError
	return errors.As(err, &engineErr) && engineErr.Status == 404
}

func shortID(id string) string {
	id = strings.ReplaceAll(id, "-", "")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
