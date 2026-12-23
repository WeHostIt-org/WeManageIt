package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/coder/websocket"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/filechannel"
	"wemanageit/internal/fileconnector"
	"wemanageit/internal/terminal"
)

// terminal opens a signed WebSocket to Core for a terminal task and serves a
// host shell or container exec over it until either side ends.
func (c *Client) terminal(ctx context.Context, task agentprotocol.Task) {
	u := c.config.Core + "/agent/v1/terminal/" + task.ID
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return
	}
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	key, err := privateKey(identity)
	if err != nil {
		return
	}
	agentprotocol.Sign(req, nil, identity.Certificate, key)
	// WebSocket dials need a client without a timeout; reuse Core's TLS trust.
	conn, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: &http.Client{Transport: c.http.Transport}, HTTPHeader: req.Header, Subprotocols: []string{terminal.AgentProtocol}})
	if err != nil {
		slog.ErrorContext(ctx, "Terminal connection failed", "error", err)
		return
	}
	var spec terminal.Spec
	if json.Unmarshal(task.Body, &spec) != nil {
		terminal.Reject(ctx, conn, "Invalid terminal request")
		return
	}
	// File channels have their own limit, so transfers never use up the
	// terminals (or the other way round).
	slots, full := c.terminals, "This server already has the maximum of 16 open terminals"
	switch spec.Mode {
	case filechannel.Mode:
		slots, full = c.fileChannels, fmt.Sprintf("This server already has the maximum of %d open file channels", filechannel.MaxChannels)
	case fileconnector.Mode:
		if err := c.workstationMode(spec); err != nil {
			terminal.Reject(ctx, conn, err.Error())
			return
		}
		// One per protocol, replacing the running one: no slot.
		session, err := c.openConnector(ctx, spec)
		if err != nil {
			terminal.Reject(ctx, conn, err.Error())
			return
		}
		terminal.Serve(ctx, conn, session)
		return
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		terminal.Reject(ctx, conn, full)
		return
	}
	session, err := c.openTerminal(ctx, spec)
	if err != nil {
		terminal.Reject(ctx, conn, err.Error())
		return
	}
	terminal.Serve(ctx, conn, session)
}

func (c *Client) openTerminal(ctx context.Context, spec terminal.Spec) (terminal.Session, error) {
	if err := c.workstationMode(spec); err != nil {
		return nil, err
	}
	switch spec.Mode {
	case "shell":
		if !c.config.Terminal {
			return nil, errors.New("Host terminals are disabled on this server. Restart the agent with -terminal.")
		}
		return terminal.Shell(spec)
	case "exec":
		if err := c.checkExecTerminal(spec.Container); err != nil {
			return nil, err
		}
		return terminal.DockerExec(ctx, &http.Client{Transport: c.docker.Transport}, "http://docker", spec)
	case "tcp":
		// The screen the person at this computer shares, while they do.
		var shared terminal.Session
		if _, ok, err := c.assistTunnel(spec.Port, func() (io.Closer, error) {
			var err error
			shared, err = terminal.Tunnel(spec.Port)
			return shared, err
		}); ok {
			return shared, err
		}
		if c.personal.Load() {
			return nil, agentprotocol.ErrPersonal
		}
		if !c.config.Tunnel {
			return nil, errors.New("Tunnels are disabled on this server. Run install.sh --ssh-certificates, or restart the agent with -tunnel.")
		}
		if err := c.tunnelAllowed(spec.Port); err != nil {
			return nil, err
		}
		return terminal.Tunnel(spec.Port)
	case JumpMode:
		return c.openJump(ctx, spec)
	case filechannel.Mode:
		// The file channel needs host access (-host-root) like the host
		// task path; Core's Host Management and Allow File Changes
		// switches decide what it asks for, and the signed spec's
		// ReadOnly is enforced here.
		if spec.Files == nil {
			return nil, errors.New("Invalid file channel request")
		}
		return filechannel.NewSession(c.config.HostRoot, *spec.Files)
	}
	return nil, errors.New("Unknown terminal mode")
}
