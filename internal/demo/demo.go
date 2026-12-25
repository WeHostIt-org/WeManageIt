// Package demo runs Core as a public demo (WMI_DEMO=on, docs/DEMO.md): a
// complete WeManageIt over invented data that anyone may look around in
// and nobody can change.
//
// What keeps it safe, from the outside in:
//
//   - Gate answers only reads the API contract lists, refuses every other
//     method and every operation in refused (sockets, relays, credentials,
//     anything that would reach another system), drops cookies and keys, and
//     limits each visitor's rate.
//   - The database is read-only (platform.SetDatabaseReadOnly): PostgreSQL
//     refuses a write whichever handler tries it.
//   - No background work starts and no execution runs: StartLeader is never
//     called.
//   - Seal stops the process reaching the network and starting programs.
//     The deployment adds the outer wall: a network without a way out
//     (compose.demo.yaml).
//   - The servers are simulated in this process (Simulator); no agent can
//     connect, as enrolment is a write.
//   - The vault's key is made at start and never stored, and every value in
//     the sample data is invented.
//
// The sample data is made afresh each time a demo starts, in a database
// that holds nothing else (Prepare refuses any other), and the demo starts
// again on its own schedule; no request can cause either.
package demo

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is how a demo runs, from WMI_DEMO_* (docs/DEMO.md).
type Config struct {
	// Reset is how long the sample data is kept before the demo starts
	// again with a fresh copy; 0 keeps it until Core restarts.
	Reset time.Duration
	// Rate is how many API requests a minute one visitor may make.
	Rate int
	// Link is where the banner's button leads, "" for no button.
	Link string
	// Sandbox says this is the sample data an administrator opened inside
	// their own WeManageIt, not a public demo.
	Sandbox bool
}

// Enabled reports whether WMI_DEMO asks for a demo.
func Enabled() (bool, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("WMI_DEMO"))) {
	case "", "off", "false", "0":
		return false, nil
	case "on", "true", "1":
		return true, nil
	}
	return false, errors.New("WMI_DEMO must be on or off")
}

// FromEnv reads the demo's settings.
func FromEnv() (Config, error) {
	c := Config{Reset: 6 * time.Hour, Rate: 600}
	if v := os.Getenv("WMI_DEMO_RESET_HOURS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 168 {
			return c, errors.New("WMI_DEMO_RESET_HOURS must be between 0 (never) and 168")
		}
		c.Reset = time.Duration(n) * time.Hour
	}
	if v := os.Getenv("WMI_DEMO_RATE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 30 || n > 6000 {
			return c, errors.New("WMI_DEMO_RATE must be between 30 and 6000 requests a minute")
		}
		c.Rate = n
	}
	if v := os.Getenv("WMI_DEMO_LINK"); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return c, fmt.Errorf("WMI_DEMO_LINK must be an https address")
		}
		c.Link = u.String()
	}
	c.Sandbox = os.Getenv("WMI_DEMO_SANDBOX") == "on"
	return c, nil
}

// Status is what GET /api/auth/status says about a demo, for its banner.
type Status struct {
	// ResetsAt is when the sample data is next made afresh.
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	Link     string     `json:"link,omitempty"`
	Sandbox  bool       `json:"sandbox,omitempty"`
}

// StatusAt is the demo's status when it started at start.
func (c Config) StatusAt(start time.Time) Status {
	s := Status{Link: c.Link, Sandbox: c.Sandbox}
	if c.Reset > 0 {
		at := start.Add(c.Reset).UTC().Truncate(time.Second)
		s.ResetsAt = &at
	}
	return s
}
