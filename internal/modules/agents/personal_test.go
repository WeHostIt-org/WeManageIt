package agents

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/terminal"
)

// TestPersonalDeviceRefusesTasks: whatever module asks, a personal device is
// given only what the shared list names, also when it became personal while
// the work waited, and what runs then ends.
func TestPersonalDeviceRefusesTasks(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 1)
	identity, private := enroll(t, mux, token, "laptop")
	var personal, broken atomic.Bool
	m.Personal = func(context.Context, string) (bool, error) {
		if broken.Load() {
			return false, errors.New("no database")
		}
		return personal.Load(), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	personal.Store(true)
	body, _ := json.Marshal(terminal.Spec{Mode: "tcp", Port: 5900})
	tunnel := agentprotocol.Task{Kind: "terminal", Body: body}
	for _, task := range []agentprotocol.Task{{Kind: "os-update"}, {Kind: "os-reboot"}, {Kind: agentprotocol.HostScriptTask}, {Kind: "terminal", Body: []byte(`{"mode":"shell"}`)}, tunnel,
		{Kind: "host", Action: "files"}, {Kind: "packages"}, {Kind: "docker", Method: "GET", Path: "/containers/json"}, {Kind: "compose-v3"}, {Kind: "backup"}, {Kind: agentprotocol.NetworkFactsTask}, {Kind: "something-new"}} {
		if p, err := m.start(ctx, identity.ID, task); !errors.Is(err, agentprotocol.ErrPersonal) {
			t.Errorf("%s %s: %v", task.Kind, task.Action, err)
			if p != nil {
				p.cancel()
			}
		}
	}
	for _, task := range []agentprotocol.Task{{Kind: agentprotocol.DeviceTask}, {Kind: "os-check"}, {Kind: "host", Action: "status"}} {
		p, err := m.start(ctx, identity.ID, task)
		if err != nil {
			t.Fatalf("%s: %v", task.Kind, err)
		}
		p.cancel()
	}
	p, err := m.start(context.WithValue(ctx, assistTunnelKey{}, true), identity.ID, tunnel)
	if err != nil {
		t.Fatal("the agreed screen:", err)
	}
	p.cancel()
	if !m.HostScriptState(ctx, identity.ID).Personal {
		t.Error("scripts do not see that it is personal")
	}
	broken.Store(true)
	if _, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: "os-update"}); err == nil {
		t.Fatal("work started although nobody knows whose it is")
	}
	broken.Store(false)

	// Queued while it was the company's, handed over after.
	personal.Store(false)
	queued, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: "os-update"})
	if err != nil {
		t.Fatal(err)
	}
	personal.Store(true)
	signed(t, mux, identity, private, "poll", agentprotocol.Poll{Mode: "standard"}, 204)
	if err := context.Cause(queued.ctx); !errors.Is(err, agentprotocol.ErrPersonal) {
		t.Fatal(err)
	}

	// Ended at once, without a poll.
	personal.Store(false)
	running, err := m.start(ctx, identity.ID, agentprotocol.Task{Kind: agentprotocol.HostScriptTask})
	if err != nil {
		t.Fatal(err)
	}
	personal.Store(true)
	if err := m.BecamePersonal(ctx, identity.ID); err != nil {
		t.Fatal(err)
	}
	if err := context.Cause(running.ctx); err == nil || !strings.Contains(err.Error(), "personal device") {
		t.Fatal(err)
	}
}
