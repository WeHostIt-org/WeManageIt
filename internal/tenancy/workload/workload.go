// Package workload is the policy for a tenant's work on a node (phase TN5,
// docs/TENANCY.md "Shared nodes: threat model"). It is one policy, used by
// every path: Core prepares and checks every agent task it sends for a
// tenant (Prepare), and the agent checks every tenant task again before it
// runs anything (Check), so a task Core should not have sent is refused on
// the node too.
//
// A tenant task is an agentprotocol.Task with Tenant set. Only the forms
// listed here are allowed; anything else, including a Docker path, a key
// or a Compose setting this package does not know, is refused.
//
// The package depends on nothing but the agent protocol and YAML, so the
// agent can import it.
package workload

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"wemanageit/internal/agentprotocol"
)

// Version is the policy version. Agents report the version they enforce
// (agentprotocol.Tenancy); Core sends tenant tasks only to agents that
// report at least this one. Version 2 (TN5 part four review) adds the
// CPU, process, health check, published port, replica, label and Compose
// environment checks, so an agent that enforces only version 1 receives no
// tenant work. Version 3 (stage 8) requires a bounded log size on every
// tenant container and has the agent fence tenant networks off from the
// node's own addresses, private ranges and cloud metadata
// (tenantnet.go in the agent), so an older agent receives no tenant work.
// Version 4 (stage 8 security review) drops NET_RAW from every tenant
// container and has the agent fence by bridge interface too, refuse forged
// sources and fence only from the host's network namespace.
const Version = 4

// Label marks every object Core creates for a tenant on a node with the
// tenant's ID. It is set by Core, never taken from the tenant, and the
// agent checks it on every existing object a tenant task touches.
const Label = "io.wemanageit.tenant"

// reservedLabels are label prefixes a tenant may not set: WeManageIt's own,
// and Docker's and Compose's, which group objects into projects and stacks;
// and those of tools a platform commonly runs on a node that act on any
// container's labels there: reverse proxies, which would route a hostname
// of the platform's or another tenant's to the tenant's container (Traefik,
// Caddy Docker Proxy, SWAG, nginx-proxy), and schedulers and updaters that
// would run jobs or start, stop and replace containers on its say (Ofelia,
// Watchtower, Sablier). A tool that reads other labels must be told on the
// node to ignore containers carrying Label (docs/TENANCY.md).
var reservedLabels = []string{"io.wemanageit.", "wemanageit.", "com.docker.", "com.wemanageit.", "org.opencontainers.wemanageit",
	"traefik.", "caddy", "swag", "com.github.nginx-proxy.", "com.github.jrcs.letsencrypt_nginx_proxy_companion.",
	"ofelia.", "com.centurylinklabs.watchtower.", "sablier."}

// reservedWhat names the reserved labels in a refusal.
const reservedWhat = "reserved labels (io.wemanageit., com.docker., traefik., caddy and the like)"

// Prefix is the start of every name Core gives a tenant's objects on a
// node: "t<tenant>-". The dash ends the number, so tenant 2's prefix is
// never the start of tenant 23's.
func Prefix(tenant int64) string { return "t" + strconv.FormatInt(tenant, 10) + "-" }

// Owns reports whether name (a container, network, volume or Compose
// project name, with or without Docker's leading slash) is one Core made
// for tenant.
func Owns(tenant int64, name string) bool {
	name = strings.TrimPrefix(name, "/")
	p := Prefix(tenant)
	return tenant > 1 && len(name) > len(p) && strings.HasPrefix(name, p)
}

// OwnerOf is the tenant an existing object on a node belongs to, from its
// Label value and its name together: the label must name a tenant other
// than the platform and the name must carry that tenant's Prefix. Either
// alone is not enough (a platform container may carry any label, and any
// name may start with "t2-"), so anything else is the platform's (0).
// Core uses it to say whose a container is in search, live state and
// telemetry; nothing a container emits about itself is read.
func OwnerOf(label, name string) int64 {
	label = strings.TrimSpace(label)
	t, err := strconv.ParseInt(label, 10, 64)
	if err != nil || t <= 1 || strconv.FormatInt(t, 10) != label || !Owns(t, name) {
		return 0
	}
	return t
}

// tenantName is a name in a tenant's form ("t<digits>-"), with or without
// Docker's leading slash.
var tenantName = regexp.MustCompile(`^/?t[0-9]+-`)

// LabelsUntrusted reports whether an object's labels are tenant input, so
// that no WeManageIt feature may act on its "wemanageit." or
// "io.wemanageit." labels (shared bindings, run options, previews, profile
// scraping, web addresses): it carries the tenant label at all, whatever
// its value, or its name has a tenant's form. A tenant's Compose services
// inherit their images' labels, which nobody checks before Compose pulls,
// so such labels may say anything. Erring this way only costs a platform
// container named like a tenant's its WeManageIt labels.
func LabelsUntrusted(labels map[string]string, name string) bool {
	if _, ok := labels[Label]; ok {
		return true
	}
	return tenantName.MatchString(name)
}

// shortName is a name a tenant gives an object before Core prefixes it.
var shortName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)

// projectName is a Compose project name, prefixed.
var projectName = regexp.MustCompile(`^t[0-9]+-[a-z0-9][a-z0-9_-]{0,62}$`)

// Name is the name Core gives a tenant's object called short: Prefix plus
// short, lower-case. A short name that is not a plain name is refused.
func Name(tenant int64, short string) (string, error) {
	short = strings.ToLower(strings.TrimSpace(short))
	if !shortName.MatchString(short) {
		return "", &Refused{What: "names other than lower-case letters, digits, dots, dashes and underscores"}
	}
	return Prefix(tenant) + short, nil
}

// Refused is a tenant task the policy does not allow. What says what, in
// words a tenant member can act on; it never names another tenant.
type Refused struct{ What string }

func (e *Refused) Error() string { return "Not allowed inside a tenant: " + e.What }

// IsRefused reports whether err is a policy refusal.
func IsRefused(err error) bool {
	var r *Refused
	return errors.As(err, &r)
}

func refuse(what string) error { return &Refused{What: what} }

// noPulls is the refusal of image pulls for tenants: only images already on
// the server can be used.
const noPulls = "image pulls; only images already on the server can be used"

// TenantOf is the tenant a task is for, from its Tenant field: 0 for a
// platform task. A malformed or platform value is an error.
func TenantOf(task agentprotocol.Task) (int64, error) {
	if task.Tenant == "" {
		return 0, nil
	}
	t, err := strconv.ParseInt(task.Tenant, 10, 64)
	if err != nil || t <= 1 || strconv.FormatInt(t, 10) != task.Tenant {
		return 0, errors.New("Malformed task tenant")
	}
	return t, nil
}

// Object is an existing object a tenant task acts on, which the agent
// checks carries the tenant's Label before running the task.
type Object struct {
	// Kind is "container", "network" or "volume".
	Kind string
	// Ref is its ID or name as the task names it.
	Ref string
}

// HostPort is a port a tenant task publishes on the node.
type HostPort struct {
	Port  int
	Proto string
}

// Need is what a tenant task needs checked on the node itself, beyond its
// own shape: objects that must carry the tenant's label, and host ports
// that no other tenant's or the platform's running container may publish.
type Need struct {
	Tenant  int64
	Objects []Object
	Ports   []HostPort
}

// Kinds of task a tenant may send. Everything else (terminals, host
// information and changes, builds, backups, Git checkouts, Compose bundles
// with their options and commands, Kubernetes, packages, Fail2ban,
// CrowdSec, firewalls, uptime, Observe, relays, upgrades) acts on the node
// and is refused.
const (
	KindDocker  = "docker"
	KindCompose = "compose"
)

// Prepare is Core's step for a task a module built for tenant: it sets the
// task's tenant, names and labels what the task creates (the tenant's own
// names become Prefix plus the name; labels the tenant set under a reserved
// prefix are refused), forces list filters to the tenant's label, and then
// checks the result exactly as the agent will (Check).
func Prepare(tenant int64, task agentprotocol.Task) (agentprotocol.Task, Need, error) {
	if tenant <= 1 {
		return task, Need{}, errors.New("Not a tenant")
	}
	if task.Tenant != "" && task.Tenant != strconv.FormatInt(tenant, 10) {
		return task, Need{}, refuse("work for another tenant")
	}
	task.Tenant = strconv.FormatInt(tenant, 10)
	var err error
	switch task.Kind {
	case KindDocker:
		task, err = prepareDocker(tenant, task)
	case KindCompose:
		var project string
		if project, err = Name(tenant, task.Project); err != nil {
			return task, Need{}, err
		}
		task.Project = project
		task.Definition, err = PrepareCompose(tenant, task.Definition)
	default:
		err = refuse("this kind of server operation")
	}
	if err != nil {
		return task, Need{}, err
	}
	need, err := Check(task)
	return task, need, err
}

// Check checks a prepared tenant task: Core runs it before sending, and
// the agent before running. It returns what the agent must still check on
// the node (Need). A task with no tenant is not checked here.
func Check(task agentprotocol.Task) (Need, error) {
	tenant, err := TenantOf(task)
	if err != nil || tenant == 0 {
		return Need{}, errors.New("Not a tenant task")
	}
	if task.Artifact || task.ArtifactSHA256 != "" {
		return Need{}, refuse("file transfers to the server")
	}
	switch task.Kind {
	case KindDocker:
		return checkDocker(tenant, task)
	case KindCompose:
		if !projectName.MatchString(task.Project) || !Owns(tenant, task.Project) {
			return Need{}, refuse("a Compose project outside the tenant")
		}
		switch task.Action {
		case "validate", "deploy", "create", "images", "down":
		case "pull":
			return Need{}, refuse(noPulls)
		default:
			return Need{}, refuse("this Compose operation")
		}
		if len(task.Body) > 0 || len(task.Header) > 0 || task.Method != "" || task.Path != "" {
			return Need{}, refuse("Compose options")
		}
		ports, err := CheckCompose(tenant, task.Definition)
		if err != nil {
			return Need{}, err
		}
		return Need{Tenant: tenant, Ports: ports}, nil
	}
	return Need{}, refuse("this kind of server operation")
}

// reservedLabel reports a label key a tenant may not set.
func reservedLabel(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, p := range reservedLabels {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// defaultCaps is Docker's default capability set less NET_RAW. Naming one
// of them in cap_add changes nothing, so it is allowed; every other
// capability is refused. NET_RAW is dropped from every tenant container:
// raw sockets let a container forge its source address and answer ARP
// and neighbour discovery for others on its network.
var defaultCaps = map[string]bool{
	"CHOWN": true, "DAC_OVERRIDE": true, "FSETID": true, "FOWNER": true, "MKNOD": true,
	"SETGID": true, "SETUID": true, "SETFCAP": true, "SETPCAP": true, "NET_BIND_SERVICE": true,
	"SYS_CHROOT": true, "KILL": true, "AUDIT_WRITE": true,
}

// dropsRaw reports whether a cap_drop list drops NET_RAW.
func dropsRaw(drops []string) bool {
	for _, d := range drops {
		d = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(d)), "CAP_")
		if d == "NET_RAW" || d == "ALL" {
			return true
		}
	}
	return false
}

func defaultCap(c string) bool {
	c = strings.ToUpper(strings.TrimSpace(c))
	return defaultCaps[strings.TrimPrefix(c, "CAP_")]
}

// safeSecurityOpt is the only security option a tenant may set.
func safeSecurityOpt(o string) bool {
	o = strings.ToLower(strings.TrimSpace(o))
	return o == "no-new-privileges" || o == "no-new-privileges:true" || o == "no-new-privileges=true"
}

// MinPort is the lowest host port a tenant may publish on a node; lower
// ports are the node's own services.
const MinPort = 1024

// parsePorts reads a host port or range ("8080", "8000-8010") into ports;
// "" (a port Docker chooses) adds nothing.
func parsePorts(spec, proto string) ([]HostPort, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	lo, hi, isRange := strings.Cut(spec, "-")
	a, err := strconv.Atoi(lo)
	if err != nil {
		return nil, refuse("host ports that are not numbers")
	}
	b := a
	if isRange {
		if b, err = strconv.Atoi(hi); err != nil || b < a {
			return nil, refuse("host port ranges that are not ranges")
		}
	}
	if a < MinPort || b > 65535 {
		return nil, refuse("host ports below 1024")
	}
	if b-a >= 1000 {
		return nil, refuse("more than 1000 host ports in one range")
	}
	if proto == "" {
		proto = "tcp"
	}
	switch proto {
	case "tcp", "udp", "sctp":
	default:
		return nil, refuse("this port protocol")
	}
	out := make([]HostPort, 0, b-a+1)
	for p := a; p <= b; p++ {
		out = append(out, HostPort{Port: p, Proto: proto})
	}
	return out, nil
}

// MaxHostPorts is the most host ports one container, or one Compose file
// with its replicas, may publish, the ports Docker chooses included: Docker
// runs a forwarding process per published port and address family on the
// node, which every tenant shares.
const MaxHostPorts = 100

// rangeSize is how many ports a container port or range ("80",
// "8000-8010", "80/tcp") names; one when it cannot be read, which Docker
// then refuses itself.
func rangeSize(spec string) int {
	spec, _, _ = strings.Cut(strings.TrimSpace(spec), "/")
	lo, hi, ok := strings.Cut(spec, "-")
	if !ok {
		return 1
	}
	a, err1 := strconv.Atoi(lo)
	b, err2 := strconv.Atoi(hi)
	if err1 != nil || err2 != nil || b < a {
		return 1
	}
	return b - a + 1
}

// anyHost reports a host address that publishes on every interface, the
// only kind a tenant may use: a specific address could be one the node's
// own services listen on.
func anyHost(ip string) bool {
	switch strings.Trim(strings.TrimSpace(ip), "[]") {
	case "", "0.0.0.0", "::":
		return true
	}
	return false
}

// Clash reports the first of want that a running container of anyone
// other than tenant publishes (taken), or nil.
func Clash(want, taken []HostPort) *HostPort {
	used := map[HostPort]bool{}
	for _, p := range taken {
		used[p] = true
	}
	for _, p := range want {
		if used[p] {
			return &p
		}
	}
	return nil
}
