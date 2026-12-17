package iac

import (
	"archive/tar"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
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
	Timeout   time.Duration
	// Source is the prepared repository archive (prepareSource); Files is
	// Core's script, CLI configuration and environment (runFiles).
	Source io.Reader
	Files  []byte
}

// containerResult is what a finished run left: the plan file and its JSON.
type containerResult struct {
	Plan []byte
	JSON []byte
}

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
		"Labels":          map[string]string{"wemanageit.iac-run": s.RunID},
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
	}
	if json.Unmarshal(b, &n) != nil {
		return errors.New("Docker did not describe the network")
	}
	if n.Driver == "host" || n.Driver == "null" {
		return fmt.Errorf("The network %s is the host's; choose another", name)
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
func runContainer(ctx context.Context, e *containers.Engine, pull func(context.Context, string, io.Writer) error, s containerSpec, created, removed func(string), out io.Writer) (containerResult, error) {
	var res containerResult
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
	b, err := e.Call(ctx, "POST", "/containers/create?name="+url.QueryEscape("wmi-iac-"+shortID(s.RunID)), containerConfig(s))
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
	if _, err = e.Call(ctx, "POST", "/containers/"+c.ID+"/start", nil); err != nil {
		return res, fmt.Errorf("Could not start the container: %w", err)
	}
	limited, cancel := context.WithTimeout(ctx, s.Timeout)
	defer cancel()
	logs, err := engineRequest(limited, e, &stream, "GET", "/containers/"+c.ID+"/logs?follow=true&stdout=true&stderr=true", "", nil)
	if err == nil {
		err = streamLogs(logs.Body, out)
		logs.Body.Close()
	}
	if limited.Err() != nil {
		stop, done := context.WithTimeout(context.Background(), 15*time.Second)
		_, _ = e.Call(stop, "POST", "/containers/"+c.ID+"/kill", nil)
		done()
		if ctx.Err() != nil {
			return res, errors.New("Run stopped")
		}
		return res, fmt.Errorf("The plan reached its time limit of %s and was stopped", s.Timeout)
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
	case waited.StatusCode != 0:
		return res, exitError(waited.StatusCode)
	}
	if res.Plan, err = readFile(ctx, e, &stream, c.ID, "/work/.wmi-out/plan.bin", maxPlanFile); err != nil {
		return res, err
	}
	if res.JSON, err = readFile(ctx, e, &stream, c.ID, "/work/.wmi-out/plan.json", maxPlanJSON); err != nil {
		return res, err
	}
	return res, nil
}

// exitError says which step of the script failed.
func exitError(code int) error {
	switch code {
	case 3:
		return errors.New("The project folder is not in the commit")
	case 10:
		return errors.New("init failed: see the output (providers must match the lock file)")
	case 11:
		return errors.New("Could not select the workspace")
	case 12:
		return errors.New("plan failed: see the output")
	case 13:
		return errors.New("Could not read the plan as JSON")
	case 137:
		return errors.New("The run was stopped: it ran out of memory or was killed")
	}
	return fmt.Errorf("The run exited with status %d", code)
}

// readFile copies one regular file out of a container, up to limit bytes.
func readFile(ctx context.Context, e *containers.Engine, client *http.Client, id, name string, limit int64) ([]byte, error) {
	r, err := engineRequest(ctx, e, client, "GET", "/containers/"+id+"/archive?path="+url.QueryEscape(name), "", nil)
	if err != nil {
		return nil, fmt.Errorf("The run left no %s", name[strings.LastIndex(name, "/")+1:])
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

// streamLogs copies a container's multiplexed stdout and stderr to out as
// the frames arrive.
func streamLogs(r io.Reader, out io.Writer) error {
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		if header[0] > 2 || header[1] != 0 {
			if _, err := out.Write(header); err != nil {
				return err
			}
			_, err := io.Copy(out, r)
			return err
		}
		if _, err := io.CopyN(out, r, int64(binary.BigEndian.Uint32(header[4:8]))); err != nil {
			return err
		}
	}
}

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
