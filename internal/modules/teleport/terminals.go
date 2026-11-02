package teleport

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/platform"
	tp "wemanageit/internal/teleport"
	"wemanageit/internal/terminal"
)

// certTTL is how long a Teleport Terminal's certificates are valid: only
// for the login, since SSH checks them once.
const certTTL = 5 * time.Minute

// teleportUser is the Teleport user a WeManageIt user maps to under a
// connection's mapping (same username or same email), or "".
func (m *Module) teleportUser(ctx context.Context, c Connection, userID string) string {
	var name, email string
	if err := m.DB.QueryRow(ctx, `SELECT username,email FROM users WHERE id::text=$1`, userID).Scan(&name, &email); err != nil {
		return ""
	}
	if c.UserMapping == "username" {
		return name
	}
	return strings.TrimSpace(email)
}

// wmiUser is the WeManageIt user ID a Teleport user maps to, or "".
func (m *Module) wmiUser(ctx context.Context, c Connection, teleportUser string) string {
	if teleportUser == "" {
		return ""
	}
	var id string
	q := `SELECT id::text FROM users WHERE lower(email)=lower($1) AND email<>''`
	if c.UserMapping == "username" {
		q = `SELECT id::text FROM users WHERE username=$1`
	}
	_ = m.DB.QueryRow(ctx, q, teleportUser).Scan(&id)
	return id
}

// target is the connection and node a Teleport Terminal for a Server goes
// through: the first connection with Terminals on whose node is mapped to
// it and still listed.
func (m *Module) target(ctx context.Context, envID string) (Connection, string, error) {
	var connID, node string
	err := m.DB.QueryRow(ctx, `SELECT n.connection::text,n.node_id FROM teleport_nodes n JOIN teleport_connections c ON c.id=n.connection
 WHERE n.server_id=$1 AND n.gone_at IS NULL AND c.use_terminals AND c.disconnected_at IS NULL ORDER BY c.created_at,n.last_seen DESC LIMIT 1`, envID).Scan(&connID, &node)
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, "", errors.New("This Server is not mapped to a Teleport node of a connection with Terminals on")
	}
	if err != nil {
		return Connection{}, "", err
	}
	c, err := m.load(ctx, connID)
	return c, node, err
}

// grant is a key and Teleport certificates for one login.
type grant struct {
	c      Connection
	cl     tp.Cluster
	node   string
	user   string
	key    ed25519.PrivateKey
	certs  tp.Certs
	cert   *ssh.Certificate
	logins []string
}

// certify gets certificates for user on envID's node: impersonating the
// mapped Teleport user (as "user") or as the identity itself
// ("wemanageit"), limited by the connection's service logins.
func (m *Module) certify(ctx context.Context, user platform.User, envID, as string) (*grant, error) {
	c, node, err := m.target(ctx, envID)
	if err != nil {
		return nil, err
	}
	g := &grant{c: c, node: node}
	switch {
	case as == "user" && c.ConnectAs == "wemanageit":
		return nil, errors.New(c.Name + " connects only as WeManageIt")
	case as == "wemanageit" && c.ConnectAs == "user":
		return nil, errors.New(c.Name + " connects only as the signed-in user")
	case as == "user":
		if g.user = m.teleportUser(ctx, c, user.ID); g.user == "" {
			return nil, errors.New("You have no Teleport user on " + c.Name + ": it maps users by " + c.UserMapping)
		}
	case as != "wemanageit":
		return nil, errors.New("Connect as user or wemanageit")
	}
	if g.cl, err = m.cluster(ctx, c); err != nil {
		return nil, errors.New("Teleport " + c.Name + " is unreachable; use Host Shell or try later (" + errorText(err) + ")")
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	tlsPub, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	g.key = key
	g.certs, err = g.cl.UserCerts(ctx, tp.CertRequest{User: g.user, Node: node, TTL: certTTL, SSHPublicKey: ssh.MarshalAuthorizedKey(sshPub), TLSPublicKey: tlsPub})
	if err != nil {
		low := strings.ToLower(err.Error())
		switch {
		case strings.Contains(low, "mfa"):
			return nil, errors.New("This node needs per-session MFA, which WeManageIt cannot provide; use tsh")
		case strings.Contains(low, "lock"):
			return nil, errors.New("Teleport has locked this user or session: " + errorText(err))
		case strings.Contains(low, "impersonat") || strings.Contains(low, "access denied"):
			return nil, errors.New("Teleport refused WeManageIt's identity acting as " + g.user + ": " + errorText(err))
		case tp.Unavailable(err):
			return nil, errors.New("Teleport " + c.Name + " is unreachable; use Host Shell or try later")
		}
		return nil, errors.New("Teleport refused the certificate: " + errorText(err))
	}
	if g.cert, err = tp.ParseUserCert(g.certs.SSH); err != nil {
		return nil, err
	}
	g.logins = tp.Logins(g.cert)
	if as == "wemanageit" && len(c.ServiceLogins) > 0 {
		g.logins = slices.DeleteFunc(g.logins, func(l string) bool { return !slices.Contains(c.ServiceLogins, l) })
	}
	if g.user == "" {
		g.user = c.IdentityUser
	}
	return g, nil
}

// Open starts a Teleport Terminal (terminals.TeleportTerminals): Core
// gets 5-minute certificates for a key it just made, dials the node
// through Teleport's proxy, checks its host certificate against the
// cluster's host authority and logs in as login. The key never leaves
// Core.
func (m *Module) Open(ctx context.Context, user platform.User, envID, login, as, terminalID string, cols, rows int) (terminal.Session, error) {
	g, err := m.certify(ctx, user, envID, as)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(g.logins, login) {
		return nil, errors.New("Teleport does not allow the login " + login + " on this node for " + g.user)
	}
	conn, err := g.cl.Dial(ctx, g.certs, g.key, g.node)
	if err != nil {
		return nil, errors.New("Could not reach the node through Teleport: " + errorText(err))
	}
	base, err := ssh.NewSignerFromKey(g.key)
	if err != nil {
		conn.Close()
		return nil, err
	}
	signer, err := ssh.NewCertSigner(g.cert, base)
	if err != nil {
		conn.Close()
		return nil, err
	}
	s, err := tp.Shell(ctx, conn, g.node, login, signer, g.certs.HostCAs, cols, rows)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.opened[terminalID] = opened{connection: g.c.ID, node: g.node, login: login, user: g.user, at: time.Now()}
	m.mu.Unlock()
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: user.Username, ActorID: user.ID, Action: "teleport.terminal.open", Resource: envID, Outcome: "success",
		Category: "access", Details: map[string]any{"terminal": terminalID, "connection": g.c.ID, "cluster": g.c.Cluster, "node": g.node, "login": login, "as": as, "teleportUser": g.user}})
	return s, nil
}

// Session is the Teleport session ID of a Teleport Terminal, once its
// session.start has been read from the audit log.
func (m *Module) Session(terminalID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[terminalID]
}

// Logins is what the New Terminal dialog offers for a Server.
type Logins struct {
	Connection string   `json:"connection"`
	Name       string   `json:"name"`
	Node       string   `json:"node"`
	As         string   `json:"as"`
	User       string   `json:"user"`
	Logins     []string `json:"logins"`
}

// serverLogins lists the logins Teleport allows the caller on a Server's
// node: the principals of a certificate issued for them now.
func (m *Module) serverLogins(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	as := r.URL.Query().Get("as")
	if as == "" {
		as = "user"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	g, err := m.certify(ctx, platform.CurrentUser(r), r.PathValue("id"), as)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	logins := g.logins
	if logins == nil {
		logins = []string{}
	}
	platform.JSON(w, 200, Logins{Connection: g.c.ID, Name: g.c.Name, Node: g.node, As: as, User: g.user, Logins: logins})
}
