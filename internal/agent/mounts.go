package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"wemanageit/internal/agentprotocol"
)

// BackupMount gives the agent a host directory for backups: Host is the
// directory as policies name it on the server (such as /srv or C:\), and
// Agent is where the agent sees it, such as /host/srv inside its
// container. ReadOnly mounts are backed up but never written to.
type BackupMount struct {
	Host, Agent string
	ReadOnly    bool
}

// ParseBackupMount reads host=agent, with :ro at the end for a read-only
// mount, such as /srv=/host/srv or C:\=/host/c:ro.
func ParseBackupMount(s string) (BackupMount, error) {
	var m BackupMount
	if rest, ok := strings.CutSuffix(s, ":ro"); ok {
		s, m.ReadOnly = rest, true
	}
	i := strings.LastIndex(s, "=")
	if i < 0 {
		return m, fmt.Errorf("Write the backup mount %q as host=agent, such as /srv=/host/srv", s)
	}
	m.Host, m.Agent = s[:i], s[i+1:]
	if !hostAbsolute(m.Host) {
		return m, fmt.Errorf("The backup mount's host directory %q must be absolute, such as /srv or C:\\", m.Host)
	}
	if !filepath.IsAbs(m.Agent) && !strings.HasPrefix(m.Agent, "/") {
		return m, fmt.Errorf("The backup mount's agent directory %q must be absolute", m.Agent)
	}
	m.Agent = filepath.Clean(m.Agent)
	return m, nil
}

// hostAbsolute reports whether p is an absolute path on the server, Unix
// or Windows, whatever the agent runs on.
func hostAbsolute(p string) bool {
	return strings.HasPrefix(p, "/") || driveLetter(p)
}

func driveLetter(p string) bool {
	return len(p) >= 2 && p[1] == ':' && (p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z') && (len(p) == 2 || p[2] == '\\' || p[2] == '/')
}

// hostKey normalizes a host path: forward slashes, no dot parts, and an
// upper-case drive letter.
func hostKey(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if driveLetter(p) {
		return strings.ToUpper(p[:1]) + ":" + path.Clean("/"+p[2:])
	}
	return path.Clean(p)
}

// under returns h's part below the directory k ("" for k itself), and
// whether h is k or below it. Windows paths ignore case.
func under(h, k string) (string, bool) {
	if len(h) < len(k) {
		return "", false
	}
	head, rest := h[:len(k)], h[len(k):]
	if head != k && !(driveLetter(k) && strings.EqualFold(head, k)) {
		return "", false
	}
	if rest != "" && !strings.HasPrefix(rest, "/") && !strings.HasSuffix(k, "/") {
		return "", false
	}
	return strings.TrimPrefix(rest, "/"), true
}

// translate maps a host path to where the agent sees it. Without backup
// mounts the agent sees host paths as they are; with them, only paths
// under a mount are reachable, through the most specific mount.
func (c *Client) translate(host string) (string, *BackupMount, error) {
	if len(c.config.BackupMounts) == 0 {
		return host, nil, nil
	}
	h := hostKey(host)
	var best *BackupMount
	rel := ""
	for i := range c.config.BackupMounts {
		m := &c.config.BackupMounts[i]
		k := hostKey(m.Host)
		r, ok := under(h, k)
		if !ok {
			continue
		}
		if best == nil || len(k) > len(hostKey(best.Host)) {
			best, rel = m, r
		}
	}
	if best == nil {
		return "", nil, fmt.Errorf("%s is not under a directory this agent was given for backups (-backup-mount)", host)
	}
	return filepath.Join(best.Agent, filepath.FromSlash(rel)), best, nil
}

// writable explains why the agent cannot write to the host directory
// host, seen at p through m, or returns "". A directory that does not
// exist yet is written by creating it, so its nearest existing parent is
// tried; the mount itself must exist.
func writable(host, p string, m *BackupMount) string {
	if m != nil && m.ReadOnly {
		return fmt.Sprintf("%s is on a read-only backup mount (%s)", host, m.Host)
	}
	if m != nil {
		if _, err := os.Stat(m.Agent); err != nil {
			return fmt.Sprintf("The host directory %s is not available to the agent at %s; check the agent's mounts", m.Host, m.Agent)
		}
	}
	dir := p
	for {
		info, err := os.Stat(dir)
		if err == nil {
			if !info.IsDir() {
				return host + " is a file, not a directory"
			}
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Sprintf("The agent cannot reach %s: %v", host, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return host + " is not available on this server"
		}
		dir = parent
	}
	f, err := os.CreateTemp(dir, ".wemanageit-write-*")
	switch {
	case errors.Is(err, syscall.EROFS):
		return host + " is on a read-only file system"
	case errors.Is(err, fs.ErrPermission):
		return "The agent may not write to " + host
	case err != nil:
		return fmt.Sprintf("The agent cannot write to %s: %v", host, err)
	}
	f.Close()
	os.Remove(f.Name())
	return ""
}

// localRepository is where the agent sees a destination's repository: a
// local repository (a host path) through the backup mounts, anything else
// as it is.
func (c *Client) localRepository(d agentprotocol.BackupDestination) (p string, m *BackupMount, local bool, err error) {
	if !hostAbsolute(d.Repository) {
		return d.Repository, nil, false, nil
	}
	p, m, err = c.translate(d.Repository)
	if err != nil {
		return "", nil, true, fmt.Errorf("The repository directory %v", err)
	}
	return p, m, true, nil
}
