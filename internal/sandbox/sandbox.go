// Package sandbox isolates script runs. A profile chooses a process
// sandbox (bubblewrap namespaces around a native process on Core or a
// worker, with Deno's own permissions) or a container sandbox (a hardened
// Docker container), and limits the network, the filesystem the script
// sees and its resources. Core and workers share it.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Profile configures a sandbox. The zero value is no sandbox.
type Profile struct {
	// Mode is "" (none), process or container.
	Mode string `json:"mode,omitempty"`
	// Network is full (the default), none, or allowlist: only Hosts.
	Network string   `json:"network,omitempty"`
	Hosts   []string `json:"hosts,omitempty"`
	// ReadPaths and WritePaths are host paths the script may also read,
	// or read and write, besides its own working directory.
	ReadPaths  []string `json:"readPaths,omitempty"`
	WritePaths []string `json:"writePaths,omitempty"`
	// MemoryMB, CPUs and Pids limit resources (0 is no limit).
	MemoryMB int     `json:"memoryMb,omitempty"`
	CPUs     float64 `json:"cpus,omitempty"`
	Pids     int     `json:"pids,omitempty"`
	// Container sandboxes: a read-only root filesystem, an OCI runtime
	// such as runsc (gVisor) or kata, and the user to run as.
	ReadOnlyRoot bool   `json:"readOnlyRoot,omitempty"`
	Runtime      string `json:"runtime,omitempty"`
	User         string `json:"user,omitempty"`
}

var (
	hostPattern    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*(:[0-9]{1,5})?$`)
	runtimePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	userPattern    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,31})?$`)
)

// Active reports whether the profile sandboxes anything.
func (p Profile) Active() bool { return p.Mode != "" }

// Normalize checks and tidies a profile.
func (p *Profile) Normalize() error {
	p.Mode, p.Network = strings.TrimSpace(p.Mode), strings.TrimSpace(p.Network)
	p.Runtime, p.User = strings.TrimSpace(p.Runtime), strings.TrimSpace(p.User)
	switch p.Mode {
	case "", "process", "container":
	default:
		return errors.New("Choose a process or container sandbox")
	}
	if p.Mode == "" {
		*p = Profile{}
		return nil
	}
	switch p.Network {
	case "", "full":
		p.Network, p.Hosts = "full", nil
	case "none":
		p.Hosts = nil
	case "allowlist":
		if len(p.Hosts) == 0 {
			return errors.New("List the hosts the script may reach")
		}
	default:
		return errors.New("Network access is full, none or an allowlist")
	}
	hosts := map[string]bool{}
	for _, h := range p.Hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if !hostPattern.MatchString(h) && net.ParseIP(strings.Trim(h, "[]")) == nil {
			return fmt.Errorf("%q is not a host name, address or host:port", h)
		}
		hosts[h] = true
	}
	p.Hosts = keys(hosts)
	var err error
	if p.ReadPaths, err = paths(p.ReadPaths); err != nil {
		return err
	}
	if p.WritePaths, err = paths(p.WritePaths); err != nil {
		return err
	}
	switch {
	case len(p.Hosts) > 50 || len(p.ReadPaths)+len(p.WritePaths) > 20:
		return errors.New("Use at most 50 hosts and 20 paths")
	case p.MemoryMB < 0 || p.MemoryMB > 1<<20:
		return errors.New("Memory is 0 (no limit) to 1,048,576 MB")
	case p.CPUs < 0 || p.CPUs > 256:
		return errors.New("CPUs are 0 (no limit) to 256")
	case p.Pids < 0 || p.Pids > 1<<16:
		return errors.New("Processes are 0 (no limit) to 65,536")
	case p.Runtime != "" && !runtimePattern.MatchString(p.Runtime):
		return errors.New("Name the container runtime, such as runsc")
	case p.User != "" && !userPattern.MatchString(p.User):
		return errors.New("The user is a name or ID, optionally with a group: 1000:1000")
	case p.Mode == "container" && p.Network == "allowlist":
		return errors.New("Container sandboxes allow all or no network; network allowlists need a process sandbox with Deno")
	}
	if p.Mode == "process" {
		p.ReadOnlyRoot, p.Runtime, p.User = false, "", ""
	}
	return nil
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// sensitive are host paths a sandbox never exposes: not the path itself,
// nothing under it, and no folder that contains it (binding /var would
// bring /var/run/postgresql along). Core adds its own data directory,
// master key and program folders with Protect.
var sensitive = []string{"/proc", "/sys", "/dev", "/boot", "/etc", "/root", "/run", "/var/run",
	"/var/lib/docker", "/var/lib/containerd", "/var/lib/postgresql", "/var/lib/wemanageit"}

var (
	protectMu sync.RWMutex
	protected []string
)

// Protect adds host paths no sandbox may expose, such as Core's data
// directory (it holds the master key and database snapshots). Relative
// paths are made absolute against the working directory.
func Protect(list ...string) {
	protectMu.Lock()
	defer protectMu.Unlock()
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			if abs, err := filepath.Abs(p); err == nil {
				p = filepath.ToSlash(abs)
			}
		}
		protected = append(protected, path.Clean(p))
		if real, err := filepath.EvalSymlinks(p); err == nil {
			protected = append(protected, path.Clean(filepath.ToSlash(real)))
		}
	}
}

// exposes reports whether exposing p would expose the protected path s:
// p is s, inside s, or a folder containing s.
func exposes(p, s string) bool {
	return p == s || strings.HasPrefix(p, s+"/") || p == "/" || strings.HasPrefix(s, p+"/")
}

// guarded returns the protected path p would expose, or "".
func guarded(p string) string {
	protectMu.RLock()
	defer protectMu.RUnlock()
	for _, list := range [][]string{sensitive, protected} {
		for _, s := range list {
			if exposes(p, s) {
				return s
			}
		}
	}
	return ""
}

func paths(list []string) ([]string, error) {
	seen := map[string]bool{}
	for _, p := range list {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		clean := path.Clean(p)
		if !strings.HasPrefix(p, "/") || clean != strings.TrimRight(p, "/") && clean != p {
			return nil, fmt.Errorf("%q: use absolute, clean paths such as /srv/data", p)
		}
		check := []string{clean}
		// A symbolic link is checked where it leads, too: bubblewrap binds
		// its target.
		if real, err := filepath.EvalSymlinks(clean); err == nil {
			check = append(check, path.Clean(filepath.ToSlash(real)))
		}
		for _, c := range check {
			if s := guarded(c); s != "" {
				return nil, fmt.Errorf("%s cannot be exposed to a sandbox: it is or contains %s, which holds Core's or the host's own secrets", clean, s)
			}
		}
		seen[clean] = true
	}
	return keys(seen), nil
}

// Describe is one line for a run's output.
func (p Profile) Describe() string {
	if !p.Active() {
		return "No sandbox."
	}
	parts := []string{p.Mode + " sandbox"}
	switch p.Network {
	case "none":
		parts = append(parts, "no network")
	case "allowlist":
		parts = append(parts, "network to "+strings.Join(p.Hosts, ", "))
	default:
		parts = append(parts, "full network")
	}
	if n := len(p.ReadPaths) + len(p.WritePaths); n > 0 {
		parts = append(parts, fmt.Sprintf("%d extra path(s)", n))
	}
	if p.MemoryMB > 0 {
		parts = append(parts, fmt.Sprintf("%d MB memory", p.MemoryMB))
	}
	if p.CPUs > 0 {
		parts = append(parts, strconv.FormatFloat(p.CPUs, 'f', -1, 64)+" CPUs")
	}
	if p.Pids > 0 {
		parts = append(parts, fmt.Sprintf("%d processes", p.Pids))
	}
	if p.Runtime != "" {
		parts = append(parts, "runtime "+p.Runtime)
	}
	return "Isolation: " + strings.Join(parts, ", ") + "."
}

// DenoFlags are Deno's permission flags for a run in dir: the environment
// variables the wrapper reads, the network the profile allows (plus the
// WeManageIt API host, so the client keeps working, unless the network is
// off), and the working directory with the profile's paths. The flags
// never let a run start subprocesses: --allow-run escapes Deno's
// permissions (a subprocess reads /proc and the host's files). Callers add
// RunFlag for unsandboxed runs by instance administrators only.
func DenoFlags(p Profile, dir, apiHost string, env string) []string {
	flags := []string{"--allow-env=" + env}
	if !p.Active() {
		return append(flags, "--allow-net", "--allow-read="+dir, "--allow-write="+dir)
	}
	switch p.Network {
	case "full":
		// Full network still never reaches cloud metadata services or
		// the loopback interface by address (Core's own listeners).
		flags = append(flags, "--allow-net", "--deny-net="+strings.Join(denied(apiHost), ","))
	case "allowlist":
		hosts := append([]string{}, p.Hosts...)
		if apiHost != "" {
			hosts = append(hosts, apiHost)
		}
		sort.Strings(hosts)
		flags = append(flags, "--allow-net="+strings.Join(hosts, ","))
	}
	read := append([]string{dir}, p.ReadPaths...)
	read = append(read, p.WritePaths...)
	write := append([]string{dir}, p.WritePaths...)
	flags = append(flags, "--allow-read="+strings.Join(read, ","), "--allow-write="+strings.Join(write, ","))
	if p.MemoryMB > 0 {
		flags = append(flags, fmt.Sprintf("--v8-flags=--max-old-space-size=%d", p.MemoryMB))
	}
	return flags
}

// deniedHosts are addresses a sandboxed Deno run with full network never
// reaches: cloud metadata services and loopback. Deno matches them by the
// name or address the script uses.
var deniedHosts = []string{"169.254.169.254", "169.254.170.2", "100.100.100.200", "[fd00:ec2::254]", "metadata.google.internal",
	"metadata.goog", "127.0.0.1", "localhost", "[::1]", "0.0.0.0"}

// denied is deniedHosts without the WeManageIt API's own host (Deno's
// deny list wins over its allow list, and the client must reach Core,
// which Core on the same host serves on loopback).
func denied(apiHost string) []string {
	host := apiHost
	if h, _, err := net.SplitHostPort(apiHost); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	loopback := host == "localhost" || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
	out := make([]string, 0, len(deniedHosts))
	for _, d := range deniedHosts {
		bare := strings.Trim(d, "[]")
		if bare == host || loopback && (bare == "localhost" || net.ParseIP(bare) != nil && net.ParseIP(bare).IsLoopback()) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// RunFlag lets a Deno run start subprocesses. Only unsandboxed runs by an
// instance administrator get it, unless the instance turns it off.
const RunFlag = "--allow-run"

// systemPaths are bound read-only into process sandboxes: programs,
// libraries, certificates and name resolution, not the rest of /etc.
var systemPaths = []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/etc/ssl", "/etc/ca-certificates", "/etc/pki",
	"/etc/resolv.conf", "/etc/hosts", "/etc/nsswitch.conf", "/etc/passwd", "/etc/group", "/etc/localtime", "/etc/alternatives", "/etc/ld.so.cache"}

// Available reports whether process sandboxes work here, and why not.
func Available() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("Process sandboxes need Linux; this host runs %s. Use a container sandbox, or run the Action on a Linux worker", runtime.GOOS)
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return errors.New("Process sandboxes need bubblewrap (bwrap); install it, for example apt install bubblewrap or apk add bubblewrap")
	}
	probeOnce.Do(func() { probeErr = probe(bwrap) })
	return probeErr
}

var (
	probeOnce sync.Once
	probeErr  error
)

// probe runs bubblewrap once with the namespaces Wrap asks for. Installed
// is not enough: a container's seccomp or AppArmor profile, masked /proc,
// or a host that forbids unprivileged user namespaces stops it.
func probe(bwrap string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bwrap, "--die-with-parent", "--new-session", "--unshare-user-try", "--unshare-pid", "--unshare-ipc", "--unshare-uts",
		"--unshare-cgroup-try", "--ro-bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--", bwrap, "--version")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	reason := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if reason == "" {
		reason = err.Error()
	}
	return fmt.Errorf("Process sandboxes need user namespaces, which bubblewrap cannot create here (%s). In a container, allow them as docs/security/04-release-integrity.md describes, or use a container sandbox", strings.TrimPrefix(reason, "bwrap: "))
}

// Wrap runs command inside a bubblewrap process sandbox: new user, PID,
// IPC, UTS and cgroup namespaces (and network, when the network is off),
// system directories read-only, a private /tmp, /proc and /dev, the working
// directory read-write and the profile's paths. extra are directories the
// runtime itself needs (its binary, a module cache), bound read-write when
// writable is set for them. With a memory limit, prlimit caps the address
// space of native programs that are not Deno.
func Wrap(p Profile, dir string, extra map[string]bool, command []string, addressLimit bool) []string {
	args := []string{"bwrap", "--die-with-parent", "--new-session", "--unshare-user-try", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup-try"}
	if p.Network == "none" {
		args = append(args, "--unshare-net")
	}
	for _, s := range systemPaths {
		args = append(args, "--ro-bind-try", s, s)
	}
	args = append(args, "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp")
	dirs := make([]string, 0, len(extra))
	for d := range extra {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		if extra[d] {
			args = append(args, "--bind-try", d, d)
		} else {
			args = append(args, "--ro-bind-try", d, d)
		}
	}
	for _, d := range p.ReadPaths {
		args = append(args, "--ro-bind", d, d)
	}
	for _, d := range p.WritePaths {
		args = append(args, "--bind", d, d)
	}
	args = append(args, "--bind", dir, dir, "--chdir", dir, "--")
	if addressLimit && p.MemoryMB > 0 {
		if _, err := exec.LookPath("prlimit"); err == nil {
			args = append(args, "prlimit", fmt.Sprintf("--as=%d", int64(p.MemoryMB)<<20), "--")
		}
	}
	return append(args, command...)
}

// Env is a sandboxed run's environment: nothing inherited but PATH and the
// locale, so host secrets in the environment stay out.
func Env(host []string, dir string, own []string) []string {
	out := []string{"HOME=" + dir, "TMPDIR=/tmp"}
	for _, e := range host {
		if strings.HasPrefix(e, "PATH=") || strings.HasPrefix(e, "LANG=") || strings.HasPrefix(e, "LC_ALL=") {
			out = append(out, e)
		}
	}
	return append(out, own...)
}

// HostConfig hardens a Docker container's HostConfig and config for a
// container sandbox: no capabilities, no privilege escalation, the network
// off when asked, resource limits, an OCI runtime, a read-only root with a
// private /tmp (work is then a fresh volume) and the profile's paths as
// bind mounts. mounts are the run's existing mounts.
func HostConfig(p Profile, config, host map[string]any, mounts []map[string]any, work string) {
	host["CapDrop"] = []string{"ALL"}
	host["SecurityOpt"] = []string{"no-new-privileges"}
	if p.Network == "none" {
		host["NetworkMode"] = "none"
	}
	if p.MemoryMB > 0 {
		host["Memory"] = int64(p.MemoryMB) << 20
		host["MemorySwap"] = int64(p.MemoryMB) << 20
	}
	if p.CPUs > 0 {
		host["NanoCpus"] = int64(p.CPUs * 1e9)
	}
	if p.Pids > 0 {
		host["PidsLimit"] = p.Pids
	}
	if p.Runtime != "" {
		host["Runtime"] = p.Runtime
	}
	if p.User != "" {
		config["User"] = p.User
	}
	if p.ReadOnlyRoot {
		host["ReadonlyRootfs"] = true
		host["Tmpfs"] = map[string]string{"/tmp": "rw,nosuid,nodev,size=512m"}
		mounts = append(mounts, map[string]any{"Type": "volume", "Target": work})
	}
	for _, d := range p.ReadPaths {
		mounts = append(mounts, map[string]any{"Type": "bind", "Source": d, "Target": d, "ReadOnly": true})
	}
	for _, d := range p.WritePaths {
		mounts = append(mounts, map[string]any{"Type": "bind", "Source": d, "Target": d})
	}
	host["Mounts"] = mounts
}
