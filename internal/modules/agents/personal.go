package agents

import (
	"context"
	"errors"
	"net"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Personal devices (docs/DEVICES.md). Every module reaches a server through
// start, so the refusal is there once, and again when a task is handed over.

type assistTunnelKey struct{}

// AssistTunnel is Tunnel for the screen the person at a device agreed to
// share: the only tunnel a personal device allows.
func (m *Module) AssistTunnel(ctx context.Context, id string, port int) (net.Conn, error) {
	return m.Tunnel(context.WithValue(ctx, assistTunnelKey{}, true), id, port)
}

// personal reports whether a server is somebody's own. An answer that
// cannot be read is an error, and callers then refuse.
func (m *Module) personal(ctx context.Context, id string) (bool, error) {
	if m.Personal == nil {
		return false, nil
	}
	p, err := m.Personal(ctx, id)
	if err != nil {
		return false, errors.New("Core could not read whether this is a personal device")
	}
	return p, nil
}

// personalRefuses says why a task is not for this server because it is a
// personal device, or nil. assist marks a tunnel to an agreed screen.
func (m *Module) personalRefuses(ctx context.Context, id string, task agentprotocol.Task, assist bool) error {
	why := agentprotocol.PersonalRefuses(task)
	if why == nil || assist && agentprotocol.PersonalTunnel(task) {
		return nil
	}
	yes, err := m.personal(ctx, id)
	if err != nil {
		return err
	}
	if yes {
		return why
	}
	return nil
}

// BecamePersonal ends what a personal device is not given and Core already
// started or queued: tasks, open terminals, files and tunnels, and the
// snapshot of a server that checks in. Call it once the change is stored.
func (m *Module) BecamePersonal(ctx context.Context, id string) error {
	// start holds controlMu from its check until the task is queued: a task
	// is either refused there or found here.
	m.controlMu.Lock()
	defer m.controlMu.Unlock()
	m.mu.Lock()
	for _, p := range m.tasks {
		if p.agent == id && agentprotocol.PersonalRefuses(p.task) != nil {
			p.fail(agentprotocol.ErrPersonal)
		}
	}
	m.mu.Unlock()
	m.live().CloseWhere(func(s platform.LiveSocket) bool { return s.Agent == id }, "This became a personal device")
	_, err := m.DB.Exec(ctx, `UPDATE agents SET snapshot='' WHERE id::text=$1`, id)
	return err
}
