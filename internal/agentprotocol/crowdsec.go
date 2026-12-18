package agentprotocol

import "time"

// CrowdSec tasks: CrowdSecStatusTask reads a server's CrowdSec through
// fixed, read-only cscli commands (decisions, alerts, bouncers, machines,
// hub, allowlists, metrics and version); CrowdSecActionTask makes one
// change (body CrowdSecAction). Both run cscli on the host (-host-root) or,
// when the host has none, in the first running container whose image name
// contains crowdsec. The states are the Fail2ban ones.
const (
	CrowdSecStatusTask = "crowdsec-status"
	CrowdSecActionTask = "crowdsec-action"
)

// CrowdSec states.
const (
	CrowdSecOK           = "ok"
	CrowdSecNotInstalled = "not_installed"
	CrowdSecNotRunning   = "not_running"
	CrowdSecUnavailable  = "unavailable"
	CrowdSecError        = "error"
)

// CrowdSec action operations.
const (
	CrowdSecBan             = "ban"
	CrowdSecUnban           = "unban"
	CrowdSecAllowlistAdd    = "allowlist-add"
	CrowdSecAllowlistRemove = "allowlist-remove"
	CrowdSecHubUpgrade      = "hub-upgrade"
	CrowdSecBouncerAdd      = "bouncer-add"
	CrowdSecBouncerDelete   = "bouncer-delete"
	CrowdSecMachineDelete   = "machine-delete"
)

// CrowdSecStatus answers a CrowdSecStatusTask.
type CrowdSecStatus struct {
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
	// Mode is "host" or "container:<name>".
	Mode    string `json:"mode,omitempty"`
	Message string `json:"message,omitempty"`
	// LAPI reports that this server runs CrowdSec's Local API: only there
	// do bouncers, machines and allowlists list.
	LAPI      bool                    `json:"lapi"`
	Decisions []CrowdSecDecision      `json:"decisions"`
	Alerts    []CrowdSecAlert         `json:"alerts"`
	Bouncers  []CrowdSecBouncer       `json:"bouncers"`
	Machines  []CrowdSecMachine       `json:"machines"`
	Hub       []CrowdSecHubItem       `json:"hub"`
	Allowlist []CrowdSecAllowlist     `json:"allowlists"`
	Counts    []CrowdSecDecisionCount `json:"counts"`
	Truncated bool                    `json:"truncated,omitempty"`
	CheckedAt time.Time               `json:"checkedAt"`
}

// CrowdSecDecision is one active decision. Origin is crowdsec (own
// detection), cscli, CAPI (community blocklist), lists, console or
// another origin CrowdSec names.
type CrowdSecDecision struct {
	ID        int64      `json:"id"`
	Origin    string     `json:"origin"`
	Type      string     `json:"type"`
	Scope     string     `json:"scope"`
	Value     string     `json:"value"`
	Scenario  string     `json:"scenario"`
	Until     *time.Time `json:"until,omitempty"`
	Simulated bool       `json:"simulated,omitempty"`
	AlertID   int64      `json:"alertId,omitempty"`
	Country   string     `json:"country,omitempty"`
	ASName    string     `json:"asName,omitempty"`
}

// CrowdSecAlert is one alert: a scenario that fired for a source.
type CrowdSecAlert struct {
	ID          int64      `json:"id"`
	Scenario    string     `json:"scenario"`
	SourceScope string     `json:"sourceScope"`
	SourceValue string     `json:"sourceValue"`
	Country     string     `json:"country,omitempty"`
	ASName      string     `json:"asName,omitempty"`
	ASNumber    string     `json:"asNumber,omitempty"`
	EventsCount int        `json:"eventsCount"`
	Decisions   int        `json:"decisions"`
	MachineID   string     `json:"machineId,omitempty"`
	CreatedAt   *time.Time `json:"createdAt,omitempty"`
}

// CrowdSecBouncer is a bouncer registered with the Local API. Its key is
// never read.
type CrowdSecBouncer struct {
	Name      string     `json:"name"`
	IPAddress string     `json:"ipAddress,omitempty"`
	Type      string     `json:"type,omitempty"`
	Version   string     `json:"version,omitempty"`
	AuthType  string     `json:"authType,omitempty"`
	Valid     bool       `json:"valid"`
	LastPull  *time.Time `json:"lastPull,omitempty"`
}

// CrowdSecMachine is a machine (log processor) registered with the Local
// API. Its password is never read.
type CrowdSecMachine struct {
	MachineID     string     `json:"machineId"`
	IPAddress     string     `json:"ipAddress,omitempty"`
	Version       string     `json:"version,omitempty"`
	AuthType      string     `json:"authType,omitempty"`
	Validated     bool       `json:"validated"`
	LastHeartbeat *time.Time `json:"lastHeartbeat,omitempty"`
}

// CrowdSecHubItem is an installed hub item: a collection, scenario,
// parser or other kind.
type CrowdSecHubItem struct {
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Status          string `json:"status,omitempty"`
	LocalVersion    string `json:"localVersion,omitempty"`
	LatestVersion   string `json:"latestVersion,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Tainted         bool   `json:"tainted,omitempty"`
}

// CrowdSecAllowlist is a centralized allowlist (CrowdSec 1.6.8 and later).
type CrowdSecAllowlist struct {
	Name        string                  `json:"name"`
	Description string                  `json:"description,omitempty"`
	Items       []CrowdSecAllowlistItem `json:"items"`
}

// CrowdSecAllowlistItem is one value of an allowlist.
type CrowdSecAllowlistItem struct {
	Value      string     `json:"value"`
	Comment    string     `json:"comment,omitempty"`
	Expiration *time.Time `json:"expiration,omitempty"`
}

// CrowdSecDecisionCount is how many active decisions one reason (scenario
// or list), origin and action has, as cscli metrics counts them; it covers
// community blocklists, which decisions leave out.
type CrowdSecDecisionCount struct {
	Reason string `json:"reason"`
	Origin string `json:"origin"`
	Action string `json:"action"`
	Count  int    `json:"count"`
}

// CrowdSecAction is the body of a CrowdSecActionTask. Op is one of the
// CrowdSec action operations; the other fields are its arguments:
//   - ban: Scope (ip or range), Value, Duration (a Go duration), Type (ban,
//     captcha or throttle) and Reason;
//   - unban: Scope and Value, or DecisionID;
//   - allowlist-add and allowlist-remove: Name (the allowlist), Value and,
//     for add, Comment and Duration (how long the entry lasts, 0 forever);
//   - hub-upgrade: nothing;
//   - bouncer-add, bouncer-delete and machine-delete: Name.
type CrowdSecAction struct {
	Op         string `json:"op"`
	Scope      string `json:"scope,omitempty"`
	Value      string `json:"value,omitempty"`
	Duration   string `json:"duration,omitempty"`
	Type       string `json:"type,omitempty"`
	Reason     string `json:"reason,omitempty"`
	DecisionID int64  `json:"decisionId,omitempty"`
	Name       string `json:"name,omitempty"`
	Comment    string `json:"comment,omitempty"`
	// Except are hub items (kind:name) held against upgrades: hub-upgrade
	// then upgrades every other outdated item, leaving out the held ones
	// and the collections that include one.
	Except []string `json:"except,omitempty"`
}

// CrowdSecActionResult answers a CrowdSecActionTask. Secret is a new
// bouncer's API key (bouncer-add only): Core shows it once and keeps none.
type CrowdSecActionResult struct {
	OK      bool   `json:"ok"`
	Output  string `json:"output,omitempty"`
	Message string `json:"message,omitempty"`
	Secret  string `json:"secret,omitempty"`
}
