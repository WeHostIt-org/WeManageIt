package agentprotocol

// Host collectors (docs/HOST-HEALTH.md): what an agent may read about its
// server besides the basic metrics. Core and the agent share this list, so
// the settings page says exactly what each one reads and the agent refuses
// names it does not know.

// HostCollector describes one collector.
type HostCollector struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Reads says, in plain words, what is read on the server, and Needs what
	// has to be there ("" for nothing).
	Reads string `json:"reads"`
	Needs string `json:"needs"`
	// DefaultOn collectors run until someone turns them off.
	DefaultOn bool `json:"defaultOn"`
	// IntervalS is the default time between two readings and MinIntervalS
	// the shortest allowed.
	IntervalS    int `json:"intervalSeconds"`
	MinIntervalS int `json:"minIntervalSeconds"`
	// MaxSeries is the most series the collector may send; more are dropped
	// and counted in wmi_host_collector_dropped_series.
	MaxSeries int `json:"maxSeries"`
}

// HostCollectors are the collectors, in the order they are shown.
var HostCollectors = []HostCollector{
	{"smart", "Disk Health", "SMART health, wear, temperature and error counts of each disk, by running smartctl. Sleeping disks are not woken.", "smartmontools on the server, and the agent installed as the system service with -host-root", true, 1800, 300, 400},
	{"storage", "Arrays and Pools", "The state of software RAID, ZFS pools and datasets, Btrfs devices and the Unraid array. Runs zpool and zfs where they are installed.", "-host-root for ZFS and Unraid", true, 300, 60, 500},
	{"mounts", "Mounts", "Which filesystems are mounted read-only, and which entries of /etc/fstab are not mounted.", "-host-root to compare with /etc/fstab", true, 300, 60, 200},
	{"cpu", "CPU Speed and Throttling", "The current speed of each CPU, and how often CPUs slowed down because of heat.", "", true, 60, 60, 260},
	{"sensors", "Temperatures, Fans and Power", "The sensors the kernel knows (/sys/class/hwmon).", "", true, 60, 60, 300},
	{"memory", "Memory Pressure", "Swapping, and processes the kernel stopped because memory ran out.", "", true, 60, 60, 10},
	{"network", "Network Links", "The state and speed of each network interface, and how full the connection tracking table is.", "", true, 60, 60, 140},
	{"systemd", "Services", "Failed systemd units and how often services restarted. Changes are also sent as log lines.", "systemd, and -host-root", true, 60, 60, 260},
	{"timesync", "Time Sync", "Whether the clock is synchronized and how far it is off.", "Linux", true, 60, 60, 5},
	{"updates", "Updates and Restarts", "How many package updates are pending, how many are security updates, and whether the server needs a restart. Uses the package lists already on the server.", "-host-root", true, 3600, 900, 10},
	{"processes", "Top Processes", "The names of the processes that use the most CPU, memory and disk, with their container. Never their command lines.", "", false, 60, 60, 200},
	{"certificates", "Certificate Files", "The expiry date and name of the certificates in the folders you list. Private keys are never kept or sent.", "-host-root, and folders to look in", false, 3600, 900, 100},
	{"ipmi", "Server Hardware Sensors", "The sensors of the server's management controller, by running ipmitool.", "ipmitool on the server, and -host-root", false, 300, 60, 200},
	{"gpu", "NVIDIA GPUs", "Use, memory, temperature and power of each GPU, by running nvidia-smi.", "The NVIDIA driver on the server, and -host-root", false, 60, 60, 80},
}

// HostCollectorNamed returns the collector called name.
func HostCollectorNamed(name string) (HostCollector, bool) {
	for _, c := range HostCollectors {
		if c.Name == name {
			return c, true
		}
	}
	return HostCollector{}, false
}

// HostCollect is one collector an agent runs, as "observe.config" says.
type HostCollect struct {
	Name     string `json:"name"`
	Interval int    `json:"intervalSeconds"`
}

// Limits of the host collectors' settings.
const (
	// DefaultHostCPUPercent is the share of one CPU the collectors may use.
	DefaultHostCPUPercent = 5
	MaxHostCPUPercent     = 50
	MaxHostIntervalS      = 86400
	// MaxCertificatePaths bounds the folders the certificates collector
	// looks in.
	MaxCertificatePaths = 20
	// HostSampleS is how often a collector's latest values are sent, so they
	// stay current between two readings.
	HostSampleS = 60
)

// States of a collector on a server (label state of
// wmi_host_collector_state).
const (
	CollectorOK           = "ok"
	CollectorNotInstalled = "not_installed" // the program it needs is missing
	CollectorNoAccess     = "no_access"     // the agent may not read it
	CollectorNothing      = "nothing"       // nothing of the kind on this server
	CollectorError        = "error"
)
