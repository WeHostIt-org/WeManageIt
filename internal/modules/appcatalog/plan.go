package appcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// InstallInput installs an app. Its options say what WeManageIt sets up
// around it; each one can be left out.
type InstallInput struct {
	EnvironmentID string            `json:"environmentId"`
	Name          string            `json:"name"`
	Values        map[string]string `json:"values"`
	// Accept lists the risks accepted, by ID.
	Accept  []string `json:"accept"`
	Options Options  `json:"options"`
}

// Options are what is wired to an app.
type Options struct {
	// Address is the server's address people reach its ports at.
	Address string        `json:"address"`
	Domain  DomainOption  `json:"domain"`
	Monitor MonitorOption `json:"monitor"`
	Backup  BackupOption  `json:"backup"`
	// Tile shows the app on the Start page.
	Tile bool `json:"tile"`
	// Limits caps the memory and processor of services without limits.
	Limits bool `json:"limits"`
}

// DomainOption gives the app a host name: through a proxy plugin (router),
// or through labels a proxy on the server reads (labels).
type DomainOption struct {
	Mode   string `json:"mode"`
	Host   string `json:"host"`
	Router string `json:"router"`
	// Network, EntryPoint and CertResolver are the label proxy's own.
	Network      string `json:"network"`
	EntryPoint   string `json:"entryPoint"`
	CertResolver string `json:"certResolver"`
}

// MonitorOption checks the app from Status.
type MonitorOption struct {
	Enabled  bool     `json:"enabled"`
	Alerters []string `json:"alerters"`
}

// BackupOption makes a backup policy when a repository is chosen.
type BackupOption struct {
	RepositoryID string `json:"repositoryId"`
	Schedule     string `json:"schedule"`
	Timezone     string `json:"timezone"`
}

var (
	hostName   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	plainHost  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	proxyName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
	errNotRead = errors.New("The server's containers could not be read")
)

// check normalises the options and refuses ones that make no sense for
// the app.
func (o *Options) check(a *appmanifest.Manifest) error {
	o.Address, o.Domain.Host = strings.TrimSpace(o.Address), strings.ToLower(strings.TrimSuffix(strings.TrimSpace(o.Domain.Host), "."))
	if o.Address != "" && net.ParseIP(o.Address) == nil && !plainHost.MatchString(o.Address) {
		return errors.New("Server address: enter a host name or an IP address, without http:// or a port")
	}
	if o.Domain.Mode == "" {
		o.Domain.Mode = "none"
	}
	switch o.Domain.Mode {
	case "none":
		o.Domain = DomainOption{Mode: "none"}
	case "router", "labels":
		if a.Web == nil {
			return errors.New("This app has no web address to give a domain to")
		}
		if len(o.Domain.Host) > 253 || !hostName.MatchString(o.Domain.Host) {
			return errors.New("Domain: enter a full host name, such as files.example.com")
		}
		if o.Domain.Mode == "router" {
			if o.Domain.Router == "" || len(o.Domain.Router) > 200 {
				return errors.New("Domain: choose the proxy that serves it")
			}
			if o.Address == "" {
				return errors.New("Server address: the proxy needs it to reach the app")
			}
			o.Domain.Network, o.Domain.EntryPoint, o.Domain.CertResolver = "", "", ""
			break
		}
		o.Domain.Router = ""
		if o.Domain.EntryPoint == "" {
			o.Domain.EntryPoint = "websecure"
		}
		if !proxyName.MatchString(o.Domain.Network) || !proxyName.MatchString(o.Domain.EntryPoint) || (o.Domain.CertResolver != "" && !proxyName.MatchString(o.Domain.CertResolver)) {
			return errors.New("Domain: enter the proxy's network, entry point and certificate resolver by name")
		}
	default:
		return errors.New("Domain: choose none, a proxy or labels")
	}
	if a.Web == nil {
		o.Monitor.Enabled, o.Tile = false, false
	}
	if o.Monitor.Alerters == nil {
		o.Monitor.Alerters = []string{}
	}
	if len(o.Monitor.Alerters) > 50 || slices.ContainsFunc(o.Monitor.Alerters, func(s string) bool { return !uuidPattern.MatchString(s) }) {
		return errors.New("Monitor: choose existing Alerters")
	}
	if o.Backup.RepositoryID != "" {
		if !uuidPattern.MatchString(o.Backup.RepositoryID) {
			return errors.New("Backup: choose a repository")
		}
		if o.Backup.Schedule == "" {
			o.Backup.Schedule = "0 3 * * *"
		}
		if o.Backup.Timezone == "" {
			o.Backup.Timezone = "UTC"
		}
		if !printable(o.Backup.Schedule, 100) || !printable(o.Backup.Timezone, 64) {
			return errors.New("Backup: enter a schedule such as 0 3 * * *")
		}
	} else {
		o.Backup = BackupOption{}
	}
	return nil
}

// built is an app with its values in it, ready to deploy.
type built struct {
	manifest   *appmanifest.Manifest
	values     map[string]string
	generated  []string
	rendered   string
	inspection appmanifest.Inspection
	// url is where people open it; target where a proxy reaches it.
	url, target string
}

// build renders an app. The definition is inspected with the values in it,
// before WeManageIt adds its own labels, so nothing entered can add what
// the manifest did not have without being reported.
func build(id, name string, a *appmanifest.Manifest, entered map[string]string, o Options) (built, error) {
	b := built{manifest: a}
	var err error
	if b.values, b.generated, err = a.Resolve(entered); err != nil {
		return b, err
	}
	host := o.Address
	if host == "" {
		host = "localhost"
	}
	if a.Web != nil {
		b.target = "http://" + net.JoinHostPort(host, b.values[a.Web.PortVariable])
		b.url = b.target
	} else {
		b.target = "http://" + host
	}
	if o.Domain.Mode != "none" {
		b.url, host = "https://"+o.Domain.Host, o.Domain.Host
	}
	all := map[string]string{"APP_NAME": name, "APP_URL": b.url, "APP_HOST": host}
	if b.url == "" {
		all["APP_URL"] = b.target
	}
	for k, v := range b.values {
		all[k] = v
	}
	if b.rendered, err = a.Render(all); err != nil {
		return b, err
	}
	if b.inspection, err = appmanifest.Inspect(b.rendered); err != nil {
		return b, err
	}
	if o.Limits {
		if b.rendered, err = a.Limit(b.rendered); err != nil {
			return b, err
		}
	}
	if b.rendered, err = appmanifest.Label(b.rendered, "", map[string]string{"wemanageit.app": id}); err != nil || a.Web == nil {
		return b, err
	}
	labels := map[string]string{"wemanageit.web.url": b.url + strings.TrimSuffix(a.Web.Path, "/"), "wemanageit.web.name": a.Name}
	if o.Domain.Mode == "labels" {
		r, s := "traefik.http.routers."+name, "traefik.http.services."+name
		labels["traefik.enable"], labels["traefik.docker.network"] = "true", o.Domain.Network
		labels[r+".rule"], labels[r+".entrypoints"], labels[r+".tls"] = "Host(`"+o.Domain.Host+"`)", o.Domain.EntryPoint, "true"
		if o.Domain.CertResolver != "" {
			labels[r+".tls.certresolver"] = o.Domain.CertResolver
		}
		labels[s+".loadbalancer.server.port"] = strconv.Itoa(a.Web.Port)
	}
	if b.rendered, err = appmanifest.Label(b.rendered, a.Web.Service, labels); err == nil && o.Domain.Mode == "labels" {
		b.rendered, err = appmanifest.Join(b.rendered, a.Web.Service, o.Domain.Network)
	}
	return b, err
}

// container is what the catalog reads of an engine's container.
type container struct {
	Names  []string
	State  string
	Status string
	Labels map[string]string
	Ports  []struct {
		PublicPort int
		Type       string
	}
}

func (m *Module) containers(ctx context.Context, env string) ([]container, error) {
	if m.Containers == nil {
		return nil, errNotRead
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	rows, err := m.Containers(ctx, env)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(rows)
	var out []container
	if json.Unmarshal(raw, &out) != nil {
		return nil, errNotRead
	}
	return out, nil
}

func (c container) project() string { return c.Labels["com.docker.compose.project"] }

func (c container) name() string {
	if len(c.Names) > 0 {
		return strings.TrimPrefix(c.Names[0], "/")
	}
	return "a container"
}

// plan checks an install, or a change of an installed app (own), and
// describes it. Everything that would refuse it is an unmet check.
func (m *Module) plan(ctx context.Context, id string, f found, in *InstallInput, own *install) (built, platform.Review) {
	v := platform.Review{Action: "Install App", Runs: "Installs the app now, as an execution you can follow."}
	a := f.manifest
	v.Fact("App", a.Name+" "+a.Version)
	v.Fact("Catalog", f.name)
	var server, kind string
	if !uuidPattern.MatchString(in.EnvironmentID) || m.DB.QueryRow(ctx, `SELECT name,kind FROM environments WHERE id=$1`, in.EnvironmentID).Scan(&server, &kind) != nil {
		v.Check("Server", platform.CheckUnmet, "Choose a server")
		return built{}, v
	}
	v.Fact("Server", server)
	if kind == "kubernetes" {
		v.Check("Server", platform.CheckUnmet, "Apps run on Docker servers; "+server+" is a Kubernetes cluster")
		return built{}, v
	}
	in.Name = strings.TrimSpace(in.Name)
	if !stacks.ValidProject(in.Name) {
		v.Check("Name", platform.CheckUnmet, "Use lower-case letters, digits, dashes and underscores")
		return built{}, v
	}
	v.Fact("Name", in.Name)
	running, readErr := m.containers(ctx, in.EnvironmentID)
	if own == nil {
		_, saved, err := m.Stacks.Saved(ctx, in.EnvironmentID, in.Name)
		var used bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM appcat_installs WHERE environment_id=$1 AND name=$2 AND state<>'removed')`, in.EnvironmentID, in.Name).Scan(&used)
		if err != nil || saved || used || slices.ContainsFunc(running, func(c container) bool { return c.project() == in.Name }) {
			v.Check("Name", platform.CheckUnmet, "A Stack named "+in.Name+" is already on "+server)
		} else {
			v.Check("Name", platform.CheckMet, in.Name+" is free on "+server)
		}
	}
	if err := in.Options.check(a); err != nil {
		v.Check("Options", platform.CheckUnmet, err.Error())
		return built{}, v
	}
	b, err := build(id, in.Name, a, in.Values, in.Options)
	if err != nil {
		v.Check("Settings", platform.CheckUnmet, err.Error())
		return b, v
	}
	v.Check("Settings", platform.CheckMet, "Every setting has a value the app accepts")
	m.planRisks(&v, b, in.Accept)
	m.planPorts(&v, b, in, server, running, readErr)
	for _, need := range a.Requires {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM appcat_installs WHERE environment_id=$1 AND app=$2 AND state='active')`, in.EnvironmentID, need).Scan(&ok)
		if ok {
			v.Check("Needs "+need, platform.CheckMet, "It runs on "+server+" and is used as it is")
		} else {
			v.Check("Needs "+need, platform.CheckUnmet, "Install "+need+" on "+server+" first")
		}
	}
	if m.Policy != nil {
		found, err := m.Policy(ctx, in.EnvironmentID, b.rendered)
		switch {
		case err != nil:
			v.Check("Governance", platform.CheckUnmet, "The server's policies could not be checked")
		case len(found) > 0:
			msgs := []string{}
			for _, x := range found {
				msgs = append(msgs, strings.TrimSpace(x.Resource+": "+x.Message))
			}
			v.Check("Governance", platform.CheckUnmet, strings.Join(msgs, "; "))
		default:
			v.Check("Governance", platform.CheckMet, "Allowed by the server's policies")
		}
	}
	m.planRoom(ctx, &v, a, in.EnvironmentID, server)
	if own == nil {
		m.planWiring(ctx, &v, b, in, server)
	}
	return b, v
}

func (m *Module) planRisks(v *platform.Review, b built, accept []string) {
	for _, i := range b.inspection.Images {
		v.Change(platform.ReviewChange{Name: i.Service, Kind: "Service", Effect: "create", Detail: i.Image})
	}
	for _, r := range b.inspection.Risks {
		label, state := r.Service+": "+r.Detail, platform.CheckWarning
		if r.Level == "danger" {
			if slices.Contains(accept, r.ID) {
				v.Check("Accepted Risk", platform.CheckWarning, label)
				continue
			}
			state = platform.CheckUnmet
			label += ". Accept this risk to go on"
		}
		v.Check(map[string]string{"danger": "Risk", "notice": "Image"}[r.Level], state, label)
	}
	if !slices.ContainsFunc(b.inspection.Risks, func(r appmanifest.Risk) bool { return strings.HasPrefix(r.Code, "image-") }) {
		v.Check("Images", platform.CheckMet, "Every image is pinned by its digest")
	}
}

func (m *Module) planPorts(v *platform.Review, b built, in *InstallInput, server string, running []container, readErr error) {
	if len(b.inspection.Ports) == 0 {
		return
	}
	seen := map[string]bool{}
	for _, p := range b.inspection.Ports {
		k := strconv.Itoa(p.Published) + "/" + p.Protocol
		if seen[k] {
			v.Check("Port "+k, platform.CheckUnmet, "Two services publish it")
		}
		seen[k] = true
	}
	if readErr != nil {
		v.Check("Ports", platform.CheckUnknown, "The containers on "+server+" could not be read, so a port in use would only show when the app starts")
		return
	}
	clash := false
	for _, c := range running {
		if c.project() == in.Name {
			continue
		}
		for _, p := range c.Ports {
			if k := strconv.Itoa(p.PublicPort) + "/" + p.Type; p.PublicPort > 0 && seen[k] {
				seen[k], clash = false, true
				v.Check("Port "+k, platform.CheckUnmet, c.name()+" uses it on "+server)
			}
		}
	}
	if !clash {
		v.Check("Ports", platform.CheckMet, "No container on "+server+" uses the app's ports")
	}
}

// planRoom compares the app's suggestions with what the server last
// reported free.
func (m *Module) planRoom(ctx context.Context, v *platform.Review, a *appmanifest.Manifest, env, server string) {
	if a.Resources.MemoryMB == 0 && a.Resources.DiskGB == 0 {
		return
	}
	want := fmt.Sprintf("%s suggests %d MB of memory and %d GB of disk", a.Name, a.Resources.MemoryMB, a.Resources.DiskGB)
	var memory, disk float64
	err := m.DB.QueryRow(ctx, `SELECT (memory_total-memory_used)::float8,(disk_total-disk_used)::float8 FROM host_metrics_live WHERE environment_id=$1 AND at>now()-interval '15 minutes' AND memory_total>0 ORDER BY at DESC LIMIT 1`, env).Scan(&memory, &disk)
	if err != nil {
		v.Check("Room", platform.CheckUnknown, want+"; "+server+" has not reported what is free")
		return
	}
	have := fmt.Sprintf("; %s has %.0f MB and %.0f GB free", server, memory/(1<<20), disk/(1<<30))
	if memory < float64(a.Resources.MemoryMB)*(1<<20) || disk < float64(a.Resources.DiskGB)*(1<<30) {
		v.Check("Room", platform.CheckWarning, want+have)
		return
	}
	v.Check("Room", platform.CheckMet, want+have)
}

func (m *Module) planWiring(ctx context.Context, v *platform.Review, b built, in *InstallInput, server string) {
	o := in.Options
	if len(b.generated) > 0 {
		v.Uses("Generated Secrets", strings.Join(b.generated, ", "), "Kept sealed in WeManageIt")
	}
	for _, x := range b.inspection.Volumes {
		v.Change(platform.ReviewChange{Name: in.Name + "_" + x, Kind: "Volume", Effect: "create", Where: server})
	}
	switch o.Domain.Mode {
	case "router":
		var routers []Router
		if m.Routers != nil {
			routers, _ = m.Routers(ctx)
		}
		i := slices.IndexFunc(routers, func(r Router) bool { return r.ID == o.Domain.Router })
		if i < 0 {
			v.Check("Domain", platform.CheckUnmet, "That proxy connection is no longer there")
			break
		}
		v.Change(platform.ReviewChange{Name: o.Domain.Host, Kind: "Route", Effect: "create", Detail: "To " + b.target, Where: routers[i].Name})
	case "labels":
		v.Change(platform.ReviewChange{Name: o.Domain.Host, Kind: "Route", Effect: "create", Detail: "Labels for the proxy on the network " + o.Domain.Network, Where: server})
	}
	if o.Domain.Mode != "none" {
		var other string
		if m.DB.QueryRow(ctx, `SELECT name FROM appcat_installs WHERE state<>'removed' AND options->'domain'->>'host'=$1 LIMIT 1`, o.Domain.Host).Scan(&other) == nil {
			v.Check("Domain", platform.CheckUnmet, other+" already uses "+o.Domain.Host)
		}
	}
	if o.Monitor.Enabled {
		if m.serves("uptime") {
			v.Change(platform.ReviewChange{Name: monitorName(b.manifest, in.Name), Kind: "Monitor", Effect: "create", Detail: "Checks " + b.url + b.manifest.Web.HealthPath + " every minute"})
		} else {
			v.Check("Monitor", platform.CheckUnmet, "This edition has no monitors")
		}
	}
	if id := o.Backup.RepositoryID; id != "" {
		var repo string
		err := m.DB.QueryRow(ctx, `SELECT name FROM backup_repositories WHERE id=$1`, id).Scan(&repo)
		switch {
		case !m.serves("backuppolicies"):
			v.Check("Backup", platform.CheckUnmet, "This edition has no backup policies")
		case errors.Is(err, pgx.ErrNoRows) || err != nil:
			v.Check("Backup", platform.CheckUnmet, "That backup repository is no longer there")
		case !m.hasAgent(ctx, in.EnvironmentID):
			v.Check("Backup", platform.CheckUnmet, "Backup policies need a Linux server running the WeManageIt agent")
		case len(b.manifest.Backup.Volumes)+len(b.manifest.Backup.Dumps) == 0:
			v.Check("Backup", platform.CheckUnmet, "This app names nothing to back up")
		default:
			v.Change(platform.ReviewChange{Name: policyName(in.Name), Kind: "Backup Policy", Effect: "create", Detail: "To " + repo + ", " + o.Backup.Schedule})
		}
	} else if len(b.manifest.Backup.Volumes)+len(b.manifest.Backup.Dumps) > 0 {
		v.Effect("The app's data is not backed up until you add a backup policy.")
	}
	if o.Domain.Mode == "none" && len(b.inspection.Ports) > 0 {
		v.Effect("Anyone who reaches " + server + " can open the app's ports.")
	}
}

// hasAgent tells whether the server runs the agent, which backup policies need.
func (m *Module) hasAgent(ctx context.Context, env string) bool {
	var ok bool
	err := m.DB.QueryRow(ctx, `SELECT endpoint LIKE 'agent://%' FROM environments WHERE id=$1`, env).Scan(&ok)
	return err == nil && ok
}

func monitorName(a *appmanifest.Manifest, name string) string { return a.Name + " (" + name + ")" }
func policyName(name string) string                           { return "App " + name }

func (m *Module) decodeInstall(w http.ResponseWriter, r *http.Request) (InstallInput, bool) {
	var in InstallInput
	if !platform.Decode(w, r, &in) {
		return in, false
	}
	return in, true
}

func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	f, ok := m.app(w, r)
	if !ok {
		return
	}
	in, ok := m.decodeInstall(w, r)
	if !ok {
		return
	}
	_, v := m.plan(r.Context(), platform.ID(), f, &in, nil)
	platform.SendReview(w, v)
}

// refused is what an install that a check refuses answers.
func refused(v platform.Review) string {
	for _, c := range v.Prerequisites {
		if c.State == platform.CheckUnmet {
			return c.Label + ": " + c.Detail
		}
	}
	return "The app cannot be installed"
}
