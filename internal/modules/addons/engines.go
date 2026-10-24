package addons

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"strings"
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
			host := params["BIND_ADDRESS"]
			if host == "" || host == "0.0.0.0" || host == "::" {
				if u, err := url.Parse(endpoint); err == nil && u.Hostname() != "" {
					host = u.Hostname()
				}
			}
			if host == "127.0.0.1" || host == "localhost" {
				e.Detail = strings.TrimSpace(e.Detail + " Listens on 127.0.0.1: reachable only when Core runs on " + i.Environment + ".")
			}
			if port := params[es.port]; host != "" && port != "" {
				e.URL = "http://" + net.JoinHostPort(host, port)
			}
			out = append(out, e)
		}
	}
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
	_ = json.Unmarshal([]byte(plain), &values)
	return values, endpoint
}
