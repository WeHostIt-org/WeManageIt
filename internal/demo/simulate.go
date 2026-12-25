package demo

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/hoststats"
)

// Simulate answers the tasks Core would send to the demo servers' agents
// (agents.Module.Simulate) from the invented world: usage samples, host
// facts and files, and the read-only part of Docker's API. Everything else
// is refused, so nothing in a demo can even pretend to change a server.
func Simulate(_ context.Context, id string, task agentprotocol.Task) (*http.Response, error) {
	s := serverByID(id)
	if s == nil {
		return nil, errors.New("The agent is not connected")
	}
	now := time.Now()
	switch task.Kind {
	case "stats":
		return reply(200, s.sample(now)), nil
	case "host":
		return s.hostTask(task.Action, task.Path, now), nil
	case "docker":
		if task.Method != http.MethodGet {
			return nil, ErrSimulated
		}
		return s.docker(task.Path, now), nil
	}
	return nil, ErrSimulated
}

// ErrSimulated is what every other operation gets.
var ErrSimulated = errors.New("The demo's servers are simulated, so this is not available here")

func reply(status int, v any) *http.Response {
	b, err := json.Marshal(v)
	if err != nil {
		b, status = []byte(`{"message":"The demo could not answer"}`), 500
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b))}
}

func missing(what string) *http.Response {
	return reply(404, map[string]string{"message": "No such " + what})
}

const gib = int64(1) << 30

func (s *host) sample(t time.Time) hoststats.Sample {
	cpu, memory, disk := s.usage(t)
	total := s.DiskGB * gib
	used := int64(float64(total) * disk / 100)
	return hoststats.Sample{CPUPercent: cpu, MemoryTotal: s.MemoryGB * gib, MemoryUsed: int64(float64(s.MemoryGB*gib) * memory / 100),
		DiskTotal: total, DiskUsed: used, Disks: []hoststats.Disk{{Mount: "/", Total: total, Used: used}}}
}

// files are the few files the demo's host browser shows.
var files = map[string]string{
	"/etc/hostname":                   "",
	"/etc/motd":                       "This server is part of the demo. Nothing here is real.\n",
	"/etc/docker/daemon.json":         "{\n  \"log-driver\": \"json-file\",\n  \"log-opts\": { \"max-size\": \"10m\", \"max-file\": \"3\" }\n}\n",
	"/opt/stacks/README.md":           "# Stacks\n\nEach folder holds one Compose project.\n",
	"/var/log/maintenance.log":        "Weekly maintenance finished without problems.\n",
	"/home/operator/runbook-notes.md": "# Notes\n\n- Check the disk of db-01 on Mondays.\n",
}

func (s *host) hostTask(action, at string, now time.Time) *http.Response {
	boot := now.Add(-time.Duration(s.UptimeDays) * 24 * time.Hour).Truncate(time.Hour)
	switch action {
	case "status":
		st := hostinfo.Status{UptimeSeconds: now.Sub(boot).Seconds(), BootTime: boot, RunningKernel: s.Kernel, RebootRequired: s.Reboot, RebootReasons: []string{}, RebootPackages: []string{}}
		if s.Reboot {
			st.RebootReasons, st.RebootPackages = []string{"A newer kernel is installed"}, []string{"linux-image-generic"}
		}
		return reply(200, st)
	case "disks":
		return reply(200, []hostinfo.Disk{{Name: "nvme0n1", Path: "/dev/nvme0n1", SizeBytes: s.DiskGB * gib, Model: "Demo NVMe SSD", Serial: "DEMO-" + strings.ToUpper(s.Name), Transport: "nvme",
			Partitions: []hostinfo.Partition{{Name: "nvme0n1p1", SizeBytes: gib}, {Name: "nvme0n1p2", SizeBytes: (s.DiskGB - 1) * gib}}}})
	case "devices":
		return reply(200, []hostinfo.PCIDevice{
			{Address: "0000:00:1f.6", Class: "0200", ClassName: "Ethernet controller", VendorID: "8086", DeviceID: "15f9", VendorName: "Intel Corporation", DeviceName: "Ethernet Controller", Driver: "e1000e"},
			{Address: "0000:01:00.0", Class: "0108", ClassName: "Non-Volatile memory controller", VendorID: "144d", DeviceID: "a80a", VendorName: "Demo Storage", DeviceName: "NVMe SSD Controller", Driver: "nvme"}})
	case "identity":
		return reply(200, hostinfo.Identity{Vendor: "Demo Systems", Model: s.Model, Serial: "DEMO-" + strings.ToUpper(s.Name), MachineID: digestOf(s.Name)[:32], MACs: []string{"02:00:5e:" + digestOf(s.Name)[:2] + ":" + digestOf(s.Name)[2:4] + ":" + digestOf(s.Name)[4:6]}})
	case "list":
		return s.list(path.Clean("/"+at), now)
	case "read":
		name := path.Clean("/" + at)
		content, ok := files[name]
		if !ok {
			return missing("file")
		}
		if name == "/etc/hostname" {
			content = s.Name + "\n"
		}
		return reply(200, hostinfo.File{Path: name, Name: path.Base(name), Size: int64(len(content)), Modified: boot, SHA256: digestOf(content), Content: []byte(content)})
	}
	return reply(404, map[string]string{"message": ErrSimulated.Error()})
}

func (s *host) list(dir string, now time.Time) *http.Response {
	seen := map[string]bool{}
	out := hostinfo.Listing{Path: dir, Entries: []hostinfo.Entry{}}
	prefix := strings.TrimSuffix(dir, "/") + "/"
	for name, content := range files {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		first, _, deeper := strings.Cut(rest, "/")
		if seen[first] {
			continue
		}
		seen[first] = true
		e := hostinfo.Entry{Name: first, Type: "file", Size: int64(len(content)), Mode: "-rw-r--r--", Modified: now.Add(-72 * time.Hour)}
		if deeper {
			e.Type, e.Size, e.Mode = "directory", 4096, "drwxr-xr-x"
		}
		out.Entries = append(out.Entries, e)
	}
	if len(out.Entries) == 0 {
		return missing("directory")
	}
	return reply(200, out)
}

var apiPrefix = regexp.MustCompile(`^/v1\.\d+/`)

type object = map[string]any

func (s *host) docker(uri string, now time.Time) *http.Response {
	u, err := url.Parse(apiPrefix.ReplaceAllString(uri, "/"))
	if err != nil {
		return reply(400, object{"message": "Invalid path"})
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	list := s.containers()
	switch {
	case u.Path == "/_ping":
		return reply(200, "OK")
	case u.Path == "/version":
		return reply(200, object{"Version": "29.1.2", "ApiVersion": "1.52", "MinAPIVersion": "1.44", "Os": "linux", "Arch": "amd64", "KernelVersion": s.Kernel,
			"Platform": object{"Name": "Docker Engine - Community"}, "Components": []object{{"Name": "Engine", "Version": "29.1.2"}, {"Name": "containerd", "Version": "2.2.0"}}})
	case u.Path == "/info":
		return reply(200, s.info(list))
	case u.Path == "/plugins", u.Path == "/services", u.Path == "/nodes", u.Path == "/tasks", u.Path == "/configs", u.Path == "/secrets":
		return reply(200, []object{})
	case u.Path == "/containers/json":
		return reply(200, s.containerList(list, u.Query(), now))
	case u.Path == "/images/json":
		return reply(200, s.images(list, now))
	case u.Path == "/volumes":
		vols := []object{}
		for _, c := range list {
			if c.Volume != "" {
				vols = append(vols, c.volume(now))
			}
		}
		return reply(200, object{"Volumes": vols, "Warnings": []string{}})
	case u.Path == "/system/df":
		vols := []object{}
		for _, c := range list {
			if c.Volume != "" {
				v := c.volume(now)
				v["UsageData"] = object{"RefCount": 1, "Size": int64(len(c.Volume)) * 3 * gib}
				vols = append(vols, v)
			}
		}
		return reply(200, object{"Volumes": vols, "Images": s.images(list, now), "Containers": s.containerList(list, url.Values{"all": {"true"}}, now), "BuildCache": []object{}})
	case u.Path == "/networks":
		nets := []object{}
		for i := range s.Stacks {
			nets = append(nets, s.network(i, list, now))
		}
		return reply(200, nets)
	case len(parts) == 2 && parts[0] == "networks":
		for i := range s.Stacks {
			if n := s.network(i, list, now); n["Id"] == parts[1] || n["Name"] == parts[1] {
				return reply(200, n)
			}
		}
		return missing("network")
	case len(parts) == 2 && parts[0] == "volumes":
		for _, c := range list {
			if c.Volume == parts[1] {
				return reply(200, c.volume(now))
			}
		}
		return missing("volume")
	case len(parts) >= 3 && parts[0] == "images":
		return s.image(strings.Join(parts[1:len(parts)-1], "/"), parts[len(parts)-1], list, now)
	case len(parts) == 3 && parts[0] == "containers":
		for _, c := range list {
			if strings.HasPrefix(c.ID, parts[1]) && len(parts[1]) >= 6 || c.name() == parts[1] {
				return s.container(c, parts[2], u.Query(), now)
			}
		}
		return missing("container")
	}
	return missing("resource")
}

func (s *host) info(list []container) object {
	running := 0
	images := map[string]bool{}
	for _, c := range list {
		if c.State == "running" {
			running++
		}
		images[c.Image] = true
	}
	return object{"ID": digestOf(s.Name)[:12], "Name": s.Name, "OperatingSystem": s.OS, "OSType": "linux", "KernelVersion": s.Kernel, "Architecture": "x86_64", "ServerVersion": "29.1.2", "Driver": "overlay2",
		"LoggingDriver": "json-file", "CgroupDriver": "systemd", "CgroupVersion": "2", "DockerRootDir": "/var/lib/docker", "DefaultRuntime": "runc", "NCPU": s.CPUs, "MemTotal": s.MemoryGB * gib,
		"Containers": len(list), "ContainersRunning": running, "ContainersStopped": len(list) - running, "Images": len(images), "SecurityOptions": []string{"name=apparmor", "name=seccomp,profile=builtin", "name=cgroupns"},
		"Runtimes": object{"runc": object{"path": "runc"}}, "Plugins": object{"Volume": []string{"local"}, "Network": []string{"bridge", "host", "ipvlan", "macvlan", "null", "overlay"}, "Log": []string{"json-file", "local"}},
		"Swarm": object{"LocalNodeState": "inactive"}}
}

func (s *host) created(now time.Time) time.Time {
	d := min(s.UptimeDays, 12)
	return now.Add(-time.Duration(d) * 24 * time.Hour).Truncate(time.Hour)
}

func (c container) labels() object {
	return object{"com.docker.compose.project": c.Stack, "com.docker.compose.service": c.Name, "com.docker.compose.container-number": "1"}
}

func (c container) image() string { return "sha256:" + digestOf("image/"+c.Image) }

func (c container) status(created, now time.Time) string {
	if c.State != "running" {
		return "Exited (0) 2 days ago"
	}
	out := fmt.Sprintf("Up %d days", int(now.Sub(created).Hours()/24))
	if c.Health != "" {
		out += " (" + c.Health + ")"
	}
	return out
}

func (s *host) containerList(list []container, q url.Values, now time.Time) []object {
	all, _ := strconv.ParseBool(q.Get("all"))
	project := ""
	var filter struct{ Label []string }
	if json.Unmarshal([]byte(q.Get("filters")), &filter) == nil {
		for _, l := range filter.Label {
			if v, ok := strings.CutPrefix(l, "com.docker.compose.project="); ok {
				project = v
			}
		}
	}
	created := s.created(now)
	out := []object{}
	for _, c := range list {
		if !all && c.State != "running" || project != "" && c.Stack != project {
			continue
		}
		ports, mounts := []object{}, []object{}
		if c.Port != 0 {
			ports = append(ports, object{"IP": "0.0.0.0", "PrivatePort": c.Port, "PublicPort": c.Port, "Type": "tcp"})
		}
		if c.Volume != "" {
			mounts = append(mounts, object{"Type": "volume", "Name": c.Volume, "Destination": c.Mount, "Driver": "local", "RW": true})
		}
		out = append(out, object{"Id": c.ID, "Names": []string{"/" + c.name()}, "Image": c.Image, "ImageID": c.image(), "Command": c.Command, "Created": created.Unix(), "State": c.State, "Status": c.status(created, now),
			"Ports": ports, "Labels": c.labels(), "Mounts": mounts, "HostConfig": object{"NetworkMode": c.Stack + "_default"},
			"NetworkSettings": object{"Networks": object{c.Stack + "_default": object{"IPAddress": c.IP, "NetworkID": digestOf(s.Name + "/network/" + c.Stack)}}}})
	}
	return out
}

func (s *host) images(list []container, now time.Time) []object {
	out, seen := []object{}, map[string]int{}
	for _, c := range list {
		if i, ok := seen[c.Image]; ok {
			out[i]["Containers"] = out[i]["Containers"].(int) + 1
			continue
		}
		seen[c.Image] = len(out)
		name, _, _ := strings.Cut(c.Image, ":")
		out = append(out, object{"Id": c.image(), "RepoTags": []string{c.Image}, "RepoDigests": []string{name + "@sha256:" + digestOf("digest/"+c.Image)}, "Created": s.created(now).Add(-96 * time.Hour).Unix(),
			"Size": int64(40+len(c.Image)*7) << 20, "SharedSize": -1, "Containers": 1, "Labels": object{}})
	}
	return out
}

func (s *host) image(name, what string, list []container, now time.Time) *http.Response {
	for _, c := range list {
		if name != c.image() && name != c.Image && !strings.HasPrefix(c.image(), "sha256:"+name) {
			continue
		}
		made := s.created(now).Add(-96 * time.Hour)
		if what == "history" {
			return reply(200, []object{{"Id": c.image(), "Created": made.Unix(), "CreatedBy": "CMD [\"" + c.Command + "\"]", "Size": 0, "Tags": []string{c.Image}}, {"Id": "<missing>", "Created": made.Add(-time.Hour).Unix(), "CreatedBy": "COPY /app /app", "Size": 38 << 20}})
		}
		return reply(200, object{"Id": c.image(), "RepoTags": []string{c.Image}, "RepoDigests": []string{}, "Created": made.Format(time.RFC3339), "Architecture": "amd64", "Os": "linux", "Size": int64(40+len(c.Image)*7) << 20,
			"Config": object{"Cmd": strings.Fields(c.Command), "Env": []string{"PATH=/usr/local/bin:/usr/bin:/bin"}, "Labels": object{}}, "RootFS": object{"Type": "layers", "Layers": []string{"sha256:" + digestOf("layer/"+c.Image)}}})
	}
	return missing("image")
}

func (c container) volume(now time.Time) object {
	return object{"Name": c.Volume, "Driver": "local", "Mountpoint": "/var/lib/docker/volumes/" + c.Volume + "/_data", "CreatedAt": now.Add(-90 * 24 * time.Hour).UTC().Format(time.RFC3339),
		"Scope": "local", "Labels": object{"com.docker.compose.project": c.Stack}, "Options": object{}}
}

func (s *host) network(i int, list []container, now time.Time) object {
	name := s.Stacks[i].Name
	members := object{}
	for _, c := range list {
		if c.Stack == name && c.State == "running" {
			members[c.ID] = object{"Name": c.name(), "IPv4Address": c.IP + "/16"}
		}
	}
	return object{"Id": digestOf(s.Name + "/network/" + name), "Name": name + "_default", "Driver": "bridge", "Scope": "local", "Created": s.created(now).UTC().Format(time.RFC3339), "Internal": false, "Attachable": false,
		"IPAM": object{"Driver": "default", "Config": []object{{"Subnet": fmt.Sprintf("172.%d.0.0/16", 20+i), "Gateway": fmt.Sprintf("172.%d.0.1", 20+i)}}}, "Containers": members, "Labels": object{"com.docker.compose.project": name}, "Options": object{}}
}

func (s *host) container(c container, what string, q url.Values, now time.Time) *http.Response {
	created := s.created(now)
	switch what {
	case "json":
		state := object{"Status": c.State, "Running": c.State == "running", "ExitCode": 0, "StartedAt": created.UTC().Format(time.RFC3339), "FinishedAt": "0001-01-01T00:00:00Z", "Pid": 0}
		if c.Health != "" {
			state["Health"] = object{"Status": c.Health, "FailingStreak": 0, "Log": []object{}}
		}
		mounts, binds, ports := []object{}, []string{}, object{}
		if c.Volume != "" {
			mounts = append(mounts, object{"Type": "volume", "Name": c.Volume, "Source": "/var/lib/docker/volumes/" + c.Volume + "/_data", "Destination": c.Mount, "Driver": "local", "RW": true})
			binds = append(binds, c.Volume+":"+c.Mount)
		}
		if c.Port != 0 {
			ports[fmt.Sprintf("%d/tcp", c.Port)] = []object{{"HostIp": "0.0.0.0", "HostPort": strconv.Itoa(c.Port)}}
		}
		return reply(200, object{"Id": c.ID, "Name": "/" + c.name(), "Created": created.UTC().Format(time.RFC3339), "Image": c.image(), "RestartCount": 0, "Driver": "overlay2", "Platform": "linux", "State": state, "Mounts": mounts,
			"Config":          object{"Hostname": c.ID[:12], "Image": c.Image, "Cmd": strings.Fields(c.Command), "Env": []string{"TZ=UTC"}, "Labels": c.labels(), "Tty": false, "User": "1000"},
			"HostConfig":      object{"NetworkMode": c.Stack + "_default", "RestartPolicy": object{"Name": "unless-stopped"}, "Binds": binds, "PortBindings": ports, "Memory": 0, "NanoCpus": 0},
			"NetworkSettings": object{"Ports": ports, "Networks": object{c.Stack + "_default": object{"IPAddress": c.IP, "Gateway": strings.TrimSuffix(c.IP, c.IP[strings.LastIndex(c.IP, "."):]) + ".1", "NetworkID": digestOf(s.Name + "/network/" + c.Stack)}}}})
	case "stats":
		if c.State != "running" {
			return reply(200, object{})
		}
		cpu := c.CPU * (1 + 0.5*wave(c.ID, now))
		const second = 1_000_000_000
		system := float64(now.Unix()) * second
		return reply(200, object{"read": now.UTC().Format(time.RFC3339Nano), "preread": now.Add(-time.Second).UTC().Format(time.RFC3339Nano),
			"cpu_stats":    object{"cpu_usage": object{"total_usage": int64(system/1000 + cpu/100*second)}, "system_cpu_usage": int64(system) + int64(s.CPUs)*second, "online_cpus": s.CPUs},
			"precpu_stats": object{"cpu_usage": object{"total_usage": int64(system / 1000)}, "system_cpu_usage": int64(system), "online_cpus": s.CPUs},
			"memory_stats": object{"usage": int64(float64(c.Memory<<20) * (1 + 0.05*wave(c.ID+"m", now))), "limit": s.MemoryGB * gib, "stats": object{"inactive_file": 0}},
			"networks":     object{"eth0": object{"rx_bytes": now.Unix() % 1e7 * 911, "tx_bytes": now.Unix() % 1e7 * 1402}}, "pids_stats": object{"current": 14},
			"blkio_stats": object{"io_service_bytes_recursive": []object{{"op": "read", "value": 48 << 20}, {"op": "write", "value": 212 << 20}}}})
	case "top":
		if c.State != "running" {
			return reply(409, object{"message": "The container is not running"})
		}
		return reply(200, object{"Titles": []string{"UID", "PID", "PPID", "C", "STIME", "TTY", "TIME", "CMD"}, "Processes": [][]string{{"1000", "1284", "1262", "2", "08:14", "?", "00:12:41", c.Command}}})
	case "logs":
		return c.logs(q, now)
	case "changes":
		return reply(200, []object{})
	}
	return missing("resource")
}

// logs is a container's recent output, one line every 40 seconds, framed as
// Docker frames the output of a container without a terminal.
func (c container) logs(q url.Values, now time.Time) *http.Response {
	n := 200
	if v, err := strconv.Atoi(q.Get("tail")); err == nil && v >= 0 && v < n {
		n = v
	}
	stamps, _ := strconv.ParseBool(q.Get("timestamps"))
	var out bytes.Buffer
	for i := n - 1; i >= 0 && len(c.Log) > 0; i-- {
		at := now.Truncate(40 * time.Second).Add(-time.Duration(i) * 40 * time.Second)
		line := c.Log[int(at.Unix()/40)%len(c.Log)] + "\n"
		if stamps {
			line = at.UTC().Format(time.RFC3339Nano) + " " + line
		}
		var head [8]byte
		head[0] = 1
		binary.BigEndian.PutUint32(head[4:], uint32(len(line)))
		out.Write(head[:])
		out.WriteString(line)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/vnd.docker.multiplexed-stream"}}, Body: io.NopCloser(&out), ContentLength: int64(out.Len())}
}
