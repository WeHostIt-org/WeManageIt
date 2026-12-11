package workload

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

// engineAPI is every field of the Docker Engine API objects the policy
// reads, as the Engine API documents them (container create body with
// HostConfig and its embedded Resources, NetworkingConfig and
// EndpointSettings, Mount, network and volume create, network connect),
// from v1.41 to v1.51. It is kept by hand from the API reference: when
// Docker adds a field, add it here, and TestEngineFields fails until the
// policy classifies it.
var engineAPI = map[string][]string{
	"container": {"Hostname", "Domainname", "User", "AttachStdin", "AttachStdout", "AttachStderr", "ExposedPorts", "Tty",
		"OpenStdin", "StdinOnce", "Env", "Cmd", "Healthcheck", "ArgsEscaped", "Image", "Volumes", "WorkingDir", "Entrypoint",
		"NetworkDisabled", "MacAddress", "OnBuild", "Labels", "StopSignal", "StopTimeout", "Shell", "HostConfig", "NetworkingConfig"},
	"hostconfig": {
		// Resources.
		"CpuShares", "Memory", "CgroupParent", "BlkioWeight", "BlkioWeightDevice", "BlkioDeviceReadBps", "BlkioDeviceWriteBps",
		"BlkioDeviceReadIOps", "BlkioDeviceWriteIOps", "CpuPeriod", "CpuQuota", "CpuRealtimePeriod", "CpuRealtimeRuntime",
		"CpusetCpus", "CpusetMems", "Devices", "DeviceCgroupRules", "DeviceRequests", "KernelMemory", "KernelMemoryTCP",
		"MemoryReservation", "MemorySwap", "MemorySwappiness", "NanoCpus", "OomKillDisable", "Init", "PidsLimit", "Ulimits",
		"CpuCount", "CpuPercent", "IOMaximumIOps", "IOMaximumBandwidth",
		// HostConfig.
		"Binds", "ContainerIDFile", "LogConfig", "NetworkMode", "PortBindings", "RestartPolicy", "AutoRemove", "VolumeDriver",
		"VolumesFrom", "Mounts", "ConsoleSize", "Annotations", "CapAdd", "CapDrop", "CgroupnsMode", "Dns", "DnsOptions",
		"DnsSearch", "ExtraHosts", "GroupAdd", "IpcMode", "Cgroup", "Links", "OomScoreAdj", "PidMode", "Privileged",
		"PublishAllPorts", "ReadonlyRootfs", "SecurityOpt", "StorageOpt", "Tmpfs", "UTSMode", "UsernsMode", "ShmSize",
		"Sysctls", "Runtime", "Isolation", "MaskedPaths", "ReadonlyPaths"},
	"networking": {"EndpointsConfig"},
	"endpoint": {"IPAMConfig", "Links", "MacAddress", "Aliases", "DriverOpts", "GwPriority", "NetworkID", "EndpointID",
		"Gateway", "IPAddress", "IPPrefixLen", "IPv6Gateway", "GlobalIPv6Address", "GlobalIPv6PrefixLen", "DNSNames"},
	"endpointIPAM":  {"IPv4Address", "IPv6Address", "LinkLocalIPs"},
	"mount":         {"Target", "Source", "Type", "ReadOnly", "Consistency", "BindOptions", "VolumeOptions", "ImageOptions", "TmpfsOptions", "ClusterOptions"},
	"volumeOptions": {"NoCopy", "Labels", "DriverConfig", "Subpath"},
	"tmpfsOptions":  {"SizeBytes", "Mode", "Options"},
	"logConfig":     {"Type", "Config"},
	"restart":       {"Name", "MaximumRetryCount"},
	"healthcheck":   {"Test", "Interval", "Timeout", "Retries", "StartPeriod", "StartInterval"},
	"portBinding":   {"HostIp", "HostPort"},
	"network": {"Name", "CheckDuplicate", "Driver", "Scope", "Internal", "Attachable", "Ingress", "ConfigOnly", "ConfigFrom",
		"IPAM", "EnableIPv4", "EnableIPv6", "Options", "Labels"},
	"ipam":    {"Driver", "Config", "Options"},
	"volume":  {"Name", "Driver", "DriverOpts", "Labels", "ClusterVolumeSpec"},
	"connect": {"Container", "EndpointConfig", "Force"},
}

var policyTables = map[string]map[string]rule{
	"container": containerFields, "hostconfig": hostConfigFields, "networking": networkingFields, "endpoint": endpointFields,
	"endpointIPAM": endpointIPAMFields, "mount": mountFields, "volumeOptions": volumeOptionFields, "tmpfsOptions": tmpfsOptionFields,
	"logConfig": logConfigFields, "restart": restartFields, "healthcheck": healthcheckFields, "portBinding": portBindingFields, "network": networkFields,
	"ipam": ipamFields, "volume": volumeFields, "connect": connectFields,
}

// TestEngineFields: every Engine API field is either allowed (and checked)
// or refused explicitly, and the policy names no field the API does not
// have.
func TestEngineFields(t *testing.T) {
	for object, list := range engineAPI {
		table := policyTables[object]
		if table == nil {
			t.Fatalf("%s: no policy table", object)
		}
		api := map[string]bool{}
		for _, f := range list {
			api[f] = true
			if table[f] == 0 {
				t.Errorf("%s.%s is neither allowed nor refused by the tenant policy", object, f)
			}
		}
		for f := range table {
			if !api[f] {
				t.Errorf("%s.%s is in the policy but not in the Engine API list", object, f)
			}
		}
	}
}

// TestBaselineAccepted: the container TestDockerHostile builds its cases
// from passes, so each case is refused for what it adds.
func TestBaselineAccepted(t *testing.T) {
	if _, _, err := Prepare(tenantA, task("POST", "/containers/create?name=web", container(limits(nil), nil))); err != nil {
		t.Fatalf("baseline refused: %v", err)
	}
}

// TestFieldSmuggling: Docker decodes field names without regard to case
// and takes the last of two spellings, and reads some fields in more than
// one form. Each of these would undo a check if it passed.
func TestFieldSmuggling(t *testing.T) {
	create := "/containers/create?name=web"
	raw := func(s string) []byte { return []byte(s) }
	base := `"Image":"nginx","HostConfig":{"Memory":268435456,"NanoCpus":500000000,"PidsLimit":100,"NetworkMode":"t7-net"`
	cases := map[string][]byte{
		"memory zeroed":       raw(`{` + base + `,"memory":0}}`),
		"pids zeroed":         raw(`{` + base + `,"pidslimit":0}}`),
		"cpu zeroed":          raw(`{` + base + `,"nanoCpus":0}}`),
		"default bridge":      raw(`{` + base + `,"networkmode":""}}`),
		"labels emptied":      raw(`{` + base + `},"labels":{}}`),
		"kelvin sign":         raw("{" + base + `,"Mas\u212aedPaths":[]}}`),
		"lower host config":   raw(`{"Image":"nginx","hostconfig":{"Privileged":true},` + base[len(`"Image":"nginx",`):] + `}}`),
		"masked paths empty":  raw(`{` + base + `,"MaskedPaths":[]}}`),
		"readonly paths":      raw(`{` + base + `,"ReadonlyPaths":[]}}`),
		"cap add string":      raw(`{` + base + `,"CapAdd":"ALL"}}`),
		"cap add string sys":  raw(`{` + base + `,"CapAdd":"SYS_ADMIN"}}`),
		"security opt string": raw(`{` + base + `,"SecurityOpt":"seccomp=unconfined"}}`),
		"host port lower":     raw(`{` + base + `,"PortBindings":{"80/tcp":[{"HostPort":"8080","hostPort":"80"}]}}}`),
		"port binding string": raw(`{` + base + `,"PortBindings":{"80/tcp":"80"}}}`),
		"log type lower":      raw(`{` + base + `,"LogConfig":{"Type":"json-file","type":"syslog"}}}`),
		"mount type lower":    raw(`{` + base + `,"Mounts":[{"Type":"tmpfs","Target":"/t","source":""}]}}`),
		"mount bind options":  raw(`{` + base + `,"Mounts":[{"Type":"tmpfs","Target":"/t","BindOptions":{"Propagation":"rshared"}}]}}`),
		"volume label claim":  raw(`{` + base + `,"Mounts":[{"Type":"volume","Source":"t7-v","Target":"/v","VolumeOptions":{"Labels":{"io.wemanageit.tenant":"8"}}}]}}`),
		"volume subpath":      raw(`{` + base + `,"Mounts":[{"Type":"volume","Source":"t7-v","Target":"/v","VolumeOptions":{"Subpath":"../../"}}]}}`),
		"endpoint lower":      raw(`{` + base + `},"NetworkingConfig":{"EndpointsConfig":{"t7-net":{"Aliases":["a"],"driverOpts":{}}}}}`),
		"annotations":         raw(`{` + base + `,"Annotations":{"run.oci.handler":"x"}}}`),
	}
	for name, body := range cases {
		tk := task("POST", create, nil)
		tk.Body = body
		if p, _, err := Prepare(tenantA, tk); err == nil {
			t.Errorf("%s: Core prepared it: %s", name, p.Body)
		}
		tk.Path = "/containers/create?name=t7-web"
		tk.Tenant = "7"
		var m map[string]any
		if json.Unmarshal(body, &m) == nil {
			labelled, _ := json.Marshal(withLabel(m))
			tk.Body = labelled
		}
		if _, err := Check(tk); err == nil {
			t.Errorf("%s: the agent's check accepted it", name)
		}
	}
	// Network and volume bodies and connects take the same care.
	for name, tk := range map[string]rawTask{
		"network options lower": {"POST", "/networks/create", `{"Name":"n","options":{"com.docker.network.bridge.host_binding_ipv4":"127.0.0.1"}}`},
		"network driver lower":  {"POST", "/networks/create", `{"Name":"n","driver":"macvlan"}`},
		"ipam config lower":     {"POST", "/networks/create", `{"Name":"n","IPAM":{"config":[{"Subnet":"10.0.0.0/8"}]}}`},
		"volume opts lower":     {"POST", "/volumes/create", `{"Name":"v","driverOpts":{"o":"bind","device":"/"}}`},
		"connect lower":         {"POST", "/networks/abc/connect", `{"Container":"x","endpointConfig":{"MacAddress":"x"}}`},
	} {
		in := task(tk.method, tk.path, nil)
		in.Body = []byte(tk.body)
		if _, _, err := Prepare(tenantA, in); err == nil {
			t.Errorf("%s: Core prepared it", name)
		}
	}
}

type rawTask struct{ method, path, body string }

// withLabel adds tenant A's label to a container body, as Core would.
func withLabel(m map[string]any) map[string]any {
	m["Labels"] = map[string]any{Label: "7"}
	return m
}

// TestRefusedFieldsReported keeps the refusal readable: it names the field.
func TestRefusedFieldsReported(t *testing.T) {
	_, _, err := Prepare(tenantA, task("POST", "/containers/create?name=web", container(limits(map[string]any{"memory": 0}), nil)))
	if err == nil || !strings.Contains(err.Error(), `"memory"`) {
		t.Fatalf("refusal does not name the field: %v", err)
	}
	var names []string
	for f, r := range hostConfigFields {
		if r == absentOnly {
			names = append(names, f)
		}
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "MaskedPaths,ReadonlyPaths" {
		t.Fatalf("fields whose empty value unmasks /proc: %v", names)
	}
}
