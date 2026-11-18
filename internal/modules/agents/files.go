package agents

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/filechannel"
	"wemanageit/internal/terminal"
)

// Files opens a file channel to a server (docs/design/file-sharing.md §7):
// SFTP over the signed WebSocket the agent opens back to Core, as for
// terminals. A read-only channel is refused changes by the agent itself,
// and is the only kind a server waiting for approval is sent. An agent
// that predates file channels answers filechannel.ErrUnsupported, and the
// caller uses the host task path instead.
func (m *Module) Files(ctx context.Context, id string, readOnly bool) (*filechannel.Client, error) {
	return m.FilesAt(ctx, id, "/", readOnly)
}

// FilesAt opens a file channel confined to root, a share's folder on the
// server (a host path; "/" is the whole host root). The agent refuses a
// root that passes through a link. Agents that predate shared folders
// answer filechannel.ErrAgentTooOld for any root but "/".
func (m *Module) FilesAt(ctx context.Context, id, root string, readOnly bool) (*filechannel.Client, error) {
	s, err := m.Terminal(ctx, id, terminal.Spec{Mode: filechannel.Mode, Files: &terminal.FilesSpec{Root: root, ReadOnly: readOnly, IdleSeconds: 120}})
	if err != nil {
		old := strings.Contains(err.Error(), "Unknown terminal mode") || strings.Contains(err.Error(), "does not support terminals")
		switch {
		case old && root == "/":
			return nil, filechannel.ErrUnsupported
		case old, strings.Contains(err.Error(), "for the host root only"):
			return nil, filechannel.ErrAgentTooOld
		}
		return nil, err
	}
	// The SFTP handshake has no context of its own: bound it, so a request
	// to an agent that stopped answering, and those waiting behind it for
	// the same channel, do not hang.
	type opened struct {
		c   *filechannel.Client
		err error
	}
	done := make(chan opened, 1)
	go func() {
		c, err := filechannel.NewClient(s)
		done <- opened{c, err}
	}()
	timer := time.NewTimer(handshakeTimeout)
	defer timer.Stop()
	select {
	case o := <-done:
		if o.err != nil {
			s.Close()
		}
		return o.c, o.err
	case <-ctx.Done():
	case <-timer.C:
	}
	s.Close() // ends NewClient, whose result is dropped
	go func() {
		if o := <-done; o.c != nil {
			o.c.Close()
		}
	}()
	return nil, errors.New("The server's agent did not start the file channel in time")
}

// handshakeTimeout bounds a file channel's SFTP handshake.
var handshakeTimeout = 30 * time.Second

// readOnlyFiles reports whether a terminal task opens a read-only file
// channel, which only reads (the agent enforces the signed flag).
func readOnlyFiles(t agentprotocol.Task) bool {
	var spec terminal.Spec
	return json.Unmarshal(t.Body, &spec) == nil && spec.Mode == filechannel.Mode && spec.Files != nil && spec.Files.ReadOnly
}
