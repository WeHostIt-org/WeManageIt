package agentprotocol

// DeviceWindows is what only a Windows computer has (docs/WINDOWS.md). A nil
// answer is one that Windows did not give.
type DeviceWindows struct {
	Edition string `json:"edition"`
	// Release is the version people know, such as 25H2; Build and Revision
	// say which updates it has.
	Release          string `json:"release"`
	Build            int    `json:"build"`
	Revision         int    `json:"revision"`
	Server           bool   `json:"server"`
	Core             bool   `json:"core"`
	DomainController bool   `json:"domainController"`
	// Domain is empty when the computer has not joined one.
	Domain string `json:"domain"`
	// ExtendedUpdates: Microsoft's paid security updates after the end of
	// support are on.
	ExtendedUpdates bool                     `json:"extendedUpdates"`
	Volumes         []WindowsVolume          `json:"volumes"`
	BitLocker       []WindowsBitLocker       `json:"bitlocker"`
	TPM             *WindowsTPM              `json:"tpm"`
	Defender        *WindowsDefender         `json:"defender"`
	Antivirus       []WindowsAntivirus       `json:"antivirus"`
	Firewall        map[string]WindowsFWZone `json:"firewall"`
	// Administrators are the members of the local group.
	Administrators   []string `json:"administrators"`
	AccountControl   *bool    `json:"accountControl"`
	RemoteDesktop    *bool    `json:"remoteDesktop"`
	RemoteDesktopNLA *bool    `json:"remoteDesktopNla"`
	SMB1             *bool    `json:"smb1"`
	Roles            []string `json:"roles"`
	// Updates is who decides when updates install.
	Updates *WindowsUpdatePolicy `json:"updates"`
}

// Who decides when Windows installs updates: Windows itself, by its own
// schedule, or Core, through patch runs.
const (
	UpdatesByWindows = "windows"
	UpdatesByCore    = "core"
)

// WindowsUpdatePolicy is how a computer's updates are decided. Managers are
// others that manage them, such as WSUS or Group Policy; Core then leaves
// the switch alone.
type WindowsUpdatePolicy struct {
	Decides  string   `json:"decides"`
	Managers []string `json:"managers"`
	// Server is the WSUS server, when there is one.
	Server string `json:"server"`
}

// WindowsUpdates answers DeviceUpdatesRead.
type WindowsUpdates struct {
	Policy  WindowsUpdatePolicy    `json:"policy"`
	History []WindowsUpdateHistory `json:"history"`
}

// WindowsUpdateHistory is one installation: State is installed, partly,
// failed, cancelled or running.
type WindowsUpdateHistory struct {
	Title   string `json:"title"`
	At      string `json:"at"`
	State   string `json:"state"`
	Removed bool   `json:"removed"`
	Why     string `json:"why"`
}

type WindowsVolume struct {
	Drive      string `json:"drive"`
	Label      string `json:"label"`
	FileSystem string `json:"fileSystem"`
	SizeBytes  int64  `json:"sizeBytes"`
	FreeBytes  int64  `json:"freeBytes"`
}

type WindowsBitLocker struct {
	Drive string `json:"drive"`
	// State is on, off or unknown.
	State       string `json:"state"`
	RecoveryKey bool   `json:"recoveryKey"`
}

type WindowsTPM struct {
	Present bool   `json:"present"`
	Ready   bool   `json:"ready"`
	Version string `json:"version"`
}

type WindowsDefender struct {
	Enabled  bool `json:"enabled"`
	RealTime bool `json:"realTime"`
	Tamper   bool `json:"tamper"`
	// Mode is Normal, or Passive and others beside another antivirus.
	Mode          string `json:"mode"`
	Definitions   string `json:"definitions"`
	DefinitionsAt string `json:"definitionsAt"`
	LastScanAt    string `json:"lastScanAt"`
}

type WindowsAntivirus struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Current bool   `json:"current"`
}

// WindowsFWZone is the firewall for one kind of network: domain, private or
// public.
type WindowsFWZone struct {
	Enabled bool   `json:"enabled"`
	Inbound string `json:"inbound"`
}
