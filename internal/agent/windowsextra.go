package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/winps"
)

// extra reports whether a live command is about accounts, roles, programs
// or what a role serves.
func extra(what string) bool {
	return !slices.Contains([]string{agentprotocol.LiveServices, agentprotocol.LiveTasks, agentprotocol.LiveProcesses, agentprotocol.LiveEvents}, what)
}

// long reports whether a change takes more than a command may.
func long(to agentprotocol.LiveChange) bool {
	return to.What == agentprotocol.LiveRoles || to.What == agentprotocol.LivePrograms || to.What == agentprotocol.LiveSQL
}

// windowsWork is a long change, one at a time. It goes on when whoever
// asked is gone, and a restart of the agent forgets it.
type windowsWork struct {
	mu   sync.Mutex
	last *agentprotocol.LiveWork
}

// workLimit bounds a long change: a role may bring gigabytes.
const workLimit = 2 * time.Hour

func (w *windowsWork) start(to agentprotocol.LiveChange) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last != nil && w.last.State == "running" {
		return errors.New("The computer still works on another change: " + w.last.Name)
	}
	now := &agentprotocol.LiveWork{What: to.What, Action: to.Action, Name: to.Name, State: "running", Started: time.Now().UTC().Format(time.RFC3339)}
	w.last = now
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), workLimit)
		defer cancel()
		var out struct{ Text string }
		err := winps.Stream(ctx, "extrawork", to, func(line string) {
			if line = strings.TrimSpace(line); line != "" {
				w.mu.Lock()
				now.Text = line
				w.mu.Unlock()
			}
		}, &out)
		w.mu.Lock()
		defer w.mu.Unlock()
		now.State, now.Text, now.Ended = "done", out.Text, time.Now().UTC().Format(time.RFC3339)
		if err != nil {
			now.State, now.Text = "failed", err.Error()
		}
	}()
	return nil
}

// read is the last long change of a kind, or nil.
func (w *windowsWork) read(what string) *agentprotocol.LiveWork {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last == nil || w.last.What != what {
		return nil
	}
	now := *w.last
	return &now
}
