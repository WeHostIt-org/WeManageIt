package agent

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// The "audit" fact family (configuration assessment, docs/ASSESSMENTS.md):
// which files the Linux audit rules watch, which system calls they record,
// whether the rules are locked, and a few settings of auditd.conf. The
// agent reads only files below /etc/audit (after resolving symlinks the way
// the host sees them), never one whose name says it may hold a secret, at
// most auditMaxFiles rule files of auditMaxFile bytes each and auditMaxTotal
// in all, within auditBudget. No command runs, and nothing else of the
// files (keys, filters, comments) leaves the agent.
const (
	auditMaxFiles = 64
	auditMaxFile  = 256 << 10
	auditMaxTotal = 1 << 20
	auditBudget   = 5 * time.Second
)

// auditConfKeys are the auditd.conf settings reported, lower-cased.
var auditConfKeys = []string{"max_log_file_action", "space_left_action", "admin_space_left_action", "disk_full_action", "disk_error_action",
	"max_log_file", "num_logs", "log_format", "write_logs"}

func (c *Client) auditFacts() (map[string]any, error) {
	if err := c.needHost(); err != nil {
		return nil, err
	}
	return readAuditFacts(c.config.HostRoot, time.Now), nil
}

type auditReader struct {
	root    string
	fs      fimFS
	now     func() time.Time
	end     time.Time
	total   int64
	files   int
	watches map[string]string
	calls   map[string]bool
	refused []any
	trunc   bool
}

func (a *auditReader) readlink(host string) (string, bool, error) {
	fi, err := a.fs.Lstat(host)
	if err != nil {
		return "", false, err
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		return "", false, nil
	}
	t, err := a.fs.Readlink(host)
	return t, true, err
}

// open reads one allowed file, or says why not. A missing file is no
// error.
func (a *auditReader) read(host string, limit int64) (string, bool) {
	if a.now().After(a.end) {
		a.trunc = true
		return "", false
	}
	real, err := fimResolve(host, a.readlink)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			a.refused = append(a.refused, map[string]any{"path": host, "reason": "could not resolve"})
		}
		return "", false
	}
	if !strings.HasPrefix(real, "/etc/audit/") {
		a.refused = append(a.refused, map[string]any{"path": host, "reason": "outside /etc/audit"})
		return "", false
	}
	if agentprotocol.FIMSecret(real) {
		a.refused = append(a.refused, map[string]any{"path": host, "reason": "may hold a secret"})
		return "", false
	}
	fi, err := a.fs.Lstat(real)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	if a.total >= auditMaxTotal {
		a.trunc = true
		return "", false
	}
	if room := auditMaxTotal - a.total; limit > room {
		limit = room
	}
	// Opened without following a symlink on any component and without
	// blocking, and only if it is still the file just listed.
	f, err := a.fs.Open(real)
	if err != nil {
		return "", false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(st, fi) {
		return "", false
	}
	b, _ := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		b, a.trunc = b[:limit], true
	}
	a.total += int64(len(b))
	return string(b), true
}

// readAuditFacts reads the audit configuration below root.
func readAuditFacts(root string, now func() time.Time) map[string]any {
	a := &auditReader{root: root, fs: newFIMFS(root), now: now, end: now().Add(auditBudget), watches: map[string]string{}, calls: map[string]bool{}, refused: []any{}}
	immutable := false
	rules := []string{"/etc/audit/audit.rules"}
	if real, err := fimResolve("/etc/audit/rules.d", a.readlink); err == nil && strings.HasPrefix(real+"/", "/etc/audit/") {
		if d, err := a.fs.OpenDir(real); err == nil {
			ents, _ := d.ReadDir(4096)
			d.Close()
			names := []string{}
			for _, e := range ents {
				if strings.HasSuffix(e.Name(), ".rules") {
					names = append(names, e.Name())
				}
			}
			sort.Strings(names)
			for _, n := range names {
				rules = append(rules, path.Join("/etc/audit/rules.d", n))
			}
		}
	}
	for _, host := range rules {
		if a.files >= auditMaxFiles {
			a.trunc = true
			break
		}
		text, ok := a.read(host, auditMaxFile)
		if !ok {
			continue
		}
		a.files++
		for _, line := range strings.Split(text, "\n") {
			if e, set := a.parseRule(line); set {
				immutable = e
			}
		}
	}
	conf := map[string]any{}
	if text, ok := a.read("/etc/audit/auditd.conf", auditMaxFile); ok {
		for _, line := range strings.Split(text, "\n") {
			k, v, found := strings.Cut(line, "=")
			k = strings.ToLower(strings.TrimSpace(k))
			if !found || strings.HasPrefix(k, "#") || !slices.Contains(auditConfKeys, k) {
				continue
			}
			conf[k] = strings.ToLower(strings.TrimSpace(v))
		}
	}
	watches := []any{}
	keys := make([]string, 0, len(a.watches))
	for p := range a.watches {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	for _, p := range keys {
		watches = append(watches, map[string]any{"path": p, "perms": a.watches[p]})
	}
	calls := []any{}
	names := make([]string, 0, len(a.calls))
	for s := range a.calls {
		names = append(names, s)
	}
	sort.Strings(names)
	for _, s := range names {
		calls = append(calls, s)
	}
	out := map[string]any{"present": a.files > 0 || len(conf) > 0, "files": a.files, "watches": watches, "syscalls": calls,
		"immutable": immutable, "conf": conf, "truncated": a.trunc, "refused": a.refused}
	// Paths and values are not secrets, but anything that looks like a
	// credential is masked all the same.
	if v, ok := platform.Redact(out).(map[string]any); ok {
		return v
	}
	return out
}

// parseRule records one audit rule line: "-w <path> [-p <perms>]" watches,
// "-a ... -S <calls>" system calls (and their "-F path=" or "-F dir="
// filters as watches), "-e <n>" the lock. It reports the "-e" value when
// the line sets one.
func (a *auditReader) parseRule(line string) (immutable, set bool) {
	f := strings.Fields(line)
	if len(f) == 0 || strings.HasPrefix(f[0], "#") {
		return false, false
	}
	watch, perms := "", ""
	syscall := false
	filterPath := ""
	for i := 0; i < len(f); i++ {
		arg := func() string {
			if i+1 < len(f) {
				i++
				return f[i]
			}
			return ""
		}
		switch f[i] {
		case "-w":
			watch = arg()
		case "-p":
			perms = arg()
		case "-e":
			return arg() == "2", true
		case "-a", "-A":
			syscall = true
			arg()
		case "-S":
			for _, s := range strings.Split(arg(), ",") {
				if s = strings.TrimSpace(s); s != "" && len(s) <= 64 && len(a.calls) < 512 {
					a.calls[s] = true
				}
			}
		case "-F":
			k, v, _ := strings.Cut(arg(), "=")
			switch k {
			case "path", "dir":
				filterPath = v
			case "perm":
				perms = v
			}
		}
	}
	add := func(p string) {
		if p == "" || !strings.HasPrefix(p, "/") || len(p) > 1024 || len(a.watches) >= 2048 {
			return
		}
		p = path.Clean(p)
		if prev, ok := a.watches[p]; ok && (prev == "" || perms == "") {
			a.watches[p] = ""
			return
		} else if ok {
			for _, r := range perms {
				if !strings.ContainsRune(prev, r) {
					prev += string(r)
				}
			}
			a.watches[p] = prev
			return
		}
		a.watches[p] = perms
	}
	if watch != "" {
		add(watch)
	} else if syscall && filterPath != "" {
		add(filterPath)
	}
	return false, false
}
