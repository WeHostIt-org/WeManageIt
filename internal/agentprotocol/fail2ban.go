package agentprotocol

import "time"

// Fail2ban tasks: Fail2banStatusTask reads a server's jails and banned
// addresses through fail2ban-client, read-only; Fail2banActionTask bans or
// unbans one address in one jail (body Fail2banAction). Both run fixed
// fail2ban-client commands on the host (-host-root) or, when the host has
// none, in a running Fail2ban container.
const (
	Fail2banStatusTask = "fail2ban-status"
	Fail2banActionTask = "fail2ban-action"
)

// Fail2ban states.
const (
	Fail2banOK           = "ok"
	Fail2banNotInstalled = "not_installed"
	Fail2banNotRunning   = "not_running"
	Fail2banUnavailable  = "unavailable"
	Fail2banError        = "error"
)

// Fail2banStatus answers a Fail2banStatusTask.
type Fail2banStatus struct {
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
	// Mode is "host" or "container:<name>".
	Mode      string         `json:"mode,omitempty"`
	Message   string         `json:"message,omitempty"`
	Jails     []Fail2banJail `json:"jails"`
	Truncated bool           `json:"truncated,omitempty"`
	CheckedAt time.Time      `json:"checkedAt"`
}

// Fail2banJail is one jail with its counters, settings (nil when
// fail2ban-client did not say) and currently banned addresses.
type Fail2banJail struct {
	Name          string        `json:"name"`
	CurrentFailed int           `json:"currentFailed"`
	TotalFailed   int64         `json:"totalFailed"`
	CurrentBanned int           `json:"currentBanned"`
	TotalBanned   int64         `json:"totalBanned"`
	BanTime       *int          `json:"banTime,omitempty"`
	FindTime      *int          `json:"findTime,omitempty"`
	MaxRetry      *int          `json:"maxRetry,omitempty"`
	Bans          []Fail2banBan `json:"bans"`
}

// Fail2banBan is a banned address, with when its ban started and ends
// when Fail2ban (1.0 or later) reports it.
type Fail2banBan struct {
	Address  string     `json:"address"`
	BannedAt *time.Time `json:"bannedAt,omitempty"`
	EndsAt   *time.Time `json:"endsAt,omitempty"`
}

// Fail2banAction is the body of a Fail2banActionTask: Op is "ban" or
// "unban".
type Fail2banAction struct {
	Op      string `json:"op"`
	Jail    string `json:"jail"`
	Address string `json:"address"`
}

// Fail2banActionResult answers a Fail2banActionTask.
type Fail2banActionResult struct {
	OK      bool   `json:"ok"`
	Output  string `json:"output,omitempty"`
	Message string `json:"message,omitempty"`
}
