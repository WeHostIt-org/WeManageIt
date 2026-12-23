package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// unsupported names a combination of settings no engine can run, which
// each setting's own check lets through.
func unsupported(in CreateInput) error {
	if in.Network == "none" && len(in.Ports) > 0 {
		return errors.New("A container on the none network cannot publish ports. Choose another network or remove the ports")
	}
	for i, p := range in.Ports {
		for _, q := range in.Ports[:i] {
			if p.Host == q.Host && p.Protocol == q.Protocol && sameAddress(p.Bind, q.Bind) {
				return fmt.Errorf("Host port %d/%s is published twice", p.Host, p.Protocol)
			}
		}
	}
	return nil
}

// sameAddress reports whether two bind addresses overlap: the same, or one
// is every address of that family.
func sameAddress(a, b string) bool {
	x, y := net.ParseIP(a), net.ParseIP(b)
	if x == nil || y == nil {
		return a == b || a == "" || b == ""
	}
	if (x.To4() == nil) != (y.To4() == nil) {
		return false
	}
	return x.Equal(y) || x.IsUnspecified() || y.IsUnspecified()
}

func (m *Module) reviewCreate(w http.ResponseWriter, r *http.Request) { m.review(w, r, false) }
func (m *Module) reviewReplace(w http.ResponseWriter, r *http.Request) {
	m.review(w, r, true)
}

// review answers with what creating or replacing a container would do. It
// takes the body of the request itself, runs the same checks and only reads
// from the engine.
func (m *Module) review(w http.ResponseWriter, r *http.Request, replace bool) {
	if !platform.RequireRole(w, r, "admin") || (replace && !validID(w, r)) {
		return
	}
	var in struct {
		CreateInput
		Revision string `json:"revision"`
		Confirm  bool   `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Build != "" {
		image, err := m.buildImage(ctx, in.Build, r.PathValue("id"))
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		in.Image = image
	}
	resolved, err := m.resolveInput(ctx, in.CreateInput)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	config, err := BuildConfig(resolved)
	if err == nil && !replace {
		err = unsupported(resolved)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	env, tls, err := m.Environments.Get(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return
	}
	out := platform.Review{Action: "Create Container"}
	if replace {
		out.Action = "Queue Replacement"
	}
	e, err := NewEngine(ctx, env, tls, m.agentTransport())
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer e.Close()
	var old *inspection
	keys := [][2]string{{"deployment", env.ID + "/" + in.Name}}
	if replace {
		if old, err = inspectContainer(ctx, e, r.PathValue("container")); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		if in.Revision != "" && revision(old) != in.Revision {
			platform.Error(w, 409, "Container changed. Reopen the editor and review it again")
			return
		}
		if config, err = replacementConfig(old, resolved); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		keys = append(keys, gitKeys(env.ID, old)...)
	}
	out.Fact("Server", env.Name)
	out.Fact("Image", in.Image)
	if in.Network == "" {
		out.Fact("Network", "default")
	} else {
		out.Fact("Network", in.Network)
	}
	out.Fact("Restart policy", in.Restart)

	existing, listErr := reviewContainers(ctx, e)
	// An execution may still be queued for a Server that is away.
	if listErr != nil {
		out.Check("Server reachable", platform.CheckWarning, "It does not answer now, so names and ports were not checked; the execution fails if it is still away: "+listErr.Error())
	} else {
		out.Check("Server reachable", platform.CheckMet, "")
	}
	if err = m.reviewLocks(ctx, keys); err != nil {
		out.Check("Not locked to Git", platform.CheckUnmet, err.Error())
	}
	if err = env.Security.CheckContainer(env.Name, config); err != nil {
		out.Check("Allowed by the Server's restrictions", platform.CheckUnmet, err.Error())
	} else if env.Security.Any() {
		out.Check("Allowed by the Server's restrictions", platform.CheckMet, "")
	}
	if listErr == nil {
		if !replace {
			taken := slices.ContainsFunc(existing, func(c reviewContainer) bool { return slices.Contains(c.Names, "/"+in.Name) })
			detail := ""
			if taken {
				detail = "A container named " + in.Name + " already exists"
			}
			out.Check("Name is free", state(!taken, platform.CheckUnmet), detail)
		}
		if len(in.Ports) > 0 {
			clash := portClash(in.Ports, existing, old)
			// A stopped container keeps its ports until it is started.
			failed := platform.CheckUnmet
			if !in.Start {
				failed = platform.CheckWarning
			}
			out.Check("Host ports are free", state(clash == "", failed), clash)
		}
	}
	m.reviewImage(ctx, &out, e, env, in.CreateInput)
	if m.Gate != nil {
		out.Check("Vulnerability policy", platform.CheckUnknown, "The image is checked when the execution runs")
	}
	if m.DB != nil {
		var busy bool
		if m.DB.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM jobs WHERE resource=$1 AND state IN ('pending','running'))", containerResource(env.Endpoint)).Scan(&busy) == nil && busy {
			out.Check("No other container work", platform.CheckWarning, "Another container execution is queued or running on this Server; this one may be refused until it finishes")
		}
	}

	if replace {
		name := strings.TrimPrefix(old.Name, "/")
		out.Change(platform.ReviewChange{Name: name, Kind: "Container", Effect: "replace", Detail: "The current container is kept, stopped, as a backup", Where: env.Name})
	} else {
		out.Change(platform.ReviewChange{Name: in.Name, Kind: "Container", Effect: "create", Detail: in.Image, Where: env.Name})
	}
	for _, p := range in.Ports {
		detail := fmt.Sprintf("Container port %d/%s", p.Container, p.Protocol)
		if ip := net.ParseIP(p.Bind); ip != nil && ip.IsUnspecified() {
			detail += ", reachable on every address of the Server"
		}
		out.Change(platform.ReviewChange{Name: net.JoinHostPort(p.Bind, fmt.Sprint(p.Host)), Kind: "Port", Effect: "change", Detail: detail, Where: env.Name})
	}
	m.reviewMounts(ctx, &out, e, env.Name, in.Mounts, !replace)
	m.reviewNetwork(ctx, &out, e, in.Network, !replace)
	if n := len(in.Env); n > 0 {
		out.Change(platform.ReviewChange{Name: fmt.Sprintf("%d environment variables", n), Kind: "Configuration", Effect: "change", Detail: strings.Join(envNames(in.Env), ", "), Where: in.Name})
	}

	names := []string{}
	for _, name := range in.Bindings {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		out.Uses("Shared value", name, "Passed to the container as an environment variable")
	}
	out.Uses("Permission", "Administrator", env.Name)

	switch {
	case replace && old.State.Running && in.Start:
		out.Effect("The container stops while it is replaced, then the new one starts")
	case replace && old.State.Running:
		out.Effect("The container stops and stays stopped")
	}
	if replace {
		out.Effect("Volumes are kept. If the replacement fails, the current container is restored")
	}
	if in.Pull {
		out.Effect("The image is pulled first")
	}
	runs := []string{"An execution is queued now"}
	if in.Start {
		runs = append(runs, "and starts the container")
	} else {
		runs = append(runs, "and leaves the container stopped")
	}
	out.Runs = strings.Join(runs, " ")
	platform.SendReview(w, out)
}

func (m *Module) reviewLocks(ctx context.Context, keys [][2]string) error {
	if m.Guard == nil {
		return nil
	}
	for _, k := range keys {
		owner, err := m.Guard(ctx, k[0], k[1])
		if err != nil {
			return errors.New("Could not check Git-only locks")
		}
		if owner != "" {
			return errors.New(owner)
		}
	}
	return nil
}

func state(ok bool, failed string) string {
	if ok {
		return platform.CheckMet
	}
	return failed
}

type reviewContainer struct {
	ID    string `json:"Id"`
	Names []string
	Ports []struct {
		IP                      string
		PrivatePort, PublicPort int
		Type                    string
	}
}

func reviewContainers(ctx context.Context, e *Engine) ([]reviewContainer, error) {
	b, err := e.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil {
		return nil, err
	}
	var out []reviewContainer
	if json.Unmarshal(b, &out) != nil {
		return nil, errors.New("Unreadable container list")
	}
	return out, nil
}

// portClash names the first requested host port another running container
// publishes.
func portClash(ports []Port, existing []reviewContainer, old *inspection) string {
	for _, p := range ports {
		for _, c := range existing {
			if old != nil && c.ID == old.ID {
				continue
			}
			for _, q := range c.Ports {
				if q.PublicPort == p.Host && q.Type == p.Protocol && sameAddress(p.Bind, q.IP) {
					name := c.ID
					if len(c.Names) > 0 {
						name = strings.TrimPrefix(c.Names[0], "/")
					}
					return fmt.Sprintf("Host port %d/%s is used by %s", p.Host, p.Protocol, name)
				}
			}
		}
	}
	return ""
}

// missing reports an engine's "no such object" answer.
func missing(err error) bool {
	var e *EngineError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

func (m *Module) reviewImage(ctx context.Context, out *platform.Review, e *Engine, env environments.Environment, in CreateInput) {
	_, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(in.Image)+"/json", nil)
	switch {
	case err == nil && in.Pull:
		out.Check("Image available", platform.CheckMet, "On the Server already; the pull looks for a newer one")
	case err == nil:
		out.Check("Image available", platform.CheckMet, "On the Server already")
	case missing(err) && in.Pull:
		out.Check("Image available", platform.CheckUnknown, "Not on the Server yet; it is pulled from its registry")
	case missing(err):
		out.Check("Image available", platform.CheckUnmet, "Not on the Server. Pull the image before creating the container")
	default:
		out.Check("Image available", platform.CheckUnknown, "The Server did not say whether it has the image")
	}
	if !in.Pull {
		return
	}
	name := ""
	if m.RegistryAuth != nil {
		// Only the registry's name is kept; its credentials never leave Core.
		if _, name, err = m.RegistryAuth(ctx, env.ID, in.Image); err != nil {
			out.Check("Registry credentials", platform.CheckWarning, "Could not read the registry connection")
			return
		}
	}
	if name == "" {
		out.Uses("Registry", "No stored registry", "The image is pulled anonymously")
	} else {
		out.Uses("Registry", name, "Used to pull the image on "+env.Name)
	}
}

func (m *Module) reviewMounts(ctx context.Context, out *platform.Review, e *Engine, server string, mounts []Mount, create bool) {
	for _, mount := range mounts {
		detail := "Mounted at " + mount.Target
		if mount.ReadOnly {
			detail += ", read only"
		}
		change := platform.ReviewChange{Name: mount.Source, Kind: "Volume", Effect: "change", Detail: detail, Where: server}
		if mount.Type == "bind" {
			change.Kind = "Host path"
			change.Detail += ". It must exist on the Server"
		} else if create {
			if _, err := e.Call(ctx, "GET", "/volumes/"+url.PathEscape(mount.Source), nil); missing(err) {
				change.Effect = "create"
			} else if err == nil {
				change.Detail += ". The volume exists and its data is used"
			}
		}
		out.Change(change)
	}
}

func (m *Module) reviewNetwork(ctx context.Context, out *platform.Review, e *Engine, network string, create bool) {
	switch network {
	case "", "default", "bridge", "none":
		return
	}
	if !create {
		return
	}
	_, err := e.Call(ctx, "GET", "/networks/"+url.PathEscape(network), nil)
	switch {
	case err == nil:
		out.Check("Network exists", platform.CheckMet, "")
	case missing(err):
		out.Check("Network exists", platform.CheckUnmet, "There is no network named "+network+" on the Server")
	default:
		out.Check("Network exists", platform.CheckUnknown, "The Server did not say whether it has the network")
	}
}

// envNames lists the names of environment variables, never their values.
func envNames(env []string) []string {
	out := []string{}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		out = append(out, name)
	}
	return out
}

// EngineVersion asks a Docker environment that is not saved for its
// version.
func EngineVersion(ctx context.Context, env environments.Environment, c *environments.TLSCredentials) (string, error) {
	e, err := NewEngine(ctx, env, c)
	if err != nil {
		return "", err
	}
	defer e.Close()
	b, err := e.Call(ctx, "GET", "/version", nil)
	if err != nil {
		return "", err
	}
	var v struct{ Version string }
	if json.Unmarshal(b, &v) != nil || v.Version == "" {
		return "", errors.New("The endpoint did not answer like a Docker engine")
	}
	return "Docker " + v.Version, nil
}
