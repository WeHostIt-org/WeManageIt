package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"

	"wemanageit/internal/tenancy/workload"
)

// previewLimit caps a relayed preview response body.
const previewLimit = 32 << 20

// previewHeaders are the request headers a preview relay passes on; cookies
// and credentials never reach a preview.
var previewHeaders = []string{"Accept", "Accept-Language", "Accept-Encoding", "If-None-Match", "If-Modified-Since", "Range", "User-Agent"}

var previewClient = &http.Client{
	Timeout:       60 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     &http.Transport{Proxy: nil, DisableCompression: true, ResponseHeaderTimeout: 30 * time.Second},
}

// joined remembers that this agent's own container is on the preview
// network; joining is tried again until it succeeds.
var (
	joinMu sync.Mutex
	joined bool
)

func (c *Client) joinPreviews(ctx context.Context) {
	joinMu.Lock()
	defer joinMu.Unlock()
	if joined {
		return
	}
	err := c.dockerJSON(ctx, "POST", "/networks/"+agentprotocol.PreviewNetwork+"/connect", map[string]string{"Container": agentprotocol.Container}, nil)
	var d *dockerError
	// Docker answers 403 when the container is on the network already.
	if joined = err == nil || (errors.As(err, &d) && d.Status == 403); !joined {
		slog.ErrorContext(ctx, "Joining the preview network failed", "error", err)
	}
}

// previewHTTP relays a GET or HEAD to a website preview container (the
// "preview-http" task): only a container labelled as the preview Core
// names (Task.Action), at its labelled port on the preview network.
func (c *Client) previewHTTP(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	req, err := c.previewRequest(ctx, task)
	if err != nil {
		return err
	}
	res, err := previewClient.Do(req)
	if err != nil {
		return fmt.Errorf("The preview did not answer: %w", err)
	}
	defer res.Body.Close()
	out.status = res.StatusCode
	for k, v := range res.Header {
		out.header[k] = v
	}
	for _, h := range append(hopHeaders, "Set-Cookie") {
		out.header.Del(h)
	}
	if err = out.send(nil, false, nil); err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(res.Body, previewLimit+1))
	if err == nil && n > previewLimit {
		err = errors.New("The response is larger than 32 MiB")
	}
	return err
}

// previewRequest checks a preview task and builds its request: the
// container must carry the preview's label, and the request goes to its
// labelled port on the preview network with only the allowed headers.
func (c *Client) previewRequest(ctx context.Context, task agentprotocol.Task) (*http.Request, error) {
	if task.Method != "GET" && task.Method != "HEAD" {
		return nil, errors.New("Previews answer GET and HEAD only")
	}
	if task.Action == "" || !strings.HasPrefix(task.Path, "/") || strings.HasPrefix(task.Path, "//") || strings.ContainsAny(task.Path, " \r\n#\\") {
		return nil, errors.New("Invalid preview request")
	}
	ct, err := c.inspectContainer(ctx, task.Project)
	if err != nil {
		return nil, err
	}
	// A tenant's container may carry any label from its image: it is never
	// a website preview, whatever its labels say.
	if workload.LabelsUntrusted(ct.Config.Labels, ct.Name) || ct.Config.Labels[agentprotocol.PreviewLabel] != task.Action {
		return nil, errors.New("Not a website preview")
	}
	port, err := strconv.Atoi(ct.Config.Labels[agentprotocol.PreviewPortLabel])
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("The preview has no port")
	}
	var endpoint struct{ IPAddress string }
	_ = json.Unmarshal(ct.NetworkSettings.Networks[agentprotocol.PreviewNetwork], &endpoint)
	if net.ParseIP(endpoint.IPAddress) == nil {
		return nil, errors.New("The preview is not running")
	}
	// An agent in a container joins the preview network to reach previews.
	if agentprotocol.Container != "" && agentprotocol.Container != "none" {
		c.joinPreviews(ctx)
	}
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort(endpoint.IPAddress, strconv.Itoa(port))}
	if target, err = target.Parse(task.Path); err != nil || target.Host != net.JoinHostPort(endpoint.IPAddress, strconv.Itoa(port)) {
		return nil, errors.New("Invalid preview request")
	}
	req, err := http.NewRequestWithContext(ctx, task.Method, target.String(), nil)
	if err != nil {
		return nil, err
	}
	for _, h := range previewHeaders {
		if v := task.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	return req, nil
}
