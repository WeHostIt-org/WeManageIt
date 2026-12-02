package teleport

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
	tp "wemanageit/internal/teleport"
)

// backfill is how far back reading starts for a new connection.
const backfill = 24 * time.Hour

// Limits of one read of the audit log.
const (
	eventPage    = 200
	eventsPerRun = 2000
	recentKept   = 2000
)

// auditCategory is the Audit category of a Teleport event type kept in
// the curated set, or "".
func auditCategory(typ string) string {
	switch typ {
	case "user.login":
		return "authentication"
	case "session.start", "session.end", "session.join", "session.leave", "exec", "scp", "sftp", "port", "x11-forward", "client.disconnect":
		return "access"
	}
	if strings.HasPrefix(typ, "access_request.") {
		return "authorization"
	}
	for _, p := range []string{"user.", "role.", "lock.", "bot.", "join_token.", "auth_preference.", "saml.", "oidc.", "github.", "trusted_cluster."} {
		if strings.HasPrefix(typ, p) {
			return "identity"
		}
	}
	return ""
}

// noisy events stay out of Audit even with "all": they are recorded per
// command, packet or chunk and belong in Observe.
var noisy = []string{"session.command", "session.network", "session.disk", "session.data", "session.print", "app.session.chunk", "desktop.recording", "resize"}

// scrub drops values that may hold secrets from an event: join token
// names (a token-method join token's name is the token) and anything the
// audit redaction would hide.
func scrub(typ string, raw json.RawMessage) json.RawMessage {
	var v map[string]any
	if json.Unmarshal(raw, &v) != nil {
		return json.RawMessage(`{}`)
	}
	if strings.HasPrefix(typ, "join_token.") || strings.HasPrefix(typ, "bot.join") || strings.HasPrefix(typ, "instance.join") {
		for _, k := range []string{"name", "token_name", "token"} {
			if _, ok := v[k]; ok {
				v[k] = "[redacted]"
			}
		}
	}
	out, err := json.Marshal(platform.Redact(v))
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return out
}

// readEvents reads new events from the cursor on: each goes to Observe
// logs, the curated ones (or all, or none) to Audit, and sessions to the
// Server's session list.
func (m *Module) readEvents(ctx context.Context, c Connection) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cl, err := m.cluster(cctx, c)
	if err != nil {
		return
	}
	var from time.Time
	var recent []string
	if err := m.DB.QueryRow(cctx, `SELECT from_time,recent FROM teleport_event_cursor WHERE connection::text=$1`, c.ID).Scan(&from, &recent); err != nil {
		from = time.Now().Add(-backfill)
	}
	seen := map[string]bool{}
	for _, u := range recent {
		seen[u] = true
	}
	nodes := m.nodeServers(cctx, c.ID)
	users := map[string]string{}
	touched := map[string]bool{}
	var batch []tp.Event
	key := ""
	for len(batch) < eventsPerRun {
		page, next, err := cl.Events(cctx, from, key, eventPage)
		if err != nil {
			slog.ErrorContext(ctx, "Teleport: could not read the audit log", "connection", c.Name, "error", errorText(err))
			break
		}
		for _, e := range page {
			if !seen[e.UID] {
				batch = append(batch, e)
				seen[e.UID] = true
			}
		}
		if next == "" || len(page) == 0 {
			break
		}
		key = next
	}
	if len(batch) == 0 {
		if recent == nil {
			_, _ = m.DB.Exec(cctx, `INSERT INTO teleport_event_cursor(connection,from_time) VALUES($1,$2) ON CONFLICT DO NOTHING`, c.ID, from)
		}
		return
	}
	logs := map[string][]Log{}
	last := from
	for _, e := range batch {
		server := nodes[e.ServerID]
		if server != "" {
			touched[server] = true
		}
		raw := scrub(e.Type, e.Raw)
		outcome := "success"
		if e.Success != nil && !*e.Success {
			outcome = "failure"
		}
		severity := "info"
		if outcome == "failure" {
			severity = "warning"
		}
		labels := map[string]string{"event": e.Type, "cluster": c.Cluster, "outcome": outcome}
		for k, v := range map[string]string{"user": e.User, "login": e.Login, "node": e.ServerID, "code": e.Code} {
			if v != "" {
				labels[k] = v
			}
		}
		logs[server] = append(logs[server], Log{T: e.Time, Labels: labels, Severity: severity, Body: string(raw)})
		if m.auditable(c, e.Type) {
			if _, ok := users[e.User]; !ok {
				users[e.User] = m.wmiUser(cctx, c, e.User)
			}
			resource := c.ID
			switch {
			case server != "":
				resource = server
			case e.ServerID != "":
				resource = "teleport-node:" + c.Cluster + "/" + e.ServerID
			}
			category := auditCategory(e.Type)
			if category == "" {
				category = "access"
			}
			var details map[string]any
			_ = json.Unmarshal(raw, &details)
			details = map[string]any{"teleport": details, "teleportTime": e.Time, "uid": e.UID, "cluster": c.Cluster, "connection": c.ID}
			actor := "teleport:" + e.User
			if e.User == "" {
				actor = "teleport"
			}
			if err := platform.WriteAudit(cctx, m.DB, platform.AuditEntry{Actor: actor, ActorID: users[e.User], Action: "teleport." + e.Type, Resource: resource,
				Outcome: outcome, Category: category, Details: details}); err != nil {
				slog.ErrorContext(ctx, "Teleport: could not record an event", "connection", c.Name, "event", e.UID, "error", err)
			}
		}
		m.trackSession(cctx, c, e, server)
		if e.Time.After(last) {
			last = e.Time
		}
	}
	if m.Write != nil {
		for server, lines := range logs {
			if err := m.Write(cctx, "teleport:"+c.ID, server, lines); err != nil {
				slog.ErrorContext(ctx, "Teleport: could not write events to Observe", "connection", c.Name, "error", err)
			}
		}
	}
	// The next read starts at the newest event's time and skips the
	// events already read at about that time.
	var keep []string
	for _, e := range batch {
		if !e.Time.Before(last.Add(-time.Second)) {
			keep = append(keep, e.UID)
		}
	}
	for _, u := range recent {
		if len(keep) >= recentKept {
			break
		}
		if !slices.Contains(keep, u) {
			keep = append(keep, u)
		}
	}
	if len(keep) > recentKept {
		keep = keep[:recentKept]
	}
	_, _ = m.DB.Exec(cctx, `INSERT INTO teleport_event_cursor(connection,from_time,recent,last_event_at,read_total) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(connection) DO UPDATE SET from_time=$2,recent=$3,last_event_at=$4,read_total=teleport_event_cursor.read_total+$5,updated_at=now()`,
		c.ID, last, nonNil(keep), last, len(batch))
	paths := []string{"/teleport/connections/" + c.ID}
	for s := range touched {
		paths = append(paths, "/servers/"+s+"/teleport")
	}
	m.publish(ctx, paths...)
	if len(batch) >= eventsPerRun {
		m.soon(c.ID, "events")
	}
}

func (m *Module) auditable(c Connection, typ string) bool {
	switch c.AuditLevel {
	case "none":
		return false
	case "all":
		return !slices.Contains(noisy, typ)
	}
	return auditCategory(typ) != ""
}

// nodeServers maps a connection's node IDs to their Servers.
func (m *Module) nodeServers(ctx context.Context, conn string) map[string]string {
	out := map[string]string{}
	rows, err := m.DB.Query(ctx, `SELECT node_id,server_id FROM teleport_nodes WHERE connection::text=$1 AND server_id<>''`, conn)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n, s string
		if rows.Scan(&n, &s) == nil {
			out[n] = s
		}
	}
	return out
}

// trackSession records session.start and session.end, and links a
// session to the Teleport Terminal that opened it: same connection, node,
// login and user, within two minutes.
func (m *Module) trackSession(ctx context.Context, c Connection, e tp.Event, server string) {
	if e.SessionID == "" {
		return
	}
	switch e.Type {
	case "session.start":
		terminal := ""
		m.mu.Lock()
		for id, o := range m.opened {
			if o.connection == c.ID && o.node == e.ServerID && o.login == e.Login && strings.EqualFold(o.user, e.User) && e.Time.Sub(o.at).Abs() < 2*time.Minute {
				terminal = id
				m.sessions[id] = e.SessionID
				delete(m.opened, id)
				break
			}
		}
		for id, o := range m.opened {
			if time.Since(o.at) > 10*time.Minute {
				delete(m.opened, id)
			}
		}
		m.mu.Unlock()
		_, _ = m.DB.Exec(ctx, `INSERT INTO teleport_sessions(connection,session_id,node_id,server_id,user_name,login,impersonator,terminal_id,started_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(connection,session_id) DO NOTHING`, c.ID, e.SessionID, e.ServerID, server, e.User, e.Login, e.Impersonator, terminal, e.Time)
		if terminal != "" {
			m.publish(ctx, "/terminals/"+terminal)
		}
	case "session.end":
		_, _ = m.DB.Exec(ctx, `INSERT INTO teleport_sessions(connection,session_id,node_id,server_id,user_name,login,impersonator,started_at,ended_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8) ON CONFLICT(connection,session_id) DO UPDATE SET ended_at=$8`, c.ID, e.SessionID, e.ServerID, server, e.User, e.Login, e.Impersonator, e.Time)
	}
}
