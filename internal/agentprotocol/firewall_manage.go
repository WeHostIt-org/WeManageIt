package agentprotocol

import (
	"time"

	"wemanageit/internal/fwrules"
)

// Host firewall changes (Firewall Management, phase FW5). The agent keeps
// WeManageIt's rules in their own nftables table (fwrules.Table) and only
// ever replaces that table, atomically, through "nft -f -". It refuses
// every change unless started with -firewall-manage, which Core cannot turn
// on. Agents that predate these tasks answer "Unknown agent operation" and
// Core says to upgrade. None of them is a task a Server waiting for
// approval may answer.
const (
	// FirewallApplyTask applies a rule set (body FirewallApplyRequest). The
	// agent validates every token, checks the management paths against the
	// resulting ruleset, saves the table it replaces, runs "nft -c" and
	// then "nft -f", and restores the saved table by itself unless
	// FirewallConfirmTask arrives within the window.
	FirewallApplyTask = "firewall-apply"
	// FirewallConfirmTask keeps an applied change (body FirewallChangeRequest).
	// It reaches the agent through a task Core sends after the change, over
	// a connection that may predate it (established connections always
	// pass), so the agent also opens a new connection to Core before it
	// keeps the change. It proves the agent reaches Core; it says nothing
	// about SSH or anyone else's path to the Server.
	FirewallConfirmTask = "firewall-confirm"
	// FirewallRollbackTask restores the saved table now (body
	// FirewallChangeRequest).
	FirewallRollbackTask = "firewall-rollback"
)

// Confirmation windows, in seconds: what Core may ask and the agent's own
// ceiling, whatever Core asks.
const (
	MinConfirmSeconds = 30
	MaxConfirmSeconds = 600
)

// FirewallApplyRequest is the body of a FirewallApplyTask. Ruleset nil
// removes WeManageIt's table. ScriptDigest is fwrules.ScriptDigest of the
// script the preview showed; the agent renders the rule set itself and
// refuses when its script differs. PreviousDigest is the digest of the
// table the preview replaced (fwrules.Digest, or "absent" or "foreign");
// the agent refuses when the table changed since. Probes are the
// management paths Core checked; the agent checks them again with its own.
type FirewallApplyRequest struct {
	ChangeID       string           `json:"changeId"`
	Ruleset        *fwrules.Ruleset `json:"ruleset"`
	ScriptDigest   string           `json:"scriptDigest"`
	PreviousDigest string           `json:"previousDigest"`
	WindowSeconds  int              `json:"windowSeconds"`
	Probes         []fwrules.Probe  `json:"probes"`
	// Cut also ends the connections that are open, by making the kernel
	// forget them: each then has to pass the rules like a new one. Isolating
	// a Server asks for it. An agent that does not know it leaves Core
	// without Keep below, so it is never asked.
	Cut bool `json:"cut,omitempty"`
}

// Apply results.
const (
	ApplyApplied     = "applied"     // loaded; waiting for confirmation until Until
	ApplyUnchanged   = "unchanged"   // the table already is the rule set; nothing loaded
	ApplyRefused     = "refused"     // not loaded: a check failed (Message, Blocked)
	ApplyFailed      = "failed"      // nft refused it, or it did not read back; the table is as before
	ApplyBusy        = "busy"        // another change waits for confirmation
	ApplyUnavailable = "unavailable" // the agent may not change the firewall (Message says why)
)

// FirewallApplyResult answers a FirewallApplyTask.
type FirewallApplyResult struct {
	State   string            `json:"state"`
	Message string            `json:"message,omitempty"`
	Blocked []fwrules.Blocked `json:"blocked"`
	// Until is when the agent restores the saved table unless confirmed.
	Until *time.Time `json:"until,omitempty"`
	// PreviousDigest is the table the change replaced.
	PreviousDigest string `json:"previousDigest,omitempty"`
	Digest         string `json:"digest,omitempty"`
}

// FirewallChangeRequest is the body of a confirm or rollback task.
type FirewallChangeRequest struct {
	ChangeID string `json:"changeId"`
}

// Confirm and rollback results.
const (
	ChangeConfirmed  = "confirmed"
	ChangeRolledBack = "rolled_back"
	ChangeUnknown    = "unknown"
	ChangeFailed     = "failed"
)

// FirewallChangeResult answers a confirm or rollback task.
type FirewallChangeResult struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// ManagedState is WeManageIt's table on a host, in a FirewallState.
type ManagedState struct {
	// Writable is set when the agent may change the firewall
	// (-firewall-manage, -host-root, the host's network namespace and nft);
	// Message says what is missing otherwise.
	Writable bool   `json:"writable"`
	Message  string `json:"message,omitempty"`
	// Engine is where WeManageIt's rules are: empty is its own nftables
	// table. Engines are the ones this agent can write now; an agent that
	// sends none knows only the table.
	Engine  string   `json:"engine,omitempty"`
	Engines []string `json:"engines,omitempty"`
	// Present is set when the table exists; Readable when it is exactly
	// what WeManageIt writes (otherwise it was changed by hand, and Digest
	// is "foreign").
	Present  bool             `json:"present"`
	Readable bool             `json:"readable"`
	Ruleset  *fwrules.Ruleset `json:"ruleset,omitempty"`
	Digest   string           `json:"digest"`
	// Pending is a change waiting for confirmation.
	Pending *ManagedPending `json:"pending,omitempty"`
	// Confirmed is the last change confirmed, LastRollback the last change
	// the agent restored the saved table for.
	Confirmed    string           `json:"confirmed,omitempty"`
	LastRollback *ManagedRollback `json:"lastRollback,omitempty"`
	// Keep are the paths the agent itself needs, which it keeps open
	// whatever Core sends: to Core and to DNS. Isolating a Server is written
	// around them.
	Keep []fwrules.Probe `json:"keep,omitempty"`
}

// ManagedPending is a change waiting for confirmation.
type ManagedPending struct {
	ChangeID string    `json:"changeId"`
	Until    time.Time `json:"until"`
}

// ManagedRollback is a change the agent rolled back, when and why; OK is
// false when restoring failed and the agent removed the table instead.
type ManagedRollback struct {
	ChangeID string    `json:"changeId"`
	At       time.Time `json:"at"`
	Reason   string    `json:"reason"`
	OK       bool      `json:"ok"`
}
