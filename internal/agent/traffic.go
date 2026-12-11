package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Limits on reading the tables a traffic sample is made from.
const (
	trafficConntrackRead = 32 << 20 // bytes of the connection table
	trafficMaxProcs      = 4096     // processes looked at for sockets
	trafficMaxFds        = 4096     // file descriptors looked at per process
	trafficInodeCache    = 65536    // socket owners remembered
	trafficProcRescan    = 30 * time.Second
)

// trafficCommand is the one command a traffic sample may run, when
// /proc/net/nf_conntrack is missing: an argument list, without a shell,
// through chroot into the host root. It only reads.
var trafficCommand = []string{"conntrack", "-L", "-o", "extended"}

// trafficSources is how a traffic sample reaches the host; tests replace
// it.
type trafficSources struct {
	// conntrack returns the connection table's text and where it came
	// from ("procfs" or "conntrack").
	conntrack func(ctx context.Context) (string, string, error)
	// sockets returns the owner of each socket, by connKey and listenKey;
	// ok is false when the socket table could not be read.
	sockets func(deadline time.Time) (map[string]sockOwner, bool)
	// local returns the server's own addresses.
	local func() map[netip.Addr]bool
	// containers returns the containers' addresses and IDs, by name.
	containers func(ctx context.Context) (map[netip.Addr]string, map[string]string)
	now        func() time.Time
	cpu        func() time.Duration
}

// sockOwner is the process behind a socket and, when it runs in a
// container sharing the host's network, the container.
type sockOwner struct {
	Process     string
	ContainerID string
}

// ctCounters are a connection's counters at the last sample.
type ctCounters struct {
	packets, bytes, rpackets, rbytes int64
}

// trafficState is what the agent keeps between samples.
type trafficState struct {
	mu    sync.Mutex
	prev  map[string]ctCounters
	last  time.Time
	owner map[string]sockOwner // socket inode owners, cached
	scan  time.Time
	dns   *dnsWatcher
}

// trafficSample answers a TrafficTask.
func (c *Client) trafficSample(ctx context.Context, task agentprotocol.Task) agentprotocol.TrafficSample {
	var in agentprotocol.TrafficRequest
	if len(task.Body) > 0 && (len(task.Body) > 4096 || json.Unmarshal(task.Body, &in) != nil) {
		return emptyTraffic(agentprotocol.TrafficError, "Invalid request")
	}
	if c.config.HostRoot == "" {
		return emptyTraffic(agentprotocol.TrafficUnavailable, "Start the agent with -host-root to sample traffic")
	}
	if same, known := c.sameNetns(); known && !same {
		return emptyTraffic(agentprotocol.TrafficUnavailable, "The agent does not share the host's network namespace; run it with network_mode: host and pid: host, or as the native agent, to sample the host's traffic")
	}
	c.trafficOnce.Do(func() { c.traffic = &trafficState{} })
	st := c.traffic
	h := trafficSources{
		conntrack: c.conntrackTable,
		local:     localAddrs,
		now:       time.Now,
		cpu:       processCPU,
	}
	h.sockets = func(deadline time.Time) (map[string]sockOwner, bool) {
		return st.socketOwners(c.proc, deadline, time.Now())
	}
	if c.docker != nil {
		h.containers = c.containerAddrs
	}
	res := st.sample(ctx, h, in)
	if in.DNS {
		res.DNS, res.Names, res.DNSDropped = st.dnsNames(in.IntervalSeconds, openDNSCapture)
	} else {
		st.stopDNS()
	}
	return res
}

func emptyTraffic(state, msg string) agentprotocol.TrafficSample {
	return agentprotocol.TrafficSample{State: state, Message: msg, Flows: []agentprotocol.TrafficFlow{}, Names: []agentprotocol.TrafficName{}, CheckedAt: time.Now().UTC()}
}

// conntrackTable reads /proc/net/nf_conntrack, else runs conntrack -L.
func (c *Client) conntrackTable(ctx context.Context) (string, string, error) {
	if f, err := os.Open(c.proc("net", "nf_conntrack")); err == nil {
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, trafficConntrackRead))
		return string(b), "procfs", err
	}
	root := c.config.HostRoot
	if !hostBinary(root, trafficCommand[0]) {
		return "", "", errors.New("Connection tracking cannot be read: /proc/net/nf_conntrack is missing and the conntrack tool is not installed")
	}
	argv := trafficCommand
	if root != "/" {
		argv = append([]string{"chroot", root}, argv...)
	}
	start := c.osCommand
	if start == nil {
		start = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := start(ctx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	cmd.Env = append(base, "LANG=C", "LC_ALL=C")
	out := &capped{max: trafficConntrackRead}
	cmd.Stdout = out
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil && !out.cut {
		return "", "conntrack", errors.New("conntrack -L failed: " + firstLine(err.Error()))
	}
	return out.buf.String(), "conntrack", nil
}

// localAddrs are the addresses of the agent's network namespace, the
// host's when it shares it.
func localAddrs() map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out[p.Addr().Unmap()] = true
		}
	}
	return out
}

// containerAddrs lists running containers' addresses and IDs by name,
// labelled by Compose project and service when Compose made them.
func (c *Client) containerAddrs(ctx context.Context) (map[netip.Addr]string, map[string]string) {
	addrs, ids := map[netip.Addr]string{}, map[string]string{}
	var list []struct {
		ID              string `json:"Id"`
		Names           []string
		Labels          map[string]string
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress         string
				GlobalIPv6Address string
			}
		}
	}
	if err := c.dockerJSON(ctx, "GET", "/containers/json", nil, &list); err != nil {
		return addrs, ids
	}
	for _, ct := range list {
		name := containerLabel(ct.Names, ct.Labels)
		ids[ct.ID] = name
		for _, n := range ct.NetworkSettings.Networks {
			for _, s := range []string{n.IPAddress, n.GlobalIPv6Address} {
				if a, err := netip.ParseAddr(s); err == nil {
					addrs[a.Unmap()] = name
				}
			}
		}
	}
	return addrs, ids
}

// containerLabel names a container by its Compose project and service
// labels ("shop/web"), else by its name.
func containerLabel(names []string, labels map[string]string) string {
	if p, s := labels["com.docker.compose.project"], labels["com.docker.compose.service"]; p != "" && s != "" {
		return p + "/" + s
	}
	if len(names) > 0 {
		return strings.TrimPrefix(names[0], "/")
	}
	return ""
}

// socketOwners maps the host's sockets to the processes that hold them. The
// process table is walked at most every trafficProcRescan, and stops at
// the deadline; sockets owned by processes not looked at stay unnamed.
func (s *trafficState) socketOwners(proc func(...string) string, deadline, now time.Time) (map[string]sockOwner, bool) {
	var socks []sockEntry
	read := false
	for _, file := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, err := os.ReadFile(proc("net", file))
		if err != nil {
			continue
		}
		read = true
		socks = append(socks, parseSocketTable(string(b), strings.TrimSuffix(file, "6"))...)
	}
	if !read {
		return nil, false
	}
	s.mu.Lock()
	cache, scanned := s.owner, s.scan
	s.mu.Unlock()
	missing := cache == nil
	for _, sk := range socks {
		if _, ok := cache[sk.Inode]; !ok {
			missing = true
			break
		}
	}
	if missing && now.Sub(scanned) >= trafficProcRescan {
		cache = scanOwners(proc, deadline)
		s.mu.Lock()
		s.owner, s.scan = cache, now
		s.mu.Unlock()
	}
	out := map[string]sockOwner{}
	for _, sk := range socks {
		o, ok := cache[sk.Inode]
		if !ok {
			continue
		}
		if sk.listening() {
			out[listenKey(sk.Proto, sk.LPort)] = o
		} else {
			out[connKey(sk.Proto, sk.Local, sk.LPort, sk.Remote, sk.RPort)] = o
		}
	}
	return out, true
}

// scanOwners walks /proc/<pid>/fd for socket inodes, within the caps.
func scanOwners(proc func(...string) string, deadline time.Time) map[string]sockOwner {
	out := map[string]sockOwner{}
	entries, err := os.ReadDir(proc())
	if err != nil {
		return out
	}
	procs := 0
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		procs++
		if procs > trafficMaxProcs || time.Now().After(deadline) || len(out) >= trafficInodeCache {
			break
		}
		fds, err := os.ReadDir(proc(e.Name(), "fd"))
		if err != nil {
			continue
		}
		var o *sockOwner
		for i, fd := range fds {
			if i >= trafficMaxFds {
				break
			}
			target, err := os.Readlink(proc(e.Name(), "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(target, "socket:[") {
				continue
			}
			if o == nil {
				comm, _ := os.ReadFile(proc(e.Name(), "comm"))
				cg, _ := os.ReadFile(proc(e.Name(), "cgroup"))
				o = &sockOwner{Process: strings.TrimSpace(string(comm)), ContainerID: containerOfCgroup(string(cg))}
			}
			out[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")] = *o
		}
	}
	return out
}

// flowKey groups connections into one flow record.
type flowKey struct {
	dir, proto, remote string
	port               int
	process, container string
}

// sample reads the connection table and returns what changed since the
// previous sample, aggregated into flow records for the current minute.
func (s *trafficState) sample(ctx context.Context, h trafficSources, in agentprotocol.TrafficRequest) agentprotocol.TrafficSample {
	start := h.now()
	cpu0 := time.Duration(0)
	if h.cpu != nil {
		cpu0 = h.cpu()
	}
	s.mu.Lock()
	if !s.last.IsZero() && start.Sub(s.last) < agentprotocol.TrafficMinInterval {
		s.mu.Unlock()
		return emptyTraffic(agentprotocol.TrafficTooSoon, "Sampled less than "+strconv.Itoa(int(agentprotocol.TrafficMinInterval/time.Second))+" seconds ago")
	}
	s.last = start
	prev := s.prev
	s.mu.Unlock()
	deadline := start.Add(agentprotocol.TrafficBudget)
	maxRows := in.MaxRows
	if maxRows <= 0 || maxRows > agentprotocol.MaxTrafficRows {
		maxRows = agentprotocol.MaxTrafficRows
	}
	res := emptyTraffic(agentprotocol.TrafficOK, "")
	text, source, err := h.conntrack(ctx)
	if err != nil && text == "" {
		res = emptyTraffic(agentprotocol.TrafficUnavailable, err.Error())
		res.TookMillis = h.now().Sub(start).Milliseconds()
		return res
	}
	res.Conntrack = source
	var owners map[string]sockOwner
	if h.sockets != nil {
		owners, res.Sockets = h.sockets(deadline)
	}
	local := map[netip.Addr]bool{}
	if h.local != nil {
		local = h.local()
	}
	ctAddrs, ctIDs := map[netip.Addr]string{}, map[string]string{}
	if h.containers != nil {
		ctAddrs, ctIDs = h.containers(ctx)
	}
	isLocal := func(a netip.Addr) bool { return local[a] || ctAddrs[a] != "" }
	ownerName := func(o sockOwner) (string, string) {
		return o.Process, ctIDs[o.ContainerID]
	}
	baseline := prev == nil
	res.Baseline = baseline
	next := make(map[string]ctCounters, len(prev))
	minute := start.UTC().Truncate(time.Minute)
	flows := map[flowKey]*agentprotocol.TrafficFlow{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	lines := 0
	for sc.Scan() {
		lines++
		if lines%1024 == 0 && h.now().After(deadline) {
			res.Truncated = true
			break
		}
		e, ok := parseConntrackLine(sc.Text())
		if !ok || e.Src.IsLoopback() || e.Dst.IsLoopback() {
			continue
		}
		res.Connections++
		if e.Accounting {
			res.Accounting = true
		}
		k := e.key()
		cur := ctCounters{e.Packets, e.Bytes, e.RPackets, e.RBytes}
		old, seen := prev[k]
		if len(next) >= agentprotocol.MaxTrafficTracked {
			res.Untracked++
			continue
		}
		next[k] = cur
		if baseline {
			continue
		}
		d := cur
		if seen {
			d = ctCounters{cur.packets - old.packets, cur.bytes - old.bytes, cur.rpackets - old.rpackets, cur.rbytes - old.rbytes}
			if d.packets < 0 || d.bytes < 0 || d.rpackets < 0 || d.rbytes < 0 {
				// The kernel reused the tuple: a new connection.
				d, seen = cur, false
			}
		}
		if seen && d == (ctCounters{}) {
			continue
		}
		fk := flowKey{proto: e.Proto}
		var sent, recv, psent, precv int64
		var owner sockOwner
		switch {
		case isLocal(e.Src) && isLocal(e.Dst):
			fk.dir, fk.remote, fk.port = agentprotocol.FlowLocal, e.Dst.String(), e.Dport
			fk.container = ctAddrs[e.Src]
			sent, recv, psent, precv = d.bytes, d.rbytes, d.packets, d.rpackets
			owner = owners[connKey(e.Proto, e.Src, e.Sport, e.Dst, e.Dport)]
		case isLocal(e.Src):
			fk.dir, fk.remote, fk.port = agentprotocol.FlowOut, e.Dst.String(), e.Dport
			fk.container = ctAddrs[e.Src]
			sent, recv, psent, precv = d.bytes, d.rbytes, d.packets, d.rpackets
			owner = owners[connKey(e.Proto, e.Src, e.Sport, e.Dst, e.Dport)]
		case isLocal(e.Dst):
			fk.dir, fk.remote, fk.port = agentprotocol.FlowIn, e.Src.String(), e.Dport
			// A published port is translated to the container's address.
			fk.container = ctAddrs[e.RSrc]
			if fk.container == "" {
				fk.container = ctAddrs[e.Dst]
			}
			sent, recv, psent, precv = d.rbytes, d.bytes, d.rpackets, d.packets
			if fk.container == "" {
				owner = owners[listenKey(e.Proto, e.Dport)]
			}
		default:
			fk.dir, fk.remote, fk.port = agentprotocol.FlowForward, e.Dst.String(), e.Dport
			sent, recv, psent, precv = d.bytes, d.rbytes, d.packets, d.rpackets
		}
		if e.Proto != "tcp" && e.Proto != "udp" && e.Proto != "sctp" && e.Proto != "dccp" && e.Proto != "udplite" {
			fk.port = 0
		}
		fk.process, _ = ownerName(owner)
		if _, cn := ownerName(owner); cn != "" && fk.container == "" {
			fk.container = cn
		}
		f := flows[fk]
		if f == nil {
			f = &agentprotocol.TrafficFlow{Minute: minute, Direction: fk.dir, Proto: fk.proto, Remote: fk.remote, Port: fk.port, Process: fk.process, Container: fk.container}
			flows[fk] = f
		}
		f.BytesIn += recv
		f.BytesOut += sent
		f.PacketsIn += precv
		f.PacketsOut += psent
		if !seen {
			f.Connections++
		}
	}
	if len(text) >= trafficConntrackRead {
		res.Truncated = true
	}
	list := make([]agentprotocol.TrafficFlow, 0, len(flows))
	for _, f := range flows {
		list = append(list, *f)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].BytesIn+list[i].BytesOut, list[j].BytesIn+list[j].BytesOut
		if a != b {
			return a > b
		}
		if list[i].Connections != list[j].Connections {
			return list[i].Connections > list[j].Connections
		}
		return list[i].Remote < list[j].Remote
	})
	if len(list) > maxRows {
		for _, f := range list[maxRows:] {
			res.Dropped++
			res.DroppedBytes += f.BytesIn + f.BytesOut
		}
		list = list[:maxRows]
	}
	res.Flows = list
	s.mu.Lock()
	s.prev = next
	mem := int64(len(next)) * 160
	mem += int64(len(s.owner)) * 64
	s.mu.Unlock()
	res.MemoryBytes = mem
	res.CheckedAt = h.now().UTC()
	res.TookMillis = h.now().Sub(start).Milliseconds()
	if h.cpu != nil {
		res.CPUMillis = (h.cpu() - cpu0).Milliseconds()
	}
	return res
}
