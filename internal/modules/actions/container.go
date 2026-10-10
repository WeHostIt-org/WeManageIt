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
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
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

// workArchive is the tar of /work: the script, its arguments and extras.
func workArchive(files map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "work/", Typeflag: tar.TypeDir, Mode: 0o777, ModTime: time.Now()}); err != nil {
		return nil, err
	}
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "work/" + name, Mode: 0o644, Size: int64(len(content)), ModTime: time.Now()}); err != nil {
			return nil, err
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			return nil, err
		}
	}
	err := tw.Close()
	return buf.Bytes(), err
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
func (m *Module) runContainer(ctx context.Context, rt Runtime, p payload, env []string, out io.Writer) ([]byte, error) {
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
	image := p.Settings.Image
	if image == "" {
		image = rt.Image
	}
	if _, err = e.Call(ctx, "GET", "/images/"+url.PathEscape(image)+"/json", nil); err != nil {
		var engineErr *containers.EngineError
		if !errors.As(err, &engineErr) || engineErr.Status != 404 || m.Pull == nil {
			return nil, err
		}
		fmt.Fprintf(out, "Pulling %s…\n", image)
		if err = m.Pull(ctx, p.Settings.EnvironmentID, image, out); err != nil {
			return nil, fmt.Errorf("Could not pull %s: %w", image, err)
		}
	}
	files, command := entry(rt, p)
	config := map[string]any{
		"Image": image, "WorkingDir": "/work", "Env": append(append([]string{"HOME=/tmp"}, rt.env...), env...),
		"Labels":     map[string]string{"wemanageit.action": p.ActionID, "wemanageit.job": p.Job},
		"HostConfig": map[string]any{"Init": true},
	}
	if rt.ID == "container" && p.Settings.Command != "" {
		command = []string{"sh", "-c", p.Settings.Command}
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
	if rt.ID == "ansible" {
		inventory := p.Settings.Inventory
		if strings.TrimSpace(inventory) == "" {
			inventory = "localhost ansible_connection=local ansible_python_interpreter=auto_silent\n"
		}
		files["inventory"] = inventory
	}
	archive, err := workArchive(files)
	if err != nil {
		return nil, err
	}
	res, err := request(ctx, e, &stream, "PUT", "/containers/"+created.ID+"/archive?path=%2F", "application/x-tar", bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Could not copy the script into the container: %w", err)
	}
	res.Body.Close()
	if _, err = e.Call(ctx, "POST", "/containers/"+created.ID+"/start", nil); err != nil {
		return nil, fmt.Errorf("Could not start the container: %w", err)
	}
	if res, err = request(ctx, e, &stream, "GET", "/containers/"+created.ID+"/logs?follow=true&stdout=true&stderr=true", "", nil); err != nil {
		return nil, fmt.Errorf("Could not read the output: %w", err)
	}
	err = streamLogs(res.Body, out)
	res.Body.Close()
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
	switch {
	case err != nil:
		return result, errors.New("Could not read the exit status")
	case waited.Error != nil && waited.Error.Message != "":
		return result, errors.New("Docker: " + waited.Error.Message)
	case waited.StatusCode != 0:
		return result, fmt.Errorf("Action exited with status %d", waited.StatusCode)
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
