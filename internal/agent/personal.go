package agent

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"wemanageit/internal/agentprotocol"
)

// A personal device (docs/DEVICES.md): Core refuses work for it, and the
// agent refuses the same work again, whatever reaches it.

func (c *Client) personalFile() string {
	return filepath.Join(filepath.Dir(c.config.StateFile), "personal-device")
}

// loadPersonal reads the mark a restart must not lose. One that cannot be
// read counts as set.
func (c *Client) loadPersonal() {
	if c.config.StateFile == "" {
		return
	}
	_, err := os.Lstat(c.personalFile())
	c.personal.Store(err == nil || !errors.Is(err, os.ErrNotExist))
}

// setPersonal stores and applies what Core says this device is. Only Core
// takes the mark away, with a task its pinned key signed.
func (c *Client) setPersonal(yes bool) error {
	if yes == c.personal.Load() {
		return nil
	}
	if !yes {
		c.mu.RLock()
		pinned := c.identity.TaskKey != ""
		c.mu.RUnlock()
		if !pinned {
			return errors.New("This agent has no task key pinned, so it stays a personal device. Enrol it again")
		}
		if err := os.Remove(c.personalFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("The agent could not store that")
		}
		c.personal.Store(false)
		return nil
	}
	// It holds from now, even if it cannot be stored.
	c.personal.Store(true)
	if _, err := c.observer().apply([]byte(agentprotocol.ObserveOff)); err != nil {
		slog.Error("Collection could not be stopped on a personal device", "error", err)
	}
	if err := os.WriteFile(c.personalFile(), []byte("This is a personal device.\n"), 0o600); err != nil {
		return errors.New("The agent refuses the work from now on, but could not store that")
	}
	return nil
}

// personalRefuses says why a personal device does not do a task, or nil. A
// tunnel is decided where it opens: only an agreed screen's does.
func (c *Client) personalRefuses(task agentprotocol.Task) error {
	if !c.personal.Load() || agentprotocol.PersonalTunnel(task) {
		return nil
	}
	return agentprotocol.PersonalRefuses(task)
}
