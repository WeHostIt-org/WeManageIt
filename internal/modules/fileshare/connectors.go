package fileshare

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/lanaddr"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// LAN connectors (design §8): an agent started with -file-connector
// presents chosen shares to its own network over NFS. Core keeps one
// connection per connector open from the leader: the agent listens only
// while it lasts, and Core serves the shares to it as SFTP with the
// connector's identity, read-only, so grants, Activity and audit work as
// for Core's own listeners.

// FileConnector is a LAN connector. State is off, starting, listening,
// option-missing, agent-too-old, port-in-use, offline or error.
type FileConnector struct {
	ID            string           `json:"id"`
	EnvironmentID string           `json:"environmentId"`
	Server        string           `json:"server"`
	Protocol      string           `json:"protocol"`
	Listen        []string         `json:"listen"`
	AllowCIDRs    []string         `json:"allowCidrs"`
	Shares        []ConnectorShare `json:"shares"`
	IdentityID    string           `json:"identityId"`
	Identity      string           `json:"identity"`
	Enabled       bool             `json:"enabled"`
	Options       ConnectorOptions `json:"options"`
	State         string           `json:"state"`
	StateDetail   string           `json:"stateDetail"`
	SeenAt        *time.Time       `json:"seenAt,omitempty"`
	CreatedAt     time.Time        `json:"createdAt"`
	UpdatedAt     time.Time        `json:"updatedAt"`
	Version       int              `json:"version"`
}

// ConnectorShare is a share a connector presents. Elsewhere is set when
// the share lives on another server, whose traffic then passes through
// the connector's server.
type ConnectorShare struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	Server    string `json:"server"`
	Elsewhere bool   `json:"elsewhere"`
}

// ConnectorOptions: UID and GID are the owner NFS clients see on every
// file (default 65534, nobody).
type ConnectorOptions struct {
	UID uint32 `json:"uid"`
	GID uint32 `json:"gid"`
}

// FileConnectorInput adds or changes a connector. Version is required to
// change one.
type FileConnectorInput struct {
	EnvironmentID string           `json:"environmentId"`
	Protocol      string           `json:"protocol"`
	Listen        []string         `json:"listen"`
	AllowCIDRs    []string         `json:"allowCidrs"`
	Shares        []string         `json:"shares"`
	IdentityID    string           `json:"identityId"`
	Enabled       bool             `json:"enabled"`
	Options       ConnectorOptions `json:"options"`
	Version       int              `json:"version"`
}

// ConnectorServer is what a server's agent says about connectors: the
// protocols its -file-connector option allows, and its addresses.
type ConnectorServer struct {
	Protocols  []string             `json:"protocols"`
	Interfaces []ConnectorInterface `json:"interfaces"`
	// Problem says why the agent could not answer (too old, offline).
	Problem string `json:"problem,omitempty"`
}

// ConnectorInterface is one address of the server.
type ConnectorInterface struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Private bool   `json:"private"`
}

const connectorColumns = `c.id,c.environment_id,coalesce(e.name,''),c.protocol,c.listen,c.allow_cidrs::text[],c.shares::text[],coalesce(c.identity_id::text,''),coalesce(u.username,''),c.enabled,c.options,c.state,c.state_detail,c.seen_at,c.created_at,c.updated_at,c.version`
const connectorFrom = ` FROM file_connectors c LEFT JOIN environments e ON e.id=c.environment_id LEFT JOIN users u ON u.id=c.identity_id`

type connectorRow struct {
	FileConnector
	shareIDs []string
}

func scanConnector(row pgx.Row) (connectorRow, error) {
	var c connectorRow
	var opts []byte
	err := row.Scan(&c.ID, &c.EnvironmentID, &c.Server, &c.Protocol, &c.Listen, &c.AllowCIDRs, &c.shareIDs, &c.IdentityID, &c.Identity, &c.Enabled, &opts, &c.State, &c.StateDetail, &c.SeenAt, &c.CreatedAt, &c.UpdatedAt, &c.Version)
	if err != nil {
		return c, err
	}
	_ = json.Unmarshal(opts, &c.Options)
	return c, nil
}

func (m *Module) connectors(ctx context.Context, id string) ([]FileConnector, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+connectorColumns+connectorFrom+` WHERE ($1='' OR c.id::text=$1) ORDER BY lower(coalesce(e.name,'')),c.protocol`, id)
	if err != nil {
		return nil, err
	}
	list := []connectorRow{}
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, c)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	out := make([]FileConnector, 0, len(list))
	for _, c := range list {
		c.Shares = []ConnectorShare{}
		if len(c.shareIDs) > 0 {
			srows, err := m.DB.Query(ctx, `SELECT s.id::text,s.name,s.slug,coalesce(e.name,''),coalesce(s.environment_id::text,'') FROM file_shares s LEFT JOIN environments e ON e.id=s.environment_id WHERE s.id::text=ANY($1) ORDER BY lower(s.name)`, c.shareIDs)
			if err != nil {
				return nil, err
			}
			for srows.Next() {
				var s ConnectorShare
				var env string
				if err := srows.Scan(&s.ID, &s.Name, &s.Slug, &s.Server, &env); err != nil {
					srows.Close()
					return nil, err
				}
				s.Elsewhere = env != c.EnvironmentID
				c.Shares = append(c.Shares, s)
			}
			srows.Close()
		}
		out = append(out, c.FileConnector)
	}
	return out, nil
}

func (m *Module) listConnectors(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.connectors(r.Context(), "")
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getConnector(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.connectors(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	if len(list) == 0 {
		platform.Error(w, 404, "Connector not found")
		return
	}
	platform.JSON(w, 200, list[0])
}

// connectorServer is GET /api/file-connectors/servers/{environment}: what
// the server's agent allows and its addresses, for the Add Connector form.
func (m *Module) connectorServer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	agent, err := m.agentOf(ctx, r.PathValue("environment"))
	if err != nil {
		fail(w, err)
		return
	}
	out := ConnectorServer{Protocols: []string{}, Interfaces: []ConnectorInterface{}}
	if m.AgentCall == nil {
		out.Problem = "Agents are not available on this Core"
		platform.JSON(w, 200, out)
		return
	}
	wait, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := m.AgentCall(wait, agent, "file-connector-info", nil)
	if err != nil {
		out.Problem = "The server's agent did not answer: " + err.Error()
		if strings.Contains(err.Error(), "Unknown agent operation") {
			out.Problem = "The server's agent is too old for LAN connectors; upgrade it"
		}
		platform.JSON(w, 200, out)
		return
	}
	var got ConnectorServer
	if json.Unmarshal(raw, &got) != nil {
		out.Problem = "The server's agent sent an invalid answer"
		platform.JSON(w, 200, out)
		return
	}
	// The agent's report is only a hint for the form; Core decides what is
	// private itself.
	for _, p := range got.Protocols {
		if p == "nfs" || p == "smb" {
			out.Protocols = append(out.Protocols, p)
		}
	}
	for _, i := range got.Interfaces {
		a, err := netip.ParseAddr(i.Address)
		if err != nil || len(out.Interfaces) >= 64 {
			continue
		}
		name := i.Name
		if len(name) > 32 {
			name = name[:32]
		}
		out.Interfaces = append(out.Interfaces, ConnectorInterface{Name: name, Address: a.String(), Private: lanaddr.Private(a)})
	}
	platform.JSON(w, 200, out)
}

func (m *Module) createConnector(w http.ResponseWriter, r *http.Request) { m.saveConnector(w, r, "") }
func (m *Module) updateConnector(w http.ResponseWriter, r *http.Request) {
	m.saveConnector(w, r, r.PathValue("id"))
}

// checkConnector validates and normalises a connector's settings.
func (m *Module) checkConnector(ctx context.Context, in *FileConnectorInput) error {
	bad := func(msg string) error { return &hostinfo.Error{Status: 400, Message: msg} }
	switch in.Protocol {
	case "nfs":
	case "smb":
		return bad("SMB connectors are not available: no sound pure-Go SMB server exists yet. Use WebDAV, SFTP or an NFS connector")
	default:
		return bad("Protocol must be nfs")
	}
	if _, err := m.agentOf(ctx, in.EnvironmentID); err != nil {
		return bad("Choose a server with an agent")
	}
	if len(in.Listen) == 0 || len(in.Listen) > 8 {
		return bad("Choose 1 to 8 addresses to listen on")
	}
	listen := []string{}
	for _, l := range in.Listen {
		l = strings.TrimSpace(l)
		ap, err := netip.ParseAddrPort(l)
		if err != nil {
			a, aerr := netip.ParseAddr(l)
			if aerr != nil {
				return bad(fmt.Sprintf("%q is not an address", l))
			}
			ap = netip.AddrPortFrom(a, 2049)
		}
		if ap.Port() == 0 {
			ap = netip.AddrPortFrom(ap.Addr(), 2049)
		}
		if !privateAddr(ap.Addr()) {
			return bad(fmt.Sprintf("%s is not a private address: connectors never listen on public, loopback or wildcard addresses", ap.Addr()))
		}
		if !slices.Contains(listen, ap.String()) {
			listen = append(listen, ap.String())
		}
	}
	in.Listen = listen
	if len(in.AllowCIDRs) == 0 || len(in.AllowCIDRs) > 64 {
		return bad("Clients Allowed is required: 1 to 64 private networks")
	}
	cidrs := []string{}
	for _, c := range in.AllowCIDRs {
		c = strings.TrimSpace(c)
		p, err := netip.ParsePrefix(c)
		if err != nil {
			a, aerr := netip.ParseAddr(c)
			if aerr != nil {
				return bad(fmt.Sprintf("%q is not a network", c))
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if !privatePrefix(p) {
			return bad(fmt.Sprintf("%s is not within a private network (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7)", c))
		}
		if s := p.Masked().String(); !slices.Contains(cidrs, s) {
			cidrs = append(cidrs, s)
		}
	}
	in.AllowCIDRs = cidrs
	if len(in.Shares) > 100 {
		return bad("A connector presents at most 100 shares")
	}
	shares := []string{}
	for _, id := range in.Shares {
		var name, state string
		var protocols []string
		err := m.DB.QueryRow(ctx, `SELECT name,state,protocols FROM file_shares WHERE id::text=$1`, id).Scan(&name, &state, &protocols)
		if err != nil {
			return bad("A chosen share does not exist")
		}
		if state != "active" {
			return bad(fmt.Sprintf("%s is archived", name))
		}
		if !slices.Contains(protocols, in.Protocol) {
			return bad(fmt.Sprintf("%s does not allow NFS: add NFS to its protocols first", name))
		}
		if !slices.Contains(shares, id) {
			shares = append(shares, id)
		}
	}
	in.Shares = shares
	if in.IdentityID != "" {
		if err := m.accountActive(ctx, in.IdentityID); err != nil {
			return bad("The identity must be an active person or Share User")
		}
	}
	if in.Enabled && (len(in.Shares) == 0 || in.IdentityID == "") {
		return bad("An enabled connector needs at least one share and an identity whose grants it uses")
	}
	if in.Options.UID == 0 && in.Options.GID == 0 {
		in.Options.UID, in.Options.GID = 65534, 65534
	}
	return nil
}

func (m *Module) saveConnector(w http.ResponseWriter, r *http.Request, id string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in FileConnectorInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var cur *FileConnector
	if id != "" {
		list, err := m.connectors(ctx, id)
		if err != nil {
			fail(w, err)
			return
		}
		if len(list) == 0 {
			platform.Error(w, 404, "Connector not found")
			return
		}
		cur = &list[0]
		if in.Version != cur.Version {
			platform.Error(w, 409, "Someone else changed this connector; reload and try again")
			return
		}
		// A connector stays on its server and protocol.
		in.EnvironmentID, in.Protocol = cur.EnvironmentID, cur.Protocol
	}
	if err := m.checkConnector(ctx, &in); err != nil {
		fail(w, err)
		return
	}
	// Turning a connector on opens a port on a server: confirm it's you.
	if in.Enabled && (cur == nil || !cur.Enabled) && (m.StepUp == nil || !m.StepUp(w, r)) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Confirm it's you first")
		}
		return
	}
	opts, _ := json.Marshal(in.Options)
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	action := "fileshare.connector.update"
	if cur == nil {
		id, action = platform.ID(), "fileshare.connector.create"
		_, err = tx.Exec(ctx, `INSERT INTO file_connectors(id,environment_id,protocol,listen,allow_cidrs,shares,identity_id,enabled,options,state,created_by)
 VALUES($1,$2,$3,$4,$5::cidr[],$6::uuid[],$7,$8,$9,CASE WHEN $8 THEN 'starting' ELSE 'off' END,$10)`,
			id, in.EnvironmentID, in.Protocol, in.Listen, in.AllowCIDRs, in.Shares, nullable(in.IdentityID), in.Enabled, opts, nullable(u.ID))
		if isUnique(err) {
			platform.Error(w, 409, "This server already has an "+strings.ToUpper(in.Protocol)+" connector; edit it instead")
			return
		}
	} else {
		_, err = tx.Exec(ctx, `UPDATE file_connectors SET listen=$2,allow_cidrs=$3::cidr[],shares=$4::uuid[],identity_id=$5,enabled=$6,options=$7,
 state=CASE WHEN $6 THEN 'starting' ELSE 'off' END,state_detail='',updated_at=now(),version=version+1 WHERE id=$1`,
			id, in.Listen, in.AllowCIDRs, in.Shares, nullable(in.IdentityID), in.Enabled, opts)
	}
	if err != nil {
		fail(w, err)
		return
	}
	detail := map[string]any{"environmentId": in.EnvironmentID, "protocol": in.Protocol, "listen": in.Listen, "allowCidrs": in.AllowCIDRs,
		"shares": in.Shares, "identityId": in.IdentityID, "enabled": in.Enabled}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, action, id, "success", detail)); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.kickConnectors()
	list, err := m.connectors(ctx, id)
	if err != nil || len(list) == 0 {
		fail(w, err)
		return
	}
	status := 200
	if cur == nil {
		status = 201
	}
	platform.JSON(w, status, list[0])
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "23505")
}

// lanRuns are the connectors this Core keeps open (on the leader).
type lanRuns struct {
	mu   sync.Mutex
	ctx  context.Context
	runs map[string]*lanRun
	busy bool
}

type lanRun struct {
	version int
	cancel  context.CancelFunc
	done    chan struct{}
	// retry is when a connector that failed is tried again.
	retry time.Time
}

// connectorRetry is how long a connector that could not start waits.
var connectorRetry = time.Minute

// testingLoopback lets tests use loopback addresses for connectors.
var testingLoopback bool

// TestingAllowLoopback lets tests use loopback addresses as if they were
// private. Never set outside tests.
func TestingAllowLoopback(on bool) { testingLoopback = on }

func privateAddr(a netip.Addr) bool {
	return lanaddr.Private(a) || (testingLoopback && a.IsLoopback())
}

func privatePrefix(p netip.Prefix) bool {
	return lanaddr.PrivatePrefix(p) || (testingLoopback && p.Addr().IsLoopback())
}

// StartConnectors keeps the enabled LAN connectors connected from this
// Core (leader work, from Start).
func (m *Module) StartConnectors(ctx context.Context) {
	m.lan.mu.Lock()
	m.lan.ctx = ctx
	m.lan.mu.Unlock()
	go m.superviseConnectors(ctx)
}

// kickConnectors applies saved changes now rather than at the next tick.
func (m *Module) kickConnectors() {
	m.lan.mu.Lock()
	ctx := m.lan.ctx
	for _, r := range m.lan.runs {
		r.retry = time.Time{}
	}
	m.lan.mu.Unlock()
	if ctx != nil {
		go m.superviseConnectors(ctx)
	}
}

// superviseConnectors starts enabled connectors, restarts changed ones and
// stops the rest. It runs every 15 seconds in leader work.
func (m *Module) superviseConnectors(ctx context.Context) {
	m.lan.mu.Lock()
	if m.lan.busy {
		m.lan.mu.Unlock()
		return
	}
	m.lan.busy, m.lan.ctx = true, ctx
	if m.lan.runs == nil {
		m.lan.runs = map[string]*lanRun{}
	}
	m.lan.mu.Unlock()
	defer func() {
		m.lan.mu.Lock()
		m.lan.busy = false
		m.lan.mu.Unlock()
	}()
	if ctx.Err() != nil {
		return
	}
	list, err := m.connectors(ctx, "")
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "File Sharing: listing connectors failed", "error", err)
		}
		return
	}
	seen := map[string]bool{}
	for _, c := range list {
		seen[c.ID] = true
		m.lan.mu.Lock()
		run := m.lan.runs[c.ID]
		finished := false
		if run != nil {
			select {
			case <-run.done:
				finished = true
			default:
			}
		}
		switch {
		case !c.Enabled || c.Protocol != "nfs":
			if run != nil {
				run.cancel()
				delete(m.lan.runs, c.ID)
			}
			m.lan.mu.Unlock()
			if c.State != "off" {
				m.connectorState(ctx, c.ID, c.Version, "off", "")
			}
			continue
		case run != nil && !finished && run.version == c.Version:
			m.lan.mu.Unlock()
			continue
		case run != nil && !finished:
			run.cancel()
		case run != nil && finished && run.version == c.Version && time.Now().Before(run.retry):
			m.lan.mu.Unlock()
			continue
		}
		runCtx, cancel := context.WithCancel(ctx)
		next := &lanRun{version: c.Version, cancel: cancel, done: make(chan struct{})}
		m.lan.runs[c.ID] = next
		m.lan.mu.Unlock()
		go func(c FileConnector, prev *lanRun) {
			defer close(next.done)
			defer cancel()
			if prev != nil {
				<-prev.done
			}
			state, detail := m.runConnector(runCtx, c)
			if ctx.Err() != nil {
				return
			}
			m.lan.mu.Lock()
			next.retry = time.Now().Add(connectorRetry)
			m.lan.mu.Unlock()
			m.connectorState(ctx, c.ID, c.Version, state, detail)
		}(c, run)
	}
	m.lan.mu.Lock()
	for id, run := range m.lan.runs {
		if !seen[id] {
			run.cancel()
			delete(m.lan.runs, id)
		}
	}
	m.lan.mu.Unlock()
}

// connectorState records a connector's state, unless it was changed since.
func (m *Module) connectorState(ctx context.Context, id string, version int, state, detail string) {
	if len(detail) > 500 {
		detail = detail[:500]
	}
	_, _ = m.DB.Exec(ctx, `UPDATE file_connectors SET state=$3,state_detail=$4,seen_at=CASE WHEN $3='listening' THEN now() ELSE seen_at END WHERE id=$1 AND version=$2`, id, version, state, detail)
}

// runConnector opens the connector's connection and serves its shares
// until it ends. It returns the state to record afterwards.
func (m *Module) runConnector(ctx context.Context, c FileConnector) (string, string) {
	if m.Connect == nil {
		return "error", "Agents are not available on this Core"
	}
	agent, err := m.agentOf(ctx, c.EnvironmentID)
	if err != nil {
		return "offline", "The server has no agent"
	}
	m.connectorState(ctx, c.ID, c.Version, "starting", "")
	ids := map[string]bool{}
	for _, s := range c.Shares {
		ids[s.ID] = true
	}
	sess, err := m.connectorSession(ctx, c, ids)
	if err != nil {
		return "error", "The identity cannot use shares: " + err.Error()
	}
	defer sess.End()
	spec := terminal.Spec{Mode: "connector", Connector: &terminal.ConnectorSpec{Protocol: c.Protocol, Listen: c.Listen, AllowCIDRs: c.AllowCIDRs, UID: c.Options.UID, GID: c.Options.GID}}
	wait, cancel := context.WithTimeout(ctx, 45*time.Second)
	conn, err := m.Connect(wait, agent, spec)
	cancel()
	if err != nil {
		return connectorProblem(err)
	}
	done := make(chan struct{})
	var lost sync.Once
	lostAccess := false
	sess.OnEnd(func(error) { lost.Do(func() { lostAccess = true }); conn.Close() })
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()
	m.connectorState(ctx, c.ID, c.Version, "listening", "")
	srv := m.sftpServer(ctx, sess, conn)
	_ = srv.Serve()
	close(done)
	srv.Close()
	conn.Close()
	if ctx.Err() != nil {
		return "off", ""
	}
	detail := "The connection to the server's agent ended; Core reconnects within a minute"
	lost.Do(func() {})
	if lostAccess {
		detail = "The identity lost access to a presented share; Core reconnects within a minute"
	}
	return "offline", detail
}

// connectorProblem turns an agent's refusal into a state.
func connectorProblem(err error) (string, string) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "-file-connector"):
		return "option-missing", msg
	case strings.Contains(msg, "Unknown terminal mode"), strings.Contains(msg, "does not support terminals"), strings.Contains(msg, "Invalid connector request"):
		return "agent-too-old", "Upgrade the server's agent"
	case strings.Contains(msg, "address already in use"), strings.Contains(msg, "Only one usage of each socket address"):
		return "port-in-use", msg
	case strings.Contains(msg, "Cannot listen"):
		return "error", msg
	case strings.Contains(msg, "not connected"), strings.Contains(msg, "did not open"), strings.Contains(msg, "asleep"), strings.Contains(msg, "offline"):
		return "offline", msg
	}
	return "error", msg
}

// connectorSession is the connector's file session: its identity's
// grants for NFS, only on the shares it presents, read-only.
func (m *Module) connectorSession(ctx context.Context, c FileConnector, shares map[string]bool) (*Session, error) {
	s := &Session{m: m, Caller: Caller{UserID: c.IdentityID, Protocol: c.Protocol, Session: newSessionID(c.Protocol)},
		Method: "connector", only: shares, readOnly: true}
	if err := s.refresh(ctx, true); err != nil {
		return nil, err
	}
	return s, nil
}
