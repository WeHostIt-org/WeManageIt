package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

var upgradeable = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:~-]{0,127}$`)

// upgradeCommands are the package manager commands that upgrade packages,
// without a shell.
func upgradeCommands(family string, packages []string) ([][]string, error) {
	switch family {
	case "debian", "ubuntu":
		return [][]string{{"apt-get", "update"}, append([]string{"apt-get", "install", "-y", "--only-upgrade"}, packages...)}, nil
	case "alpine", "wolfi", "chainguard":
		return [][]string{{"apk", "update"}, append([]string{"apk", "add", "--upgrade"}, packages...)}, nil
	case "redhat", "rocky", "alma", "centos", "fedora", "oracle", "amazon", "azurelinux", "cbl-mariner":
		return [][]string{append([]string{"dnf", "-y", "upgrade"}, packages...)}, nil
	case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles", "slem":
		return [][]string{append([]string{"zypper", "--non-interactive", "update"}, packages...)}, nil
	}
	return nil, fmt.Errorf("Upgrading packages on %s is not supported", family)
}

// osUpdate upgrades packages on the host, through chroot when the host
// root is mounted elsewhere (an agent in a container).
func (c *Client) osUpdate(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	if !c.config.OSUpdates || c.config.HostRoot == "" {
		return errors.New("Package upgrades are not enabled on this server. Restart the agent with -host-root and -os-updates")
	}
	var spec agentprotocol.OSUpdate
	if json.Unmarshal(task.Body, &spec) != nil || len(spec.Packages) == 0 || len(spec.Packages) > 500 {
		return errors.New("Invalid package upgrade")
	}
	for _, p := range spec.Packages {
		if !upgradeable.MatchString(p) {
			return fmt.Errorf("%q is not a package name", p)
		}
	}
	commands, err := upgradeCommands(spec.Family, spec.Packages)
	if err != nil {
		return err
	}
	run := c.osCommand
	if run == nil {
		run = exec.CommandContext
	}
	for _, args := range commands {
		if c.config.HostRoot != "/" {
			args = append([]string{"chroot", c.config.HostRoot}, args...)
		}
		fmt.Fprintf(out, "$ %v\n", args)
		cmd := run(ctx, args[0], args[1:]...)
		platform.IsolateCommand(cmd)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		cmd.Stdout, cmd.Stderr = out, out
		cmd.WaitDelay = 10 * time.Second
		if err = cmd.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return fmt.Errorf("%s exited with status %d", args[0], exit.ExitCode())
			}
			return err
		}
	}
	return nil
}
