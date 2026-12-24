package workload

import (
	"bytes"
	"encoding/json"
	"errors"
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

// minAPI is the oldest Docker API version a tenant request may name. Docker
// reads a request in the version its path names, and older versions change
// defaults the policy relies on (before 1.41 a container joins the host's
// cgroup namespace on cgroup v1 nodes when it names none). Core names no
// version, so Docker uses its own; the agent refuses an older one.
const minAPI = "1.44"

// recentAPI reports a path that names no API version, or minAPI or later.
func recentAPI(raw string) bool {
	loc := apiVersion.FindStringIndex(raw)
	if loc == nil {
		return true
	}
	v := strings.Trim(raw[:loc[1]], "/v")
	major, minor, _ := strings.Cut(v, ".")
	ma, err1 := strconv.Atoi(major)
	mi, err2 := strconv.Atoi(minor)
	if minor == "" {
		mi, err2 = 0, nil
	}
	wantMa, wantMi := 1, 44
	return err1 == nil && err2 == nil && (ma > wantMa || ma == wantMa && mi >= wantMi)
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
		if task.Body, err = defaultLogs(task.Body); err != nil {
			return task, err
		}
		if task.Body, err = dropRawBody(task.Body); err != nil {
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

// DefaultLogSize and DefaultLogFiles are the log rotation Core sets on a
// tenant container that names none: Docker's json-file driver otherwise
// keeps logs without limit and can fill a shared node's disk.
const (
	DefaultLogSize  = "10m"
	DefaultLogFiles = "3"
	// MaxLogSize and MaxLogFiles bound what a tenant may choose instead.
	MaxLogSize  = 100 << 20
	MaxLogFiles = 10
)

// defaultLogs sets the default log rotation on a container create body
// whose HostConfig names no log driver.
func defaultLogs(raw []byte) ([]byte, error) {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil || body == nil {
		return nil, refuse("an unreadable Docker request")
	}
	h, ok := body["HostConfig"].(map[string]any)
	if !ok {
		if body["HostConfig"] != nil {
			return raw, nil
		}
		h = map[string]any{}
		body["HostConfig"] = h
	}
	if lc, ok := h["LogConfig"].(map[string]any); ok && lc["Type"] != nil && lc["Type"] != "" {
		return raw, nil
	}
	h["LogConfig"] = map[string]any{"Type": "json-file", "Config": map[string]any{"max-size": DefaultLogSize, "max-file": DefaultLogFiles}}
	return json.Marshal(body)
}

// dropRawBody adds NET_RAW to a container create body's CapDrop.
func dropRawBody(raw []byte) ([]byte, error) {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil || body == nil {
		return nil, refuse("an unreadable Docker request")
	}
	h, ok := body["HostConfig"].(map[string]any)
	if !ok {
		return raw, nil
	}
	drops, err := strs(h["CapDrop"])
	if err != nil || dropsRaw(drops) {
		return raw, nil
	}
	list := make([]any, 0, len(drops)+1)
	for _, d := range drops {
		list = append(list, d)
	}
	h["CapDrop"] = append(list, "NET_RAW")
	return json.Marshal(body)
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
			return nil, refuse(reservedWhat)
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
	if !recentAPI(task.Path) {
		return need, refuse("Docker API versions before " + minAPI)
	}
	for k := range task.Header {
		switch strings.ToLower(k) {
		case "content-type":
			// Not X-Registry-Auth: tenants pull nothing, and the platform's
			// registry credentials never go into a tenant's task.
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
		// Images are shared by everyone on the node, so lists, inspection,
		// deletes, imports and pushes are refused; and pulls too (TN5 part
		// three): a pull may name any registry the node reaches, internal
		// addresses included, until the platform can set per offered server
		// which registries tenants may pull from.
		if task.Method == "POST" && n == 2 && parts[1] == "create" {
			return need, refuse(noPulls)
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
			return refuse(reservedWhat)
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

// A field rule says what a tenant may do with a known Docker Engine API
// field. Every object the policy reads is checked field by field against
// its table, and a field that is not in the table is refused whatever its
// value. The match is exact: Docker decodes JSON field names without
// regard to case (encoding/json), so "memory": 0 after "Memory": 512 would
// remove the limit this package checked; only the exact spelling is known,
// and every other spelling is an unknown field.
type rule int

const (
	// allowed fields are checked by the code that reads them.
	allowed rule = iota + 1
	// zeroOnly fields are known and refused unless zero; Docker clients
	// send many such fields with nothing in them.
	zeroOnly
	// absentOnly fields are refused unless absent or null, because an
	// empty value means something: MaskedPaths: [] turns off the masking
	// of /proc (Docker's "systempaths=unconfined").
	absentOnly
)

// fields checks object m against its rules.
func fields(m map[string]any, rules map[string]rule, what string) error {
	for k, v := range m {
		switch rules[k] {
		case allowed:
		case zeroOnly:
			if !zero(v) {
				return refuse("the " + what + " setting " + k)
			}
		case absentOnly:
			if v != nil {
				return refuse("the " + what + " setting " + k)
			}
		default:
			return refuse("the " + what + " setting " + strconv.Quote(k))
		}
	}
	return nil
}

// object reads an optional JSON object field: nil when absent or null.
func object(v any) (map[string]any, error) {
	switch t := v.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return t, nil
	}
	return nil, refuse("an unreadable container configuration")
}

// Engine API fields (Docker Engine API v1.41 to v1.51), each classified.
// TestEngineFields lists every field of these objects and fails when one
// is missing here, so a field added to the API is refused until reviewed.
var (
	containerFields = map[string]rule{
		"Hostname": allowed, "Domainname": allowed, "User": allowed, "AttachStdin": allowed, "AttachStdout": allowed,
		"AttachStderr": allowed, "ExposedPorts": allowed, "Tty": allowed, "OpenStdin": allowed, "StdinOnce": allowed,
		"Env": allowed, "Cmd": allowed, "Healthcheck": allowed, "ArgsEscaped": allowed, "Image": allowed,
		"Volumes": allowed, "WorkingDir": allowed, "Entrypoint": allowed, "NetworkDisabled": allowed, "OnBuild": allowed,
		"StopSignal": allowed, "StopTimeout": allowed, "Shell": allowed, "Labels": allowed, "HostConfig": allowed,
		"NetworkingConfig": allowed,
		"MacAddress":       zeroOnly,
	}
	hostConfigFields = map[string]rule{
		"Binds": allowed, "Mounts": allowed, "NetworkMode": allowed, "PortBindings": allowed, "RestartPolicy": allowed,
		"AutoRemove": allowed, "LogConfig": allowed, "CapAdd": allowed, "CapDrop": allowed, "Dns": allowed,
		"DnsOptions": allowed, "DnsSearch": allowed, "ExtraHosts": allowed, "GroupAdd": allowed, "Init": allowed,
		"ReadonlyRootfs": allowed, "Tmpfs": allowed, "ShmSize": allowed, "OomScoreAdj": allowed, "Memory": allowed,
		"MemoryReservation": allowed, "MemorySwap": allowed, "MemorySwappiness": allowed, "NanoCpus": allowed,
		"CpuShares": allowed, "CpuPeriod": allowed, "CpuQuota": allowed, "CpusetCpus": allowed, "CpusetMems": allowed,
		"PidsLimit": allowed, "BlkioWeight": allowed, "ConsoleSize": allowed, "SecurityOpt": allowed, "IpcMode": allowed,
		"CgroupnsMode": allowed, "Isolation": allowed, "Runtime": allowed,
		// Host paths, other containers, host namespaces, devices, kernel
		// settings and runtime hints.
		"ContainerIDFile": zeroOnly, "VolumeDriver": zeroOnly, "VolumesFrom": zeroOnly, "Annotations": zeroOnly,
		"Cgroup": zeroOnly, "Links": zeroOnly, "PidMode": zeroOnly, "Privileged": zeroOnly, "PublishAllPorts": zeroOnly,
		"StorageOpt": zeroOnly, "UTSMode": zeroOnly, "UsernsMode": zeroOnly, "Sysctls": zeroOnly, "CgroupParent": zeroOnly,
		"BlkioWeightDevice": zeroOnly, "BlkioDeviceReadBps": zeroOnly, "BlkioDeviceWriteBps": zeroOnly,
		"BlkioDeviceReadIOps": zeroOnly, "BlkioDeviceWriteIOps": zeroOnly, "CpuRealtimePeriod": zeroOnly,
		"CpuRealtimeRuntime": zeroOnly, "Devices": zeroOnly, "DeviceCgroupRules": zeroOnly, "DeviceRequests": zeroOnly,
		"KernelMemory": zeroOnly, "KernelMemoryTCP": zeroOnly, "OomKillDisable": zeroOnly, "Ulimits": zeroOnly,
		"CpuCount": zeroOnly, "CpuPercent": zeroOnly, "IOMaximumIOps": zeroOnly, "IOMaximumBandwidth": zeroOnly,
		"MaskedPaths": absentOnly, "ReadonlyPaths": absentOnly,
	}
	networkingFields = map[string]rule{"EndpointsConfig": allowed}
	endpointFields   = map[string]rule{
		"Aliases": allowed, "IPAMConfig": allowed,
		"Links": zeroOnly, "MacAddress": zeroOnly, "DriverOpts": zeroOnly, "GwPriority": zeroOnly, "NetworkID": zeroOnly,
		"EndpointID": zeroOnly, "Gateway": zeroOnly, "IPAddress": zeroOnly, "IPPrefixLen": zeroOnly, "IPv6Gateway": zeroOnly,
		"GlobalIPv6Address": zeroOnly, "GlobalIPv6PrefixLen": zeroOnly, "DNSNames": zeroOnly,
	}
	endpointIPAMFields = map[string]rule{"IPv4Address": allowed, "IPv6Address": allowed, "LinkLocalIPs": zeroOnly}
	mountFields        = map[string]rule{
		"Type": allowed, "Source": allowed, "Target": allowed, "ReadOnly": allowed, "Consistency": allowed,
		"VolumeOptions": allowed, "TmpfsOptions": allowed,
		"BindOptions": zeroOnly, "ImageOptions": zeroOnly, "ClusterOptions": zeroOnly,
	}
	volumeOptionFields = map[string]rule{"NoCopy": allowed, "Labels": allowed, "DriverConfig": zeroOnly, "Subpath": zeroOnly}
	tmpfsOptionFields  = map[string]rule{"SizeBytes": allowed, "Mode": allowed, "Options": zeroOnly}
	logConfigFields    = map[string]rule{"Type": allowed, "Config": allowed}
	restartFields      = map[string]rule{"Name": allowed, "MaximumRetryCount": allowed}
	healthcheckFields  = map[string]rule{"Test": allowed, "Interval": allowed, "Timeout": allowed, "Retries": allowed, "StartPeriod": allowed, "StartInterval": allowed}
	portBindingFields  = map[string]rule{"HostIp": allowed, "HostPort": allowed}
	networkFields      = map[string]rule{
		"Name": allowed, "Labels": allowed, "Driver": allowed, "Internal": allowed, "Attachable": allowed,
		"EnableIPv6": allowed, "EnableIPv4": allowed, "CheckDuplicate": allowed, "Scope": allowed, "IPAM": allowed,
		"Ingress": zeroOnly, "ConfigOnly": zeroOnly, "ConfigFrom": zeroOnly, "Options": zeroOnly,
	}
	ipamFields    = map[string]rule{"Driver": allowed, "Config": zeroOnly, "Options": zeroOnly}
	volumeFields  = map[string]rule{"Name": allowed, "Labels": allowed, "Driver": allowed, "DriverOpts": zeroOnly, "ClusterVolumeSpec": zeroOnly}
	connectFields = map[string]rule{"Container": allowed, "EndpointConfig": allowed, "Force": allowed}
)

// MaxPids is the highest process limit of one tenant container: process
// IDs are numbered across the whole node, so one container must not be
// able to take them all.
const MaxPids = 100000

// MinHealthInterval is the shortest health check interval a tenant may set,
// in nanoseconds (Docker's own floor is a millisecond).
const MinHealthInterval = 1e9

// checkContainer checks a container create body and returns the host ports
// it publishes.
func checkContainer(tenant int64, raw []byte) ([]HostPort, error) {
	var c map[string]any
	if json.Unmarshal(raw, &c) != nil || c == nil {
		return nil, refuse("an unreadable container configuration")
	}
	if err := fields(c, containerFields, "container"); err != nil {
		return nil, err
	}
	if img, _ := c["Image"].(string); strings.TrimSpace(img) == "" {
		return nil, refuse("containers without an image")
	}
	// A health check runs through the node's Docker daemon on each
	// interval, so a tight one loads the daemon every tenant shares.
	hc, err := object(c["Healthcheck"])
	if err != nil {
		return nil, err
	}
	if err := fields(hc, healthcheckFields, "health check"); err != nil {
		return nil, err
	}
	for _, k := range []string{"Interval", "StartInterval"} {
		if v := num(hc[k]); v < 0 || (v > 0 && v < MinHealthInterval) {
			return nil, refuse("health checks more often than once a second")
		}
	}
	if err := checkLabels(tenant, c["Labels"]); err != nil {
		return nil, err
	}
	h, _ := c["HostConfig"].(map[string]any)
	if h == nil {
		return nil, refuse("containers without resource limits")
	}
	if err := fields(h, hostConfigFields, "container"); err != nil {
		return nil, err
	}
	for _, sub := range []struct {
		key   string
		rules map[string]rule
	}{{"LogConfig", logConfigFields}, {"RestartPolicy", restartFields}} {
		m, err := object(h[sub.key])
		if err != nil {
			return nil, err
		}
		if err := fields(m, sub.rules, "container"); err != nil {
			return nil, err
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
		if err := fields(nc, networkingFields, "network"); err != nil {
			return nil, err
		}
		eps, err := object(nc["EndpointsConfig"])
		if err != nil {
			return nil, err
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
	// Docker reads CapAdd and CapDrop as a list or a single string
	// ("CapAdd": "ALL"), so anything but a list is refused.
	caps, err := strs(h["CapAdd"])
	if err != nil {
		return nil, err
	}
	for _, s := range caps {
		if !defaultCap(s) {
			return nil, refuse("added capabilities")
		}
	}
	drops, err := strs(h["CapDrop"])
	if err != nil {
		return nil, err
	}
	if !dropsRaw(drops) {
		return nil, refuse("containers that keep NET_RAW (leave CapDrop out or add NET_RAW to it, and WeManageIt sets it)")
	}
	opts, err := strs(h["SecurityOpt"])
	if err != nil {
		return nil, err
	}
	for _, s := range opts {
		if !safeSecurityOpt(s) {
			return nil, refuse("security options other than no-new-privileges")
		}
	}
	if num(h["OomScoreAdj"]) < 0 {
		return nil, refuse("a negative OOM score")
	}
	lc, _ := h["LogConfig"].(map[string]any)
	if err := checkLogging(lc["Type"], lc["Config"], true); err != nil {
		return nil, err
	}
	// Resource limits are required.
	if num(h["Memory"]) <= 0 {
		return nil, refuse("containers without a memory limit")
	}
	if swap := num(h["MemorySwap"]); swap < 0 || (swap > 0 && swap < num(h["Memory"])) {
		return nil, refuse("unlimited swap")
	}
	// The CPU limit is NanoCpus, or a positive CpuQuota over a positive
	// CpuPeriod, never both: Docker applies CpuQuota and CpuPeriod after
	// NanoCpus and checks only positive ones against it, so "CpuQuota": -1
	// next to NanoCpus would lift the limit the caps count.
	nano, quota, period := num(h["NanoCpus"]), num(h["CpuQuota"]), num(h["CpuPeriod"])
	for _, k := range []string{"NanoCpus", "CpuQuota", "CpuPeriod", "CpuShares", "MemoryReservation", "ShmSize"} {
		if num(h[k]) < 0 {
			return nil, refuse("negative resource settings")
		}
	}
	if nano > 0 && (quota != 0 || period != 0) {
		return nil, refuse("a CPU limit set twice (NanoCpus with CpuQuota or CpuPeriod)")
	}
	if nano <= 0 && (quota <= 0 || period <= 0) {
		return nil, refuse("containers without a CPU limit")
	}
	if p := num(h["PidsLimit"]); p <= 0 || p > MaxPids {
		return nil, refuse("containers without a process limit up to " + strconv.Itoa(MaxPids))
	}
	// Published ports.
	if pa, _ := h["PublishAllPorts"].(bool); pa {
		return nil, refuse("publishing every port")
	}
	var ports []HostPort
	published := 0
	if pb, ok := h["PortBindings"].(map[string]any); ok {
		for spec, v := range pb {
			_, proto, _ := strings.Cut(spec, "/")
			if _, ok := v.([]any); !ok && v != nil {
				return nil, refuse("an unreadable container configuration")
			}
			for _, b := range list(v) {
				bm, ok := b.(map[string]any)
				if !ok {
					return nil, refuse("an unreadable container configuration")
				}
				if err := fields(bm, portBindingFields, "port"); err != nil {
					return nil, err
				}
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
				published += len(p)
				if strings.TrimSpace(hp) == "" {
					// A port Docker chooses, one for each container port.
					published += rangeSize(spec)
				}
			}
		}
	} else if !zero(h["PortBindings"]) {
		return nil, refuse("an unreadable container configuration")
	}
	if published > MaxHostPorts {
		return nil, refuse("publishing more than " + strconv.Itoa(MaxHostPorts) + " host ports at once")
	}
	return ports, nil
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// strs reads an optional list of strings; anything else is refused.
func strs(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	l, ok := v.([]any)
	if !ok {
		return nil, refuse("an unreadable container configuration")
	}
	out := make([]string, 0, len(l))
	for _, x := range l {
		s, ok := x.(string)
		if !ok {
			return nil, refuse("an unreadable container configuration")
		}
		out = append(out, s)
	}
	return out, nil
}

// checkMount allows a volume of the tenant's (no driver options) or tmpfs.
func checkMount(tenant int64, m map[string]any) error {
	if m == nil {
		return refuse("an unreadable mount")
	}
	if err := fields(m, mountFields, "mount"); err != nil {
		return err
	}
	vo, err := object(m["VolumeOptions"])
	if err != nil {
		return err
	}
	if err := fields(vo, volumeOptionFields, "mount"); err != nil {
		return refuse("volume driver options")
	}
	// A volume a mount creates takes these labels: none may be reserved,
	// or a tenant could label a volume of its own as another's.
	if l, err := object(vo["Labels"]); err != nil {
		return err
	} else {
		for k := range l {
			if reservedLabel(k) {
				return refuse(reservedWhat)
			}
		}
	}
	to, err := object(m["TmpfsOptions"])
	if err != nil {
		return err
	}
	if err := fields(to, tmpfsOptionFields, "mount"); err != nil {
		return err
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
	m, err := object(ep)
	if err != nil {
		return err
	}
	if err := fields(m, endpointFields, "network"); err != nil {
		return err
	}
	ipam, err := object(m["IPAMConfig"])
	if err != nil {
		return err
	}
	return fields(ipam, endpointIPAMFields, "network")
}

// checkConnect reads a network connect or disconnect body: the container
// (which must be the tenant's) and aliases only.
func checkConnect(raw []byte) (string, error) {
	var body map[string]any
	if json.Unmarshal(raw, &body) != nil || body == nil {
		return "", refuse("an unreadable Docker request")
	}
	if err := fields(body, connectFields, "network"); err != nil {
		return "", err
	}
	if err := checkEndpoint(body["EndpointConfig"]); err != nil {
		return "", err
	}
	c, _ := body["Container"].(string)
	return c, nil
}

// checkLogging allows Docker's local log drivers only: the others send
// logs off the node, to addresses the tenant would choose.
//
// The log size must be bounded (required, version 3): json-file with a
// max-size of at most MaxLogSize, local (which rotates by default) or
// none; max-file at most MaxLogFiles. Core sets json-file with
// DefaultLogSize when the tenant names no driver.
func checkLogging(driver, options any, required bool) error {
	d, _ := driver.(string)
	switch d {
	case "json-file", "local", "none":
	case "":
		if required {
			return refuse("containers without a log size limit (set the json-file driver with max-size, or leave logging out and WeManageIt sets it)")
		}
	default:
		return refuse("log drivers other than json-file and local")
	}
	opts, ok := options.(map[string]any)
	if !ok && !zero(options) {
		return refuse("these log options")
	}
	for k, v := range opts {
		switch k {
		case "max-size":
			s, _ := v.(string)
			if n, err := parseLogSize(s); err != nil || n <= 0 || n > MaxLogSize {
				return refuse("a log max-size above 100m")
			}
		case "max-file":
			s, _ := v.(string)
			if n, err := strconv.Atoi(s); err != nil || n < 1 || n > MaxLogFiles {
				return refuse("a log max-file above 10")
			}
		case "compress":
		default:
			return refuse("the log option " + k)
		}
	}
	if d == "json-file" && opts["max-size"] == nil {
		return refuse("json-file logging without max-size")
	}
	return nil
}

// parseLogSize reads a Docker log size: a number with an optional k, m or
// g suffix.
func parseLogSize(s string) (int64, error) {
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "k"):
		mult, s = 1<<10, strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "m"):
		mult, s = 1<<20, strings.TrimSuffix(s, "m")
	case strings.HasSuffix(s, "g"):
		mult, s = 1<<30, strings.TrimSuffix(s, "g")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 1<<40/mult {
		return 0, errors.New("bad size")
	}
	return n * mult, nil
}

// checkNetwork checks a network create body: a bridge network of the
// tenant's, with Docker's own addressing.
func checkNetwork(tenant int64, raw []byte) error {
	var b map[string]any
	if json.Unmarshal(raw, &b) != nil || b == nil {
		return refuse("an unreadable network configuration")
	}
	if err := fields(b, networkFields, "network"); err != nil {
		return err
	}
	ipam, err := object(b["IPAM"])
	if err != nil {
		return err
	}
	if err := fields(ipam, ipamFields, "network"); err != nil {
		return refuse("custom network addressing")
	}
	if d, _ := ipam["Driver"].(string); d != "" && d != "default" {
		return refuse("custom network addressing")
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
	if err := fields(b, volumeFields, "volume"); err != nil {
		return err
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

// Pin rewrites a checked tenant Docker task to name each existing object
// it touches by the ID the agent resolved when it checked the object's
// label, so the request acts on the object that was checked: a name or a
// short ID prefix could reach another object by the time Docker runs it.
// ids maps an Object of the task's Need to its full ID; volumes, whose
// name is their ID, are left as they are.
func Pin(task agentprotocol.Task, ids map[Object]string) (agentprotocol.Task, error) {
	if task.Kind != KindDocker || len(ids) == 0 {
		return task, nil
	}
	u, err := url.Parse(task.Path)
	if err != nil {
		return task, refuse("this Docker request")
	}
	segs := strings.Split(u.Path, "/")
	i := 1
	if i < len(segs) && apiVersion.MatchString("/"+segs[i]+"/") {
		i++
	}
	if i+1 < len(segs) {
		kind := strings.TrimSuffix(segs[i], "s")
		if id, ok := ids[Object{Kind: kind, Ref: segs[i+1]}]; ok && kind != "volume" {
			segs[i+1] = id
		}
	}
	u.Path = strings.Join(segs, "/")
	task.Path = u.String()
	if strings.HasSuffix(u.Path, "/connect") || strings.HasSuffix(u.Path, "/disconnect") {
		var body map[string]any
		if json.Unmarshal(task.Body, &body) != nil {
			return task, refuse("an unreadable Docker request")
		}
		if c, _ := body["Container"].(string); c != "" {
			if id, ok := ids[Object{Kind: "container", Ref: c}]; ok {
				body["Container"] = id
				task.Body, _ = json.Marshal(body)
			}
		}
	}
	return task, nil
}

// ImageLabels checks the labels of the image a tenant container is created
// from, which the container inherits unless Core sets them: an image may
// carry no reserved label (another tenant's io.wemanageit.tenant, or labels
// WeManageIt and Compose act on). It returns the body with Image replaced
// by ref, the image as the agent resolved it, so the image checked is the
// image run.
func ImageLabels(body []byte, labels map[string]string, ref string) ([]byte, error) {
	for k := range labels {
		if reservedLabel(k) {
			return nil, refuse("images that carry " + reservedWhat)
		}
	}
	var c map[string]any
	if json.Unmarshal(body, &c) != nil || c == nil {
		return nil, refuse("an unreadable container configuration")
	}
	c["Image"] = ref
	return json.Marshal(c)
}

// WithImage is a container create body that names another image.
func WithImage(body []byte, image string) ([]byte, error) {
	c := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	c["Image"] = image
	return json.Marshal(c)
}

// ImageOf is the image a container create body names.
func ImageOf(body []byte) string {
	var c struct{ Image string }
	_ = json.Unmarshal(body, &c)
	return c.Image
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
