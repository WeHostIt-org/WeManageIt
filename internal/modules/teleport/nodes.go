package teleport

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
	tp "wemanageit/internal/teleport"
)

// ServerLabel is the static label on a node (in its teleport.yaml) that
// names the WeManageIt Server it is: the Server's ID or name.
const ServerLabel = "wemanageit/server"

// Node is a Teleport node and the Server it is matched to.
type Node struct {
	Connection string            `json:"connection"`
	ID         string            `json:"id"`
	Hostname   string            `json:"hostname"`
	Addr       string            `json:"addr"`
	Version    string            `json:"version"`
	SubKind    string            `json:"subKind,omitempty"`
	Labels     map[string]string `json:"labels"`
	ServerID   string            `json:"serverId"`
	ServerName string            `json:"serverName,omitempty"`
	// Match is label, hostname, address, manual, ambiguous (Candidates
	// Servers match) or none.
	Match      string     `json:"match"`
	Manual     bool       `json:"manual"`
	Candidates int        `json:"candidates"`
	FirstSeen  time.Time  `json:"firstSeen"`
	LastSeen   time.Time  `json:"lastSeen"`
	GoneAt     *time.Time `json:"goneAt,omitempty"`
}

// matchNode finds the Server a node is: by its label, else by a unique
// hostname, else by a unique address. It returns the match kind and how
// many Servers fit when more than one does.
func matchNode(n tp.Node, servers []ServerFacts) (serverID, match string, candidates int) {
	if v := strings.TrimSpace(n.Labels[ServerLabel]); v != "" {
		for _, s := range servers {
			if s.ID == v || strings.EqualFold(s.Name, v) {
				return s.ID, "label", 1
			}
		}
	}
	if h := strings.ToLower(strings.TrimSuffix(n.Hostname, ".")); h != "" {
		var found []string
		for _, s := range servers {
			names := append([]string{s.Name}, s.Hostnames...)
			for _, name := range names {
				if strings.ToLower(strings.TrimSuffix(name, ".")) == h {
					found = append(found, s.ID)
					break
				}
			}
		}
		switch len(found) {
		case 1:
			return found[0], "hostname", 1
		case 0:
		default:
			return "", "ambiguous", len(found)
		}
	}
	host := n.Addr
	if h, _, err := net.SplitHostPort(n.Addr); err == nil {
		host = h
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() && !ip.IsLoopback() {
		var found []string
		for _, s := range servers {
			for _, a := range s.Addresses {
				if other := net.ParseIP(a); other != nil && other.Equal(ip) {
					found = append(found, s.ID)
					break
				}
			}
		}
		switch len(found) {
		case 1:
			return found[0], "address", 1
		case 0:
		default:
			return "", "ambiguous", len(found)
		}
	}
	return "", "none", 0
}

// syncNodes reads the cluster's nodes and matches them to Servers. A node
// that is no longer listed is marked gone, never deleted, and an
// administrator's manual choice is kept.
func (m *Module) syncNodes(ctx context.Context, c Connection) {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cl, err := m.cluster(cctx, c)
	if err != nil {
		return
	}
	nodes, err := cl.Nodes(cctx)
	if err != nil {
		slog.ErrorContext(ctx, "Teleport: could not list nodes", "connection", c.Name, "error", errorText(err))
		return
	}
	var servers []ServerFacts
	if m.Servers != nil {
		if servers, err = m.Servers(cctx); err != nil {
			slog.ErrorContext(ctx, "Teleport: could not list Servers", "connection", c.Name, "error", err)
			return
		}
	}
	changed := map[string]bool{}
	seen := make([]string, 0, len(nodes))
	for _, n := range nodes {
		seen = append(seen, n.ID)
		server, match, candidates := matchNode(n, servers)
		labels, _ := json.Marshal(n.Labels)
		var before string
		_ = m.DB.QueryRow(cctx, `SELECT server_id FROM teleport_nodes WHERE connection::text=$1 AND node_id=$2`, c.ID, n.ID).Scan(&before)
		var after string
		err := m.DB.QueryRow(cctx, `INSERT INTO teleport_nodes(connection,node_id,hostname,addr,version,sub_kind,labels,server_id,match,candidates)
 VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10)
 ON CONFLICT(connection,node_id) DO UPDATE SET hostname=$3,addr=$4,version=$5,sub_kind=$6,labels=$7::jsonb,last_seen=now(),gone_at=NULL,
 server_id=CASE WHEN teleport_nodes.manual THEN teleport_nodes.server_id ELSE $8 END,
 match=CASE WHEN teleport_nodes.manual THEN 'manual' ELSE $9 END,candidates=$10
 RETURNING server_id`, c.ID, n.ID, n.Hostname, n.Addr, n.Version, n.SubKind, string(labels), server, match, candidates).Scan(&after)
		if err != nil {
			slog.ErrorContext(ctx, "Teleport: could not store a node", "connection", c.Name, "node", n.ID, "error", err)
			continue
		}
		if before != after {
			changed[before], changed[after] = true, true
		}
	}
	rows, err := m.DB.Query(cctx, `UPDATE teleport_nodes SET gone_at=now() WHERE connection::text=$1 AND gone_at IS NULL AND NOT node_id=ANY($2) RETURNING server_id`, c.ID, seen)
	if err == nil {
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				changed[s] = true
			}
		}
		rows.Close()
	}
	paths := []string{"/teleport/connections/" + c.ID + "/nodes"}
	for s := range changed {
		if s != "" {
			paths = append(paths, "/servers/"+s+"/teleport")
		}
	}
	m.publish(ctx, paths...)
}

func (m *Module) nodes(ctx context.Context, where string, args ...any) ([]Node, error) {
	rows, err := m.DB.Query(ctx, `SELECT n.connection::text,n.node_id,n.hostname,n.addr,n.version,n.sub_kind,n.labels,n.server_id,COALESCE(e.name,''),n.match,n.manual,n.candidates,
 n.first_seen,n.last_seen,n.gone_at FROM teleport_nodes n LEFT JOIN environments e ON e.id::text=n.server_id WHERE `+where+` ORDER BY lower(n.hostname),n.node_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		var n Node
		var labels []byte
		if err := rows.Scan(&n.Connection, &n.ID, &n.Hostname, &n.Addr, &n.Version, &n.SubKind, &labels, &n.ServerID, &n.ServerName, &n.Match, &n.Manual, &n.Candidates,
			&n.FirstSeen, &n.LastSeen, &n.GoneAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(labels, &n.Labels)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (m *Module) listNodes(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.load(r.Context(), r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Teleport connection not found")
		return
	}
	list, err := m.nodes(r.Context(), `n.connection::text=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not list Teleport nodes")
		return
	}
	platform.JSON(w, 200, list)
}

// NodeMapping maps a node to a Server by hand; an empty serverId keeps it
// matched to none.
type NodeMapping struct {
	ServerID string `json:"serverId"`
}

func (m *Module) mapNode(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in NodeMapping
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.ServerID != "" {
		var ok bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1 AND kind='docker')`, in.ServerID).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Choose a Server")
			return
		}
	}
	var before string
	err := m.DB.QueryRow(r.Context(), `SELECT server_id FROM teleport_nodes WHERE connection::text=$1 AND node_id=$2`, r.PathValue("id"), r.PathValue("node")).Scan(&before)
	if err != nil {
		platform.Error(w, 404, "Teleport node not found")
		return
	}
	if _, err = m.DB.Exec(r.Context(), `UPDATE teleport_nodes SET server_id=$3,manual=true,match='manual' WHERE connection::text=$1 AND node_id=$2`,
		r.PathValue("id"), r.PathValue("node"), in.ServerID); err != nil {
		platform.Error(w, 500, "Could not map the node")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "teleport.node.map", r.PathValue("id")+"/"+r.PathValue("node"), "success", map[string]any{"server": in.ServerID, "before": before}))
	m.publish(r.Context(), "/servers/"+before+"/teleport", "/servers/"+in.ServerID+"/teleport")
	list, _ := m.nodes(r.Context(), `n.connection::text=$1 AND n.node_id=$2`, r.PathValue("id"), r.PathValue("node"))
	if len(list) == 1 {
		platform.JSON(w, 200, list[0])
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// unmapNode drops a manual mapping: the node is matched automatically
// again at the next sync.
func (m *Module) unmapNode(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE teleport_nodes SET manual=false,match='none',server_id='' WHERE connection::text=$1 AND node_id=$2`, r.PathValue("id"), r.PathValue("node"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Teleport node not found")
		return
	}
	platform.Audit(m.DB, r, "teleport.node.unmap", r.PathValue("id")+"/"+r.PathValue("node"), "success")
	m.soon(r.PathValue("id"), "nodes")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ServerAccess is a Server page's Access card: the Teleport nodes it is,
// its recent Teleport sessions, and whether Teleport Terminals can open.
type ServerAccess struct {
	Nodes    []ServerNode `json:"nodes"`
	Sessions []Session    `json:"sessions"`
	// Terminals lists the connections a Teleport Terminal can use here.
	Terminals []TerminalOption `json:"terminals"`
}

// ServerNode is a node of a Server, with its connection and links.
type ServerNode struct {
	Node
	ConnectionName string `json:"connectionName"`
	Cluster        string `json:"cluster"`
	WebURL         string `json:"webUrl"`
}

// TerminalOption is a connection a Teleport Terminal can go through.
type TerminalOption struct {
	Connection string `json:"connection"`
	Name       string `json:"name"`
	Node       string `json:"node"`
	// ConnectAs is user, wemanageit or both.
	ConnectAs string `json:"connectAs"`
}

// Session is a Teleport session on a node.
type Session struct {
	Connection   string     `json:"connection"`
	ID           string     `json:"id"`
	Node         string     `json:"node"`
	User         string     `json:"user"`
	Login        string     `json:"login"`
	Impersonator string     `json:"impersonator,omitempty"`
	TerminalID   string     `json:"terminalId,omitempty"`
	StartedAt    time.Time  `json:"startedAt"`
	EndedAt      *time.Time `json:"endedAt,omitempty"`
	// RecordingURL opens the recording in Teleport's web UI.
	RecordingURL string `json:"recordingUrl"`
}

func webBase(proxy string) string {
	host, port, err := net.SplitHostPort(proxy)
	if err != nil || port == "443" {
		return "https://" + strings.TrimSuffix(proxy, ":443")
	}
	return "https://" + net.JoinHostPort(host, port)
}

func (m *Module) serverAccess(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	out := ServerAccess{Nodes: []ServerNode{}, Sessions: []Session{}, Terminals: []TerminalOption{}}
	conns, err := m.connections(ctx, false)
	if err != nil {
		platform.Error(w, 500, "Could not read Teleport connections")
		return
	}
	byID := map[string]Connection{}
	for _, c := range conns {
		byID[c.ID] = c
	}
	nodes, err := m.nodes(ctx, `n.server_id=$1`, id)
	if err != nil {
		platform.Error(w, 500, "Could not read Teleport nodes")
		return
	}
	for _, n := range nodes {
		c := byID[n.Connection]
		out.Nodes = append(out.Nodes, ServerNode{Node: n, ConnectionName: c.Name, Cluster: c.Cluster, WebURL: webBase(c.ProxyAddress) + "/web/cluster/" + c.Cluster + "/resources"})
		if n.GoneAt == nil && c.Disconnected == nil && c.UseTerminals {
			out.Terminals = append(out.Terminals, TerminalOption{Connection: c.ID, Name: c.Name, Node: n.ID, ConnectAs: c.ConnectAs})
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT connection::text,session_id,node_id,user_name,login,impersonator,terminal_id,started_at,ended_at FROM teleport_sessions
 WHERE server_id=$1 ORDER BY started_at DESC LIMIT 20`, id)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var s Session
			if rows.Scan(&s.Connection, &s.ID, &s.Node, &s.User, &s.Login, &s.Impersonator, &s.TerminalID, &s.StartedAt, &s.EndedAt) == nil {
				c := byID[s.Connection]
				s.RecordingURL = webBase(c.ProxyAddress) + "/web/cluster/" + c.Cluster + "/session/" + s.ID
				out.Sessions = append(out.Sessions, s)
			}
		}
	}
	platform.JSON(w, 200, out)
}
