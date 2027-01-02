package agentprotocol

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Device management (docs/DEVICES.md): what Core asks an agent about the
// computer it runs on. A DeviceTask's body is a DeviceRequest: a command
// from the list below with typed arguments. No command carries a shell
// command line, so an agent for another operating system answers the same
// commands its own way.
const DeviceTask = "device"

// DeviceSchema is the newest version of the command schema this build
// speaks. An agent answers a newer one with the version it speaks, and Core
// asks again with that.
const DeviceSchema = 1

// Device commands.
const (
	DeviceCapabilitiesRead = "capabilities.read"
	DeviceInventoryRead    = "inventory.read"
	DeviceAssistStart      = "assist.start"
	DeviceAssistRead       = "assist.read"
	DeviceAssistStop       = "assist.stop"
	// DeviceOwnershipWrite tells the agent whether this is a personal
	// device, so that it refuses the same work Core does (PersonalRefuses).
	DeviceOwnershipWrite = "ownership.write"
	// Windows Update: its history and who decides when updates install, and
	// changing who does (DeviceUpdatePolicy).
	DeviceUpdatesRead  = "updates.read"
	DeviceUpdatesWrite = "updates.policy.write"
)

// Agent profiles. A server agent stays connected and offers what it was
// started with. A workstation agent is for a computer somebody works on: it
// checks in now and then, and refuses every kind of work that would show
// Core somebody's files, screen or habits unless its own options allow it.
const (
	ProfileServer      = "server"
	ProfileWorkstation = "workstation"
)

// WorkstationRestartNotice is how long before a restart the people signed in
// to a workstation are told.
const WorkstationRestartNotice = 5 * time.Minute

// Shares are what a workstation may tell Core beyond its hardware, system
// and security state (-share). Core cannot widen them.
const (
	SharePackages   = "packages"
	ShareServices   = "services"
	ShareSessions   = "sessions"
	ShareNetwork    = "network"
	ShareCompliance = "compliance"
	ShareContainers = "containers"
)

// Shares in the order they are shown, and what a workstation shares when
// nothing is chosen.
var (
	Shares        = []string{SharePackages, ShareServices, ShareSessions, ShareNetwork, ShareCompliance, ShareContainers}
	DefaultShares = []string{SharePackages, ShareServices}
)

// ParseShares reads a comma-separated -share list; "none" shares nothing.
func ParseShares(value string) (out []string, bad string) {
	out = []string{}
	for _, s := range strings.Split(value, ",") {
		s = strings.TrimSpace(s)
		switch {
		case s == "" || s == "none":
		case !slices.Contains(Shares, s):
			return nil, s
		case !slices.Contains(out, s):
			out = append(out, s)
		}
	}
	return out, ""
}

// DeviceRequest is one device command.
type DeviceRequest struct {
	Schema    int             `json:"schema"`
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// Device answer states.
const (
	DeviceOK = "ok"
	// DeviceUnsupported: this agent does not know the command or the schema.
	DeviceUnsupported = "unsupported"
	// DeviceRefused: the agent's own options, or the person at the device,
	// said no.
	DeviceRefused = "refused"
	DeviceFailed  = "failed"
)

// DeviceResponse answers a DeviceRequest. Schema is the newest version the
// agent speaks; Code says why in a word for programs, Message for people.
type DeviceResponse struct {
	Schema  int             `json:"schema"`
	State   string          `json:"state"`
	Code    string          `json:"code,omitempty"`
	Message string          `json:"message,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// DeviceCapability is one command an agent knows, and whether it would run
// it now.
type DeviceCapability struct {
	Command string `json:"command"`
	Version int    `json:"version"`
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason,omitempty"`
}

// DeviceCapabilities answers DeviceCapabilitiesRead.
type DeviceCapabilities struct {
	Schema       int    `json:"schema"`
	OSFamily     string `json:"osFamily"`
	Architecture string `json:"architecture"`
	Profile      string `json:"profile"`
	// Packaging is the package manager behind updates: apt, dnf, zypper,
	// apk or pacman here, others on other systems; empty when none is known.
	Packaging string             `json:"packaging"`
	Shares    []string           `json:"shares"`
	Commands  []DeviceCapability `json:"commands"`
	// Personal is whether the agent holds itself to a personal device's
	// rules.
	Personal bool `json:"personal"`
}

// Limits of a device inventory.
const (
	MaxDevicePackages = 20000
	MaxDeviceServices = 2000
	MaxDeviceSessions = 100
	MaxDeviceDisks    = 100
	MaxDeviceNICs     = 200
	MaxDeviceText     = 300
)

// DeviceInventoryReport answers DeviceInventoryRead. It names nothing that only
// one operating system has: what is particular to one goes in Attributes.
type DeviceInventoryReport struct {
	Schema      int               `json:"schema"`
	CollectedAt time.Time         `json:"collectedAt"`
	OSFamily    string            `json:"osFamily"`
	Profile     string            `json:"profile"`
	System      DeviceSystem      `json:"system"`
	Hardware    DeviceHardware    `json:"hardware"`
	Security    DeviceSecurity    `json:"security"`
	Interfaces  []DeviceInterface `json:"interfaces"`
	Packages    []DevicePackage   `json:"packages"`
	Services    []DeviceService   `json:"services"`
	Sessions    []DeviceSession   `json:"sessions"`
	Attributes  map[string]string `json:"attributes"`
	// Windows is set on a Windows computer only.
	Windows *DeviceWindows `json:"windows,omitempty"`
	// Withheld are the sections the agent keeps to itself (Shares); Errors
	// why a section could not be read.
	Withheld  []string          `json:"withheld"`
	Errors    map[string]string `json:"errors"`
	Truncated bool              `json:"truncated"`
}

type DeviceSystem struct {
	Name          string    `json:"name"`
	Distribution  string    `json:"distribution"`
	Version       string    `json:"version"`
	Kernel        string    `json:"kernel"`
	Architecture  string    `json:"architecture"`
	BootTime      time.Time `json:"bootTime"`
	UptimeSeconds int64     `json:"uptimeSeconds"`
	RestartNeeded bool      `json:"restartNeeded"`
	RestartWhy    []string  `json:"restartWhy"`
}

type DeviceHardware struct {
	Vendor string `json:"vendor"`
	Model  string `json:"model"`
	Serial string `json:"serial"`
	// Form is laptop, desktop, server, virtual or empty.
	Form        string         `json:"form"`
	CPU         string         `json:"cpu"`
	CPUs        int            `json:"cpus"`
	MemoryBytes int64          `json:"memoryBytes"`
	Disks       []DeviceDisk   `json:"disks"`
	Battery     *DeviceBattery `json:"battery,omitempty"`
}

type DeviceDisk struct {
	Name      string `json:"name"`
	Model     string `json:"model"`
	SizeBytes int64  `json:"sizeBytes"`
	Removable bool   `json:"removable"`
}

// DeviceBattery is the battery's charge, and its health: how much of its
// designed capacity is left.
type DeviceBattery struct {
	Percent       int    `json:"percent"`
	State         string `json:"state"`
	HealthPercent int    `json:"healthPercent"`
}

// Security states.
const (
	SecurityOn      = "on"
	SecurityOff     = "off"
	SecurityPartial = "partial"
	SecurityUnknown = "unknown"
)

type DeviceSecurity struct {
	DiskEncryption string `json:"diskEncryption"`
	SecureBoot     string `json:"secureBoot"`
}

type DeviceInterface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac"`
	Up        bool     `json:"up"`
	Addresses []string `json:"addresses"`
}

type DevicePackage struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Publisher string `json:"publisher,omitempty"`
}

// WindowsPackagesFile is the one file in a Windows agent's answer to the
// task "packages", which holds WindowsPackages.
const WindowsPackagesFile = "windows.json"

// WindowsPackages is what Core checks a Windows computer for known
// vulnerabilities by.
type WindowsPackages struct {
	Edition  string `json:"edition"`
	Release  string `json:"release"`
	Build    int    `json:"build"`
	Revision int    `json:"revision"`
	Server   bool   `json:"server"`
	Core     bool   `json:"core"`
	// Arch is the agent's, as Go names it.
	Arch string `json:"arch"`
	// Withheld is set when a workstation does not share its programs.
	Withheld bool            `json:"withheld"`
	Programs []DevicePackage `json:"programs"`
}

type DeviceService struct {
	Name string `json:"name"`
	// Title is the name people see, where the system has one; Account who
	// the service runs as.
	Title   string `json:"title,omitempty"`
	Account string `json:"account,omitempty"`
	Active  bool   `json:"active"`
	Enabled bool   `json:"enabled"`
}

// DeviceSession is somebody signed in. Kind is graphical, terminal or
// remote.
type DeviceSession struct {
	User   string     `json:"user"`
	Kind   string     `json:"kind"`
	Active bool       `json:"active"`
	Since  *time.Time `json:"since,omitempty"`
}

var deviceID = regexp.MustCompile(`^[0-9a-f-]{36}$`)

// DeviceAssist asks the person at the device whether somebody may see (or
// use) their screen, and shares it when they agree. There is no way to
// start without that answer.
type DeviceAssist struct {
	ID string `json:"id"`
	// Requester and Reason are shown in the question.
	Requester string `json:"requester"`
	Reason    string `json:"reason"`
	// Control also lets the requester use the mouse and keyboard.
	Control bool `json:"control"`
	// Recorded tells the person the session is recorded.
	Recorded       bool `json:"recorded"`
	ConsentSeconds int  `json:"consentSeconds"`
	Minutes        int  `json:"minutes"`
}

// Limits of remote assistance.
const (
	MinAssistConsent = 15
	MaxAssistConsent = 300
	MaxAssistMinutes = 240
)

// Valid says whether the request can be shown and kept to.
func (a DeviceAssist) Valid() bool {
	return deviceID.MatchString(a.ID) && a.Requester != "" && len(a.Requester) <= 120 && a.Reason != "" && len(a.Reason) <= 300 &&
		a.ConsentSeconds >= MinAssistConsent && a.ConsentSeconds <= MaxAssistConsent && a.Minutes >= 1 && a.Minutes <= MaxAssistMinutes
}

// DeviceAssistState is a session as the device has it. Port and Password
// reach the shared screen on the device's loopback, through the agent.
type DeviceAssistState struct {
	ID       string    `json:"id"`
	Active   bool      `json:"active"`
	User     string    `json:"user,omitempty"`
	Port     int       `json:"port,omitempty"`
	Password string    `json:"password,omitempty"`
	EndsAt   time.Time `json:"endsAt"`
	// Ended says why it ended: stopped (at the device), closed (the one
	// connection to the screen ended), requested (by
	// Core), time, or failed.
	Ended string `json:"ended,omitempty"`
}
