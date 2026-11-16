package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/coder/websocket"
	"wemanageit/internal/agentprotocol"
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
		log.Printf("Terminal connection: %v", err)
		return
	}
	select {
	case c.terminals <- struct{}{}:
		defer func() { <-c.terminals }()
	default:
		terminal.Reject(ctx, conn, "This server already has the maximum of 16 open terminals")
		return
	}
	var spec terminal.Spec
	if json.Unmarshal(task.Body, &spec) != nil {
		terminal.Reject(ctx, conn, "Invalid terminal request")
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
		if !c.config.Tunnel {
			return nil, errors.New("Tunnels are disabled on this server. Run install.sh --ssh-certificates, or restart the agent with -tunnel.")
		}
		if err := c.tunnelAllowed(spec.Port); err != nil {
			return nil, err
		}
		return terminal.Tunnel(spec.Port)
	}
	return nil, errors.New("Unknown terminal mode")
}
