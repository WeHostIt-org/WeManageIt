package inventory

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/modules/fleets"
)

// Live reads Core cannot get from its own tables; server.go sets them.
type Live struct {
	// Containers lists an engine's containers (docker /containers/json).
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// EngineInfo is an engine's /info (ID, Name, OperatingSystem …).
	EngineInfo func(ctx context.Context, environmentID string) (map[string]any, error)
	// KubeObjects lists a cluster's objects.
	KubeObjects func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Asleep reports whether an asynchronous server is between check-ins.
	Asleep func(ctx context.Context, environmentID string) bool
	// HostIdentity is what a server's agent reported about its machine:
	// machine-id, SMBIOS UUID, serial, vendor, model, MACs.
	HostIdentity func(ctx context.Context, environmentID string) (map[string]string, []string, error)
	// Exposure is plugins' ingress evidence: host → container name per
	// environment (Pangolin).
	Exposure func(ctx context.Context) (map[string]ExposedTarget, error)
	// StackDefinitions calls each with every saved stack's opened
	// definition (stacks.Module.Definitions).
	StackDefinitions func(ctx context.Context, each func(id, name, environmentID, definition string)) error
	// Apps maps a Compose project on an environment to the plugin app
	// that manages it (environment/project → plugin label).
	Apps func(ctx context.Context) (map[string]string, error)
}

// ExposedTarget is where a plugin says a public host is routed.
type ExposedTarget struct {
	EnvironmentID string
	Container     string
	Plugin        string
}

// liveBudget is how long one environment may take (§6.1, as search).
const liveBudget = 4 * time.Second

// CoreSources are the collectors for Core's own modules (§6.2). Order
// matters only for edges whose endpoints another source owns: those
// resolve on the next round.
func (m *Module) CoreSources(live Live) []Source {
	return []Source{
		{Name: "core:servers", Collect: func(ctx context.Context) (Batch, error) { return m.collectServers(ctx, live) }},
		{Name: "core:fleets", Collect: m.collectFleets},
		{Name: "core:registries", Collect: m.collectRegistries},
		{Name: "core:stacks", Collect: func(ctx context.Context) (Batch, error) { return m.collectStacks(ctx, live) }},
		{Name: "core:containers", Collect: func(ctx context.Context) (Batch, error) { return m.collectContainers(ctx, live) }},
		{Name: "core:kubernetes", Collect: func(ctx context.Context) (Batch, error) { return m.collectKubernetes(ctx, live) }},
		{Name: "core:swarm", Collect: m.collectSwarm},
		{Name: "core:proxmox", Collect: m.collectProxmox},
		{Name: "core:backups", Collect: m.collectBackups},
		{Name: "core:uptime", Collect: m.collectUptime},
		{Name: "core:databases", Collect: m.collectDatabases},
		{Name: "core:websites", Collect: m.collectWebsites},
		{Name: "core:automation", Collect: m.collectAutomation},
		{Name: "core:delivery", Collect: m.collectDelivery},
		{Name: "core:web", Collect: func(ctx context.Context) (Batch, error) { return m.collectWeb(ctx, live) }},
	}
}

type envRow struct {
	id, name, endpoint, kind string
	tags                     []string
	agent                    bool
	approved, revoked        bool
	lastSeen                 *time.Time
	version, platform        string
}

func (m *Module) environments(ctx context.Context) ([]envRow, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,e.endpoint,e.kind,COALESCE(e.tags,'{}'),a.id IS NOT NULL,COALESCE(a.approved,true),COALESCE(a.revoked,false),a.last_seen,COALESCE(a.version,''),COALESCE(a.platform,'')
 FROM environments e LEFT JOIN agents a ON a.id=e.id ORDER BY e.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []envRow
	for rows.Next() {
		var e envRow
		if err := rows.Scan(&e.id, &e.name, &e.endpoint, &e.kind, &e.tags, &e.agent, &e.approved, &e.revoked, &e.lastSeen, &e.version, &e.platform); err != nil {
			return nil, err
		}
		if strings.HasPrefix(e.endpoint, "agent://") {
			e.agent = true
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// envKey is the asset key of an environment.
func envKey(e envRow) string {
	if e.kind == "kubernetes" {
		return "cluster:" + e.id
	}
	return "server:" + e.id
}

func (m *Module) collectServers(ctx context.Context, live Live) (Batch, error) {
	envs, err := m.environments(ctx)
	if err != nil {
		return Batch{}, err
	}
	b := Batch{Complete: true}
	for _, e := range envs {
		trusted := !e.agent || (e.approved && !e.revoked)
		facts := map[string]any{"tags": e.tags}
		a := Asset{Key: envKey(e), Name: e.name, Ref: e.id, PermKind: "server", PermID: e.id, Scope: e.id}
		if e.kind == "kubernetes" {
			a.Kind = "cluster"
			facts["endpoint"] = hostOf(e.endpoint)
		} else {
			a.Kind = "server"
			facts["engine"] = "docker"
			if e.agent {
				facts["engine"] = "agent"
				facts["approved"] = e.approved
				facts["revoked"] = e.revoked
				facts["agentVersion"] = e.version
				facts["platform"] = e.platform
				if e.lastSeen != nil {
					facts["lastSeen"] = e.lastSeen.UTC().Format(time.RFC3339)
				}
				state := "online"
				switch {
				case e.revoked:
					state = "revoked"
				case !e.approved:
					state = "pending"
				case live.Asleep != nil && live.Asleep(ctx, e.id):
					state = "asleep"
				case e.lastSeen == nil || time.Since(*e.lastSeen) > 2*time.Minute:
					state = "offline"
				}
				facts["state"] = state
			} else {
				facts["endpoint"] = hostOf(e.endpoint)
			}
			if h := hostOf(e.endpoint); h != "" && !e.agent && net.ParseIP(h) != nil {
				a.Identifiers = append(a.Identifiers, Identifier{Scheme: "ip", Value: h, Strength: 1, Trusted: trusted})
			}
			// Engine facts and the engine's ID, read live and kept when the
			// engine cannot answer.
			if live.EngineInfo != nil && facts["state"] != "asleep" && facts["state"] != "pending" && facts["state"] != "revoked" {
				cctx, cancel := context.WithTimeout(ctx, liveBudget)
				info, err := live.EngineInfo(cctx, e.id)
				cancel()
				if err != nil {
					b.Unreachable = append(b.Unreachable, e.id)
					if facts["state"] == nil {
						facts["state"] = "unreachable"
					}
				} else {
					if facts["state"] == nil {
						facts["state"] = "online"
					}
					for k, f := range map[string]string{"Name": "hostname", "OperatingSystem": "os", "KernelVersion": "kernel", "Architecture": "architecture", "ServerVersion": "engineVersion"} {
						if s, _ := info[k].(string); s != "" {
							facts[f] = s
						}
					}
					if n, ok := info["NCPU"].(float64); ok {
						facts["cpus"] = int(n)
					}
					if n, ok := info["MemTotal"].(float64); ok {
						facts["memory"] = int64(n)
					}
					if id, _ := info["ID"].(string); id != "" {
						a.Identifiers = append(a.Identifiers, Identifier{Scheme: "docker-engine-id", Value: id, Strength: 3, Trusted: trusted})
					}
					if h, _ := info["Name"].(string); h != "" {
						a.Identifiers = append(a.Identifiers, Identifier{Scheme: "hostname", Value: h, Strength: 1, Trusted: trusted})
					}
				}
			}
			if e.agent && live.HostIdentity != nil {
				if ids, macs, err := live.HostIdentity(ctx, e.id); err == nil {
					for _, k := range []string{"vendor", "model", "serial", "biosVersion", "chassis"} {
						if ids[k] != "" {
							facts[k] = ids[k]
						}
					}
					for scheme, k := range map[string]string{"machine-id": "machineId", "smbios-uuid": "smbiosUuid", "serial": "serial"} {
						if ids[k] != "" {
							a.Identifiers = append(a.Identifiers, Identifier{Scheme: scheme, Value: ids[k], Strength: 3, Trusted: trusted})
						}
					}
					if p, c := ids["cloudProvider"], ids["cloudInstance"]; p != "" && c != "" {
						a.Identifiers = append(a.Identifiers, Identifier{Scheme: "cloud-instance:" + p, Value: c, Strength: 3, Trusted: trusted})
					}
					for _, mac := range macs {
						a.Identifiers = append(a.Identifiers, Identifier{Scheme: "mac", Value: mac, Strength: 2, Trusted: trusted})
					}
				}
			}
		}
		a.Facts = facts
		b.Assets = append(b.Assets, a)
	}
	return b, nil
}

func (m *Module) collectFleets(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	rows, err := m.DB.Query(ctx, `SELECT g.id::text,g.name,g.kind,g.purpose,COALESCE(g.match_tags,'{}') FROM fleet_groups g ORDER BY g.name`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, name, kind, purpose string
		var tags []string
		if err := rows.Scan(&id, &name, &kind, &purpose, &tags); err != nil {
			rows.Close()
			return b, err
		}
		b.Assets = append(b.Assets, Asset{Key: "fleet:" + id, Kind: "fleet", Name: name, Ref: id, PermKind: "fleet", PermID: id,
			Facts: map[string]any{"kind": kind, "purpose": purpose, "matchTags": tags}})
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT m.group_id::text,m.environment_id::text,e.kind FROM `+fleets.MemberRows+` m JOIN environments e ON e.id=m.environment_id`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var group, env, kind string
		if rows.Scan(&group, &env, &kind) == nil {
			b.Edges = append(b.Edges, Edge{From: envKey(envRow{id: env, kind: kind}), To: "fleet:" + group, Type: PartOf, Rule: "fleet.member"})
		}
	}
	return b, rows.Err()
}

// composeFile is the part of a Compose definition the inventory reads.
type composeFile struct {
	Services map[string]struct {
		Image         string    `yaml:"image"`
		ContainerName string    `yaml:"container_name"`
		DependsOn     yaml.Node `yaml:"depends_on"`
		Environment   yaml.Node `yaml:"environment"`
		Volumes       []any     `yaml:"volumes"`
		Healthcheck   *struct {
			Disable any       `yaml:"disable"`
			Test    yaml.Node `yaml:"test"`
		} `yaml:"healthcheck"`
		MemLimit any `yaml:"mem_limit"`
		CPUs     any `yaml:"cpus"`
		Deploy   struct {
			Resources struct {
				Limits struct {
					Memory any `yaml:"memory"`
					CPUs   any `yaml:"cpus"`
				} `yaml:"limits"`
			} `yaml:"resources"`
		} `yaml:"deploy"`
	} `yaml:"services"`
}

// runtimeFacts are what a Compose service says about how it runs, for
// Readiness: whether it has a health check of its own ("off" when it turns
// the image's off), and which resources it limits. Only that a limit is
// set is kept, not its size.
func (f composeFile) runtimeFacts(svc string) (health string, limits []string) {
	s := f.Services[svc]
	set := func(v any) bool {
		t := strings.TrimSpace(fmt.Sprint(v))
		return v != nil && t != "" && t != "0"
	}
	if h := s.Healthcheck; h != nil {
		health = "on"
		none := h.Test.Kind == yaml.SequenceNode && len(h.Test.Content) == 1 && strings.EqualFold(h.Test.Content[0].Value, "NONE")
		if d := fmt.Sprint(h.Disable); d == "true" || none {
			health = "off"
		} else if h.Test.Kind == 0 {
			// Only its timing is changed: the image decides.
			health = ""
		}
	}
	limits = []string{}
	if set(s.MemLimit) || set(s.Deploy.Resources.Limits.Memory) {
		limits = append(limits, "memory")
	}
	if set(s.CPUs) || set(s.Deploy.Resources.Limits.CPUs) {
		limits = append(limits, "cpu")
	}
	return health, limits
}

// podFacts are the same for a Kubernetes workload: health is on when every
// container has a readiness or liveness probe, and a resource is limited
// when every container limits it.
func podFacts(template map[string]any) (health string, limits []string) {
	spec, _ := template["spec"].(map[string]any)
	list, _ := spec["containers"].([]any)
	limits = []string{}
	if len(list) == 0 {
		return "", limits
	}
	probed, memory, cpu := 0, 0, 0
	for _, c := range list {
		cm, _ := c.(map[string]any)
		if cm["readinessProbe"] != nil || cm["livenessProbe"] != nil {
			probed++
		}
		res, _ := cm["resources"].(map[string]any)
		lim, _ := res["limits"].(map[string]any)
		if lim["memory"] != nil {
			memory++
		}
		if lim["cpu"] != nil {
			cpu++
		}
	}
	health = "off"
	if probed == len(list) {
		health = "on"
	}
	if memory == len(list) {
		limits = append(limits, "memory")
	}
	if cpu == len(list) {
		limits = append(limits, "cpu")
	}
	return health, limits
}

// dependsOn reads depends_on as a list or a map.
func dependsOn(n yaml.Node) []string {
	var out []string
	switch n.Kind {
	case yaml.SequenceNode:
		for _, c := range n.Content {
			out = append(out, c.Value)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			out = append(out, n.Content[i].Value)
		}
	}
	return out
}

// hostSuffixes are environment names that hold an address (§6.2
// infer.env-host). Only their host part is kept; values of names that look
// secret are never read.
var hostSuffixes = []string{"_HOST", "_HOSTNAME", "_URL", "_ADDR", "_ADDRESS", "_DSN", "_SERVER", "_ENDPOINT"}

// address is the part of a setting's value that is kept.
type address struct {
	host string
	port int
}

// envHosts lists the addresses that address-like environment variables name.
func envHosts(n yaml.Node) map[string]address {
	pairs := map[string]string{}
	switch n.Kind {
	case yaml.SequenceNode:
		for _, c := range n.Content {
			k, v, _ := strings.Cut(c.Value, "=")
			pairs[k] = v
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			pairs[n.Content[i].Value] = n.Content[i+1].Value
		}
	}
	out := map[string]address{}
	for k, v := range pairs {
		upper := strings.ToUpper(k)
		if secretish.MatchString(upper) || strings.Contains(v, "${") {
			continue
		}
		ok := false
		for _, s := range hostSuffixes {
			if strings.HasSuffix(upper, s) {
				ok = true
			}
		}
		if !ok {
			continue
		}
		if h := hostOf(v); h != "" {
			out[k] = address{h, portOf(v)}
		}
	}
	return out
}

// imageRegistry is the registry host of an image reference, "" for
// Docker Hub.
func imageRegistry(image string) string {
	first, _, ok := strings.Cut(image, "/")
	if !ok || !(strings.ContainsAny(first, ".:") || first == "localhost") {
		return ""
	}
	return strings.ToLower(first)
}

func (m *Module) registriesByHost(ctx context.Context) map[string]string {
	out := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,address FROM registries`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, address string
		if rows.Scan(&id, &address) == nil {
			if h := hostOf(address); h != "" {
				if _, port, err := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(address, "https://"), "http://")); err == nil && port != "" {
					h += ":" + port
				}
				out[h] = id
			}
		}
	}
	return out
}

func (m *Module) collectStacks(ctx context.Context, live Live) (Batch, error) {
	b := Batch{Complete: true}
	if live.StackDefinitions == nil {
		return b, nil
	}
	registries := m.registriesByHost(ctx)
	kinds := m.names(ctx, `SELECT id::text,kind FROM environments`)
	inference := m.settings(ctx).Inference
	databases := m.knownDatabases(ctx)
	// Definitions are sealed; the stacks module opens each for this call
	// only, and only their structure is kept (§6.3).
	err := live.StackDefinitions(ctx, func(id, name, env, definition string) {
		kind := kinds[env]
		key := "stack:" + id
		var file composeFile
		parseErr := yaml.Unmarshal([]byte(definition), &file)
		names := make([]string, 0, len(file.Services))
		for n := range file.Services {
			names = append(names, n)
		}
		sort.Strings(names)
		b.Assets = append(b.Assets, Asset{Key: key, Kind: "stack", Name: name, Ref: id, PermKind: "stack", PermID: id, Scope: env,
			Facts: map[string]any{"environmentId": env, "services": names, "valid": parseErr == nil}})
		b.Edges = append(b.Edges, Edge{From: key, To: envKey(envRow{id: env, kind: kind}), Type: RunsOn, Rule: "compose.service"})
		for _, svc := range names {
			s := file.Services[svc]
			skey := "stack-service:" + id + "/" + svc
			facts := map[string]any{"image": s.Image, "stack": name}
			health, limits := file.runtimeFacts(svc)
			facts["limits"] = limits
			if health != "" {
				facts["healthcheck"] = health
			}
			b.Assets = append(b.Assets, Asset{Key: skey, Kind: "stack-service", Name: name + "/" + svc, Ref: id, PermKind: "stack", PermID: id, Scope: env, Facts: facts})
			b.Edges = append(b.Edges, Edge{From: skey, To: key, Type: PartOf, Rule: "compose.service"})
			uses := func(host string, port int, evidence map[string]any) {
				if d, e, ok := databaseEdge(databases, env, id, name, file, host, port); ok && (inference || e.Origin != Inferred) {
					e.From, e.To, e.Type, e.Via, e.Evidence = skey, "database:"+d, DependsOn, "database", evidence
					b.Edges = append(b.Edges, e)
				}
			}
			for _, dep := range dependsOn(s.DependsOn) {
				uses(dep, 0, map[string]any{"depends_on": dep})
				if _, ok := file.Services[dep]; ok {
					b.Edges = append(b.Edges, Edge{From: skey, To: "stack-service:" + id + "/" + dep, Type: DependsOn, Via: "compose", Rule: "compose.depends-on", Evidence: map[string]any{"depends_on": dep}})
				}
			}
			if reg := imageRegistry(s.Image); reg != "" {
				if rid, ok := registries[reg]; ok {
					b.Edges = append(b.Edges, Edge{From: skey, To: "registry:" + rid, Type: DependsOn, Via: "image", Rule: "image.registry", Evidence: map[string]any{"image": s.Image}})
				}
			}
			for variable, at := range envHosts(s.Environment) {
				if at.host != svc {
					uses(at.host, at.port, map[string]any{"variable": variable, "host": at.host})
				}
			}
			if inference {
				for variable, at := range envHosts(s.Environment) {
					host := at.host
					if host == svc {
						continue
					}
					if _, ok := file.Services[host]; ok {
						b.Edges = append(b.Edges, Edge{From: skey, To: "stack-service:" + id + "/" + host, Type: DependsOn, Via: "environment", Origin: Inferred, Confidence: 0.6,
							Rule: "infer.env-host", Evidence: map[string]any{"variable": variable, "host": host}})
					}
				}
			}
		}
	})
	return b, err
}

func text(row map[string]any, key string) string { s, _ := row[key].(string); return s }

func containerName(row map[string]any) string {
	names, _ := row["Names"].([]any)
	if len(names) > 0 {
		if n, ok := names[0].(string); ok {
			return strings.TrimPrefix(n, "/")
		}
	}
	id := text(row, "Id")
	return id[:min(12, len(id))]
}

func (m *Module) collectContainers(ctx context.Context, live Live) (Batch, error) {
	b := Batch{Complete: true}
	if live.Containers == nil {
		return b, nil
	}
	envs, err := m.environments(ctx)
	if err != nil {
		return b, err
	}
	registries := m.registriesByHost(ctx)
	// Saved stacks by environment and name, for container → stack.
	stacksByName := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,environment_id::text,name FROM stacks`); err == nil {
		for rows.Next() {
			var id, env, name string
			if rows.Scan(&id, &env, &name) == nil {
				stacksByName[env+"/"+name] = id
			}
		}
		rows.Close()
	}
	var apps map[string]string
	if live.Apps != nil {
		apps, _ = live.Apps(ctx)
	}
	for _, e := range envs {
		if e.kind == "kubernetes" {
			continue
		}
		if e.agent && (!e.approved || e.revoked || (live.Asleep != nil && live.Asleep(ctx, e.id))) {
			b.Unreachable = append(b.Unreachable, e.id)
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, liveBudget)
		list, err := live.Containers(cctx, e.id)
		cancel()
		if err != nil {
			b.Unreachable = append(b.Unreachable, e.id)
			continue
		}
		server := envKey(e)
		for _, row := range list {
			name := containerName(row)
			key := "container:" + e.id + "/" + name
			labels, _ := row["Labels"].(map[string]any)
			project, _ := labels["com.docker.compose.project"].(string)
			service, _ := labels["com.docker.compose.service"].(string)
			image := text(row, "Image")
			facts := map[string]any{"containerId": text(row, "Id"), "image": image, "state": text(row, "State"), "status": text(row, "Status")}
			if project != "" {
				facts["project"] = project
			}
			if service != "" {
				facts["service"] = service
			}
			if strings.Contains(text(row, "Status"), "(unhealthy)") {
				facts["health"] = "unhealthy"
			} else if strings.Contains(text(row, "Status"), "(healthy)") {
				facts["health"] = "healthy"
			}
			var ports []string
			if ps, ok := row["Ports"].([]any); ok {
				for _, p := range ps {
					pm, _ := p.(map[string]any)
					priv, _ := pm["PrivatePort"].(float64)
					pub, _ := pm["PublicPort"].(float64)
					typ, _ := pm["Type"].(string)
					s := fmt.Sprintf("%d/%s", int(priv), typ)
					if pub > 0 {
						s = fmt.Sprintf("%d->%s", int(pub), s)
					}
					if !slices.Contains(ports, s) {
						ports = append(ports, s)
					}
				}
			}
			sort.Strings(ports)
			facts["ports"] = ports
			a := Asset{Key: key, Kind: "container", Name: name, Ref: text(row, "Id"), PermKind: "server", PermID: e.id, Scope: e.id}
			var networks []string
			if ns, ok := row["NetworkSettings"].(map[string]any); ok {
				nets, _ := ns["Networks"].(map[string]any)
				for n, v := range nets {
					networks = append(networks, n)
					vm, _ := v.(map[string]any)
					if ip, _ := vm["IPAddress"].(string); ip != "" {
						a.Identifiers = append(a.Identifiers, Identifier{Scheme: "ip", Value: ip, Strength: 1, Trusted: true})
					}
				}
			}
			sort.Strings(networks)
			facts["networks"] = networks
			a.Facts = facts
			b.Assets = append(b.Assets, a)
			b.Edges = append(b.Edges, Edge{From: key, To: server, Type: RunsOn, Rule: "compose.project"})
			if project != "" {
				if sid, ok := stacksByName[e.id+"/"+project]; ok {
					b.Edges = append(b.Edges, Edge{From: key, To: "stack:" + sid, Type: PartOf, Rule: "compose.project", Evidence: map[string]any{"label": "com.docker.compose.project", "value": project}})
					if service != "" {
						b.Edges = append(b.Edges, Edge{From: key, To: "stack-service:" + sid + "/" + service, Type: PartOf, Rule: "compose.service", Evidence: map[string]any{"label": "com.docker.compose.service", "value": service}})
					}
				}
				if label, ok := apps[e.id+"/"+project]; ok {
					facts["app"] = label
				}
			}
			if reg := imageRegistry(image); reg != "" {
				if rid, ok := registries[reg]; ok {
					b.Edges = append(b.Edges, Edge{From: key, To: "registry:" + rid, Type: DependsOn, Via: "image", Rule: "image.registry", Evidence: map[string]any{"image": image}})
				}
			}
			if ms, ok := row["Mounts"].([]any); ok {
				for _, mt := range ms {
					mm, _ := mt.(map[string]any)
					if t, _ := mm["Type"].(string); t != "volume" {
						continue
					}
					vname, _ := mm["Name"].(string)
					if vname == "" {
						continue
					}
					vkey := "volume:" + e.id + "/" + vname
					b.Assets = append(b.Assets, Asset{Key: vkey, Kind: "volume", Name: vname, Ref: vname, PermKind: "server", PermID: e.id, Scope: e.id,
						Facts: map[string]any{"driver": text(mm, "Driver")}})
					b.Edges = append(b.Edges, Edge{From: key, To: vkey, Type: StoresOn, Rule: "compose.volume", Evidence: map[string]any{"destination": text(mm, "Destination")}})
					b.Edges = append(b.Edges, Edge{From: vkey, To: server, Type: RunsOn, Rule: "compose.volume"})
				}
			}
		}
	}
	return b, nil
}

// kubeMeta reads an object's kind, namespace, name, labels.
func kubeMeta(o map[string]any) (kind, ns, name string, labels map[string]any) {
	kind, _ = o["kind"].(string)
	meta, _ := o["metadata"].(map[string]any)
	ns, _ = meta["namespace"].(string)
	name, _ = meta["name"].(string)
	labels, _ = meta["labels"].(map[string]any)
	return
}

var workloadKinds = map[string]bool{"Deployment": true, "StatefulSet": true, "DaemonSet": true, "CronJob": true, "Job": false, "ReplicaSet": false, "Pod": false}

func (m *Module) collectKubernetes(ctx context.Context, live Live) (Batch, error) {
	b := Batch{Complete: true}
	if live.KubeObjects == nil {
		return b, nil
	}
	envs, err := m.environments(ctx)
	if err != nil {
		return b, err
	}
	for _, e := range envs {
		if e.kind != "kubernetes" {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 3*liveBudget)
		objects, err := live.KubeObjects(cctx, e.id)
		cancel()
		if err != nil {
			b.Unreachable = append(b.Unreachable, e.id)
			continue
		}
		cluster := "cluster:" + e.id
		namespaces := map[string]bool{}
		type workload struct {
			key    string
			labels map[string]any
			ns     string
		}
		var workloads []workload
		var services, ingresses []map[string]any
		for _, o := range objects {
			kind, ns, name, labels := kubeMeta(o)
			switch {
			case kind == "Node":
				key := "k8s-node:" + e.id + "/" + name
				facts := map[string]any{}
				status, _ := o["status"].(map[string]any)
				ni, _ := status["nodeInfo"].(map[string]any)
				for k, f := range map[string]string{"kubeletVersion": "kubeletVersion", "osImage": "os", "kernelVersion": "kernel", "architecture": "architecture"} {
					if s, _ := ni[k].(string); s != "" {
						facts[f] = s
					}
				}
				a := Asset{Key: key, Kind: "k8s-node", Name: name, Ref: name, PermKind: "server", PermID: e.id, Scope: e.id, Facts: facts}
				meta, _ := o["metadata"].(map[string]any)
				if uid, _ := meta["uid"].(string); uid != "" {
					a.Identifiers = append(a.Identifiers, Identifier{Scheme: "k8s-node-uid", Value: uid, Strength: 3, Trusted: true})
				}
				if id, _ := ni["machineID"].(string); id != "" {
					a.Identifiers = append(a.Identifiers, Identifier{Scheme: "machine-id", Value: id, Strength: 3, Trusted: true})
				}
				if id, _ := ni["systemUUID"].(string); id != "" {
					a.Identifiers = append(a.Identifiers, Identifier{Scheme: "smbios-uuid", Value: id, Strength: 3, Trusted: true})
				}
				b.Assets = append(b.Assets, a)
				b.Edges = append(b.Edges, Edge{From: key, To: cluster, Type: PartOf, Rule: "env.server"})
				continue
			case ns == "":
				continue
			}
			namespaces[ns] = true
			objKey := "k8s-object:" + e.id + "/" + ns + "/" + kind + "/" + name
			switch {
			case workloadKinds[kind]:
				spec, _ := o["spec"].(map[string]any)
				facts := map[string]any{"objectKind": kind, "namespace": ns}
				if r, ok := spec["replicas"].(float64); ok {
					facts["replicas"] = int(r)
				}
				status, _ := o["status"].(map[string]any)
				if r, ok := status["readyReplicas"].(float64); ok {
					facts["readyReplicas"] = int(r)
				} else if _, ok := facts["replicas"]; ok {
					facts["readyReplicas"] = 0
				}
				tmpl, _ := spec["template"].(map[string]any)
				pod := tmpl
				if kind == "CronJob" {
					job, _ := spec["jobTemplate"].(map[string]any)
					jspec, _ := job["spec"].(map[string]any)
					pod, _ = jspec["template"].(map[string]any)
				}
				if health, limits := podFacts(pod); health != "" {
					facts["limits"] = limits
					if kind != "CronJob" {
						facts["healthcheck"] = health
					}
				}
				tmeta, _ := tmpl["metadata"].(map[string]any)
				podLabels, _ := tmeta["labels"].(map[string]any)
				b.Assets = append(b.Assets, Asset{Key: objKey, Kind: "k8s-object", Name: ns + "/" + name, Ref: name, PermKind: "server", PermID: e.id, Scope: e.id, Facts: facts})
				b.Edges = append(b.Edges, Edge{From: objKey, To: "k8s-namespace:" + e.id + "/" + ns, Type: PartOf, Rule: "k8s.workload"})
				workloads = append(workloads, workload{key: objKey, labels: podLabels, ns: ns})
				_ = labels
			case kind == "Service":
				b.Assets = append(b.Assets, Asset{Key: objKey, Kind: "k8s-object", Name: ns + "/" + name, Ref: name, PermKind: "server", PermID: e.id, Scope: e.id, Facts: map[string]any{"objectKind": kind, "namespace": ns}})
				b.Edges = append(b.Edges, Edge{From: objKey, To: "k8s-namespace:" + e.id + "/" + ns, Type: PartOf, Rule: "k8s.service"})
				services = append(services, o)
			case kind == "Ingress":
				var hosts []string
				spec, _ := o["spec"].(map[string]any)
				rules, _ := spec["rules"].([]any)
				for _, r := range rules {
					rm, _ := r.(map[string]any)
					if h, _ := rm["host"].(string); h != "" {
						hosts = append(hosts, strings.ToLower(h))
					}
				}
				b.Assets = append(b.Assets, Asset{Key: objKey, Kind: "k8s-object", Name: ns + "/" + name, Ref: name, PermKind: "server", PermID: e.id, Scope: e.id, Facts: map[string]any{"objectKind": kind, "namespace": ns, "hosts": hosts}})
				b.Edges = append(b.Edges, Edge{From: objKey, To: "k8s-namespace:" + e.id + "/" + ns, Type: PartOf, Rule: "k8s.ingress"})
				ingresses = append(ingresses, o)
			}
		}
		for ns := range namespaces {
			key := "k8s-namespace:" + e.id + "/" + ns
			b.Assets = append(b.Assets, Asset{Key: key, Kind: "k8s-namespace", Name: ns, Ref: ns, PermKind: "server", PermID: e.id, Scope: e.id, Facts: map[string]any{"namespace": ns}})
			b.Edges = append(b.Edges, Edge{From: key, To: cluster, Type: PartOf, Rule: "k8s.workload"})
		}
		// A Service routes to the workloads whose pod labels match its
		// selector; an Ingress to the Services its rules name.
		for _, s := range services {
			_, ns, name, _ := kubeMeta(s)
			spec, _ := s["spec"].(map[string]any)
			selector, _ := spec["selector"].(map[string]any)
			if len(selector) == 0 {
				continue
			}
			for _, w := range workloads {
				if w.ns != ns || !matchLabels(selector, w.labels) {
					continue
				}
				b.Edges = append(b.Edges, Edge{From: "k8s-object:" + e.id + "/" + ns + "/Service/" + name, To: w.key, Type: RoutesTo, Rule: "k8s.service", Evidence: map[string]any{"selector": selector}})
			}
		}
		for _, in := range ingresses {
			_, ns, name, _ := kubeMeta(in)
			from := "k8s-object:" + e.id + "/" + ns + "/Ingress/" + name
			spec, _ := in["spec"].(map[string]any)
			for _, svc := range ingressServices(spec) {
				b.Edges = append(b.Edges, Edge{From: from, To: "k8s-object:" + e.id + "/" + ns + "/Service/" + svc, Type: RoutesTo, Rule: "k8s.ingress"})
			}
		}
	}
	return b, nil
}

func matchLabels(selector, labels map[string]any) bool {
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}

// ingressServices are the backend Services an Ingress names.
func ingressServices(spec map[string]any) []string {
	var out []string
	add := func(backend map[string]any) {
		if svc, ok := backend["service"].(map[string]any); ok {
			if n, _ := svc["name"].(string); n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		if n, _ := backend["serviceName"].(string); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if d, ok := spec["defaultBackend"].(map[string]any); ok {
		add(d)
	}
	rules, _ := spec["rules"].([]any)
	for _, r := range rules {
		rm, _ := r.(map[string]any)
		h, _ := rm["http"].(map[string]any)
		paths, _ := h["paths"].([]any)
		for _, p := range paths {
			pm, _ := p.(map[string]any)
			if be, ok := pm["backend"].(map[string]any); ok {
				add(be)
			}
		}
	}
	return out
}

func (m *Module) collectSwarm(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,cluster_id,health,health_summary FROM swarms ORDER BY name`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, name, cluster, health, summary string
		if err := rows.Scan(&id, &name, &cluster, &health, &summary); err != nil {
			rows.Close()
			return b, err
		}
		b.Assets = append(b.Assets, Asset{Key: "swarm:" + id, Kind: "swarm", Name: name, Ref: id, PermKind: "swarm", PermID: id,
			Facts: map[string]any{"clusterId": cluster, "health": health, "healthSummary": summary}})
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT swarm_id::text,environment_id::text FROM swarm_managers`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var swarm, env string
		if rows.Scan(&swarm, &env) == nil {
			b.Edges = append(b.Edges, Edge{From: "swarm:" + swarm, To: "server:" + env, Type: RunsOn, Via: "manager", Rule: "swarm.manager"})
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT swarm_id::text,name FROM swarm_stacks ORDER BY name`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var swarm, name string
		if rows.Scan(&swarm, &name) == nil {
			key := "swarm-stack:" + swarm + "/" + name
			b.Assets = append(b.Assets, Asset{Key: key, Kind: "swarm-stack", Name: name, Ref: name, PermKind: "swarm", PermID: swarm, Facts: map[string]any{}})
			b.Edges = append(b.Edges, Edge{From: key, To: "swarm:" + swarm, Type: RunsOn, Rule: "swarm.service"})
		}
	}
	return b, rows.Err()
}

type pveInventory struct {
	Nodes []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
		MaxCPU int    `json:"maxCpu"`
		MaxMem int64  `json:"maxMem"`
	} `json:"nodes"`
	Guests []struct {
		VMID     int      `json:"vmid"`
		Name     string   `json:"name"`
		Type     string   `json:"type"`
		Node     string   `json:"node"`
		Status   string   `json:"status"`
		Template bool     `json:"template"`
		MaxCPU   int      `json:"maxCpu"`
		MaxMem   int64    `json:"maxMem"`
		Tags     []string `json:"tags"`
		UUID     string   `json:"smbiosUuid"`
		MACs     []string `json:"macs"`
		Volumes  []struct {
			Storage string `json:"storage"`
		} `json:"volumes"`
	} `json:"guests"`
	Storage []struct {
		Name    string `json:"name"`
		Node    string `json:"node"`
		Type    string `json:"type"`
		Content string `json:"content"`
		Status  string `json:"status"`
		Shared  bool   `json:"shared"`
		Total   int64  `json:"total"`
	} `json:"storage"`
}

func (m *Module) collectProxmox(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,inventory FROM proxmox_integrations ORDER BY name`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, address string
		var raw []byte
		if err := rows.Scan(&id, &name, &address, &raw); err != nil {
			return b, err
		}
		cluster := "proxmox-cluster:" + id
		b.Assets = append(b.Assets, Asset{Key: cluster, Kind: "proxmox-cluster", Name: name, Ref: id, PermKind: "infrastructure", PermID: id, Scope: id,
			Facts: map[string]any{"url": stripURL(address)}})
		if len(raw) == 0 {
			// Never discovered: its nodes and guests are unknown, not gone.
			b.Unreachable = append(b.Unreachable, id)
			continue
		}
		var inv pveInventory
		if json.Unmarshal(raw, &inv) != nil {
			b.Unreachable = append(b.Unreachable, id)
			continue
		}
		for _, n := range inv.Nodes {
			key := "proxmox-node:" + id + "/" + n.Name
			b.Assets = append(b.Assets, Asset{Key: key, Kind: "proxmox-node", Name: n.Name, Ref: n.Name, PermKind: "infrastructure", PermID: id, Scope: id,
				Facts: map[string]any{"state": n.Status, "cpus": n.MaxCPU, "memory": n.MaxMem}, Identifiers: []Identifier{{Scheme: "hostname", Value: n.Name, Strength: 1, Trusted: true}}})
			b.Edges = append(b.Edges, Edge{From: key, To: cluster, Type: PartOf, Rule: "pve.guest"})
		}
		storageKey := func(name, node string, shared bool) string {
			if shared {
				return "proxmox-storage:" + id + "/" + name
			}
			return "proxmox-storage:" + id + "/" + node + "/" + name
		}
		shared := map[string]bool{}
		seen := map[string]bool{}
		for _, s := range inv.Storage {
			shared[s.Name] = shared[s.Name] || s.Shared
			key := storageKey(s.Name, s.Node, s.Shared)
			if seen[key] {
				continue
			}
			seen[key] = true
			b.Assets = append(b.Assets, Asset{Key: key, Kind: "proxmox-storage", Name: s.Name, Ref: s.Name, PermKind: "infrastructure", PermID: id, Scope: id,
				Facts: map[string]any{"type": s.Type, "content": s.Content, "state": s.Status, "shared": s.Shared, "total": s.Total}})
			if s.Shared {
				b.Edges = append(b.Edges, Edge{From: key, To: cluster, Type: PartOf, Rule: "pve.volume"})
			} else {
				b.Edges = append(b.Edges, Edge{From: key, To: "proxmox-node:" + id + "/" + s.Node, Type: PartOf, Rule: "pve.volume"})
			}
		}
		for _, g := range inv.Guests {
			key := fmt.Sprintf("proxmox-guest:%s/%d", id, g.VMID)
			a := Asset{Key: key, Kind: "proxmox-guest", Name: g.Name, Ref: fmt.Sprint(g.VMID), PermKind: "infrastructure", PermID: id, Scope: id,
				Facts: map[string]any{"vmid": g.VMID, "type": g.Type, "node": g.Node, "state": g.Status, "template": g.Template, "cpus": g.MaxCPU, "memory": g.MaxMem, "tags": g.Tags}}
			if g.UUID != "" {
				a.Identifiers = append(a.Identifiers, Identifier{Scheme: "smbios-uuid", Value: g.UUID, Strength: 3, Trusted: true})
			}
			for _, mac := range g.MACs {
				a.Identifiers = append(a.Identifiers, Identifier{Scheme: "mac", Value: mac, Strength: 2, Trusted: true})
			}
			if g.Name != "" {
				a.Identifiers = append(a.Identifiers, Identifier{Scheme: "hostname", Value: g.Name, Strength: 1, Trusted: true})
			}
			b.Assets = append(b.Assets, a)
			b.Edges = append(b.Edges, Edge{From: key, To: "proxmox-node:" + id + "/" + g.Node, Type: RunsOn, Rule: "pve.guest"})
			done := map[string]bool{}
			for _, v := range g.Volumes {
				sk := storageKey(v.Storage, g.Node, shared[v.Storage])
				if done[sk] {
					continue
				}
				done[sk] = true
				b.Edges = append(b.Edges, Edge{From: key, To: sk, Type: StoresOn, Rule: "pve.volume"})
			}
		}
	}
	return b, rows.Err()
}

func (m *Module) collectRegistries(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,provider,address FROM registries ORDER BY name`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, provider, address string
		if err := rows.Scan(&id, &name, &provider, &address); err != nil {
			return b, err
		}
		b.Assets = append(b.Assets, Asset{Key: "registry:" + id, Kind: "registry", Name: name, Ref: id, PermKind: "registry", PermID: id,
			Facts: map[string]any{"provider": provider, "address": stripURL(address)}})
	}
	return b, rows.Err()
}

// s3Location parses a restic or S3 repository URL into its endpoint and
// bucket ("s3:https://host/bucket/path", "s3://bucket/path").
func s3Location(raw string) (endpoint, bucket string, ok bool) {
	rest, isS3 := strings.CutPrefix(raw, "s3:")
	if !isS3 {
		return "", "", false
	}
	rest = strings.TrimPrefix(rest, "//")
	if strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://") {
		h := hostOf(rest)
		_, path, _ := strings.Cut(strings.SplitN(rest, "://", 2)[1], "/")
		bucket, _, _ = strings.Cut(path, "/")
		return h, bucket, h != "" && bucket != ""
	}
	// s3:s3.amazonaws.com/bucket or s3://bucket
	first, path, _ := strings.Cut(rest, "/")
	if strings.Contains(first, ".") {
		bucket, _, _ = strings.Cut(path, "/")
		return first, bucket, bucket != ""
	}
	return "s3.amazonaws.com", first, first != ""
}

func (m *Module) collectBackups(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,kind,enabled,check_state,verify_status FROM backup_repositories ORDER BY name`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, name, address, kind, check, verify string
		var enabled bool
		if err := rows.Scan(&id, &name, &address, &kind, &enabled, &check, &verify); err != nil {
			rows.Close()
			return b, err
		}
		a := Asset{Key: "backup-repository:" + id, Kind: "backup-repository", Name: name, Ref: id, PermKind: "backup", PermID: id,
			Facts: map[string]any{"url": stripURL(address), "type": kind, "enabled": enabled, "check": check, "verify": verify}}
		if ep, bucket, ok := s3Location(address); ok {
			bk := normalize("s3-bucket", ep+"/"+bucket)
			a.Identifiers = append(a.Identifiers, Identifier{Scheme: "s3-bucket", Value: bk, Strength: 3, Trusted: true})
			b.Edges = append(b.Edges, Edge{From: a.Key, ToIdent: "s3-bucket:" + bk, Type: StoresOn, Rule: "backup.bucket", Evidence: map[string]any{"bucket": bk}})
		}
		b.Assets = append(b.Assets, a)
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT p.id::text,p.name,p.environment_id::text,p.enabled,p.definition,e.kind FROM backup_policies p JOIN environments e ON e.id=p.environment_id ORDER BY p.name`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, name, env, kind string
		var enabled bool
		var def []byte
		if err := rows.Scan(&id, &name, &env, &enabled, &def, &kind); err != nil {
			rows.Close()
			return b, err
		}
		key := "backup-policy:" + id
		b.Assets = append(b.Assets, Asset{Key: key, Kind: "backup-policy", Name: name, Ref: id, PermKind: "backup-policy", PermID: id, Scope: env,
			Facts: map[string]any{"environmentId": env, "enabled": enabled}})
		server := envKey(envRow{id: env, kind: kind})
		b.Edges = append(b.Edges, Edge{From: server, To: key, Type: BackedUpBy, Rule: "backup.policy"})
		for _, v := range policyVolumes(def) {
			b.Edges = append(b.Edges, Edge{From: "volume:" + env + "/" + v, To: key, Type: BackedUpBy, Rule: "backup.policy", Evidence: map[string]any{"volume": v}})
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT policy_id::text,repository_id::text,priority FROM backup_policy_repositories`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var policy, repo string
		var priority int
		if rows.Scan(&policy, &repo, &priority) == nil {
			b.Edges = append(b.Edges, Edge{From: "backup-policy:" + policy, To: "backup-repository:" + repo, Type: StoresOn, Rule: "backup.repository", Evidence: map[string]any{"priority": priority}})
		}
	}
	return b, rows.Err()
}

// policyVolumes lists the Docker volumes a policy definition backs up,
// whatever the definition's shape: any "volume"/"volumes" field.
func policyVolumes(def []byte) []string {
	var v any
	if json.Unmarshal(def, &v) != nil {
		return nil
	}
	seen := map[string]bool{}
	var walk func(any, string)
	walk = func(x any, parent string) {
		switch t := x.(type) {
		case map[string]any:
			for k, c := range t {
				walk(c, strings.ToLower(k))
			}
		case []any:
			for _, c := range t {
				walk(c, parent)
			}
		case string:
			if (parent == "volume" || parent == "volumes") && t != "" && !strings.ContainsAny(t, "/\\") {
				seen[t] = true
			}
		}
	}
	walk(v, "")
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (m *Module) collectUptime(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	kinds := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,kind FROM environments`); err == nil {
		for rows.Next() {
			var id, k string
			if rows.Scan(&id, &k) == nil {
				kinds[id] = k
			}
		}
		rows.Close()
	}
	rows, err := m.DB.Query(ctx, `SELECT m.id::text,m.name,m.type,m.active,COALESCE(m.resource,'null'::jsonb),m.spec,COALESCE(s.status,'unknown') FROM uptime_monitors m LEFT JOIN uptime_state s ON s.monitor_id=m.id WHERE m.tenant_id=1 ORDER BY m.name`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, name, typ, status string
		var active bool
		var resource, spec []byte
		if err := rows.Scan(&id, &name, &typ, &active, &resource, &spec, &status); err != nil {
			rows.Close()
			return b, err
		}
		key := "uptime-monitor:" + id
		facts := map[string]any{"type": typ, "active": active, "state": status}
		var sp map[string]any
		_ = json.Unmarshal(spec, &sp)
		target := ""
		for _, k := range []string{"url", "hostname", "host"} {
			if s, _ := sp[k].(string); s != "" {
				target = s
				break
			}
		}
		if target != "" {
			facts["target"] = stripURL(target)
		}
		b.Assets = append(b.Assets, Asset{Key: key, Kind: "uptime-monitor", Name: name, Ref: id, PermKind: "uptime-monitor", PermID: id, Facts: facts})
		var res struct {
			Kind          string `json:"kind"`
			EnvironmentID string `json:"environmentId"`
			ID            string `json:"id"`
			Name          string `json:"name"`
		}
		if json.Unmarshal(resource, &res) == nil && res.Kind != "" {
			from := ""
			switch res.Kind {
			case "server", "kubernetes":
				if res.EnvironmentID != "" {
					from = envKey(envRow{id: res.EnvironmentID, kind: kinds[res.EnvironmentID]})
				}
			case "container":
				if res.EnvironmentID != "" && res.Name != "" {
					from = "container:" + res.EnvironmentID + "/" + strings.TrimPrefix(res.Name, "/")
				}
			case "stack":
				if res.ID != "" {
					from = "stack:" + res.ID
				}
			case "swarm":
				if res.ID != "" {
					from = "swarm:" + res.ID
				}
			}
			if from != "" {
				b.Edges = append(b.Edges, Edge{From: from, To: key, Type: MonitoredBy, Rule: "monitor.resource"})
			}
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT id::text,name,slug,published FROM uptime_pages WHERE tenant_id=1 ORDER BY name`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, name, slug string
		var published bool
		if rows.Scan(&id, &name, &slug, &published) == nil {
			b.Assets = append(b.Assets, Asset{Key: "status-page:" + id, Kind: "status-page", Name: name, Ref: id, PermKind: "status-page", PermID: id, Facts: map[string]any{"slug": slug, "published": published}})
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT DISTINCT g.page_id::text,pm.monitor_id::text FROM uptime_page_monitors pm JOIN uptime_page_groups g ON g.id=pm.group_id`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var page, monitor string
		if rows.Scan(&page, &monitor) == nil {
			b.Edges = append(b.Edges, Edge{From: "status-page:" + page, To: "uptime-monitor:" + monitor, Type: DependsOn, Rule: "status.page"})
		}
	}
	return b, nil
}

func (m *Module) collectWebsites(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	rows, err := m.DB.Query(ctx, `SELECT w.id::text,w.name,w.domains,w.repository_id::text,w.environment_id::text,COALESCE(e.kind,''),w.container,w.image,w.check_url
 FROM website_sites w LEFT JOIN environments e ON e.id=w.environment_id ORDER BY w.name`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		var domains []string
		var repo, env *string
		var kind, container, image, check string
		if err := rows.Scan(&id, &name, &domains, &repo, &env, &kind, &container, &image, &check); err != nil {
			return b, err
		}
		key := "website:" + id
		facts := map[string]any{"domains": domains, "container": container, "image": image}
		if check != "" {
			facts["checkUrl"] = stripURL(check)
		}
		b.Assets = append(b.Assets, Asset{Key: key, Kind: "website", Name: name, Ref: id, PermKind: "website", PermID: id, Facts: facts})
		if env != nil && *env != "" {
			b.Edges = append(b.Edges, Edge{From: key, To: envKey(envRow{id: *env, kind: kind}), Type: RunsOn, Rule: "website.site"})
			if container != "" {
				b.Edges = append(b.Edges, Edge{From: key, To: "container:" + *env + "/" + container, Type: RoutesTo, Via: "site", Rule: "website.site"})
			}
		}
		if repo != nil && *repo != "" {
			b.Edges = append(b.Edges, Edge{From: key, To: "repository:" + *repo, Type: DependsOn, Via: "source", Rule: "website.site"})
		}
	}
	return b, rows.Err()
}

func (m *Module) collectAutomation(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	add := func(query, kind string, fn func(id, name, ws string, extra []any) (Asset, []Edge), extra func() []any) error {
		rows, err := m.DB.Query(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			var ws *string
			dest := []any{&id, &name, &ws}
			var more []any
			if extra != nil {
				more = extra()
				dest = append(dest, more...)
			}
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			w := ""
			if ws != nil {
				w = *ws
			}
			a, edges := fn(id, name, w, more)
			a.Kind, a.Ref, a.WorkspaceID = kind, id, w
			if a.Name == "" {
				a.Name = name
			}
			if a.Key == "" {
				a.Key = kind + ":" + id
			}
			if a.PermKind == "" {
				a.PermKind, a.PermID = "workspace", w
			}
			if a.Facts == nil {
				a.Facts = map[string]any{}
			}
			b.Assets = append(b.Assets, a)
			b.Edges = append(b.Edges, edges...)
		}
		return rows.Err()
	}
	err := add(`SELECT id::text,name,workspace_id::text,method,path,COALESCE(action_id::text,''),COALESCE(flow_id::text,''),enabled FROM http_routes WHERE tenant_id=1`, "http-route",
		func(id, name, ws string, x []any) (Asset, []Edge) {
			method, path, action, flow, enabled := *x[0].(*string), *x[1].(*string), *x[2].(*string), *x[3].(*string), *x[4].(*bool)
			key := "http-route:" + id
			var edges []Edge
			if action != "" {
				edges = append(edges, Edge{From: key, To: "action:" + action, Type: RoutesTo, Rule: "route.target"})
			}
			if flow != "" {
				edges = append(edges, Edge{From: key, To: "flow:" + flow, Type: RoutesTo, Rule: "route.target"})
			}
			return Asset{Facts: map[string]any{"method": method, "path": path, "enabled": enabled}}, edges
		}, func() []any { return []any{new(string), new(string), new(string), new(string), new(bool)} })
	if err != nil {
		return b, err
	}
	for _, q := range []struct{ query, kind string }{
		{`SELECT id::text,name,workspace_id::text FROM actions`, "action"},
		{`SELECT id::text,name,workspace_id::text FROM flows WHERE tenant_id=1`, "flow"},
	} {
		if err := add(q.query, q.kind, func(id, name, ws string, _ []any) (Asset, []Edge) { return Asset{Name: name}, nil }, nil); err != nil {
			return b, err
		}
	}
	if err := add(`SELECT id::text,name,workspace_id::text FROM procedures`, "procedure", func(id, name, ws string, _ []any) (Asset, []Edge) {
		return Asset{PermKind: "procedure", PermID: id}, nil
	}, nil); err != nil {
		return b, err
	}
	if err := add(`SELECT id::text,name,workspace_id::text,kind,COALESCE(procedure_id::text,''),COALESCE(flow_id::text,''),COALESCE(action_id::text,''),enabled FROM schedules WHERE tenant_id=1`, "schedule",
		func(id, name, ws string, x []any) (Asset, []Edge) {
			kind, proc, flow, action, enabled := *x[0].(*string), *x[1].(*string), *x[2].(*string), *x[3].(*string), *x[4].(*bool)
			key := "schedule:" + id
			var edges []Edge
			for k, v := range map[string]string{"procedure": proc, "flow": flow, "action": action} {
				if v != "" {
					edges = append(edges, Edge{From: key, To: k + ":" + v, Type: DependsOn, Via: "schedule", Rule: "schedule.target"})
				}
			}
			return Asset{Facts: map[string]any{"kind": kind, "enabled": enabled}}, edges
		}, func() []any { return []any{new(string), new(string), new(string), new(string), new(bool)} }); err != nil {
		return b, err
	}
	if err := add(`SELECT id::text,name,workspace_id::text,type,value FROM connection_resources`, "connection-resource",
		func(id, name, ws string, x []any) (Asset, []Edge) {
			typ, value := *x[0].(*string), *x[1].(*[]byte)
			key := "connection-resource:" + id
			facts := map[string]any{"type": typ}
			var edges []Edge
			if h := connHost(value); h != "" {
				facts["host"] = h
				scheme := "fqdn"
				if net.ParseIP(h) != nil {
					scheme = "ip"
				}
				edges = append(edges, Edge{From: key, ToIdent: scheme + ":" + h, Type: DependsOn, Via: "connection", Origin: Inferred, Confidence: 0.8, Rule: "connres.host", Evidence: map[string]any{"host": h}})
			}
			return Asset{Facts: facts}, edges
		}, func() []any { return []any{new(string), new([]byte)} }); err != nil {
		return b, err
	}
	rows, err := m.DB.Query(ctx, `SELECT s.workspace_id::text,s.resource_id::text,COALESCE(w.name,'') FROM workspace_storage s LEFT JOIN workspaces w ON w.id=s.workspace_id`)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var ws, res, wname string
		if rows.Scan(&ws, &res, &wname) == nil {
			key := "object-storage:" + ws
			b.Assets = append(b.Assets, Asset{Key: key, Kind: "object-storage", Name: "Object storage (" + wname + ")", Ref: ws, PermKind: "workspace", PermID: ws, WorkspaceID: ws, Facts: map[string]any{}})
			b.Edges = append(b.Edges, Edge{From: key, To: "connection-resource:" + res, Type: DependsOn, Rule: "storage.resource"})
		}
	}
	return b, rows.Err()
}

// connHost reads a connection resource's address from its non-secret
// address fields only (§11.4). Secret fields are sealed values the
// inventory never decrypts; any value that is not plain text is skipped.
func connHost(value []byte) string {
	var v map[string]any
	if json.Unmarshal(value, &v) != nil {
		return ""
	}
	for _, k := range []string{"host", "hostname", "endpoint", "url", "address", "server"} {
		s, ok := v[k].(string)
		if !ok || s == "" || strings.HasPrefix(s, "$") {
			continue
		}
		if h := hostOf(stripURL(s)); h != "" && (validHost(h) || net.ParseIP(h) != nil) {
			return h
		}
	}
	return ""
}

func (m *Module) collectDelivery(ctx context.Context) (Batch, error) {
	b := Batch{Complete: true}
	kinds := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,kind FROM environments`); err == nil {
		for rows.Next() {
			var id, k string
			if rows.Scan(&id, &k) == nil {
				kinds[id] = k
			}
		}
		rows.Close()
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,provider,branch FROM git_repositories ORDER BY name`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, name, address, provider, branch string
		if err := rows.Scan(&id, &name, &address, &provider, &branch); err != nil {
			rows.Close()
			return b, err
		}
		b.Assets = append(b.Assets, Asset{Key: "repository:" + id, Kind: "repository", Name: name, Ref: id, PermKind: "repository", PermID: id,
			Facts: map[string]any{"url": stripURL(address), "provider": provider, "branch": branch}})
	}
	rows.Close()
	for _, q := range []struct{ query, kind string }{
		{`SELECT id::text,name,COALESCE(environment_id::text,''),COALESCE(repository_id::text,'') FROM builds`, "build"},
		{`SELECT id::text,name,COALESCE(environment_id::text,''),COALESCE(repository_id::text,'') FROM checkouts`, "checkout"},
	} {
		rows, err := m.DB.Query(ctx, q.query)
		if err != nil {
			return b, err
		}
		for rows.Next() {
			var id, name, env, repo string
			if err := rows.Scan(&id, &name, &env, &repo); err != nil {
				rows.Close()
				return b, err
			}
			key := q.kind + ":" + id
			b.Assets = append(b.Assets, Asset{Key: key, Kind: q.kind, Name: name, Ref: id, PermKind: q.kind, PermID: id, Facts: map[string]any{}})
			if env != "" {
				b.Edges = append(b.Edges, Edge{From: key, To: envKey(envRow{id: env, kind: kinds[env]}), Type: RunsOn, Rule: q.kind + ".server"})
			}
			if repo != "" {
				b.Edges = append(b.Edges, Edge{From: key, To: "repository:" + repo, Type: DependsOn, Via: "source", Rule: q.kind + ".source"})
			}
		}
		rows.Close()
	}
	return b, nil
}
