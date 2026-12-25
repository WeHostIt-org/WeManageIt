package uptime

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/probe"
)

// Docker hosts reached through a read-only socket proxy are not
// WeManageIt environments: Core only reads them. Whatever the proxy
// permits, Core's own transport sends nothing but GET on the paths below.

// dockerReadPath is every request Core may send to a socket-proxy host: an
// optional API version prefix, then /_ping, /version, /info,
// /containers/json or /containers/{id or name}/json.
var dockerReadPath = regexp.MustCompile(`^(/v1\.[0-9]{1,2})?(/_ping|/version|/info|/containers/json|/containers/[A-Za-z0-9][A-Za-z0-9_.-]{0,254}/json)$`)

// errDockerRefused is returned, without sending anything, for a request
// outside the allowlist.
var errDockerRefused = errors.New("WeManageIt only reads Docker socket proxies")

// allowedDockerRequest says whether Core may send req to a socket-proxy
// host whose address is base.
func allowedDockerRequest(req *http.Request, base *url.URL) error {
	u := req.URL
	switch {
	case req.Method != http.MethodGet:
	case u.Scheme != base.Scheme || u.Host != base.Host || u.User != nil || u.Fragment != "":
	case u.RawPath != "" && u.RawPath != u.Path:
		// Encoded slashes or dots could reach another endpoint.
	case !dockerReadPath.MatchString(u.Path) || strings.Contains(u.Path, ".."):
	case u.RawQuery != "" && !(strings.HasSuffix(u.Path, "/containers/json") && u.RawQuery == "all=1"):
	case req.Body != nil && req.Body != http.NoBody:
	default:
		return nil
	}
	return fmt.Errorf("%w: %s %s is not allowed", errDockerRefused, req.Method, u.EscapedPath())
}

// readOnly is the RoundTripper of every client Core uses for socket-proxy
// hosts: it refuses anything outside the allowlist before it is sent.
type readOnly struct {
	base *url.URL
	next http.RoundTripper
}

func (t readOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := allowedDockerRequest(req, t.base); err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	return t.next.RoundTrip(req)
}

// dockerConn is how to reach one socket-proxy host.
type dockerConn struct {
	// URL is tcp://host:port or https://host:port.
	URL         string
	Certificate string
	Key         string
	CA          string
}

// Hard limits for socket-proxy requests.
const (
	dockerDialTimeout   = 5 * time.Second
	dockerHeaderTimeout = 10 * time.Second
	dockerTimeout       = 15 * time.Second
	dockerMaxBody       = 8 << 20
)

// dockerClient reads one socket-proxy host. read sends only allowlisted
// requests; raw is used by refusalProbe alone.
type dockerClient struct {
	base *url.URL
	read *http.Client
	raw  *http.Client
}

// parseDockerURL checks a socket-proxy address: tcp:// or https://, a
// host and port, and nothing else. It returns the HTTP base URL.
func parseDockerURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("The address is tcp://host:port or https://host:port")
	}
	if u.Scheme != "tcp" && u.Scheme != "https" {
		return nil, errors.New("The address starts with tcp:// or https://")
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("The address is only a host and port, such as tcp://10.0.0.5:2375")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("The port is 1 to 65535")
		}
	}
	base := &url.URL{Scheme: "http", Host: u.Host}
	if u.Scheme == "https" {
		base.Scheme = "https"
	}
	if base.Port() == "" {
		port := "2375"
		if base.Scheme == "https" {
			port = "2376"
		}
		base.Host = net.JoinHostPort(u.Hostname(), port)
	}
	return base, nil
}

// tlsFor builds the client TLS configuration for an https:// host.
func (c dockerConn) tlsFor(serverName string) (*tls.Config, error) {
	cfg := &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	if strings.TrimSpace(c.CA) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(c.CA)) {
			return nil, errors.New("The CA is not a PEM certificate")
		}
		cfg.RootCAs = pool
	}
	if strings.TrimSpace(c.Certificate) != "" || strings.TrimSpace(c.Key) != "" {
		pair, err := tls.X509KeyPair([]byte(c.Certificate), []byte(c.Key))
		if err != nil {
			return nil, fmt.Errorf("The client certificate and key do not match or are not PEM: %v", err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}

// newDockerClient builds the clients for one host. Redirects are never
// followed, environment proxies are ignored and every phase has a
// deadline.
func newDockerClient(c dockerConn) (*dockerClient, error) {
	base, err := parseDockerURL(c.URL)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		Proxy:                  nil,
		DialContext:            netguard.Guard(&net.Dialer{Timeout: dockerDialTimeout}).DialContext,
		TLSHandshakeTimeout:    dockerDialTimeout,
		ResponseHeaderTimeout:  dockerHeaderTimeout,
		DisableKeepAlives:      true,
		ForceAttemptHTTP2:      false,
		MaxResponseHeaderBytes: 64 << 10,
	}
	if base.Scheme == "https" {
		if tr.TLSClientConfig, err = c.tlsFor(base.Hostname()); err != nil {
			return nil, err
		}
	} else if strings.TrimSpace(c.Certificate+c.Key+c.CA) != "" {
		return nil, errors.New("Certificates need an https:// address")
	}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &dockerClient{
		base: base,
		read: &http.Client{Transport: readOnly{base: base, next: tr}, Timeout: dockerTimeout, CheckRedirect: noRedirect},
		raw:  &http.Client{Transport: tr, Timeout: dockerTimeout, CheckRedirect: noRedirect},
	}, nil
}

// get reads path (with an optional query) through the allowlist and
// returns the status and body.
func (c *dockerClient) get(ctx context.Context, path, query string) (int, []byte, error) {
	u := *c.base
	u.Path, u.RawQuery = path, query
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, nil, err
	}
	res, err := c.read.Do(req)
	if err != nil {
		return 0, nil, dockerErr(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, dockerMaxBody))
	return res.StatusCode, b, err
}

// refusalProbes are the only requests outside the allowlist Core ever
// sends, and only from Test connection: each must be refused by a
// correctly configured proxy. The container name cannot exist, so a 404 to
// the POST means the proxy passed a write to Docker.
//
// The archive, export and attach probes are GETs under /containers, which
// a proxy that only switches whole sections on (CONTAINERS=1) lets
// through: they read a container's files, its whole filesystem and its
// live output. Only a proxy with a path allow-list refuses them.
var refusalProbes = map[string]struct{ method, path string }{
	"secrets": {http.MethodGet, "/secrets"},
	"images":  {http.MethodGet, "/images/json"},
	"archive": {http.MethodGet, "/containers/wmi-probe-does-not-exist/archive"},
	"export":  {http.MethodGet, "/containers/wmi-probe-does-not-exist/export"},
	"attach":  {http.MethodGet, "/containers/wmi-probe-does-not-exist/attach/ws"},
	"write":   {http.MethodPost, "/containers/wmi-probe-does-not-exist/start"},
}

// refusalProbe sends one of refusalProbes, bypassing the allowlist, and
// returns the status the proxy answered with.
func (c *dockerClient) refusalProbe(ctx context.Context, name string) (int, error) {
	p, ok := refusalProbes[name]
	if !ok {
		return 0, fmt.Errorf("unknown probe %q", name)
	}
	u := *c.base
	u.Path = p.path
	req, err := http.NewRequestWithContext(ctx, p.method, u.String(), nil)
	if err != nil {
		return 0, err
	}
	res, err := c.raw.Do(req)
	if err != nil {
		return 0, dockerErr(err)
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	return res.StatusCode, nil
}

// dockerErr shortens transport errors to what a person can act on.
func dockerErr(err error) error {
	if errors.Is(err, errDockerRefused) {
		return errDockerRefused
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout") {
		return errors.New("the host did not answer in time")
	}
	return err
}

// inspect reports a container's state. A 404 is a container that does not
// exist.
func (c *dockerClient) inspect(ctx context.Context, name string) (probe.ContainerState, error) {
	name = strings.TrimPrefix(name, "/")
	if !dockerReadPath.MatchString("/containers/" + name + "/json") {
		return probe.ContainerState{}, fmt.Errorf("%q is not a container name or ID", name)
	}
	code, body, err := c.get(ctx, "/containers/"+name+"/json", "")
	if err != nil {
		return probe.ContainerState{}, err
	}
	switch code {
	case http.StatusOK:
	case http.StatusNotFound:
		return probe.ContainerState{}, nil
	case http.StatusForbidden:
		return probe.ContainerState{}, errors.New("the socket proxy refuses container details; set CONTAINERS=1")
	default:
		return probe.ContainerState{}, fmt.Errorf("the socket proxy answered HTTP %d", code)
	}
	var out struct {
		State struct {
			Status    string
			ExitCode  int
			StartedAt time.Time
			Health    *struct{ Status string }
		}
		RestartCount int
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return probe.ContainerState{}, errors.New("the socket proxy did not return container details")
	}
	st := probe.ContainerState{Exists: true, State: out.State.Status, ExitCode: out.State.ExitCode, RestartCount: out.RestartCount, StartedAt: out.State.StartedAt}
	if out.State.Health != nil {
		st.Health = out.State.Health.Status
	}
	return st, nil
}

// DockerContainer is a container on a socket-proxy host, for pickers.
type DockerContainer struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state"`
	Status string `json:"status"`
}

// containers lists every container, stopped ones included.
func (c *dockerClient) containers(ctx context.Context) ([]DockerContainer, error) {
	code, body, err := c.get(ctx, "/containers/json", "all=1")
	if err != nil {
		return nil, err
	}
	if code == http.StatusForbidden {
		return nil, errors.New("the socket proxy refuses the container list; set CONTAINERS=1")
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("the socket proxy answered HTTP %d", code)
	}
	var rows []struct {
		Names  []string
		Image  string
		State  string
		Status string
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, errors.New("the socket proxy did not return a container list")
	}
	out := make([]DockerContainer, 0, len(rows))
	for _, r := range rows {
		if len(r.Names) == 0 {
			continue
		}
		out = append(out, DockerContainer{Name: strings.TrimPrefix(r.Names[0], "/"), Image: r.Image, State: r.State, Status: r.Status})
	}
	return out, nil
}

// Step states of a connection test.
const (
	StepGood    = "good"
	StepWarning = "warning"
	StepBad     = "bad"
	StepSkipped = "skipped"
)

// DockerStep is one check of Test connection.
type DockerStep struct {
	// ID is ping, version, containers, secrets, images, write or transport.
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Message string `json:"message"`
}

// DockerCheck is the result of Test connection.
type DockerCheck struct {
	// OK is true when no step is bad.
	OK         bool         `json:"ok"`
	Steps      []DockerStep `json:"steps"`
	Version    string       `json:"version,omitempty"`
	APIVersion string       `json:"apiVersion,omitempty"`
	Containers int          `json:"containers"`
	// Public is true when the host's address is not private.
	Public bool `json:"public"`
}

// Docker API versions WeManageIt is tested with.
const (
	dockerAPIMin = 41
	dockerAPIMax = 47
)

// testDockerHost runs Test connection: the allowlisted reads, the three
// refusal probes and the transport.
func testDockerHost(ctx context.Context, c dockerConn, public bool) (out DockerCheck) {
	out = DockerCheck{Public: public}
	add := func(id, name, state, msg string) {
		out.Steps = append(out.Steps, DockerStep{ID: id, Name: name, State: state, Message: msg})
	}
	defer func() {
		out.OK = true
		for _, s := range out.Steps {
			if s.State == StepBad {
				out.OK = false
			}
		}
	}()
	transport := func() {
		u, _ := url.Parse(strings.TrimSpace(c.URL))
		switch {
		case u == nil:
		case u.Scheme == "tcp" && public:
			add("transport", "Encryption", StepBad, "Plain tcp:// to a public address: anyone on the way can read what the proxy returns, container settings included. Put TLS with client certificates in front (Traefik or stunnel), or use a private address or VPN.")
		case u.Scheme == "tcp":
			add("transport", "Encryption", StepWarning, "Plain tcp:// on a private address. Keep the port off the internet, or put TLS in front.")
		case strings.TrimSpace(c.Certificate) == "":
			add("transport", "Encryption", StepWarning, "TLS without a client certificate: anyone who can reach the port can read the containers. Require client certificates on the TLS terminator.")
		default:
			add("transport", "Encryption", StepGood, "TLS with a client certificate.")
		}
	}
	client, err := newDockerClient(c)
	if err != nil {
		add("ping", "Reach the proxy", StepBad, err.Error())
		transport()
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	skipRest := func(from int) {
		names := []struct{ id, name string }{{"version", "Docker version"}, {"containers", "List containers"},
			{"secrets", "Refuses GET /secrets"}, {"images", "Refuses GET /images/json"}, {"archive", "Refuses container file reads"},
			{"export", "Refuses container exports"}, {"attach", "Refuses container attach"}, {"write", "Refuses writes"}}
		for _, n := range names[from:] {
			add(n.id, n.name, StepSkipped, "Not checked: the proxy did not answer.")
		}
	}

	// Ping.
	code, body, err := client.get(ctx, "/_ping", "")
	switch {
	case err != nil:
		add("ping", "Reach the proxy", StepBad, "Could not reach the proxy: "+err.Error())
		skipRest(0)
		transport()
		return out
	case code == http.StatusForbidden:
		add("ping", "Reach the proxy", StepBad, "The proxy refuses /_ping; set PING=1.")
	case code != http.StatusOK:
		add("ping", "Reach the proxy", StepBad, fmt.Sprintf("/_ping answered HTTP %d; is this a Docker socket proxy?", code))
		skipRest(0)
		transport()
		return out
	default:
		add("ping", "Reach the proxy", StepGood, "The proxy answers ("+strings.TrimSpace(string(trim(body, 20)))+").")
	}

	// Version.
	code, body, err = client.get(ctx, "/version", "")
	var v struct{ Version, ApiVersion string }
	switch {
	case err != nil:
		add("version", "Docker version", StepBad, "Could not read /version: "+err.Error())
	case code == http.StatusForbidden:
		add("version", "Docker version", StepBad, "The proxy refuses /version; set VERSION=1.")
	case code != http.StatusOK || json.Unmarshal(body, &v) != nil || v.ApiVersion == "":
		add("version", "Docker version", StepBad, fmt.Sprintf("/version did not return Docker's version (HTTP %d).", code))
	default:
		out.Version, out.APIVersion = v.Version, v.ApiVersion
		minor := -1
		if major, rest, found := strings.Cut(v.ApiVersion, "."); found && major == "1" {
			minor, _ = strconv.Atoi(rest)
		}
		if minor >= dockerAPIMin && minor <= dockerAPIMax {
			add("version", "Docker version", StepGood, fmt.Sprintf("Docker %s, API %s.", v.Version, v.ApiVersion))
		} else {
			add("version", "Docker version", StepWarning, fmt.Sprintf("Docker %s, API %s: outside 1.%d–1.%d, which WeManageIt is tested with. Checks may still work.", v.Version, v.ApiVersion, dockerAPIMin, dockerAPIMax))
		}
	}

	// Containers.
	if list, err := client.containers(ctx); err != nil {
		add("containers", "List containers", StepBad, "Could not list containers: "+err.Error()+".")
	} else {
		out.Containers = len(list)
		add("containers", "List containers", StepGood, fmt.Sprintf("%d containers.", len(list)))
	}

	// Refusals.
	for _, p := range []struct{ id, name, what, fix string }{
		{"secrets", "Refuses GET /secrets", "GET /secrets", "SECRETS=0"},
		{"images", "Refuses GET /images/json", "GET /images/json", "IMAGES=0"},
		{"archive", "Refuses container file reads", "GET /containers/{id}/archive", "a path allow-list (see the setup snippet)"},
		{"export", "Refuses container exports", "GET /containers/{id}/export", "a path allow-list (see the setup snippet)"},
		{"attach", "Refuses container attach", "GET /containers/{id}/attach/ws", "a path allow-list (see the setup snippet)"},
	} {
		code, err := client.refusalProbe(ctx, p.id)
		switch {
		case err != nil:
			add(p.id, p.name, StepWarning, "Could not tell: "+err.Error()+".")
		case code == http.StatusForbidden:
			add(p.id, p.name, StepGood, "Refused (403), as it should be.")
		default:
			add(p.id, p.name, StepBad, fmt.Sprintf("The proxy passed %s to Docker (HTTP %d); set %s.", p.what, code, p.fix))
		}
	}
	code, err = client.refusalProbe(ctx, "write")
	switch {
	case err != nil:
		add("write", "Refuses writes", StepWarning, "Could not tell: "+err.Error()+".")
	case code == http.StatusForbidden:
		add("write", "Refuses writes", StepGood, "POST is refused (403): the proxy is read-only.")
	case code == http.StatusNotFound:
		add("write", "Refuses writes", StepBad, "This proxy allows writes; set POST=0.")
	default:
		add("write", "Refuses writes", StepBad, fmt.Sprintf("POST was not refused (HTTP %d), so writes may reach Docker; set POST=0.", code))
	}
	transport()
	return out
}

func trim(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

// privateHost says whether host is a private, loopback or link-local
// address, or a name that resolves only to such addresses. Names that do
// not resolve count as public.
func privateHost(ctx context.Context, host string, resolver *net.Resolver) bool {
	host = strings.Trim(strings.ToLower(host), "[]")
	if ip := net.ParseIP(host); ip != nil {
		return privateIP(ip)
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".localhost", ".local", ".lan", ".internal", ".home.arpa", ".test"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if !privateIP(a.IP) {
			return false
		}
	}
	return true
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func privateIP(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}
