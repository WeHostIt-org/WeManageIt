package agentprotocol

// What runs on a Windows computer now (docs/WINDOWS.md): its services,
// scheduled tasks, processes and event logs, read and changed at once
// instead of from the last inventory.
const (
	DeviceLiveRead  = "live.read"
	DeviceLiveWrite = "live.write"
)

// What a live command is about.
const (
	LiveServices  = "services"
	LiveTasks     = "tasks"
	LiveProcesses = "processes"
	LiveEvents    = "events"
)

// LiveActions are what can be done with each. A start type is an action of
// its own.
var LiveActions = map[string][]string{
	LiveServices:  {"start", "stop", "restart", "automatic", "delayed", "manual", "disabled"},
	LiveTasks:     {"run", "stop", "enable", "disable"},
	LiveProcesses: {"end"},
}

// LiveQuery is the argument of DeviceLiveRead; the rest is for events, and
// Text also finds people in a domain.
type LiveQuery struct {
	What string `json:"what"`
	Log  string `json:"log,omitempty"`
	// Levels are critical, error, warning and information; none is all.
	Levels []string `json:"levels,omitempty"`
	Source string   `json:"source,omitempty"`
	ID     int      `json:"id,omitempty"`
	Text   string   `json:"text,omitempty"`
	// Hours is how far back; 0 is everything the log has.
	Hours int `json:"hours,omitempty"`
	// Before is the record to go on from, for older ones.
	Before int64 `json:"before,omitempty"`
}

// LiveChange is the argument of DeviceLiveWrite. Name is a service's name, a
// task's path or a process' ID; Started is when that process started, since
// Windows gives IDs again.
type LiveChange struct {
	What    string `json:"what"`
	Name    string `json:"name"`
	Action  string `json:"action"`
	Started string `json:"started,omitempty"`
	// Value is the group of join and leave, and the full name of a new
	// account. Secret is a new password; nothing keeps or logs it.
	Value  string `json:"value,omitempty"`
	Secret string `json:"secret,omitempty"`
}

// Live answers DeviceLiveRead: the list that was asked for.
type Live struct {
	Services  []LiveService `json:"services,omitempty"`
	Tasks     []LiveTask    `json:"tasks,omitempty"`
	Processes []LiveProcess `json:"processes,omitempty"`
	Events    []LiveEvent   `json:"events,omitempty"`
	// Logs are the computer's event logs that have something in them.
	Logs []string `json:"logs,omitempty"`
	// Searched is how many events a text was looked for in.
	Searched int `json:"searched,omitempty"`
	// Older is the record to go on from, 0 when there are no more.
	Older int64 `json:"older,omitempty"`

	Users  []LiveUser  `json:"users,omitempty"`
	Groups []LiveGroup `json:"groups,omitempty"`
	Roles  []LiveRole  `json:"roles,omitempty"`
	// Has names what the server runs that has a list of its own: iis,
	// hyperv, ad and sql.
	Has       []string          `json:"has,omitempty"`
	Programs  []LiveProgram     `json:"programs,omitempty"`
	Managers  []string          `json:"managers,omitempty"`
	Sites     []LiveSite        `json:"sites,omitempty"`
	Pools     []LivePool        `json:"pools,omitempty"`
	VMs       []LiveVM          `json:"vms,omitempty"`
	Domain    *LiveDomain       `json:"domain,omitempty"`
	Instances []LiveSQLInstance `json:"instances,omitempty"`
	Work      *LiveWork         `json:"work,omitempty"`
}

type LiveService struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// State is running, stopped, paused, starting or stopping.
	State string `json:"state"`
	// Start is automatic, delayed, manual or disabled.
	Start   string `json:"start"`
	Account string `json:"account"`
	PID     int    `json:"pid"`
}

type LiveTask struct {
	Path        string `json:"path"`
	Description string `json:"description"`
	// State is ready, running, queued or disabled.
	State   string `json:"state"`
	Account string `json:"account"`
	// Highest is whether it runs with all of the account's rights.
	Highest bool     `json:"highest"`
	Does    []string `json:"does"`
	When    []string `json:"when"`
	LastRun string   `json:"lastRun"`
	// Result is the last run's code; 0 is success.
	Result  int64  `json:"result"`
	NextRun string `json:"nextRun"`
}

type LiveProcess struct {
	PID     int    `json:"pid"`
	Parent  int    `json:"parent"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Account string `json:"account"`
	Started string `json:"started"`
	// CPU is the share of the whole computer, in percent.
	CPU         float64 `json:"cpu"`
	MemoryBytes int64   `json:"memoryBytes"`
	Session     int     `json:"session"`
}

type LiveEvent struct {
	Record int64  `json:"record"`
	At     string `json:"at"`
	// Level is critical, error, warning, information or verbose.
	Level  string `json:"level"`
	Source string `json:"source"`
	ID     int    `json:"id"`
	Text   string `json:"text"`
	// Audit is success or failure for a security audit.
	Audit string `json:"audit,omitempty"`
}
