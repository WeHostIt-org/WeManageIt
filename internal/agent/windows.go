package agent

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/winps"
)

// The agent on Windows (docs/WINDOWS.md). What Windows says about itself
// comes from the agent's own PowerShell scripts (internal/winps). This file
// builds everywhere, so that its tests do too.

// windows says whether this agent runs on Windows; tests set goos.
func (c *Client) windows() bool { return firstNonEmpty(c.goos, runtime.GOOS) == "windows" }

// windowsReport is the answer of inventory.ps1.
type windowsReport struct {
	System struct {
		Name         string
		Kernel       string
		BootTime     *time.Time
		RestartWhy   []string
		FilesWaiting bool
	}
	Hardware struct {
		Vendor, Model, Serial, Firmware, CPU string
		Chassis, CPUs                        int
		MemoryBytes                          int64
		Disks                                []agentprotocol.DeviceDisk
		Battery                              *agentprotocol.DeviceBattery
		UUID, BoardVendor, BoardName         string
		MachineID                            string
		MACs                                 []string
	}
	Windows struct {
		agentprotocol.DeviceWindows
		SecureBoot string
	}
	Packages []agentprotocol.DevicePackage
	Services []agentprotocol.DeviceService
	Errors   map[string]string
}

func (c *Client) readWindows(ctx context.Context, packages, services bool) (windowsReport, error) {
	var r windowsReport
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	err := winps.Run(ctx, "inventory", map[string]bool{"packages": packages, "services": services}, &r)
	return r, err
}

// windowsInventory is deviceInventory on Windows.
func (c *Client) windowsInventory(ctx context.Context, out *agentprotocol.DeviceInventoryReport, fail func(string, error)) {
	out.OSFamily = "windows"
	out.System.Architecture, out.System.RestartWhy, out.Hardware.Disks = runtime.GOARCH, []string{}, []agentprotocol.DeviceDisk{}
	out.Security = agentprotocol.DeviceSecurity{DiskEncryption: agentprotocol.SecurityUnknown, SecureBoot: agentprotocol.SecurityUnknown}
	for _, s := range agentprotocol.Shares {
		if !c.shares(s) && s != agentprotocol.ShareCompliance && s != agentprotocol.ShareContainers {
			out.Withheld = append(out.Withheld, s)
		}
	}
	r, err := c.readWindows(ctx, c.shares(agentprotocol.SharePackages), c.shares(agentprotocol.ShareServices))
	if err != nil {
		for _, section := range []string{"system", "disks", agentprotocol.SharePackages, agentprotocol.ShareServices} {
			fail(section, err)
		}
	}
	for section, text := range r.Errors {
		fail(section, errors.New(text))
	}
	w := r.Windows.DeviceWindows
	s := &out.System
	s.Name, s.Distribution, s.Version, s.Kernel = capText(r.System.Name), "windows", capText(w.Release), capText(r.System.Kernel)
	if w.Revision > 0 {
		s.Kernel = capText(r.System.Kernel + "." + strconv.Itoa(w.Revision))
	}
	if r.System.BootTime != nil {
		s.BootTime, s.UptimeSeconds = r.System.BootTime.UTC(), int64(out.CollectedAt.Sub(*r.System.BootTime)/time.Second)
	}
	for _, why := range r.System.RestartWhy {
		s.RestartWhy = append(s.RestartWhy, capText(why))
	}
	s.RestartNeeded = len(s.RestartWhy) > 0

	h := &out.Hardware
	h.Vendor, h.Model, h.Serial, h.CPU, h.CPUs, h.MemoryBytes, h.Battery = capText(r.Hardware.Vendor), capText(r.Hardware.Model), capText(r.Hardware.Serial), capText(r.Hardware.CPU), r.Hardware.CPUs, r.Hardware.MemoryBytes, r.Hardware.Battery
	if r.Hardware.Firmware != "" {
		out.Attributes["firmware"] = capText(r.Hardware.Firmware)
	}
	h.Disks = append(h.Disks, r.Hardware.Disks[:min(len(r.Hardware.Disks), agentprotocol.MaxDeviceDisks)]...)
	h.Form = formOf(r.Hardware.Vendor+" "+r.Hardware.Model, strconv.Itoa(r.Hardware.Chassis), h.Battery != nil)
	if h.Form == "desktop" && w.Server {
		h.Form = "server"
	}

	out.Security.SecureBoot = firstNonEmpty(r.Windows.SecureBoot, agentprotocol.SecurityUnknown)
	on, off := 0, 0
	for _, v := range w.BitLocker {
		switch v.State {
		case "on":
			on++
		case "off":
			off++
		}
	}
	switch {
	case on > 0 && off == 0:
		out.Security.DiskEncryption = agentprotocol.SecurityOn
	case on > 0:
		out.Security.DiskEncryption = agentprotocol.SecurityPartial
	case off > 0:
		out.Security.DiskEncryption = agentprotocol.SecurityOff
	case err == nil && w.Server:
		// Without the BitLocker feature its class is missing, and so is it.
		out.Security.DiskEncryption = agentprotocol.SecurityOff
	}
	// A workstation keeps its people's names unless it shares its sign-ins.
	if !c.shares(agentprotocol.ShareSessions) {
		w.Administrators = nil
	}
	if err == nil {
		out.Windows = &w
	}

	if c.shares(agentprotocol.ShareNetwork) {
		fail(agentprotocol.ShareNetwork, c.deviceInterfaces(out))
	}
	out.Packages = append(out.Packages, r.Packages...)
	if len(out.Packages) > agentprotocol.MaxDevicePackages {
		out.Packages, out.Truncated = out.Packages[:agentprotocol.MaxDevicePackages], true
	}
	out.Services = append(out.Services, r.Services...)
	if len(out.Services) > agentprotocol.MaxDeviceServices {
		out.Services, out.Truncated = out.Services[:agentprotocol.MaxDeviceServices], true
	}
	if c.shares(agentprotocol.ShareSessions) {
		list, err := windowsSessions()
		fail(agentprotocol.ShareSessions, err)
		out.Sessions = append(out.Sessions, list[:min(len(list), agentprotocol.MaxDeviceSessions)]...)
	}
}

// windowsHost answers the "host" tasks on Windows that are about the
// computer itself, in the form Linux answers them.
func (c *Client) windowsHost(ctx context.Context, action string) (any, error) {
	if action == "status" {
		var r struct {
			Kernel     string
			BootTime   time.Time
			RestartWhy []string
		}
		if err := winps.Run(ctx, "status", nil, &r); err != nil {
			return nil, err
		}
		return &hostinfo.Status{RunningKernel: r.Kernel, BootTime: r.BootTime, UptimeSeconds: time.Since(r.BootTime).Seconds(),
			RebootRequired: len(r.RestartWhy) > 0, RebootReasons: append([]string{}, r.RestartWhy...), RebootPackages: []string{}}, nil
	}
	if !slices.Contains([]string{"disks", "identity", "devices"}, action) {
		return nil, &hostinfo.Error{Status: 501, Message: "This is not available on Windows"}
	}
	r, err := c.recentWindows(ctx)
	if err != nil {
		return nil, err
	}
	switch action {
	case "disks":
		out := []hostinfo.Disk{}
		for _, d := range r.Hardware.Disks {
			out = append(out, hostinfo.Disk{Name: d.Name, Model: d.Model, SizeBytes: d.SizeBytes, Removable: d.Removable, Partitions: []hostinfo.Partition{}})
		}
		return out, nil
	case "identity":
		h := r.Hardware
		return hostinfo.Identity{Vendor: h.Vendor, Model: h.Model, Serial: h.Serial, SMBIOSUUID: h.UUID, BoardVendor: h.BoardVendor, BoardName: h.BoardName,
			BIOSVersion: h.Firmware, MachineID: h.MachineID, MACs: h.MACs}.Tidy(strconv.Itoa(h.Chassis)), nil
	}
	return []hostinfo.PCIDevice{}, nil
}

var windowsCache struct {
	sync.Mutex
	at   time.Time
	last windowsReport
}

// recentWindows is what Windows said about itself in the last minute: the
// scripts take seconds, and a page asks for several parts at once.
func (c *Client) recentWindows(ctx context.Context) (windowsReport, error) {
	windowsCache.Lock()
	defer windowsCache.Unlock()
	if time.Since(windowsCache.at) < time.Minute {
		return windowsCache.last, nil
	}
	r, err := c.readWindows(ctx, false, false)
	if err == nil {
		windowsCache.at, windowsCache.last = time.Now(), r
	}
	return r, err
}

// formOf is the kind of computer, by its maker's names and its SMBIOS
// chassis type.
func formOf(names, chassis string, battery bool) string {
	names = strings.ToLower(names)
	switch {
	case slices.ContainsFunc([]string{"qemu", "kvm", "vmware", "virtualbox", "innotek", "xen", "bochs", "virtual machine", "openstack", "bhyve", "parallels"}, func(v string) bool { return strings.Contains(names, v) }):
		return "virtual"
	case battery || slices.Contains([]string{"8", "9", "10", "14", "30", "31", "32"}, chassis):
		return "laptop"
	case slices.Contains([]string{"17", "23", "25", "28", "29"}, chassis):
		return "server"
	case chassis != "" && chassis != "0" && chassis != "1" && chassis != "2":
		return "desktop"
	}
	return ""
}
