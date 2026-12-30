package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/uptime"
)

// monitorCheckLimit ends a monitor's check that a step waits for; the
// step's own timeout may end it sooner.
const monitorCheckLimit = 10 * time.Minute

// monitorChecks runs the uptime monitors of check steps beside the engine's
// passes: a browser journey takes longer than a pass may.
type monitorChecks struct {
	mu      sync.Mutex
	running map[string]*monitorCheck
}

type monitorCheck struct {
	cancel context.CancelFunc
	done   bool
	res    uptime.Probed
	err    error
}

// start runs a monitor's check under ref, unless it already runs.
func (c *monitorChecks) start(ctx context.Context, ref, monitor string, run func(context.Context, string) (uptime.Probed, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[ref] != nil {
		return
	}
	// The check outlives the pass that started it, with its tenant.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), monitorCheckLimit)
	k := &monitorCheck{cancel: cancel}
	c.running[ref] = k
	go func() {
		defer cancel()
		res, err := run(ctx, monitor)
		c.mu.Lock()
		defer c.mu.Unlock()
		k.res, k.err, k.done = res, err, true
	}()
	// A result nobody reads (its run ended, or another Core took over) is
	// dropped.
	time.AfterFunc(2*monitorCheckLimit, func() { c.stop(ref) })
}

// read takes a finished check's result; it is handed over once.
func (c *monitorChecks) read(ref string) (uptime.Probed, error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := c.running[ref]
	if k == nil || !k.done {
		return uptime.Probed{}, nil, false
	}
	delete(c.running, ref)
	return k.res, k.err, true
}

func (c *monitorChecks) stop(ref string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if k := c.running[ref]; k != nil {
		k.cancel()
		delete(c.running, ref)
	}
}

// monitorOutcome is a step's outcome from its monitor's check, with the
// page's picture as evidence.
func monitorOutcome(w recovery.Work, res uptime.Probed, err error) recovery.Outcome {
	var no uptime.ErrNoProbe
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return recovery.Outcome{State: "failed", Message: "The step's uptime monitor no longer exists"}
	case errors.As(err, &no):
		return recovery.Outcome{State: "failed", Message: no.Error()}
	case errors.Is(err, context.DeadlineExceeded):
		return recovery.Outcome{State: "failed", Message: "The monitor's check did not end in time"}
	case err != nil:
		return recovery.Outcome{State: "failed", Message: "The monitor's check could not run"}
	}
	link := "#monitor/" + w.Step.Monitor
	state, words := "failed", res.Name+" is down"
	if res.Up {
		state, words = "succeeded", res.Name+" is up"
	}
	words += fmt.Sprintf(" (%d ms)", res.Latency.Milliseconds())
	if res.Message != "" {
		words += ": " + res.Message
	}
	text := words
	if w.Drill {
		text += ". The monitor checks the address it is set to, which may not be the drill target"
	}
	return recovery.Outcome{State: state, Message: words, Evidence: []recovery.Evidence{{Kind: "monitor", Text: text, Link: link,
		Image: res.Picture, Monitor: w.Step.Monitor, Private: res.Private}}}
}
