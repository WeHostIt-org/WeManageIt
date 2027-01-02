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
	"strconv"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/winps"
)

var upgradeable = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:~-]{0,127}$`)

// osUpdate upgrades packages on the host, through chroot when the host
// root is mounted elsewhere (an agent in a container).
func (c *Client) osUpdate(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	var spec agentprotocol.OSUpdate
	if json.Unmarshal(task.Body, &spec) != nil || len(spec.Packages) == 0 || len(spec.Packages) > 500 {
		return errors.New("Invalid package upgrade")
	}
	// A simulation changes nothing, so it needs host access only.
	if c.config.HostRoot == "" || (!c.config.OSUpdates && !spec.Simulate) {
		return errors.New("Package upgrades are not enabled on this server. Restart the agent with -host-root and -os-updates")
	}
	for _, p := range spec.Packages {
		if !upgradeable.MatchString(p) {
			return fmt.Errorf("%q is not a package name", p)
		}
	}
	for p, v := range spec.Versions {
		if !upgradeable.MatchString(p) || !agentprotocol.PackageVersion.MatchString(v) {
			return fmt.Errorf("%q is not a package version", p+" "+v)
		}
	}
	if c.windows() {
		return c.windowsUpdate(ctx, spec, out)
	}
	commands, err := agentprotocol.UpgradeCommands(spec.Family, spec.Packages)
	if len(spec.Versions) > 0 || spec.Simulate {
		commands, err = agentprotocol.InstallCommands(spec.Family, spec.Packages, spec.Versions, spec.Simulate)
	}
	if err != nil {
		return err
	}
	run := c.osCommand
	if run == nil {
		if winps.UnderTest() {
			return winps.ErrTest
		}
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
			// dnf --assumeno ends with status 1 after showing what it would do.
			if spec.Simulate && args[len(args)-len(spec.Packages)-2] == "--assumeno" && errors.As(err, &exit) && exit.ExitCode() == 1 {
				continue
			}
			if errors.As(err, &exit) {
				return fmt.Errorf("%s exited with status %d", args[0], exit.ExitCode())
			}
			return err
		}
	}
	return nil
}

// osReboot asks systemd to restart the host, through chroot when the host
// root is mounted elsewhere (which needs the host's /run in that mount),
// and returns once the restart is queued, so the answer reaches Core.
func (c *Client) osReboot(ctx context.Context, out io.Writer) error {
	if !c.config.OSUpdates || c.config.HostRoot == "" {
		return errors.New("Restarts are not enabled on this server. Restart the agent with -host-root and -os-updates")
	}
	args := []string{"systemctl", "--no-block", "reboot"}
	if c.windows() {
		return c.windowsRestart(ctx, out)
	}
	if c.workstation() {
		// Somebody may be working on it: they are told, and get the time to
		// save (agentprotocol.WorkstationRestartNotice).
		minutes := int(agentprotocol.WorkstationRestartNotice / time.Minute)
		args = []string{"shutdown", "-r", "+" + strconv.Itoa(minutes), "This computer restarts to finish its updates. Save your work now."}
	}
	if c.config.HostRoot != "/" {
		args = append([]string{"chroot", c.config.HostRoot}, args...)
	}
	run := c.osCommand
	if run == nil {
		if winps.UnderTest() {
			return winps.ErrTest
		}
		run = exec.CommandContext
	}
	fmt.Fprintf(out, "$ %v\n", args)
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := run(ctx, args[0], args[1:]...)
	platform.IsolateCommand(cmd)
	// systemctl ignores requests from a chroot unless told otherwise.
	cmd.Env = append(os.Environ(), "SYSTEMD_IGNORE_CHROOT=1")
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return fmt.Errorf("%s exited with status %d", args[0], exit.ExitCode())
		}
		return err
	}
	fmt.Fprintln(out, "The restart is queued.")
	return nil
}
