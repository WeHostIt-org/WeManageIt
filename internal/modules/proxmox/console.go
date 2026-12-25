package proxmox

// Guest consoles (Phase 3). Core relays Proxmox's own terminal (termproxy
// and its websocket) for a container or a virtual machine with a serial
// console, with the token in Core and never in the browser. When the token
// cannot open it, or an administrator asks, the console falls back to a
// terminal through the node's host agent (pct enter or qm terminal). Either
// way it opens as a WeManageIt terminal session, so it lists, attaches,
// idles out and ends with access like every other terminal, and the page
// says which path is in use.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// ConsoleInput opens a console. Path is "" (Proxmox, then the host agent
// when allowed), "proxmox" or "agent".
type ConsoleInput struct {
	Path string `json:"path"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// ConsoleOpened is the terminal a console opened as and the path it took.
type ConsoleOpened struct {
	Terminal any    `json:"terminal"`
	Path     string `json:"path"`
	Note     string `json:"note"`
}

func (m *Module) openConsole(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConsoleInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Path != "" && in.Path != "proxmox" && in.Path != "agent" {
		platform.Error(w, 400, "Open the console through Proxmox or the host agent")
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok || !operable(w, g) {
		return
	}
	if m.OpenTerminal == nil {
		platform.Error(w, 503, "Terminals are not available")
		return
	}
	// A console is a root shell on a container or a machine's login: it
	// needs a recent sign-in.
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	ctx := r.Context()
	cluster := r.PathValue("id")
	c, name, err := m.Connect(ctx, cluster)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if s, err := c.liveStatus(ctx, g); err != nil || s.Status != "running" {
		platform.Error(w, 409, guestName(g)+" is not running")
		return
	}
	settings, _ := m.guestSettings(ctx)
	cols, rows := terminal.Size(in.Cols, in.Rows)
	var backend terminal.Session
	path, note, serverID := "proxmox", "", ""
	var proxmoxErr error
	if in.Path != "agent" && !settings.ProxmoxConsole {
		proxmoxErr = errors.New("consoles through Proxmox are turned off in the guest settings")
		if in.Path == "proxmox" {
			platform.Error(w, 403, "Consoles through Proxmox are turned off in the guest settings")
			return
		}
	} else if in.Path != "agent" {
		dial, cancel := context.WithTimeout(ctx, 30*time.Second)
		backend, proxmoxErr = c.termProxy(dial, g, cols, rows)
		cancel()
	}
	if backend == nil && (in.Path == "agent" || in.Path == "" && settings.ConsoleFallback) {
		path = "agent"
		if proxmoxErr != nil {
			note = "Proxmox's console did not open (" + proxmoxErr.Error() + "), so this goes through the host agent."
		}
		backend, serverID, err = m.hostConsole(ctx, cluster, g, cols, rows)
		var refused *TerminalRefused
		if errors.As(err, &refused) {
			_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.console.open", fmt.Sprintf("%s/%d", cluster, g.VMID), "failure",
				map[string]any{"path": path, "error": refused.Message}))
			platform.Error(w, 403, refused.Message)
			return
		}
		if err != nil {
			if proxmoxErr != nil {
				err = fmt.Errorf("%s; and through the host agent: %s", proxmoxErr.Error(), err.Error())
			}
			proxmoxErr = err
		}
	}
	resource := fmt.Sprintf("%s/%d", cluster, g.VMID)
	if backend == nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.console.open", resource, "failure", map[string]any{"path": path, "error": errString(proxmoxErr)}))
		msg := "Could not open the console"
		if proxmoxErr != nil {
			msg += ": " + proxmoxErr.Error()
		}
		platform.Error(w, 502, msg)
		return
	}
	// The console ends when the cluster is removed or the guest leaves it.
	agentPath := path == "agent"
	check := func(ctx context.Context) error {
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_integrations WHERE id::text=$1)`, cluster).Scan(&exists) != nil || !exists {
			return errors.New("The Proxmox cluster was removed")
		}
		// Turning a console path off closes its open consoles.
		if s, err := m.guestSettings(ctx); err == nil && (agentPath && !s.ConsoleFallback || !agentPath && !s.ProxmoxConsole) {
			return errors.New("Administrators turned this console path off")
		}
		return nil
	}
	via := "proxmox"
	if path == "agent" {
		via = "proxmox-agent"
	}
	info, err := m.OpenTerminal(r, fmt.Sprintf("%s (%d) on %s", guestName(g), g.VMID, name), via, serverID, backend, check)
	if err != nil {
		backend.Close()
		var refused *TerminalRefused
		if errors.As(err, &refused) {
			_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.console.open", resource, "failure", map[string]any{"path": path, "error": refused.Message}))
			platform.Error(w, 403, refused.Message)
			return
		}
		platform.Error(w, 429, err.Error())
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "proxmox.console.open", resource, "success", map[string]any{"path": path}))
	platform.JSON(w, 201, ConsoleOpened{Terminal: info, Path: path, Note: note})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// hostConsole opens pct enter or qm terminal through the node's host
// agent: the Server the provisioning settings name for the node.
// TerminalRefused is a console the node Server's terminal restrictions
// refuse.
type TerminalRefused struct{ Message string }

func (e *TerminalRefused) Error() string { return e.Message }

func (m *Module) hostConsole(ctx context.Context, cluster string, g Guest, cols, rows int) (terminal.Session, string, error) {
	if m.HostTerminal == nil {
		return nil, "", errors.New("host agent terminals are not available")
	}
	s, err := m.provisionSettings(ctx)
	if err != nil {
		return nil, "", err
	}
	server := m.nodeServer(s, cluster, g.Node)
	if server == "" {
		return nil, "", errors.New("no Server is set for node " + g.Node + " in the provisioning settings")
	}
	if m.ServerTerminalAllowed != nil {
		// The node Server's terminal restrictions hold before the agent
		// opens anything.
		if err := m.ServerTerminalAllowed(ctx, server); err != nil {
			return nil, "", &TerminalRefused{err.Error()}
		}
	}
	if m.HostRun != nil {
		if err := m.verifyNode(ctx, cluster, g.Node, server); err != nil {
			return nil, "", err
		}
	}
	command := []string{"pct", "enter", strconv.Itoa(g.VMID)}
	if g.Type == "qemu" {
		command = []string{"qm", "terminal", strconv.Itoa(g.VMID)}
	}
	t, err := m.HostTerminal(ctx, server, command, cols, rows)
	return t, server, err
}

// termProxy opens Proxmox's terminal for a guest: termproxy gives a port
// and ticket, and the websocket carries the terminal. Virtual machines
// need a serial console (serial0: socket).
func (c *Client) termProxy(ctx context.Context, g Guest, cols, rows int) (terminal.Session, error) {
	var tp struct {
		Port   number `json:"port"`
		Ticket string `json:"ticket"`
		User   string `json:"user"`
	}
	if err := c.Post(ctx, guestPath(g)+"/termproxy", url.Values{}, &tp); err != nil {
		if g.Type == "qemu" {
			return nil, errors.New("Proxmox refused the terminal; a virtual machine needs a serial console (serial0: socket): " + err.Error())
		}
		return nil, err
	}
	if tp.Port <= 0 || tp.Port > 65535 || tp.Ticket == "" || len(tp.Ticket) > 4096 || len(tp.User) > 256 {
		return nil, errors.New("Proxmox answered the terminal request in a form WeManageIt does not read")
	}
	address := c.base + "/api2/json" + guestPath(g) + "/vncwebsocket?" + url.Values{"port": {strconv.Itoa(int(tp.Port))}, "vncticket": {tp.Ticket}}.Encode()
	conn, res, err := websocket.Dial(ctx, address, &websocket.DialOptions{
		// The same guarded, pinned transport as every API call.
		HTTPClient: &http.Client{Transport: c.http.Transport, CheckRedirect: noRedirect},
		HTTPHeader: http.Header{"Authorization": {c.token}},
		// Proxmox's terminal speaks the "binary" subprotocol.
		Subprotocols: []string{"binary"},
	})
	if res != nil && res.Body != nil {
		res.Body.Close()
	}
	if err != nil {
		return nil, errors.New("could not open Proxmox's terminal websocket; the token needs VM.Console and Sys.Console")
	}
	conn.SetReadLimit(1 << 20)
	if err := conn.Write(ctx, websocket.MessageBinary, []byte(tp.User+":"+tp.Ticket+"\n")); err != nil {
		conn.CloseNow()
		return nil, err
	}
	_, first, err := conn.Read(ctx)
	if err != nil || !bytes.HasPrefix(first, []byte("OK")) {
		conn.CloseNow()
		return nil, errors.New("Proxmox refused the terminal ticket")
	}
	life, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	t := &pveTerminal{conn: conn, cancel: cancel, out: pr}
	go func() {
		if len(first) > 2 {
			_, _ = pw.Write(first[2:])
		}
		for {
			_, data, err := conn.Read(life)
			if err != nil {
				pw.CloseWithError(io.EOF)
				return
			}
			if _, err := pw.Write(data); err != nil {
				return
			}
		}
	}()
	go func() {
		// Proxmox closes an idle terminal websocket without its keep-alive.
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-tick.C:
				if t.send([]byte("2")) != nil {
					return
				}
			}
		}
	}()
	_ = t.Resize(cols, rows)
	return t, nil
}

// pveTerminal is a terminal over Proxmox's websocket: input as
// "0:<length>:<bytes>", a resize as "1:<cols>:<rows>:", keep-alive "2".
type pveTerminal struct {
	conn   *websocket.Conn
	cancel context.CancelFunc
	out    *io.PipeReader
	mu     sync.Mutex
	closed bool
}

func (t *pveTerminal) send(b []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return io.ErrClosedPipe
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return t.conn.Write(ctx, websocket.MessageBinary, b)
}

func (t *pveTerminal) Read(p []byte) (int, error) { return t.out.Read(p) }

func (t *pveTerminal) Write(p []byte) (int, error) {
	msg := append([]byte("0:"+strconv.Itoa(len(p))+":"), p...)
	if err := t.send(msg); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t *pveTerminal) Resize(cols, rows int) error {
	return t.send([]byte(fmt.Sprintf("1:%d:%d:", cols, rows)))
}

func (t *pveTerminal) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	t.mu.Unlock()
	t.cancel()
	_ = t.out.Close()
	return t.conn.Close(websocket.StatusNormalClosure, "")
}

func (t *pveTerminal) ExitCode() int { return -1 }
