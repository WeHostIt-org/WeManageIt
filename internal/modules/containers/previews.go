package containers

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strconv"

	"wemanageit/internal/agentprotocol"
)

// PreviewMemory and PreviewCPUs bound a website preview container.
const (
	PreviewMemory = 512 << 20
	PreviewCPUs   = 1
)

// StartPreview runs a website preview container: the image with nothing
// from the site's production container (no environment, volumes, ports or
// secrets), on the internal preview network without a route out, with all
// capabilities dropped but those web servers need to start, and bounded
// memory, CPU and processes. labels name the preview for the agent.
func (m *Module) StartPreview(ctx context.Context, environmentID, name, image, preview string, port int) error {
	content, err := m.Check(ctx, environmentID, name, image, io.Discard)
	if err != nil {
		return err
	}
	e, err := m.previewEngine(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	if _, err = e.Call(ctx, "GET", "/networks/"+agentprotocol.PreviewNetwork, nil); err != nil {
		var ee *EngineError
		if !errors.As(err, &ee) || ee.Status != 404 {
			return err
		}
		if _, err = e.Call(ctx, "POST", "/networks/create", map[string]any{"Name": agentprotocol.PreviewNetwork, "Driver": "bridge", "Internal": true,
			"Labels": map[string]string{agentprotocol.PreviewLabel: "network"}}); err != nil {
			return err
		}
	}
	body := map[string]any{
		"Image":  image,
		"Labels": map[string]string{agentprotocol.PreviewLabel: preview, agentprotocol.PreviewPortLabel: strconv.Itoa(port)},
		"HostConfig": map[string]any{
			"NetworkMode":   agentprotocol.PreviewNetwork,
			"Memory":        PreviewMemory,
			"NanoCpus":      PreviewCPUs * 1_000_000_000,
			"PidsLimit":     256,
			"CapDrop":       []string{"ALL"},
			"CapAdd":        []string{"CHOWN", "SETUID", "SETGID", "NET_BIND_SERVICE", "DAC_OVERRIDE", "FOWNER"},
			"SecurityOpt":   []string{"no-new-privileges"},
			"RestartPolicy": map[string]any{"Name": "no"},
			"LogConfig":     map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "1m", "max-file": "1"}},
		},
	}
	if _, err = createVerified(ctx, e, name, body, content); err != nil {
		return err
	}
	_, err = e.Call(ctx, "POST", "/containers/"+url.PathEscape(name)+"/start", nil)
	return err
}

// PreviewState reports whether a preview container runs, and its last log
// lines when it does not.
func (m *Module) PreviewState(ctx context.Context, environmentID, name string) (bool, string, error) {
	s, err := m.States(ctx, environmentID, []string{name})
	if err != nil || len(s) != 1 {
		return false, "", err
	}
	if s[0].Running {
		return true, "", nil
	}
	e, err := m.previewEngine(ctx, environmentID)
	if err != nil {
		return false, "", err
	}
	defer e.Close()
	b, _ := e.Call(ctx, "GET", "/containers/"+url.PathEscape(name)+"/logs?stdout=1&stderr=1&tail=40", nil)
	return false, DecodeLogs(b), nil
}

// RemovePreview removes a preview container and its image; either may be
// gone already.
func (m *Module) RemovePreview(ctx context.Context, environmentID, name, image string) error {
	e, err := m.previewEngine(ctx, environmentID)
	if err != nil {
		return err
	}
	defer e.Close()
	gone := func(err error) bool {
		var ee *EngineError
		return err == nil || (errors.As(err, &ee) && ee.Status == 404)
	}
	if _, err = e.Call(ctx, "DELETE", "/containers/"+url.PathEscape(name)+"?force=true&v=true", nil); !gone(err) {
		return err
	}
	if image != "" {
		if _, err = e.Call(ctx, "DELETE", "/images/"+url.PathEscape(image)+"?force=true", nil); !gone(err) {
			return err
		}
	}
	return nil
}

func (m *Module) previewEngine(ctx context.Context, environmentID string) (*Engine, error) {
	env, tls, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return nil, errors.New("Environment unavailable")
	}
	return NewEngine(ctx, env, tls, m.agentTransport())
}
