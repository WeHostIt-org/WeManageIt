package teleport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	tp "wemanageit/internal/teleport"
)

// Connection is a connected Teleport cluster, without its identity.
type Connection struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	ProxyAddress      string     `json:"proxyAddress"`
	IdentityMode      string     `json:"identityMode"`
	IdentityPath      string     `json:"identityPath"`
	HasIdentity       bool       `json:"hasIdentity"`
	ApprovalWorkspace string     `json:"approvalWorkspace"`
	UseServers        bool       `json:"useServers"`
	UseTerminals      bool       `json:"useTerminals"`
	UseRequests       bool       `json:"useRequests"`
	UseEvents         bool       `json:"useEvents"`
	ConnectAs         string     `json:"connectAs"`
	UserMapping       string     `json:"userMapping"`
	ServiceLogins     []string   `json:"serviceLogins"`
	DefaultApprovers  []string   `json:"defaultApprovers"`
	AuditLevel        string     `json:"auditLevel"`
	Cluster           string     `json:"cluster"`
	Version           string     `json:"version"`
	IdentityUser      string     `json:"identityUser"`
	IdentityExpires   *time.Time `json:"identityExpires,omitempty"`
	// Checks has one entry per Use For switch: "" when the identity's role
	// allows what it needs, else why not.
	Checks       map[string]string `json:"checks"`
	CheckedAt    *time.Time        `json:"checkedAt,omitempty"`
	HealthyAt    *time.Time        `json:"healthyAt,omitempty"`
	LastError    string            `json:"lastError,omitempty"`
	CreatedBy    string            `json:"createdBy"`
	CreatedAt    time.Time         `json:"createdAt"`
	UpdatedBy    string            `json:"updatedBy"`
	UpdatedAt    time.Time         `json:"updatedAt"`
	Disconnected *time.Time        `json:"disconnectedAt,omitempty"`
	// State is connected, unreachable, identity-expiring, checking or
	// disconnected.
	State string `json:"state"`
	// Nodes, MappedNodes and Unmatched count its nodes; PendingApply the
	// Approval answers not yet applied in Teleport; LastEventAt the newest
	// audit event read.
	Nodes        int        `json:"nodes"`
	MappedNodes  int        `json:"mappedNodes"`
	Unmatched    int        `json:"unmatched"`
	PendingApply int        `json:"pendingApply"`
	LastEventAt  *time.Time `json:"lastEventAt,omitempty"`

	identitySealed string
}

// ConnectionInput creates or changes a connection. Identity (an uploaded
// identity file, identityMode file) is write-only; leave it empty to keep
// the stored one.
type ConnectionInput struct {
	Name              string   `json:"name"`
	ProxyAddress      string   `json:"proxyAddress"`
	IdentityMode      string   `json:"identityMode"`
	IdentityPath      string   `json:"identityPath"`
	Identity          string   `json:"identity"`
	ApprovalWorkspace string   `json:"approvalWorkspace"`
	UseServers        bool     `json:"useServers"`
	UseTerminals      bool     `json:"useTerminals"`
	UseRequests       bool     `json:"useRequests"`
	UseEvents         bool     `json:"useEvents"`
	ConnectAs         string   `json:"connectAs"`
	UserMapping       string   `json:"userMapping"`
	ServiceLogins     []string `json:"serviceLogins"`
	DefaultApprovers  []string `json:"defaultApprovers"`
	AuditLevel        string   `json:"auditLevel"`
}

const connectionColumns = `c.id::text,c.name,c.proxy_addr,c.identity_mode,c.identity_path,c.identity_sealed,c.approval_workspace::text,
 c.use_servers,c.use_terminals,c.use_requests,c.use_events,c.connect_as,c.user_mapping,c.service_logins,c.default_approvers,c.audit_level,
 c.cluster,c.version,c.identity_user,c.identity_expires,c.checks,c.checked_at,c.healthy_at,c.last_error,c.created_by,c.created_at,c.updated_by,c.updated_at,
 c.disconnected_at,
 (SELECT count(*) FROM teleport_nodes n WHERE n.connection=c.id AND n.gone_at IS NULL),
 (SELECT count(*) FROM teleport_nodes n WHERE n.connection=c.id AND n.gone_at IS NULL AND n.server_id<>''),
 (SELECT count(*) FROM teleport_nodes n WHERE n.connection=c.id AND n.gone_at IS NULL AND n.server_id='' AND NOT n.manual),
 (SELECT count(*) FROM teleport_requests q WHERE q.connection=c.id AND q.apply_state='pending'),
 (SELECT last_event_at FROM teleport_event_cursor e WHERE e.connection=c.id)`

func scanConnection(row pgx.Row) (Connection, error) {
	var c Connection
	var checks []byte
	err := row.Scan(&c.ID, &c.Name, &c.ProxyAddress, &c.IdentityMode, &c.IdentityPath, &c.identitySealed, &c.ApprovalWorkspace,
		&c.UseServers, &c.UseTerminals, &c.UseRequests, &c.UseEvents, &c.ConnectAs, &c.UserMapping, &c.ServiceLogins, &c.DefaultApprovers, &c.AuditLevel,
		&c.Cluster, &c.Version, &c.IdentityUser, &c.IdentityExpires, &checks, &c.CheckedAt, &c.HealthyAt, &c.LastError, &c.CreatedBy, &c.CreatedAt, &c.UpdatedBy, &c.UpdatedAt,
		&c.Disconnected, &c.Nodes, &c.MappedNodes, &c.Unmatched, &c.PendingApply, &c.LastEventAt)
	if err != nil {
		return c, err
	}
	_ = json.Unmarshal(checks, &c.Checks)
	if c.Checks == nil {
		c.Checks = map[string]string{}
	}
	c.HasIdentity = c.IdentityMode == "tbot" || c.identitySealed != ""
	c.State = state(c)
	return c, nil
}

// state summarises a connection for its chip.
func state(c Connection) string {
	switch {
	case c.Disconnected != nil:
		return "disconnected"
	case c.CheckedAt == nil:
		return "checking"
	case c.LastError != "":
		return "unreachable"
	case c.IdentityExpires != nil && time.Until(*c.IdentityExpires) < time.Hour:
		return "identity-expiring"
	}
	return "connected"
}

func (m *Module) connections(ctx context.Context, activeOnly bool) ([]Connection, error) {
	q := `SELECT ` + connectionColumns + ` FROM teleport_connections c`
	if activeOnly {
		q += ` WHERE c.disconnected_at IS NULL`
	}
	rows, err := m.DB.Query(ctx, q+` ORDER BY c.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) load(ctx context.Context, id string) (Connection, error) {
	return scanConnection(m.DB.QueryRow(ctx, `SELECT `+connectionColumns+` FROM teleport_connections c WHERE c.id::text=$1`, id))
}

// health pings a connection and, with checks, tests what its identity's
// role allows for each Use For switch. Results are stored and alerted.
func (m *Module) health(ctx context.Context, c Connection, checks bool) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cl, err := m.cluster(cctx, c)
	var info tp.Info
	if err == nil {
		info, err = cl.Ping(cctx)
	}
	if err != nil {
		m.drop(c.ID)
		_, _ = m.DB.Exec(ctx, `UPDATE teleport_connections SET checked_at=now(),last_error=$2 WHERE id::text=$1`, c.ID, errorText(err))
		if c.HealthyAt == nil || time.Since(*c.HealthyAt) > 5*time.Minute {
			m.raise(ctx, c.ID+":unreachable", "critical", "Teleport "+c.Name+" is unreachable", errorText(err)+". Teleport Terminals and the sync with Teleport wait; everything else keeps working.")
		}
		if c.LastError == "" {
			m.publish(ctx, "/teleport/connections/"+c.ID)
		}
		return
	}
	var result map[string]string
	if checks || c.CheckedAt == nil || len(c.Checks) == 0 {
		result = m.check(cctx, cl)
	}
	var expires any
	if !info.Expires.IsZero() {
		expires = info.Expires
	}
	var raw any
	if result != nil {
		b, _ := json.Marshal(result)
		raw = string(b)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE teleport_connections SET checked_at=now(),healthy_at=now(),last_error='',cluster=$2,version=$3,identity_user=$4,identity_expires=$5,
 checks=COALESCE($6::jsonb,checks) WHERE id::text=$1`, c.ID, info.Cluster, info.Version, info.User, expires, raw)
	m.resolve(ctx, c.ID+":unreachable", "Teleport "+c.Name+" answers again")
	if !info.Expires.IsZero() && time.Until(info.Expires) < time.Hour {
		m.raise(ctx, c.ID+":identity", "warning", "Teleport identity for "+c.Name+" expires soon",
			"Core's identity expires "+info.Expires.UTC().Format(time.RFC3339)+". Check that tbot is running and renewing it, or upload a new identity file.")
	} else {
		m.resolve(ctx, c.ID+":identity", "The identity was renewed")
	}
	if c.LastError != "" || c.CheckedAt == nil || result != nil {
		m.publish(ctx, "/teleport/connections/"+c.ID)
	}
}

// check tries one call per Use For switch.
func (m *Module) check(ctx context.Context, cl tp.Cluster) map[string]string {
	out := map[string]string{}
	if _, err := cl.Nodes(ctx); err != nil {
		out["servers"] = "Cannot list nodes: " + errorText(err) + " (the role needs node list and read)"
	} else {
		out["servers"] = ""
	}
	if _, err := cl.AccessRequests(ctx); err != nil {
		out["requests"] = "Cannot read access requests: " + errorText(err) + " (the role needs access_request list, read and update)"
	} else {
		out["requests"] = ""
	}
	if _, _, err := cl.Events(ctx, time.Now().Add(-time.Minute), "", 1); err != nil {
		out["events"] = "Cannot read the audit log: " + errorText(err) + " (the role needs event and session list and read)"
	} else {
		out["events"] = ""
	}
	// Terminals need user certificates; impersonation is checked when a
	// person first opens one, since it depends on who they are.
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(pub)
	tlsPub, _ := x509.MarshalPKIXPublicKey(pub)
	if _, err := cl.UserCerts(ctx, tp.CertRequest{TTL: time.Minute, SSHPublicKey: ssh.MarshalAuthorizedKey(sshPub), TLSPublicKey: tlsPub}); err != nil {
		out["terminals"] = "Cannot get user certificates: " + errorText(err)
	} else {
		out["terminals"] = ""
	}
	return out
}

func (m *Module) raise(ctx context.Context, key, level, title, message string) {
	if m.Raise != nil {
		_ = m.Raise(ctx, "teleport:"+key, level, title, message)
	}
}

func (m *Module) resolve(ctx context.Context, key, message string) {
	if m.Resolve != nil {
		_ = m.Resolve(ctx, "teleport:"+key, message)
	}
}

// errorText is an error for people, without Teleport's stack traces.
func errorText(err error) string {
	s := err.Error()
	if i := strings.Index(s, "\n"); i > 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func (in *ConnectionInput) validate() error {
	in.Name, in.ProxyAddress, in.IdentityPath = strings.TrimSpace(in.Name), strings.TrimSpace(in.ProxyAddress), strings.TrimSpace(in.IdentityPath)
	if in.ConnectAs == "" {
		in.ConnectAs = "user"
	}
	if in.UserMapping == "" {
		in.UserMapping = "email"
	}
	if in.AuditLevel == "" {
		in.AuditLevel = "curated"
	}
	if in.ApprovalWorkspace == "" {
		in.ApprovalWorkspace = workspaces.DefaultID
	}
	if in.ServiceLogins == nil {
		in.ServiceLogins = []string{}
	}
	if in.DefaultApprovers == nil {
		in.DefaultApprovers = []string{}
	}
	if n := len([]rune(in.Name)); n == 0 || n > 80 {
		return errors.New("Use a name of up to 80 characters")
	}
	if !strings.Contains(in.ProxyAddress, ":") {
		in.ProxyAddress += ":443"
	}
	if host, port, err := net.SplitHostPort(in.ProxyAddress); err != nil || host == "" || port == "" || strings.ContainsAny(in.ProxyAddress, "/ ") {
		return errors.New("Enter the proxy address as host:port, such as teleport.example.org:443")
	}
	switch in.IdentityMode {
	case "tbot":
		if !filepath.IsAbs(in.IdentityPath) {
			return errors.New("Enter the absolute path of the identity file tbot writes, such as /var/lib/wemanageit/tbot/identity")
		}
	case "file":
		in.IdentityPath = ""
	default:
		return errors.New("Choose tbot or file for the identity")
	}
	if len(in.Identity) > 1<<20 {
		return errors.New("An identity file is at most 1 MiB")
	}
	for _, ok := range []bool{in.ConnectAs == "user" || in.ConnectAs == "wemanageit" || in.ConnectAs == "both",
		in.UserMapping == "username" || in.UserMapping == "email", in.AuditLevel == "curated" || in.AuditLevel == "all" || in.AuditLevel == "none"} {
		if !ok {
			return errors.New("Connect as user, wemanageit or both; map users by username or email; and choose curated, all or none for Audit")
		}
	}
	for _, l := range in.ServiceLogins {
		if !validLogin(l) {
			return errors.New("Use Unix login names for the logins WeManageIt may use")
		}
	}
	return nil
}

func validLogin(l string) bool {
	if l == "" || len(l) > 64 {
		return false
	}
	for _, r := range l {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// switches lists the Use For switches turned on in in.
func switches(in ConnectionInput) map[string]bool {
	return map[string]bool{"servers": in.UseServers, "terminals": in.UseTerminals, "requests": in.UseRequests, "events": in.UseEvents}
}

var switchLabel = map[string]string{"servers": "Servers", "terminals": "Terminals", "requests": "Access Requests", "events": "Audit and Observe"}

// tryConnect connects with in's identity before it is saved, so a
// connection is stored with what the role allows, and a switch the role
// does not allow is refused.
func (m *Module) tryConnect(ctx context.Context, c Connection, in ConnectionInput) (tp.Info, map[string]string, error) {
	c.ProxyAddress, c.IdentityMode, c.IdentityPath = in.ProxyAddress, in.IdentityMode, in.IdentityPath
	var identity string
	var err error
	if in.Identity != "" {
		identity = in.Identity
	} else if identity, err = m.identity(c); err != nil {
		return tp.Info{}, nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cl, err := m.Connect(cctx, in.ProxyAddress, identity)
	if err != nil {
		return tp.Info{}, nil, err
	}
	defer cl.Close()
	info, err := cl.Ping(cctx)
	if err != nil {
		return tp.Info{}, nil, err
	}
	return info, m.check(cctx, cl), nil
}

func (m *Module) listConnections(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.connections(r.Context(), false)
	if err != nil {
		platform.Error(w, 500, "Could not list Teleport connections")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getConnection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Teleport connection not found")
		return
	}
	platform.JSON(w, 200, c)
}

func (m *Module) stepUp(w http.ResponseWriter, r *http.Request) bool {
	return m.StepUp == nil || m.StepUp(w, r)
}

func (m *Module) createConnection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.IdentityMode == "file" && in.Identity == "" {
		platform.Error(w, 400, "Upload the identity file")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	m.save(w, r, Connection{ID: platform.ID(), Checks: map[string]string{}}, in, true)
}

func (m *Module) updateConnection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Teleport connection not found")
		return
	}
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.IdentityMode == "file" && in.Identity == "" && c.identitySealed == "" {
		platform.Error(w, 400, "Upload the identity file")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	m.save(w, r, c, in, false)
}

// save checks in against the cluster and stores it. A switch the
// identity's role does not allow is refused; a cluster that cannot be
// reached is saved with every switch off.
func (m *Module) save(w http.ResponseWriter, r *http.Request, c Connection, in ConnectionInput, create bool) {
	ctx := r.Context()
	info, checks, err := m.tryConnect(ctx, c, in)
	lastErr := ""
	if err != nil {
		lastErr = errorText(err)
		for k, on := range switches(in) {
			if on {
				platform.Error(w, 409, "Turn "+switchLabel[k]+" on once Core can reach Teleport: "+lastErr)
				return
			}
		}
	} else {
		for k, on := range switches(in) {
			if on && checks[k] != "" {
				platform.Error(w, 409, switchLabel[k]+" cannot be turned on: "+checks[k])
				return
			}
		}
	}
	if in.UseRequests {
		if missing := workspaces.GroupsExist(ctx, m.DB, in.ApprovalWorkspace, in.DefaultApprovers); len(missing) > 0 {
			platform.Error(w, 400, "No group named "+strings.Join(missing, ", ")+" in the approval workspace")
			return
		}
	}
	sealed := c.identitySealed
	if in.IdentityMode == "tbot" {
		sealed = ""
	} else if in.Identity != "" {
		sealed = m.Vault.SealFor(identityPurpose, c.ID, in.Identity)
	}
	var expires, checked, healthy any
	raw, _ := json.Marshal(checks)
	if err == nil {
		now := time.Now()
		checked, healthy = now, now
		if !info.Expires.IsZero() {
			expires = info.Expires
		}
	} else {
		checked = time.Now()
		raw = []byte("{}")
	}
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the Teleport connection")
		return
	}
	defer tx.Rollback(ctx)
	if create {
		_, err = tx.Exec(ctx, `INSERT INTO teleport_connections(id,name,proxy_addr,identity_mode,identity_path,identity_sealed,approval_workspace,use_servers,use_terminals,use_requests,use_events,
 connect_as,user_mapping,service_logins,default_approvers,audit_level,cluster,version,identity_user,identity_expires,checks,checked_at,healthy_at,last_error,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21::jsonb,$22,$23,$24,$25,$25)`,
			c.ID, in.Name, in.ProxyAddress, in.IdentityMode, in.IdentityPath, sealed, in.ApprovalWorkspace, in.UseServers, in.UseTerminals, in.UseRequests, in.UseEvents,
			in.ConnectAs, in.UserMapping, in.ServiceLogins, in.DefaultApprovers, in.AuditLevel, info.Cluster, info.Version, info.User, expires, string(raw), checked, healthy, lastErr, u.Username)
	} else {
		_, err = tx.Exec(ctx, `UPDATE teleport_connections SET name=$2,proxy_addr=$3,identity_mode=$4,identity_path=$5,identity_sealed=$6,approval_workspace=$7,
 use_servers=$8,use_terminals=$9,use_requests=$10,use_events=$11,connect_as=$12,user_mapping=$13,service_logins=$14,default_approvers=$15,audit_level=$16,
 cluster=CASE WHEN $17='' THEN cluster ELSE $17 END,version=CASE WHEN $18='' THEN version ELSE $18 END,identity_user=CASE WHEN $19='' THEN identity_user ELSE $19 END,
 identity_expires=COALESCE($20,identity_expires),checks=$21::jsonb,checked_at=$22,healthy_at=COALESCE($23,healthy_at),last_error=$24,updated_by=$25,updated_at=now()
 WHERE id::text=$1`,
			c.ID, in.Name, in.ProxyAddress, in.IdentityMode, in.IdentityPath, sealed, in.ApprovalWorkspace, in.UseServers, in.UseTerminals, in.UseRequests, in.UseEvents,
			in.ConnectAs, in.UserMapping, in.ServiceLogins, in.DefaultApprovers, in.AuditLevel, info.Cluster, info.Version, info.User, expires, string(raw), checked, healthy, lastErr, u.Username)
	}
	if err != nil {
		if strings.Contains(err.Error(), "teleport_connections_name_key") {
			platform.Error(w, 409, "A Teleport connection named "+in.Name+" exists")
			return
		}
		platform.Error(w, 500, "Could not save the Teleport connection")
		return
	}
	action := "teleport.connection.update"
	if create {
		action = "teleport.connection.create"
	}
	in.Identity = ""
	details := map[string]any{"name": in.Name, "proxyAddress": in.ProxyAddress, "identityMode": in.IdentityMode, "identityPath": in.IdentityPath,
		"identityReplaced": sealed != c.identitySealed && in.IdentityMode == "file", "useFor": switches(in), "connectAs": in.ConnectAs, "userMapping": in.UserMapping,
		"auditLevel": in.AuditLevel, "approvalWorkspace": in.ApprovalWorkspace}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, action, c.ID, "success", details)); err != nil {
		platform.Error(w, 500, "Could not record the change")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the Teleport connection")
		return
	}
	m.drop(c.ID)
	m.soon(c.ID, "health", "nodes", "requests", "events")
	out, err := m.load(ctx, c.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the Teleport connection")
		return
	}
	status := 200
	if create {
		status = 201
	}
	platform.JSON(w, status, out)
}

// connectionAction disconnects a connection (it stops syncing; nodes,
// mappings, sessions and history are kept) or reconnects it.
func (m *Module) connectionAction(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	action := r.PathValue("action")
	if action != "disconnect" && action != "reconnect" {
		platform.Error(w, 404, "Choose disconnect or reconnect")
		return
	}
	c, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Teleport connection not found")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	if action == "disconnect" {
		_, err = m.DB.Exec(r.Context(), `UPDATE teleport_connections SET disconnected_at=now(),disconnected_by=$2,updated_by=$2,updated_at=now() WHERE id::text=$1 AND disconnected_at IS NULL`, c.ID, u.Username)
	} else {
		_, err = m.DB.Exec(r.Context(), `UPDATE teleport_connections SET disconnected_at=NULL,disconnected_by='',updated_by=$2,updated_at=now() WHERE id::text=$1`, c.ID, u.Username)
	}
	if err != nil {
		platform.Error(w, 500, "Could not change the Teleport connection")
		return
	}
	m.drop(c.ID)
	if action == "disconnect" {
		m.resolve(r.Context(), c.ID+":unreachable", "The connection was disconnected")
		m.resolve(r.Context(), c.ID+":identity", "The connection was disconnected")
	} else {
		m.soon(c.ID, "health", "nodes", "requests", "events")
	}
	platform.Audit(m.DB, r, "teleport.connection."+action, c.ID, "success")
	out, _ := m.load(r.Context(), c.ID)
	platform.JSON(w, 200, out)
}

// Setup is what the Connect Teleport dialog shows: the role to create,
// and how to run tbot next to Core.
type Setup struct {
	Role       string `json:"role"`
	BotCommand string `json:"botCommand"`
	TbotConfig string `json:"tbotConfig"`
	Compose    string `json:"compose"`
	Systemd    string `json:"systemd"`
	Helm       string `json:"helm"`
	// IdentityPath is the path the snippets write the identity to.
	IdentityPath string `json:"identityPath"`
}

func (m *Module) setup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	proxy := strings.TrimSpace(r.URL.Query().Get("proxy"))
	if proxy == "" || strings.ContainsAny(proxy, "\n\r\"' ") {
		proxy = "teleport.example.org:443"
	}
	platform.JSON(w, 200, setupFor(proxy))
}

func setupFor(proxy string) Setup {
	const path = "/var/lib/wemanageit/tbot/identity"
	return Setup{IdentityPath: path,
		Role: `kind: role
version: v7
metadata:
  name: wemanageit
spec:
  allow:
    rules:
      - { resources: [node], verbs: [list, read] }                    # Servers
      - { resources: [access_request], verbs: [list, read, update] }  # Access Requests
      - { resources: [event, session], verbs: [list, read] }          # Audit and Observe
    # Terminals as the signed-in user: the users and roles WeManageIt may
    # act as. Narrow both to what you want reachable from WeManageIt.
    impersonate:
      users: ['*']
      roles: ['access']
    # Terminals as WeManageIt: the logins the bot itself may use.
    logins: []
    node_labels:
      '*': '*'
`,
		BotCommand: "tctl create -f wemanageit-role.yaml\ntctl bots add wemanageit --roles=wemanageit",
		TbotConfig: `version: v2
proxy_server: ` + proxy + `
onboarding:
  join_method: token
  token: <the token tctl bots add printed>
storage:
  type: directory
  path: /var/lib/tbot
outputs:
  - type: identity
    destination:
      type: directory
      path: /var/lib/wemanageit/tbot
`,
		Compose: `  tbot:
    image: public.ecr.aws/gravitational/tbot-distroless:<your Teleport version>
    command: ["start", "-c", "/etc/tbot.yaml"]
    restart: unless-stopped
    volumes:
      - ./tbot.yaml:/etc/tbot.yaml:ro
      - tbot-data:/var/lib/tbot
      - tbot-identity:/var/lib/wemanageit/tbot
  # and on the wemanageit service:
  #   volumes: ["tbot-identity:/var/lib/wemanageit/tbot:ro"]
`,
		Systemd: `[Unit]
Description=Teleport Machine ID for WeManageIt
After=network-online.target

[Service]
ExecStart=/usr/local/bin/tbot start -c /etc/tbot.yaml
Restart=always

[Install]
WantedBy=multi-user.target
`,
		Helm: `# values for the tbot chart (teleport/tbot), sharing a Secret with WeManageIt
clusterName: <cluster>
teleportProxyAddress: ` + proxy + `
defaultOutput:
  enabled: true
token: wemanageit
`}
}
