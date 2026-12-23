package environments

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// probeTimeout bounds how long a review waits for an endpoint to answer.
const probeTimeout = 10 * time.Second

// ReviewConnection fills in what adding an environment would connect: its
// address, whether its name is free, which credentials it keeps and, when
// probe is set, whether the endpoint answers. It saves nothing; probe only
// asks for the version.
func (m *Module) ReviewConnection(ctx context.Context, in Input, probe func(ctx context.Context) (string, error)) platform.Review {
	out := platform.Review{Action: "Add Environment"}
	kind := "Docker"
	if in.Kind == "kubernetes" {
		kind = "Kubernetes"
	}
	out.Fact("Environment", in.Name)
	out.Fact("Platform", kind)
	out.Fact("Address", in.Endpoint)
	out.Fact("Tags", strings.Join(in.Tags, ", "))
	out.Change(platform.ReviewChange{Name: in.Name, Kind: "Environment", Effect: "create", Detail: in.Endpoint})

	var taken bool
	switch err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE name=$1)`, in.Name).Scan(&taken); {
	case err != nil:
		out.Check("Name is free", platform.CheckUnknown, "Could not check the name")
	case taken:
		out.Check("Name is free", platform.CheckUnmet, "An environment named "+in.Name+" exists already")
	default:
		out.Check("Name is free", platform.CheckMet, "")
	}
	var same string
	if m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE endpoint=$1 ORDER BY name LIMIT 1`, in.Endpoint).Scan(&same) == nil {
		out.Check("Address is not connected yet", platform.CheckWarning, same+" uses this address already")
	}
	if probe != nil {
		pctx, cancel := context.WithTimeout(ctx, probeTimeout)
		version, err := probe(pctx)
		cancel()
		if err != nil {
			out.Check("The endpoint answers", platform.CheckWarning, err.Error())
		} else {
			out.Check("The endpoint answers", platform.CheckMet, version)
		}
	}
	host := in.Endpoint
	if u, err := url.Parse(in.Endpoint); err == nil && u.Host != "" {
		host = u.Host
	}
	if c := in.TLS; c != nil {
		scope := "Sealed in WeManageIt; sent only to " + host
		if c.Token != "" {
			out.Uses("Bearer token", "Stored", scope)
		}
		if c.Certificate != "" {
			out.Uses("Client certificate and key", "Stored", scope)
		}
		if c.CA != "" {
			out.Uses("CA certificate", "Stored", "Verifies "+host)
		} else if in.Kind == "kubernetes" {
			out.Uses("CA certificate", "The system's authorities", "Verifies "+host)
		}
	}
	if strings.HasPrefix(in.Endpoint, "unix:") {
		out.Uses("Local engine socket", in.Endpoint, "Full control of the engine WeManageIt runs beside")
		out.Check("Local engine socket", platform.CheckWarning, "Whoever controls this environment controls WeManageIt's own host")
	}
	if kind == "Kubernetes" {
		out.Effect("People reach the cluster with the rights of these credentials, within the cluster roles set in WeManageIt")
	} else {
		out.Effect("Administrators can create, change and remove containers there")
	}
	out.Uses("Permission", "Administrator", "Environments")
	out.Runs = "WeManageIt connects and reads its state as soon as it is added"
	return out
}

// review answers with what adding an environment would do. It takes the
// body of the request that adds it.
func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Kind == "" {
		in.Kind = "docker"
	}
	in.Name = strings.TrimSpace(in.Name)
	if err := Validate(in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if strings.HasPrefix(in.Endpoint, "unix:") && !m.superAdmin(r.Context(), platform.CurrentUser(r).ID) {
		platform.Error(w, 403, "Only a super administrator can connect a server through a local engine socket")
		return
	}
	if in.Kind == "kubernetes" && in.TLS == nil {
		platform.Error(w, 400, "Kubernetes connections need a bearer token or a client certificate")
		return
	}
	if in.Kind == "docker" && strings.HasPrefix(in.Endpoint, "https:") && in.TLS == nil {
		platform.Error(w, 400, "Remote Docker connections require a CA, client certificate and private key")
		return
	}
	var probe func(ctx context.Context) (string, error)
	if m.Probe != nil {
		probe = func(ctx context.Context) (string, error) {
			return m.Probe(ctx, Environment{Name: in.Name, Endpoint: in.Endpoint, Kind: in.Kind}, in.TLS)
		}
	}
	platform.SendReview(w, m.ReviewConnection(r.Context(), in, probe))
}
