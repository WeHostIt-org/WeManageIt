package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// osRelease reads the host's /etc/os-release.
func osRelease(root string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(filepath.Join(root, "etc", "os-release"))
	if err != nil {
		return out
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if k, v, ok := strings.Cut(scanner.Text(), "="); ok {
			out[k] = strings.Trim(v, `"'`)
		}
	}
	return out
}

// packageManager picks the package manager of a distribution from its
// os-release ID and ID_LIKE.
func packageManager(release map[string]string) string {
	ids := append([]string{release["ID"]}, strings.Fields(release["ID_LIKE"])...)
	for _, id := range ids {
		switch id {
		case "debian", "ubuntu":
			return "apt"
		case "alpine", "wolfi", "chainguard":
			return "apk"
		case "rhel", "fedora", "centos", "rocky", "almalinux", "ol", "amzn", "azurelinux", "mariner":
			return "dnf"
		case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles", "suse", "sle-micro":
			return "zypper"
		case "arch", "archlinux", "manjaro", "endeavouros":
			return "pacman"
		}
	}
	return ""
}

// checkCommand lists pending updates from the package manager's cached
// metadata without refreshing or changing anything; metadata is where that
// cache is, for its age.
func checkCommand(manager string) (args []string, metadata []string) {
	switch manager {
	case "apt":
		return []string{"apt", "list", "--upgradable"}, []string{"var/lib/apt/periodic/update-success-stamp", "var/lib/apt/lists"}
	case "dnf":
		return []string{"dnf", "-q", "--cacheonly", "check-update"}, []string{"var/cache/dnf"}
	case "apk":
		return []string{"apk", "list", "-u"}, []string{"var/cache/apk", "lib/apk/db/installed"}
	case "zypper":
		return []string{"zypper", "--non-interactive", "--no-refresh", "list-updates"}, []string{"var/cache/zypp/raw"}
	case "pacman":
		return []string{"pacman", "-Qu"}, []string{"var/lib/pacman/sync"}
	}
	return nil, nil
}

// newestTime is the latest modification time of a file, or of the files
// in a directory and its subdirectories (a directory's own time changes
// whenever a file is added or removed, so it is used only when it holds no
// files).
func newestTime(p string) *time.Time {
	info, err := os.Stat(p)
	if err != nil {
		return nil
	}
	newest := info.ModTime()
	if info.IsDir() {
		var files time.Time
		_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if i, err := d.Info(); err == nil && i.ModTime().After(files) {
				files = i.ModTime()
			}
			return nil
		})
		if !files.IsZero() {
			newest = files
		}
	}
	t := newest.UTC()
	return &t
}

var (
	aptLine = regexp.MustCompile(`^([^/\s]+)/(\S+)\s+(\S+)\s+\S+\s+\[upgradable from: ([^\]]+)\]`)
	apkLine = regexp.MustCompile(`^(\S+)\s+\S+\s+\{([^}]*)\}.*\[upgradable from: (\S+)\]`)
)

// apkSplit splits an apk package-version such as py3-foo-1.2.3-r0.
func apkSplit(s string) (string, string) {
	parts := strings.Split(s, "-")
	if len(parts) < 3 {
		return s, ""
	}
	return strings.Join(parts[:len(parts)-2], "-"), strings.Join(parts[len(parts)-2:], "-")
}

// parseUpdates reads a package manager's list of pending updates.
func parseUpdates(manager, output string) []agentprotocol.PendingUpdate {
	out := []agentprotocol.PendingUpdate{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch manager {
		case "apt":
			if m := aptLine.FindStringSubmatch(line); m != nil {
				out = append(out, agentprotocol.PendingUpdate{Name: m[1], Repository: m[2], Available: m[3], Current: m[4], Security: strings.Contains(m[2], "security")})
			}
		case "dnf":
			f := strings.Fields(line)
			if len(f) == 3 && strings.Contains(f[0], ".") && !strings.HasSuffix(line, ":") {
				name := f[0][:strings.LastIndex(f[0], ".")]
				out = append(out, agentprotocol.PendingUpdate{Name: name, Available: f[1], Repository: f[2], Security: strings.Contains(f[2], "security")})
			}
			if strings.HasPrefix(line, "Obsoleting") {
				return out
			}
		case "apk":
			if m := apkLine.FindStringSubmatch(line); m != nil {
				name, available := apkSplit(m[1])
				_, current := apkSplit(m[3])
				out = append(out, agentprotocol.PendingUpdate{Name: name, Available: available, Current: current, Repository: m[2]})
			}
		case "pacman":
			// openssl 3.3.1-1 -> 3.3.2-1
			if f := strings.Fields(line); len(f) == 4 && f[2] == "->" {
				out = append(out, agentprotocol.PendingUpdate{Name: f[0], Current: f[1], Available: f[3]})
			}
		case "zypper":
			f := strings.Split(line, "|")
			if len(f) >= 6 && strings.TrimSpace(f[0]) == "v" {
				repo := strings.TrimSpace(f[1])
				out = append(out, agentprotocol.PendingUpdate{Name: strings.TrimSpace(f[2]), Current: strings.TrimSpace(f[3]), Available: strings.TrimSpace(f[4]),
					Repository: repo, Security: strings.Contains(strings.ToLower(repo), "security")})
			}
		}
	}
	return out
}

// osCheck lists the host's pending package updates and whether it needs a
// restart, read-only: the package manager's cached metadata is not
// refreshed, and its age is reported.
func (c *Client) osCheck(ctx context.Context) agentprotocol.OSUpdateCheck {
	res := agentprotocol.OSUpdateCheck{Updates: []agentprotocol.PendingUpdate{}, CheckedAt: time.Now().UTC()}
	if c.config.HostRoot == "" {
		res.Error = "Host access is not enabled on this server. Restart the agent with -host-root"
		return res
	}
	if c.windows() {
		return c.windowsCheck(ctx, res)
	}
	release := osRelease(c.config.HostRoot)
	res.Distribution, res.Family = release["PRETTY_NAME"], release["ID"]
	res.Manager = packageManager(release)
	if status, err := hostinfo.HostStatus(c.config.HostRoot, time.Now()); err == nil {
		res.RebootRequired, res.RebootReasons = status.RebootRequired, status.RebootReasons
	}
	args, metadata := checkCommand(res.Manager)
	if args == nil {
		res.Error = fmt.Sprintf("Checking updates on %s is not supported", firstNonEmpty(res.Distribution, "this system"))
		return res
	}
	for _, m := range metadata {
		if t := newestTime(filepath.Join(c.config.HostRoot, filepath.FromSlash(m))); t != nil {
			res.MetadataAt = t
			break
		}
	}
	if c.config.HostRoot != "/" {
		args = append([]string{"chroot", c.config.HostRoot}, args...)
	}
	run := c.osCommand
	if run == nil {
		run = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := run(ctx, args[0], args[1:]...)
	platform.IsolateCommand(cmd)
	cmd.Env = append(os.Environ(), "LANG=C", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	var output tail
	cmd.Stdout, cmd.Stderr = &output, &output
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	res.Command = strings.Join(args, " ")
	res.Evidence = output.String()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case res.Manager == "dnf" && errors.As(err, &exit) && exit.ExitCode() == 100:
		// dnf check-update exits 100 when there are updates.
	case res.Manager == "pacman" && errors.As(err, &exit) && exit.ExitCode() == 1 && strings.TrimSpace(output.String()) == "":
		// pacman -Qu exits 1 when there are none.
	case errors.As(err, &exit):
		res.Error = fmt.Sprintf("%s exited with status %d", args[0], exit.ExitCode())
		return res
	default:
		res.Error = err.Error()
		return res
	}
	res.Updates = parseUpdates(res.Manager, res.Evidence)
	for _, u := range res.Updates {
		if u.Security {
			res.Security++
		}
	}
	return res
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
