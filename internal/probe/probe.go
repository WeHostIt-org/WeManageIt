// Package probe runs one uptime check of a monitor: an HTTP request, a TCP
// connection, a DNS query, a database login and so on. Core's uptime
// scheduler and agents with -uptime share it, so a check behaves the same
// from every vantage point. It has no server dependencies.
//
// The probe_lean build tag leaves out the checkers with heavy drivers:
// databases (MySQL, SQL Server, Oracle, PostgreSQL), MongoDB, Kafka, MQTT,
// JSON query and GameDig (which embed goja and their scripts). Agents are
// built with it, which keeps them about a quarter of the size; Core always
// has every checker. A lean agent reports the types it runs, and Core gives
// it only monitors of those types.
package probe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Result is the outcome of one check.
type Result struct {
	// Up is true when the check passed (before upside-down mode is
	// applied by Run).
	Up bool `json:"up"`
	// Latency is how long the check took, or the measured round trip
	// (ping, push).
	Latency time.Duration `json:"latency"`
	// Message says what was found: "200 OK", "keyword found", or the error.
	Message string `json:"message"`
	// Cert describes the TLS certificate the target served, when there was
	// one.
	Cert *Cert `json:"cert,omitempty"`
	// Response is the start of the response body, kept when the monitor
	// saves responses.
	Response []byte `json:"response,omitempty"`
	// Screenshot is a JPEG of the page (real browser).
	Screenshot []byte `json:"screenshot,omitempty"`
	// Retry is false when retries cannot help (Kuma's
	// retryOnlyOnStatusCodeFailure for a failed JSON query).
	NoRetry bool `json:"noRetry,omitempty"`
	// Journey is what each step of a journey did.
	Journey *JourneyResult `json:"journey,omitempty"`
}

// Cert is a served certificate chain's leaf and earliest expiry.
type Cert struct {
	Subject   string    `json:"subject"`
	Issuer    string    `json:"issuer"`
	Names     []string  `json:"names"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	// ChainNotAfter is the earliest expiry in the chain, intermediates
	// included.
	ChainNotAfter time.Time `json:"chainNotAfter"`
	// Valid is whether the chain verified against the system roots (or the
	// monitor's CA) for the requested name.
	Valid bool   `json:"valid"`
	Error string `json:"error,omitempty"`
}

// Checker runs one check of a monitor type. It returns a Result whose Up is
// false with the reason in Message for an expected failure, and an error
// only for a broken setting the monitor cannot run with.
type Checker func(ctx context.Context, s *Spec, env *Env) Result

var (
	mu       sync.RWMutex
	checkers = map[string]Checker{}
	// agentOnly types need a host: an agent runs them.
	agentOnly = map[string]bool{}
)

// Register adds a checker for a monitor type. Checkers register themselves
// from init.
func Register(kind string, c Checker) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := checkers[kind]; ok {
		panic("probe: " + kind + " registered twice")
	}
	checkers[kind] = c
}

// RegisterAgentOnly marks a type that only an agent can run (system
// services, PM2, Tailscale).
func RegisterAgentOnly(kind string, c Checker) {
	Register(kind, c)
	mu.Lock()
	agentOnly[kind] = true
	mu.Unlock()
}

// Types lists the registered monitor types.
func Types() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(checkers))
	for k := range checkers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Known says whether kind is a registered type.
func Known(kind string) bool {
	mu.RLock()
	defer mu.RUnlock()
	_, ok := checkers[kind]
	return ok
}

// AgentOnly says whether only an agent can run kind.
func AgentOnly(kind string) bool {
	mu.RLock()
	defer mu.RUnlock()
	return agentOnly[kind]
}

// ErrUnsupported is returned in a Result message for a type this process
// cannot run.
var ErrUnsupported = errors.New("this monitor type is not supported here")

// Run checks s once within its timeout and applies upside-down mode.
func Run(ctx context.Context, s *Spec, env *Env) Result {
	if env == nil {
		env = &Env{}
	}
	mu.RLock()
	c := checkers[s.Type]
	mu.RUnlock()
	if c == nil {
		return Result{Message: fmt.Sprintf("%s: %v", s.Type, ErrUnsupported)}
	}
	timeout := s.Timeout()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ctx = withGuard(ctx, &dialGuard{allowMetadata: s.AllowMetadata})
	start := time.Now()
	var r Result
	func() {
		defer func() {
			if p := recover(); p != nil {
				r = Result{Message: fmt.Sprintf("check failed unexpectedly: %v", p)}
			}
		}()
		r = c(ctx, s, env)
	}()
	if r.Latency == 0 {
		r.Latency = time.Since(start)
	}
	if !r.Up && ctx.Err() != nil && !strings.Contains(r.Message, "timed out") {
		r.Message = fmt.Sprintf("timed out after %s: %s", timeout.Round(time.Millisecond), r.Message)
	}
	if s.UpsideDown {
		r.Up = !r.Up
		if r.Up {
			r.Message = "upside down: " + r.Message
		}
	}
	return r
}

// fail is a failed Result with a formatted message.
func fail(format string, args ...any) Result {
	return Result{Message: fmt.Sprintf(format, args...)}
}

// ok is a passed Result.
func ok(format string, args ...any) Result {
	return Result{Up: true, Message: fmt.Sprintf(format, args...)}
}

// AcceptedStatus says whether code matches the accepted codes: single codes
// ("200") and ranges ("200-299"). Empty means 200-299.
func AcceptedStatus(code int, accepted []string) bool {
	if len(accepted) == 0 {
		accepted = []string{"200-299"}
	}
	for _, a := range accepted {
		a = strings.TrimSpace(a)
		lo, hi, isRange := strings.Cut(a, "-")
		var l, h int
		if _, err := fmt.Sscanf(lo, "%d", &l); err != nil {
			continue
		}
		h = l
		if isRange {
			if _, err := fmt.Sscanf(hi, "%d", &h); err != nil {
				continue
			}
		}
		if code >= l && code <= h {
			return true
		}
	}
	return false
}

// ValidAccepted checks an accepted-codes list.
func ValidAccepted(accepted []string) error {
	for _, a := range accepted {
		lo, hi, isRange := strings.Cut(strings.TrimSpace(a), "-")
		var l, h int
		if _, err := fmt.Sscanf(lo, "%d", &l); err != nil || l < 100 || l > 999 {
			return fmt.Errorf("accepted status code %q is not a code or range like 200-299", a)
		}
		if isRange {
			if _, err := fmt.Sscanf(hi, "%d", &h); err != nil || h < l || h > 999 {
				return fmt.Errorf("accepted status code %q is not a code or range like 200-299", a)
			}
		}
	}
	return nil
}

// Validate checks the settings Run needs for s's type.
func Validate(s *Spec) error {
	if !Known(s.Type) {
		return fmt.Errorf("unknown monitor type %q", s.Type)
	}
	if v, ok := validators[s.Type]; ok {
		return v(s)
	}
	return nil
}

var validators = map[string]func(*Spec) error{}

// RegisterValidator adds setting checks for a type.
func RegisterValidator(kind string, v func(*Spec) error) {
	mu.Lock()
	defer mu.Unlock()
	validators[kind] = v
}

// need returns an error naming the first empty field.
func need(pairs ...string) error {
	for i := 0; i+1 < len(pairs); i += 2 {
		if strings.TrimSpace(pairs[i+1]) == "" {
			return fmt.Errorf("%s is required", pairs[i])
		}
	}
	return nil
}

func oneOf(name, v string, allowed ...string) error {
	if v == "" || slices.Contains(allowed, v) {
		return nil
	}
	return fmt.Errorf("%s must be one of %s", name, strings.Join(allowed, ", "))
}
