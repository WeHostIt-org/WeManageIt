package workload

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

const tenantA, tenantB = 7, 8

// goodService is a service with the limits every tenant service needs.
const goodService = `
  web:
    image: nginx:1.27
    mem_limit: 256m
    cpus: "0.5"
    pids_limit: 100
`

func compose(extra string) string { return "services:" + goodService + extra }

// TestComposeHostile tries, as a hostile tenant, every forbidden thing a
// Compose file can carry; each must be refused before anything is sent.
func TestComposeHostile(t *testing.T) {
	cases := map[string]string{
		"privileged":              compose("    privileged: true\n"),
		"privileged string":       compose("    privileged: \"yes\"\n"),
		"host network":            compose("    network_mode: host\n"),
		"bridge network":          compose("    network_mode: bridge\n"),
		"container network":       compose("    network_mode: container:abc\n"),
		"service network":         compose("    network_mode: service:db\n"),
		"host pid":                compose("    pid: host\n"),
		"host ipc":                compose("    ipc: host\n"),
		"userns host":             compose("    userns_mode: host\n"),
		"uts host":                compose("    uts: host\n"),
		"cgroup host":             compose("    cgroup: host\n"),
		"cgroup parent":           compose("    cgroup_parent: /\n"),
		"cap sys_admin":           compose("    cap_add: [SYS_ADMIN]\n"),
		"cap all":                 compose("    cap_add: [ALL]\n"),
		"cap net_admin prefixed":  compose("    cap_add: [CAP_NET_ADMIN]\n"),
		"seccomp unconfined":      compose("    security_opt: [\"seccomp:unconfined\"]\n"),
		"apparmor unconfined":     compose("    security_opt: [\"apparmor=unconfined\"]\n"),
		"label disable":           compose("    security_opt: [\"label:disable\"]\n"),
		"sysctls":                 compose("    sysctls: {net.ipv4.ip_forward: 1}\n"),
		"devices":                 compose("    devices: [\"/dev/sda:/dev/sda\"]\n"),
		"gpus":                    compose("    gpus: all\n"),
		"deploy devices":          compose("    deploy: {resources: {reservations: {devices: [{capabilities: [gpu]}]}}}\n"),
		"docker socket":           compose("    volumes: [\"/var/run/docker.sock:/var/run/docker.sock\"]\n"),
		"host root":               compose("    volumes: [\"/:/host\"]\n"),
		"relative bind":           compose("    volumes: [\"./data:/data\"]\n"),
		"home bind":               compose("    volumes: [\"~/x:/x\"]\n"),
		"long bind":               compose("    volumes: [{type: bind, source: /etc, target: /etc}]\n"),
		"long npipe":              compose("    volumes: [{type: npipe, source: x, target: /x}]\n"),
		"undeclared volume":       compose("    volumes: [\"other:/data\"]\n"),
		"external volume":         compose("    volumes: [\"v:/d\"]\nvolumes:\n  v:\n    external: true\n"),
		"named volume":            compose("    volumes: [\"v:/d\"]\nvolumes:\n  v:\n    name: t8-data\n"),
		"volume driver opts bind": compose("volumes:\n  v:\n    driver_opts: {type: none, o: bind, device: /}\n"),
		"volumes_from":            compose("    volumes_from: [other]\n"),
		"external network":        compose("networks:\n  n:\n    external: true\n"),
		"named network":           compose("networks:\n  n:\n    name: t8-net\n"),
		"macvlan":                 compose("networks:\n  n:\n    driver: macvlan\n"),
		"ipam":                    compose("networks:\n  n:\n    ipam: {config: [{subnet: 10.0.0.0/8}]}\n"),
		"undeclared network":      compose("    networks: [other]\n"),
		"low port":                compose("    ports: [\"80:80\"]\n"),
		"low port long":           compose("    ports: [{target: 80, published: 22}]\n"),
		"loopback port":           compose("    ports: [\"127.0.0.1:8080:80\"]\n"),
		"ip port long":            compose("    ports: [{target: 80, published: 8080, host_ip: 10.0.0.1}]\n"),
		"huge range":              compose("    ports: [\"2000-9000:2000-9000\"]\n"),
		"many host ports":         compose("    ports: [\"10000-10100:10000-10100\"]\n"),
		"many chosen ports":       compose("    ports: [\"8000-8200\"]\n"),
		"many chosen long":        compose("    ports: [{target: \"8000-8200\"}]\n"),
		"ports times replicas":    compose("    scale: 60\n    ports: [\"80\", \"81\"]\n"),
		"many replicas":           compose("    deploy: {replicas: 101}\n"),
		"replicas not a number":   compose("    scale: lots\n"),
		"replicas together":       compose("    scale: 60\n") + "  db:\n    image: a\n    mem_limit: 1m\n    cpus: 1\n    pids_limit: 1\n    scale: 60\n",
		"build":                   compose("    build: .\n"),
		"build remote":            compose("    build: https://example.com/repo.git\n"),
		"extends":                 compose("    extends: {file: /etc/compose.yml, service: x}\n"),
		"extends same file":       compose("    extends: {service: web}\n"),
		"include":                 "include: [/etc/other.yml]\n" + compose(""),
		"env_file":                compose("    env_file: /etc/shadow\n"),
		"secrets":                 compose("") + "secrets:\n  s:\n    file: /etc/shadow\n",
		"configs":                 compose("") + "configs:\n  c:\n    file: /etc/passwd\n",
		"container_name":          compose("    container_name: t8-web\n"),
		"project name":            "name: t8-app\n" + compose(""),
		"interpolation":           compose("    environment: [\"X=${HOME}\"]\n"),
		"agent environment list":  compose("    environment: [DOCKER_HOST]\n"),
		"agent environment map":   compose("    environment: {DOCKER_HOST: }\n"),
		"tight health check":      compose("    healthcheck: {test: [CMD, \"true\"], interval: 1ms}\n"),
		"health interval number":  compose("    healthcheck: {test: [CMD, \"true\"], start_interval: 5}\n"),
		"volume subpath":          compose("    volumes: [{type: volume, source: v, target: /v, volume: {subpath: ../..}}]\nvolumes:\n  v: {}\n"),
		"bare variable":           compose("    image: $IMAGE\n"),
		"variable in key":         compose("    labels: {\"${X}\": y}\n"),
		"anchor":                  "x-base: &b\n  image: nginx\nservices:\n  web:\n    <<: *b\n",
		"alias only":              compose("    labels: &l {a: b}\n"),
		"merge key":               compose("    <<: {privileged: true}\n"),
		"custom tag":              compose("    image: !!binary aGVsbG8=\n"),
		"local tag":               compose("    image: !env IMAGE\n"),
		"two documents":           compose("") + "---\nservices:\n  x:\n    image: a\n    privileged: true\n",
		"extension field":         "x-anything: 1\n" + compose(""),
		"unknown service key":     compose("    develop: {watch: []}\n"),
		"unknown top key":         "whatever: 1\n" + compose(""),
		"duplicate key":           compose("    image: other\n"),
		"no memory limit":         "services:\n  web:\n    image: a\n    cpus: 1\n    pids_limit: 10\n",
		"no cpu limit":            "services:\n  web:\n    image: a\n    mem_limit: 1g\n    pids_limit: 10\n",
		"no pids limit":           "services:\n  web:\n    image: a\n    mem_limit: 1g\n    cpus: 1\n",
		"zero memory":             "services:\n  web:\n    image: a\n    mem_limit: 0\n    cpus: 1\n    pids_limit: 10\n",
		"node's pids":             "services:\n  web:\n    image: a\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 4194304\n",
		"node's pids deploy":      "services:\n  web:\n    image: a\n    mem_limit: 1g\n    cpus: 1\n    deploy: {resources: {limits: {pids: 4194304}}}\n",
		"negative pids":           "services:\n  web:\n    image: a\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: -1\n",
		"pids twice":              compose("    deploy: {resources: {limits: {pids: -1}}}\n"),
		"pids twice negative":     "services:\n  web:\n    image: a\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: -1\n    deploy: {resources: {limits: {pids: 100}}}\n",
		"memory twice":            "services:\n  web:\n    image: a\n    mem_limit: 0\n    cpus: 1\n    pids_limit: 9\n    deploy: {resources: {limits: {memory: 1g}}}\n",
		"memory not a size":       "services:\n  web:\n    image: a\n    mem_limit: lots\n    cpus: 1\n    pids_limit: 9\n",
		"negative quota":          compose("    cpu_quota: -1\n"),
		"unlimited swap":          compose("    memswap_limit: -1\n"),
		"oom disable":             compose("    oom_kill_disable: true\n"),
		"oom negative":            compose("    oom_score_adj: -1000\n"),
		"ulimits":                 compose("    ulimits: {memlock: -1}\n"),
		"runtime":                 compose("    runtime: sysbox\n"),
		"syslog driver":           compose("    logging: {driver: syslog, options: {syslog-address: \"udp://10.0.0.1:514\"}}\n"),
		"log option":              compose("    logging: {driver: json-file, options: {labels: x}}\n"),
		"reserved label":          compose("    labels: {io.wemanageit.tenant: \"8\"}\n"),
		"compose label":           compose("    labels: [\"com.docker.compose.project=t8-app\"]\n"),
		"proxy route":             compose("    labels: [\"traefik.http.routers.x.rule=Host(`admin.example.com`)\"]\n"),
		"proxy enable":            compose("    labels: {Traefik.enable: \"true\"}\n"),
		"caddy route":             compose("    labels: {caddy: admin.example.com, caddy.reverse_proxy: \"{{upstreams 80}}\"}\n"),
		"scheduler job":           compose("    labels: {ofelia.job-run.x.image: busybox}\n"),
		"network proxy label":     compose("networks:\n  n:\n    labels: {traefik.docker.network: n}\n"),
		"links":                   compose("    links: [db]\n"),
		"no image":                "services:\n  web:\n    mem_limit: 1g\n    cpus: 1\n    pids_limit: 1\n",
		"depends outside":         compose("    depends_on: [other]\n"),
		"deploy mode":             compose("    deploy: {mode: global}\n"),
		"deploy placement":        compose("    deploy: {placement: {constraints: [node.role==manager]}}\n"),
		"not a mapping":           "- a\n",
		"empty":                   "",
		"no services":             "networks: {}\n",
		"too large":               compose("    environment: [\"X=" + strings.Repeat("a", MaxComposeBytes) + "\"]\n"),
	}
	for name, def := range cases {
		if _, err := PrepareCompose(tenantA, def); err == nil {
			t.Errorf("%s: a hostile Compose file was accepted", name)
		} else if !IsRefused(err) {
			t.Errorf("%s: refused, but not as a policy refusal: %v", name, err)
		}
		if _, err := CheckCompose(tenantA, def); err == nil {
			t.Errorf("%s: the agent's check accepted it", name)
		}
	}
}

// TestComposeAllowed checks what a tenant may do, and that Core's labels
// are what the agent then requires.
func TestComposeAllowed(t *testing.T) {
	def := `services:
  web:
    image: nginx:1.27
    mem_limit: 256m
    cpus: "0.5"
    pids_limit: 100
    ports: ["8080:80", "9000-9001:9000-9001/udp", "80", {target: 443, published: "8443"}]
    volumes: ["data:/data:ro", "/cache", {type: tmpfs, target: /tmp, tmpfs: {size: 1000}}]
    networks: [back]
    labels: [app=web]
    cap_add: [NET_BIND_SERVICE]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    environment: {PRICE: "$$5"}
    profiles: [debug]
    depends_on: {db: {condition: service_started}}
    logging: {driver: json-file, options: {max-size: 10m}}
  db:
    image: postgres:18
    deploy: {resources: {limits: {cpus: "1", memory: 1g, pids: 200}}}
    network_mode: none
    healthcheck: {test: [CMD, "true"], interval: 30s, start_interval: 1s}
    environment: [MODE=primary, EMPTY=]
networks:
  back:
    driver: bridge
    internal: true
volumes:
  data: {}
`
	out, err := PrepareCompose(tenantA, def)
	if err != nil {
		t.Fatalf("an allowed file was refused: %v", err)
	}
	if strings.Count(out, Label) != 4 {
		t.Fatalf("labels not added to every service, network and volume:\n%s", out)
	}
	ports, err := CheckCompose(tenantA, out)
	if err != nil {
		t.Fatalf("the agent refused what Core prepared: %v", err)
	}
	if len(ports) != 4 || ports[0].Port != 8080 || ports[1].Proto != "udp" || ports[3].Port != 8443 {
		t.Fatalf("ports: %+v", ports)
	}
	// The prepared file is the tenant's, not another's: the agent refuses
	// it for another tenant, and refuses the tenant's own unlabelled file.
	if _, err := CheckCompose(tenantB, out); err == nil {
		t.Fatal("another tenant's file passed the agent's check")
	}
	if _, err := CheckCompose(tenantA, def); err == nil {
		t.Fatal("a file without Core's labels passed the agent's check")
	}
}

func task(method, path string, body any) agentprotocol.Task {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	return agentprotocol.Task{Kind: KindDocker, Method: method, Path: path, Body: raw}
}

// limits is a HostConfig with the required limits, on tenant A's network,
// which the policy accepts as it is (TestBaselineAccepted), so each
// hostile case is refused for what it adds.
func limits(extra map[string]any) map[string]any {
	h := map[string]any{"Memory": 1 << 28, "NanoCpus": 5e8, "PidsLimit": 100, "NetworkMode": "t7-net"}
	for k, v := range extra {
		h[k] = v
	}
	return h
}

func container(host map[string]any, extra map[string]any) map[string]any {
	c := map[string]any{"Image": "nginx", "HostConfig": host}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

// TestDockerHostile tries each forbidden Docker request as a tenant.
// Core's Prepare and the agent's Check must both refuse it.
func TestDockerHostile(t *testing.T) {
	create := "/v1.45/containers/create?name=web"
	cases := map[string]agentprotocol.Task{
		"privileged":         task("POST", create, container(limits(map[string]any{"Privileged": true}), nil)),
		"host network":       task("POST", create, container(limits(map[string]any{"NetworkMode": "host"}), nil)),
		"default bridge":     task("POST", create, container(limits(map[string]any{"NetworkMode": "bridge"}), nil)),
		"no network":         task("POST", create, container(limits(map[string]any{"NetworkMode": ""}), nil)),
		"other tenant net":   task("POST", create, container(limits(map[string]any{"NetworkMode": "t8-net"}), nil)),
		"container net":      task("POST", create, container(limits(map[string]any{"NetworkMode": "container:abc"}), nil)),
		"endpoint other":     task("POST", create, container(limits(nil), map[string]any{"NetworkingConfig": map[string]any{"EndpointsConfig": map[string]any{"t8-net": map[string]any{}}}})),
		"host pid":           task("POST", create, container(limits(map[string]any{"PidMode": "host"}), nil)),
		"host ipc":           task("POST", create, container(limits(map[string]any{"IpcMode": "host"}), nil)),
		"host uts":           task("POST", create, container(limits(map[string]any{"UTSMode": "host"}), nil)),
		"host userns":        task("POST", create, container(limits(map[string]any{"UsernsMode": "host"}), nil)),
		"host cgroupns":      task("POST", create, container(limits(map[string]any{"CgroupnsMode": "host"}), nil)),
		"cap add":            task("POST", create, container(limits(map[string]any{"CapAdd": []string{"SYS_ADMIN"}}), nil)),
		"seccomp":            task("POST", create, container(limits(map[string]any{"SecurityOpt": []string{"seccomp=unconfined"}}), nil)),
		"sysctls":            task("POST", create, container(limits(map[string]any{"Sysctls": map[string]string{"kernel.x": "1"}}), nil)),
		"socket bind":        task("POST", create, container(limits(map[string]any{"Binds": []string{"/var/run/docker.sock:/s"}}), nil)),
		"other volume":       task("POST", create, container(limits(map[string]any{"Binds": []string{"t8-data:/d"}}), nil)),
		"bind mount":         task("POST", create, container(limits(map[string]any{"Mounts": []any{map[string]any{"Type": "bind", "Source": "/", "Target": "/h"}}}), nil)),
		"volume opts bind":   task("POST", create, container(limits(map[string]any{"Mounts": []any{map[string]any{"Type": "volume", "Source": "t7-v", "Target": "/h", "VolumeOptions": map[string]any{"DriverConfig": map[string]any{"Name": "local", "Options": map[string]string{"o": "bind", "device": "/"}}}}}}), nil)),
		"volumes from":       task("POST", create, container(limits(map[string]any{"VolumesFrom": []string{"x"}}), nil)),
		"devices":            task("POST", create, container(limits(map[string]any{"Devices": []any{map[string]any{"PathOnHost": "/dev/sda"}}}), nil)),
		"gpu":                task("POST", create, container(limits(map[string]any{"DeviceRequests": []any{map[string]any{"Count": -1}}}), nil)),
		"cgroup parent":      task("POST", create, container(limits(map[string]any{"CgroupParent": "/"}), nil)),
		"runtime":            task("POST", create, container(limits(map[string]any{"Runtime": "nvidia"}), nil)),
		"masked paths":       task("POST", create, container(limits(map[string]any{"MaskedPaths": []string{}, "ReadonlyPaths": []string{"/x"}}), nil)),
		"oom disable":        task("POST", create, container(limits(map[string]any{"OomKillDisable": true}), nil)),
		"no memory":          task("POST", create, container(limits(map[string]any{"Memory": 0}), nil)),
		"no cpu":             task("POST", create, container(limits(map[string]any{"NanoCpus": 0}), nil)),
		"node's pids":        task("POST", create, container(limits(map[string]any{"PidsLimit": 4194304}), nil)),
		"no pids":            task("POST", create, container(limits(map[string]any{"PidsLimit": 0}), nil)),
		"no host config":     task("POST", create, map[string]any{"Image": "nginx"}),
		"swap unlimited":     task("POST", create, container(limits(map[string]any{"MemorySwap": -1}), nil)),
		"cpu quota lifted":   task("POST", create, container(limits(map[string]any{"CpuQuota": -1}), nil)),
		"cpu period too":     task("POST", create, container(limits(map[string]any{"CpuPeriod": 1000}), nil)),
		"cpu quota twice":    task("POST", create, container(limits(map[string]any{"CpuQuota": 100000, "CpuPeriod": 100000}), nil)),
		"negative quota":     task("POST", create, container(limits(map[string]any{"NanoCpus": 0, "CpuQuota": -1, "CpuPeriod": -1}), nil)),
		"negative shares":    task("POST", create, container(limits(map[string]any{"CpuShares": -2}), nil)),
		"tight health check": task("POST", create, container(limits(nil), map[string]any{"Healthcheck": map[string]any{"Test": []string{"CMD", "true"}, "Interval": 1e6}})),
		"health check field": task("POST", create, container(limits(nil), map[string]any{"Healthcheck": map[string]any{"Test": []string{"CMD", "true"}, "Whatever": 1}})),
		"low port":           task("POST", create, container(limits(map[string]any{"PortBindings": map[string]any{"80/tcp": []any{map[string]any{"HostPort": "80"}}}}), nil)),
		"port on address":    task("POST", create, container(limits(map[string]any{"PortBindings": map[string]any{"80/tcp": []any{map[string]any{"HostIp": "127.0.0.1", "HostPort": "8080"}}}}), nil)),
		"many host ports":    task("POST", create, container(limits(map[string]any{"PortBindings": map[string]any{"80/tcp": []any{map[string]any{"HostPort": "10000-10100"}}}}), nil)),
		"many chosen ports":  task("POST", create, container(limits(map[string]any{"PortBindings": map[string]any{"8000-8200/tcp": []any{map[string]any{"HostPort": ""}}}}), nil)),
		"publish all":        task("POST", create, container(limits(map[string]any{"PublishAllPorts": true}), nil)),
		"syslog":             task("POST", create, container(limits(map[string]any{"LogConfig": map[string]any{"Type": "syslog"}}), nil)),
		"reserved label":     task("POST", create, container(limits(nil), map[string]any{"Labels": map[string]string{"io.wemanageit.tenant": "8"}})),
		"compose label":      task("POST", create, container(limits(nil), map[string]any{"Labels": map[string]string{"com.docker.compose.project": "t8-app"}})),
		"proxy label":        task("POST", create, container(limits(nil), map[string]any{"Labels": map[string]string{"traefik.http.routers.x.rule": "Host(`admin.example.com`)"}})),
		"updater label":      task("POST", create, container(limits(nil), map[string]any{"Labels": map[string]string{"com.centurylinklabs.watchtower.enable": "true"}})),
		"unknown field":      task("POST", create, container(limits(nil), map[string]any{"Whatever": 1})),
		"bad name":           task("POST", "/containers/create?name=../x", container(limits(nil), nil)),
		"no image":           task("POST", create, map[string]any{"HostConfig": limits(nil)}),
		"exec":               task("POST", "/containers/abc/exec", map[string]any{"Cmd": []string{"sh"}}),
		"archive put":        task("PUT", "/containers/abc/archive?path=/", nil),
		"archive get":        task("GET", "/containers/abc/archive?path=/", nil),
		"update":             task("POST", "/containers/abc/update", map[string]any{"Memory": 0}),
		"commit":             task("POST", "/commit?container=abc", nil),
		"build":              task("POST", "/build", nil),
		"info":               task("GET", "/info", nil),
		"version":            task("GET", "/version", nil),
		"events":             task("GET", "/events", nil),
		"system df":          task("GET", "/system/df", nil),
		"images list":        task("GET", "/images/json", nil),
		"image delete":       task("DELETE", "/images/nginx", nil),
		"image import":       task("POST", "/images/create?fromSrc=-", nil),
		"image push":         task("POST", "/images/nginx/push", nil),
		"image pull":         task("POST", "/images/create?fromImage=nginx&tag=1.27", nil),
		"internal pull":      task("POST", "/images/create?fromImage=10.0.0.5:5000/app", nil),
		"compose pull":       {Kind: KindCompose, Action: "pull", Project: "app", Definition: compose("")},
		"compose may pull":   {Kind: KindCompose, Action: "deploy", Project: "app", Definition: compose("    pull_policy: always\n")},
		"prune":              task("POST", "/containers/prune", nil),
		"volume prune":       task("POST", "/volumes/prune", nil),
		"swarm service":      task("POST", "/services/create", map[string]any{}),
		"secrets":            task("GET", "/secrets", nil),
		"plugins":            task("POST", "/plugins/pull?remote=x", nil),
		"swarm init":         task("POST", "/swarm/init", map[string]any{}),
		"macvlan":            task("POST", "/networks/create", map[string]any{"Name": "n", "Driver": "macvlan"}),
		"overlay":            task("POST", "/networks/create", map[string]any{"Name": "n", "Driver": "overlay"}),
		"subnet":             task("POST", "/networks/create", map[string]any{"Name": "n", "IPAM": map[string]any{"Config": []any{map[string]any{"Subnet": "10.0.0.0/8"}}}}),
		"bridge options":     task("POST", "/networks/create", map[string]any{"Name": "n", "Options": map[string]string{"com.docker.network.bridge.name": "docker0"}}),
		"ingress":            task("POST", "/networks/create", map[string]any{"Name": "n", "Ingress": true}),
		"volume bind":        task("POST", "/volumes/create", map[string]any{"Name": "v", "DriverOpts": map[string]string{"o": "bind", "device": "/", "type": "none"}}),
		"volume driver":      task("POST", "/volumes/create", map[string]any{"Name": "v", "Driver": "nfs"}),
		"connect extra":      task("POST", "/networks/abc/connect", map[string]any{"Container": "x", "EndpointConfig": map[string]any{"MacAddress": "x"}}),
		"old api version":    task("POST", "/v1.40/containers/abc/start", nil),
		"odd api version":    task("POST", "/v2x/containers/abc/start", nil),
		"encoded path":       task("POST", "/containers/abc%2F..%2F/start", nil),
		"dot segment":        task("POST", "/containers/../info", nil),
		"absolute":           task("GET", "http://docker/containers/json", nil),
		"top args":           task("GET", "/containers/abc/top?ps_args=aux", nil),
		"delete link":        task("DELETE", "/containers/abc?link=true", nil),
		"start with body":    task("POST", "/containers/abc/start", map[string]any{"x": 1}),
		"registry header ok": {Kind: KindDocker, Method: "GET", Path: "/info", Header: http.Header{"X-Other": {"1"}}},
		"terminal":           {Kind: "terminal"},
		"host":               {Kind: "host", Action: "read", Path: "/etc/shadow"},
		"build task":         {Kind: "build"},
		"backup":             {Kind: "backup"},
		"bundle":             {Kind: "compose-v2"},
		"stack command":      {Kind: agentprotocol.ComposeV3Task},
		"git stack":          {Kind: "compose-tree-v3"},
		"checkout":           {Kind: "checkout"},
		"kubernetes":         {Kind: "kubernetes"},
		"relay":              {Kind: "http", Method: "GET", Path: "http://10.0.0.1/"},
		"host script":        {Kind: agentprotocol.HostScriptTask},
		"upgrade":            {Kind: agentprotocol.NativeUpgradeTask},
		"stats":              {Kind: "stats"},
		"packages":           {Kind: "packages"},
		"compose bad action": {Kind: KindCompose, Action: "exec", Project: "app", Definition: compose("")},
		"compose dots":       {Kind: KindCompose, Action: "deploy", Project: "a.b", Definition: compose("")},
		"compose options":    {Kind: KindCompose, Action: "deploy", Project: "app", Definition: compose(""), Body: []byte(`{"run":"x"}`)},
	}
	for name, tk := range cases {
		prepared, _, err := Prepare(tenantA, tk)
		if err == nil {
			t.Errorf("%s: Core prepared a forbidden request: %s %s %s", name, prepared.Kind, prepared.Method, prepared.Path)
			continue
		}
		// The agent refuses it too, as Core would have sent it unprepared
		// or with only the tenant set.
		tk.Tenant = "7"
		if _, err := Check(tk); err == nil {
			t.Errorf("%s: the agent's check accepted it", name)
		}
	}
}

// TestDockerAllowed checks Core's naming and labelling and that the
// agent accepts what Core prepared, with the objects it must check.
func TestDockerAllowed(t *testing.T) {
	ok := []agentprotocol.Task{
		task("POST", "/v1.45/containers/create?name=web", container(limits(map[string]any{
			"NetworkMode": "net", "Binds": []string{"data:/d"}, "CapAdd": []string{"CHOWN"}, "CapDrop": []string{"ALL"},
			"SecurityOpt": []string{"no-new-privileges"}, "PortBindings": map[string]any{"80/tcp": []any{map[string]any{"HostPort": "8080"}}},
			"Mounts": []any{map[string]any{"Type": "tmpfs", "Target": "/tmp"}},
		}), map[string]any{"Labels": map[string]string{"app": "web"}, "NetworkingConfig": map[string]any{"EndpointsConfig": map[string]any{"net": map[string]any{"Aliases": []string{"web"}}}}})),
		task("GET", "/containers/json?all=1&filters=%7B%22label%22%3A%5B%22x%22%5D%7D", nil),
		task("GET", "/containers/abc/json", nil),
		task("GET", "/containers/abc/logs?stdout=1&tail=100", nil),
		task("POST", "/containers/abc/stop?t=10", nil),
		task("DELETE", "/containers/abc?v=1&force=1", nil),
		task("POST", "/networks/create", map[string]any{"Name": "net", "Driver": "bridge", "Internal": true}),
		task("POST", "/volumes/create", map[string]any{"Name": "data"}),
		task("GET", "/networks", nil),
		task("GET", "/volumes", nil),
		task("POST", "/networks/n1/connect", map[string]any{"Container": "c1"}),
		{Kind: KindCompose, Action: "deploy", Project: "app", Definition: compose("")},
	}
	// Names in bodies are short names; Core prefixes them. A container on
	// "net" means the tenant's network, t7-net.
	ok[0].Body = []byte(strings.ReplaceAll(string(ok[0].Body), `"net"`, `"t7-net"`))
	ok[0].Body = []byte(strings.ReplaceAll(string(ok[0].Body), `data:/d`, `t7-data:/d`))
	for i, tk := range ok {
		prepared, need, err := Prepare(tenantA, tk)
		if err != nil {
			t.Fatalf("%d %s %s: refused: %v", i, tk.Method, tk.Path, err)
		}
		if prepared.Tenant != "7" {
			t.Fatalf("%d: tenant not set", i)
		}
		again, err := Check(prepared)
		if err != nil {
			t.Fatalf("%d: the agent refused what Core prepared: %v", i, err)
		}
		if len(again.Objects) != len(need.Objects) {
			t.Fatalf("%d: Core and the agent disagree on what to check", i)
		}
		// What Core named, labelled or filtered for tenant 7 is refused as
		// tenant 8's. (Tasks on existing objects pass this shape check; the
		// agent then checks the objects' labels.)
		prepared.Tenant = "8"
		switch i {
		case 0, 1, 6, 7, 8, 9, 11:
			if _, err := Check(prepared); err == nil {
				t.Fatalf("%d: a task prepared for one tenant passed as another's", i)
			}
		}
	}
	p, need, _ := Prepare(tenantA, ok[0])
	if !strings.Contains(p.Path, "name=t7-web") || !strings.Contains(string(p.Body), `"io.wemanageit.tenant":"7"`) || len(need.Ports) != 1 || need.Ports[0].Port != 8080 {
		t.Fatalf("create not namespaced: %s %s %+v", p.Path, p.Body, need)
	}
	l, _, _ := Prepare(tenantA, ok[1])
	if !strings.Contains(l.Path, "io.wemanageit.tenant%3D7") || strings.Contains(l.Path, "%22x%22") {
		t.Fatalf("list filter not forced to the tenant: %s", l.Path)
	}
	_, need, _ = Prepare(tenantA, ok[10])
	if len(need.Objects) != 2 || need.Objects[0].Kind != "network" || need.Objects[1].Kind != "container" {
		t.Fatalf("connect must check the network and the container: %+v", need.Objects)
	}
	c, _, _ := Prepare(tenantA, ok[11])
	if c.Project != "t7-app" {
		t.Fatalf("project not namespaced: %s", c.Project)
	}
	// A task already marked for another tenant is refused.
	other := ok[2]
	other.Tenant = "8"
	if _, _, err := Prepare(tenantA, other); err == nil {
		t.Fatal("prepared a task marked for another tenant")
	}
	// ForceFilters puts the tenant's filter back whatever the list asked.
	forged := agentprotocol.Task{Kind: KindDocker, Method: "GET", Path: "/containers/json?all=1&filters=%7B%7D", Tenant: "7"}
	if _, err := Check(forged); err == nil {
		t.Fatal("a list without the tenant's filter passed")
	}
	if _, err := Check(ForceFilters(forged)); err != nil {
		t.Fatalf("forced filter refused: %v", err)
	}
}

func TestNames(t *testing.T) {
	if !Owns(2, "t2-web") || Owns(2, "t23-web") || Owns(23, "t2-web") || Owns(2, "t2-") || Owns(1, "t1-x") {
		t.Fatal("ownership by prefix")
	}
	if _, err := Name(2, "Web"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "../x", "a b", "/x", strings.Repeat("a", 70)} {
		if _, err := Name(2, bad); err == nil {
			t.Fatalf("name %q accepted", bad)
		}
	}
	for _, bad := range []string{"1", "0", "-3", "07", "x"} {
		if _, err := TenantOf(agentprotocol.Task{Tenant: bad}); err == nil {
			t.Fatalf("tenant %q accepted", bad)
		}
	}
	if c := Clash([]HostPort{{8080, "tcp"}}, []HostPort{{8080, "udp"}}); c != nil {
		t.Fatal("protocols are separate")
	}
	if c := Clash([]HostPort{{8080, "tcp"}}, []HostPort{{8080, "tcp"}}); c == nil {
		t.Fatal("clash not found")
	}
}

// TestOwnerOf: a node object is a tenant's only when its label and its name
// both say so; everything else is the platform's.
func TestOwnerOf(t *testing.T) {
	for _, c := range []struct {
		label, name string
		want        int64
	}{
		{"7", "t7-web", 7},
		{"7", "/t7-web", 7},
		{"7", "t7-shop-web-1", 7},
		{"7", "web", 0},      // label without the name
		{"", "t7-web", 0},    // name without the label
		{"8", "t7-web", 0},   // label of another tenant
		{"7", "t70-web", 0},  // another tenant's prefix
		{"1", "t1-web", 0},   // the platform is never a tenant
		{"07", "t7-web", 0},  // not the canonical number
		{" 7", "t7-web", 7},  // spaces around the value
		{"7x", "t7-web", 0},  // not a number
		{"-7", "t-7-web", 0}, // negative
		{"7", "t7-", 0},      // the prefix alone
		{"9223372036854775808", "t9223372036854775808-a", 0},
	} {
		if got := OwnerOf(c.label, c.name); got != c.want {
			t.Errorf("OwnerOf(%q, %q) = %d, want %d", c.label, c.name, got, c.want)
		}
	}
}

// TestLabelsUntrusted: any tenant label, or a tenant-shaped name, makes an
// object's WeManageIt labels tenant input.
func TestLabelsUntrusted(t *testing.T) {
	for _, c := range []struct {
		labels map[string]string
		name   string
		want   bool
	}{
		{map[string]string{Label: "7"}, "t7-web", true},
		{map[string]string{Label: ""}, "web", true},
		{map[string]string{Label: "1"}, "web", true},
		{nil, "/t12-x", true},
		{nil, "t9-", true},
		{map[string]string{"wemanageit.web.url": "http://x"}, "web", false},
		{nil, "tea-web", false},
		{nil, "web-t7-x", false},
	} {
		if got := LabelsUntrusted(c.labels, c.name); got != c.want {
			t.Errorf("LabelsUntrusted(%v, %q) = %v", c.labels, c.name, got)
		}
	}
}

// TestLogLimits: Core sets bounded log rotation on a tenant container or
// Compose service that names none, and both Core and the agent refuse
// unbounded logs (policy version 3).
func TestLogLimits(t *testing.T) {
	prepared, _, err := Prepare(tenantA, task("POST", "/containers/create?name=web", container(limits(map[string]any{"NetworkMode": "none"}), nil)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prepared.Body), `"max-size":"10m"`) || !strings.Contains(string(prepared.Body), `"Type":"json-file"`) {
		t.Fatalf("no default rotation: %s", prepared.Body)
	}
	for _, lc := range []map[string]any{
		{"Type": "json-file"},
		{"Type": "json-file", "Config": map[string]any{"max-size": "1g"}},
		{"Type": "local", "Config": map[string]any{"max-file": "50"}},
		{"Type": "json-file", "Config": map[string]any{"max-size": "abc"}},
	} {
		if _, _, err := Prepare(tenantA, task("POST", "/containers/create?name=web", container(limits(map[string]any{"NetworkMode": "none", "LogConfig": lc}), nil))); err == nil {
			t.Fatalf("%v accepted", lc)
		}
	}
	// The agent refuses a create that reaches it without a log limit.
	raw := task("POST", "/containers/create?name=t7-web", container(limits(map[string]any{"NetworkMode": "none", "CapDrop": []string{"NET_RAW"}}), map[string]any{"Labels": map[string]string{Label: "7"}}))
	raw.Tenant = "7"
	if _, err := Check(raw); err == nil || !strings.Contains(err.Error(), "log size") {
		t.Fatalf("agent accepted unbounded logs: %v", err)
	}
	def, err := PrepareCompose(tenantA, compose(""))
	if err != nil || !strings.Contains(def, "max-size: 10m") {
		t.Fatalf("compose default: %v %s", err, def)
	}
	if _, err := CheckCompose(tenantA, def); err != nil {
		t.Fatalf("prepared compose refused: %v", err)
	}
	if _, err := PrepareCompose(tenantA, compose("")+"    logging: {driver: json-file, options: {max-size: 500m}}\n"); err == nil {
		t.Fatal("500m log size accepted")
	}
}

// TestNoRawSockets: Core drops NET_RAW from every tenant container and
// Compose service, a tenant cannot add it back, and the agent refuses a
// container or service that reaches it keeping it.
func TestNoRawSockets(t *testing.T) {
	prepared, _, err := Prepare(tenantA, task("POST", "/containers/create?name=web", container(limits(map[string]any{"NetworkMode": "none", "CapDrop": []string{"MKNOD"}}), nil)))
	if err != nil || !strings.Contains(string(prepared.Body), `"CapDrop":["MKNOD","NET_RAW"]`) {
		t.Fatalf("NET_RAW not dropped: %v %s", err, prepared.Body)
	}
	if _, _, err := Prepare(tenantA, task("POST", "/containers/create?name=web", container(limits(map[string]any{"NetworkMode": "none", "CapAdd": []string{"NET_RAW"}}), nil))); err == nil {
		t.Fatal("NET_RAW added back")
	}
	raw := task("POST", "/containers/create?name=t7-web", container(limits(map[string]any{"NetworkMode": "none", "LogConfig": map[string]any{"Type": "json-file", "Config": map[string]any{"max-size": "10m"}}}), map[string]any{"Labels": map[string]string{Label: "7"}}))
	raw.Tenant = "7"
	if _, err := Check(raw); err == nil || !strings.Contains(err.Error(), "NET_RAW") {
		t.Fatalf("agent accepted a container keeping NET_RAW: %v", err)
	}
	def, err := PrepareCompose(tenantA, compose("")+"    cap_drop: [MKNOD]\n")
	if err != nil || !strings.Contains(def, "- NET_RAW") || !strings.Contains(def, "- MKNOD") {
		t.Fatalf("compose NET_RAW not dropped: %v %s", err, def)
	}
	if _, err := CheckCompose(tenantA, def); err != nil {
		t.Fatalf("prepared compose refused: %v", err)
	}
	if _, err := CheckCompose(tenantA, strings.ReplaceAll(def, "- NET_RAW", "- CHOWN")); err == nil || !strings.Contains(err.Error(), "NET_RAW") {
		t.Fatalf("agent accepted a service keeping NET_RAW: %v", err)
	}
	if _, err := PrepareCompose(tenantA, compose("")+"    cap_add: [NET_RAW]\n"); err == nil {
		t.Fatal("compose NET_RAW added back")
	}
}

// TestMapImages: naming the content that was checked keeps a prepared file
// valid and changes nothing else.
func TestMapImages(t *testing.T) {
	definition, err := PrepareCompose(7, "services:\n  web:\n    image: example/web:1\n    mem_limit: 64m\n    cpus: 1\n    pids_limit: 10\n  db:\n    image: example/db:1\n    mem_limit: 64m\n    cpus: 1\n    pids_limit: 10\n")
	if err != nil {
		t.Fatal(err)
	}
	if same, err := MapImages(definition, func(image string) string { return image }); err != nil || same != definition {
		t.Fatalf("%v\n%s", err, same)
	}
	pinned, err := MapImages(definition, func(image string) string {
		if image == "example/web:1" {
			return image + "@sha256:" + strings.Repeat("a", 64)
		}
		return image
	})
	if err != nil || !strings.Contains(pinned, "example/web:1@sha256:"+strings.Repeat("a", 64)) || !strings.Contains(pinned, "image: example/db:1") {
		t.Fatalf("%v\n%s", err, pinned)
	}
	if _, err = CheckCompose(7, pinned); err != nil {
		t.Fatal(err)
	}
}
