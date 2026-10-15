package swarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

func (m *Module) registerNetworks(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/swarms/{id}/networks", m.listNetworks)
	mux.HandleFunc("POST /api/swarms/{id}/networks", m.createNetwork)
	mux.HandleFunc("GET /api/swarms/{id}/networks/{network}", m.inspectNetwork)
	mux.HandleFunc("DELETE /api/swarms/{id}/networks/{network}", m.removeNetwork)
	mux.HandleFunc("GET /api/swarms/{id}/volumes", m.listVolumes)
	mux.HandleFunc("POST /api/swarms/{id}/volumes", m.createVolume)
	mux.HandleFunc("PUT /api/swarms/{id}/volumes/{volume}", m.updateVolume)
	mux.HandleFunc("DELETE /api/swarms/{id}/volumes/{volume}", m.removeVolume)
}

// Network is a Swarm-scoped network, usually an overlay network spanning
// the nodes.
type Network struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Attachable bool   `json:"attachable"`
	Internal   bool   `json:"internal"`
	Encrypted  bool   `json:"encrypted"`
	// Ingress is the routing mesh's network.
	Ingress  bool              `json:"ingress"`
	Subnets  []Subnet          `json:"subnets"`
	Labels   map[string]string `json:"labels"`
	Options  map[string]string `json:"options"`
	Stack    string            `json:"stack,omitempty"`
	Services []string          `json:"services"`
	Created  string            `json:"created"`
}

// Subnet is an IPAM pool.
type Subnet struct {
	Subnet  string `json:"subnet"`
	Gateway string `json:"gateway,omitempty"`
}

// NetworkInput creates an overlay network.
type NetworkInput struct {
	Name string `json:"name"`
	// Driver defaults to overlay.
	Driver string `json:"driver"`
	// Attachable lets standalone containers join, not only services.
	Attachable bool `json:"attachable"`
	Internal   bool `json:"internal"`
	// Encrypted encrypts traffic between nodes (IPsec).
	Encrypted bool              `json:"encrypted"`
	Subnets   []Subnet          `json:"subnets"`
	Labels    map[string]string `json:"labels"`
	Options   map[string]string `json:"options"`
}

type rawNetwork struct {
	ID         string `json:"Id"`
	Name       string
	Driver     string
	Scope      string
	Internal   bool
	Attachable bool
	Ingress    bool
	Created    string
	IPAM       struct {
		Config []struct{ Subnet, Gateway string }
	}
	Options map[string]string
	Labels  map[string]string
}

var networkDriver = regexp.MustCompile(`^[a-z0-9][a-z0-9_./:-]{0,63}$`)

func (m *Module) listNetworks(w http.ResponseWriter, r *http.Request) {
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var raw []rawNetwork
	if err := call(r.Context(), c.Engine, "GET", "/networks", nil, &raw); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	services, err := m.services(r.Context(), c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	attached := map[string][]string{}
	for _, s := range services {
		tt, _ := s.Spec["TaskTemplate"].(map[string]any)
		nets := anyList(tt["Networks"])
		if len(nets) == 0 {
			nets = anyList(s.Spec["Networks"])
		}
		for _, n := range nets {
			attached[str(n["Target"])] = append(attached[str(n["Target"])], str(s.Spec["Name"]))
		}
		// Services publishing through the routing mesh use ingress.
		if endpoint, ok := s.Spec["EndpointSpec"].(map[string]any); ok {
			for _, p := range anyList(endpoint["Ports"]) {
				if str(p["PublishMode"]) != "host" {
					attached["ingress"] = append(attached["ingress"], str(s.Spec["Name"]))
					break
				}
			}
		}
	}
	out := []Network{}
	for _, n := range raw {
		if n.Scope != "swarm" {
			continue
		}
		net := Network{ID: n.ID, Name: n.Name, Driver: n.Driver, Attachable: n.Attachable, Internal: n.Internal, Ingress: n.Ingress || n.Name == "ingress",
			Labels: n.Labels, Options: n.Options, Created: n.Created, Subnets: []Subnet{}, Services: []string{}}
		if net.Labels == nil {
			net.Labels = map[string]string{}
		}
		if net.Options == nil {
			net.Options = map[string]string{}
		}
		_, net.Encrypted = net.Options["encrypted"]
		net.Stack = net.Labels[StackLabel]
		for _, cfg := range n.IPAM.Config {
			net.Subnets = append(net.Subnets, Subnet{Subnet: cfg.Subnet, Gateway: cfg.Gateway})
		}
		seen := map[string]bool{}
		for _, key := range []string{n.ID, n.Name} {
			for _, s := range attached[key] {
				if !seen[s] {
					seen[s] = true
					net.Services = append(net.Services, s)
				}
			}
		}
		sort.Strings(net.Services)
		out = append(out, net)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ingress != out[j].Ingress {
			return out[i].Ingress
		}
		return out[i].Name < out[j].Name
	})
	platform.JSON(w, 200, out)
}

func (in *NetworkInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if !objectRef.MatchString(in.Name) || in.Name == "ingress" {
		return errors.New("Use a network name of letters, digits, ., _ and - (not ingress)")
	}
	if in.Driver == "" {
		in.Driver = "overlay"
	}
	if !networkDriver.MatchString(in.Driver) {
		return errors.New("Enter a valid driver, such as overlay")
	}
	if len(in.Subnets) > 8 {
		return errors.New("Use at most 8 subnets")
	}
	for _, s := range in.Subnets {
		_, cidr, err := net.ParseCIDR(s.Subnet)
		if err != nil {
			return fmt.Errorf("%q is not a subnet in CIDR form, such as 10.20.0.0/24", s.Subnet)
		}
		if s.Gateway != "" {
			if ip := net.ParseIP(s.Gateway); ip == nil || !cidr.Contains(ip) {
				return fmt.Errorf("The gateway %s must be an address inside %s", s.Gateway, s.Subnet)
			}
		}
	}
	if err := validLabels(in.Labels); err != nil {
		return err
	}
	if err := validLabels(in.Options); err != nil {
		return errors.New("Driver options are not valid")
	}
	return nil
}

func (m *Module) createNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in NetworkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	options := map[string]string{}
	for k, v := range in.Options {
		options[k] = v
	}
	if in.Encrypted {
		options["encrypted"] = ""
	}
	config := []map[string]string{}
	for _, s := range in.Subnets {
		cfg := map[string]string{"Subnet": s.Subnet}
		if s.Gateway != "" {
			cfg["Gateway"] = s.Gateway
		}
		config = append(config, cfg)
	}
	labels := in.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	body := map[string]any{"Name": in.Name, "Driver": in.Driver, "Scope": "swarm", "Attachable": in.Attachable, "Internal": in.Internal, "CheckDuplicate": true,
		"Options": options, "Labels": labels, "IPAM": map[string]any{"Driver": "default", "Config": config}}
	var out struct {
		ID      string `json:"Id"`
		Warning string
	}
	resource := c.Swarm.ID + "/network/" + in.Name
	if err := call(r.Context(), c.Engine, "POST", "/networks/create", body, &out); err != nil {
		platform.Audit(m.DB, r, "swarm.network.create", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.network.create", resource, "success")
	platform.JSON(w, 201, map[string]string{"id": out.ID, "warning": out.Warning})
}

func networkPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	ref := r.PathValue("network")
	if !objectRef.MatchString(ref) {
		platform.Error(w, 400, "Invalid network")
		return "", false
	}
	return "/networks/" + url.PathEscape(ref), true
}

func (m *Module) inspectNetwork(w http.ResponseWriter, r *http.Request) {
	p, ok := networkPath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var raw json.RawMessage
	if err := call(r.Context(), c.Engine, "GET", p, nil, &raw); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.JSON(w, 200, raw)
}

func (m *Module) removeNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, ok := networkPath(w, r)
	if !ok {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	var n rawNetwork
	if err := call(r.Context(), c.Engine, "GET", p, nil, &n); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	if n.Ingress || n.Name == "ingress" {
		platform.Error(w, 400, "The ingress network carries the routing mesh and is not removed from here")
		return
	}
	if n.Scope != "swarm" {
		platform.Error(w, 400, n.Name+" is a local network of the manager; manage it on its server's Networks page")
		return
	}
	resource := c.Swarm.ID + "/network/" + n.Name
	if err := call(r.Context(), c.Engine, "DELETE", "/networks/"+url.PathEscape(n.ID), nil, nil); err != nil {
		platform.Audit(m.DB, r, "swarm.network.remove", resource, "failure")
		status, message := engineStatus(err), err.Error()
		if status == 409 || strings.Contains(message, "in use") || strings.Contains(message, "active endpoints") {
			status, message = 409, "Detach the services using this network first ("+message+")"
		}
		platform.Error(w, status, message)
		return
	}
	platform.Audit(m.DB, r, "swarm.network.remove", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Volume is a Swarm cluster volume (a CSI volume the Swarm schedules).
type Volume struct {
	Name          string `json:"name"`
	ID            string `json:"id"`
	Driver        string `json:"driver"`
	Group         string `json:"group,omitempty"`
	Scope         string `json:"scope"`
	Sharing       string `json:"sharing"`
	Availability  string `json:"availability"`
	RequiredBytes int64  `json:"requiredBytes,omitempty"`
	LimitBytes    int64  `json:"limitBytes,omitempty"`
	CapacityBytes int64  `json:"capacityBytes,omitempty"`
	// Published lists the nodes the volume is published to, with state.
	Published []Publish         `json:"published"`
	Labels    map[string]string `json:"labels"`
	Services  []string          `json:"services"`
	Version   int               `json:"version"`
	CreatedAt string            `json:"createdAt"`
}

// Publish is a cluster volume's state on one node.
type Publish struct {
	Node  string `json:"node"`
	State string `json:"state"`
}

// MountedVolume is a named local volume services mount: each node running
// a task has its own copy.
type MountedVolume struct {
	Name     string   `json:"name"`
	Services []string `json:"services"`
}

// Volumes are a Swarm's cluster volumes and the local volumes its services
// mount.
type Volumes struct {
	Cluster []Volume        `json:"cluster"`
	Local   []MountedVolume `json:"local"`
	// Supported is false when the manager's Docker is older than API 1.42
	// (Docker 23), which added cluster volumes.
	Supported bool `json:"supported"`
}

// VolumeInput creates a cluster volume.
type VolumeInput struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
	// Group lets services ask for any volume of the group.
	Group string `json:"group"`
	// Scope is single (one node at a time) or multi.
	Scope string `json:"scope"`
	// Sharing is none, readonly, onewriter or all.
	Sharing       string            `json:"sharing"`
	Availability  string            `json:"availability"`
	RequiredBytes int64             `json:"requiredBytes"`
	LimitBytes    int64             `json:"limitBytes"`
	Options       map[string]string `json:"options"`
	Labels        map[string]string `json:"labels"`
}

// VolumeAvailability changes whether a cluster volume can be used.
type VolumeAvailability struct {
	// Availability is active, pause (no new tasks) or drain (tasks moved
	// off, so it can be removed).
	Availability string `json:"availability"`
}

type rawVolume struct {
	Name          string
	Driver        string
	Labels        map[string]string
	CreatedAt     string
	ClusterVolume *struct {
		ID      string
		Version struct{ Index int }
		Spec    struct {
			Group      string
			AccessMode struct {
				Scope   string
				Sharing string
			}
			CapacityRange *struct{ RequiredBytes, LimitBytes int64 }
			Availability  string
		}
		Info *struct {
			CapacityBytes int64
		}
		PublishStatus []struct {
			NodeID string
			State  string
		}
	}
}

func (c *Conn) apiMinor() int {
	_, minor, _ := strings.Cut(c.APIVersion, ".")
	n, _ := strconv.Atoi(minor)
	return n
}

func mounts(services []rawService) (map[string][]string, map[string]bool) {
	users, cluster := map[string][]string{}, map[string]bool{}
	for _, s := range services {
		tt, _ := s.Spec["TaskTemplate"].(map[string]any)
		cs, _ := tt["ContainerSpec"].(map[string]any)
		for _, mt := range anyList(cs["Mounts"]) {
			kind, source := str(mt["Type"]), str(mt["Source"])
			if source == "" || (kind != "volume" && kind != "cluster") {
				continue
			}
			users[source] = append(users[source], str(s.Spec["Name"]))
			if kind == "cluster" {
				cluster[source] = true
			}
		}
	}
	return users, cluster
}

func (m *Module) listVolumes(w http.ResponseWriter, r *http.Request) {
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	ctx := r.Context()
	services, err := m.services(ctx, c)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	used, clusterMounts := mounts(services)
	out := Volumes{Cluster: []Volume{}, Local: []MountedVolume{}, Supported: c.apiMinor() >= 42}
	if out.Supported {
		var list struct{ Volumes []rawVolume }
		if err := call(ctx, c.Engine, "GET", "/volumes", nil, &list); err != nil {
			platform.Error(w, engineStatus(err), err.Error())
			return
		}
		hosts := map[string]string{}
		var nodes []rawNode
		if call(ctx, c.Engine, "GET", "/nodes", nil, &nodes) == nil {
			for _, n := range nodes {
				hosts[n.ID] = n.Description.Hostname
			}
		}
		for _, v := range list.Volumes {
			cv := v.ClusterVolume
			if cv == nil {
				continue
			}
			vol := Volume{Name: v.Name, ID: cv.ID, Driver: v.Driver, Group: cv.Spec.Group, Scope: cv.Spec.AccessMode.Scope, Sharing: cv.Spec.AccessMode.Sharing,
				Availability: cv.Spec.Availability, Labels: v.Labels, Services: used[v.Name], Version: cv.Version.Index, CreatedAt: v.CreatedAt, Published: []Publish{}}
			if vol.Labels == nil {
				vol.Labels = map[string]string{}
			}
			if vol.Services == nil {
				vol.Services = []string{}
			}
			if cv.Spec.CapacityRange != nil {
				vol.RequiredBytes, vol.LimitBytes = cv.Spec.CapacityRange.RequiredBytes, cv.Spec.CapacityRange.LimitBytes
			}
			if cv.Info != nil {
				vol.CapacityBytes = cv.Info.CapacityBytes
			}
			for _, p := range cv.PublishStatus {
				node := hosts[p.NodeID]
				if node == "" {
					node = p.NodeID
				}
				vol.Published = append(vol.Published, Publish{Node: node, State: p.State})
			}
			out.Cluster = append(out.Cluster, vol)
			delete(used, v.Name)
		}
	}
	for name, users := range used {
		if clusterMounts[name] {
			continue
		}
		sort.Strings(users)
		out.Local = append(out.Local, MountedVolume{Name: name, Services: users})
	}
	sort.Slice(out.Cluster, func(i, j int) bool { return out.Cluster[i].Name < out.Cluster[j].Name })
	sort.Slice(out.Local, func(i, j int) bool { return out.Local[i].Name < out.Local[j].Name })
	platform.JSON(w, 200, out)
}

func (in *VolumeInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if !objectRef.MatchString(in.Name) {
		return errors.New("Use a volume name of letters, digits, ., _ and -")
	}
	if !networkDriver.MatchString(in.Driver) {
		return errors.New("Enter the CSI plugin's name, such as democratic-csi:latest")
	}
	if in.Group != "" && !objectRef.MatchString(in.Group) {
		return errors.New("Use a group name of letters, digits, ., _ and -")
	}
	if in.Scope == "" {
		in.Scope = "single"
	}
	if in.Sharing == "" {
		in.Sharing = "none"
	}
	if in.Availability == "" {
		in.Availability = "active"
	}
	if in.Scope != "single" && in.Scope != "multi" {
		return errors.New("Scope is single or multi")
	}
	switch in.Sharing {
	case "none", "readonly", "onewriter", "all":
	default:
		return errors.New("Sharing is none, readonly, onewriter or all")
	}
	switch in.Availability {
	case "active", "pause", "drain":
	default:
		return errors.New("Availability is active, pause or drain")
	}
	if in.RequiredBytes < 0 || in.LimitBytes < 0 || (in.LimitBytes > 0 && in.RequiredBytes > in.LimitBytes) {
		return errors.New("The required size cannot exceed the limit")
	}
	if err := validLabels(in.Labels); err != nil {
		return err
	}
	if err := validLabels(in.Options); err != nil {
		return errors.New("Driver options are not valid")
	}
	return nil
}

func (m *Module) createVolume(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VolumeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	if c.apiMinor() < 42 {
		platform.Error(w, 409, "Cluster volumes need Docker 23 or later on the manager")
		return
	}
	spec := map[string]any{"AccessMode": map[string]any{"Scope": in.Scope, "Sharing": in.Sharing, "MountVolume": map[string]any{}}, "Availability": in.Availability}
	if in.Group != "" {
		spec["Group"] = in.Group
	}
	if in.RequiredBytes > 0 || in.LimitBytes > 0 {
		spec["CapacityRange"] = map[string]any{"RequiredBytes": in.RequiredBytes, "LimitBytes": in.LimitBytes}
	}
	labels := in.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	body := map[string]any{"Name": in.Name, "Driver": in.Driver, "DriverOpts": in.Options, "Labels": labels, "ClusterVolumeSpec": spec}
	resource := c.Swarm.ID + "/volume/" + in.Name
	if err := call(r.Context(), c.Engine, "POST", "/volumes/create", body, nil); err != nil {
		platform.Audit(m.DB, r, "swarm.volume.create", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.volume.create", resource, "success")
	platform.JSON(w, 201, map[string]string{"name": in.Name})
}

func (m *Module) clusterVolume(w http.ResponseWriter, r *http.Request, c *Conn) (rawVolume, bool) {
	ref := r.PathValue("volume")
	if !objectRef.MatchString(ref) {
		platform.Error(w, 400, "Invalid volume")
		return rawVolume{}, false
	}
	var v rawVolume
	if err := call(r.Context(), c.Engine, "GET", "/volumes/"+url.PathEscape(ref), nil, &v); err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return v, false
	}
	if v.ClusterVolume == nil {
		platform.Error(w, 400, v.Name+" is a local volume on the manager, not a cluster volume")
		return v, false
	}
	return v, true
}

// updateVolume changes a cluster volume's availability, the only setting
// Docker lets change.
func (m *Module) updateVolume(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in VolumeAvailability
	if !platform.Decode(w, r, &in) {
		return
	}
	switch in.Availability {
	case "active", "pause", "drain":
	default:
		platform.Error(w, 400, "Availability is active, pause or drain")
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	v, ok := m.clusterVolume(w, r, c)
	if !ok {
		return
	}
	spec := map[string]any{"Group": v.ClusterVolume.Spec.Group, "AccessMode": map[string]any{"Scope": v.ClusterVolume.Spec.AccessMode.Scope, "Sharing": v.ClusterVolume.Spec.AccessMode.Sharing, "MountVolume": map[string]any{}},
		"Availability": in.Availability}
	if cr := v.ClusterVolume.Spec.CapacityRange; cr != nil {
		spec["CapacityRange"] = map[string]any{"RequiredBytes": cr.RequiredBytes, "LimitBytes": cr.LimitBytes}
	}
	resource := c.Swarm.ID + "/volume/" + v.Name
	if err := call(r.Context(), c.Engine, "PUT", "/volumes/"+url.PathEscape(v.Name)+"?version="+strconv.Itoa(v.ClusterVolume.Version.Index), map[string]any{"Spec": spec}, nil); err != nil {
		platform.Audit(m.DB, r, "swarm.volume.update", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.volume.update", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeVolume(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c := m.conn(w, r)
	if c == nil {
		return
	}
	defer c.Close()
	v, ok := m.clusterVolume(w, r, c)
	if !ok {
		return
	}
	force := r.URL.Query().Get("force") == "1"
	if v.ClusterVolume.Spec.Availability != "drain" && !force {
		platform.Error(w, 409, "Drain the volume first so no task uses it, or remove it by force")
		return
	}
	resource := c.Swarm.ID + "/volume/" + v.Name
	if err := call(r.Context(), c.Engine, "DELETE", "/volumes/"+url.PathEscape(v.Name)+"?force="+strconv.FormatBool(force), nil, nil); err != nil {
		platform.Audit(m.DB, r, "swarm.volume.remove", resource, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "swarm.volume.remove", resource, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
