package containers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"wemanageit/internal/platform"
)

// Network is one Docker network on an engine.
type Network struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Scope      string            `json:"scope"`
	Internal   bool              `json:"internal"`
	Attachable bool              `json:"attachable"`
	IPv6       bool              `json:"ipv6"`
	Subnets    []NetworkSubnet   `json:"subnets"`
	Options    map[string]string `json:"options"`
	Labels     map[string]string `json:"labels"`
	// Predefined networks (bridge, host, none) cannot be removed.
	Predefined bool               `json:"predefined"`
	Containers []NetworkContainer `json:"containers"`
	Created    string             `json:"created"`
}

// NetworkSubnet is one IPAM pool.
type NetworkSubnet struct {
	Subnet  string `json:"subnet"`
	Gateway string `json:"gateway,omitempty"`
	IPRange string `json:"ipRange,omitempty"`
}

// NetworkContainer is a container attached to a network.
type NetworkContainer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	IPv4 string `json:"ipv4"`
	IPv6 string `json:"ipv6,omitempty"`
	MAC  string `json:"mac,omitempty"`
}

// NetworkInput creates a network.
type NetworkInput struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Internal   bool              `json:"internal"`
	Attachable bool              `json:"attachable"`
	IPv6       bool              `json:"ipv6"`
	Subnets    []NetworkSubnet   `json:"subnets"`
	Options    map[string]string `json:"options"`
	Labels     map[string]string `json:"labels"`
}

// NetworkConnection connects or disconnects a container.
type NetworkConnection struct {
	Container string   `json:"container"`
	Aliases   []string `json:"aliases"`
	IPv4      string   `json:"ipv4"`
	IPv6      string   `json:"ipv6"`
	// Force disconnects even when the container is not running cleanly.
	Force bool `json:"force"`
}

var (
	networkName   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	networkRef    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	containerRef  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	optionKey     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-/]{0,127}$`)
	networkDriver = regexp.MustCompile(`^[a-z0-9][a-z0-9_./:-]{0,63}$`)
)

// predefined networks are created by the engine and cannot be removed;
// podman is Podman's default network.
var predefined = map[string]bool{"bridge": true, "host": true, "none": true, "podman": true}

type rawNetwork struct {
	ID         string `json:"Id"`
	Name       string
	Driver     string
	Scope      string
	Internal   bool
	Attachable bool
	EnableIPv6 bool
	Created    string
	IPAM       struct {
		Config []struct {
			Subnet  string
			Gateway string
			IPRange string
		}
	}
	Options    map[string]string
	Labels     map[string]string
	Containers map[string]struct {
		Name        string
		IPv4Address string
		IPv6Address string
		MacAddress  string
	}
}

func (r rawNetwork) network() Network {
	n := Network{ID: r.ID, Name: r.Name, Driver: r.Driver, Scope: r.Scope, Internal: r.Internal, Attachable: r.Attachable, IPv6: r.EnableIPv6,
		Options: r.Options, Labels: r.Labels, Predefined: predefined[r.Name], Created: r.Created, Subnets: []NetworkSubnet{}, Containers: []NetworkContainer{}}
	if n.Options == nil {
		n.Options = map[string]string{}
	}
	if n.Labels == nil {
		n.Labels = map[string]string{}
	}
	for _, c := range r.IPAM.Config {
		n.Subnets = append(n.Subnets, NetworkSubnet{Subnet: c.Subnet, Gateway: c.Gateway, IPRange: c.IPRange})
	}
	for id, c := range r.Containers {
		n.Containers = append(n.Containers, NetworkContainer{ID: id, Name: c.Name, IPv4: c.IPv4Address, IPv6: c.IPv6Address, MAC: c.MacAddress})
	}
	sort.Slice(n.Containers, func(i, j int) bool { return n.Containers[i].Name < n.Containers[j].Name })
	return n
}

// engineStatus maps an engine error to an HTTP status.
func engineStatus(err error) int {
	var e *EngineError
	if errors.As(err, &e) {
		switch e.Status {
		case 400, 403, 404, 409:
			return e.Status
		}
	}
	return 502
}

// listNetworks lists networks with their attached containers. The list
// endpoint omits containers, so each network is inspected.
func (m *Module) listNetworks(w http.ResponseWriter, r *http.Request) {
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/networks", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var list []rawNetwork
	if json.Unmarshal(b, &list) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	inspectNetworks(r.Context(), e, list)
	out := []Network{}
	for _, item := range list {
		out = append(out, item.network())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Predefined != out[j].Predefined {
			return !out[i].Predefined
		}
		return out[i].Name < out[j].Name
	})
	platform.JSON(w, 200, out)
}

// inspectNetworks replaces each listed network with its inspection, which
// names its containers; a network that cannot be inspected keeps what the
// list said. Four run at a time: an agent runs four operations at once.
func inspectNetworks(ctx context.Context, e *Engine, list []rawNetwork) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i := range list {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if detail, err := e.Call(ctx, "GET", "/networks/"+url.PathEscape(list[i].ID), nil); err == nil {
				var full rawNetwork
				if json.Unmarshal(detail, &full) == nil {
					list[i] = full
				}
			}
		}()
	}
	wg.Wait()
}

func networkPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	ref := r.PathValue("network")
	if !networkRef.MatchString(ref) {
		platform.Error(w, 400, "Invalid network")
		return "", false
	}
	return "/networks/" + url.PathEscape(ref), true
}

// inspectNetwork returns Docker's raw network inspection.
func (m *Module) inspectNetwork(w http.ResponseWriter, r *http.Request) {
	path, ok := networkPath(w, r)
	if !ok {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", path, nil)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.JSON(w, 200, json.RawMessage(b))
}

func (in *NetworkInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if !networkName.MatchString(in.Name) || predefined[in.Name] {
		return errors.New("Use a network name of letters, digits, ., _ and - (not bridge, host or none)")
	}
	if in.Driver == "" {
		in.Driver = "bridge"
	}
	if !networkDriver.MatchString(in.Driver) {
		return errors.New("Enter a valid driver, such as bridge, macvlan or ipvlan")
	}
	if len(in.Subnets) > 8 {
		return errors.New("Use at most 8 subnets")
	}
	for _, s := range in.Subnets {
		_, cidr, err := net.ParseCIDR(s.Subnet)
		if err != nil {
			return fmt.Errorf("%q is not a subnet in CIDR form, such as 172.30.0.0/16", s.Subnet)
		}
		if s.Gateway != "" {
			if ip := net.ParseIP(s.Gateway); ip == nil || !cidr.Contains(ip) {
				return fmt.Errorf("The gateway %s must be an address inside %s", s.Gateway, s.Subnet)
			}
		}
		if s.IPRange != "" {
			_, r, err := net.ParseCIDR(s.IPRange)
			if err != nil || !cidr.Contains(r.IP) {
				return fmt.Errorf("The IP range %s must be a CIDR inside %s", s.IPRange, s.Subnet)
			}
		}
	}
	for _, m := range []map[string]string{in.Options, in.Labels} {
		if len(m) > 64 {
			return errors.New("Use at most 64 options and 64 labels")
		}
		for k, v := range m {
			if !optionKey.MatchString(k) || len(v) > 1024 || strings.ContainsAny(v, "\x00\r\n") {
				return fmt.Errorf("Option or label %q is not valid", k)
			}
		}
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
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	config := []map[string]string{}
	for _, s := range in.Subnets {
		c := map[string]string{"Subnet": s.Subnet}
		if s.Gateway != "" {
			c["Gateway"] = s.Gateway
		}
		if s.IPRange != "" {
			c["IPRange"] = s.IPRange
		}
		config = append(config, c)
	}
	body := map[string]any{"Name": in.Name, "Driver": in.Driver, "Internal": in.Internal, "Attachable": in.Attachable, "EnableIPv6": in.IPv6,
		"Options": in.Options, "Labels": in.Labels, "CheckDuplicate": true, "IPAM": map[string]any{"Driver": "default", "Config": config}}
	b, err := e.Call(r.Context(), "POST", "/networks/create", body)
	if err != nil {
		platform.Audit(m.DB, r, "network.create", in.Name, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	var created struct {
		ID      string `json:"Id"`
		Warning string
	}
	_ = json.Unmarshal(b, &created)
	platform.Audit(m.DB, r, "network.create", r.PathValue("id")+"/"+in.Name, "success")
	platform.JSON(w, 201, map[string]string{"id": created.ID, "warning": created.Warning})
}

func (m *Module) removeNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	path, ok := networkPath(w, r)
	if !ok {
		return
	}
	if predefined[r.PathValue("network")] {
		platform.Error(w, 400, "The engine's predefined networks cannot be removed")
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	if _, err := e.Call(r.Context(), "DELETE", path, nil); err != nil {
		platform.Audit(m.DB, r, "network.remove", r.PathValue("network"), "failure")
		status := engineStatus(err)
		message := err.Error()
		if status == 403 || strings.Contains(message, "active endpoints") {
			status, message = 409, "Disconnect the containers attached to this network first ("+message+")"
		}
		platform.Error(w, status, message)
		return
	}
	platform.Audit(m.DB, r, "network.remove", r.PathValue("id")+"/"+r.PathValue("network"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// pruneNetworks removes every network no container uses.
func (m *Module) pruneNetworks(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "POST", "/networks/prune", nil)
	if err != nil {
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	var out struct {
		NetworksDeleted []string `json:"NetworksDeleted"`
	}
	_ = json.Unmarshal(b, &out)
	if out.NetworksDeleted == nil {
		out.NetworksDeleted = []string{}
	}
	platform.Audit(m.DB, r, "network.prune", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string][]string{"removed": out.NetworksDeleted})
}

// connectNetwork connects or disconnects a container (action connect or
// disconnect), optionally with aliases and fixed addresses.
func (m *Module) connectNetwork(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	path, ok := networkPath(w, r)
	if !ok {
		return
	}
	action := r.PathValue("action")
	if action != "connect" && action != "disconnect" {
		platform.Error(w, 404, "Unknown network action")
		return
	}
	var in NetworkConnection
	if !platform.Decode(w, r, &in) {
		return
	}
	if !containerRef.MatchString(in.Container) || len(in.Aliases) > 16 {
		platform.Error(w, 400, "Choose a container (and at most 16 aliases)")
		return
	}
	for _, a := range in.Aliases {
		if !networkName.MatchString(a) {
			platform.Error(w, 400, "Invalid alias "+a)
			return
		}
	}
	for _, ip := range []string{in.IPv4, in.IPv6} {
		if ip != "" && net.ParseIP(ip) == nil {
			platform.Error(w, 400, "Invalid address "+ip)
			return
		}
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	body := map[string]any{"Container": in.Container}
	if action == "connect" {
		endpoint := map[string]any{"Aliases": in.Aliases}
		if in.IPv4 != "" || in.IPv6 != "" {
			endpoint["IPAMConfig"] = map[string]string{"IPv4Address": in.IPv4, "IPv6Address": in.IPv6}
		}
		body["EndpointConfig"] = endpoint
	} else {
		body["Force"] = in.Force
	}
	if _, err := e.Call(r.Context(), "POST", path+"/"+action, body); err != nil {
		platform.Audit(m.DB, r, "network."+action, r.PathValue("network")+"/"+in.Container, "failure")
		platform.Error(w, engineStatus(err), err.Error())
		return
	}
	platform.Audit(m.DB, r, "network."+action, r.PathValue("id")+"/"+r.PathValue("network")+"/"+in.Container, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
