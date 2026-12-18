package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// Port forwards (docs/REMOTE-ACCESS.md, "Port forwards"): a Port Forward
// connection (protocol tcp) opens a forward session instead of a
// terminal, through the same gate, policies (approval, hours, limits),
// live checks and ending. Only the person who opened it reaches the port,
// one TCP connection per WebSocket (wmi.forward.v1) to Core, which goes on
// through the connection's Server's agent and the host rules. Its content
// is the client's own protocol and is not recorded: a policy that requires
// recording refuses forwards. The session's log (connections opened and
// closed, with their sizes) is what its recording keeps.

// ForwardProtocol is the WebSocket subprotocol of a forward's connections.
const ForwardProtocol = "wmi.forward.v1"

// maxForwardConns is how many connections one forward carries at once.
const maxForwardConns = 8

type forwardSession struct {
	dial  func(ctx context.Context) (net.Conn, error)
	t     terminals.RemoteTarget
	log   chan []byte
	done  chan struct{}
	once  sync.Once
	open  atomic.Int32
	mu    sync.Mutex
	conns map[net.Conn]bool
	seq   atomic.Int64
}

var _ terminal.Session = (*forwardSession)(nil)

func newForwardSession(t terminals.RemoteTarget, dial func(ctx context.Context) (net.Conn, error)) *forwardSession {
	f := &forwardSession{dial: dial, t: t, log: make(chan []byte, 256), done: make(chan struct{}), conns: map[net.Conn]bool{}}
	f.note(fmt.Sprintf("Port forward to %s opened", net.JoinHostPort(t.Host, strconv.Itoa(t.Port))))
	return f
}

func (f *forwardSession) note(line string) {
	b := []byte(time.Now().UTC().Format("15:04:05") + " " + cleanLine(line) + "\r\n")
	select {
	case f.log <- b:
	case <-f.done:
	case <-time.After(5 * time.Second):
	}
}

func (f *forwardSession) Read(p []byte) (int, error) {
	select {
	case b := <-f.log:
		return copy(p, b), nil
	case <-f.done:
		return 0, io.EOF
	}
}

func (f *forwardSession) Write(p []byte) (int, error) { return len(p), nil }
func (f *forwardSession) Resize(int, int) error       { return nil }
func (f *forwardSession) ExitCode() int               { return 0 }

// Close ends the forward and every connection it carries.
func (f *forwardSession) Close() error {
	f.once.Do(func() {
		close(f.done)
		f.mu.Lock()
		for c := range f.conns {
			c.Close()
		}
		f.mu.Unlock()
	})
	return nil
}

// errForwardRecording refuses a forward where recording is required.
var errForwardRecording = errors.New("A port forward carries the program's own traffic, which cannot be recorded, and recording is required here")

// openForward checks what a forward needs before it opens.
func openForward(t *terminals.RemoteTarget, c Connection, dial func(ctx context.Context) (net.Conn, error)) (terminal.Session, error) {
	if t.RecordingRequired || c.Recording == "required" {
		return nil, errForwardRecording
	}
	return newForwardSession(*t, dial), nil
}

// connectForward carries one TCP connection of the caller's own forward
// over a WebSocket.
func (m *Module) connectForward(w http.ResponseWriter, r *http.Request) {
	if err := platform.WebSocketOrigin(r, m.Secure); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), ForwardProtocol) {
		platform.Error(w, 400, "Request the "+ForwardProtocol+" WebSocket subprotocol")
		return
	}
	if m.Backend == nil {
		platform.Error(w, 404, "Session not found")
		return
	}
	b, touch, ok := m.Backend(r.PathValue("terminal"), person(r).ID)
	f, isForward := b.(*forwardSession)
	if !ok || !isForward {
		platform.Error(w, 404, "Session not found")
		return
	}
	if f.open.Add(1) > maxForwardConns {
		f.open.Add(-1)
		platform.Error(w, 429, fmt.Sprintf("A forward carries at most %d connections at once", maxForwardConns))
		return
	}
	defer f.open.Add(-1)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	up, err := f.dial(ctx)
	cancel()
	if err != nil {
		f.note("Connection refused: the host could not be reached")
		platform.Error(w, 502, "The host could not be reached")
		return
	}
	defer up.Close()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{ForwardProtocol}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != ForwardProtocol {
		conn.Close(websocket.StatusPolicyViolation, ForwardProtocol+" required")
		return
	}
	conn.SetReadLimit(1 << 20)
	f.mu.Lock()
	select {
	case <-f.done:
		f.mu.Unlock()
		conn.Close(websocket.StatusNormalClosure, "The forward ended")
		return
	default:
	}
	f.conns[up] = true
	f.mu.Unlock()
	defer func() { f.mu.Lock(); delete(f.conns, up); f.mu.Unlock() }()
	n := f.seq.Add(1)
	f.note(fmt.Sprintf("Connection %d opened", n))
	// The connection ends when either side goes or the forward ends: the
	// upstream is closed then, so the read below returns and the slot is
	// freed. Nothing here outlives the connection.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-ctx.Done():
		case <-f.done:
		}
		cancel()
		up.Close()
	}()
	var sent, received atomic.Int64
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			touch()
			if _, err := up.Write(data); err != nil {
				return
			}
			sent.Add(int64(len(data)))
		}
	}()
	buf := make([]byte, 32<<10)
	for {
		k, err := up.Read(buf)
		if k > 0 {
			touch()
			if conn.Write(ctx, websocket.MessageBinary, buf[:k]) != nil {
				break
			}
			received.Add(int64(k))
		}
		if err != nil || ctx.Err() != nil {
			break
		}
	}
	cancel()
	conn.Close(websocket.StatusNormalClosure, "")
	f.note(fmt.Sprintf("Connection %d closed: %d bytes sent, %d received", n, sent.Load(), received.Load()))
}

// approvalTarget is what an approver reads of where a connection goes: the
// host and port (a port forward reaches exactly that port) and the Server
// it goes through.
func approvalTarget(c Connection) string {
	if c.Host == "" {
		if c.Port > 0 {
			return "port " + strconv.Itoa(c.Port) + " on " + c.Environment
		}
		return c.Environment
	}
	host := c.Host
	if c.Port > 0 {
		host = net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	}
	return host + " through " + c.Environment
}

// protocolName names a protocol for people.
func protocolName(p string) string {
	if p == "tcp" {
		return "Port Forward"
	}
	return strings.ToUpper(p)
}
