package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// The IDs of accepted tasks are kept until their deadlines in a file next to
// the identity, so a captured signed task cannot be replayed after the agent
// restarts (Security 18). Signed tasks expire at their deadline (at most
// about a day), which bounds the file.

// maxSeen bounds the file; past it the entries closest to their deadline go.
const maxSeen = 20000

// seenFile is where accepted task IDs are kept.
func (c *Client) seenFile() string {
	return filepath.Join(filepath.Dir(c.config.StateFile), "seen-tasks.json")
}

// loadSeen reads the accepted task IDs whose deadline has not passed.
func (c *Client) loadSeen() {
	raw, err := os.ReadFile(c.seenFile())
	if err != nil {
		return
	}
	var saved map[string]time.Time
	if json.Unmarshal(raw, &saved) != nil {
		return
	}
	now := time.Now()
	c.taskMu.Lock()
	defer c.taskMu.Unlock()
	for id, deadline := range saved {
		if deadline.After(now) {
			c.seen[id] = deadline
		}
	}
}

// pruneSeen drops tasks past their deadline, and their artifact digests.
// The caller holds taskMu.
func (c *Client) pruneSeen(now time.Time) {
	for id, deadline := range c.seen {
		if now.After(deadline) {
			delete(c.seen, id)
			delete(c.artifacts, id)
		}
	}
	for len(c.seen) > maxSeen {
		oldest, at := "", time.Time{}
		for id, deadline := range c.seen {
			if oldest == "" || deadline.Before(at) {
				oldest, at = id, deadline
			}
		}
		delete(c.seen, oldest)
	}
}

// saveSeen replaces the file of accepted task IDs atomically.
func (c *Client) saveSeen() error {
	c.seenMu.Lock()
	defer c.seenMu.Unlock()
	c.taskMu.Lock()
	raw, err := json.Marshal(c.seen)
	c.taskMu.Unlock()
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.config.StateFile)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".seen-*")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(raw)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp, c.seenFile())
}
