package teleport

import (
	"context"
	"strconv"
	"time"
)

// SessionSummary is a Teleport session as Remote Access's Sessions page
// lists it beside its own (docs/REMOTE-ACCESS.md, "Teleport sessions").
type SessionSummary struct {
	Session
	// ServerID is the WeManageIt Server its node maps to, or "".
	ServerID   string `json:"serverId,omitempty"`
	Cluster    string `json:"cluster"`
	Connection string `json:"connectionName"`
}

// RecentSessions lists Teleport sessions newest first, from the clusters'
// audit logs as WeManageIt has read them: live only when live is set,
// started before before when it is not zero, at most limit.
func (m *Module) RecentSessions(ctx context.Context, before time.Time, live bool, limit int) ([]SessionSummary, error) {
	conns, err := m.connections(ctx, false)
	if err != nil {
		return nil, err
	}
	byID := map[string]Connection{}
	for _, c := range conns {
		byID[c.ID] = c
	}
	q := `SELECT connection::text,session_id,node_id,COALESCE(server_id,''),user_name,login,impersonator,terminal_id,started_at,ended_at FROM teleport_sessions WHERE true`
	args := []any{}
	if live {
		q += ` AND ended_at IS NULL`
	}
	if !before.IsZero() {
		args = append(args, before)
		q += ` AND started_at<$1`
	}
	args = append(args, limit)
	q += ` ORDER BY started_at DESC LIMIT $` + strconv.Itoa(len(args))
	rows, err := m.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionSummary{}
	for rows.Next() {
		var s SessionSummary
		if err := rows.Scan(&s.Session.Connection, &s.ID, &s.Node, &s.ServerID, &s.User, &s.Login, &s.Impersonator, &s.TerminalID, &s.StartedAt, &s.EndedAt); err != nil {
			return nil, err
		}
		c := byID[s.Session.Connection]
		s.Cluster, s.Connection = c.Cluster, c.Name
		if c.ProxyAddress != "" {
			s.RecordingURL = webBase(c.ProxyAddress) + "/web/cluster/" + c.Cluster + "/session/" + s.ID
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
