package workload

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
)

var apiVersion = regexp.MustCompile(`^/v[0-9]+(\.[0-9]+)?(/|$)`)

// dockerPath splits a Docker API request path into its parts without the
// API version, and its query. A path with anything unusual (encoded
// characters, dot segments, a host) is refused.
func dockerPath(raw string) ([]string, url.Values, error) {
	path, _, _ := strings.Cut(raw, "?")
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.Contains(path, "%") || strings.Contains(raw, "\\") {
		return nil, nil, refuse("this Docker request")
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" {
		return nil, nil, refuse("this Docker request")
	}
	p := u.Path
	if loc := apiVersion.FindStringIndex(p); loc != nil {
		p = "/" + strings.TrimPrefix(p[loc[1]:], "/")
	}
	p = strings.TrimRight(p, "/")
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, nil, refuse("this Docker request")
		}
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, nil, refuse("this Docker request")
	}
	return parts, q, nil
}

// objectRef is a container, network or volume ID or name in a path.
var objectRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// tenantFilter is the list filter for tenant's objects.
func tenantFilter(tenant int64) string {
	b, _ := json.Marshal(map[string][]string{"label": {Label + "=" + strconv.FormatInt(tenant, 10)}})
	return string(b)
}

// onlyQuery refuses query parameters other than allowed.
func onlyQuery(q url.Values, allowed ...string) error {
	for k := range q {
		ok := false
		for _, a := range allowed {
			if k == a {
				ok = true
			}
		}
		if !ok {
			return refuse("the Docker option " + strconv.Quote(k))
		}
	}
	return nil
}

// prepareDocker names and labels what a Docker request creates, and
// forces list filters to the tenant's label.
func prepareDocker(tenant int64, task agentprotocol.Task) (agentprotocol.Task, error) {
	parts, q, err := dockerPath(task.Path)
	if err != nil {
		return task, err
	}
	base := "/" + strings.Join(parts, "/")
	switch {
	case task.Method == "GET" && len(parts) == 2 && parts[1] == "json" && (parts[0] == "containers"):
		q.Set("filters", tenantFilter(tenant))
		task.Path = base + "?" + q.Encode()
	case task.Method == "GET" && len(parts) == 1 && (parts[0] == "networks" || parts[0] == "volumes"):
		q.Set("filters", tenantFilter(tenant))
		task.Path = base + "?" + q.Encode()
	case task.Method == "POST" && len(parts) == 2 && parts[0] == "containers" && parts[1] == "create":
		name, err := Name(tenant, q.Get("name"))
		if err != nil {
			return task, err
		}
		q.Set("name", name)
		task.Path = base + "?" + q.Encode()
		if task.Body, err = labelBody(tenant, task.Body, "Labels"); err != nil {
			return task, err
		}
	case task.Method == "POST" && len(parts) == 2 && parts[1] == "create" && (parts[0] == "networks" || parts[0] == "volumes"):
		var body map[string]any
		if json.Unmarshal(task.Body, &body) != nil || body == nil {
			return task, refuse("an unreadable Docker request")
		}
		short, _ := body["Name"].(string)
		name, err := Name(tenant, short)
		if err != nil {
			return task, err
		}
		body["Name"] = name
		raw, _ := json.Marshal(body)
		if task.Body, err = labelBody(tenant, raw, "Labels"); err != nil {
			return task, err
		}
	}
	return task, nil
}

// labelBody sets the tenant's label in a JSON body's labels field,
// refusing labels the tenant set under a reserved prefix.
func labelBody(tenant int64, raw []byte, field string) ([]byte, error) {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil || body == nil {
		return nil, refuse("an unreadable Docker request")
	}
	labels := map[string]any{}
	switch l := body[field].(type) {
	case nil:
	case map[string]any:
		labels = l
	default:
		return nil, refuse("labels that are not a mapping")
	}
	for k := range labels {
		if reservedLabel(k) {
			return nil, refuse("reserved labels (io.wemanageit., com.docker. and the like)")
		}
	}
	labels[Label] = strconv.FormatInt(tenant, 10)
	body[field] = labels
	return json.Marshal(body)
}

// checkDocker checks a prepared Docker request of tenant's.
func checkDocker(tenant int64, task agentprotocol.Task) (Need, error) {
	parts, q, err := dockerPath(task.Path)
	if err != nil {
		return Need{}, err
	}
	need := Need{Tenant: tenant}
	for k := range task.Header {
		switch strings.ToLower(k) {
		case "content-type", "x-registry-auth":
		default:
			return need, refuse("this Docker request header")
		}
	}
	read := task.Method == "GET" || task.Method == "HEAD"
	if read && len(task.Body) > 0 {
		return need, refuse("this Docker request")
	}
	own := func(kind, ref string) error {
		if !objectRef.MatchString(ref) {
			return refuse("this Docker object reference")
		}
		need.Objects = append(need.Objects, Object{Kind: kind, Ref: ref})
		return nil
	}
	wantFilter := func() error {
		if q.Get("filters") != tenantFilter(tenant) || len(q["filters"]) != 1 {
			return refuse("lists of objects outside the tenant")
		}
		return nil
	}
	n := len(parts)
	switch parts[0] {
	case "containers":
		switch {
		case read && n == 2 && parts[1] == "json":
			if err := wantFilter(); err != nil {
				return need, err
			}
			return need, onlyQuery(q, "filters", "all", "limit", "size")
		case task.Method == "POST" && n == 2 && parts[1] == "create":
			if err := onlyQuery(q, "name", "platform"); err != nil {
				return need, err
			}
			if !Owns(tenant, q.Get("name")) {
				return need, refuse("containers named outside the tenant")
			}
			ports, err := checkContainer(tenant, task.Body)
			need.Ports = ports
			return need, err
		case n == 3 && read:
			switch parts[2] {
			case "json":
				return need, firstErr(own("container", parts[1]), onlyQuery(q, "size"))
			case "logs":
				return need, firstErr(own("container", parts[1]), onlyQuery(q, "stdout", "stderr", "since", "until", "timestamps", "tail", "follow"))
			case "stats":
				return need, firstErr(own("container", parts[1]), onlyQuery(q, "stream", "one-shot"))
			case "top":
				return need, firstErr(own("container", parts[1]), onlyQuery(q, "ps_args"), noPsArgs(q))
			}
		case n == 3 && task.Method == "POST" && len(task.Body) == 0:
			switch parts[2] {
			case "start", "pause", "unpause":
				return need, firstErr(own("container", parts[1]), onlyQuery(q))
			case "stop", "restart":
				return need, firstErr(own("container", parts[1]), onlyQuery(q, "t", "signal"))
			case "kill":
				return need, firstErr(own("container", parts[1]), onlyQuery(q, "signal"))
			case "wait":
				return need, firstErr(own("container", parts[1]), onlyQuery(q, "condition"))
			}
		case n == 2 && task.Method == "DELETE" && len(task.Body) == 0:
			return need, firstErr(own("container", parts[1]), onlyQuery(q, "v", "force"))
		}
	case "networks", "volumes":
		kind := strings.TrimSuffix(parts[0], "s")
		switch {
		case read && n == 1:
			if err := wantFilter(); err != nil {
				return need, err
			}
			return need, onlyQuery(q, "filters")
		case read && n == 2 && parts[1] != "create" && parts[1] != "prune":
			return need, firstErr(own(kind, parts[1]), onlyQuery(q, "verbose", "scope"))
		case task.Method == "POST" && n == 2 && parts[1] == "create":
			if err := onlyQuery(q); err != nil {
				return need, err
			}
			if kind == "network" {
				return need, checkNetwork(tenant, task.Body)
			}
			return need, checkVolume(tenant, task.Body)
		case task.Method == "DELETE" && n == 2 && len(task.Body) == 0 && parts[1] != "prune":
			if kind == "volume" {
				return need, firstErr(own(kind, parts[1]), onlyQuery(q, "force"))
			}
			return need, firstErr(own(kind, parts[1]), onlyQuery(q))
		case kind == "network" && task.Method == "POST" && n == 3 && (parts[2] == "connect" || parts[2] == "disconnect"):
			if err := firstErr(own(kind, parts[1]), onlyQuery(q)); err != nil {
				return need, err
			}
			container, err := checkConnect(task.Body)
			if err != nil {
				return need, err
			}
			return need, own("container", container)
		}
	case "images":
		// Pulls only: images are shared by everyone on the node, so lists,
		// inspection, deletes, imports and pushes are refused.
		if task.Method == "POST" && n == 2 && parts[1] == "create" && len(task.Body) == 0 {
			if err := onlyQuery(q, "fromImage", "tag", "platform"); err != nil {
				return need, err
			}
			if q.Get("fromImage") == "" {
				return need, refuse("image imports")
			}
			return need, nil
		}
	}
	return need, refuse("this Docker request")
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// noPsArgs refuses ps arguments, which run ps on the node with options.
func noPsArgs(q url.Values) error {
	if q.Get("ps_args") != "" {
		return refuse("ps options")
	}
	return nil
}

// zero reports a JSON value that sets nothing: null, false, 0, "" or an
// empty list or object. Docker clients send many such fields.
func zero(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case bool:
		return !t
	case float64:
		return t == 0
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// checkLabels requires a labels object to carry the tenant's label and no
// other reserved one.
func checkLabels(tenant int64, v any) error {
	labels, ok := v.(map[string]any)
	if !ok {
		return refuse("objects without the tenant's label")
	}
	for k, x := range labels {
		if k == Label {
			if x != strconv.FormatInt(tenant, 10) {
				return refuse("objects labelled for another tenant")
			}
			continue
		}
		if reservedLabel(k) {
			return refuse("reserved labels")
		}
		if _, ok := x.(string); !ok {
			return refuse("labels that are not text")
		}
	}
	if labels[Label] == nil {
		return refuse("objects without the tenant's label")
	}
	return nil
}

// containerKeys are the container create fields a tenant may set, with
// their check; nil allows any value.
var containerKeys = map[string]func(any) error{
	"Hostname": nil, "Domainname": nil, "User": nil, "AttachStdin": nil, "AttachStdout": nil, "AttachStderr": nil,
	"ExposedPorts": nil, "Tty": nil, "OpenStdin": nil, "StdinOnce": nil, "Env": nil, "Cmd": nil, "Healthcheck": nil,
	"ArgsEscaped": nil, "Image": nil, "Volumes": nil, "WorkingDir": nil, "Entrypoint": nil, "NetworkDisabled": nil,
	"OnBuild": nil, "StopSignal": nil, "StopTimeout": nil, "Shell": nil, "Labels": nil, "HostConfig": nil,
	"NetworkingConfig": nil,
}

// hostConfigKeys are the HostConfig fields a tenant may set. Fields not
// listed are refused unless zero.
var hostConfigKeys = map[string]bool{
	"Binds": true, "Mounts": true, "NetworkMode": true, "PortBindings": true, "RestartPolicy": true, "AutoRemove": true,
	"LogConfig": true, "CapAdd": true, "CapDrop": true, "Dns": true, "DnsOptions": true, "DnsSearch": true,
	"ExtraHosts": true, "GroupAdd": true, "Init": true, "ReadonlyRootfs": true, "Tmpfs": true, "ShmSize": true,
	"OomScoreAdj": true, "Memory": true, "MemoryReservation": true, "MemorySwap": true, "MemorySwappiness": true,
	"NanoCpus": true, "CpuShares": true, "CpuPeriod": true, "CpuQuota": true, "CpusetCpus": true, "CpusetMems": true,
	"PidsLimit": true, "BlkioWeight": true, "ConsoleSize": true, "SecurityOpt": true, "IpcMode": true,
	"CgroupnsMode": true, "Isolation": true, "Runtime": true,
}

// checkContainer checks a container create body and returns the host ports
// it publishes.
func checkContainer(tenant int64, raw []byte) ([]HostPort, error) {
	var c map[string]any
	if json.Unmarshal(raw, &c) != nil || c == nil {
		return nil, refuse("an unreadable container configuration")
	}
	for k, v := range c {
		if _, ok := containerKeys[k]; !ok && !zero(v) {
			return nil, refuse("the container setting " + k)
		}
	}
	if img, _ := c["Image"].(string); strings.TrimSpace(img) == "" {
		return nil, refuse("containers without an image")
	}
	if err := checkLabels(tenant, c["Labels"]); err != nil {
		return nil, err
	}
	h, _ := c["HostConfig"].(map[string]any)
	if h == nil {
		return nil, refuse("containers without resource limits")
	}
	for k, v := range h {
		if !hostConfigKeys[k] && !zero(v) {
			return nil, refuse("the container setting " + k)
		}
	}
	// Storage: named volumes of the tenant's and tmpfs only.
	if binds, ok := h["Binds"].([]any); ok {
		for _, b := range binds {
			s, _ := b.(string)
			parts := strings.Split(s, ":")
			if len(parts) < 2 || len(parts) > 3 || !Owns(tenant, parts[0]) || !objectRef.MatchString(parts[0]) {
				return nil, refuse("host paths and volumes outside the tenant")
			}
			if len(parts) == 3 {
				for _, o := range strings.Split(parts[2], ",") {
					if o != "ro" && o != "rw" && o != "nocopy" {
						return nil, refuse("this mount option")
					}
				}
			}
		}
	} else if !zero(h["Binds"]) {
		return nil, refuse("an unreadable container configuration")
	}
	if mounts, ok := h["Mounts"].([]any); ok {
		for _, m := range mounts {
			mm, _ := m.(map[string]any)
			if err := checkMount(tenant, mm); err != nil {
				return nil, err
			}
		}
	} else if !zero(h["Mounts"]) {
		return nil, refuse("an unreadable container configuration")
	}
	// Networks: the tenant's own, or none.
	mode, _ := h["NetworkMode"].(string)
	if mode != "none" && !Owns(tenant, mode) {
		return nil, refuse("networks outside the tenant (the default bridge, the host's or another container's)")
	}
	if nc, ok := c["NetworkingConfig"].(map[string]any); ok {
		eps, _ := nc["EndpointsConfig"].(map[string]any)
		for k, v := range nc {
			if k != "EndpointsConfig" && !zero(v) {
				return nil, refuse("the network setting " + k)
			}
		}
		for name, ep := range eps {
			if !Owns(tenant, name) {
				return nil, refuse("networks outside the tenant")
			}
			if err := checkEndpoint(ep); err != nil {
				return nil, err
			}
		}
	} else if !zero(c["NetworkingConfig"]) {
		return nil, refuse("an unreadable container configuration")
	}
	// Namespaces.
	for _, k := range []string{"IpcMode"} {
		if v, _ := h[k].(string); v != "" && v != "private" && v != "none" {
			return nil, refuse("shared namespaces")
		}
	}
	if v, _ := h["CgroupnsMode"].(string); v != "" && v != "private" {
		return nil, refuse("the host's cgroup namespace")
	}
	if v, _ := h["Isolation"].(string); v != "" && v != "default" {
		return nil, refuse("this isolation")
	}
	if v, _ := h["Runtime"].(string); v != "" && v != "runc" {
		return nil, refuse("other container runtimes")
	}
	// Privileges.
	for _, x := range list(h["CapAdd"]) {
		if s, _ := x.(string); !defaultCap(s) {
			return nil, refuse("added capabilities")
		}
	}
	for _, x := range list(h["SecurityOpt"]) {
		if s, _ := x.(string); !safeSecurityOpt(s) {
			return nil, refuse("security options other than no-new-privileges")
		}
	}
	if num(h["OomScoreAdj"]) < 0 {
		return nil, refuse("a negative OOM score")
	}
	if lc, ok := h["LogConfig"].(map[string]any); ok {
		if err := checkLogging(lc["Type"], lc["Config"]); err != nil {
			return nil, err
		}
	}
	// Resource limits are required.
	if num(h["Memory"]) <= 0 {
		return nil, refuse("containers without a memory limit")
	}
	if swap := num(h["MemorySwap"]); swap < 0 || (swap > 0 && swap < num(h["Memory"])) {
		return nil, refuse("unlimited swap")
	}
	if num(h["NanoCpus"]) <= 0 && (num(h["CpuQuota"]) <= 0 || num(h["CpuPeriod"]) <= 0) {
		return nil, refuse("containers without a CPU limit")
	}
	if num(h["PidsLimit"]) <= 0 {
		return nil, refuse("containers without a process limit")
	}
	// Published ports.
	if pa, _ := h["PublishAllPorts"].(bool); pa {
		return nil, refuse("publishing every port")
	}
	var ports []HostPort
	if pb, ok := h["PortBindings"].(map[string]any); ok {
		for spec, v := range pb {
			_, proto, _ := strings.Cut(spec, "/")
			for _, b := range list(v) {
				bm, _ := b.(map[string]any)
				ip, _ := bm["HostIp"].(string)
				if !anyHost(ip) {
					return nil, refuse("publishing on one of the server's addresses")
				}
				hp, _ := bm["HostPort"].(string)
				p, err := parsePorts(hp, proto)
				if err != nil {
					return nil, err
				}
				ports = append(ports, p...)
			}
		}
	} else if !zero(h["PortBindings"]) {
		return nil, refuse("an unreadable container configuration")
	}
	return ports, nil
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// checkMount allows a volume of the tenant's (no driver options) or tmpfs.
func checkMount(tenant int64, m map[string]any) error {
	if m == nil {
		return refuse("an unreadable mount")
	}
	for k, v := range m {
		switch k {
		case "Type", "Source", "Target", "ReadOnly", "Consistency", "TmpfsOptions":
		case "VolumeOptions":
			vo, _ := v.(map[string]any)
			for k2, v2 := range vo {
				if k2 != "NoCopy" && k2 != "Labels" && !zero(v2) {
					return refuse("volume driver options")
				}
			}
		default:
			if !zero(v) {
				return refuse("the mount setting " + k)
			}
		}
	}
	switch t, _ := m["Type"].(string); t {
	case "volume":
		src, _ := m["Source"].(string)
		if !Owns(tenant, src) || !objectRef.MatchString(src) {
			return refuse("host paths and volumes outside the tenant")
		}
	case "tmpfs":
		if !zero(m["Source"]) {
			return refuse("tmpfs mounts with a source")
		}
	default:
		return refuse("host paths and volumes outside the tenant")
	}
	return nil
}

// checkEndpoint allows aliases and fixed addresses on a tenant's network.
func checkEndpoint(ep any) error {
	m, _ := ep.(map[string]any)
	for k, v := range m {
		switch k {
		case "Aliases", "IPAMConfig":
		default:
			if !zero(v) {
				return refuse("the network setting " + k)
			}
		}
	}
	return nil
}

// checkConnect reads a network connect or disconnect body: the container
// (which must be the tenant's) and aliases only.
func checkConnect(raw []byte) (string, error) {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil || body == nil {
		return "", refuse("an unreadable Docker request")
	}
	for k, v := range body {
		switch k {
		case "Container", "Force":
		case "EndpointConfig":
			if err := checkEndpoint(v); err != nil {
				return "", err
			}
		default:
			if !zero(v) {
				return "", refuse("the network setting " + k)
			}
		}
	}
	c, _ := body["Container"].(string)
	return c, nil
}

// checkLogging allows Docker's local log drivers only: the others send
// logs off the node, to addresses the tenant would choose.
func checkLogging(driver, options any) error {
	d, _ := driver.(string)
	switch d {
	case "", "json-file", "local", "none":
	default:
		return refuse("log drivers other than json-file and local")
	}
	opts, ok := options.(map[string]any)
	if !ok && !zero(options) {
		return refuse("these log options")
	}
	for k := range opts {
		switch k {
		case "max-size", "max-file", "compress":
		default:
			return refuse("the log option " + k)
		}
	}
	return nil
}

// checkNetwork checks a network create body: a bridge network of the
// tenant's, with Docker's own addressing.
func checkNetwork(tenant int64, raw []byte) error {
	var b map[string]any
	if json.Unmarshal(raw, &b) != nil || b == nil {
		return refuse("an unreadable network configuration")
	}
	for k, v := range b {
		switch k {
		case "Name", "Labels", "Driver", "Internal", "Attachable", "EnableIPv6", "EnableIPv4", "CheckDuplicate", "Scope":
		case "IPAM":
			m, _ := v.(map[string]any)
			for k2, v2 := range m {
				if !(k2 == "Driver" && (v2 == "default" || v2 == "")) && !zero(v2) {
					return refuse("custom network addressing")
				}
			}
		default:
			if !zero(v) {
				return refuse("the network setting " + k)
			}
		}
	}
	name, _ := b["Name"].(string)
	if !Owns(tenant, name) || !objectRef.MatchString(name) {
		return refuse("networks named outside the tenant")
	}
	if d, _ := b["Driver"].(string); d != "" && d != "bridge" {
		return refuse("network drivers other than bridge")
	}
	if s, _ := b["Scope"].(string); s != "" && s != "local" {
		return refuse("networks beyond the server")
	}
	return checkLabels(tenant, b["Labels"])
}

// checkVolume checks a volume create body: a local volume of the tenant's
// with no driver options (the local driver's options can bind host paths).
func checkVolume(tenant int64, raw []byte) error {
	var b map[string]any
	if json.Unmarshal(raw, &b) != nil || b == nil {
		return refuse("an unreadable volume configuration")
	}
	for k, v := range b {
		switch k {
		case "Name", "Labels", "Driver":
		default:
			if !zero(v) {
				return refuse("the volume setting " + k)
			}
		}
	}
	name, _ := b["Name"].(string)
	if !Owns(tenant, name) || !objectRef.MatchString(name) {
		return refuse("volumes named outside the tenant")
	}
	if d, _ := b["Driver"].(string); d != "" && d != "local" {
		return refuse("volume drivers other than local")
	}
	return checkLabels(tenant, b["Labels"])
}

// ForceFilters rewrites a tenant Docker list request's filters to the
// tenant's label, whatever it carried. The agent runs it on every tenant
// task before Check, so a list can never return another tenant's objects
// even if Core sent other filters.
func ForceFilters(task agentprotocol.Task) agentprotocol.Task {
	tenant, err := TenantOf(task)
	if err != nil || tenant == 0 || task.Kind != KindDocker || (task.Method != "GET" && task.Method != "HEAD") {
		return task
	}
	parts, q, err := dockerPath(task.Path)
	if err != nil {
		return task
	}
	if (len(parts) == 2 && parts[0] == "containers" && parts[1] == "json") || (len(parts) == 1 && (parts[0] == "networks" || parts[0] == "volumes")) {
		q.Set("filters", tenantFilter(tenant))
		task.Path = "/" + strings.Join(parts, "/") + "?" + q.Encode()
	}
	return task
}
