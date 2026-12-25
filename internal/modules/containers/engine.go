package containers

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"wemanageit/internal/edition"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform/timing"
)

// Engine uses Docker's versioned HTTP API. No arbitrary proxy routes are exposed.
type Engine struct {
	HTTP   *http.Client
	Base   string
	Prefix string
	// Name and Security are the environment's; every container create and
	// exec through the engine is checked against Security.
	Name     string
	Security environments.Security
	// Product is Docker or Podman (from the engine's version components),
	// with its Version and API version.
	Product, Version, APIVersion string
}

// Podman reports whether the engine is Podman's Docker-compatible API.
func (e *Engine) Podman() bool { return e.Product == "Podman" }

var (
	execPath      = regexp.MustCompile(`^/containers/[^/]+/exec$`)
	serviceUpdate = regexp.MustCompile(`^/services/[^/]+/update$`)
)

// restricted refuses requests that the environment's restrictions forbid.
func (e *Engine) restricted(method, path string, body any) error {
	if method != "POST" || !e.Security.Any() {
		return nil
	}
	switch op := strings.SplitN(path, "?", 2)[0]; {
	case op == "/containers/create":
		return e.Security.CheckContainer(e.Name, body)
	case execPath.MatchString(op):
		return e.Security.CheckTerminal(e.Name)
	case op == "/services/create" || serviceUpdate.MatchString(op):
		return e.Security.CheckService(e.Name, body)
	}
	return nil
}

func NewEngine(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, agents ...http.RoundTripper) (*Engine, error) {
	if e.Kind == "kubernetes" {
		return nil, fmt.Errorf("%s is a Kubernetes cluster; Docker operations are not available there", e.Name)
	}
	transport := netguard.Transport(&http.Transport{ResponseHeaderTimeout: 20 * time.Second})
	base := strings.TrimRight(e.Endpoint, "/")
	var roundTripper http.RoundTripper = transport
	if strings.HasPrefix(e.Endpoint, "agent://") {
		if len(agents) == 0 || agents[0] == nil {
			return nil, fmt.Errorf("Agent transport unavailable")
		}
		roundTripper = agents[0]
		base = "http://" + strings.TrimPrefix(e.Endpoint, "agent://")
		// Executions wait for a sleeping asynchronous server to check in, so the
		// requests that follow run live within their usual timeouts.
		if w, ok := agents[0].(interface {
			Await(context.Context, string) error
		}); ok && jobs.Current(ctx) != "" {
			if err := w.Await(ctx, strings.TrimPrefix(e.Endpoint, "agent://")); err != nil {
				return nil, err
			}
		}
	} else if strings.HasPrefix(e.Endpoint, "unix:") {
		socket := strings.TrimPrefix(e.Endpoint, "unix://")
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return netguard.Guard(&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
		}
		base = "http://docker"
	} else {
		if c == nil {
			return nil, fmt.Errorf("TLS credentials required")
		}
		cfg, err := environments.TLSConfig(*c)
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = cfg
	}
	client := &http.Client{Transport: roundTripper, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	engine := &Engine{HTTP: client, Base: base, Name: e.Name, Security: e.Security}
	// The engine's version is remembered for a while, so each request does
	// not first ask for it: on a Server with an agent that is a round trip.
	key := e.Kind + "|" + e.Endpoint
	if v, ok := engineVersions.Load(key); ok {
		if known := v.(knownVersion); time.Since(known.at) < engineVersionTTL {
			engine.Product, engine.Version, engine.APIVersion, engine.Prefix = known.product, known.version, known.api, known.prefix
			return engine, nil
		}
	}
	var version struct {
		APIVersion string `json:"ApiVersion"`
		Version    string
		Components []struct{ Name, Version string }
	}
	b, err := engine.Call(ctx, "GET", "/version", nil)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(b, &version); err != nil {
		return nil, err
	}
	engine.Product, engine.Version, engine.APIVersion = "Docker", version.Version, version.APIVersion
	for _, c := range version.Components {
		if strings.Contains(strings.ToLower(c.Name), "podman") {
			engine.Product, engine.Version = "Podman", c.Version
		}
	}
	var major, minor int
	if _, err = fmt.Sscanf(version.APIVersion, "%d.%d", &major, &minor); err != nil || major != 1 || minor < 41 {
		if engine.Product == "Podman" {
			return nil, fmt.Errorf("Podman's Docker-compatible API reports version %q; %s needs API 1.41 or later (Podman 3.4 or later)", version.APIVersion, edition.Product())
		}
		return nil, fmt.Errorf("Docker API 1.41 or later is required")
	}
	if minor > 47 {
		minor = 47
	}
	engine.Prefix = fmt.Sprintf("/v1.%d", minor)
	engineVersions.Store(key, knownVersion{product: engine.Product, version: engine.Version, api: engine.APIVersion, prefix: engine.Prefix, at: time.Now()})
	return engine, nil
}

// engineVersions remembers each engine's version (knownVersion) by kind
// and endpoint for engineVersionTTL.
var engineVersions sync.Map

const engineVersionTTL = 2 * time.Minute

type knownVersion struct {
	product, version, api, prefix string
	at                            time.Time
}

// ForgetEngineVersion drops what is remembered about an endpoint's engine,
// such as after the engine was upgraded.
func ForgetEngineVersion(kind, endpoint string) { engineVersions.Delete(kind + "|" + endpoint) }
func (e *Engine) Close()                        { e.HTTP.CloseIdleConnections() }
func (e *Engine) Call(ctx context.Context, method, path string, body any) ([]byte, error) {
	return e.CallWith(ctx, method, path, body, nil)
}

// CallWith is Call with extra request headers, such as X-Registry-Auth.
func (e *Engine) CallWith(ctx context.Context, method, path string, body any, header http.Header) ([]byte, error) {
	if err := e.restricted(method, path, body); err != nil {
		return nil, err
	}
	var input io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		input = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.Base+e.Prefix+path, input)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		req.Header[k] = v
	}
	defer timing.Begin(ctx, timing.Agent).End(timing.Agent)
	res, err := e.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	// Docker returns 304 when start/stop already matches the requested state.
	operation := strings.SplitN(path, "?", 2)[0]
	if res.StatusCode == http.StatusNotModified && method == "POST" && (strings.HasSuffix(operation, "/start") || strings.HasSuffix(operation, "/stop")) {
		return b, nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var msg struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(b, &msg)
		if msg.Message == "" {
			msg.Message = http.StatusText(res.StatusCode)
		}
		return nil, &EngineError{Status: res.StatusCode, Message: msg.Message}
	}
	return b, nil
}

// Docker multiplexes stdout/stderr for non-TTY containers in 8-byte frames.
func DecodeLogs(b []byte) string {
	var out bytes.Buffer
	for len(b) >= 8 && (b[0] == 1 || b[0] == 2) && b[1] == 0 && b[2] == 0 && b[3] == 0 {
		n := int(binary.BigEndian.Uint32(b[4:8]))
		if n > len(b)-8 {
			return out.String() + "\n[truncated log frame]"
		}
		out.Write(b[8 : 8+n])
		b = b[8+n:]
	}
	out.Write(b)
	return out.String()
}

func (m *Module) agentTransport() http.RoundTripper {
	if m.Environments == nil {
		return nil
	}
	return m.Environments.AgentTransport
}

// EngineError is an error response from the Docker engine.
type EngineError struct {
	Status  int
	Message string
}

func (e *EngineError) Error() string { return "Docker: " + e.Message }
