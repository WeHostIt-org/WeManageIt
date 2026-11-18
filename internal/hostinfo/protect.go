package hostinfo

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// Host changes never touch the places a write would turn into root command
// execution (Security 18, follow-up of 2026-11-17). With -os-updates (and
// -terminal) the agent's unit runs with ProtectSystem=false, so without
// this list a host file write could add a systemd unit or a cron job, or
// replace the agent's identity or binary. A path is refused when it is one
// of these, lies inside one, or contains one (renaming or deleting /etc
// would take /etc/cron.d along), checked as given and after resolving
// symbolic links inside the host root.
//
// The list narrows what Core can do with a write; it is not a boundary
// against Core. Other files (sudoers, PAM, SSH keys, shell profiles) still
// give root to whoever may write them.
var protectedChanges = []string{
	// The agent's own state, configuration and binary.
	"/var/lib/wemanageit-agent", "/etc/wemanageit", "/usr/local/bin/wemanageit-agent",
	// Programs and libraries, read-only under the agent's default unit
	// (ProtectSystem=strict): the package manager changes them.
	"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/boot", "/efi",
	// systemd units, generators and drop-ins, and udev rules (RUN+=).
	"/etc/systemd", "/run/systemd", "/etc/xdg/systemd", "/etc/udev", "/run/udev",
	// Other ways a program starts as root at boot.
	"/etc/init.d", "/etc/rc.d", "/etc/rc.local", "/etc/init", "/etc/inittab", "/etc/local.d", "/etc/runlevels",
	// cron, anacron and at.
	"/etc/crontab", "/etc/cron.d", "/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly",
	"/etc/cron.yearly", "/etc/anacrontab", "/etc/periodic", "/var/spool/cron", "/var/spool/anacron", "/var/spool/at",
	// Hooks of the package managers -os-updates runs as root.
	"/etc/apt/apt.conf", "/etc/apt/apt.conf.d", "/etc/dpkg/dpkg.cfg", "/etc/dpkg/dpkg.cfg.d",
	"/etc/dnf/plugins", "/etc/yum/pluginconf.d", "/etc/pacman.d/hooks",
	// Libraries loaded into every program.
	"/etc/ld.so.preload", "/etc/ld.so.conf", "/etc/ld.so.conf.d",
	// Docker's configuration and data: a container's stored configuration
	// is root on its next start.
	"/etc/docker", "/var/lib/docker", "/var/lib/containerd",
}

var (
	protectMu    sync.RWMutex
	protectExtra []string
)

// Protect adds host paths host changes never touch, such as the agent's
// identity file and executable when they are not in their usual places.
// Paths are host paths (absolute, slash-separated).
func Protect(list ...string) {
	protectMu.Lock()
	defer protectMu.Unlock()
	for _, p := range list {
		p = strings.TrimSpace(filepath.ToSlash(p))
		if strings.HasPrefix(p, "/") {
			protectExtra = append(protectExtra, path.Clean(p))
		}
	}
}

// covers reports whether changing p would change the protected path s: p
// is s, inside s, or a folder containing s.
func covers(p, s string) bool {
	return p == s || strings.HasPrefix(p, s+"/") || p == "/" || strings.HasPrefix(s, p+"/")
}

func protectedBy(p string) string {
	protectMu.RLock()
	defer protectMu.RUnlock()
	for _, list := range [][]string{protectedChanges, protectExtra} {
		for _, s := range list {
			if covers(p, s) {
				return s
			}
		}
	}
	return ""
}

// checkProtected refuses a change of the host path clean (CleanPath's form)
// when it, or where its links lead inside root, is protected. A path that
// cannot be resolved is refused too, unless it simply does not exist yet.
func checkProtected(root, clean string) error {
	check := []string{clean}
	r, err := open(root)
	if err != nil {
		return err
	}
	defer r.Close()
	// The parent is resolved and the last name kept: writes, renames and
	// deletes replace or remove a link rather than follow it, mkdir fails
	// on one and chmod refuses it.
	parent, err := resolveIn(r, path.Dir(clean))
	if err != nil {
		return &Error{403, "The agent cannot check where " + clean + " leads, so it does not change it"}
	}
	check = append(check, path.Join(parent, path.Base(clean)))
	for _, c := range check {
		if s := protectedBy(c); s != "" {
			if c == clean {
				return &Error{403, clean + " is or contains " + s + ", which the agent never changes: a change there would run code as root"}
			}
			return &Error{403, clean + " leads to " + c + ", which is or contains " + s + ", which the agent never changes: a change there would run code as root"}
		}
	}
	return nil
}

// resolveIn follows symbolic links in the host path p inside r, as the
// host would see them with r as its root: absolute targets start at r. A
// name that does not exist ends the walk; the rest is kept as given.
func resolveIn(r *os.Root, p string) (string, error) {
	pending := strings.Split(strings.TrimPrefix(path.Clean(p), "/"), "/")
	done := "/"
	for hops := 0; len(pending) > 0; {
		name := pending[0]
		pending = pending[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			done = path.Dir(done)
			continue
		}
		next := path.Join(done, name)
		info, err := r.Lstat(strings.TrimPrefix(next, "/"))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return path.Join(append([]string{next}, pending...)...), nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			done = next
			continue
		}
		if hops++; hops > 40 {
			return "", errors.New("too many links")
		}
		target, err := r.Readlink(strings.TrimPrefix(next, "/"))
		if err != nil {
			return "", err
		}
		target = filepath.ToSlash(target)
		if strings.HasPrefix(target, "/") {
			done = "/"
		}
		pending = append(strings.Split(target, "/"), pending...)
	}
	return done, nil
}

// Resolve follows the symbolic links in the host path p inside the host
// root, as the host sees them (absolute targets start at the root). A name
// that does not exist ends the walk and the rest is kept as given. The
// file channel uses it to keep a share's changes inside the share.
func Resolve(root, p string) (string, error) {
	r, err := open(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	return resolveIn(r, p)
}
