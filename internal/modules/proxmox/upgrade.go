package proxmox

// Node upgrades (PX5 review). Proxmox has no API for them, so they run
// through the node's agent:
//
//  1. a configuration capture; when it fails the upgrade stops, unless the
//     administrator confirmed going ahead without one;
//  2. a dry run (apt-get -s dist-upgrade), which refuses removals of
//     Proxmox packages and a change of Debian suite;
//  3. the upgrade itself, in a detached transient systemd unit
//     (wmi-upgrade-<run>), so it carries on when the agent restarts;
//  4. polling the unit until it ends. A job that starts again (Core
//     restarted) finds the unit or its status file and resumes polling
//     instead of starting a second upgrade.
//
// Upgrades run one node at a time per cluster (the job's resource is the
// cluster). An agent that stops answering for 15 minutes ends the job with
// ErrOutcomeUnknown.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// ErrOutputTruncated is HostRun's answer when a script printed more than
// the agent keeps: nothing from the output is used.
var ErrOutputTruncated = errors.New("The output passed the agent's 16 MiB limit, so it was not used")

// ErrOutcomeUnknown ends a job whose agent stopped answering while a
// change ran on the node: it may or may not have finished.
var ErrOutcomeUnknown = errors.New("the outcome is unknown; check the node before trying again")

type nodeUpgradeJob struct {
	Integration string `json:"integration"`
	Node        string `json:"node"`
	Server      string `json:"server"`
	// Run names the transient unit and its files.
	Run string `json:"run"`
	// WithoutCapture goes ahead when the capture before it fails.
	WithoutCapture bool `json:"withoutCapture"`
}

var (
	upgradeRun   = regexp.MustCompile(`^[a-z0-9]{8,40}$`)
	removedPkg   = regexp.MustCompile(`(?m)^Remv (\S+)`)
	installedPkg = regexp.MustCompile(`(?m)^Inst `)
	baseFiles    = regexp.MustCompile(`(?m)^Inst base-files \[(\d+)[^\]]*\] \((\d+)`)
	proxmoxPkg   = regexp.MustCompile(`^(proxmox-|pve-|qemu-server|libpve-|corosync|ceph|lxc-pve|zfsutils|spiceterm|vncterm|novnc-pve)`)
	suiteName    = regexp.MustCompile(`(?m)^VERSION_CODENAME=([a-z]+)$`)
	knownSuites  = []string{"buster", "bullseye", "bookworm", "trixie", "forky", "duke"}
	upgradeState = regexp.MustCompile(`(?m)^WMI-STATE (running|done (\d+)|none)$`)
)

// nodeUpgrade upgrades a node's packages through its agent.
func (m *Module) nodeUpgrade(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := m.nodeClient(w, r); !ok {
		return
	}
	var in struct {
		Confirm        string `json:"confirm"`
		WithoutCapture bool   `json:"withoutCapture"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	set, _ := m.provisionSettings(ctx)
	server := m.nodeServer(set, cluster, node)
	if server == "" || m.HostRun == nil {
		platform.Error(w, 409, "Set the Server whose agent runs on "+node+" under Provisioning settings to upgrade it")
		return
	}
	if !m.guarded(w, r, "proxmox.node.upgrade", "Upgrade the packages of "+node, node, in.Confirm, true) {
		return
	}
	run := strings.ReplaceAll(strings.ToLower(platform.ID()), "-", "")
	j, err := m.Jobs.Enqueue(platform.WithChangeChecked(ctx), platform.CurrentUser(r), "proxmox.node-upgrade", "proxmox-upgrade:"+cluster, "Upgrade "+node,
		nodeUpgradeJob{Integration: cluster, Node: node, Server: server, Run: run, WithoutCapture: in.WithoutCapture})
	if errors.Is(err, jobs.ErrBusy) {
		platform.Error(w, 409, "Another node of this cluster is being upgraded: upgrade one node at a time")
		return
	}
	m.networkAudit(r, "proxmox.node.upgrade", cluster+"/"+node, err, map[string]any{"withoutCapture": in.WithoutCapture, "run": run})
	jobs.Accepted(w, j, err)
}

const dryRunScript = `set -e
export DEBIAN_FRONTEND=noninteractive
apt-get update -q >/dev/null
grep -h '^VERSION_CODENAME=' /etc/os-release
echo WMI-SOURCES
cat /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources 2>/dev/null | grep -Ev '^\s*#' || true
echo WMI-DRYRUN
apt-get -s -q dist-upgrade
`

// checkDryRun refuses an upgrade that removes Proxmox packages or changes
// the Debian suite.
func checkDryRun(out string) (summary string, err error) {
	cur := ""
	if mm := suiteName.FindStringSubmatch(out); mm != nil {
		cur = mm[1]
	}
	if cur == "" {
		return "", errors.New("The dry run did not say which Debian release the node runs")
	}
	head, dry, ok := strings.Cut(out, "WMI-DRYRUN")
	_, sources, _ := strings.Cut(head, "WMI-SOURCES")
	if !ok {
		return "", errors.New("The dry run did not finish")
	}
	for _, s := range knownSuites {
		if s != cur && regexp.MustCompile(`\b`+s+`(-updates|-security|/updates)?\b`).MatchString(sources) {
			return "", fmt.Errorf("The package sources name %s while the node runs %s: a release upgrade is not done here", s, cur)
		}
	}
	if mm := baseFiles.FindStringSubmatch(dry); mm != nil && mm[1] != mm[2] {
		return "", errors.New("The upgrade would move the node to another Debian release: a release upgrade is not done here")
	}
	removed := []string{}
	for _, mm := range removedPkg.FindAllStringSubmatch(dry, -1) {
		if proxmoxPkg.MatchString(mm[1]) {
			removed = append(removed, clean(mm[1], 80))
		}
	}
	if len(removed) > 0 {
		if len(removed) > 10 {
			removed = append(removed[:10], "and more")
		}
		return "", errors.New("The upgrade would remove Proxmox packages (" + strings.Join(removed, ", ") + "): nothing was changed")
	}
	inst := len(installedPkg.FindAllString(dry, -1))
	return fmt.Sprintf("The dry run upgrades %d packages and removes no Proxmox package.", inst), nil
}

// upgradeUnit starts the detached unit; upgradePoll reads its state.
func upgradeUnit(run string) string {
	return `set -e
mkdir -p /var/lib/wemanageit
if [ -e /var/lib/wemanageit/upgrade-` + run + `.status ] || systemctl is-active --quiet wmi-upgrade-` + run + `; then echo WMI-STARTED; exit 0; fi
systemd-run --unit=wmi-upgrade-` + run + ` --collect --description="WeManageIt node upgrade" /bin/sh -c '
export DEBIAN_FRONTEND=noninteractive
{ apt-get -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold dist-upgrade; echo $? > /var/lib/wemanageit/upgrade-` + run + `.status.tmp; } > /var/log/wemanageit-upgrade-` + run + `.log 2>&1
if [ -f /run/reboot-required ]; then echo "The node asks for a restart." >> /var/log/wemanageit-upgrade-` + run + `.log; fi
mv /var/lib/wemanageit/upgrade-` + run + `.status.tmp /var/lib/wemanageit/upgrade-` + run + `.status'
echo WMI-STARTED
`
}

func upgradePoll(run string) string {
	return `if [ -e /var/lib/wemanageit/upgrade-` + run + `.status ]; then echo "WMI-STATE done $(cat /var/lib/wemanageit/upgrade-` + run + `.status)";
elif systemctl is-active --quiet wmi-upgrade-` + run + `; then echo "WMI-STATE running";
else echo "WMI-STATE none"; fi
tail -c 65536 /var/log/wemanageit-upgrade-` + run + `.log 2>/dev/null || true
`
}

func (m *Module) runNodeUpgrade(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var j nodeUpgradeJob
	if json.Unmarshal(raw, &j) != nil || !nodeName.MatchString(j.Node) || m.HostRun == nil || !upgradeRun.MatchString(j.Run) {
		return errors.New("Invalid node upgrade")
	}
	// Resume: a unit from an earlier start of this job is followed, not
	// started again.
	exit, state, err := m.nodeRun(ctx, j.Server, upgradePoll(j.Run), 30)
	started := err == nil && exit == 0 && !strings.Contains(state, "WMI-STATE none")
	if started {
		fmt.Fprintln(out, "Resuming: the upgrade on "+j.Node+" was already started.")
	} else {
		// The configuration is captured first, so the upgrade can be undone
		// by hand if needed.
		if _, err := m.capture(ctx, j.Integration, j.Node, "before the upgrade", out); err != nil {
			if !j.WithoutCapture {
				return fmt.Errorf("No configuration capture before the upgrade (%s), so it did not start. Confirm the upgrade without a capture to go ahead", err.Error())
			}
			fmt.Fprintln(out, "No configuration capture before the upgrade, as confirmed: "+err.Error())
		}
		exit, text, err := m.nodeRun(ctx, j.Server, dryRunScript, 900)
		if err != nil {
			return fmt.Errorf("The agent could not run the dry run: %w", err)
		}
		if exit != 0 {
			return fmt.Errorf("The dry run ended with exit code %d: %s", exit, tail(text))
		}
		summary, err := checkDryRun(text)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, summary)
		exit, text, err = m.nodeRun(ctx, j.Server, upgradeUnit(j.Run), 60)
		if err != nil || exit != 0 || !strings.Contains(text, "WMI-STARTED") {
			return fmt.Errorf("The upgrade did not start: %s", firstNonEmpty(errString(err), tail(text)))
		}
		fmt.Fprintln(out, "The upgrade runs on "+j.Node+" as wmi-upgrade-"+j.Run+".")
	}
	poll := 10 * time.Second
	if m.Poll > 0 {
		poll = m.Poll
	}
	lost := time.Time{}
	deadline := m.now().Add(3 * time.Hour)
	for {
		exit, text, err := m.nodeRun(ctx, j.Server, upgradePoll(j.Run), 30)
		switch {
		case err != nil || exit != 0:
			if lost.IsZero() {
				lost = time.Now()
			}
			if time.Since(lost) > 15*time.Minute {
				return fmt.Errorf("The agent on %s stopped answering while the upgrade ran: %w", j.Node, ErrOutcomeUnknown)
			}
		default:
			lost = time.Time{}
			mm := upgradeState.FindStringSubmatch(text)
			if mm == nil {
				return fmt.Errorf("The upgrade's state could not be read: %w", ErrOutcomeUnknown)
			}
			_, log, _ := strings.Cut(text, "\n")
			switch {
			case strings.HasPrefix(mm[1], "done"):
				fmt.Fprintln(out, tail(log))
				if mm[2] != "0" {
					return fmt.Errorf("The upgrade ended with exit code %s", mm[2])
				}
				return nil
			case mm[1] == "none":
				fmt.Fprintln(out, tail(log))
				return fmt.Errorf("The upgrade unit ended without a result: %w", ErrOutcomeUnknown)
			}
		}
		if m.now().After(deadline) {
			return fmt.Errorf("The upgrade did not end within 3 hours: %w", ErrOutcomeUnknown)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}
