package flows

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Conversation memory: an AI Agent with memory keeps each session's turns
// in flow_ai_messages, one row per run's exchange, sealed with the vault
// and in a neutral form without providers' thinking, so that dropping old
// turns never edits what a provider remembers. Turns stay while the Flow
// exists; Clear Conversation and idle retention archive them.

// aiMem holds memory and agent state in runs without a database (tests).
type aiMem struct {
	mu     sync.Mutex
	turns  map[string][][]llm.Message
	states map[string]agentState
	// published is when each workspace's usage was last published.
	published map[string]time.Time
}

func memKey(parts ...string) string { return strings.Join(parts, "\x00") }

// loadMemory is a session's last turns, oldest first.
func (m *Module) loadMemory(ctx context.Context, flowID, nodeID, session string, turns, retainDays int) []llm.Message {
	var rows [][]llm.Message
	if m.DB == nil {
		m.mem.mu.Lock()
		rows = slices.Clone(m.mem.turns[memKey(flowID, nodeID, session)])
		m.mem.mu.Unlock()
		if len(rows) > turns {
			rows = rows[len(rows)-turns:]
		}
	} else {
		if retainDays > 0 {
			// A session idle that long starts afresh; its turns are kept.
			_, _ = m.DB.Exec(ctx, `UPDATE flow_ai_messages SET archived_at=now() WHERE flow_id::text=$1 AND node_id=$2 AND session_id=$3 AND archived_at IS NULL
 AND NOT EXISTS (SELECT 1 FROM flow_ai_messages x WHERE x.flow_id::text=$1 AND x.node_id=$2 AND x.session_id=$3 AND x.archived_at IS NULL AND x.created_at>now()-$4::interval)`,
				flowID, nodeID, session, fmt.Sprintf("%d days", retainDays))
		}
		q, err := m.DB.Query(ctx, `SELECT content FROM (SELECT id,content FROM flow_ai_messages WHERE flow_id::text=$1 AND node_id=$2 AND session_id=$3 AND archived_at IS NULL
 ORDER BY id DESC LIMIT $4) t ORDER BY id`, flowID, nodeID, session, turns)
		if err != nil {
			return nil
		}
		defer q.Close()
		for q.Next() {
			var sealed string
			if q.Scan(&sealed) != nil {
				continue
			}
			raw, err := m.Vault.Open(sealed)
			if err != nil {
				continue
			}
			var turn []llm.Message
			if json.Unmarshal([]byte(raw), &turn) == nil {
				rows = append(rows, turn)
			}
		}
	}
	var out []llm.Message
	for _, t := range rows {
		out = append(out, t...)
	}
	return out
}

// saveMemory keeps a run's exchange as the session's newest turn.
func (m *Module) saveMemory(ctx context.Context, flowID, nodeID, session, job string, msgs []llm.Message) {
	if len(msgs) == 0 {
		return
	}
	if m.DB == nil {
		m.mem.mu.Lock()
		defer m.mem.mu.Unlock()
		if m.mem.turns == nil {
			m.mem.turns = map[string][][]llm.Message{}
		}
		k := memKey(flowID, nodeID, session)
		m.mem.turns[k] = append(m.mem.turns[k], msgs)
		return
	}
	b, _ := json.Marshal(msgs)
	ctx = context.WithoutCancel(ctx)
	if _, err := m.DB.Exec(ctx, `INSERT INTO flow_ai_messages(flow_id,node_id,session_id,job_id,content) VALUES($1,$2,$3,NULLIF($4,'')::uuid,$5)`,
		flowID, nodeID, session, job, m.Vault.Seal(string(b))); err == nil {
		_ = live.Publish(ctx, m.DB, "/flows/"+flowID+"/ai-sessions")
	}
}

func (m *Module) loadAgentState(ctx context.Context, job, path string) *agentState {
	if m.DB == nil {
		m.mem.mu.Lock()
		defer m.mem.mu.Unlock()
		if st, ok := m.mem.states[memKey(job, path)]; ok {
			return &st
		}
		return nil
	}
	var sealed string
	if m.DB.QueryRow(ctx, `SELECT state FROM flow_agent_state WHERE job_id::text=$1 AND path=$2`, job, path).Scan(&sealed) != nil {
		return nil
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		return nil
	}
	var st agentState
	if json.Unmarshal([]byte(raw), &st) != nil {
		return nil
	}
	return &st
}

func (m *Module) saveAgentState(ctx context.Context, job, path string, st *agentState) {
	if m.DB == nil {
		m.mem.mu.Lock()
		defer m.mem.mu.Unlock()
		if m.mem.states == nil {
			m.mem.states = map[string]agentState{}
		}
		c := *st
		c.Messages = slices.Clone(st.Messages)
		m.mem.states[memKey(job, path)] = c
		return
	}
	b, _ := json.Marshal(st)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO flow_agent_state(job_id,path,state) VALUES($1,$2,$3)
 ON CONFLICT (job_id,path) DO UPDATE SET state=EXCLUDED.state,updated_at=now()`, job, path, m.Vault.Seal(string(b)))
}

// Session is a conversation an AI Agent node remembers.
type Session struct {
	NodeID    string    `json:"nodeId"`
	SessionID string    `json:"sessionId"`
	Turns     int       `json:"turns"`
	LastAt    time.Time `json:"lastAt"`
}

// sessions answers GET /api/flows/{id}/ai-sessions: the conversations the
// Flow's agents remember, for people who may run it.
func (m *Module) sessions(w http.ResponseWriter, r *http.Request) {
	f, ok := m.flowFor(w, r, 1)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT node_id,session_id,count(*),max(created_at) FROM flow_ai_messages WHERE flow_id::text=$1 AND archived_at IS NULL
 GROUP BY node_id,session_id ORDER BY max(created_at) DESC LIMIT 500`, f.ID)
	if err != nil {
		platform.Error(w, 500, "Could not list conversations")
		return
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var s Session
		if rows.Scan(&s.NodeID, &s.SessionID, &s.Turns, &s.LastAt) == nil {
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

// clearSession answers POST /api/flows/{id}/ai-sessions/clear: a node's
// conversation, or all of its conversations, start afresh. The turns are
// archived, not deleted.
func (m *Module) clearSession(w http.ResponseWriter, r *http.Request) {
	f, ok := m.flowFor(w, r, 2)
	if !ok {
		return
	}
	var in struct {
		NodeID    string `json:"nodeId"`
		SessionID string `json:"sessionId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.NodeID == "" {
		platform.Error(w, 400, "Name the AI Agent node")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE flow_ai_messages SET archived_at=now() WHERE flow_id::text=$1 AND node_id=$2 AND ($3='' OR session_id=$3) AND archived_at IS NULL`,
		f.ID, in.NodeID, in.SessionID)
	if err != nil {
		platform.Error(w, 500, "Could not clear the conversation")
		return
	}
	platform.Audit(m.DB, r, "flow.ai.memory.clear", f.ID+"/"+in.NodeID, "success")
	platform.JSON(w, 200, map[string]any{"archived": tag.RowsAffected()})
}

// flowFor loads the Flow a request names, for a caller with at least
// level on it (1 read, 2 run, 3 write).
func (m *Module) flowFor(w http.ResponseWriter, r *http.Request, level int) (Flow, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return Flow{}, false
	}
	f, err := m.load(r.Context(), "", r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Flow not found")
		return Flow{}, false
	}
	if got, _ := workspaces.CallerItemLevel(r.Context(), m.DB, "flow", f.ID); got < level {
		platform.Error(w, 404, "Flow not found")
		return Flow{}, false
	}
	return f, true
}
