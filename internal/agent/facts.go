package agent

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// Compliance facts: a fixed vocabulary of read-only facts, collected from
// allowlisted files, /proc and a few fixed commands. Core evaluates the
// checks; the agent never runs a policy or an arbitrary command for them.
// Secrets never leave the agent: password hashes are reduced to a state,
// SSH keys to fingerprints, configuration through the audit redaction.

// factFamilies is the vocabulary, in a stable order.
var factFamilies = []string{"os", "sysctl", "files", "sshd", "logindefs", "mounts", "modules", "units", "packages", "users", "groups", "sudoers", "ports", "firewall", "docker", "time", "keys", "audit"}

// factFiles are the only paths "files" reports on (stat only, never read).
var factFiles = []string{"/etc/passwd", "/etc/shadow", "/etc/group", "/etc/gshadow", "/etc/ssh/sshd_config", "/etc/crontab", "/etc/cron.d", "/etc/cron.daily",
	"/etc/cron.hourly", "/etc/cron.weekly", "/etc/cron.monthly", "/etc/sudoers", "/etc/docker/daemon.json", "/var/run/docker.sock", "/run/docker.sock",
	"/etc/default/docker", "/etc/hosts.allow", "/etc/hosts.deny", "/boot/grub/grub.cfg", "/boot/grub2/grub.cfg", "/etc/issue", "/etc/motd",
	"/sys/module/apparmor/parameters/enabled", "/sys/fs/selinux/enforce",
	// Configuration assessment (docs/ASSESSMENTS.md): stat only, so a host
	// private key is never opened.
	"/etc/sudoers.d", "/etc/ssh/ssh_host_rsa_key", "/etc/ssh/ssh_host_ecdsa_key", "/etc/ssh/ssh_host_ed25519_key", "/etc/cron.allow", "/etc/at.allow",
	"/etc/audit", "/etc/audit/auditd.conf", "/etc/audit/rules.d"}

// factSysctls are the kernel parameters "sysctl" reads.
var factSysctls = []string{"net.ipv4.ip_forward", "net.ipv6.conf.all.forwarding", "net.ipv4.conf.all.accept_redirects", "net.ipv4.conf.default.accept_redirects",
	"net.ipv4.conf.all.send_redirects", "net.ipv4.conf.all.accept_source_route", "net.ipv4.conf.all.rp_filter", "net.ipv4.conf.all.log_martians",
	"net.ipv4.icmp_echo_ignore_broadcasts", "net.ipv4.tcp_syncookies", "net.ipv6.conf.all.accept_ra", "net.ipv6.conf.all.accept_redirects",
	"kernel.randomize_va_space", "kernel.yama.ptrace_scope", "kernel.dmesg_restrict", "kernel.kptr_restrict", "fs.suid_dumpable", "fs.protected_hardlinks",
	"fs.protected_symlinks", "kernel.unprivileged_bpf_disabled", "net.core.bpf_jit_harden"}

// maxFacts caps the answer.
const maxFacts = 4 << 20

func (c *Client) host(parts ...string) string {
	root := c.config.HostRoot
	if root == "" {
		root = "/"
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

func (c *Client) proc(parts ...string) string {
	return filepath.Join(append([]string{c.procRoot, "proc"}, parts...)...)
}

// hostCommand runs a fixed command on the host (through chroot when the
// host root is not /) and returns its output.
func (c *Client) hostCommand(ctx context.Context, name string, args ...string) (string, error) {
	if c.config.HostRoot == "" {
		return "", errors.New("host access is not enabled; start the agent with -host-root")
	}
	argv := append([]string{name}, args...)
	if c.config.HostRoot != "/" {
		argv = append([]string{"chroot", c.config.HostRoot}, argv...)
	}
	run := c.osCommand
	if run == nil {
		run = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := run(ctx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	// Keep an environment the command runner set (tests).
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	cmd.Env = append(base, "LANG=C", "LC_ALL=C")
	var out tail
	cmd.Stdout = &out
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	return out.String(), err
}

func (c *Client) needHost() error {
	if c.config.HostRoot == "" {
		return errors.New("host access is not enabled; start the agent with -host-root")
	}
	return nil
}

// facts answers a "facts" task.
func (c *Client) facts(ctx context.Context, task agentprotocol.Task) agentprotocol.Facts {
	if c.windows() {
		return c.windowsFacts(ctx, task)
	}
	res := agentprotocol.Facts{Facts: map[string]any{}, Errors: map[string]string{}, AgentVersion: version.Version, Families: factFamilies}
	var in agentprotocol.FactsRequest
	if err := json.Unmarshal(task.Body, &in); err != nil {
		res.Errors["request"] = "invalid request"
		return res
	}
	for _, f := range in.Families {
		if !slices.Contains(factFamilies, f) {
			res.Errors[f] = "unknown fact family"
			continue
		}
		v, err := c.collect(ctx, f)
		if err != nil {
			res.Errors[f] = err.Error()
			continue
		}
		if f == "docker" {
			// Free-form configuration and labels; the other families are
			// allowlisted structured values.
			v = platform.Redact(v)
		}
		res.Facts[f] = v
	}
	if b, _ := json.Marshal(res.Facts); len(b) > maxFacts {
		res.Facts = map[string]any{}
		res.Errors["facts"] = "the facts are larger than 4 MiB"
	}
	return res
}

func (c *Client) collect(ctx context.Context, family string) (any, error) {
	switch family {
	case "os":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		rel := osRelease(c.config.HostRoot)
		kernel, _ := os.ReadFile(c.proc("sys", "kernel", "osrelease"))
		cmdline, _ := os.ReadFile(c.proc("cmdline"))
		return map[string]any{"id": rel["ID"], "version": rel["VERSION_ID"], "pretty": rel["PRETTY_NAME"], "idLike": rel["ID_LIKE"],
			"kernel": strings.TrimSpace(string(kernel)), "cmdline": strings.TrimSpace(strings.ReplaceAll(string(cmdline), "\x00", " "))}, nil
	case "sysctl":
		out := map[string]any{}
		for _, k := range factSysctls {
			if b, err := os.ReadFile(c.proc(append([]string{"sys"}, strings.Split(k, ".")...)...)); err == nil {
				out[k] = strings.TrimSpace(string(b))
			}
		}
		return out, nil
	case "files":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		out := map[string]any{}
		for _, p := range factFiles {
			out[p] = statFact(c.host(p))
		}
		return out, nil
	case "sshd":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		if _, err := os.Stat(c.host("usr/sbin/sshd")); err != nil {
			return map[string]any{}, nil
		}
		text, err := c.hostCommand(ctx, "/usr/sbin/sshd", "-T", "-C", "user=root,host=localhost,addr=127.0.0.1")
		if err != nil && text == "" {
			return nil, fmt.Errorf("sshd -T: %v", err)
		}
		return parseSSHD(text), nil
	case "logindefs":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		return parseKeyValues(c.host("etc/login.defs")), nil
	case "mounts":
		b, err := os.ReadFile(c.proc("1", "mountinfo"))
		if err != nil {
			b, err = os.ReadFile(c.proc("self", "mountinfo"))
		}
		if err != nil {
			return nil, err
		}
		return parseMountinfo(string(b)), nil
	case "modules":
		loaded := []any{}
		if b, err := os.ReadFile(c.proc("modules")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if f := strings.Fields(line); len(f) > 0 {
					loaded = append(loaded, f[0])
				}
			}
		}
		return map[string]any{"loaded": loaded}, nil
	case "units":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		enabled, active := []any{}, []any{}
		if text, err := c.hostCommand(ctx, "systemctl", "list-unit-files", "--state=enabled", "--no-legend", "--no-pager"); err == nil || text != "" {
			for _, line := range strings.Split(text, "\n") {
				if f := strings.Fields(line); len(f) > 0 {
					enabled = append(enabled, f[0])
				}
			}
		}
		if text, err := c.hostCommand(ctx, "systemctl", "list-units", "--state=active", "--no-legend", "--no-pager", "--plain"); err == nil || text != "" {
			for _, line := range strings.Split(text, "\n") {
				if f := strings.Fields(line); len(f) > 0 {
					active = append(active, f[0])
				}
			}
		}
		return map[string]any{"enabled": enabled, "active": active}, nil
	case "packages":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		return c.packageFacts(ctx)
	case "users":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		return c.userFacts()
	case "groups":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		out := map[string]any{}
		for _, line := range fileLines(c.host("etc/group")) {
			f := strings.Split(line, ":")
			if len(f) < 4 {
				continue
			}
			members := []any{}
			for _, m := range strings.Split(f[3], ",") {
				if m != "" {
					members = append(members, m)
				}
			}
			out[f[0]] = members
		}
		return out, nil
	case "sudoers":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		return c.sudoFacts(), nil
	case "ports":
		return c.portFacts(), nil
	case "firewall":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		return c.firewallFacts(ctx), nil
	case "docker":
		return c.dockerFacts(ctx)
	case "time":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		text, err := c.hostCommand(ctx, "timedatectl", "show", "-p", "NTPSynchronized", "-p", "NTP", "--value")
		if err != nil && text == "" {
			return map[string]any{}, nil
		}
		lines := strings.Fields(text)
		out := map[string]any{}
		if len(lines) >= 1 {
			out["ntp"] = lines[0] == "yes"
		}
		if len(lines) >= 2 {
			out["ntpSynchronized"] = lines[1] == "yes"
		}
		return out, nil
	case "keys":
		if err := c.needHost(); err != nil {
			return nil, err
		}
		return c.keyFacts(), nil
	case "audit":
		return c.auditFacts()
	}
	return nil, errors.New("unknown fact family")
}

func fileLines(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func statFact(path string) map[string]any {
	info, err := os.Lstat(path)
	if err != nil {
		return map[string]any{"exists": false}
	}
	uid, gid := owner(info)
	return map[string]any{"exists": true, "mode": fmt.Sprintf("%04o", uint32(info.Mode().Perm())), "uid": uid, "gid": gid,
		"dir": info.IsDir(), "size": info.Size()}
}

// parseSSHD reads `sshd -T` (lowercase keys; repeated keys become lists
// joined by commas).
func parseSSHD(text string) map[string]any {
	out := map[string]any{}
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || k == "" {
			continue
		}
		k = strings.ToLower(k)
		if prev, ok := out[k].(string); ok {
			out[k] = prev + "," + v
		} else {
			out[k] = v
		}
	}
	return out
}

func parseKeyValues(path string) map[string]any {
	out := map[string]any{}
	for _, line := range fileLines(path) {
		f := strings.Fields(line)
		if len(f) >= 2 {
			out[f[0]] = f[1]
		}
	}
	return out
}

// parseMountinfo maps mount points to their options.
func parseMountinfo(text string) map[string]any {
	out := map[string]any{}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		opts := []any{}
		for _, o := range strings.Split(f[5], ",") {
			opts = append(opts, o)
		}
		// Superblock options follow the " - " separator.
		for i, x := range f {
			if x == "-" && i+3 < len(f) {
				for _, o := range strings.Split(f[i+3], ",") {
					if !slices.Contains(opts, any(o)) {
						opts = append(opts, o)
					}
				}
			}
		}
		out[f[4]] = opts
	}
	return out
}

func (c *Client) packageFacts(ctx context.Context) (map[string]any, error) {
	out := map[string]any{}
	if b, err := os.ReadFile(c.host("var/lib/dpkg/status")); err == nil {
		var name, ver string
		installed := false
		flush := func() {
			if name != "" && installed {
				out[name] = ver
			}
			name, ver, installed = "", "", false
		}
		for _, line := range strings.Split(string(b), "\n") {
			switch {
			case line == "":
				flush()
			case strings.HasPrefix(line, "Package: "):
				name = strings.TrimPrefix(line, "Package: ")
			case strings.HasPrefix(line, "Version: "):
				ver = strings.TrimPrefix(line, "Version: ")
			case strings.HasPrefix(line, "Status: "):
				installed = strings.HasSuffix(line, " installed")
			}
		}
		flush()
		// dpkg status files without Status lines (tests, minimal images)
		// list installed packages only.
		if len(out) == 0 {
			for _, block := range strings.Split(string(b), "\n\n") {
				var n, v string
				for _, l := range strings.Split(block, "\n") {
					if s, ok := strings.CutPrefix(l, "Package: "); ok {
						n = s
					}
					if s, ok := strings.CutPrefix(l, "Version: "); ok {
						v = s
					}
				}
				if n != "" {
					out[n] = v
				}
			}
		}
		return out, nil
	}
	if b, err := os.ReadFile(c.host("lib/apk/db/installed")); err == nil {
		var name string
		for _, line := range strings.Split(string(b), "\n") {
			switch {
			case strings.HasPrefix(line, "P:"):
				name = line[2:]
			case strings.HasPrefix(line, "V:") && name != "":
				out[name] = line[2:]
			}
		}
		return out, nil
	}
	if _, err := os.Stat(c.host("var/lib/rpm")); err == nil {
		text, err := c.hostCommand(ctx, "rpm", "-qa", "--qf", "%{NAME} %{EPOCHNUM}:%{VERSION}-%{RELEASE}\n")
		if err != nil && text == "" {
			return nil, err
		}
		for _, line := range strings.Split(text, "\n") {
			if n, v, ok := strings.Cut(line, " "); ok {
				out[n] = strings.TrimPrefix(v, "0:")
			}
		}
		return out, nil
	}
	return out, nil
}

// userFacts lists accounts with the state of their password, never the hash.
func (c *Client) userFacts() ([]any, error) {
	state := map[string]string{}
	for _, line := range fileLines(c.host("etc/shadow")) {
		f := strings.Split(line, ":")
		if len(f) < 2 {
			continue
		}
		h := f[1]
		switch {
		case h == "":
			state[f[0]] = "no-password"
		case strings.HasPrefix(h, "!") || strings.HasPrefix(h, "*"):
			state[f[0]] = "locked"
		default:
			state[f[0]] = "password"
		}
	}
	out := []any{}
	for _, line := range fileLines(c.host("etc/passwd")) {
		f := strings.Split(line, ":")
		if len(f) < 7 {
			continue
		}
		uid, _ := strconv.Atoi(f[2])
		gid, _ := strconv.Atoi(f[3])
		pw := state[f[0]]
		if pw == "" {
			pw = "unknown"
			if f[1] == "" {
				pw = "no-password"
			}
		}
		out = append(out, map[string]any{"name": f[0], "uid": uid, "gid": gid, "home": f[5], "shell": f[6], "passwordState": pw})
	}
	return out, nil
}

var sudoRule = regexp.MustCompile(`^(\S+)\s+(\S+)\s*=\s*(\([^)]*\))?\s*(.*)$`)

// sudoFacts reads the shape of sudo rules: who, as whom, which commands,
// and NOPASSWD. Defaults lines and aliases are skipped.
func (c *Client) sudoFacts() []any {
	files := []string{c.host("etc/sudoers")}
	if entries, err := os.ReadDir(c.host("etc/sudoers.d")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && !strings.Contains(e.Name(), ".") && !strings.HasSuffix(e.Name(), "~") {
				files = append(files, c.host("etc/sudoers.d", e.Name()))
			}
		}
	}
	out := []any{}
	for _, f := range files {
		for _, line := range fileLines(f) {
			if strings.HasPrefix(line, "Defaults") || strings.HasPrefix(line, "@") || strings.Contains(line, "_Alias") {
				continue
			}
			m := sudoRule.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			commands := m[4]
			nopasswd := strings.Contains(commands, "NOPASSWD:")
			commands = strings.TrimSpace(strings.NewReplacer("NOPASSWD:", "", "PASSWD:", "", "SETENV:", "", "NOEXEC:", "").Replace(commands))
			out = append(out, map[string]any{"who": m[1], "hosts": m[2], "runas": strings.Trim(m[3], "()"), "commands": commands, "nopasswd": nopasswd})
		}
	}
	return out
}

// portFacts lists listening sockets from /proc/net with the process that
// owns each, when the agent may read other processes' file descriptors.
func (c *Client) portFacts() []any {
	inodes := map[string]string{}
	if entries, err := os.ReadDir(c.proc()); err == nil {
		for _, e := range entries {
			if _, err := strconv.Atoi(e.Name()); err != nil {
				continue
			}
			comm, _ := os.ReadFile(c.proc(e.Name(), "comm"))
			fds, err := os.ReadDir(c.proc(e.Name(), "fd"))
			if err != nil {
				continue
			}
			for _, fd := range fds {
				target, err := os.Readlink(c.proc(e.Name(), "fd", fd.Name()))
				if err == nil && strings.HasPrefix(target, "socket:[") {
					inodes[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")] = strings.TrimSpace(string(comm))
				}
			}
		}
	}
	out := []any{}
	seen := map[string]bool{}
	for _, file := range []string{"tcp", "tcp6", "udp", "udp6"} {
		for i, line := range strings.Split(readRaw(c.proc("net", file)), "\n") {
			f := strings.Fields(line)
			if i == 0 || len(f) < 10 {
				continue
			}
			state := f[3]
			if strings.HasPrefix(file, "tcp") && state != "0A" {
				continue
			}
			if strings.HasPrefix(file, "udp") && state != "07" {
				continue
			}
			addr, port := decodeAddress(f[1])
			proto := strings.TrimSuffix(file, "6")
			key := proto + addr + strconv.Itoa(port)
			if port == 0 || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, map[string]any{"proto": proto, "address": addr, "port": port, "process": inodes[f[9]]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].(map[string]any), out[j].(map[string]any)
		if a["port"].(int) != b["port"].(int) {
			return a["port"].(int) < b["port"].(int)
		}
		return a["proto"].(string) < b["proto"].(string)
	})
	return out
}

func readRaw(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// decodeAddress reads a /proc/net address ("0100007F:1F90").
func decodeAddress(s string) (string, int) {
	hexAddr, hexPort, ok := strings.Cut(s, ":")
	if !ok {
		return "", 0
	}
	port, _ := strconv.ParseInt(hexPort, 16, 32)
	b := make([]byte, 0, 16)
	for i := 0; i+8 <= len(hexAddr); i += 8 {
		w, _ := strconv.ParseUint(hexAddr[i:i+8], 16, 32)
		b = append(b, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
	}
	switch len(b) {
	case 4:
		return fmt.Sprintf("%d.%d.%d.%d", b[0], b[1], b[2], b[3]), int(port)
	case 16:
		allZero := true
		for _, x := range b {
			if x != 0 {
				allZero = false
			}
		}
		if allZero {
			return "::", int(port)
		}
		parts := []string{}
		for i := 0; i < 16; i += 2 {
			parts = append(parts, strconv.FormatUint(uint64(b[i])<<8|uint64(b[i+1]), 16))
		}
		return strings.Join(parts, ":"), int(port)
	}
	return "", int(port)
}

// firewallFacts summarize nftables (or iptables) chains: hooks, policies
// and how many rules filter input.
func (c *Client) firewallFacts(ctx context.Context) map[string]any {
	out := map[string]any{"backend": "none", "chains": []any{}, "inputRules": 0}
	if text, err := c.hostCommand(ctx, "nft", "-j", "list", "ruleset"); err == nil && strings.TrimSpace(text) != "" {
		var doc struct {
			Nftables []map[string]json.RawMessage `json:"nftables"`
		}
		if json.Unmarshal([]byte(text), &doc) == nil {
			chains, inputRules := []any{}, 0
			inputChains := map[string]bool{}
			for _, item := range doc.Nftables {
				if raw, ok := item["chain"]; ok {
					var ch struct{ Family, Table, Name, Hook, Policy string }
					if json.Unmarshal(raw, &ch) == nil && ch.Hook != "" {
						chains = append(chains, map[string]any{"table": ch.Family + " " + ch.Table, "chain": ch.Name, "hook": ch.Hook, "policy": ch.Policy})
						if ch.Hook == "input" {
							inputChains[ch.Table+"/"+ch.Name] = true
						}
					}
				}
				if raw, ok := item["rule"]; ok {
					var r struct{ Table, Chain string }
					if json.Unmarshal(raw, &r) == nil && inputChains[r.Table+"/"+r.Chain] {
						inputRules++
					}
				}
			}
			out["backend"], out["chains"], out["inputRules"] = "nftables", chains, inputRules
			if len(chains) > 0 {
				return out
			}
		}
	}
	if text, err := c.hostCommand(ctx, "iptables", "-S", "INPUT"); err == nil && text != "" {
		rules := 0
		policy := ""
		for _, line := range strings.Split(text, "\n") {
			switch {
			case strings.HasPrefix(line, "-P INPUT "):
				policy = strings.ToLower(strings.TrimPrefix(line, "-P INPUT "))
			case strings.HasPrefix(line, "-A INPUT"):
				rules++
			}
		}
		out["backend"] = "iptables"
		out["chains"] = []any{map[string]any{"table": "ip filter", "chain": "INPUT", "hook": "input", "policy": policy}}
		out["inputRules"] = rules
	}
	return out
}

// keyFacts lists authorized SSH keys by type and SHA-256 fingerprint.
func (c *Client) keyFacts() []any {
	users, _ := c.userFacts()
	out := []any{}
	for _, raw := range users {
		u := raw.(map[string]any)
		home, _ := u["home"].(string)
		if home == "" || home == "/" {
			continue
		}
		for _, line := range fileLines(c.host(strings.TrimPrefix(home, "/"), ".ssh", "authorized_keys")) {
			f := strings.Fields(line)
			for i, x := range f {
				if strings.HasPrefix(x, "ssh-") || strings.HasPrefix(x, "ecdsa-") || strings.HasPrefix(x, "sk-") {
					if i+1 < len(f) {
						if blob, err := base64.StdEncoding.DecodeString(f[i+1]); err == nil {
							sum := sha256.Sum256(blob)
							out = append(out, map[string]any{"user": u["name"], "type": x, "fingerprint": "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])})
						}
					}
					break
				}
			}
		}
	}
	return out
}

// dockerFacts read the daemon's settings and every container's security
// posture through the engine API the agent already proxies.
func (c *Client) dockerFacts(ctx context.Context) (map[string]any, error) {
	out := map[string]any{"installed": false, "daemon": map[string]any{}, "info": map[string]any{}, "containers": []any{}}
	if c.config.HostRoot != "" {
		if b, err := os.ReadFile(c.host("etc/docker/daemon.json")); err == nil {
			var d map[string]any
			if json.Unmarshal(b, &d) == nil {
				out["daemon"] = d
			}
		}
	}
	get := func(path string, v any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
		if err != nil {
			return err
		}
		res, err := c.docker.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("Docker answered %d", res.StatusCode)
		}
		return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(v)
	}
	var info struct {
		SecurityOptions    []string
		LiveRestoreEnabled bool
		LoggingDriver      string
		ServerVersion      string
	}
	if err := get("/info", &info); err != nil {
		return out, nil
	}
	out["installed"] = true
	opts := []any{}
	for _, o := range info.SecurityOptions {
		opts = append(opts, o)
	}
	out["info"] = map[string]any{"securityOptions": opts, "liveRestore": info.LiveRestoreEnabled, "loggingDriver": info.LoggingDriver, "version": info.ServerVersion}
	var list []struct {
		ID string `json:"Id"`
	}
	if err := get("/containers/json?all=1", &list); err != nil {
		return out, nil
	}
	containers := []any{}
	for i, item := range list {
		if i == 500 {
			break
		}
		var in postureInspect
		if err := get("/containers/"+item.ID+"/json", &in); err != nil {
			continue
		}
		containers = append(containers, in.fact())
	}
	out["containers"] = containers
	return out, nil
}

type postureInspect struct {
	Name   string
	Config struct {
		Image       string
		User        string
		Env         []string
		Labels      map[string]string
		Healthcheck *struct{ Test []string }
	}
	HostConfig struct {
		Privileged     bool
		CapAdd         []string
		CapDrop        []string
		ReadonlyRootfs bool
		Memory         int64
		NanoCpus       int64
		CpuQuota       int64
		Devices        []json.RawMessage
		DeviceRequests []json.RawMessage
		DeviceRules    []string `json:"DeviceCgroupRules"`
		PidsLimit      *int64
		NetworkMode    string
		UsernsMode     string
		CgroupnsMode   string
		PidMode        string
		IpcMode        string
		UTSMode        string
		SecurityOpt    []string
		RestartPolicy  struct{ Name string }
		PortBindings   map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string
		}
	}
	Mounts []struct {
		Type, Source, Destination string
		RW                        bool
	}
	NetworkSettings struct {
		Networks map[string]json.RawMessage
	}
	State struct{ Running bool }
}

// fact is the container's posture: environment variable names only (never
// values) and label keys and values (redacted by Core and here).
func (in postureInspect) fact() map[string]any {
	envNames := []any{}
	for _, e := range in.Config.Env {
		k, _, _ := strings.Cut(e, "=")
		envNames = append(envNames, k)
	}
	labels := map[string]any{}
	for k, v := range in.Config.Labels {
		labels[k] = v
	}
	mounts := []any{}
	for _, m := range in.Mounts {
		mounts = append(mounts, map[string]any{"type": m.Type, "source": m.Source, "destination": m.Destination, "rw": m.RW})
	}
	ports := []any{}
	for spec, bindings := range in.HostConfig.PortBindings {
		_, proto, _ := strings.Cut(spec, "/")
		for _, b := range bindings {
			if b.HostPort != "" {
				ports = append(ports, b.HostPort+"/"+firstNonEmpty(proto, "tcp"))
			}
		}
	}
	pids := int64(0)
	if in.HostConfig.PidsLimit != nil {
		pids = *in.HostConfig.PidsLimit
	}
	list := func(s []string) []any {
		out := []any{}
		for _, x := range s {
			out = append(out, x)
		}
		return out
	}
	restart := in.HostConfig.RestartPolicy.Name
	if restart == "" {
		restart = "no"
	}
	networks := []string{}
	for n := range in.NetworkSettings.Networks {
		networks = append(networks, n)
	}
	sort.Strings(networks)
	return map[string]any{"name": strings.TrimPrefix(in.Name, "/"), "image": in.Config.Image, "user": in.Config.User, "privileged": in.HostConfig.Privileged,
		"capAdd": list(in.HostConfig.CapAdd), "capDrop": list(in.HostConfig.CapDrop), "readOnly": in.HostConfig.ReadonlyRootfs, "memory": in.HostConfig.Memory,
		"pidsLimit": pids, "networkMode": in.HostConfig.NetworkMode, "pidMode": in.HostConfig.PidMode, "ipcMode": in.HostConfig.IpcMode, "utsMode": in.HostConfig.UTSMode,
		"mounts": mounts, "publishedPorts": ports, "securityOpt": list(in.HostConfig.SecurityOpt), "restart": restart,
		"healthcheck": in.Config.Healthcheck != nil && len(in.Config.Healthcheck.Test) > 0 && in.Config.Healthcheck.Test[0] != "NONE",
		"labels":      labels, "envNames": envNames, "running": in.State.Running,
		"cpuLimited": in.HostConfig.NanoCpus > 0 || in.HostConfig.CpuQuota > 0,
		"devices":    len(in.HostConfig.Devices)+len(in.HostConfig.DeviceRequests)+len(in.HostConfig.DeviceRules) > 0,
		"usernsMode": in.HostConfig.UsernsMode, "cgroupnsMode": in.HostConfig.CgroupnsMode, "networks": list(networks)}
}
