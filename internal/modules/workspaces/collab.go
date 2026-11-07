package workspaces

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/platform"
)

// CollabProtocol is the WebSocket subprotocol for co-editing an Action or
// a Flow.
//
// Binary frames carry a one-byte tag and a Yjs payload: 0 a document
// update, 1 an awareness (presence and cursor) update, 2 a full-state
// snapshot sent when Core asks to compact. Text frames are JSON control
// messages: hello, synced, join, leave, seed, compact, saved and deleted
// from Core; client (the Yjs client ID) from the browser.
//
// Core relays and keeps the room's updates in memory without reading them,
// so a late joiner receives the same document. A room ends with its last
// editor; unsaved changes go with it. Saving still goes through the
// item's own API with its version check.
const CollabProtocol = "wmi.collab.v1"

const (
	frameUpdate    = 0
	frameAwareness = 1
	frameSnapshot  = 2

	maxPeers      = 16
	maxFrame      = 1 << 20
	compactAfter  = 2000
	compactBytes  = 4 << 20
	peerQueue     = 4096
	writeDeadline = 10 * time.Second
)

var peerColors = []string{"#00cbea", "#f331c5", "#3ddc97", "#ffb020", "#5b8cff", "#a879ff", "#ff6b6b", "#7fd1ff"}

type Peer struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	// ClientID is the browser's Yjs client ID, once known.
	ClientID uint64 `json:"clientId,omitempty"`
}

type message struct {
	kind websocket.MessageType
	data []byte
}

type peer struct {
	Peer
	send      chan message
	awareness []byte
	closed    bool
}

type room struct {
	peers map[int]*peer
	log   [][]byte
	size  int
	// seeder is the peer asked to load the saved item into an empty room.
	seeder int
	// compactor was asked for a snapshot covering log[:compactFrom].
	compactor, compactFrom int
}

type hub struct {
	mu    sync.Mutex
	rooms map[string]*room
	next  int
}

func newHub() *hub { return &hub{rooms: map[string]*room{}} }

func control(v any) message {
	b, _ := json.Marshal(v)
	return message{websocket.MessageText, b}
}

// enqueue queues a message; a peer that falls this far behind is dropped
// rather than slowing the room down. Callers hold the hub lock.
func (p *peer) enqueue(msg message) {
	if p.closed {
		return
	}
	select {
	case p.send <- msg:
	default:
		p.closed = true
		close(p.send)
	}
}

func (rm *room) others(except int, msg message) {
	for id, p := range rm.peers {
		if id != except {
			p.enqueue(msg)
		}
	}
}

func (rm *room) list() []Peer {
	out := []Peer{}
	for _, p := range rm.peers {
		out = append(out, p.Peer)
	}
	return out
}

// join adds a peer and queues the room's state for it.
func (h *hub) join(key, noun, name string) (*room, *peer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rm := h.rooms[key]
	if rm == nil {
		rm = &room{peers: map[int]*peer{}, seeder: -1, compactor: -1}
		h.rooms[key] = rm
	}
	if len(rm.peers) >= maxPeers {
		return nil, nil, errors.New("Too many people are editing this " + noun)
	}
	h.next++
	p := &peer{Peer: Peer{ID: h.next, Name: name, Color: peerColors[h.next%len(peerColors)]}, send: make(chan message, peerQueue)}
	seed := len(rm.log) == 0 && rm.peers[rm.seeder] == nil
	if seed {
		rm.seeder = p.ID
	}
	p.enqueue(control(map[string]any{"type": "hello", "you": p.Peer, "seed": seed, "peers": rm.list()}))
	for _, frame := range rm.log {
		p.enqueue(message{websocket.MessageBinary, frame})
	}
	for _, other := range rm.peers {
		if other.awareness != nil {
			p.enqueue(message{websocket.MessageBinary, other.awareness})
		}
	}
	p.enqueue(control(map[string]string{"type": "synced"}))
	rm.others(-1, control(map[string]any{"type": "join", "peer": p.Peer}))
	rm.peers[p.ID] = p
	return rm, p, nil
}

// leave removes a peer; the last one ends the room.
func (h *hub) leave(key string, rm *room, p *peer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(rm.peers, p.ID)
	if !p.closed {
		p.closed = true
		close(p.send)
	}
	if len(rm.peers) == 0 {
		delete(h.rooms, key)
		return
	}
	rm.others(-1, control(map[string]any{"type": "leave", "peer": p.Peer}))
	if rm.compactor == p.ID {
		rm.compactor = -1
	}
	// Someone else loads the saved item if the seeder left first.
	if len(rm.log) == 0 && rm.seeder == p.ID {
		for id, other := range rm.peers {
			rm.seeder = id
			other.enqueue(control(map[string]string{"type": "seed"}))
			break
		}
	}
}

// receive handles one frame from a peer.
func (h *hub) receive(rm *room, p *peer, kind websocket.MessageType, data []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if kind == websocket.MessageText {
		var c struct {
			Type     string `json:"type"`
			ClientID uint64 `json:"clientId"`
		}
		if json.Unmarshal(data, &c) == nil && c.Type == "client" {
			p.ClientID = c.ClientID
		}
		return
	}
	if len(data) < 2 {
		return
	}
	switch data[0] {
	case frameUpdate:
		frame := append([]byte(nil), data...)
		rm.log = append(rm.log, frame)
		rm.size += len(frame)
		rm.others(p.ID, message{websocket.MessageBinary, frame})
		if rm.compactor < 0 && (len(rm.log) > compactAfter || rm.size > compactBytes) {
			rm.compactor, rm.compactFrom = p.ID, len(rm.log)
			p.enqueue(control(map[string]string{"type": "compact"}))
		}
	case frameAwareness:
		p.awareness = append([]byte(nil), data...)
		rm.others(p.ID, message{websocket.MessageBinary, p.awareness})
	case frameSnapshot:
		if rm.compactor != p.ID {
			return
		}
		// The snapshot covers every update queued to this peer before it
		// was asked; later updates stay. Yjs ignores updates it already has.
		snapshot := append([]byte{frameUpdate}, data[1:]...)
		rest := rm.log[rm.compactFrom:]
		rm.log = append([][]byte{snapshot}, rest...)
		rm.size = len(snapshot)
		for _, f := range rest {
			rm.size += len(f)
		}
		rm.compactor = -1
	}
}

// broadcast sends a control message to everyone editing an item.
func (h *hub) broadcast(key string, v any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if rm := h.rooms[key]; rm != nil {
		rm.others(-1, control(v))
	}
}

// Saved tells everyone editing an Action that a version was deployed, so
// their next save is checked against it, or that the shared draft was saved.
func (m *Module) Saved(actionID string, version int, by string, draft bool) {
	m.collab.broadcast("action:"+actionID, map[string]any{"type": "saved", "version": version, "by": by, "draft": draft})
}

// Deleted tells everyone editing an Action that it moved to the trash.
func (m *Module) Deleted(actionID, by string) {
	m.collab.broadcast("action:"+actionID, map[string]any{"type": "deleted", "by": by})
}

// FlowSaved tells everyone editing a Flow that a version was saved (or
// restored, or converted), so they compare it with the shared draft.
func (m *Module) FlowSaved(flowID string, version int, by string) {
	m.collab.broadcast("flow:"+flowID, map[string]any{"type": "saved", "version": version, "by": by})
}

// FlowDeleted tells everyone editing a Flow that it moved to the trash.
func (m *Module) FlowDeleted(flowID, by string) {
	m.collab.broadcast("flow:"+flowID, map[string]any{"type": "deleted", "by": by})
}

// collabItems are the items people co-edit: the room key prefix, the
// table and the noun messages use.
var collabItems = map[string]struct{ table, noun string }{
	"action": {"actions", "Action"},
	"flow":   {"flows", "Flow"},
}

// collaborate joins the co-editing room of an Action or a Flow. Editing
// needs the administrator role, which workspace Developers are raised to
// on their own items, so only people who may save join.
func (m *Module) collaborate(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { m.joinRoom(kind, w, r) }
}

func (m *Module) joinRoom(kind string, w http.ResponseWriter, r *http.Request) {
	item := collabItems[kind]
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if err := platform.WebSocketOrigin(r, m.Secure); err != nil {
		status := 403
		if errors.Is(err, platform.ErrWebSocketQuery) {
			status = 400
		}
		platform.Error(w, status, err.Error())
		return
	}
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), CollabProtocol) {
		platform.Error(w, 400, "Request the "+CollabProtocol+" WebSocket subprotocol")
		return
	}
	id := r.PathValue("id")
	var exists bool
	if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM `+item.table+` WHERE id::text=$1)`, id).Scan(&exists); !exists {
		platform.Error(w, 404, item.noun+" not found")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{CollabProtocol}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if conn.Subprotocol() != CollabProtocol {
		conn.Close(websocket.StatusPolicyViolation, CollabProtocol+" required")
		return
	}
	conn.SetReadLimit(maxFrame)
	key := kind + ":" + id
	rm, p, err := m.collab.join(key, item.noun, platform.CurrentUser(r).Username)
	if err != nil {
		conn.Close(websocket.StatusTryAgainLater, err.Error())
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for msg := range p.send {
			wctx, stop := context.WithTimeout(ctx, writeDeadline)
			err := conn.Write(wctx, msg.kind, msg.data)
			stop()
			if err != nil {
				cancel()
				return
			}
		}
		// The queue closed: the peer left or fell too far behind.
		conn.Close(websocket.StatusTryAgainLater, "Reconnect to keep editing together")
		cancel()
	}()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		m.collab.receive(rm, p, typ, data)
	}
	m.collab.leave(key, rm, p)
	cancel()
	<-done
}
