package agents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/filechannel"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

type terminalHandoff struct {
	conn *websocket.Conn
	done chan struct{}
}

// Terminal asks an agent to start a host shell or container exec. The agent
// receives the request through its normal poll and opens a signed WebSocket
// back to Core, so terminals need no inbound connection to the server.
func (m *Module) Terminal(ctx context.Context, id string, spec terminal.Spec) (terminal.Session, error) {
	if err := m.reachable(ctx, id); err != nil {
		return nil, err
	}
	body, _ := json.Marshal(spec)
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	p, err := m.start(wait, id, agentprotocol.Task{Kind: "terminal", Body: body})
	if err != nil {
		return nil, err
	}
	defer p.cancel()
	select {
	case h := <-p.terminal:
		var once sync.Once
		return terminal.Remote(ctx, h.conn, func() { once.Do(func() { close(h.done) }) })
	case result := <-p.results:
		// Agents that predate terminals reject the task kind.
		if result.Error == "Unknown agent operation" {
			return nil, errors.New("This server's agent does not support terminals; upgrade the agent")
		}
		return nil, errors.New("The server agent could not open a terminal: " + result.Error)
	case <-p.ctx.Done():
		return nil, errors.New("The server agent did not open the terminal in time")
	}
}

// terminalSocket accepts the agent's WebSocket for a pending terminal task.
// The upgrade request is signed like every other agent request.
func (m *Module) terminalSocket(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, err := m.authenticate(r, nil)
	if err != nil {
		refuseAgent(w, err)
		return
	}
	// One WebSocket per terminal task: it is the task's confirmation, so a
	// terminal offered again never opens twice.
	m.mu.Lock()
	p := m.tasks[r.PathValue("task")]
	ok := p != nil && p.agent == id && p.terminal != nil && p.ctx.Err() == nil && !p.socket
	if ok {
		p.socket = true
		p.heardFrom()
	}
	m.mu.Unlock()
	if !ok {
		platform.Error(w, 410, "Terminal request is no longer active")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{terminal.AgentProtocol}})
	if err != nil {
		return
	}
	if conn.Subprotocol() != terminal.AgentProtocol {
		conn.Close(websocket.StatusPolicyViolation, terminal.AgentProtocol+" required")
		return
	}
	h := terminalHandoff{conn: conn, done: make(chan struct{})}
	select {
	case p.terminal <- h:
	case <-p.ctx.Done():
		conn.Close(websocket.StatusTryAgainLater, "terminal request expired")
		return
	}
	kind := "agent-terminal"
	var spec terminal.Spec
	if json.Unmarshal(p.task.Body, &spec) == nil {
		switch spec.Mode {
		case filechannel.Mode:
			kind = "agent-files"
		case "connector":
			kind = "agent-connector"
		}
	}
	// The socket ends when the agent is revoked or removed, even mid-session.
	forget := m.live().Add(platform.LiveSocket{Kind: kind, Agent: id,
		Check: func(ctx context.Context) error {
			var revoked bool
			if err := m.DB.QueryRow(ctx, `SELECT revoked FROM agents WHERE id::text=$1`, id).Scan(&revoked); err != nil || revoked {
				return errors.New("The server's agent was revoked")
			}
			return m.personalRefuses(ctx, id, p.task, p.assist)
		},
		Close: func(reason string) { conn.Close(websocket.StatusPolicyViolation, platform.CloseReason(reason)) }})
	defer forget()
	// Keep the handler alive for the life of the terminal.
	<-h.done
}

func (m *Module) live() *platform.Registry {
	if m.Live != nil {
		return m.Live
	}
	return platform.Live
}
