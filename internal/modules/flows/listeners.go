package flows

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"
	"unicode/utf8"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Listener triggers keep a connection open to a broker or database and
// start a run for each message it delivers: Redis, Postgres Trigger,
// Kafka, RabbitMQ and MQTT. The leader's RunListeners keeps one listener
// for each such node of every saved graph Flow. A listener connects as
// whoever last saved the Flow, with the node's Connection Resource, which
// they need use access to; each connection's use is audited once.
//
// A listener takes a message only when the Flow can run it: while all of
// the Flow's run slots (its concurrency) are taken, it waits, and the
// broker keeps the message. It acknowledges or commits a message only
// once its run is queued, so a message is never lost, though one may
// start two runs if Core stops between the two. A failed connection is
// opened again after a pause that doubles from one second to five
// minutes, and is reset by a connection that stayed up for a minute.

const schemaListeners = `
CREATE TABLE IF NOT EXISTS flow_listeners (
 flow_id text NOT NULL, node_id text NOT NULL, status text NOT NULL DEFAULT 'starting', error text NOT NULL DEFAULT '',
 messages bigint NOT NULL DEFAULT 0, connected_at timestamptz, last_message_at timestamptz, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (flow_id, node_id)
);
`

const (
	// listenReconcile is how often the leader follows saved changes.
	listenReconcile = 5 * time.Second
	// maxListeners bounds the connections one Core keeps open for Flows.
	maxListeners = 200
	// listenRate is the most runs a listener starts each second.
	listenRate = 20
	// listenFirstPause and listenMaxPause bound the pause before a failed
	// listener connects again; listenHealthy is how long a connection
	// must stay up to reset it.
	listenFirstPause = time.Second
	listenMaxPause   = 5 * time.Minute
	listenHealthy    = time.Minute
	// listenBusyPause is the longest a listener waits between tries while
	// the Flow's run slots are taken.
	listenBusyPause = 5 * time.Second
	// listenItemsKey is the run input that carries a listener's message
	// (the plugin triggers' key, so the trigger node reads it the same way).
	listenItemsKey = pluginItemsKey
)

// listenerNode is a trigger node that keeps a connection open.
type listenerNode interface {
	NodeType
	// listen connects with the node's parameters and resource, calls
	// l.connected once it is ready, and l.emit for each message, until ctx
	// ends (it then returns nil or ctx's error) or the connection fails.
	listen(ctx context.Context, l *listenCall) error
}

// listenCall is one connection of a listener.
type listenCall struct {
	*NodeCall
	// start queues a run with one item; connected reports the connection
	// is up.
	start     func(ctx context.Context, item map[string]any) error
	connected func()
	// key names the listener, flowID/nodeID, for a broker session that
	// outlives a connection.
	key      string
	last     time.Time
	messages int64
}

// emit starts a run with one message as its item. While the Flow's run
// slots are all taken it waits and tries again, so the broker keeps
// messages the Flow cannot run yet; it returns ctx's error if the
// listener stops first, and other errors as they come.
func (l *listenCall) emit(ctx context.Context, item map[string]any) error {
	if wait := time.Second/listenRate - time.Since(l.last); wait > 0 {
		if !sleepCtx(ctx, wait) {
			return ctx.Err()
		}
	}
	item = boundItem(item)
	pause := 250 * time.Millisecond
	for {
		err := l.start(ctx, item)
		if !errors.Is(err, jobs.ErrBusy) {
			l.last = time.Now()
			if err == nil {
				l.messages++
			}
			return err
		}
		if !sleepCtx(ctx, pause) {
			return ctx.Err()
		}
		pause = min(pause*2, listenBusyPause)
	}
}

// boundItem keeps a message's item under the item size limit: a payload
// too large is left out, and payloadBytes says how large it was.
func boundItem(item map[string]any) map[string]any {
	b, err := json.Marshal(item)
	if err == nil && len(b) <= maxItemBytes {
		return item
	}
	out := make(map[string]any, len(item)+1)
	for k, v := range item {
		out[k] = v
	}
	p, _ := json.Marshal(item["payload"])
	out["payload"], out["payloadTooLarge"], out["payloadBytes"] = nil, true, len(p)
	return out
}

// decodePayload is a message body as items see it: with parse, JSON is
// parsed; other UTF-8 text is a string, and binary data {"base64": …}.
func decodePayload(b []byte, parse bool) any {
	if parse {
		var v any
		if json.Valid(b) && json.Unmarshal(b, &v) == nil {
			return v
		}
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return map[string]any{"base64": base64.StdEncoding.EncodeToString(b)}
}

// encodePayload is a message body to send: text as it is, {"base64": …}
// as its bytes, and other values as JSON.
func encodePayload(v any) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return []byte(x), nil
	case map[string]any:
		if s, ok := x["base64"].(string); ok && len(x) == 1 {
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return nil, errors.New("the payload's base64 is not valid")
			}
			return b, nil
		}
	}
	return json.Marshal(v)
}

// listenerTrigger runs a listener trigger node at the start of a run:
// the message its listener brought. A test run from the Builder brings
// none and gets one empty item: pin a message on the trigger to test the
// nodes after it.
func listenerTrigger(c *NodeCall) [][]Item {
	in := c.input0()
	if len(in) == 1 {
		if list, ok := in[0].JSON[listenItemsKey].([]any); ok {
			return one(itemsOf(list))
		}
	}
	return one(in)
}

// --- Supervisor ------------------------------------------------------------

type listenerSet struct {
	mu      sync.Mutex
	running map[string]*runningListener
	wg      sync.WaitGroup
	full    bool
}

type runningListener struct {
	hash   string
	cancel context.CancelFunc
}

// RunListeners keeps a listener for each listener trigger node of the
// saved graph Flows until ctx ends, then stops them all. The leader runs
// it.
func (m *Module) RunListeners(ctx context.Context) {
	if m.DB == nil {
		return
	}
	t := time.NewTicker(listenReconcile)
	defer t.Stop()
	for {
		m.reconcileListeners(ctx)
		select {
		case <-ctx.Done():
			m.listeners.wg.Wait()
			return
		case <-t.C:
		}
	}
}

// listenerKey names a node's listener.
func listenerKey(flowID, nodeID string) string { return flowID + "/" + nodeID }

// listenerHash changes when what a listener connects with does: the node,
// the workspace, or who it connects as.
func listenerHash(f Flow, n Node) string {
	b, _ := json.Marshal([]any{f.WorkspaceID, f.UpdatedBy, n.Type, n.TypeVersion, n.Parameters, n.Credentials, n.Settings.Disabled})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// reconcileListeners starts the listeners of new and changed nodes and
// stops those of changed and removed ones.
func (m *Module) reconcileListeners(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	flows, err := m.eventFlows(ctx)
	if err != nil {
		return
	}
	type target struct {
		flow Flow
		node Node
		hash string
	}
	want := map[string]target{}
	var keys []string
	for _, ef := range flows {
		for _, n := range ef.listeners {
			k := listenerKey(ef.flow.ID, n.ID)
			want[k] = target{ef.flow, n, listenerHash(ef.flow, n)}
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	s := &m.listeners
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		s.running = map[string]*runningListener{}
	}
	for k, rl := range s.running {
		if t, ok := want[k]; !ok || t.hash != rl.hash {
			rl.cancel()
			delete(s.running, k)
		}
	}
	full := false
	for _, k := range keys {
		if _, ok := s.running[k]; ok {
			continue
		}
		if len(s.running) >= maxListeners {
			full = true
			break
		}
		t := want[k]
		lctx, cancel := context.WithCancel(ctx)
		s.running[k] = &runningListener{hash: t.hash, cancel: cancel}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			m.superviseListener(lctx, t.flow, t.node)
		}()
	}
	if full && !s.full {
		slog.WarnContext(ctx, "Flows: too many listener triggers; the others wait for one to stop", "max", maxListeners)
	}
	s.full = full
}

// superviseListener runs one node's listener, connecting again after a
// failure, until ctx ends.
func (m *Module) superviseListener(ctx context.Context, f Flow, n Node) {
	pause := listenFirstPause
	defer m.listenerStatus(context.WithoutCancel(ctx), f.ID, n.ID, "stopped", nil)
	for ctx.Err() == nil {
		began := time.Now()
		up := false
		m.listenerStatus(ctx, f.ID, n.ID, "connecting", nil)
		err := m.listenOnce(ctx, f, n, func() {
			up = true
			m.listenerStatus(ctx, f.ID, n.ID, "connected", nil)
		})
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("the connection ended")
		}
		if up && time.Since(began) >= listenHealthy {
			pause = listenFirstPause
		}
		m.listenerStatus(ctx, f.ID, n.ID, "retrying", err)
		slog.WarnContext(ctx, "Flows: listener failed; connecting again", "node", n.Name, "flow", f.Name, "flow_id", f.ID, "retry_in", pause.Round(time.Second), "error", err)
		// Up to a quarter more, so listeners that failed together spread out.
		if !sleepCtx(ctx, pause+time.Duration(rand.Int64N(int64(pause/4)+1))) {
			return
		}
		pause = min(pause*2, listenMaxPause)
	}
}

// listenOnce opens one connection of a node's listener as whoever last
// saved the Flow, and runs it until it fails or ctx ends.
func (m *Module) listenOnce(ctx context.Context, f Flow, n Node, connected func()) (err error) {
	ln, ok := nodeTypes[n.Type].(listenerNode)
	if !ok {
		return fmt.Errorf("%s is not a listener trigger", n.Type)
	}
	octx, u, err := m.runOwnerNamed(ctx, m.DB, f.UpdatedBy, f.ID)
	if err != nil {
		return fmt.Errorf("%s, who last saved it, can no longer run it; save it again", orName(f.UpdatedBy, "whoever saved it"))
	}
	run, err := m.exprRun(octx, f, f.Graph, "", u)
	if err != nil {
		return err
	}
	run.p.Name = f.Name
	c := &NodeCall{r: run, Node: &n, Path: n.ID, creds: &nodeCreds{}}
	defer func() { run.credentialsDone(context.WithoutCancel(ctx), c.creds, err) }()
	l := &listenCall{NodeCall: c, key: f.ID + "/" + n.ID, connected: connected, start: func(ctx context.Context, item map[string]any) error {
		if err := m.startPluginRun(ctx, m.latestFlow(f), n, "message", []any{item}); err != nil {
			return err
		}
		m.listenerMessage(ctx, f.ID, n.ID)
		return nil
	}}
	err = ln.listen(octx, l)
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		err = nil
	}
	return err
}

// latestFlow is the saved Flow as the event index last read it, so runs
// use its latest version when an edit leaves the listener as it is.
func (m *Module) latestFlow(f Flow) Flow {
	m.events.mu.Lock()
	defer m.events.mu.Unlock()
	if ef := m.events.flows[f.ID]; ef != nil {
		return ef.flow
	}
	return f
}

// listenerStatus records a listener's state for its node.
func (m *Module) listenerStatus(ctx context.Context, flowID, nodeID, status string, err error) {
	if m.DB == nil {
		return
	}
	msg := ""
	if err != nil {
		if msg = err.Error(); len(msg) > 500 {
			msg = msg[:500]
		}
	}
	_, _ = m.DB.Exec(ctx, `INSERT INTO flow_listeners (flow_id,node_id,status,error,connected_at,updated_at) VALUES ($1,$2,$3,$4,CASE WHEN $3='connected' THEN now() END,now())
 ON CONFLICT (flow_id,node_id) DO UPDATE SET status=EXCLUDED.status,updated_at=now(),
 error=CASE WHEN EXCLUDED.status IN ('connected','stopped') THEN '' WHEN EXCLUDED.error<>'' THEN EXCLUDED.error ELSE flow_listeners.error END,
 connected_at=CASE WHEN EXCLUDED.status='connected' THEN now() ELSE flow_listeners.connected_at END`, flowID, nodeID, status, msg)
}

// listenerMessage counts a message that started a run.
func (m *Module) listenerMessage(ctx context.Context, flowID, nodeID string) {
	if m.DB != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE flow_listeners SET messages=messages+1,last_message_at=now() WHERE flow_id=$1 AND node_id=$2`, flowID, nodeID)
	}
}

// ListenerInfo is a listener trigger node's state.
type ListenerInfo struct {
	// Status is connecting, connected, retrying or stopped.
	Status        string     `json:"status"`
	Error         string     `json:"error,omitempty"`
	Messages      int64      `json:"messages"`
	ConnectedAt   *time.Time `json:"connectedAt"`
	LastMessageAt *time.Time `json:"lastMessageAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
}

// listenerInfo shows a saved listener trigger node's state, for whoever
// may edit the Flow.
func (m *Module) listenerInfo(w http.ResponseWriter, r *http.Request) {
	ws := ""
	if !m.mayEdit(w, r, &ws, r.PathValue("id")) {
		return
	}
	var out ListenerInfo
	if m.DB.QueryRow(r.Context(), `SELECT status,error,messages,connected_at,last_message_at,updated_at FROM flow_listeners WHERE flow_id=$1 AND node_id=$2`,
		r.PathValue("id"), r.PathValue("node")).Scan(&out.Status, &out.Error, &out.Messages, &out.ConnectedAt, &out.LastMessageAt, &out.UpdatedAt) != nil {
		platform.Error(w, 404, "Save the Flow to start this trigger's listener")
		return
	}
	platform.JSON(w, 200, out)
}

// sleepCtx waits for d, or reports false when ctx ends first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
