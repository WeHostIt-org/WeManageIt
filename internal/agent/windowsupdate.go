package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/winps"
)

// Windows Update in the forms that package managers answer in on Linux, so
// Core's plans, patch runs and evidence hold for both (docs/WINDOWS.md).

// windowsCheck searches for updates; res says what every check does.
func (c *Client) windowsCheck(ctx context.Context, res agentprotocol.OSUpdateCheck) agentprotocol.OSUpdateCheck {
	var found struct {
		Updates    []agentprotocol.PendingUpdate
		LeftOut    []string
		RestartWhy []string
		Source     string
		System     string
	}
	res.Family, res.Manager, res.RebootReasons = agentprotocol.WindowsFamily, "Windows Update", []string{}
	res.Command = "Microsoft.Update.Searcher: IsInstalled=0 and IsHidden=0 and Type='Software'"
	// A search can take minutes on a slow computer.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := winps.Run(ctx, "updates", map[string]string{"action": "search"}, &found); err != nil {
		res.Error = err.Error()
		return res
	}
	now := time.Now().UTC()
	res.Distribution, res.MetadataAt, res.Evidence = found.System, &now, "Searched "+found.Source
	res.RebootReasons = append(res.RebootReasons, found.RestartWhy...)
	res.RebootRequired, res.LeftOut = len(found.RestartWhy) > 0, found.LeftOut
	for _, u := range found.Updates {
		if !agentprotocol.PackageName.MatchString(u.Name) || !agentprotocol.PackageVersion.MatchString(u.Available) {
			continue
		}
		u.Title = capText(u.Title)
		if u.Security {
			res.Security++
		}
		res.Updates = append(res.Updates, u)
	}
	return res
}

// windowsUpdate installs updates by their KB numbers. One may carry the
// reviewed identity after a tilde, and then nothing else is installed for it.
func (c *Client) windowsUpdate(ctx context.Context, spec agentprotocol.OSUpdate, out io.Writer) error {
	if spec.Simulate {
		return errors.New("Windows Update cannot show what an update would change")
	}
	type want struct {
		Name     string `json:"name"`
		Identity string `json:"identity"`
	}
	list := []want{}
	for _, p := range spec.Packages {
		name, identity, _ := strings.Cut(p, "~")
		list = append(list, want{name, firstNonEmpty(identity, spec.Versions[p])})
	}
	var done struct {
		Failed  []string
		Restart bool
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Hour)
	defer cancel()
	err := winps.Stream(ctx, "updates", map[string]any{"action": "install", "updates": list}, func(line string) { fmt.Fprintln(out, line) }, &done)
	if err != nil {
		return err
	}
	if len(done.Failed) > 0 {
		return errors.New(strings.Join(done.Failed, "; "))
	}
	if done.Restart {
		fmt.Fprintln(out, "Windows needs a restart to finish.")
	}
	return nil
}

// windowsRestart restarts the computer in a moment, so that the answer
// reaches Core first; people at a workstation get the time to save.
func (c *Client) windowsRestart(ctx context.Context, out io.Writer) error {
	seconds, message := 10, "WeManageIt restarts this computer."
	if c.workstation() {
		seconds, message = int(agentprotocol.WorkstationRestartNotice/time.Second), "This computer restarts to finish its updates. Save your work now."
	}
	if err := winps.Run(ctx, "restart", map[string]any{"seconds": seconds, "message": message}, nil); err != nil {
		return err
	}
	fmt.Fprintln(out, "The restart is queued.")
	return nil
}

// windowsUpdates answers the device commands about Windows Update.
func (c *Client) windowsUpdates(ctx context.Context, in agentprotocol.DeviceRequest) (any, error) {
	if in.Command == agentprotocol.DeviceUpdatesRead {
		var out agentprotocol.WindowsUpdates
		err := winps.Run(ctx, "updates", map[string]string{"action": "history"}, &out)
		return out, err
	}
	var to agentprotocol.WindowsUpdatePolicy
	if json.Unmarshal(in.Arguments, &to) != nil || to.Decides != agentprotocol.UpdatesByCore && to.Decides != agentprotocol.UpdatesByWindows {
		return nil, errors.New("The request is not a device command")
	}
	var out agentprotocol.WindowsUpdatePolicy
	err := winps.Run(ctx, "updatepolicy", map[string]string{"decides": to.Decides}, &out)
	return out, err
}

// notOnWindows are kinds of work that read or change what only Linux has.
// Their agents' code would answer as if a Linux server had nothing.
var notOnWindows = map[string]bool{
	"os-candidates": true, "os-processes": true, "os-restart": true, "compliance-tool": true,
	agentprotocol.Fail2banStatusTask: true, agentprotocol.Fail2banActionTask: true, agentprotocol.CrowdSecStatusTask: true, agentprotocol.CrowdSecActionTask: true,
	agentprotocol.CrowdSecConfigTask: true, agentprotocol.CrowdSecApplyTask: true, agentprotocol.CrowdSecBackupTask: true,
	agentprotocol.IDSReadTask: true, agentprotocol.IDSApplyTask: true, agentprotocol.IDSConfirmTask: true, agentprotocol.IDSRollbackTask: true,
	agentprotocol.FIMScanTask: true, agentprotocol.SSHHostTask: true, agentprotocol.TrafficTask: true,
}
