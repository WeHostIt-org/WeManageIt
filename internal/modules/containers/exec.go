package containers

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// ExecInput runs one command in a running container, like docker exec
// without a terminal. Shell runs Command with /bin/sh -c.
type ExecInput struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Shell   bool     `json:"shell"`
	User    string   `json:"user,omitempty"`
	Workdir string   `json:"workdir,omitempty"`
}

type execExecution struct {
	Environment environments.Environment
	TLS         *environments.TLSCredentials
	Container   string
	Cmd         []string
	User        string
	Workdir     string
}

func (in ExecInput) cmd() ([]string, error) {
	if strings.ContainsRune(in.Command+in.User+in.Workdir+strings.Join(in.Args, ""), 0) || len(in.Command) > 16384 || len(in.Args) > 256 || len(in.User) > 128 || len(in.Workdir) > 1024 {
		return nil, errors.New("Commands are limited to 16 KiB and 256 arguments without NUL characters")
	}
	if in.Workdir != "" && !strings.HasPrefix(in.Workdir, "/") {
		return nil, errors.New("Use an absolute working directory")
	}
	switch {
	case len(in.Args) > 0 && in.Command == "" && !in.Shell:
		return in.Args, nil
	case strings.TrimSpace(in.Command) != "" && len(in.Args) == 0 && in.Shell:
		return []string{"/bin/sh", "-c", in.Command}, nil
	case strings.TrimSpace(in.Command) != "" && len(in.Args) == 0:
		return strings.Fields(in.Command), nil
	}
	return nil, errors.New("Provide a command, or an argument list without the shell")
}

// runCommand queues a command in a container. Output streams to the execution;
// a non-zero exit status fails it.
func (m *Module) runCommand(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validID(w, r) {
		return
	}
	var enabled bool
	if err := m.DB.QueryRow(r.Context(), `SELECT container_enabled FROM terminal_settings`).Scan(&enabled); err == nil && !enabled {
		platform.Error(w, 403, "Administrators have disabled container terminals and commands")
		return
	}
	var in ExecInput
	if !platform.Decode(w, r, &in) {
		return
	}
	cmd, err := in.cmd()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	env, tls, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	if err := env.Security.CheckTerminal(env.Name); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if m.mustRecord(w, r, env.ID) {
		return
	}
	e, err := NewEngine(r.Context(), env, tls, m.agentTransport())
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer e.Close()
	c, err := inspectContainer(r.Context(), e, r.PathValue("container"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if !c.State.Running || c.State.Paused {
		platform.Error(w, 409, "Start the container before running commands in it")
		return
	}
	name := strings.TrimPrefix(c.Name, "/")
	payload := execExecution{Environment: env, TLS: tls, Container: c.ID, Cmd: cmd, User: in.User, Workdir: in.Workdir}
	label := name + " · " + env.Name + " · " + firstWords(strings.Join(cmd, " "), 60)
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "container.exec", "container-exec:"+strings.TrimRight(env.Endpoint, "/")+"/"+c.ID, label, payload)
	jobs.Accepted(w, j, err)
}

func firstWords(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (m *Module) executeExec(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in execExecution
	if json.Unmarshal(raw, &in) != nil || len(in.Cmd) == 0 || !containerID.MatchString(in.Container) {
		return errors.New("Invalid saved command")
	}
	e, err := NewEngine(ctx, in.Environment, in.TLS, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	fmt.Fprintf(out, "$ %s\n", strings.Join(in.Cmd, " "))
	if err := follow(ctx, e, in, nil, out); err != nil {
		return err
	}
	fmt.Fprintln(out, "The command exited with status 0.")
	return nil
}

// RunIn runs a command in the running container of a Compose project's
// service for Core itself, with extra environment settings, which unlike
// arguments the container's process list does not show.
func (m *Module) RunIn(ctx context.Context, environmentID, project, service string, command, env []string, out io.Writer) error {
	id, err := m.ServiceContainer(ctx, environmentID, project, service)
	if err != nil {
		return err
	}
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	return follow(ctx, e, execExecution{Container: id, Cmd: command}, env, out)
}

// follow runs a command in a container, copies its output and fails unless
// it exits with 0.
func follow(ctx context.Context, e *Engine, in execExecution, env []string, out io.Writer) error {
	b, err := e.Call(ctx, "POST", "/containers/"+in.Container+"/exec", map[string]any{"AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": in.Cmd, "Env": env, "User": in.User, "WorkingDir": in.Workdir})
	if err != nil {
		return err
	}
	var created struct {
		ID string `json:"Id"`
	}
	if json.Unmarshal(b, &created) != nil || !containerID.MatchString(created.ID) {
		return errors.New("Invalid exec response")
	}
	body, _ := json.Marshal(map[string]any{"Detach": false, "Tty": false})
	req, err := http.NewRequestWithContext(ctx, "POST", e.Base+e.Prefix+"/exec/"+created.ID+"/start", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	e.HTTP.Timeout = 0
	res, err := e.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("Docker: %s", strings.TrimSpace(string(msg)))
	}
	if err = demultiplex(res.Body, out); err != nil && ctx.Err() == nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return fmt.Errorf("Stopped following the command; it may still be running in the container: %w", err)
	}
	b, err = e.Call(ctx, "GET", "/exec/"+created.ID+"/json", nil)
	if err != nil {
		return err
	}
	var result struct {
		ExitCode int
		Running  bool
	}
	if json.Unmarshal(b, &result) != nil {
		return errors.New("Invalid exec response")
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("The command exited with status %d", result.ExitCode)
	}
	return nil
}

// demultiplex copies Docker's stdout/stderr frames to out as they arrive.
// Streams without frame headers are copied as they are.
func demultiplex(r io.Reader, out io.Writer) error {
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			if errors.Is(err, io.ErrUnexpectedEOF) {
				_, err = out.Write(bytes.TrimRight(header, "\x00"))
			}
			return err
		}
		if (header[0] != 1 && header[0] != 2) || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			if _, err := out.Write(header); err != nil {
				return err
			}
			_, err := io.Copy(out, r)
			return err
		}
		if _, err := io.CopyN(out, r, int64(binary.BigEndian.Uint32(header[4:]))); err != nil {
			return err
		}
	}
}

func (m *Module) buildImage(ctx context.Context, build, environmentID string) (string, error) {
	if !buildID.MatchString(build) {
		return "", errors.New("Invalid build")
	}
	if m.BuildImage == nil {
		return "", errors.New("Builds are unavailable")
	}
	return m.BuildImage(ctx, build, environmentID)
}

// mustRecord refuses a way in that cannot be recorded when everything on
// the Server must be (docs/REMOTE-ACCESS.md, "What recording covers").
func (m *Module) mustRecord(w http.ResponseWriter, r *http.Request, environmentID string) bool {
	// The access policies of the Server's own connection apply too, and a
	// way in that cannot keep their controls is refused (Remote Access).
	if m.WayIn != nil {
		if err := m.WayIn(r, environmentID); err != nil {
			platform.Error(w, 403, err.Error())
			return true
		}
	}
	if m.RecordingRequired == nil {
		return false
	}
	required, err := m.RecordingRequired(r.Context(), environmentID)
	if err != nil {
		platform.Error(w, 500, "Could not check the recording rules")
		return true
	}
	if required {
		platform.Error(w, 403, "Every session on this Server must be recorded, and this one cannot be. Open a terminal instead.")
		return true
	}
	return false
}
