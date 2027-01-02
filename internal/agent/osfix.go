package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
	"wemanageit/internal/winps"
)

// limited keeps up to its limit of what is written, and drops the rest.
type limited struct {
	buf   bytes.Buffer
	limit int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.limit - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// hostRun runs a command on the host, through chroot when the host root is
// mounted elsewhere, and returns what it printed (up to 4 MiB) and its exit
// status.
func (c *Client) hostRun(ctx context.Context, timeout time.Duration, args ...string) (string, int, error) {
	if c.config.HostRoot != "/" {
		args = append([]string{"chroot", c.config.HostRoot}, args...)
	}
	run := c.osCommand
	if run == nil {
		if winps.UnderTest() {
			return "", 0, winps.ErrTest
		}
		run = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := run(ctx, args[0], args[1:]...)
	platform.IsolateCommand(cmd)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "SYSTEMD_IGNORE_CHROOT=1")
	out := &limited{limit: 4 << 20}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out.buf.String(), exit.ExitCode(), nil
	}
	if err != nil {
		return out.buf.String(), -1, err
	}
	return out.buf.String(), 0, nil
}

// refreshCommand updates a package manager's metadata.
func refreshCommand(manager string) []string {
	switch manager {
	case "apt":
		return []string{"apt-get", "update"}
	case "dnf":
		return []string{"dnf", "-q", "makecache"}
	case "apk":
		return []string{"apk", "update"}
	case "zypper":
		return []string{"zypper", "--non-interactive", "refresh"}
	}
	return nil
}

var (
	aptVersionLine = regexp.MustCompile(`^\s+(\*\*\* )?(\S+) -?\d+$`)
	fieldLine      = regexp.MustCompile(`^([A-Za-z ]+?)\s*:\s*(.*)$`)
)

// queryCandidates asks the package manager which version of each package
// it would install, and from where: name → [candidate, repository]; and,
// where the manager says (apt), the version installed now.
func (c *Client) queryCandidates(ctx context.Context, manager string, names []string) (map[string][2]string, map[string]string, string, error) {
	out, installed := map[string][2]string{}, map[string]string{}
	var args []string
	switch manager {
	case "apt":
		args = append([]string{"apt-cache", "policy"}, names...)
	case "dnf":
		args = append([]string{"dnf", "-q", "--cacheonly", "repoquery", "--latest-limit=1", "--qf", "%{name}|%{evr}|%{repoid}"}, names...)
	case "apk":
		args = append([]string{"apk", "policy"}, names...)
	case "zypper":
		args = append([]string{"zypper", "--non-interactive", "--no-refresh", "info"}, names...)
	case "pacman":
		args = append([]string{"pacman", "-Si"}, names...)
	default:
		return nil, nil, "", errors.New("not supported")
	}
	text, exit, err := c.hostRun(ctx, 3*time.Minute, args...)
	command := strings.Join(args[:min(len(args), 4)], " ")
	if err != nil {
		return nil, nil, command, err
	}
	// pacman -Si exits 1 when a package is not in the repositories.
	if exit != 0 && manager != "pacman" && manager != "zypper" {
		return nil, nil, command, fmt.Errorf("%s exited with status %d", args[0], exit)
	}
	switch manager {
	case "apt":
		// apt-cache policy: a block per package, its candidate, then the
		// version table with the sources of each version.
		var name, candidate string
		sources := false
		for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
			trimmed := strings.TrimSpace(line)
			if m := aptVersionLine.FindStringSubmatch(line); m != nil {
				sources = candidate != "" && m[2] == candidate
				continue
			}
			switch {
			case !strings.HasPrefix(line, " ") && strings.HasSuffix(line, ":"):
				name, candidate, sources = strings.TrimSuffix(line, ":"), "", false
			case strings.HasPrefix(trimmed, "Installed:"):
				if v := strings.TrimSpace(strings.TrimPrefix(trimmed, "Installed:")); v != "(none)" {
					installed[name] = v
				}
			case strings.HasPrefix(trimmed, "Candidate:"):
				if candidate = strings.TrimSpace(strings.TrimPrefix(trimmed, "Candidate:")); candidate == "(none)" {
					candidate = ""
				} else {
					out[name] = [2]string{candidate, ""}
				}
			case sources:
				if f := strings.Fields(line); len(f) >= 3 && strings.Contains(f[1], "://") {
					out[name] = [2]string{candidate, f[2]}
					sources = false
				}
			}
		}
	case "dnf":
		for _, line := range strings.Split(text, "\n") {
			if f := strings.Split(strings.TrimSpace(line), "|"); len(f) == 3 {
				out[f[0]] = [2]string{strings.TrimPrefix(f[1], "0:"), f[2]}
			}
		}
	case "apk":
		var name string
		versions := map[string][][2]string{}
		version := ""
		for _, line := range strings.Split(text, "\n") {
			trimmed := strings.TrimSpace(line)
			switch {
			case strings.HasSuffix(line, " policy:"):
				name = strings.TrimSuffix(line, " policy:")
			case strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "    ") && strings.HasSuffix(trimmed, ":"):
				version = strings.TrimSuffix(trimmed, ":")
				versions[name] = append(versions[name], [2]string{version, ""})
			case strings.HasPrefix(line, "    ") && name != "" && len(versions[name]) > 0 && trimmed != "lib/apk/db/installed":
				versions[name][len(versions[name])-1][1] = trimmed
			}
		}
		for n, list := range versions {
			best := list[0]
			for _, v := range list[1:] {
				if cmp, _ := c.compareVersions(ctx, "apk", v[0], best[0]); cmp == "gt" {
					best = v
				}
			}
			out[n] = best
		}
	case "zypper", "pacman":
		var name, version, repo string
		flush := func() {
			if name != "" && version != "" {
				out[name] = [2]string{version, repo}
			}
			name, version, repo = "", "", ""
		}
		for _, line := range strings.Split(text, "\n") {
			m := fieldLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
			if m == nil {
				if strings.HasPrefix(line, "Information for package") || strings.TrimSpace(line) == "" && manager == "pacman" {
					flush()
				}
				continue
			}
			switch m[1] {
			case "Name":
				if name != "" && manager == "pacman" {
					flush()
				}
				name = m[2]
			case "Version":
				version = m[2]
			case "Repository":
				repo = m[2]
			}
		}
		flush()
	}
	return out, installed, command, nil
}

// compareVersions compares two versions with the distribution's own rules
// (epochs, tildes, backports): "gt", "eq" or "lt", with the evidence.
func (c *Client) compareVersions(ctx context.Context, manager, a, b string) (string, string) {
	if !agentprotocol.PackageVersion.MatchString(a) || !agentprotocol.PackageVersion.MatchString(b) {
		return "", "not a version"
	}
	var args []string
	switch manager {
	case "apt":
		text, exit, err := c.hostRun(ctx, 30*time.Second, "dpkg", "--compare-versions", a, "gt", b)
		if err != nil || (exit != 0 && exit != 1) {
			return "", strings.TrimSpace(text)
		}
		if exit == 0 {
			return "gt", "dpkg --compare-versions " + a + " gt " + b
		}
		if _, exit, err = c.hostRun(ctx, 30*time.Second, "dpkg", "--compare-versions", a, "eq", b); err == nil && exit == 0 {
			return "eq", "dpkg --compare-versions " + a + " eq " + b
		}
		return "lt", "dpkg --compare-versions " + a + " lt " + b
	case "dnf", "zypper":
		args = []string{"rpm", "--eval", `%{lua:print(rpm.vercmp("` + a + `","` + b + `"))}`}
	case "apk":
		args = []string{"apk", "version", "-t", a, b}
	case "pacman":
		args = []string{"vercmp", a, b}
	default:
		return "", "not supported"
	}
	text, exit, err := c.hostRun(ctx, 30*time.Second, args...)
	if err != nil || exit != 0 {
		return "", strings.TrimSpace(text)
	}
	result := strings.TrimSpace(text)
	evidence := strings.Join(args[:len(args)-2], " ") + " " + a + " " + b + ": " + result
	if manager == "dnf" || manager == "zypper" {
		evidence = "rpm.vercmp(" + a + ", " + b + ") = " + result
	}
	switch result {
	case "1", ">":
		return "gt", evidence
	case "0", "=":
		return "eq", evidence
	case "-1", "<":
		return "lt", evidence
	}
	return "", evidence
}

// osCandidates says, for each package, which version the host's package
// manager would install from its configured repositories, and whether it
// reaches the advisory's fixed version, compared by the distribution's
// own rules. It changes nothing unless Refresh asks to update metadata.
func (c *Client) osCandidates(ctx context.Context, task agentprotocol.Task) agentprotocol.OSCandidates {
	res := agentprotocol.OSCandidates{Candidates: []agentprotocol.PackageCandidate{}}
	if c.config.HostRoot == "" {
		res.Error = "Host access is not enabled on this server. Restart the agent with -host-root"
		return res
	}
	var in agentprotocol.OSCandidatesRequest
	if json.Unmarshal(task.Body, &in) != nil || len(in.Packages) == 0 || len(in.Packages) > 500 {
		res.Error = "Invalid package query"
		return res
	}
	for _, p := range in.Packages {
		if !agentprotocol.PackageName.MatchString(p.Name) || (p.Installed != "" && !agentprotocol.PackageVersion.MatchString(p.Installed)) || (p.Fixed != "" && !agentprotocol.PackageVersion.MatchString(p.Fixed)) {
			res.Error = fmt.Sprintf("%q is not a package and version", p.Name)
			return res
		}
	}
	release := osRelease(c.config.HostRoot)
	res.Distribution, res.Family = release["PRETTY_NAME"], release["ID"]
	res.Manager = packageManager(release)
	if res.Manager == "" {
		res.Error = fmt.Sprintf("Checking packages on %s is not supported", firstNonEmpty(res.Distribution, "this system"))
		return res
	}
	if in.Refresh {
		if !c.config.OSUpdates {
			res.Error = "Refreshing package metadata needs -os-updates"
			return res
		}
		if args := refreshCommand(res.Manager); args != nil {
			text, exit, err := c.hostRun(ctx, 10*time.Minute, args...)
			res.Repositories = repositoryProblems(res.Manager, text, c.config.HostRoot)
			if err != nil || exit != 0 {
				first := ""
				for _, p := range res.Repositories {
					if p.Error {
						first = p.Message
						break
					}
				}
				res.Error = fmt.Sprintf("%s failed: %s", strings.Join(args, " "), strings.TrimSpace(firstNonEmpty(errString(err), first, lastLine(text))))
				return res
			}
			res.Refreshed = true
		}
	}
	if _, metadata := checkCommand(res.Manager); metadata != nil {
		for _, m := range metadata {
			if t := newestTime(filepath.Join(c.config.HostRoot, filepath.FromSlash(m))); t != nil {
				res.MetadataAt = t
				break
			}
		}
	}
	names := []string{}
	for _, p := range in.Packages {
		names = append(names, p.Name)
	}
	found, installed, command, err := c.queryCandidates(ctx, res.Manager, names)
	res.Command = command
	if err != nil {
		res.Error = err.Error()
		return res
	}
	for _, p := range in.Packages {
		pc := agentprotocol.PackageCandidate{Name: p.Name, Installed: p.Installed, Fixed: p.Fixed, Current: installed[p.Name]}
		if f, ok := found[p.Name]; ok {
			pc.Candidate, pc.Repository = f[0], f[1]
			pc.Security = strings.Contains(strings.ToLower(f[1]), "security")
		}
		if pc.Candidate == "" {
			pc.Evidence = "The configured repositories do not have " + p.Name
			res.Candidates = append(res.Candidates, pc)
			continue
		}
		// Newer than what is installed now, when the manager says.
		if base := firstNonEmpty(pc.Current, p.Installed); base != "" {
			cmp, _ := c.compareVersions(ctx, res.Manager, pc.Candidate, base)
			pc.Newer = cmp == "gt"
		}
		if p.Fixed != "" {
			cmp, evidence := c.compareVersions(ctx, res.Manager, pc.Candidate, p.Fixed)
			switch cmp {
			case "gt", "eq":
				pc.Compare = "ge"
			case "lt":
				pc.Compare = "lt"
			}
			pc.Evidence = evidence
		}
		res.Candidates = append(res.Candidates, pc)
	}
	return res
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// ownedFiles lists the files packages installed, for os-processes.
func (c *Client) ownedFiles(ctx context.Context, manager string, packages []string) (map[string]bool, error) {
	var args []string
	switch manager {
	case "apt":
		args = append([]string{"dpkg", "-L"}, packages...)
	case "dnf", "zypper":
		args = append([]string{"rpm", "-ql"}, packages...)
	case "apk":
		args = append([]string{"apk", "info", "-L"}, packages...)
	case "pacman":
		args = append([]string{"pacman", "-Qlq"}, packages...)
	default:
		return nil, errors.New("not supported")
	}
	text, _, err := c.hostRun(ctx, time.Minute, args...)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "/") {
			line = "/" + line // apk lists paths without the leading slash
		}
		files[usrMerged(line)] = true
	}
	return files, nil
}

// usrMerged maps /lib/x and /usr/lib/x to the same path, as merged-/usr
// systems run one and packages list the other.
func usrMerged(p string) string {
	return strings.TrimPrefix(p, "/usr")
}

var (
	unitCgroup      = regexp.MustCompile(`/([A-Za-z0-9@._:-]+\.service)$`)
	containerCgroup = regexp.MustCompile(`(?:docker[-/]|libpod-|containerd[-/]|cri-containerd-)([0-9a-f]{64})(?:\.scope)?$`)
)

// mappedFile is the file a maps line maps, if any.
func mappedFile(line string) (string, bool) {
	f := strings.Fields(line)
	if len(f) < 6 || !strings.HasPrefix(f[5], "/") {
		return "", false
	}
	return strings.TrimSuffix(strings.Join(f[5:], " "), " (deleted)"), true
}

// staleMapping is a mapped file that was deleted or replaced on disk.
func (c *Client) staleMapping(line string) (string, bool) {
	f := strings.Fields(line)
	if len(f) < 6 {
		return "", false
	}
	path := strings.Join(f[5:], " ")
	deleted := strings.HasSuffix(path, " (deleted)")
	path = strings.TrimSuffix(path, " (deleted)")
	if !strings.HasPrefix(path, "/") {
		return "", false
	}
	for _, skip := range []string{"/dev/", "/memfd:", "/tmp/", "/run/", "/var/tmp/", "/proc/", "/sys/", "/SYSV"} {
		if strings.HasPrefix(path, skip) {
			return "", false
		}
	}
	if deleted {
		return path, true
	}
	inode, err := strconv.ParseUint(f[4], 10, 64)
	if err != nil || inode == 0 {
		return "", false
	}
	info, err := os.Stat(filepath.Join(c.config.HostRoot, path))
	if err != nil {
		return path, true
	}
	if ino, ok := fileInode(info); ok && ino != inode {
		return path, true
	}
	return "", false
}

// osProcesses finds processes that still map files replaced on disk, such
// as a library an upgrade replaced, and groups them by systemd unit and
// container, like needrestart. With packages, only their files count. It
// also says whether the server needs a restart: when the kernel or core
// libraries changed, or PID 1 or the D-Bus daemon run old copies.
func (c *Client) osProcesses(ctx context.Context, task agentprotocol.Task) agentprotocol.OSProcesses {
	res := agentprotocol.OSProcesses{Units: []agentprotocol.StaleUnit{}, Containers: []agentprotocol.StaleContainer{}, Other: []agentprotocol.StaleProcess{}, RebootReasons: []string{}}
	if c.config.HostRoot == "" {
		res.Error = "Host access is not enabled on this server. Restart the agent with -host-root"
		return res
	}
	var in agentprotocol.OSProcessesRequest
	if len(task.Body) > 0 && json.Unmarshal(task.Body, &in) != nil || len(in.Packages) > 500 {
		res.Error = "Invalid process query"
		return res
	}
	var owned map[string]bool
	if len(in.Packages) > 0 {
		for _, p := range in.Packages {
			if !agentprotocol.PackageName.MatchString(p) {
				res.Error = fmt.Sprintf("%q is not a package name", p)
				return res
			}
		}
		files, err := c.ownedFiles(ctx, packageManager(osRelease(c.config.HostRoot)), in.Packages)
		if err != nil {
			res.Error = "Could not list the packages' files: " + err.Error()
			return res
		}
		owned = files
	}
	proc := filepath.Join(c.procRoot, "proc")
	entries, err := os.ReadDir(proc)
	if err != nil {
		res.Error = "Could not read processes: " + err.Error()
		return res
	}
	if b, err := os.ReadFile(filepath.Join(proc, "sys", "kernel", "osrelease")); err == nil {
		res.Kernel = strings.TrimSpace(string(b))
	}
	units := map[string]*agentprotocol.StaleUnit{}
	containers := map[string]*agentprotocol.StaleContainer{}
	core := map[string]bool{}
	libraryUnits := map[string]map[string]bool{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if pid == 1 {
			res.Visible = true
		}
		f, err := os.Open(filepath.Join(proc, e.Name(), "maps"))
		if err != nil {
			continue
		}
		stale := []string{}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64<<10), 1<<20)
		for scanner.Scan() {
			path, ok := c.staleMapping(scanner.Text())
			if in.Using {
				path, ok = mappedFile(scanner.Text())
			}
			if !ok || (owned != nil && !owned[usrMerged(path)]) || containsString(stale, path) {
				continue
			}
			stale = append(stale, path)
		}
		f.Close()
		if len(stale) == 0 {
			continue
		}
		comm, _ := os.ReadFile(filepath.Join(proc, e.Name(), "comm"))
		command := strings.TrimSpace(string(comm))
		cgroup, _ := os.ReadFile(filepath.Join(proc, e.Name(), "cgroup"))
		unit, container := "", ""
		for _, line := range strings.Split(string(cgroup), "\n") {
			p := line[strings.LastIndex(line, ":")+1:]
			if m := containerCgroup.FindStringSubmatch(p); m != nil {
				container = m[1]
			} else if m := unitCgroup.FindStringSubmatch(p); m != nil && !strings.Contains(p, "/user.slice/") {
				unit = m[1]
			}
		}
		if pid == 1 {
			core["systemd (PID 1)"] = true
		}
		if command == "dbus-daemon" || command == "dbus-broker" {
			core[command] = true
		}
		for _, path := range stale {
			if lib := filepath.Base(path); strings.HasPrefix(lib, "libc.so") || strings.HasPrefix(lib, "libsystemd.so") || strings.HasPrefix(lib, "libssl.so") || strings.HasPrefix(lib, "libcrypto.so") {
				if libraryUnits[lib] == nil {
					libraryUnits[lib] = map[string]bool{}
				}
				libraryUnits[lib][unit+container+strconv.Itoa(pid)] = true
			}
		}
		switch {
		case container != "":
			if containers[container] == nil {
				containers[container] = &agentprotocol.StaleContainer{ID: container}
			}
			containers[container].Files = mergeFiles(containers[container].Files, stale)
		case unit != "" && pid != 1:
			if units[unit] == nil {
				units[unit] = &agentprotocol.StaleUnit{Unit: unit}
			}
			units[unit].PIDs = append(units[unit].PIDs, pid)
			units[unit].Files = mergeFiles(units[unit].Files, stale)
		case pid != 1:
			res.Other = append(res.Other, agentprotocol.StaleProcess{PID: pid, Command: command, Files: stale})
		}
	}
	for _, u := range units {
		res.Units = append(res.Units, *u)
	}
	sort.Slice(res.Units, func(i, j int) bool { return res.Units[i].Unit < res.Units[j].Unit })
	for _, c := range containers {
		res.Containers = append(res.Containers, *c)
	}
	sort.Slice(res.Containers, func(i, j int) bool { return res.Containers[i].ID < res.Containers[j].ID })
	if status, err := hostinfo.HostStatus(c.config.HostRoot, time.Now()); err == nil && status.RebootRequired {
		res.RebootRequired, res.RebootReasons = true, append(res.RebootReasons, status.RebootReasons...)
	}
	names := []string{}
	for n := range core {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		res.RebootRequired = true
		res.RebootReasons = append(res.RebootReasons, n+" runs replaced files")
	}
	for lib, users := range libraryUnits {
		if len(users) > 20 {
			res.RebootRequired = true
			res.RebootReasons = append(res.RebootReasons, fmt.Sprintf("%d processes run a replaced %s", len(users), lib))
		}
	}
	return res
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func mergeFiles(list, more []string) []string {
	for _, f := range more {
		if !containsString(list, f) {
			list = append(list, f)
		}
	}
	return list
}

// deniedUnits are never restarted by a remediation: they need a reboot,
// end sessions, or run the agent itself.
var deniedUnits = regexp.MustCompile(`^(systemd-.*|dbus.*|user@.*|init\.scope|getty@.*|serial-getty@.*|wemanageit-agent.*)$`)

// lastUnits restart after the others, one at a time: remote access and the
// container engine the agent may run in.
var lastUnits = regexp.MustCompile(`^(ssh|sshd|containerd|docker)\.(service|socket)$`)

// osRestart restarts systemd units that are running (try-restart) and
// says whether each is active afterwards.
func (c *Client) osRestart(ctx context.Context, task agentprotocol.Task, out io.Writer) (agentprotocol.OSRestart, error) {
	res := agentprotocol.OSRestart{Units: []agentprotocol.UnitRestart{}}
	if !c.config.OSUpdates || c.config.HostRoot == "" {
		return res, errors.New("Restarting services is not enabled on this server. Restart the agent with -host-root and -os-updates")
	}
	var in agentprotocol.OSRestartRequest
	if json.Unmarshal(task.Body, &in) != nil || len(in.Units) == 0 || len(in.Units) > 200 {
		return res, errors.New("Invalid restart")
	}
	for _, u := range in.Units {
		if !agentprotocol.UnitName.MatchString(u) || deniedUnits.MatchString(u) {
			return res, fmt.Errorf("%q is not a unit WeManageIt restarts", u)
		}
	}
	units := append([]string{}, in.Units...)
	sort.SliceStable(units, func(i, j int) bool { return !lastUnits.MatchString(units[i]) && lastUnits.MatchString(units[j]) })
	for _, u := range units {
		r := agentprotocol.UnitRestart{Unit: u}
		fmt.Fprintf(out, "$ systemctl try-restart %s\n", u)
		if text, exit, err := c.hostRun(ctx, 5*time.Minute, "systemctl", "try-restart", u); err != nil || exit != 0 {
			r.Error = strings.TrimSpace(firstNonEmpty(errString(err), lastLine(text), fmt.Sprintf("exited with status %d", exit)))
		}
		text, _, _ := c.hostRun(ctx, 30*time.Second, "systemctl", "is-active", u)
		r.Active = strings.TrimSpace(lastLine(text))
		fmt.Fprintf(out, "%s: %s\n", u, r.Active)
		res.Units = append(res.Units, r)
	}
	return res, nil
}
