package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/releasekey"
	"wemanageit/internal/version"
	"wemanageit/internal/winagent"
)

// Native upgrades: an agent that runs as the wemanageit-agent system
// service replaces its own binary with a signed release, from Settings →
// Versions or the Server page.
//
// The agent checks the task's signature (Core's task key), the release
// manifest's signature against the release key built into this agent (so
// Core alone cannot install anything but a genuine release), that the
// release is newer, and the binary's SHA-256 against the manifest. It keeps
// the binary in its state directory, which the unit's sandbox lets it
// write, and starts a helper (this command, NativeUpgradeCommand) in a
// transient systemd unit, outside the sandbox and the agent's own unit, so
// it survives the restart; on Windows, as a process of its own. The helper keeps the previous binary as
// <binary>.previous, installs the new one, restarts the service and waits
// for the new agent to reach Core; if it does not in time, it puts the
// previous binary back and restarts again.

// NativeUpgradeCommand is the argument that runs the helper.
const NativeUpgradeCommand = "upgrade-native"

// upgradeDir is where upgrades are staged and their outcome kept.
func (c *Client) upgradeDir() string {
	return filepath.Join(filepath.Dir(c.config.StateFile), "upgrade")
}

// pendingUpgrade is what the agent leaves for the helper and the new agent.
type pendingUpgrade struct {
	ID, Version, From string
}

// systemdUnit is the systemd service the agent runs as, from its cgroup
// (…/system.slice/wemanageit-agent.service), or "".
func systemdUnit(cgroup string) string {
	for _, line := range strings.Split(cgroup, "\n") {
		if i := strings.LastIndex(line, "/"); i >= 0 {
			if unit := strings.TrimSpace(line[i+1:]); unit == "wemanageit-agent.service" {
				return unit
			}
		}
	}
	return ""
}

// identifyInstall sets agentprotocol.Install when the agent runs as the
// system service, outside a container, so Core offers native upgrades.
func (c *Client) identifyInstall() {
	if windowsService() {
		agentprotocol.SetInfo(&agentprotocol.Install, agentprotocol.InstallWindows)
		return
	}
	if runtime.GOOS != "linux" || c.config.Kubernetes || (agentprotocol.Container != "" && agentprotocol.Container != "none") || os.Getenv("INVOCATION_ID") == "" {
		return
	}
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err == nil && systemdUnit(string(raw)) != "" {
		agentprotocol.SetInfo(&agentprotocol.Install, agentprotocol.InstallSystemd)
	}
}

// upgradePlatform is the platform name agent binaries are served under.
func upgradePlatform() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// nativeUpgrade runs a NativeUpgradeTask: verifies the release, stages the
// binary and starts the helper. The service restarts shortly after.
func (c *Client) nativeUpgrade(ctx context.Context, task agentprotocol.Task, out io.Writer) error {
	if c.install != agentprotocol.InstallSystemd && c.install != agentprotocol.InstallWindows {
		return errors.New("This agent does not run as the WeManageIt agent's system service; upgrade it where it is deployed")
	}
	var in agentprotocol.NativeUpgrade
	if err := json.Unmarshal(task.Body, &in); err != nil || !safeID(in.ID) {
		return errors.New("Invalid upgrade")
	}
	if !task.Artifact || task.ArtifactSHA256 == "" {
		return errors.New("The upgrade has no binary")
	}
	key, err := releasekey.Key()
	if err != nil {
		return err
	}
	man, err := releasekey.Verify(key, in.Manifest, in.Signature)
	if err != nil {
		return err
	}
	if man.Version != in.Version {
		return fmt.Errorf("The signed release is %s, not %s", man.Version, in.Version)
	}
	if cmp, ok := releasekey.Compare(in.Version, version.Version); !ok {
		return fmt.Errorf("This agent (%s) is a development build; upgrade it where it is deployed", version.Version)
	} else if cmp <= 0 {
		return fmt.Errorf("This agent already runs %s, not older than %s", version.Version, in.Version)
	}
	platform := upgradePlatform()
	if in.Platform != platform {
		return fmt.Errorf("The upgrade is for %s, but this agent runs on %s", in.Platform, platform)
	}
	want, ok := man.Binaries[platform]
	if !ok {
		return fmt.Errorf("Release %s has no signed agent binary for %s; upgrade this agent with install.sh --upgrade", in.Version, platform)
	}
	if want != "sha256:"+task.ArtifactSHA256 {
		return errors.New("The binary Core sends is not the one the signed release names; nothing was changed")
	}
	fmt.Fprintf(out, "Release %s is signed with the release key and names this binary.\n", in.Version)
	dir := c.upgradeDir()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	staged := filepath.Join(dir, "wemanageit-agent-"+in.Version+exeSuffix())
	if err = c.stage(ctx, task.ID, staged, task.ArtifactSHA256); err != nil {
		return err
	}
	fmt.Fprintf(out, "Downloaded and checked the %s agent.\n", in.Version)
	if got, err := c.upgradeRun(ctx, staged, "-version"); err != nil || strings.TrimSpace(got) != in.Version {
		return fmt.Errorf("The downloaded agent does not run on this server (%v)", err)
	}
	target, err := os.Executable()
	if err == nil {
		target, err = realPath(target)
	}
	if err != nil {
		return err
	}
	pending, _ := json.Marshal(pendingUpgrade{ID: in.ID, Version: in.Version, From: version.Version})
	if err = os.WriteFile(filepath.Join(dir, "pending.json"), pending, 0600); err != nil {
		return err
	}
	timeout := in.Timeout
	if timeout < time.Minute || timeout > 30*time.Minute {
		timeout = 5 * time.Minute
	}
	unit := "wemanageit-agent-upgrade-" + strings.SplitN(in.ID, "-", 2)[0]
	helper := []string{NativeUpgradeCommand, "-id", in.ID, "-binary", staged, "-target", target, "-dir", dir, "-unit", upgradeUnit(c.install), "-timeout", timeout.String()}
	if c.install == agentprotocol.InstallWindows {
		unit = filepath.Join(dir, "helper.log")
		err = startWindowsHelper(ctx, staged, helper, unit)
	} else {
		_, err = c.upgradeRun(ctx, "systemd-run", append([]string{"--unit=" + unit, "--collect", "--quiet", "--description=WeManageIt agent upgrade", staged}, helper...)...)
	}
	if err != nil {
		os.Remove(filepath.Join(dir, "pending.json"))
		return fmt.Errorf("Could not start the upgrade helper: %w", err)
	}
	fmt.Fprintf(out, "Started the upgrade helper (%s): it keeps the current agent as %s.previous, installs %s and restarts the service. If the new agent does not reach Core within %s, the previous one is put back.\n", unit, target, in.Version, timeout)
	return nil
}

// exeSuffix is what a program's file name ends with here.
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// upgradeUnit is the service an upgrade restarts.
func upgradeUnit(install string) string {
	if install == agentprotocol.InstallWindows {
		return winagent.ServiceName
	}
	return "wemanageit-agent.service"
}

// upgradeRun runs a command for upgrades; tests replace c.upgradeCommand.
func (c *Client) upgradeRun(ctx context.Context, name string, args ...string) (string, error) {
	if c.upgradeCommand != nil {
		return c.upgradeCommand(ctx, name, args...)
	}
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// stage downloads the task's artifact to file, checking its SHA-256.
func (c *Client) stage(ctx context.Context, taskID, file, want string) error {
	body, err := c.download(ctx, taskID)
	if err != nil {
		return err
	}
	defer body.Close()
	tmp := file + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(body, 512<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != want {
		err = errors.New("The downloaded agent does not match the signed release")
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, file)
}

// confirmUpgrade runs once the agent has reached Core: when it is the
// version a pending upgrade installed, it tells the helper so.
func (c *Client) confirmUpgrade() {
	c.confirmOnce.Do(func() {
		dir := c.upgradeDir()
		raw, err := os.ReadFile(filepath.Join(dir, "pending.json"))
		if err != nil {
			return
		}
		var p pendingUpgrade
		if json.Unmarshal(raw, &p) != nil || p.Version != version.Version || !safeID(p.ID) {
			return
		}
		if err = os.WriteFile(filepath.Join(dir, p.ID+".ok"), nil, 0600); err != nil {
			slog.Error("Could not confirm the upgrade", "version", p.Version, "error", err)
			return
		}
		slog.Info("Upgraded and reached Core", "from", p.From, "version", p.Version)
	})
}

// upgradeNote is the last native upgrade's outcome, reported to Core for an
// hour when it failed ("<id>:rolled-back").
func (c *Client) upgradeNote() string {
	dir := c.upgradeDir()
	info, err := os.Stat(filepath.Join(dir, "result"))
	if err != nil || time.Since(info.ModTime()) > time.Hour {
		return ""
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "result"))
	note := strings.TrimSpace(string(raw))
	if !strings.HasSuffix(note, ":rolled-back") && !strings.HasSuffix(note, ":failed") {
		return ""
	}
	return note
}

// safeID is a task ID usable in a file name.
func safeID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r == '-') {
			return false
		}
	}
	return true
}

// nativeHelper swaps the agent's binary and watches the new one.
type nativeHelper struct {
	id, binary, target, dir, unit string
	timeout                       time.Duration
	// settle lets the old agent report the task's result before it is
	// restarted; poll is how often the helper looks for the new agent's
	// confirmation. Shortened in tests.
	settle, poll time.Duration
	// systemctl runs systemctl; tests replace it.
	systemctl func(args ...string) error
	out       io.Writer
}

// NativeUpgradeMain runs the helper (NativeUpgradeCommand) and returns its
// exit code.
func NativeUpgradeMain(args []string) int {
	fs := flag.NewFlagSet(NativeUpgradeCommand, flag.ContinueOnError)
	h := &nativeHelper{settle: 3 * time.Second, poll: 2 * time.Second, out: os.Stdout}
	fs.StringVar(&h.id, "id", "", "Upgrade (task) ID")
	fs.StringVar(&h.binary, "binary", "", "New agent binary")
	fs.StringVar(&h.target, "target", "", "Installed agent binary to replace")
	fs.StringVar(&h.dir, "dir", "", "Upgrade directory")
	fs.StringVar(&h.unit, "unit", "wemanageit-agent.service", "Agent service")
	fs.DurationVar(&h.timeout, "timeout", 5*time.Minute, "How long the new agent has to reach Core")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	h.systemctl = func(args ...string) error {
		if runtime.GOOS == "windows" {
			return restartWindowsService()
		}
		out, err := exec.Command("systemctl", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("systemctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if err := h.run(); err != nil {
		fmt.Fprintln(h.out, err)
		return 1
	}
	return 0
}

// helperUnit is the only service the helper restarts here.
var helperUnit = func() string {
	if runtime.GOOS == "windows" {
		return winagent.ServiceName
	}
	return "wemanageit-agent.service"
}()

func (h *nativeHelper) run() error {
	if !safeID(h.id) || !filepath.IsAbs(h.binary) || !filepath.IsAbs(h.target) || !filepath.IsAbs(h.dir) || h.unit != helperUnit {
		return errors.New("Invalid upgrade arguments")
	}
	result := func(outcome string) {
		_ = os.WriteFile(filepath.Join(h.dir, "result"), []byte(h.id+":"+outcome+"\n"), 0600)
		_ = os.Remove(filepath.Join(h.dir, "pending.json"))
	}
	previous := h.target + ".previous"
	if err := copyFile(h.target, previous); err != nil {
		result("failed")
		return fmt.Errorf("Could not keep the current agent as %s: %w", previous, err)
	}
	if err := copyFile(h.binary, h.target); err != nil {
		result("failed")
		return fmt.Errorf("Could not install the new agent: %w", err)
	}
	fmt.Fprintf(h.out, "Installed %s (the previous agent is %s); restarting %s.\n", h.target, previous, h.unit)
	time.Sleep(h.settle)
	ok := filepath.Join(h.dir, h.id+".ok")
	if err := h.systemctl("restart", h.unit); err == nil {
		for deadline := time.Now().Add(h.timeout); time.Now().Before(deadline); time.Sleep(h.poll) {
			if _, err := os.Stat(ok); err == nil {
				os.Remove(ok)
				os.Remove(h.binary)
				result("succeeded")
				fmt.Fprintln(h.out, "The new agent reached Core; the upgrade is complete.")
				return nil
			}
		}
		fmt.Fprintf(h.out, "The new agent did not reach Core within %s; putting the previous one back.\n", h.timeout)
	} else {
		fmt.Fprintf(h.out, "%v; putting the previous agent back.\n", err)
	}
	if err := copyFile(previous, h.target); err != nil {
		result("failed")
		return fmt.Errorf("Could not put the previous agent back from %s: %w", previous, err)
	}
	result("rolled-back")
	if err := h.systemctl("restart", h.unit); err != nil {
		return fmt.Errorf("The previous agent is back, but restarting it failed: %w", err)
	}
	return errors.New("The upgrade was rolled back; the previous agent runs again")
}

// copyFile replaces dst with a copy of src, atomically (through a
// temporary file next to dst), executable. Windows needs more for a program
// that runs (replaceProgram).
func copyFile(src, dst string) error {
	if runtime.GOOS == "windows" {
		return replaceProgram(src, dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".wmi-new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if serr := out.Sync(); err == nil {
		err = serr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0755)
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
