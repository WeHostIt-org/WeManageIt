package agentprotocol

// What a Windows server is for, and who may use the computer
// (docs/WINDOWS.md): more that the live commands read and change.
const (
	LiveUsers    = "users"
	LiveRoles    = "roles"
	LivePrograms = "programs"
	LiveIIS      = "iis"
	LiveHyperV   = "hyperv"
	LiveAD       = "ad"
	LiveSQL      = "sql"
)

func init() {
	for what, actions := range map[string][]string{
		LiveUsers:    {"create", "delete", "enable", "disable", "unlock", "password", "join", "leave"},
		LiveRoles:    {"install", "remove"},
		LivePrograms: {"upgrade"},
		// A site or pool is "site:Shop" or "pool:Shop".
		LiveIIS:    {"start", "stop", "recycle"},
		LiveHyperV: {"start", "shutdown", "off", "restart", "save", "pause", "resume", "checkpoint"},
		LiveAD:     {"enable", "disable", "unlock", "password", "join", "leave"},
		LiveSQL:    {"backup"},
	} {
		LiveActions[what] = actions
	}
}

// LiveWork is what takes longer than a command: the agent does one at a
// time, and the lists it belongs to say how it gets on.
type LiveWork struct {
	What   string `json:"what"`
	Action string `json:"action"`
	Name   string `json:"name"`
	// State is running, done or failed.
	State   string `json:"state"`
	Text    string `json:"text"`
	Started string `json:"started"`
	Ended   string `json:"ended,omitempty"`
}

// LiveUser is a local account.
type LiveUser struct {
	Name        string   `json:"name"`
	FullName    string   `json:"fullName"`
	Description string   `json:"description"`
	Enabled     bool     `json:"enabled"`
	Locked      bool     `json:"locked"`
	BuiltIn     bool     `json:"builtIn"`
	LastSignIn  string   `json:"lastSignIn"`
	PasswordSet string   `json:"passwordSet"`
	Groups      []string `json:"groups"`
}

type LiveGroup struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Members     []string `json:"members"`
}

// LiveRole is a role or feature of Windows Server.
type LiveRole struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Kind is role, service (a part of a role) or feature.
	Kind      string `json:"kind"`
	Installed bool   `json:"installed"`
	// Pending waits for a restart.
	Pending bool `json:"pending"`
}

// LiveProgram is a program with a newer version.
type LiveProgram struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Newer   string `json:"newer"`
	// From is winget or chocolatey.
	From   string `json:"from"`
	Pinned bool   `json:"pinned"`
}

type LiveSite struct {
	Name     string        `json:"name"`
	Running  bool          `json:"running"`
	Path     string        `json:"path"`
	Pool     string        `json:"pool"`
	Bindings []LiveBinding `json:"bindings"`
}

type LiveBinding struct {
	Address string `json:"address"`
	// Certificate is whom an https binding's certificate is for, and Until
	// when it ends.
	Certificate string `json:"certificate,omitempty"`
	Until       string `json:"until,omitempty"`
}

type LivePool struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Runtime string `json:"runtime"`
	Account string `json:"account"`
}

type LiveVM struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// State is running, off, saved, paused or changing.
	State       string   `json:"state"`
	CPU         int      `json:"cpu"`
	Processors  int      `json:"processors"`
	MemoryBytes int64    `json:"memoryBytes"`
	Started     string   `json:"started"`
	Generation  int      `json:"generation"`
	Checkpoints int      `json:"checkpoints"`
	Addresses   []string `json:"addresses"`
	Switches    []string `json:"switches"`
	// Replication is normal, warning or critical; empty without it.
	Replication string `json:"replication"`
}

// LiveDomain is the domain of a domain controller.
type LiveDomain struct {
	Name        string           `json:"name"`
	Forest      string           `json:"forest"`
	Level       string           `json:"level"`
	Controllers []LiveController `json:"controllers"`
	Partners    []LivePartner    `json:"partners"`
	Locked      int              `json:"locked"`
	Inactive    int              `json:"inactive"`
	Users       []LiveADUser     `json:"users"`
	// More is whether the domain has more than Users holds.
	More bool `json:"more"`
}

type LiveController struct {
	Name     string   `json:"name"`
	System   string   `json:"system"`
	Site     string   `json:"site"`
	ReadOnly bool     `json:"readOnly"`
	Jobs     []string `json:"jobs"`
}

// LivePartner is a controller this one copies changes from.
type LivePartner struct {
	Name        string `json:"name"`
	LastSuccess string `json:"lastSuccess"`
	Failures    int    `json:"failures"`
}

type LiveADUser struct {
	// Name is the sign-in name.
	Name            string   `json:"name"`
	FullName        string   `json:"fullName"`
	Path            string   `json:"path"`
	Enabled         bool     `json:"enabled"`
	Locked          bool     `json:"locked"`
	PasswordExpired bool     `json:"passwordExpired"`
	Protected       bool     `json:"protected"`
	LastSignIn      string   `json:"lastSignIn"`
	PasswordSet     string   `json:"passwordSet"`
	Groups          []string `json:"groups"`
}

type LiveSQLInstance struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Edition string `json:"edition"`
	Running bool   `json:"running"`
	// Problem is why its databases could not be read.
	Problem string `json:"problem"`
	// History is whether SQL Server let the agent read its backups.
	History   bool           `json:"history"`
	Databases []LiveDatabase `json:"databases"`
}

type LiveDatabase struct {
	Name string `json:"name"`
	// State is as SQL Server writes it, such as ONLINE or SUSPECT.
	State      string `json:"state"`
	Recovery   string `json:"recovery"`
	SizeBytes  int64  `json:"sizeBytes"`
	LastBackup string `json:"lastBackup"`
	LastLog    string `json:"lastLog"`
}
