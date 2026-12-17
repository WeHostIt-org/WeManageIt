// Package terminal runs interactive terminals (host shells and container
// exec sessions) and carries them over WebSockets. Core and the agent share
// it: terminal bytes travel as binary frames, control messages as JSON text.
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Session is a running interactive process attached to a terminal.
type Session interface {
	io.Reader // terminal output
	io.Writer // keyboard input
	Resize(cols, rows int) error
	Close() error
	// ExitCode reports the process exit status after output ends, or -1.
	ExitCode() int
}

// Spec describes the process to start. Mode is "shell" (host, agent only),
// "exec" (inside Container), "tcp" (a byte tunnel to a loopback Port on
// the server, agent only) or "files" (the file channel: SFTP over the
// connection, agent only; package filechannel).
type Spec struct {
	Mode      string   `json:"mode"`
	Container string   `json:"container,omitempty"`
	Command   []string `json:"command"`
	// Port is the loopback port of a "tcp" tunnel (Core's SSH Login
	// client reaching the server's sshd), or the port of a "jump".
	Port int `json:"port,omitempty"`
	// Host is the host a "jump" reaches from the server (Remote Access:
	// the server is the bastion for a host on its network). The agent
	// needs -jump, and refuses its own machine, link-local and cloud
	// metadata addresses whatever Core asks.
	Host string `json:"host,omitempty"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	// Files is a "files" channel's settings. The task carrying the spec
	// is signed, so the agent knows they come from Core.
	Files *FilesSpec `json:"files,omitempty"`
	// Connector is a LAN connector's settings (mode "connector", package
	// fileconnector): the agent presents shares to its own network and
	// reaches them as SFTP served by Core over the connection.
	Connector *ConnectorSpec `json:"connector,omitempty"`
}

// ConnectorSpec is what a LAN connector presents, and where. The agent
// checks it against its -file-connector option and private addresses.
type ConnectorSpec struct {
	Protocol string `json:"protocol"`
	// Listen are ip:port addresses on the server, private only.
	Listen []string `json:"listen"`
	// AllowCIDRs are the client networks that may connect, private only.
	AllowCIDRs []string `json:"allowCidrs"`
	// UID and GID are the owner every file is shown with.
	UID uint32 `json:"uid"`
	GID uint32 `json:"gid"`
}

// FilesSpec is what a file channel may do. The agent enforces it on top of
// its own -host-root.
type FilesSpec struct {
	// Root is the host path the channel serves: "/" (the host root), or a
	// share's folder, to which the agent confines every request.
	Root string `json:"root"`
	// ReadOnly refuses every change in the agent itself.
	ReadOnly bool `json:"readOnly"`
	// IdleSeconds closes the channel after that long without requests
	// (default 120, at most 600).
	IdleSeconds int `json:"idleSeconds,omitempty"`
}

// Control is a JSON text frame: resize (towards the process), ready, exit
// and error (from it).
type Control struct {
	Type    string `json:"type"`
	Cols    int    `json:"cols,omitempty"`
	Rows    int    `json:"rows,omitempty"`
	Code    *int   `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// AgentProtocol is the subprotocol of the agent's terminal connection.
const AgentProtocol = "wmi.agent-terminal.v1"

// Size clamps terminal dimensions to sane values.
func Size(cols, rows int) (int, int) {
	clamp := func(v, def, max int) int {
		if v < 1 {
			return def
		}
		if v > max {
			return max
		}
		return v
	}
	return clamp(cols, 120, 1000), clamp(rows, 32, 500)
}

func afterSeconds(n int) <-chan time.Time { return time.After(time.Duration(n) * time.Second) }

func send(ctx context.Context, conn *websocket.Conn, c Control) error {
	b, _ := json.Marshal(c)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, b)
}

// Reject reports a failed start to the other end and closes the connection.
func Reject(ctx context.Context, conn *websocket.Conn, message string) {
	_ = send(ctx, conn, Control{Type: "error", Message: message})
	conn.Close(websocket.StatusNormalClosure, "")
}

// Serve bridges a session to a WebSocket until either side ends. It sends
// ready first and exit with the status when the process finishes.
func Serve(ctx context.Context, conn *websocket.Conn, s Session) {
	defer s.Close()
	conn.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if send(ctx, conn, Control{Type: "ready"}) != nil {
		conn.CloseNow()
		return
	}
	go func() {
		// The peer leaving (or shutdown) hangs up the process, ending the output loop.
		defer s.Close()
		defer cancel()
		for {
			kind, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				if _, err = s.Write(data); err != nil {
					return
				}
				continue
			}
			var c Control
			if json.Unmarshal(data, &c) == nil && c.Type == "resize" {
				_ = s.Resize(Size(c.Cols, c.Rows))
			}
		}
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := s.Read(buf)
		if n > 0 {
			if conn.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
				conn.CloseNow()
				return
			}
		}
		if err != nil {
			break
		}
	}
	if ctx.Err() != nil {
		conn.CloseNow()
		return
	}
	code := s.ExitCode()
	_ = send(ctx, conn, Control{Type: "exit", Code: &code})
	conn.Close(websocket.StatusNormalClosure, "")
}

// remote is the Core-side view of a session served by an agent.
type remote struct {
	conn    *websocket.Conn
	ctx     context.Context
	cancel  context.CancelFunc
	pending []byte
	code    int
	closed  func()
	once    sync.Once
}

// Remote waits for the agent to report ready or an error, then exposes the
// connection as a Session. closed runs once when the session is closed.
func Remote(ctx context.Context, conn *websocket.Conn, closed func()) (Session, error) {
	conn.SetReadLimit(1 << 20)
	wait, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	kind, data, err := conn.Read(wait)
	var c Control
	if err == nil && (kind != websocket.MessageText || json.Unmarshal(data, &c) != nil) {
		err = errors.New("The server agent sent an invalid terminal response")
	}
	if err == nil && c.Type == "error" {
		err = errors.New(c.Message)
	} else if err == nil && c.Type != "ready" {
		err = errors.New("The server agent sent an invalid terminal response")
	}
	if err != nil {
		conn.CloseNow()
		if closed != nil {
			closed()
		}
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	return &remote{conn: conn, ctx: life, cancel: cancel, code: -1, closed: closed}, nil
}

func (r *remote) Read(p []byte) (int, error) {
	for len(r.pending) == 0 {
		kind, data, err := r.conn.Read(r.ctx)
		if err != nil {
			return 0, io.EOF
		}
		if kind == websocket.MessageBinary {
			r.pending = data
			continue
		}
		var c Control
		if json.Unmarshal(data, &c) == nil && c.Type == "exit" && c.Code != nil {
			r.code = *c.Code
			return 0, io.EOF
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func (r *remote) Write(p []byte) (int, error) {
	ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
	defer cancel()
	if err := r.conn.Write(ctx, websocket.MessageBinary, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (r *remote) Resize(cols, rows int) error {
	return send(r.ctx, r.conn, Control{Type: "resize", Cols: cols, Rows: rows})
}

func (r *remote) Close() error {
	r.once.Do(func() {
		r.conn.Close(websocket.StatusNormalClosure, "")
		r.cancel()
		if r.closed != nil {
			r.closed()
		}
	})
	return nil
}

func (r *remote) ExitCode() int { return r.code }
