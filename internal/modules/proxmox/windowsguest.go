package proxmox

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Windows guests (docs/PROXMOX-PROVISIONING.md#windows-guests). Profiles are
// POSIX shell and cloud-init is for Linux, so a clone of a Windows template
// is set up through the QEMU guest agent, which the template brings: its
// name, address, disk, console password and the WeManageIt agent.

//go:embed windowssetup.ps1
var windowsSetup string

// guestConfig is a virtual machine's configuration, as Proxmox gives it.
type guestConfig map[string]any

func (g guestConfig) text(key string) string { s, _ := g[key].(string); return s }

// windows reports whether the system is set to a Windows: win11, win10,
// wvista, w2k19 and so on.
func (g guestConfig) windows() bool {
	os := g.text("ostype")
	return strings.HasPrefix(os, "w")
}

var bootDisk = regexp.MustCompile(`^(scsi|virtio|sata|ide)\d+$`)

// disk is the disk the machine starts from.
func (g guestConfig) disk() string {
	order := strings.Split(strings.TrimPrefix(g.text("boot"), "order="), ";")
	for _, k := range append(order, g.text("bootdisk"), "scsi0", "virtio0", "sata0", "ide0") {
		if v := g.text(k); bootDisk.MatchString(k) && v != "" && !strings.Contains(v, "media=cdrom") {
			return k
		}
	}
	return "scsi0"
}

var cardModel = regexp.MustCompile(`^(virtio|e1000e?|rtl8139|vmxnet3)[=,]`)

// card is the model of the first network card, for which the template has
// the driver.
func (g guestConfig) card() string {
	if m := cardModel.FindStringSubmatch(g.text("net0")); m != nil {
		return m[1]
	}
	return "virtio"
}

func (c *Client) guestConfig(ctx context.Context, node string, vmid int) (guestConfig, error) {
	out := guestConfig{}
	err := c.Get(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(node), vmid), &out)
	return out, err
}

// windowsTemplate reports whether a template is a Windows. One that cannot
// be read is taken for a Linux, as before Windows was known here.
func (m *Module) windowsTemplate(ctx context.Context, cluster, node string, vmid int) bool {
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	g, err := c.guestConfig(ctx, node, vmid)
	return err == nil && g.windows()
}

// checkWindows says what of a request a Windows guest cannot have, and adds
// to the plan what it gets.
func (m *Module) checkWindows(in CreateInput, name string, p *CreatePlan) string {
	switch {
	case in.Profile != "":
		return "A profile's steps are for Linux. Leave the profile empty for a Windows template"
	case len(trimAll(in.SSHKeys)) > 0 || strings.TrimSpace(in.CloudInit) != "":
		return "SSH keys and cloud-init are for Linux. Leave them empty for a Windows template"
	case len(name) > 15:
		return "Windows takes names of up to 15 characters"
	case in.InstallAgent && m.WindowsInstall == nil:
		return "Agents are not available"
	case in.ConsoleLogin && !in.Start:
		return "The console password is set when the guest starts: let it start when it is made"
	case in.InstallAgent && !in.Start:
		return "The agent is installed when the guest starts: let it start when it is made"
	}
	if !in.Start {
		p.Warnings = append(p.Warnings, "The guest is not started, so Windows keeps the template's name, address and disk size inside")
		return ""
	}
	what := "Once Windows is up, set its name, disk and " + map[bool]string{true: "DHCP address", false: "address"}[in.IPMode == "dhcp"]
	p.Actions = append(p.Actions, what+" through the QEMU guest agent, and restart it")
	if in.IPMode != "dhcp" && in.Network == "" {
		p.Warnings = append(p.Warnings, "The guest gets no DNS servers, because the address is not from a network in the registry")
	}
	if in.InstallAgent {
		p.Actions = append(p.Actions, "Install the WeManageIt agent")
	}
	p.Warnings = append(p.Warnings, "The template needs the QEMU guest agent and the drivers of Proxmox's disk and network card")
	return ""
}

// windowsGuest is what windowssetup.ps1 is asked for.
type windowsGuest struct {
	Name     string   `json:"name"`
	Password string   `json:"password,omitempty"`
	Address  string   `json:"address,omitempty"`
	Prefix   int      `json:"prefix,omitempty"`
	Family   string   `json:"family,omitempty"`
	Gateway  string   `json:"gateway,omitempty"`
	DNS      []string `json:"dns"`
	Search   string   `json:"search,omitempty"`
	Install  string   `json:"install,omitempty"`
}

// windowsStart reads the script and its arguments from standard input, so
// that no password shows among the guest's processes or in its logs.
const windowsStart = `[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false;$t=[Text.Encoding]::UTF8;$l=[Console]::In.ReadToEnd().Trim().Split('|');` +
	`$a=$t.GetString([Convert]::FromBase64String($l[0]))|ConvertFrom-Json;& ([scriptblock]::Create($t.GetString([Convert]::FromBase64String($l[1]))))`

// setUpWindows waits for the guest agent and runs the setup through it. The
// guest exists by then, so what fails inside is noted, with what to do.
// noPassword is set when the guest surely did not take the password.
func (m *Module) setUpWindows(ctx context.Context, c *Client, node string, vmid int, g windowsGuest, poll time.Duration, note func(string, ...any)) (noPassword bool, err error) {
	if g.DNS == nil {
		g.DNS = []string{}
	}
	args, err := json.Marshal(g)
	if err != nil {
		return true, err
	}
	input := base64.StdEncoding.EncodeToString(args) + "|" + base64.StdEncoding.EncodeToString([]byte(windowsSetup))
	base := fmt.Sprintf("/nodes/%s/qemu/%d/agent", url.PathEscape(node), vmid)
	form := url.Values{"input-data": {input}, "command": {"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", windowsStart}}
	begin := m.now()
	heard := false
	var last error
	wait := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
			return nil
		}
	}
	for {
		// Windows Setup takes up to half an hour and restarts on the way; a
		// guest without the agent is given up sooner.
		if age := m.now().Sub(begin); age > 45*time.Minute || !heard && age > 10*time.Minute {
			break
		}
		if err := c.Post(ctx, base+"/ping", url.Values{}, nil); err != nil {
			if err := wait(); err != nil {
				return !heard, err
			}
			continue
		}
		if !heard {
			heard = true
			note("The QEMU guest agent answers; waiting for Windows to finish its own setup.")
		}
		busy, refused, err := m.windowsRun(ctx, c, base, form, wait, note)
		if err == nil && !busy || errors.Is(err, errWindowsSetup) {
			return refused, err
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		// The agent goes away while Windows restarts.
		last = err
		if err := wait(); err != nil {
			return false, err
		}
	}
	if !heard {
		note("The QEMU guest agent did not answer in 10 minutes. The guest keeps the template's name and address, and has no WeManageIt agent: install the virtio guest tools in the template.")
		return true, nil
	}
	if last != nil {
		return false, fmt.Errorf("Windows could not be set up through the QEMU guest agent: %w", last)
	}
	return true, errors.New("Windows did not finish its own setup in 45 minutes. Look at its console")
}

var errWindowsSetup = errors.New("Windows was not set up completely; see the lines above")

// windowsRun runs the setup once and notes what it says. busy is whether
// Windows still sets itself up, noPassword whether it refused the password.
func (m *Module) windowsRun(ctx context.Context, c *Client, base string, form url.Values, wait func() error, note func(string, ...any)) (busy, noPassword bool, err error) {
	var started struct {
		PID int `json:"pid"`
	}
	if err = c.Post(ctx, base+"/exec", form, &started); err != nil {
		return false, false, err
	}
	for until := m.now().Add(20 * time.Minute); m.now().Before(until); {
		var st struct {
			Exited any    `json:"exited"`
			Code   int    `json:"exitcode"`
			Out    string `json:"out-data"`
			Err    string `json:"err-data"`
		}
		if err = c.Get(ctx, fmt.Sprintf("%s/exec-status?pid=%d", base, started.PID), &st); err != nil {
			return false, false, err
		}
		if done := fmt.Sprint(st.Exited); done != "1" && done != "true" {
			if err = wait(); err != nil {
				return false, false, err
			}
			continue
		}
		var said struct {
			Busy         bool
			Done, Failed []string
			Restarts     bool
		}
		lines := strings.Split(strings.TrimSpace(st.Out), "\n")
		if json.Unmarshal([]byte(lines[len(lines)-1]), &said) != nil {
			return false, false, fmt.Errorf("PowerShell ended with %d: %s", st.Code, clean(st.Err+st.Out, 500))
		}
		if said.Busy {
			return true, false, nil
		}
		for _, l := range said.Done {
			note("%s.", clean(l, 300))
		}
		for _, l := range said.Failed {
			note("Not done. %s", clean(l, 500))
			noPassword = noPassword || strings.HasPrefix(l, "The console password:")
		}
		if said.Restarts {
			note("Windows restarts to take its name.")
		}
		if len(said.Failed) > 0 {
			return false, noPassword, errWindowsSetup
		}
		return false, false, nil
	}
	return false, false, errors.New("The setup did not end in 20 minutes")
}
