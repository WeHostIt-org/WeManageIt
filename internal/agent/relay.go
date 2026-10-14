package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// RelayLimit caps a relayed response body.
const RelayLimit = 8 << 20

// hopHeaders are not forwarded in either direction.
var hopHeaders = []string{"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Host", "Content-Length"}

// relay makes a plugin's HTTP request from this server, for services only
// it can reach (the "http" task). Task.Path is the absolute URL; redirects
// are returned to the plugin rather than followed.
func (c *Client) relay(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	if !c.config.PluginRelay {
		return errors.New("Plugin relays are not enabled on this server. Restart the agent with -plugin-relay")
	}
	req, err := relayRequest(ctx, task)
	if err != nil {
		return err
	}
	res, err := relayClient.Do(req)
	if err != nil {
		return fmt.Errorf("The server could not reach %s: %w", req.URL.Host, err)
	}
	defer res.Body.Close()
	out.status = res.StatusCode
	for k, v := range res.Header {
		out.header[k] = v
	}
	for _, h := range hopHeaders {
		out.header.Del(h)
	}
	if err = out.send(nil, false, nil); err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(res.Body, RelayLimit+1))
	if err == nil && n > RelayLimit {
		err = errors.New("The response is larger than 8 MiB")
	}
	return err
}

var relayClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// relayRequest builds the request an "http" task describes.
func relayRequest(ctx context.Context, task agentprotocol.Task) (*http.Request, error) {
	u, err := url.Parse(task.Path)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("Invalid relay address")
	}
	method := strings.ToUpper(task.Method)
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		return nil, errors.New("Invalid relay method")
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(task.Body))
	if err != nil {
		return nil, err
	}
	for k, v := range task.Header {
		req.Header[k] = v
	}
	for _, h := range hopHeaders {
		req.Header.Del(h)
	}
	return req, nil
}
