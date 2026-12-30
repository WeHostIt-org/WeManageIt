package containers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type imageExecution struct {
	Image       string
	Environment environments.Environment
	TLS         *environments.TLSCredentials
	// Anonymous uses no saved credential.
	Anonymous bool `json:",omitempty"`
}

func (m *Module) pull(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Image string `json:"image"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Image == "" || len(in.Image) > 512 || strings.ContainsAny(in.Image, " \r\n\t") {
		platform.Error(w, 400, "Provide a valid image reference")
		return
	}
	e, c, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "image.pull", "image:"+strings.TrimRight(e.Endpoint, "/")+":"+in.Image, in.Image+" · "+e.Name, imageExecution{Image: in.Image, Environment: e, TLS: c})
	jobs.Accepted(w, j, err)
}
func (m *Module) executePull(ctx context.Context, raw json.RawMessage, output io.Writer) error {
	var in imageExecution
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("Invalid saved image execution")
	}
	fmt.Fprintf(output, "Connecting to %s to pull %s.\n", in.Environment.Name, in.Image)
	e, err := NewEngine(ctx, in.Environment, in.TLS, m.agentTransport())
	if err != nil {
		return err
	}
	defer e.Close()
	e.HTTP.Timeout = 0
	req, err := http.NewRequestWithContext(ctx, "POST", e.Base+e.Prefix+"/images/create?fromImage="+url.QueryEscape(in.Image), nil)
	if err != nil {
		return err
	}
	// Credentials are resolved now, not stored with the job, so rotated tokens apply.
	if m.RegistryAuth != nil && !in.Anonymous {
		header, registry, err := m.RegistryAuth(ctx, in.Environment.ID, in.Image)
		if err != nil {
			return err
		}
		if header != "" {
			req.Header.Set("X-Registry-Auth", header)
			fmt.Fprintf(output, "Using credentials from registry %s.\n", registry)
		}
	}
	response, err := e.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("Image pull failed (%d): %s", response.StatusCode, b)
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	events := 0
	for scanner.Scan() {
		var event struct {
			ID       string `json:"id"`
			Status   string `json:"status"`
			Progress string `json:"progress"`
			Error    string `json:"error"`
		}
		if err = json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return errors.New("Invalid image pull response; inspect the engine before retrying")
		}
		events++
		if event.Error != "" {
			return errors.New(event.Error)
		}
		fmt.Fprintf(output, "%s %s %s\n", event.ID, event.Status, event.Progress)
	}
	// A cancelled request can end the stream cleanly instead of with a read
	// error, which must not count as a finished pull.
	if err = ctx.Err(); err != nil {
		return fmt.Errorf("Image pull cancelled: %w", err)
	}
	if err = scanner.Err(); err != nil {
		return fmt.Errorf("Image pull stream interrupted: %w", err)
	}
	if events == 0 {
		return errors.New("Empty image pull result; inspect the engine before retrying")
	}
	return nil
}

// Pull pulls an image onto an environment with the credentials of a
// matching registry, inside the caller's execution.
func (m *Module) Pull(ctx context.Context, environmentID, image string, out io.Writer) error {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	raw, _ := json.Marshal(imageExecution{Image: image, Environment: env, TLS: tls})
	return m.executePull(ctx, raw, out)
}

// PullAnonymous is Pull without any saved credential, as for a tenant.
func (m *Module) PullAnonymous(ctx context.Context, environmentID, image string, out io.Writer) error {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("Environment unavailable")
	}
	raw, _ := json.Marshal(imageExecution{Image: image, Environment: env, TLS: tls, Anonymous: true})
	return m.executePull(ctx, raw, out)
}

// ImageDigests are the registry digests of an image on an environment;
// found is false when it is not there.
func (m *Module) ImageDigests(ctx context.Context, environmentID, image string) (digests []string, found bool, err error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, false, errors.New("Environment unavailable")
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		return nil, false, err
	}
	defer e.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", e.Base+e.Prefix+"/images/"+strings.ReplaceAll(url.PathEscape(image), "%2F", "/")+"/json", nil)
	if err != nil {
		return nil, false, err
	}
	res, err := e.HTTP.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	var in struct{ RepoDigests []string }
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&in) != nil {
		return nil, false, errors.New("The engine could not say which image it has")
	}
	for _, d := range in.RepoDigests {
		if _, digest, ok := strings.Cut(d, "@"); ok {
			digests = append(digests, digest)
		}
	}
	return digests, true, nil
}
