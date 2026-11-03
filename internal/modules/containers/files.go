package containers

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"time"
)

// Core add-ons that Core configures itself (step-ca) read and write files
// in their containers through the Docker API, which reaches the Server
// through its agent: a channel Core already trusts, unlike the add-on's
// own network port before Core knows its certificate.

// ServiceContainer is the ID of the running container of a Compose
// project's service on an environment.
func (m *Module) ServiceContainer(ctx context.Context, environmentID, project, service string) (string, error) {
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return "", err
	}
	defer e.Close()
	filters, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + project, "com.docker.compose.service=" + service}, "status": {"running"}})
	b, err := e.Call(ctx, "GET", "/containers/json?filters="+url.QueryEscape(string(filters)), nil)
	if err != nil {
		return "", err
	}
	var list []struct {
		ID string `json:"Id"`
	}
	if err = json.Unmarshal(b, &list); err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", fmt.Errorf("The %s container of %s is not running", service, project)
	}
	return list[0].ID, nil
}

func (m *Module) engineFor(ctx context.Context, environmentID string) (*Engine, error) {
	env, creds, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	return NewEngine(ctx, env, creds, m.agentTransport())
}

// ReadFile reads one regular file (at most 1 MiB) from a container.
func (m *Module) ReadFile(ctx context.Context, environmentID, container, name string) ([]byte, error) {
	if !containerID.MatchString(container) {
		return nil, errors.New("Invalid container")
	}
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	defer e.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", e.Base+e.Prefix+"/containers/"+container+"/archive?path="+url.QueryEscape(name), nil)
	if err != nil {
		return nil, err
	}
	res, err := e.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("Could not read %s from the container (%d)", name, res.StatusCode)
	}
	tr := tar.NewReader(io.LimitReader(res.Body, 2<<20))
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("Could not read %s from the container", name)
		}
		if h.Typeflag == tar.TypeReg {
			return io.ReadAll(io.LimitReader(tr, 1<<20))
		}
	}
}

// WriteFile replaces one file in a container, owned by uid and gid with
// mode, through Docker's archive upload into its directory.
func (m *Module) WriteFile(ctx context.Context, environmentID, container, name string, data []byte, uid, gid int, mode int64) error {
	if !containerID.MatchString(container) {
		return errors.New("Invalid container")
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: path.Base(name), Mode: mode, Size: int64(len(data)), Uid: uid, Gid: gid, ModTime: time.Now(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(data); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	req, err := http.NewRequestWithContext(ctx, "PUT", e.Base+e.Prefix+"/containers/"+container+"/archive?path="+url.QueryEscape(path.Dir(name)), &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-tar")
	res, err := e.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("Could not write %s in the container (%d)", name, res.StatusCode)
	}
	return nil
}

// Restart restarts a container.
func (m *Module) Restart(ctx context.Context, environmentID, container string) error {
	if !containerID.MatchString(container) {
		return errors.New("Invalid container")
	}
	e, err := m.engineFor(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	_, err = e.Call(ctx, "POST", "/containers/"+container+"/restart?t=10", nil)
	return err
}
