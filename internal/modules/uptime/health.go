package uptime

import (
	"bufio"
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/probe"
)

// Core's own network (docs/design/status-monitoring.md §7.4). Core checks
// a few independent canaries every 30 seconds. When most of them fail, or
// at least 30 % of Core's checks (5 at least) fail within a minute while
// agents report those monitors up, Core's network is degraded: down
// transitions resting only on Core's own checks are suspended and one
// uptime_core alert covers it. Two clean minutes end it.
//
// Only checks that at least two agents saw up count as failing (consensus
// never lets fewer overrule Core). Degraded mode that rests on canaries
// alone, with no agent corroborating it, raises a critical alert and holds
// Core's own downs for at most canaryCap; after that they count again.

// DefaultCanaries are the canaries a new Core checks: its default gateway,
// two public DNS resolvers over TCP and its own public URL.
var DefaultCanaries = []string{"gateway", "1.1.1.1:53", "9.9.9.9:53", "public"}

const (
	canaryEvery    = 30 * time.Second
	degradedWindow = time.Minute
	degradedClean  = 2 * time.Minute
	degradedMin    = 5
	// canaryCap is how long degraded mode resting on canaries alone holds
	// Core's own downs.
	canaryCap = 15 * time.Minute
)

// Canary is one canary's latest check. Skipped canaries (no default
// gateway found, no public URL set) do not count.
type Canary struct {
	Target    string    `json:"target"`
	Up        bool      `json:"up"`
	Skipped   bool      `json:"skipped"`
	Message   string    `json:"message"`
	LatencyMs int       `json:"latencyMs"`
	At        time.Time `json:"at"`
}

// coreCheck is one of Core's own checks in the last minute: whether it
// failed while the agents' quorum said up.
type coreCheck struct {
	at      time.Time
	monitor string
	bad     bool
}

// health follows canaries and Core's checks, and decides degraded mode.
// Every method takes the time, so tests drive it with a fake clock.
type health struct {
	mu       sync.Mutex
	canaries []Canary
	checks   []coreCheck
	degraded bool
	since    time.Time
	clean    time.Time
	// affected counts monitors only agents could check when it began.
	affected int
	// evidence is set once agents corroborated this degraded spell (Core's
	// checks failing while they saw those monitors up); without it the
	// spell rests on canaries alone, and capped ends its hold after
	// canaryCap.
	evidence bool
	capped   bool
}

// HealthState is Core's network state as the Vantage points page shows it.
type HealthState struct {
	Degraded bool       `json:"degraded"`
	Since    *time.Time `json:"since"`
	// CleanSince is when the conditions last cleared while degraded.
	CleanSince *time.Time `json:"cleanSince"`
	Canaries   []Canary   `json:"canaries"`
	// Checks and Failing are Core's checks in the last minute and those
	// that failed while agents said the monitor was up.
	Checks  int `json:"checks"`
	Failing int `json:"failing"`
	// CanariesOnly is set while the degraded spell rests on canaries alone;
	// HoldUntil is when Core's own downs count again (Capped once passed).
	CanariesOnly bool       `json:"canariesOnly"`
	HoldUntil    *time.Time `json:"holdUntil"`
	Capped       bool       `json:"capped"`
}

// observe records one of Core's checks.
func (h *health) observe(at time.Time, monitor string, failedWhileAgentsUp bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checks = append(h.checks, coreCheck{at, monitor, failedWhileAgentsUp})
	h.trim(at)
}

func (h *health) trim(now time.Time) {
	cut := 0
	for cut < len(h.checks) && now.Sub(h.checks[cut].at) > degradedWindow {
		cut++
	}
	if cut > 0 {
		h.checks = slices.Clone(h.checks[cut:])
	}
}

// setCanaries records the latest canary checks.
func (h *health) setCanaries(list []Canary) {
	h.mu.Lock()
	h.canaries = list
	h.mu.Unlock()
}

// canariesFailing says whether most of the counted canaries fail.
func canariesFailing(list []Canary) bool {
	n, failed := 0, 0
	for _, c := range list {
		if c.Skipped {
			continue
		}
		n++
		if !c.Up {
			failed++
		}
	}
	return n > 0 && failed*2 > n
}

// evaluate decides degraded mode at now. It reports whether Core just
// entered it (with how many monitors only agents could check) or left it.
func (h *health) evaluate(now time.Time) (entered, left bool, affected int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.trim(now)
	bad := 0
	monitors := map[string]bool{}
	for _, c := range h.checks {
		if c.bad {
			bad++
			monitors[c.monitor] = true
		}
	}
	byChecks := bad >= degradedMin && bad*10 >= 3*len(h.checks)
	failing := canariesFailing(h.canaries) || byChecks
	switch {
	case !h.degraded && failing:
		h.degraded, h.since, h.clean, h.affected = true, now, time.Time{}, len(monitors)
		h.evidence, h.capped = byChecks, false
		return true, false, h.affected
	case h.degraded && failing:
		h.clean = time.Time{}
		if byChecks {
			h.evidence, h.capped = true, false
		}
	case h.degraded && h.clean.IsZero():
		h.clean = now
	case h.degraded && now.Sub(h.clean) >= degradedClean:
		h.degraded, h.since, h.clean, h.evidence, h.capped = false, time.Time{}, time.Time{}, false, false
		return false, true, 0
	}
	return false, false, 0
}

// expire ends the hold of a degraded spell resting on canaries alone once
// it lasted canaryCap, and reports when it does.
func (h *health) expire(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.degraded || h.evidence || h.capped || now.Sub(h.since) < canaryCap {
		return false
	}
	h.capped = true
	return true
}

// isDegraded says whether Core's network is degraded and its own downs
// are held.
func (h *health) isDegraded() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.degraded && !h.capped
}

func (h *health) state() HealthState {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := HealthState{Degraded: h.degraded, Canaries: slices.Clone(h.canaries), Checks: len(h.checks)}
	if s.Canaries == nil {
		s.Canaries = []Canary{}
	}
	for _, c := range h.checks {
		if c.bad {
			s.Failing++
		}
	}
	if h.degraded {
		since := h.since
		s.Since = &since
		if !h.evidence {
			until := h.since.Add(canaryCap)
			s.CanariesOnly, s.HoldUntil, s.Capped = true, &until, h.capped
		}
		if !h.clean.IsZero() {
			clean := h.clean
			s.CleanSince = &clean
		}
	}
	return s
}

// validCanary checks a canary setting: gateway, public, host:port (TCP) or
// an http(s) URL.
func validCanary(c string) error {
	switch {
	case c == "gateway" || c == "public":
		return nil
	case strings.HasPrefix(c, "http://") || strings.HasPrefix(c, "https://"):
		if u, err := url.Parse(c); err != nil || u.Host == "" || len(c) > 2048 {
			return fmt.Errorf("canary %q is not a valid address", c)
		}
		return nil
	}
	host, port, err := net.SplitHostPort(c)
	if p, perr := strconv.Atoi(port); err != nil || perr != nil || host == "" || p < 1 || p > 65535 || len(c) > 300 {
		return fmt.Errorf("canary %q is not gateway, public, host:port or an http(s) address", c)
	}
	return nil
}

// checkCanary checks one canary within 5 seconds: the gateway by ping,
// host:port by a TCP connection, and URLs (public: Core's public URL) by
// any HTTP answer.
func (m *Module) checkCanary(ctx context.Context, target, public string, now time.Time) Canary {
	c := Canary{Target: target, At: now}
	spec := probe.Spec{TimeoutMs: 5000, AcceptedStatusCodes: []string{"100-599"}}
	switch {
	case target == "gateway":
		gw := defaultGateway()
		if gw == "" {
			c.Skipped, c.Message = true, "No default gateway found"
			return c
		}
		spec.Type, spec.Hostname = "ping", gw
		c.Target = "gateway " + gw
	case target == "public":
		if public == "" {
			c.Skipped, c.Message = true, "No public URL is set"
			return c
		}
		spec.Type, spec.URL = "http", public
		c.Target = "public URL " + public
	case strings.Contains(target, "://"):
		spec.Type, spec.URL = "http", target
	default:
		host, port, _ := net.SplitHostPort(target)
		p, _ := strconv.Atoi(port)
		spec.Type, spec.Hostname, spec.Port = "port", host, p
	}
	env := m.Env
	r := probe.Run(ctx, &spec, &env)
	c.Up, c.Message, c.LatencyMs = r.Up, truncate(r.Message, 300), int(r.Latency/time.Millisecond)
	return c
}

// defaultGateway reads Linux's routing table for the default route's
// gateway; elsewhere it finds none and the canary is skipped.
func defaultGateway() string {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 || fields[1] != "00000000" || fields[2] == "00000000" {
			continue
		}
		b, err := hex.DecodeString(fields[2])
		if err != nil || len(b) != 4 {
			continue
		}
		return net.IPv4(b[3], b[2], b[1], b[0]).String()
	}
	return ""
}
