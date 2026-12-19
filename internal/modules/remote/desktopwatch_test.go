package remote

import (
	"context"
	"errors"
	"testing"

	"wemanageit/internal/modules/terminals"
)

// TestDesktopWatchersPerSession: a desktop has at most
// maxWatchersPerSession watchers, as a terminal has; a watch that cannot
// join gives its place back.
func TestDesktopWatchersPerSession(t *testing.T) {
	m := &Module{desktops: map[string]*liveDesktop{"t1": {id: "$abc", watchers: maxWatchersPerSession}}}
	_, _, err := m.watchDesktop(context.Background(), "t1")
	var re *terminals.RemoteError
	if !errors.As(err, &re) || re.Status != 429 {
		t.Fatalf("fifth watcher: %v", err)
	}
	m.desktops["t1"].watchers = maxWatchersPerSession - 1
	// No gateway to reach: the join fails and the place is given back.
	if _, _, err := m.watchDesktop(context.Background(), "t1"); err == nil || errors.As(err, &re) {
		t.Fatalf("join without a gateway: %v", err)
	}
	if n := m.desktops["t1"].watchers; n != maxWatchersPerSession-1 {
		t.Fatalf("watchers after a failed join: %d", n)
	}
}
