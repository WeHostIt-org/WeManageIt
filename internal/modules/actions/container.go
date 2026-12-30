package actions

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
	"os"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/sandbox"
)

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
			// A TTY or an engine that does not multiplex: copy the rest as is.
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

// workArchive is the tar of /work: a codebase, then the script, its
// arguments and extras (which win over codebase files of the same name),
// and symbolic links.
func workArchive(files map[string]string, links map[string]string, codebase []codebaseEntry) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	now := time.Now()
	dirs := map[string]bool{}
	dir := func(name string) error {
		parts := strings.Split(name, "/")
		for i := 1; i < len(parts); i++ {
			d := strings.Join(parts[:i], "/")
			if !dirs[d] {
				dirs[d] = true
				if err := tw.WriteHeader(&tar.Header{Name: "work/" + d + "/", Typeflag: tar.TypeDir, Mode: 0o777, ModTime: now}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := tw.WriteHeader(&tar.Header{Name: "work/", Typeflag: tar.TypeDir, Mode: 0o777, ModTime: now}); err != nil {
		return nil, err
	}
	for _, e := range codebase {
		if _, generated := files[e.Name]; generated || links[e.Name] != "" {
			continue
		}
		if err := dir(e.Name); err != nil {
			return nil, err
		}
		if e.Dir {
			if !dirs[e.Name] {
				dirs[e.Name] = true
				if err := tw.WriteHeader(&tar.Header{Name: "work/" + e.Name + "/", Typeflag: tar.TypeDir, Mode: 0o777, ModTime: now}); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: "work/" + e.Name, Mode: e.Mode, Size: int64(len(e.Body)), ModTime: now}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(e.Body); err != nil {
			return nil, err
		}
	}
	for _, name := range sortedKeys(files) {
		content := files[name]
		if err := dir(name); err != nil {
			return nil, err
		}
		if err := tw.WriteHeader(&tar.Header{Name: "work/" + name, Mode: 0o644, Size: int64(len(content)), ModTime: now}); err != nil {
			return nil, err
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			return nil, err
		}
	}
	for _, name := range sortedKeys(links) {
		if err := tw.WriteHeader(&tar.Header{Name: "work/" + name, Typeflag: tar.TypeSymlink, Linkname: links[name], Mode: 0o777, ModTime: now}); err != nil {
			return nil, err
		}
	}
	err := tw.Close()
	return buf.Bytes(), err
}

// stripWork moves an archive of /work to the folder itself.
func stripWork(archive []byte) ([]byte, error) {
	var buf bytes.Buffer
	tr, tw := tar.NewReader(bytes.NewReader(archive)), tar.NewWriter(&buf)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Name = strings.TrimPrefix(h.Name, "work/"); h.Name == "" {
			continue
		}
		if err = tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err = io.Copy(tw, tr); err != nil {
			return nil, err
		}
	}
	err := tw.Close()
	return buf.Bytes(), err
}

// containerArtifacts copies a finished container's artifacts folder to
// storage.
func (m *Module) containerArtifacts(ctx context.Context, e *containers.Engine, client *http.Client, id string, p payload, out io.Writer) error {
	dir, err := os.MkdirTemp("", "wmi-artifacts-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err = copyOut(ctx, e, client, id, "/work/"+p.Settings.Artifacts.folder(), dir, nil); err != nil {
		return fmt.Errorf("The artifacts could not be read: %w", err)
	}
	return m.keepArtifacts(ctx, p, dir, out)
}

// request sends a raw request to the engine, for bodies and streams Call
// does not handle.
func request(ctx context.Context, e *containers.Engine, client *http.Client, method, path, contentType string, body io.Reader) (*http.Response, error) {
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

// runContainer runs a script in a short-lived container: pull the image if
// the server lacks it, create the container, copy /work in, start it,
// stream its output, read /work/result.json and remove it, whatever happens.
func (m *Module) runContainer(ctx context.Context, rt Runtime, p payload, env []string, prof sandbox.Profile, out io.Writer) ([]byte, error) {
	if m.Engine == nil {
		return nil, errors.New("Container runtimes are unavailable")
	}
	if p.Settings.EnvironmentID == "" {
		return nil, errors.New("Choose the Docker server this Action runs on")
	}
	e, err := m.Engine(ctx, p.Settings.EnvironmentID)
	if err != nil {
		return nil, fmt.Errorf("Server unavailable: %w", err)
	}
	defer e.Close()
	stream := *e.HTTP
	stream.Timeout = 0
	image := actionImage(rt, p.Settings)
	if err = m.ensureImage(ctx, e, p.Settings.EnvironmentID, image, out); err != nil {
		return nil, err
	}
	var codebase []codebaseEntry
	if p.Codebase != "" {
		if codebase, err = m.openCodebase(p.Codebase); err != nil {
			return nil, err
		}
	}
	var files map[string]string
	var command []string
	links := map[string]string{}
	var depEnv []string
	var mounts []mount
	if rt.ID == "deno" {
		// Deno in a container sandbox: the wrapper and client as on Core,
		// with the sandbox's permissions.
		files = m.denoFiles(p)
		command = append(append([]string{"deno", "run", "--quiet", "--no-prompt", "--no-config"}, sandbox.DenoFlags(prof, "/work", apiHost(m.PublicURL(ctx)), denoPermissions)...), "/work/main.ts")
		depEnv = []string{"DENO_DIR=/tmp/deno", "NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1"}
	} else {
		files, command = entry(rt, p)
		if depEnv, mounts, err = m.containerDeps(ctx, e, rt, image, p, files, links, out); err != nil {
			return nil, err
		}
	}
	held, volumes, release, err := m.takeVolumes(ctx, p, out)
	if err != nil {
		return nil, err
	}
	defer release()
	mounts = append(mounts, held...)
	if p.extensions {
		mounts = append(mounts, mount{Volume: duckdbVolume, Target: DuckDBExtensions})
	}
	host := map[string]any{"Init": true, "Mounts": mountsConfig(mounts)}
	config := map[string]any{
		"Image": image, "WorkingDir": "/work", "Env": append(append(append([]string{"HOME=/tmp"}, rt.env...), env...), depEnv...),
		"Labels":     map[string]string{"wemanageit.action": p.ActionID, "wemanageit.job": p.Job},
		"HostConfig": host,
	}
	if prof.Active() {
		sandbox.HostConfig(prof, config, host, mountsConfig(mounts), "/work")
	}
	if rt.ID == "container" && p.Settings.Command != "" {
		command = []string{"sh", "-c", p.Settings.Command}
	}
	if p.Manifest != nil && p.Manifest.Installer == "cargo" {
		command = []string{"sh", "-c", "cd /work && exec cargo run --release --locked --offline -q --bin wmi_" + shortID(p.Job)}
	}
	if len(command) > 0 {
		config["Entrypoint"], config["Cmd"] = command[:1], command[1:]
	}
	b, err := e.Call(ctx, "POST", "/containers/create?name="+url.QueryEscape("wmi-action-"+shortID(p.Job)), config)
	if err != nil {
		return nil, fmt.Errorf("Could not create the container: %w", err)
	}
	var created struct{ ID string }
	if err = json.Unmarshal(b, &created); err != nil || created.ID == "" {
		return nil, errors.New("Docker did not return the container")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = e.Call(cleanup, "DELETE", "/containers/"+created.ID+"?force=true&v=true", nil)
	}()
	args, _ := json.Marshal(p.Arguments)
	files["args.json"] = string(args)
	for name, body := range p.Files {
		files[name] = body
	}
	if rt.ID == "ansible" {
		inventory := p.Settings.Inventory
		if strings.TrimSpace(inventory) == "" {
			inventory = "localhost ansible_connection=local ansible_python_interpreter=auto_silent\n"
		}
		files["inventory"] = inventory
	}
	if a := p.Settings.Artifacts; a != nil {
		codebase = append(codebase, codebaseEntry{Name: a.folder(), Dir: true})
	}
	archive, err := workArchive(files, links, codebase)
	if err != nil {
		return nil, err
	}
	if err = m.openMounts(ctx, e, &stream, created.ID, image, held, prof.ReadOnlyRoot); err != nil {
		return nil, err
	}
	root := "%2F"
	if prof.ReadOnlyRoot {
		// Docker copies nothing into a read-only root, only into the
		// volume at /work.
		root = "%2Fwork"
		if archive, err = stripWork(archive); err != nil {
			return nil, err
		}
	}
	res, err := request(ctx, e, &stream, "PUT", "/containers/"+created.ID+"/archive?path="+root, "application/x-tar", bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Could not copy the script into the container: %w", err)
	}
	res.Body.Close()
	if _, err = e.Call(ctx, "POST", "/containers/"+created.ID+"/start", nil); err != nil {
		return nil, fmt.Errorf("Could not start the container: %w", err)
	}
	// Whatever the outcome, the volumes are measured and copied once the
	// script no longer writes to them.
	defer func() {
		if ctx.Err() != nil {
			stop, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, _ = e.Call(stop, "POST", "/containers/"+created.ID+"/stop?t=5", nil)
			cancel()
		}
		m.afterVolumes(ctx, e, &stream, created.ID, p, volumes, held, out)
	}()
	if res, err = request(ctx, e, &stream, "GET", "/containers/"+created.ID+"/logs?follow=true&stdout=true&stderr=true", "", nil); err != nil {
		return nil, fmt.Errorf("Could not read the output: %w", err)
	}
	logs := out
	agent := &agentLog{out: out}
	if p.Agent != nil {
		logs = agent
	}
	err = streamLogs(res.Body, logs)
	res.Body.Close()
	_ = agent.Close()
	if ctx.Err() != nil {
		return nil, errors.New("Action stopped")
	}
	if err != nil {
		return nil, fmt.Errorf("Output interrupted: %w", err)
	}
	if res, err = request(ctx, e, &stream, "POST", "/containers/"+created.ID+"/wait", "", nil); err != nil {
		return nil, fmt.Errorf("Could not read the exit status: %w", err)
	}
	var waited struct {
		StatusCode int
		Error      *struct{ Message string }
	}
	err = json.NewDecoder(res.Body).Decode(&waited)
	res.Body.Close()
	result := readResult(ctx, e, &stream, created.ID)
	if p.Agent != nil && len(result) == 0 {
		result = agent.result()
	}
	if a := p.Settings.Artifacts; a != nil {
		if keepErr := m.containerArtifacts(ctx, e, &stream, created.ID, p, out); keepErr != nil {
			fmt.Fprintln(out, keepErr)
			if err == nil && waited.StatusCode == 0 {
				return result, keepErr
			}
		}
	}
	if p.Workflow != nil && p.Workflow.Mode == "orchestrate" {
		if b, ok := readFile(ctx, e, &stream, created.ID, "/work/workflow.json", 1<<20); ok {
			m.saveWorkflowOutput(ctx, p.Job, b)
		}
	}
	switch {
	case err != nil:
		return result, errors.New("Could not read the exit status")
	case waited.Error != nil && waited.Error.Message != "":
		return result, errors.New("Docker: " + waited.Error.Message)
	case waited.StatusCode != 0:
		return result, fmt.Errorf("Action exited with status %d", waited.StatusCode)
	case agent.failed:
		// Claude Code says so in its result even when it exits with 0.
		return result, errors.New("The agent stopped without finishing: " + clip(agent.answer, 500))
	}
	return result, nil
}

// readResult copies /work/result.json out of a finished container, if the
// script wrote one.
func readResult(ctx context.Context, e *containers.Engine, client *http.Client, id string) []byte {
	res, err := request(ctx, e, client, "GET", "/containers/"+id+"/archive?path=%2Fwork%2Fresult.json", "", nil)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	tr := tar.NewReader(res.Body)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil
		}
		if h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA {
			b, err := io.ReadAll(io.LimitReader(tr, maxResult+1))
			if err != nil {
				return nil
			}
			return b
		}
	}
}

func shortID(id string) string {
	id = strings.ReplaceAll(id, "-", "")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
