package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/terminal"
)

// SSHHost runs an ssh-host task (inspect, install or remove) on a server
// and returns what the agent reports.
func (m *Module) SSHHost(ctx context.Context, id, action string, in *agentprotocol.SSHHost) (agentprotocol.SSHHostState, error) {
	var state agentprotocol.SSHHostState
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.SSHHostTask, Action: action, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return state, errors.New("This server's agent predates SSH certificates; upgrade it")
		}
		return state, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return state, err
	}
	if err = json.Unmarshal(b, &state); err != nil {
		return state, errors.New("The agent sent an invalid SSH certificate answer")
	}
	return state, nil
}

// Tunnel opens a byte connection to a loopback port on a server, through
// its agent (which needs -tunnel), as a net.Conn: Core's SSH Login client
// uses it to reach sshd, and Core reaches step-ca through it when the
// add-on is set to.
func (m *Module) Tunnel(ctx context.Context, id string, port int) (net.Conn, error) {
	s, err := m.Terminal(ctx, id, terminal.Spec{Mode: "tcp", Port: port})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown terminal mode") {
			return nil, errors.New("This server's agent predates tunnels; upgrade it")
		}
		return nil, err
	}
	return &tunnelConn{Session: s, local: tunnelAddr("core"), remote: tunnelAddr(id)}, nil
}

// Jump opens a byte connection from a server to host:port on its network,
// through its agent (which needs -jump and checks the address itself), as a
// net.Conn: Remote Access logs in to the host over it.
func (m *Module) Jump(ctx context.Context, id, host string, port int) (net.Conn, error) {
	s, err := m.Terminal(ctx, id, terminal.Spec{Mode: "jump", Host: host, Port: port})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown terminal mode") {
			return nil, errors.New("This server's agent predates jumps; upgrade it")
		}
		return nil, err
	}
	return &tunnelConn{Session: s, local: tunnelAddr("core"), remote: tunnelAddr(id)}, nil
}

type tunnelAddr string

func (a tunnelAddr) Network() string { return "wmi-agent" }
func (a tunnelAddr) String() string  { return string(a) }

// tunnelConn is a tunnel session as a net.Conn; deadlines are not
// supported (callers bound the work with contexts and Close).
type tunnelConn struct {
	terminal.Session
	local, remote net.Addr
}

func (c *tunnelConn) LocalAddr() net.Addr                { return c.local }
func (c *tunnelConn) RemoteAddr() net.Addr               { return c.remote }
func (c *tunnelConn) SetDeadline(t time.Time) error      { return nil }
func (c *tunnelConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *tunnelConn) SetWriteDeadline(t time.Time) error { return nil }
