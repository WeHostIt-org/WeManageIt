package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/filechannel"
	"wemanageit/internal/fileconnector"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/terminal"
)

// Device management (docs/DEVICES.md): what the computer is, answered as
// typed commands (agentprotocol.DeviceRequest), and the rules a workstation
// agent keeps whatever Core asks for.

func (c *Client) workstation() bool {
	return c.config.Profile == agentprotocol.ProfileWorkstation
}

// shares says whether a section of the inventory, or the work that needs
// it, is Core's to see. A server shares everything its options allow.
func (c *Client) shares(what string) bool {
	return !c.workstation() || slices.Contains(c.config.Shares, what)
}

// workstationRefuses says why a workstation does not do a kind of work, or
// nil. What is not listed is refused, so work added later is too, until
// somebody decides that it is fit for a computer a person sits at.
func (c *Client) workstationRefuses(task agentprotocol.Task) error {
	if !c.workstation() {
		return nil
	}
	need := func(share string) error {
		if c.shares(share) {
			return nil
		}
		return errors.New("This workstation does not share that with Core (-share " + share + ")")
	}
	switch task.Kind {
	case agentprotocol.DeviceTask, "stats", "os-check", agentprotocol.NativeUpgradeTask:
		return nil
	case "os-update", "os-reboot", "os-candidates", "os-processes", "os-restart",
		agentprotocol.HostScriptTask, "terminal", "backup", agentprotocol.UptimePlanTask, agentprotocol.UptimeProbeTask, agentprotocol.SSHHostTask:
		// Each has an option of its own, off unless the workstation was
		// started with it.
		return nil
	case "host":
		if task.Action == "status" || task.Action == "identity" || task.Action == "disks" {
			return nil
		}
		return errors.New("A workstation's files are not open to Core")
	case "packages":
		return need(agentprotocol.SharePackages)
	case "facts", "compliance-tool":
		return need(agentprotocol.ShareCompliance)
	case agentprotocol.NetworkFactsTask:
		return need(agentprotocol.ShareNetwork)
	case "docker", agentprotocol.ImageRulesTask, "compose", "compose-v2", agentprotocol.ComposeV3Task, "compose-tree", "compose-tree-v2", "compose-tree-v3", "checkout", "build",
		agentprotocol.StackDriftTask, agentprotocol.StackCommandsTask, agentprotocol.StackRelocateTask:
		return need(agentprotocol.ShareContainers)
	}
	return errors.New("A workstation does not do this kind of work")
}

// workstationMode is workstationRefuses for a terminal's mode.
func (c *Client) workstationMode(spec terminal.Spec) error {
	if !c.workstation() {
		return nil
	}
	switch spec.Mode {
	case "shell", "tcp", JumpMode, fileconnector.Mode:
		// Their own options decide.
		return nil
	case "exec":
		if c.shares(agentprotocol.ShareContainers) {
			return nil
		}
	case filechannel.Mode:
		return errors.New("A workstation's files are not open to Core")
	}
	return errors.New("A workstation does not do this kind of work")
}

// deviceTask answers a DeviceTask.
func (c *Client) deviceTask(ctx context.Context, task agentprotocol.Task) agentprotocol.DeviceResponse {
	res := agentprotocol.DeviceResponse{Schema: agentprotocol.DeviceSchema, State: agentprotocol.DeviceOK}
	no := func(state, code, message string) agentprotocol.DeviceResponse {
		return agentprotocol.DeviceResponse{Schema: agentprotocol.DeviceSchema, State: state, Code: code, Message: message}
	}
	var in agentprotocol.DeviceRequest
	if len(task.Body) > 64<<10 || json.Unmarshal(task.Body, &in) != nil {
		return no(agentprotocol.DeviceFailed, "invalid", "The request is not a device command")
	}
	if in.Schema < 1 || in.Schema > agentprotocol.DeviceSchema {
		return no(agentprotocol.DeviceUnsupported, "schema", "The agent speaks version "+strconv.Itoa(agentprotocol.DeviceSchema)+" of the device commands")
	}
	var data any
	var err error
	switch in.Command {
	case agentprotocol.DeviceCapabilitiesRead:
		data = c.deviceCapabilities(ctx)
	case agentprotocol.DeviceInventoryRead:
		if err = c.needHost(); err != nil {
			return no(agentprotocol.DeviceRefused, "host-root", "The agent may not read the host. Start it with -host-root")
		}
		data = c.deviceInventory(ctx, time.Now().UTC())
	case agentprotocol.DeviceAssistStart, agentprotocol.DeviceAssistRead, agentprotocol.DeviceAssistStop:
		data, err = c.assistDo(ctx, in)
	case agentprotocol.DeviceUpdatesRead, agentprotocol.DeviceUpdatesWrite:
		if !c.windows() {
			return no(agentprotocol.DeviceUnsupported, "command", "Only Windows has this")
		}
		if err = c.needHost(); err != nil {
			return no(agentprotocol.DeviceRefused, "host-root", "The agent may not read the host. Start it with -host-root")
		}
		if in.Command == agentprotocol.DeviceUpdatesWrite && !c.config.OSUpdates {
			return no(agentprotocol.DeviceRefused, "os-updates", "The agent may not install updates. Start it with -os-updates")
		}
		data, err = c.windowsUpdates(ctx, in)
	case agentprotocol.DeviceLiveRead, agentprotocol.DeviceLiveWrite:
		if !c.windows() {
			return no(agentprotocol.DeviceUnsupported, "command", "Only Windows has this")
		}
		data, err = c.windowsLive(ctx, in)
	case agentprotocol.DeviceOwnershipWrite:
		var to agentprotocol.DeviceOwnership
		if json.Unmarshal(in.Arguments, &to) != nil {
			return no(agentprotocol.DeviceFailed, "invalid", "The request is not a device command")
		}
		data, err = to, c.setPersonal(to.Personal)
	default:
		return no(agentprotocol.DeviceUnsupported, "command", "The agent does not know this device command")
	}
	if err != nil {
		var r *assistRefusal
		if errors.As(err, &r) {
			return no(r.state, r.code, r.message)
		}
		return no(agentprotocol.DeviceFailed, "failed", err.Error())
	}
	if res.Data, err = json.Marshal(data); err != nil {
		return no(agentprotocol.DeviceFailed, "failed", "The answer could not be written")
	}
	return res
}

func (c *Client) deviceCapabilities(ctx context.Context) agentprotocol.DeviceCapabilities {
	out := agentprotocol.DeviceCapabilities{Schema: agentprotocol.DeviceSchema, OSFamily: runtime.GOOS, Architecture: runtime.GOARCH, Profile: agentprotocol.ProfileServer, Packaging: packageManager(osRelease(c.host())), Personal: c.personal.Load()}
	if c.windows() {
		out.OSFamily, out.Packaging = "windows", "Windows Update"
	}
	out.Shares = append([]string{}, agentprotocol.Shares...)
	if c.workstation() {
		out.Profile, out.Shares = agentprotocol.ProfileWorkstation, append([]string{}, c.config.Shares...)
	}
	add := func(command, why string) {
		out.Commands = append(out.Commands, agentprotocol.DeviceCapability{Command: command, Version: 1, Enabled: why == "", Reason: why})
	}
	add(agentprotocol.DeviceCapabilitiesRead, "")
	why := ""
	if c.config.HostRoot == "" {
		why = "The agent may not read the host. Start it with -host-root"
	}
	add(agentprotocol.DeviceInventoryRead, why)
	add(agentprotocol.DeviceOwnershipWrite, "")
	if c.windows() {
		add(agentprotocol.DeviceUpdatesRead, why)
		if why == "" && !c.config.OSUpdates {
			why = "The agent may not install updates. Start it with -os-updates"
		}
		add(agentprotocol.DeviceUpdatesWrite, why)
		for command, write := range map[string]bool{agentprotocol.DeviceLiveRead: false, agentprotocol.DeviceLiveWrite: true} {
			why := ""
			if no := c.liveRefuses(agentprotocol.LiveServices, write); no != nil {
				why = no.message
			}
			add(command, why)
		}
	}
	why = ""
	if err := c.assistReady(ctx); err != nil {
		why = err.Error()
	}
	for _, command := range []string{agentprotocol.DeviceAssistStart, agentprotocol.DeviceAssistRead, agentprotocol.DeviceAssistStop} {
		add(command, why)
	}
	return out
}

// deviceInventory reads what the computer is. It changes nothing, reads no
// file of anybody's own, and leaves out what the workstation withholds.
func (c *Client) deviceInventory(ctx context.Context, now time.Time) agentprotocol.DeviceInventoryReport {
	out := agentprotocol.DeviceInventoryReport{Schema: agentprotocol.DeviceSchema, CollectedAt: now, OSFamily: runtime.GOOS, Profile: agentprotocol.ProfileServer,
		Interfaces: []agentprotocol.DeviceInterface{}, Packages: []agentprotocol.DevicePackage{}, Services: []agentprotocol.DeviceService{}, Sessions: []agentprotocol.DeviceSession{},
		Attributes: map[string]string{}, Withheld: []string{}, Errors: map[string]string{}}
	if c.workstation() {
		out.Profile = agentprotocol.ProfileWorkstation
	}
	fail := func(section string, err error) {
		if err != nil {
			out.Errors[section] = capText(err.Error())
		}
	}
	if c.windows() {
		c.windowsInventory(ctx, &out, fail)
		return out
	}
	root := c.config.HostRoot

	release := osRelease(root)
	out.System = agentprotocol.DeviceSystem{Name: capText(firstNonEmpty(release["PRETTY_NAME"], release["NAME"])), Distribution: capText(release["ID"]), Version: capText(release["VERSION_ID"]), Architecture: runtime.GOARCH, RestartWhy: []string{}}
	status, err := hostinfo.HostStatus(root, now)
	fail("system", err)
	if err == nil {
		out.System.Kernel, out.System.BootTime, out.System.UptimeSeconds = capText(status.RunningKernel), status.BootTime, int64(status.UptimeSeconds)
		out.System.RestartNeeded = status.RebootRequired
		for _, why := range status.RebootReasons {
			out.System.RestartWhy = append(out.System.RestartWhy, capText(why))
		}
	}
	if m := packageManager(release); m != "" {
		out.Attributes["packageManager"] = m
	}

	c.deviceHardware(&out, fail)
	out.Security = agentprotocol.DeviceSecurity{DiskEncryption: c.diskEncryption(), SecureBoot: c.secureBoot()}

	section := func(share string, read func() error) {
		if !c.shares(share) {
			out.Withheld = append(out.Withheld, share)
			return
		}
		fail(share, read())
	}
	section(agentprotocol.ShareNetwork, func() error { return c.deviceInterfaces(&out) })
	section(agentprotocol.SharePackages, func() error {
		list, err := c.packageFacts(ctx)
		for name, version := range list {
			v, _ := version.(string)
			out.Packages = append(out.Packages, agentprotocol.DevicePackage{Name: capText(name), Version: capText(v)})
		}
		slices.SortFunc(out.Packages, func(a, b agentprotocol.DevicePackage) int { return strings.Compare(a.Name, b.Name) })
		if len(out.Packages) > agentprotocol.MaxDevicePackages {
			out.Packages, out.Truncated = out.Packages[:agentprotocol.MaxDevicePackages], true
		}
		return err
	})
	section(agentprotocol.ShareServices, func() error { return c.deviceServices(ctx, &out) })
	section(agentprotocol.ShareSessions, func() error {
		list, err := c.loginSessions(ctx)
		for _, s := range list {
			if len(out.Sessions) >= agentprotocol.MaxDeviceSessions {
				out.Truncated = true
				break
			}
			d := agentprotocol.DeviceSession{User: capText(s.Name), Kind: "terminal", Active: s.Active}
			switch {
			case s.Remote:
				d.Kind = "remote"
			case s.graphical():
				d.Kind = "graphical"
			}
			if !s.Since.IsZero() {
				at := s.Since
				d.Since = &at
			}
			out.Sessions = append(out.Sessions, d)
		}
		return err
	})
	return out
}

// capText keeps a value to what the protocol allows, on a character border.
func capText(s string) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	for len(s) > agentprotocol.MaxDeviceText {
		s = strings.ToValidUTF8(s[:agentprotocol.MaxDeviceText], "")
	}
	return s
}

func (c *Client) readHost(parts ...string) string {
	b, err := os.ReadFile(c.host(parts...))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (c *Client) deviceHardware(out *agentprotocol.DeviceInventoryReport, fail func(string, error)) {
	h := &out.Hardware
	id := hostinfo.MachineIdentity(c.config.HostRoot)
	h.Vendor, h.Model, h.Serial, h.Disks = capText(id.Vendor), capText(id.Model), capText(id.Serial), []agentprotocol.DeviceDisk{}
	if id.BIOSVersion != "" {
		out.Attributes["firmware"] = capText(id.BIOSVersion)
	}
	for _, line := range fileLines(c.proc("cpuinfo")) {
		k, v, ok := strings.Cut(line, ":")
		switch k = strings.TrimSpace(k); {
		case !ok:
		case k == "processor":
			h.CPUs++
		case h.CPU == "" && (k == "model name" || k == "Model" || k == "cpu model"):
			h.CPU = capText(v)
		}
	}
	for _, line := range fileLines(c.proc("meminfo")) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "MemTotal:" {
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			h.MemoryBytes = kb << 10
		}
	}
	disks, err := hostinfo.Disks(c.config.HostRoot)
	fail("disks", err)
	for _, d := range disks {
		if len(h.Disks) >= agentprotocol.MaxDeviceDisks {
			out.Truncated = true
			break
		}
		h.Disks = append(h.Disks, agentprotocol.DeviceDisk{Name: capText(d.Name), Model: capText(strings.TrimSpace(d.Vendor + " " + d.Model)), SizeBytes: d.SizeBytes, Removable: d.Removable})
	}
	h.Battery = c.battery()
	h.Form = formOf(id.Vendor+" "+id.Model, c.readHost("sys", "class", "dmi", "id", "chassis_type"), h.Battery != nil)
}

// battery is the computer's own battery, not a mouse's.
func (c *Client) battery() *agentprotocol.DeviceBattery {
	base := []string{"sys", "class", "power_supply"}
	entries, err := os.ReadDir(c.host(base...))
	if err != nil {
		return nil
	}
	for _, e := range entries {
		read := func(name string) string { return c.readHost(append(slices.Clone(base), e.Name(), name)...) }
		if read("type") != "Battery" || read("scope") == "Device" || read("present") == "0" {
			continue
		}
		number := func(name string) int64 { n, _ := strconv.ParseInt(read(name), 10, 64); return n }
		b := &agentprotocol.DeviceBattery{Percent: int(min(max(number("capacity"), 0), 100)), State: strings.ToLower(capText(read("status")))}
		for _, kind := range []string{"energy", "charge"} {
			if full, design := number(kind+"_full"), number(kind+"_full_design"); full > 0 && design > 0 {
				b.HealthPercent = int(min(full*100/design, 100))
				break
			}
		}
		return b
	}
	return nil
}

// secureBoot reads the firmware's SecureBoot variable: four bytes of
// attributes, then 1 when it is on. A computer started without UEFI has
// none, which is off.
func (c *Client) secureBoot() string {
	if _, err := os.Stat(c.host("sys", "firmware")); err != nil {
		return agentprotocol.SecurityUnknown
	}
	if _, err := os.Stat(c.host("sys", "firmware", "efi")); errors.Is(err, os.ErrNotExist) {
		return agentprotocol.SecurityOff
	}
	b, err := os.ReadFile(c.host("sys", "firmware", "efi", "efivars", "SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"))
	switch {
	case err != nil || len(b) != 5:
		return agentprotocol.SecurityUnknown
	case b[4] == 1:
		return agentprotocol.SecurityOn
	}
	return agentprotocol.SecurityOff
}

// diskEncryption says whether the mounted disks are on dm-crypt: all of
// them, some or none. The boot partitions, which firmware must read, do not
// count; removable disks and what is not a disk do not either.
func (c *Client) diskEncryption() string {
	encrypted, plain, known := 0, 0, false
	seen := map[string]bool{}
	for _, line := range fileLines(c.proc("1", "mountinfo")) {
		f := strings.Fields(line)
		dash := slices.Index(f, "-")
		if dash < 6 || dash+2 >= len(f) {
			continue
		}
		point, kind, source := f[4], f[dash+1], f[dash+2]
		if point == "/" && (kind == "overlay" || kind == "zfs" || kind == "tmpfs") {
			// Their encryption, if any, does not show here.
			return agentprotocol.SecurityUnknown
		}
		if point == "/boot" || strings.HasPrefix(point, "/boot/") || point == "/efi" || kind == "squashfs" || kind == "iso9660" || !strings.HasPrefix(source, "/dev/") {
			continue
		}
		name := c.blockName(f[2], source)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if strings.HasPrefix(name, "loop") || c.removable(name) {
			continue
		}
		if point == "/" {
			known = true
		}
		if c.onCrypt(name, 0) {
			encrypted++
		} else {
			plain++
		}
	}
	switch {
	case !known:
		return agentprotocol.SecurityUnknown
	case plain == 0:
		return agentprotocol.SecurityOn
	case encrypted == 0:
		return agentprotocol.SecurityOff
	}
	return agentprotocol.SecurityPartial
}

// blockName is the kernel's name of a mounted block device: by its number,
// or, for file systems such as btrfs that have none, by its path.
func (c *Client) blockName(number, source string) string {
	if target, err := os.Readlink(c.host("sys", "dev", "block", number)); err == nil {
		return filepath.Base(target)
	}
	base := filepath.Base(source)
	if _, err := os.Stat(c.host("sys", "class", "block", base)); err == nil {
		return base
	}
	entries, _ := os.ReadDir(c.host("sys", "class", "block"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dm-") && c.readHost("sys", "class", "block", e.Name(), "dm", "name") == base {
			return e.Name()
		}
	}
	return ""
}

func (c *Client) onCrypt(name string, depth int) bool {
	if depth > 8 {
		return false
	}
	if strings.HasPrefix(c.readHost("sys", "class", "block", name, "dm", "uuid"), "CRYPT-") {
		return true
	}
	// A volume is encrypted when everything under it is.
	below, _ := os.ReadDir(c.host("sys", "class", "block", name, "slaves"))
	for _, s := range below {
		if !c.onCrypt(s.Name(), depth+1) {
			return false
		}
	}
	return len(below) > 0
}

func (c *Client) removable(name string) bool {
	if c.readHost("sys", "class", "block", name, "removable") == "1" {
		return true
	}
	// A partition's disk is the directory above it.
	target, err := filepath.EvalSymlinks(c.host("sys", "class", "block", name))
	if err != nil {
		return false
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(target), "removable"))
	return strings.TrimSpace(string(b)) == "1"
}

func (c *Client) deviceInterfaces(out *agentprotocol.DeviceInventoryReport) error {
	list, err := networkInterfaces()
	if err != nil {
		return errors.New("The network interfaces cannot be read")
	}
	for _, i := range list {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(out.Interfaces) >= agentprotocol.MaxDeviceNICs {
			out.Truncated = true
			break
		}
		n := agentprotocol.DeviceInterface{Name: capText(i.Name), MAC: i.HardwareAddr.String(), Up: i.Flags&net.FlagUp != 0, Addresses: []string{}}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && !p.Addr().IsLinkLocalUnicast() && len(n.Addresses) < 100 {
				n.Addresses = append(n.Addresses, p.String())
			}
		}
		out.Interfaces = append(out.Interfaces, n)
	}
	return nil
}

func (c *Client) deviceServices(ctx context.Context, out *agentprotocol.DeviceInventoryReport) error {
	files, err := c.hostCommand(ctx, "systemctl", "list-unit-files", "--type=service", "--no-legend", "--no-pager", "--plain")
	if err != nil && files == "" {
		return errors.New("systemd did not list the services")
	}
	units, _ := c.hostCommand(ctx, "systemctl", "list-units", "--type=service", "--state=active", "--no-legend", "--no-pager", "--plain")
	found := map[string]agentprotocol.DeviceService{}
	for _, line := range strings.Split(files, "\n") {
		if f := strings.Fields(line); len(f) >= 2 && strings.HasSuffix(f[0], ".service") && !strings.HasSuffix(f[0], "@.service") {
			found[f[0]] = agentprotocol.DeviceService{Name: capText(f[0]), Enabled: strings.HasPrefix(f[1], "enabled")}
		}
	}
	for _, line := range strings.Split(units, "\n") {
		if f := strings.Fields(line); len(f) >= 3 && strings.HasSuffix(f[0], ".service") {
			s := found[f[0]]
			s.Name, s.Active = capText(f[0]), true
			found[f[0]] = s
		}
	}
	for _, s := range found {
		out.Services = append(out.Services, s)
	}
	slices.SortFunc(out.Services, func(a, b agentprotocol.DeviceService) int { return strings.Compare(a.Name, b.Name) })
	if len(out.Services) > agentprotocol.MaxDeviceServices {
		out.Services, out.Truncated = out.Services[:agentprotocol.MaxDeviceServices], true
	}
	return nil
}

// loginSession is somebody signed in, as systemd-logind has it.
type loginSession struct {
	ID, Name, Type, Display string
	UID, Leader             int
	Active, Remote          bool
	Since                   time.Time
}

func (s loginSession) graphical() bool {
	return s.Type == "x11" || s.Type == "wayland" || s.Type == "mir"
}

// loginSessions lists people's sessions: not the sign-in screen's, nor
// background ones.
func (c *Client) loginSessions(ctx context.Context) ([]loginSession, error) {
	list, err := c.hostCommand(ctx, "loginctl", "list-sessions", "--no-legend", "--no-pager")
	if err != nil {
		return nil, errors.New("systemd did not list who is signed in")
	}
	out := []loginSession{}
	for _, line := range strings.Split(list, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !sessionID(f[0]) || len(out) >= agentprotocol.MaxDeviceSessions {
			continue
		}
		text, err := c.hostCommand(ctx, "loginctl", "show-session", f[0], "--no-pager", "--timestamp=unix",
			"-p", "Name", "-p", "User", "-p", "Type", "-p", "Class", "-p", "Active", "-p", "Remote", "-p", "Display", "-p", "Leader", "-p", "Timestamp")
		if err != nil {
			// systemd before 247 has no --timestamp.
			if text, err = c.hostCommand(ctx, "loginctl", "show-session", f[0], "--no-pager",
				"-p", "Name", "-p", "User", "-p", "Type", "-p", "Class", "-p", "Active", "-p", "Remote", "-p", "Display", "-p", "Leader"); err != nil {
				continue // It ended meanwhile.
			}
		}
		v := map[string]string{}
		for _, l := range strings.Split(text, "\n") {
			if k, x, ok := strings.Cut(l, "="); ok {
				v[k] = strings.TrimSpace(x)
			}
		}
		if v["Class"] != "user" || v["Name"] == "" {
			continue
		}
		s := loginSession{ID: f[0], Name: v["Name"], Type: v["Type"], Display: v["Display"], Active: v["Active"] == "yes", Remote: v["Remote"] == "yes"}
		s.UID, err = strconv.Atoi(v["User"])
		if err != nil {
			continue
		}
		s.Leader, _ = strconv.Atoi(v["Leader"])
		if n, err := strconv.ParseInt(strings.TrimPrefix(v["Timestamp"], "@"), 10, 64); err == nil && n > 0 {
			s.Since = time.Unix(n, 0).UTC()
		}
		out = append(out, s)
	}
	return out, nil
}

func sessionID(s string) bool {
	return len(s) <= 32 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") == ""
}
