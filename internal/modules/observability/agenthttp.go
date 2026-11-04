package observability

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"

	"wemanageit/internal/probe"
	"wemanageit/internal/telemetry/guard"
)

// RelayFunc makes an HTTP request from a server through its agent (the
// agents module's Relay, an "http" task; the agent needs -plugin-relay).
type RelayFunc func(ctx context.Context, environmentID, method, target string, header http.Header, body []byte) (*http.Response, error)

// maxAgentBody bounds a request body sent through an agent (the agents
// module refuses more than 2 MiB).
const maxAgentBody = 2 << 20

// AgentHTTPVia returns the AgentHTTP function for data sources that are
// reached through an agent. The guard's rules that Core can check apply
// before anything is sent: an http or https URL with a host, no user
// information in it, never a cloud metadata address, and a bounded body.
// Private addresses are allowed: reaching a server's own network is why a
// source goes through its agent. Errors are scrubbed of credentials.
func AgentHTTPVia(relay RelayFunc) func(ctx context.Context, environmentID string, req *http.Request) (*http.Response, error) {
	if relay == nil {
		return nil
	}
	return func(ctx context.Context, environmentID string, req *http.Request) (*http.Response, error) {
		if environmentID == "" {
			return nil, errors.New("choose the server whose agent reaches this data source")
		}
		target := req.URL.String()
		if err := guard.ValidURL(target); err != nil {
			return nil, err
		}
		if ip, err := netip.ParseAddr(strings.Trim(req.URL.Hostname(), "[]")); err == nil && probe.IsMetadata(ip.Unmap()) {
			return nil, guard.ErrMetadata
		}
		var body []byte
		if req.Body != nil && req.Body != http.NoBody {
			var err error
			body, err = io.ReadAll(io.LimitReader(req.Body, maxAgentBody+1))
			_ = req.Body.Close()
			if err != nil {
				return nil, err
			}
			if len(body) > maxAgentBody {
				return nil, errors.New("the request is larger than 2 MiB, which an agent does not relay")
			}
		}
		header := req.Header.Clone()
		if header == nil {
			header = http.Header{}
		}
		res, err := relay(ctx, environmentID, req.Method, target, header, body)
		if err != nil {
			return nil, errors.New(guard.Scrub(err.Error()))
		}
		if res.Header == nil {
			res.Header = http.Header{}
		}
		if res.StatusCode == 0 {
			res.StatusCode = http.StatusOK
		}
		res.Status = http.StatusText(res.StatusCode)
		res.Request = req
		return res, nil
	}
}
