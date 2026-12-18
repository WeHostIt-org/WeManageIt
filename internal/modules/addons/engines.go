package addons

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Engine is an installed add-on that stores telemetry, with the address
// Core reaches it on.
type Engine struct {
	Installation string // the deployment ID
	Addon        string
	Signal       string // metrics, logs or traces
	Environment  string
	URL          string
	Status       string
	Detail       string
}

// engineSignals are the add-ons the Observe workspace can store data in,
// and the port parameter Core writes to.
var engineSignals = map[string]struct{ signal, port string }{
	"victoriametrics": {"metrics", "PORT"},
	"victorialogs":    {"logs", "PORT"},
	"victoriatraces":  {"traces", "PORT"},
	"jaeger":          {"traces", "OTLP_PORT"},
	"pyroscope":       {"profiles", "PORT"},
}

// Engines lists installed telemetry engines. The address is the add-on's
// listen address, or the server's own address when it listens on all
// addresses; one that listens on 127.0.0.1 is reachable only when Core
// runs on that server.
func (m *Module) Engines(ctx context.Context) ([]Engine, error) {
	installs, err := m.installations(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []Engine
	for addon, list := range installs {
		es, ok := engineSignals[addon]
		if !ok {
			continue
		}
		for _, i := range list {
			e := Engine{Installation: i.ID, Addon: addon, Signal: es.signal, Environment: i.Environment, Status: i.Status, Detail: i.Detail}
			params, endpoint := m.deploymentValues(ctx, i.ID, i.EnvironmentID)
			var urls []string
			urls, e.Detail = address(params, endpoint, i, e.Detail, es.port)
			e.URL = urls[0]
			out = append(out, e)
		}
	}
	return out, nil
}

// address is where Core reaches an installation's ports: its listen
// address, or the server's own address when it listens on all addresses.
// It returns one URL per port ("" when unknown) and the detail, with a
// note when the add-on listens on 127.0.0.1.
func address(params map[string]string, endpoint string, i Installation, detail string, ports ...string) ([]string, string) {
	host := params["BIND_ADDRESS"]
	if host == "" || host == "0.0.0.0" || host == "::" {
		if u, err := url.Parse(endpoint); err == nil && u.Hostname() != "" {
			host = u.Hostname()
		}
	}
	if host == "127.0.0.1" || host == "localhost" {
		detail = strings.TrimSpace(detail + " Listens on 127.0.0.1: reachable only when Core runs on " + i.Environment + ".")
	}
	urls := make([]string, len(ports))
	for n, p := range ports {
		if port := params[p]; host != "" && port != "" {
			urls[n] = "http://" + net.JoinHostPort(host, port)
		}
	}
	return urls, detail
}

// Renderer is an installed Renderer add-on: a headless browser's DevTools
// address, which Core drives to draw dashboards as PNG or PDF.
type Renderer struct {
	Installation string
	Environment  string
	URL          string
	Status       string
	Detail       string
}

// Renderers lists installed Renderer add-ons.
func (m *Module) Renderers(ctx context.Context) ([]Renderer, error) {
	installs, err := m.installations(ctx, "renderer")
	if err != nil {
		return nil, err
	}
	var out []Renderer
	for _, i := range installs["renderer"] {
		r := Renderer{Installation: i.ID, Environment: i.Environment, Status: i.Status}
		params, endpoint := m.deploymentValues(ctx, i.ID, i.EnvironmentID)
		var urls []string
		urls, r.Detail = address(params, endpoint, i, i.Detail, "PORT")
		r.URL = urls[0]
		// The DevTools port has no password: whoever reaches it drives the
		// browser, and with it a drawing's credential. Core does not use a
		// renderer that listens on every address or on a public one.
		if !privateListen(ctx, params["BIND_ADDRESS"]) {
			r.URL, r.Status = "", RendererExposed
			r.Detail = strings.TrimSpace(r.Detail + " " + RendererExposedDetail)
		}
		out = append(out, r)
	}
	return out, nil
}

// Gateway is an installed guacd add-on: the address Core reaches it on
// for graphical Remote Access sessions (RDP and VNC), "" when Core does
// not use it. guacd runs alone on an internal network (SUBNET): Source is
// its fixed address there, the one address the relay takes connections
// from, and Relay the network's first address, on Core's host. Local says
// the add-on runs on Core's own host (its server's Docker is Core's local
// socket), the only place Core reaches guacd without TLS.
type Gateway struct {
	Installation string
	Name         string
	Environment  string
	Address      string
	Local        bool
	Source       string
	Relay        string
	Status       string
	Detail       string
}

// GatewayExposedDetail says why Core does not use a guacd whose network
// is not private: guacd has no password, and whoever reaches it can open
// connections to any address.
const GatewayExposedDetail = "Not used: guacd has no password and its network is not a private one. Use a private network, such as the default 172.31.248.0/29."

// Gateways lists installed guacd add-ons.
func (m *Module) Gateways(ctx context.Context) ([]Gateway, error) {
	installs, err := m.installations(ctx, "guacd")
	if err != nil {
		return nil, err
	}
	out := []Gateway{}
	for _, i := range installs["guacd"] {
		g := Gateway{Installation: i.ID, Name: i.Name, Environment: i.Environment, Status: i.Status, Detail: i.Detail}
		params, endpoint := m.deploymentValues(ctx, i.ID, i.EnvironmentID)
		g.Local = strings.HasPrefix(endpoint, "unix:")
		prefix, perr := netip.ParsePrefix(strings.TrimSpace(params["SUBNET"]))
		addr, aerr := netip.ParseAddr(strings.TrimSpace(params["GUACD_ADDRESS"]))
		switch {
		case perr != nil || aerr != nil || !prefix.Contains(addr):
			g.Detail = strings.TrimSpace(g.Detail + " Its network or address is not set; reinstall it.")
		case !prefix.Addr().IsPrivate():
			g.Status = RendererExposed
			g.Detail = strings.TrimSpace(g.Detail + " " + GatewayExposedDetail)
		default:
			g.Address = net.JoinHostPort(addr.String(), "4822")
			g.Source = addr.String()
			g.Relay = prefix.Masked().Addr().Next().String()
			if !g.Local {
				g.Detail = strings.TrimSpace(g.Detail + " Runs on another server than Core: Core reaches it only over TLS with a pinned certificate, and needs a route to its network.")
			}
		}
		out = append(out, g)
	}
	return out, nil
}

// RendererExposed is the status of a Renderer whose DevTools port listens
// on every address or a public one; Core does not drive it.
const (
	RendererExposed       = "exposed"
	RendererExposedDetail = "Not used: its DevTools port has no password and listens on every address or a public one. Set the listen address to 127.0.0.1 or a private address only Core reaches."
)

// privateListen says whether a listen address reaches only this host or a
// private network: loopback, private (RFC 1918, ULA) or link-local
// addresses, or a name that resolves only to them. Every address (empty,
// 0.0.0.0, ::) and public addresses are not.
func privateListen(ctx context.Context, host string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	private := func(ip net.IP) bool {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	if ip := net.ParseIP(host); ip != nil {
		return private(ip)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if !private(a.IP) {
			return false
		}
	}
	return true
}

// Collector is an installed telemetry collector (the Alloy Gateway): the
// addresses of its OTLP gRPC and HTTP receivers, and the configuration
// Core rendered for it. Config holds no secrets.
type Collector struct {
	Installation  string
	Addon         string
	Name          string
	Environment   string
	EnvironmentID string
	Status        string
	Detail        string
	GRPC          string
	HTTP          string
	Config        string
	// Values are its shown parameters, without passwords.
	Values map[string]string
}

// collectorPorts are the collector add-ons, with their OTLP gRPC and HTTP
// port parameters.
var collectorPorts = map[string][2]string{"alloy-gateway": {"OTLP_GRPC_PORT", "OTLP_HTTP_PORT"}}

// Collectors lists installed collectors.
func (m *Module) Collectors(ctx context.Context) ([]Collector, error) {
	installs, err := m.installations(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []Collector
	for addon, list := range installs {
		ports, ok := collectorPorts[addon]
		if !ok {
			continue
		}
		a, _ := m.find(addon)
		for _, i := range list {
			c := Collector{Installation: i.ID, Addon: addon, Name: i.Name, Environment: i.Environment, EnvironmentID: i.EnvironmentID, Status: i.Status, Values: map[string]string{}}
			params, endpoint := m.deploymentValues(ctx, i.ID, i.EnvironmentID)
			var urls []string
			urls, c.Detail = address(params, endpoint, i, i.Detail, ports[0], ports[1])
			c.GRPC, c.HTTP, c.Config = urls[0], urls[1], params["ALLOY_CONFIG"]
			for _, p := range a.Parameters {
				if p.Type != "password" && !slices.Contains(a.Provided, p.Name) {
					c.Values[p.Name] = params[p.Name]
				}
			}
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Collector) int { return strings.Compare(a.Name+a.Installation, b.Name+b.Installation) })
	return out, nil
}

// deploymentValues opens an installation's parameters and its server's
// endpoint.
func (m *Module) deploymentValues(ctx context.Context, deployment, environment string) (map[string]string, string) {
	var sealed, endpoint string
	_ = m.DB.QueryRow(ctx, `SELECT d.parameters, e.endpoint FROM app_deployments d JOIN environments e ON e.id=d.environment_id WHERE d.id::text=$1`, deployment).Scan(&sealed, &endpoint)
	values := map[string]string{}
	if sealed == "" || m.Templates == nil || m.Templates.Vault == nil {
		return values, endpoint
	}
	plain, err := m.Templates.Vault.Open(sealed)
	if err != nil {
		return values, endpoint
	}
	return storedValues(plain), endpoint
}

// storedValues reads the values of an opened deployment, which stores
// {"values": {...}, "rendered": "..."}.
func storedValues(plain string) map[string]string {
	var stored struct {
		Values map[string]string `json:"values"`
	}
	if json.Unmarshal([]byte(plain), &stored) != nil || stored.Values == nil {
		return map[string]string{}
	}
	return stored.Values
}
