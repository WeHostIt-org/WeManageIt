package containers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// argsLabel keeps a container's additional docker run options, so editing
// shows them and a replacement can undo options that were removed.
const argsLabel = "io.wemanageit.run-args"

// buildLabel links a container to the saved build its image comes from.
const buildLabel = "io.wemanageit.build"

var buildID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// runFlag translates one docker run option into the Engine API's create
// configuration. Options are applied to Config or HostConfig keys; keys
// lists them so removing the option restores Docker's default.
type runFlag struct {
	boolean bool
	keys    []string // "config.Key" or "host.Key"
	apply   func(cfg, host map[string]any, value string) error
}

var (
	sizePattern  = regexp.MustCompile(`^(\d+(?:\.\d+)?)([bkmgBKMG]?)$`)
	plainPattern = regexp.MustCompile(`^[A-Za-z0-9_.:/=,+@-]+$`)
)

func parseSize(v string) (int64, error) {
	m := sizePattern.FindStringSubmatch(v)
	if m == nil {
		return 0, errors.New("use a size such as 512m or 2g")
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	unit := map[string]float64{"": 1, "b": 1, "k": 1 << 10, "m": 1 << 20, "g": 1 << 30}[strings.ToLower(m[2])]
	return int64(n * unit), nil
}

func parseInt(v string, min, max int64) (int64, error) {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("use a whole number from %d to %d", min, max)
	}
	return n, nil
}

func set(target map[string]any, key string, value any) error { target[key] = value; return nil }

func appendTo(target map[string]any, key string, value any) {
	list, _ := target[key].([]any)
	target[key] = append(list, value)
}

func entry(target map[string]any, key, name string, value any) {
	m, _ := target[key].(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	m[name] = value
	target[key] = m
}

func health(cfg map[string]any) map[string]any {
	h, _ := cfg["Healthcheck"].(map[string]any)
	if h == nil {
		h = map[string]any{}
		cfg["Healthcheck"] = h
	}
	return h
}

func hostValue(key string, check func(string) error) runFlag {
	return runFlag{keys: []string{"host." + key}, apply: func(_, host map[string]any, v string) error {
		if check != nil {
			if err := check(v); err != nil {
				return err
			}
		}
		return set(host, key, v)
	}}
}

func hostNumber(key string, min, max int64) runFlag {
	return runFlag{keys: []string{"host." + key}, apply: func(_, host map[string]any, v string) error {
		n, err := parseInt(v, min, max)
		if err != nil {
			return err
		}
		return set(host, key, n)
	}}
}

func hostSize(key string) runFlag {
	return runFlag{keys: []string{"host." + key}, apply: func(_, host map[string]any, v string) error {
		if key == "MemorySwap" && v == "-1" {
			return set(host, key, -1)
		}
		n, err := parseSize(v)
		if err != nil {
			return err
		}
		return set(host, key, n)
	}}
}

func hostBool(key string) runFlag {
	return runFlag{boolean: true, keys: []string{"host." + key}, apply: func(_, host map[string]any, v string) error { return set(host, key, v == "true") }}
}

func hostList(key string, check func(string) error) runFlag {
	return runFlag{keys: []string{"host." + key}, apply: func(_, host map[string]any, v string) error {
		if check != nil {
			if err := check(v); err != nil {
				return err
			}
		}
		appendTo(host, key, v)
		return nil
	}}
}

func healthDuration(key string) runFlag {
	return runFlag{keys: []string{"config.Healthcheck"}, apply: func(cfg, _ map[string]any, v string) error {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			return errors.New("use a duration such as 30s or 1m")
		}
		health(cfg)[key] = d.Nanoseconds()
		return nil
	}}
}

func plain(v string) error {
	if !plainPattern.MatchString(v) {
		return errors.New("contains characters that are not allowed")
	}
	return nil
}

func mode(v string) error {
	if v != "host" && v != "private" && v != "shareable" && v != "none" && !strings.HasPrefix(v, "container:") {
		return errors.New("use host, private, shareable, none or container:<name>")
	}
	return plain(v)
}

func keyValue(v string) (string, string, error) {
	k, val, ok := strings.Cut(v, "=")
	if !ok || k == "" {
		return "", "", errors.New("use key=value")
	}
	return k, val, nil
}

var runFlags = map[string]runFlag{
	"cpus": {keys: []string{"host.NanoCpus"}, apply: func(_, host map[string]any, v string) error {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n <= 0 || n > 1024 {
			return errors.New("use a number of CPUs such as 0.5 or 2")
		}
		return set(host, "NanoCpus", int64(n*1e9))
	}},
	"memory":             hostSize("Memory"),
	"memory-reservation": hostSize("MemoryReservation"),
	"memory-swap":        hostSize("MemorySwap"),
	"memory-swappiness":  hostNumber("MemorySwappiness", 0, 100),
	"kernel-memory":      hostSize("KernelMemory"),
	"shm-size":           hostSize("ShmSize"),
	"cpu-shares":         hostNumber("CpuShares", 2, 262144),
	"cpu-period":         hostNumber("CpuPeriod", 1000, 1000000),
	"cpu-quota":          hostNumber("CpuQuota", -1, 1<<40),
	"cpuset-cpus":        hostValue("CpusetCpus", plain),
	"cpuset-mems":        hostValue("CpusetMems", plain),
	"pids-limit":         hostNumber("PidsLimit", -1, 1<<31),
	"blkio-weight":       hostNumber("BlkioWeight", 10, 1000),
	"oom-score-adj":      hostNumber("OomScoreAdj", -1000, 1000),
	"oom-kill-disable":   hostBool("OomKillDisable"),
	"init":               hostBool("Init"),
	"read-only":          hostBool("ReadonlyRootfs"),
	"privileged":         hostBool("Privileged"),
	"cap-add":            hostList("CapAdd", plain),
	"cap-drop":           hostList("CapDrop", plain),
	"security-opt":       hostList("SecurityOpt", nil),
	"group-add":          hostList("GroupAdd", plain),
	"dns": hostList("Dns", func(v string) error {
		return map[bool]error{true: nil, false: errors.New("use an IP address")}[net.ParseIP(v) != nil]
	}),
	"dns-search":         hostList("DnsSearch", plain),
	"dns-option":         hostList("DnsOptions", plain),
	"device-cgroup-rule": hostList("DeviceCgroupRules", nil),
	"add-host": hostList("ExtraHosts", func(v string) error {
		name, ip, ok := strings.Cut(v, ":")
		if !ok || name == "" || (ip != "host-gateway" && net.ParseIP(ip) == nil) {
			return errors.New("use name:ip or name:host-gateway")
		}
		return nil
	}),
	"pid":    hostValue("PidMode", mode),
	"ipc":    hostValue("IpcMode", mode),
	"uts":    hostValue("UTSMode", mode),
	"userns": hostValue("UsernsMode", plain),
	"cgroupns": hostValue("CgroupnsMode", func(v string) error {
		return map[bool]error{true: nil, false: errors.New("use host or private")}[v == "host" || v == "private"]
	}),
	"runtime": hostValue("Runtime", plain),
	"device": {keys: []string{"host.Devices"}, apply: func(_, host map[string]any, v string) error {
		parts := strings.Split(v, ":")
		if len(parts) > 3 || !strings.HasPrefix(parts[0], "/") {
			return errors.New("use /dev/host[:/dev/container[:rwm]]")
		}
		d := map[string]any{"PathOnHost": parts[0], "PathInContainer": parts[0], "CgroupPermissions": "rwm"}
		if len(parts) > 1 {
			d["PathInContainer"] = parts[1]
		}
		if len(parts) > 2 {
			d["CgroupPermissions"] = parts[2]
		}
		appendTo(host, "Devices", d)
		return nil
	}},
	"gpus": {keys: []string{"host.DeviceRequests"}, apply: func(_, host map[string]any, v string) error {
		req := map[string]any{"Driver": "", "Count": 0, "Capabilities": [][]string{{"gpu"}}}
		switch {
		case v == "all":
			req["Count"] = -1
		case strings.HasPrefix(v, "device="):
			req["DeviceIDs"] = strings.Split(strings.Trim(strings.TrimPrefix(v, "device="), `"`), ",")
		default:
			n, err := parseInt(v, 1, 64)
			if err != nil {
				return errors.New("use all, a number or device=0,1")
			}
			req["Count"] = n
		}
		appendTo(host, "DeviceRequests", req)
		return nil
	}},
	"tmpfs": {keys: []string{"host.Tmpfs"}, apply: func(_, host map[string]any, v string) error {
		path, opts, _ := strings.Cut(v, ":")
		if !strings.HasPrefix(path, "/") {
			return errors.New("use an absolute path, optionally with :options")
		}
		entry(host, "Tmpfs", path, opts)
		return nil
	}},
	"ulimit": {keys: []string{"host.Ulimits"}, apply: func(_, host map[string]any, v string) error {
		name, limits, ok := strings.Cut(v, "=")
		soft, hard, two := strings.Cut(limits, ":")
		if !two {
			hard = soft
		}
		s, err1 := strconv.ParseInt(soft, 10, 64)
		h, err2 := strconv.ParseInt(hard, 10, 64)
		if !ok || plain(name) != nil || err1 != nil || err2 != nil {
			return errors.New("use name=soft[:hard], such as nofile=1024:2048")
		}
		appendTo(host, "Ulimits", map[string]any{"Name": name, "Soft": s, "Hard": h})
		return nil
	}},
	"sysctl": {keys: []string{"host.Sysctls"}, apply: func(_, host map[string]any, v string) error {
		k, val, err := keyValue(v)
		if err == nil {
			entry(host, "Sysctls", k, val)
		}
		return err
	}},
	"log-driver": {keys: []string{"host.LogConfig"}, apply: func(_, host map[string]any, v string) error {
		if plain(v) != nil {
			return errors.New("use a log driver name")
		}
		cfg, _ := host["LogConfig"].(map[string]any)
		if cfg == nil {
			cfg = map[string]any{"Config": map[string]any{}}
		}
		cfg["Type"] = v
		host["LogConfig"] = cfg
		return nil
	}},
	"log-opt": {keys: []string{"host.LogConfig"}, apply: func(_, host map[string]any, v string) error {
		k, val, err := keyValue(v)
		if err != nil {
			return err
		}
		cfg, _ := host["LogConfig"].(map[string]any)
		if cfg == nil {
			cfg = map[string]any{"Type": "", "Config": map[string]any{}}
		}
		entry(cfg, "Config", k, val)
		host["LogConfig"] = cfg
		return nil
	}},
	"user":       {keys: []string{"config.User"}, apply: func(cfg, _ map[string]any, v string) error { return set(cfg, "User", v) }},
	"hostname":   {keys: []string{"config.Hostname"}, apply: func(cfg, _ map[string]any, v string) error { return set(cfg, "Hostname", v) }},
	"domainname": {keys: []string{"config.Domainname"}, apply: func(cfg, _ map[string]any, v string) error { return set(cfg, "Domainname", v) }},
	"workdir": {keys: []string{"config.WorkingDir"}, apply: func(cfg, _ map[string]any, v string) error {
		if !strings.HasPrefix(v, "/") {
			return errors.New("use an absolute path")
		}
		return set(cfg, "WorkingDir", v)
	}},
	"entrypoint":  {keys: []string{"config.Entrypoint"}, apply: func(cfg, _ map[string]any, v string) error { return set(cfg, "Entrypoint", []string{v}) }},
	"stop-signal": {keys: []string{"config.StopSignal"}, apply: func(cfg, _ map[string]any, v string) error { return set(cfg, "StopSignal", v) }},
	"stop-timeout": {keys: []string{"config.StopTimeout"}, apply: func(cfg, _ map[string]any, v string) error {
		n, err := parseInt(v, -1, 86400)
		if err == nil {
			cfg["StopTimeout"] = n
		}
		return err
	}},
	"tty":         {boolean: true, keys: []string{"config.Tty"}, apply: func(cfg, _ map[string]any, v string) error { return set(cfg, "Tty", v == "true") }},
	"interactive": {boolean: true, keys: []string{"config.OpenStdin"}, apply: func(cfg, _ map[string]any, v string) error { return set(cfg, "OpenStdin", v == "true") }},
	"health-cmd": {keys: []string{"config.Healthcheck"}, apply: func(cfg, _ map[string]any, v string) error {
		health(cfg)["Test"] = []string{"CMD-SHELL", v}
		return nil
	}},
	"health-interval":       healthDuration("Interval"),
	"health-timeout":        healthDuration("Timeout"),
	"health-start-period":   healthDuration("StartPeriod"),
	"health-start-interval": healthDuration("StartInterval"),
	"health-retries": {keys: []string{"config.Healthcheck"}, apply: func(cfg, _ map[string]any, v string) error {
		n, err := parseInt(v, 0, 1000)
		if err == nil {
			health(cfg)["Retries"] = n
		}
		return err
	}},
	"no-healthcheck": {boolean: true, keys: []string{"config.Healthcheck"}, apply: func(cfg, _ map[string]any, v string) error {
		if v == "true" {
			health(cfg)["Test"] = []string{"NONE"}
		}
		return nil
	}},
}

var shortFlags = map[string]string{"m": "memory", "c": "cpu-shares", "u": "user", "w": "workdir", "h": "hostname", "t": "tty", "i": "interactive"}

// Options the editor has its own fields for, or that make no sense for a
// managed container.
var fieldFlags = map[string]string{
	"e": "Environment", "env": "Environment", "env-file": "Environment",
	"p": "Ports", "publish": "Ports", "P": "Ports", "publish-all": "Ports", "expose": "Ports",
	"v": "Storage", "volume": "Storage", "mount": "Storage", "volumes-from": "Storage",
	"l": "Labels", "label": "Labels", "label-file": "Labels",
	"name": "Name", "network": "Network", "net": "Network", "restart": "Restart policy",
	"rm": "", "d": "", "detach": "", "a": "", "attach": "", "pull": "Pull image first", "platform": "",
}

// ParseRunArgs splits docker run options into (name, value) pairs.
func ParseRunArgs(args []string) ([][2]string, error) {
	if len(args) > 64 {
		return nil, errors.New("Use at most 64 additional docker run arguments")
	}
	out := [][2]string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if len(arg) > 1024 || strings.ContainsAny(arg, "\x00\r\n") {
			return nil, errors.New("Additional arguments must be single lines up to 1024 characters")
		}
		var name string
		switch {
		case strings.HasPrefix(arg, "--"):
			name = arg[2:]
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			name = arg[1:]
		default:
			return nil, fmt.Errorf("Expected an option such as --memory, found %q; put the command in Command", arg)
		}
		name, value, hasValue := strings.Cut(name, "=")
		if long, ok := shortFlags[name]; ok && !strings.HasPrefix(arg, "--") {
			name = long
		}
		if field, ok := fieldFlags[name]; ok {
			if field == "" {
				return nil, fmt.Errorf("--%s does not apply to managed containers", name)
			}
			return nil, fmt.Errorf("Set --%s with the %s field instead", name, field)
		}
		flag, ok := runFlags[name]
		if !ok {
			return nil, fmt.Errorf("--%s is not a supported docker run option", name)
		}
		switch {
		case flag.boolean && !hasValue:
			value = "true"
		case flag.boolean && value != "true" && value != "false":
			return nil, fmt.Errorf("--%s takes true or false", name)
		case !hasValue:
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--%s needs a value", name)
			}
			i++
			value = args[i]
		}
		out = append(out, [2]string{name, value})
	}
	return out, nil
}

// applyRunArgs adds docker run options to a create configuration.
func applyRunArgs(cfg, host map[string]any, args []string) error {
	pairs, err := ParseRunArgs(args)
	if err != nil {
		return err
	}
	for _, p := range pairs {
		if err := runFlags[p[0]].apply(cfg, host, p[1]); err != nil {
			return fmt.Errorf("--%s %s: %s", p[0], p[1], err)
		}
	}
	return nil
}

// resetRunArgs removes what previously applied options set, so Docker uses
// its defaults for options that were removed.
func resetRunArgs(cfg, host map[string]any, args []string) {
	pairs, _ := ParseRunArgs(args)
	for _, p := range pairs {
		for _, key := range runFlags[p[0]].keys {
			where, name, _ := strings.Cut(key, ".")
			if where == "config" {
				delete(cfg, name)
			} else {
				delete(host, name)
			}
		}
	}
}

func readRunArgs(in *inspection, out *CreateInput) error {
	if untrustedLabels(in) {
		delete(out.Labels, argsLabel)
		delete(out.Labels, buildLabel)
		return nil
	}
	labels := object(in.Config["Labels"])
	if raw := stringValue(labels[argsLabel]); raw != "" {
		if len(raw) > 32768 || json.Unmarshal([]byte(raw), &out.Args) != nil {
			return errors.New("Invalid docker run argument metadata")
		}
	}
	out.Build = stringValue(labels[buildLabel])
	delete(out.Labels, argsLabel)
	delete(out.Labels, buildLabel)
	return nil
}
