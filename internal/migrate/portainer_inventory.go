package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
)

// PortainerClient reads a Portainer instance through its API with an
// access token (My account → Access tokens; use an administrator's token).
type PortainerClient struct {
	HTTP    *http.Client
	Address string
	Token   string
}

func (p PortainerClient) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(p.Address, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", p.Token)
	res, err := p.HTTP.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("cannot reach Portainer: %w", err)
	}
	defer res.Body.Close()
	if err := redirected("Portainer", res); err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		var e struct{ Message, Details string }
		_ = json.Unmarshal(body, &e)
		return fmt.Errorf("Portainer returned %d for %s: %s", res.StatusCode, path, strings.TrimSpace(e.Message+" "+e.Details))
	}
	return json.Unmarshal(body, out)
}

// portainerKinds maps Portainer environment types.
var portainerKinds = map[int][2]string{
	1: {"docker", "Docker API"}, 2: {"docker", "Portainer agent"}, 3: {"other", "Azure ACI"},
	4: {"docker", "Portainer Edge agent"}, 5: {"kubernetes", "Kubernetes (local)"}, 6: {"kubernetes", "Portainer agent on Kubernetes"},
	7: {"kubernetes", "Portainer Edge agent on Kubernetes"},
}

var portainerRegistries = map[int]string{1: "quay", 2: "azure", 3: "custom", 4: "gitlab", 5: "custom", 6: "dockerhub", 7: "ecr", 8: "ghcr"}

// Inventory reads everything an import needs.
func (p PortainerClient) Inventory(ctx context.Context) (Inventory, error) {
	base, err := url.Parse(strings.TrimRight(p.Address, "/"))
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return Inventory{}, fmt.Errorf("the Portainer address must be an http or https URL")
	}
	inv := Inventory{Source: "portainer", Address: base.String()}
	var endpoints []struct {
		ID      int    `json:"Id"`
		Name    string `json:"Name"`
		Type    int    `json:"Type"`
		URL     string `json:"URL"`
		GroupID int    `json:"GroupId"`
		TagIDs  []int  `json:"TagIds"`
	}
	if err := p.get(ctx, "/api/endpoints", &endpoints); err != nil {
		return inv, err
	}
	var tags []struct {
		ID   int    `json:"ID"`
		Name string `json:"Name"`
	}
	_ = p.get(ctx, "/api/tags", &tags)
	tagNames := map[int]string{}
	for _, t := range tags {
		tagNames[t.ID] = t.Name
	}
	var groups []struct {
		ID   int    `json:"Id"`
		Name string `json:"Name"`
	}
	_ = p.get(ctx, "/api/endpoint_groups", &groups)
	groupNames := map[int]string{}
	for _, g := range groups {
		if g.ID != 1 { // 1 is Unassigned.
			groupNames[g.ID] = g.Name
		}
	}
	names := map[int]string{}
	docker := map[int]bool{}
	for _, e := range endpoints {
		kind := portainerKinds[e.Type]
		if kind[0] == "" {
			kind = [2]string{"other", fmt.Sprintf("type %d", e.Type)}
		}
		srv := Server{Name: e.Name, Kind: kind[0], Connection: kind[1]}
		if e.URL != "" && e.Type == 1 {
			srv.Connection += " at " + e.URL
		}
		for _, id := range e.TagIDs {
			if n := tagNames[id]; n != "" {
				srv.Tags = append(srv.Tags, n)
			}
		}
		if g := groupNames[e.GroupID]; g != "" {
			srv.Tags = append(srv.Tags, g)
		}
		names[e.ID] = e.Name
		docker[e.ID] = kind[0] == "docker"
		inv.Servers = append(inv.Servers, srv)
	}
	var registries []struct {
		Name           string `json:"Name"`
		Type           int    `json:"Type"`
		URL            string `json:"URL"`
		Authentication bool   `json:"Authentication"`
		Username       string `json:"Username"`
	}
	if err := p.get(ctx, "/api/registries", &registries); err != nil {
		inv.note("Registries could not be read: %v", err)
	}
	for _, r := range registries {
		if !r.Authentication || r.Username == "" {
			inv.note("Registry %s has no credentials and is not needed for public pulls; it is not imported", r.Name)
			continue
		}
		address := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(r.URL, "https://"), "http://"), "/")
		provider := portainerRegistries[r.Type]
		if provider == "" {
			provider = RegistryProvider(address)
		}
		inv.Registries = append(inv.Registries, Registry{Name: r.Name, Provider: provider, Address: address, Username: r.Username})
	}
	var users []struct {
		Username string `json:"Username"`
		Role     int    `json:"Role"`
	}
	if err := p.get(ctx, "/api/users", &users); err != nil {
		inv.note("Users could not be read: %v", err)
	}
	for _, u := range users {
		inv.Users = append(inv.Users, User{Username: u.Username, Admin: u.Role == 1, Enabled: true})
	}
	var settings struct {
		AuthenticationMethod int `json:"AuthenticationMethod"`
		LDAPSettings         struct {
			URL string `json:"URL"`
		} `json:"LDAPSettings"`
		OAuthSettings struct {
			AuthorizationURI string `json:"AuthorizationURI"`
			ClientID         string `json:"ClientID"`
		} `json:"OAuthSettings"`
	}
	if p.get(ctx, "/api/settings", &settings) == nil {
		switch settings.AuthenticationMethod {
		case 2:
			inv.note("Portainer signs users in with LDAP (%s); add an LDAP provider under Security → Identity providers", settings.LDAPSettings.URL)
		case 3:
			inv.note("Portainer signs users in with OAuth (client %s at %s); add an OIDC provider under Security → Identity providers", settings.OAuthSettings.ClientID, settings.OAuthSettings.AuthorizationURI)
		}
	}
	var stacks []struct {
		ID         int    `json:"Id"`
		Name       string `json:"Name"`
		Type       int    `json:"Type"`
		EndpointID int    `json:"EndpointId"`
		Status     int    `json:"Status"`
		Env        []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"Env"`
		GitConfig *struct {
			URL            string `json:"URL"`
			ReferenceName  string `json:"ReferenceName"`
			ConfigFilePath string `json:"ConfigFilePath"`
			Authentication *struct {
				Username string `json:"Username"`
			} `json:"Authentication"`
		} `json:"GitConfig"`
		AdditionalFiles []string `json:"AdditionalFiles"`
		AutoUpdate      *struct {
			Interval string `json:"Interval"`
			Webhook  string `json:"Webhook"`
		} `json:"AutoUpdate"`
	}
	if err := p.get(ctx, "/api/stacks", &stacks); err != nil {
		return inv, err
	}
	projects := map[int]map[string]bool{}
	for _, s := range stacks {
		if s.Type != 2 {
			inv.note("Stack %s is a %s stack and is not imported", s.Name, map[int]string{1: "Swarm", 3: "Kubernetes"}[s.Type])
			continue
		}
		server, ok := names[s.EndpointID]
		if !ok {
			inv.note("Stack %s belongs to an unknown environment and is not imported", s.Name)
			continue
		}
		if projects[s.EndpointID] == nil {
			projects[s.EndpointID] = map[string]bool{}
		}
		projects[s.EndpointID][s.Name] = true
		stack := InvStack{Name: s.Name, Server: server, Project: s.Name, Running: s.Status == 1}
		for _, e := range s.Env {
			stack.EnvFile += e.Name + "=" + e.Value + "\n"
		}
		if g := s.GitConfig; g != nil && g.URL != "" {
			u, err := url.Parse(g.URL)
			if err != nil || u.Scheme != "https" {
				inv.note("Stack %s reads %s, which is not an HTTPS Git URL; it is not imported", s.Name, g.URL)
				continue
			}
			branch := strings.TrimPrefix(g.ReferenceName, "refs/heads/")
			if branch == "" || strings.HasPrefix(branch, "refs/") {
				inv.note("Stack %s follows %q; its repository is imported on main, so set the branch", s.Name, g.ReferenceName)
				branch = "main"
			}
			account := ""
			if g.Authentication != nil && g.Authentication.Username != "" {
				account = inv.gitAccount(u.Host, g.Authentication.Username, "")
			}
			stack.Repo = inv.gitRepo(s.Name, g.URL, branch, "", account, Meta{})
			stack.File = g.ConfigFilePath
			if stack.File == "" {
				stack.File = "docker-compose.yml"
			}
			stack.File = path.Clean(stack.File)
			// Portainer runs Compose at the repository root with every file.
			stack.Files = []string{stack.File}
			for _, extra := range s.AdditionalFiles {
				stack.Files = append(stack.Files, path.Clean(extra))
			}
			if len(stack.Files) > 8 {
				inv.note("Stack %s combines %d Compose files; a Git Stack uses at most 8, so the first 8 are imported. Merge the rest into them", s.Name, len(stack.Files))
				stack.Files = stack.Files[:8]
			}
			if s.AutoUpdate != nil && (s.AutoUpdate.Interval != "" || s.AutoUpdate.Webhook != "") {
				inv.note("Stack %s updates automatically from Git; turn on polling or the webhook in the Git Stack's settings", s.Name)
			}
		} else {
			var file struct {
				StackFileContent string `json:"StackFileContent"`
			}
			if err := p.get(ctx, fmt.Sprintf("/api/stacks/%d/file", s.ID), &file); err != nil {
				inv.note("Stack %s: its Compose file could not be read: %v", s.Name, err)
				continue
			}
			stack.Compose = file.StackFileContent
		}
		inv.Stacks = append(inv.Stacks, stack)
	}
	for _, extra := range []struct{ path, label string }{{"/api/custom_templates", "custom template"}, {"/api/edge_stacks", "Edge stack"}, {"/api/edge_groups", "Edge group"}} {
		var list []json.RawMessage
		if p.get(ctx, extra.path, &list) == nil && len(list) > 0 {
			inv.note("%d Portainer %s(s) have no WeManageIt equivalent and are not imported", len(list), extra.label)
		}
	}
	// Docker objects outside Compose, from each reachable Docker environment.
	ids := make([]int, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		if !docker[id] {
			continue
		}
		if err := p.dockerObjects(ctx, &inv, id, names[id], projects[id]); err != nil {
			inv.note("Containers, networks and volumes on %s could not be read: %v", names[id], err)
		}
	}
	inv.Sort()
	return inv, nil
}

type labelled struct {
	Labels map[string]string `json:"Labels"`
}

func composeLabelled(labels map[string]string) bool {
	for k := range labels {
		if strings.HasPrefix(k, "com.docker.compose.") || strings.HasPrefix(k, "com.docker.stack.") || strings.HasPrefix(k, "com.docker.swarm.") {
			return true
		}
	}
	return false
}

func (p PortainerClient) dockerObjects(ctx context.Context, inv *Inventory, id int, server string, projects map[string]bool) error {
	prefix := fmt.Sprintf("/api/endpoints/%d/docker", id)
	var networks []struct {
		labelled
		Name       string            `json:"Name"`
		Driver     string            `json:"Driver"`
		Internal   bool              `json:"Internal"`
		Attachable bool              `json:"Attachable"`
		EnableIPv6 bool              `json:"EnableIPv6"`
		Options    map[string]string `json:"Options"`
		IPAM       struct {
			Config []struct {
				Subnet  string `json:"Subnet"`
				Gateway string `json:"Gateway"`
			} `json:"Config"`
		} `json:"IPAM"`
	}
	if err := p.get(ctx, prefix+"/networks", &networks); err != nil {
		return err
	}
	for _, n := range networks {
		if defaultNetwork(n.Name) || composeLabelled(n.Labels) || composeOwned(n.Name, projects) || n.Driver == "overlay" {
			continue
		}
		net := Network{Server: server, Name: n.Name, Driver: n.Driver, Internal: n.Internal, Attachable: n.Attachable, IPv6: n.EnableIPv6, Options: n.Options, Labels: n.Labels}
		if len(n.IPAM.Config) > 0 {
			net.Subnet, net.Gateway = n.IPAM.Config[0].Subnet, n.IPAM.Config[0].Gateway
		}
		inv.Networks = append(inv.Networks, net)
	}
	var volumes struct {
		Volumes []struct {
			labelled
			Name    string            `json:"Name"`
			Driver  string            `json:"Driver"`
			Options map[string]string `json:"Options"`
		} `json:"Volumes"`
	}
	if err := p.get(ctx, prefix+"/volumes", &volumes); err != nil {
		return err
	}
	for _, v := range volumes.Volumes {
		if anonymousVolume.MatchString(v.Name) || composeLabelled(v.Labels) || composeOwned(v.Name, projects) {
			continue
		}
		if _, anon := v.Labels["com.docker.volume.anonymous"]; anon {
			continue
		}
		inv.Volumes = append(inv.Volumes, Volume{Server: server, Name: v.Name, Driver: v.Driver, Options: v.Options, Labels: v.Labels})
	}
	var containers []struct {
		ID     string            `json:"Id"`
		Labels map[string]string `json:"Labels"`
	}
	if err := p.get(ctx, prefix+"/containers/json?all=1", &containers); err != nil {
		return err
	}
	for _, c := range containers {
		if composeLabelled(c.Labels) || c.Labels["io.portainer.agent"] != "" {
			continue
		}
		var detail Inspection
		if err := p.get(ctx, prefix+"/containers/"+c.ID+"/json", &detail); err != nil {
			inv.note("Container %s on %s could not be inspected: %v", c.ID[:min(12, len(c.ID))], server, err)
			continue
		}
		if strings.HasPrefix(detail.Config.Image, "portainer/") {
			continue
		}
		container, notes := FromInspection(detail, server)
		for _, n := range notes {
			inv.note("%s", n)
		}
		inv.Containers = append(inv.Containers, container)
	}
	return nil
}

// Inspection is the part of Docker's container inspection an import uses.
type Inspection struct {
	Name   string `json:"Name"`
	Config struct {
		Image      string            `json:"Image"`
		Env        []string          `json:"Env"`
		Cmd        []string          `json:"Cmd"`
		Labels     map[string]string `json:"Labels"`
		User       string            `json:"User"`
		WorkingDir string            `json:"WorkingDir"`
		Hostname   string            `json:"Hostname"`
	} `json:"Config"`
	HostConfig struct {
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		NetworkMode  string `json:"NetworkMode"`
		PortBindings map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"PortBindings"`
		Memory         int64    `json:"Memory"`
		NanoCpus       int64    `json:"NanoCpus"`
		CapAdd         []string `json:"CapAdd"`
		CapDrop        []string `json:"CapDrop"`
		Privileged     bool     `json:"Privileged"`
		ReadonlyRootfs bool     `json:"ReadonlyRootfs"`
		Init           *bool    `json:"Init"`
		ExtraHosts     []string `json:"ExtraHosts"`
		DNS            []string `json:"Dns"`
		ShmSize        int64    `json:"ShmSize"`
		PidsLimit      *int64   `json:"PidsLimit"`
		LogConfig      struct {
			Type   string            `json:"Type"`
			Config map[string]string `json:"Config"`
		} `json:"LogConfig"`
		Devices []struct {
			PathOnHost        string `json:"PathOnHost"`
			PathInContainer   string `json:"PathInContainer"`
			CgroupPermissions string `json:"CgroupPermissions"`
		} `json:"Devices"`
	} `json:"HostConfig"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
	State struct {
		Running bool `json:"Running"`
	} `json:"State"`
}

// FromInspection turns a container inspection into an importable
// definition, with the settings WeManageIt's editor and docker run options
// cover. It returns notes for what is left out.
func FromInspection(in Inspection, server string) (Container, []string) {
	name := strings.TrimPrefix(in.Name, "/")
	c := Container{Name: name, Server: server, Image: in.Config.Image, Restart: in.HostConfig.RestartPolicy.Name, Env: in.Config.Env, Command: in.Config.Cmd, Labels: map[string]string{}, Ports: []ContainerPort{}, Mounts: []ContainerMount{}, Running: in.State.Running}
	notes := []string{}
	if c.Restart == "" {
		c.Restart = "no"
	}
	if c.Env == nil {
		c.Env = []string{}
	}
	if c.Command == nil {
		c.Command = []string{}
	}
	for k, v := range in.Config.Labels {
		if !strings.HasPrefix(k, "org.opencontainers.") && !strings.HasPrefix(k, "io.portainer.") && !strings.HasPrefix(k, "maintainer") {
			c.Labels[k] = v
		}
	}
	switch mode := in.HostConfig.NetworkMode; {
	case mode == "" || mode == "default" || mode == "bridge":
	case mode == "host" || strings.HasPrefix(mode, "container:"):
		notes = append(notes, fmt.Sprintf("Container %s on %s uses %s networking, which WeManageIt containers do not support; it is imported on the default bridge network", name, server, mode))
	default:
		c.Network = mode
	}
	keys := make([]string, 0, len(in.HostConfig.PortBindings))
	for k := range in.HostConfig.PortBindings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		number, proto, _ := strings.Cut(key, "/")
		containerPort, _ := strconv.Atoi(number)
		for _, b := range in.HostConfig.PortBindings[key] {
			host, _ := strconv.Atoi(b.HostPort)
			bind := b.HostIP
			if bind == "" {
				bind = "0.0.0.0"
			}
			if host > 0 && containerPort > 0 {
				c.Ports = append(c.Ports, ContainerPort{Host: host, Container: containerPort, Protocol: proto, Bind: bind})
			}
		}
	}
	for _, m := range in.Mounts {
		switch m.Type {
		case "volume":
			if anonymousVolume.MatchString(m.Name) {
				notes = append(notes, fmt.Sprintf("Container %s on %s uses an anonymous volume at %s; a new one is created", name, server, m.Destination))
				continue
			}
			c.Mounts = append(c.Mounts, ContainerMount{Type: "volume", Source: m.Name, Target: m.Destination, ReadOnly: !m.RW})
		case "bind":
			c.Mounts = append(c.Mounts, ContainerMount{Type: "bind", Source: m.Source, Target: m.Destination, ReadOnly: !m.RW})
		}
	}
	h := in.HostConfig
	add := func(args ...string) { c.Args = append(c.Args, args...) }
	if h.Memory > 0 {
		add("--memory", strconv.FormatInt(h.Memory, 10))
	}
	if h.NanoCpus > 0 {
		add("--cpus", strconv.FormatFloat(float64(h.NanoCpus)/1e9, 'f', -1, 64))
	}
	for _, cap := range h.CapAdd {
		add("--cap-add", cap)
	}
	for _, cap := range h.CapDrop {
		add("--cap-drop", cap)
	}
	if h.Privileged {
		add("--privileged")
	}
	if h.ReadonlyRootfs {
		add("--read-only")
	}
	if h.Init != nil && *h.Init {
		add("--init")
	}
	for _, x := range h.ExtraHosts {
		add("--add-host", x)
	}
	for _, d := range h.DNS {
		add("--dns", d)
	}
	if h.ShmSize > 0 && h.ShmSize != 64<<20 {
		add("--shm-size", strconv.FormatInt(h.ShmSize, 10))
	}
	if h.PidsLimit != nil && *h.PidsLimit > 0 {
		add("--pids-limit", strconv.FormatInt(*h.PidsLimit, 10))
	}
	if h.LogConfig.Type != "" && h.LogConfig.Type != "json-file" {
		add("--log-driver", h.LogConfig.Type)
	}
	for k, v := range h.LogConfig.Config {
		add("--log-opt", k+"="+v)
	}
	for _, d := range h.Devices {
		add("--device", d.PathOnHost+":"+d.PathInContainer+":"+d.CgroupPermissions)
	}
	if u := in.Config.User; u != "" {
		add("--user", u)
	}
	return c, notes
}
