package remote

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"wemanageit/internal/modules/terminals"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/probe"
)

// Connection is a catalogue entry. It names its Credential by ID and name
// only: Core never returns a secret here.
type Connection struct {
	ID string `json:"id"`
	// Source is inventory (a server's automatic SSH connection) or saved.
	Source   string `json:"source"`
	Name     string `json:"name"`
	FolderID string `json:"folderId,omitempty"`
	Protocol string `json:"protocol"`
	// EnvironmentID is the server the connection opens on: the server
	// itself when Host is empty, otherwise its bastion for Host.
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Host          string `json:"host,omitempty"`
	Port          int    `json:"port"`
	// Login is an SSH Login (step-ca add-on) on the server itself.
	Login          string   `json:"login,omitempty"`
	Workspace      string   `json:"workspace,omitempty"`
	Credential     string   `json:"credential,omitempty"`
	CredentialName string   `json:"credentialName,omitempty"`
	Tags           []string `json:"tags"`
	Description    string   `json:"description,omitempty"`
	// Recording is required when the connection must be recorded whatever
	// the recording settings say; empty follows the settings.
	Recording string `json:"recording,omitempty"`
	// RDP only: RDPSecurity is nla (the default) or tls; Certificate is
	// verify (the default), pin (Fingerprints), tofu (trust the first
	// certificate seen, then pin it) or ignore (administrators only,
	// audited).
	RDPSecurity  string   `json:"rdpSecurity,omitempty"`
	Certificate  string   `json:"certificate,omitempty"`
	Fingerprints []string `json:"fingerprints,omitempty"`
	// WakeMAC is the network card a Wake sends a Wake-on-LAN packet for,
	// through the server's agent; empty when the connection has none.
	WakeMAC   string `json:"wakeMac,omitempty"`
	Favourite bool   `json:"favourite"`
	// Launchable says this version can launch the protocol; Reason says
	// why not.
	// Jump says whether the server's agent allows jumps to hosts behind
	// it: allowed, off, or unknown for agents that do not report their
	// options (older than jumps).
	Jump string `json:"jump,omitempty"`
	// Online is whether the server's agent is connected now, and LastSeen
	// when it last was. Neither says anything about a host behind it, which
	// is only tried when the connection opens. Absent when not known.
	Online     *bool      `json:"online,omitempty"`
	LastSeen   *time.Time `json:"lastSeen,omitempty"`
	Launchable bool       `json:"launchable"`
	Reason     string     `json:"reason,omitempty"`
	// Access is open (the person may open it now), request (a policy asks
	// for an approved access request first) or closed (AccessNote says
	// why: outside its hours, or a protocol a policy does not allow).
	Access     string `json:"access,omitempty"`
	AccessNote string `json:"accessNote,omitempty"`
	// CanRequest and CanBreakGlass: a policy lets the person ask for it,
	// or use break-glass on it. GrantUntil is when the access request that
	// lets them in ends.
	CanRequest       bool       `json:"canRequest,omitempty"`
	CanBreakGlass    bool       `json:"canBreakGlass,omitempty"`
	GrantUntil       *time.Time `json:"grantUntil,omitempty"`
	BreakGlassActive bool       `json:"breakGlassActive,omitempty"`
	CreatedBy        string     `json:"createdBy,omitempty"`
	CreatedAt        *time.Time `json:"createdAt,omitempty"`
	UpdatedAt        *time.Time `json:"updatedAt,omitempty"`
}

// Folder is a catalogue folder. The Servers folder is automatic.
type Folder struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ParentID  string `json:"parentId,omitempty"`
	Automatic bool   `json:"automatic,omitempty"`
}

// Catalogue is what a person sees: the connections they may launch (every
// one for administrators) and the folders that hold them.
type Catalogue struct {
	Folders     []Folder     `json:"folders"`
	Connections []Connection `json:"connections"`
	// Manage says the person may change the catalogue and its access.
	Manage bool `json:"manage"`
}

// ConnectionInput saves a connection.
type ConnectionInput struct {
	Name          string   `json:"name"`
	FolderID      string   `json:"folderId"`
	Protocol      string   `json:"protocol"`
	EnvironmentID string   `json:"environmentId"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Login         string   `json:"login"`
	Workspace     string   `json:"workspace"`
	Credential    string   `json:"credential"`
	Tags          []string `json:"tags"`
	Description   string   `json:"description"`
	// Recording is required, or empty to follow the recording settings.
	Recording string `json:"recording"`
	// RDP security and certificate checking (Connection).
	RDPSecurity  string   `json:"rdpSecurity"`
	Certificate  string   `json:"certificate"`
	Fingerprints []string `json:"fingerprints"`
	// WakeMAC is the host's MAC address for Wake-on-LAN, or empty.
	WakeMAC string `json:"wakeMac"`
}

// FolderInput saves a folder.
type FolderInput struct {
	Name     string `json:"name"`
	ParentID string `json:"parentId"`
}

// Limits.
const (
	maxName        = 80
	maxDescription = 500
	maxTags        = 20
	maxTag         = 40
	maxDepth       = 8
)

var (
	hostName   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	unixLogin  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	anyUUID    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	errInvalid = errors.New("invalid")
)

// cleanText trims s and reports whether it is plain text of at most max
// characters: no control or format characters (which could hide or
// reorder what a person reads).
func cleanText(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return s, false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return s, false
		}
	}
	return s, true
}

// v4Compatible and v4Translated are IPv6 forms that carry an IPv4
// address; the IPv4 address is checked instead.
var v4Compatible, v4Translated = netip.MustParsePrefix("::/96"), netip.MustParsePrefix("::ffff:0:0:0/96")

// forViewer drops what only administrators see: which Credential a
// connection logs in with and its workspace.
func forViewer(c *Connection, u platform.User) {
	if u.Role != "admin" {
		c.Workspace, c.Credential, c.CredentialName = "", "", ""
	}
}

// CheckHost checks a host a person typed: a DNS name or an IP address,
// never a URL, port, user, option or shell syntax, and never an address
// that reaches Core or the bastion itself, a link-local network or a cloud
// metadata endpoint. Private networks are allowed (only administrators
// save connections, as with SSH Servers); the bastion's agent checks every
// address the name resolves to again before it connects.
func CheckHost(host string) (string, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" || len(host) > 253 {
		return "", errors.New("Enter a host name or IP address")
	}
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		if ip.Zone() != "" {
			return "", errors.New("Enter an IP address without a zone")
		}
		ip = ip.Unmap()
		switch {
		case probe.IsMetadata(ip):
			return "", errors.New("Cloud metadata addresses are never reachable")
		case probe.IsLocal(ip) || probe.IsLoopback(ip):
			return "", errors.New("Use the server's own connection to reach the server itself; loopback and link-local addresses are refused")
		case ip.IsMulticast():
			return "", errors.New("Multicast addresses are refused")
		case ip.Is6() && (v4Compatible.Contains(ip) || v4Translated.Contains(ip)):
			return "", errors.New("Enter the IPv4 address instead of an IPv4-compatible or IPv4-translated IPv6 form")
		}
		return ip.String(), nil
	}
	if !hostName.MatchString(host) || strings.Count(host, ".") == 0 && host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return "", errors.New("Enter a host name (letters, digits, hyphens and dots) or an IP address, without a user, port or path")
	}
	return host, nil
}

// cleanTags trims tags, drops empty and repeated ones, and checks them.
func cleanTags(in []string) ([]string, error) {
	out := []string{}
	for _, t := range in {
		t, ok := cleanText(t, maxTag)
		if !ok || strings.ContainsAny(t, ",") {
			return nil, errors.New("Use tags of up to 40 characters, without commas")
		}
		if t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(out) > maxTags {
		return nil, errors.New("Use at most 20 tags")
	}
	return out, nil
}

// validate checks and normalizes a connection. Saved connections either
// open on their server (Host empty, optionally as an SSH Login) or reach
// Host through it with a Credential.
func (m *Module) validate(ctx context.Context, in *ConnectionInput) error {
	var ok bool
	if in.Name, ok = cleanText(in.Name, maxName); !ok || in.Name == "" {
		return errors.New("Enter a name of up to 80 characters")
	}
	if in.Description, ok = cleanText(in.Description, maxDescription); !ok {
		return errors.New("Use a description of up to 500 characters")
	}
	in.Protocol = strings.ToLower(strings.TrimSpace(in.Protocol))
	if in.Protocol == "" {
		in.Protocol = "ssh"
	}
	def, known := protocols[in.Protocol]
	if !known {
		return errors.New("Choose SSH, SFTP, RDP, VNC, Telnet or Port Forward")
	}
	if in.Port == 0 {
		in.Port = def
	}
	if in.Port < 1 || in.Port > 65535 {
		if in.Protocol == "tcp" {
			return errors.New("Enter the port a port forward reaches, from 1 to 65535")
		}
		return errors.New("Use a port from 1 to 65535")
	}
	in.Recording = strings.TrimSpace(in.Recording)
	if in.Recording != "" && in.Recording != "required" {
		return errors.New("Choose whether the connection must be recorded")
	}
	tags, err := cleanTags(in.Tags)
	if err != nil {
		return err
	}
	in.Tags = tags
	if err := checkRDPSecurity(in); err != nil {
		return err
	}
	if in.WakeMAC, err = checkWakeMAC(in.WakeMAC); err != nil {
		return err
	}
	in.Login, in.Workspace, in.Credential = strings.TrimSpace(in.Login), strings.TrimSpace(in.Workspace), strings.TrimSpace(in.Credential)
	if in.Login != "" && !unixLogin.MatchString(in.Login) {
		return errors.New("Use a Unix login: lowercase letters, digits, hyphens and underscores, starting with a letter or underscore")
	}
	in.FolderID = strings.TrimSpace(in.FolderID)
	if in.FolderID != "" {
		if !anyUUID.MatchString(in.FolderID) || !m.folderExists(ctx, in.FolderID) {
			return errors.New("Choose a folder that exists")
		}
	}
	in.EnvironmentID = strings.TrimSpace(in.EnvironmentID)
	if _, ok := m.agentServer(ctx, in.EnvironmentID); !ok {
		return errors.New("Choose an agent-managed server")
	}
	in.Host = strings.TrimSpace(in.Host)
	if in.Host == "" && in.WakeMAC != "" {
		return errors.New("Wake-on-LAN wakes a host behind the server; the server itself cannot be woken through its own agent")
	}
	if in.Host == "" {
		if in.Protocol == "rdp" {
			// The server's own desktop, over its agent's tunnel.
			if in.Login != "" {
				return errors.New("A desktop signs in with its Credential's user; leave the login empty")
			}
			return m.checkDesktopCredential(ctx, in)
		}
		// The server itself: its agent shell, or an SSH Login.
		if in.Protocol != "ssh" {
			return errors.New("Connections to the server itself use SSH or RDP; enter a host to reach another protocol through it")
		}
		if in.Credential != "" || in.Workspace != "" {
			return errors.New("Connections to the server itself use its agent or an SSH Login, not a Credential")
		}
		if in.Port != def {
			return errors.New("Connections to the server itself do not take a port")
		}
		return nil
	}
	if in.Host, err = CheckHost(in.Host); err != nil {
		return err
	}
	if in.Login != "" {
		return errors.New("A connection through a bastion logs in with its Credential's user; leave the login empty")
	}
	if in.Protocol == "ssh" || in.Protocol == "sftp" {
		if in.Credential == "" || in.Workspace == "" {
			return errors.New("Choose an SSH Credential for this host")
		}
		var kind string
		if m.DB.QueryRow(ctx, `SELECT type FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`+m.ownedBy(ctx, "connection_resources", "", 3), in.Credential, in.Workspace, int64(tenant.Of(ctx))).Scan(&kind) != nil {
			return errors.New("Choose an SSH Credential from the workspace")
		}
		if kind != "ssh" {
			return errors.New("The Credential must be an SSH Credential")
		}
	} else if in.Protocol == "rdp" || in.Protocol == "vnc" {
		return m.checkDesktopCredential(ctx, in)
	} else if in.Protocol == "tcp" {
		// A port forward carries the client's own protocol: no Credential.
		if in.Credential != "" || in.Workspace != "" {
			return errors.New("A port forward takes no Credential: the program you connect signs in itself")
		}
	} else if in.Credential != "" || in.Workspace != "" {
		// Telnet Credentials arrive with its launcher.
		return errors.New("Credentials for this protocol are not supported yet; leave the Credential empty")
	}
	return nil
}

func (m *Module) folderExists(ctx context.Context, id string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM remote_connection_folders WHERE id::text=$1 AND tenant_id=$2)`, id, int64(tenant.Of(ctx))).Scan(&ok)
	return ok
}

// server is an agent-managed server of the tenant.
type server struct {
	ID, Name string
	Tags     []string
	// Jump is whether the server's agent allows jumps: allowed, off, or
	// unknown for agents that do not report their options.
	Jump string
	// Online and Seen are the agent's connection; nil without one.
	Online *bool
	Seen   *time.Time
}

// serverColumns reads a server and whether its agent allows jumps.
const serverColumns = `id::text,name,COALESCE(tags,'{}'),` +
	`COALESCE((SELECT CASE WHEN a.options IS NULL THEN 'unknown' WHEN 'jump'=ANY(a.options) THEN 'allowed' ELSE 'off' END FROM agents a WHERE a.id=environments.id),'unknown'),` +
	// The same window as the agents module's own Online.
	`(SELECT NOT a.revoked AND a.last_seen>now()-CASE WHEN a.mode='async' THEN make_interval(secs => a.checkin_seconds*2+60) ELSE interval '60 seconds' END FROM agents a WHERE a.id=environments.id),` +
	`(SELECT a.last_seen FROM agents a WHERE a.id=environments.id)`

// checkDesktopCredential checks the Remote Desktop Credential, which an RDP
// launch needs; a VNC server may take none.
func (m *Module) checkDesktopCredential(ctx context.Context, in *ConnectionInput) error {
	if in.Credential == "" && in.Workspace == "" {
		return nil
	}
	if in.Credential == "" || in.Workspace == "" {
		return errors.New("Choose a Remote Desktop Credential from the workspace")
	}
	var kind string
	if m.DB.QueryRow(ctx, `SELECT type FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`+m.ownedBy(ctx, "connection_resources", "", 3), in.Credential, in.Workspace, int64(tenant.Of(ctx))).Scan(&kind) != nil {
		return errors.New("Choose a Remote Desktop Credential from the workspace")
	}
	if kind != "remote_desktop" {
		return errors.New("The Credential must be a Remote Desktop Credential")
	}
	return nil
}

// agentServer finds an agent-managed server by ID.
func (m *Module) agentServer(ctx context.Context, id string) (server, bool) {
	s, err := m.agentServerErr(ctx, id)
	return s, err == nil
}

// agentServerErr is agentServer with its error: pgx.ErrNoRows for a server
// that is not there or not agent-managed, another error when the lookup
// failed.
func (m *Module) agentServerErr(ctx context.Context, id string) (server, error) {
	var s server
	if id == "" {
		return s, pgx.ErrNoRows
	}
	err := m.DB.QueryRow(ctx, `SELECT `+serverColumns+` FROM environments WHERE id::text=$1 AND endpoint LIKE 'agent://%'`+m.ownedBy(ctx, "environments", "", 2),
		id, int64(tenant.Of(ctx))).Scan(&s.ID, &s.Name, &s.Tags, &s.Jump, &s.Online, &s.Seen)
	return s, err
}

// agentServers are the tenant's agent-managed servers by ID.
func (m *Module) agentServers(ctx context.Context) (map[string]server, []string, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+serverColumns+` FROM environments WHERE endpoint LIKE 'agent://%'`+m.ownedBy(ctx, "environments", "", 1)+` ORDER BY lower(name)`, int64(tenant.Of(ctx)))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out, order := map[string]server{}, []string{}
	for rows.Next() {
		var s server
		if err = rows.Scan(&s.ID, &s.Name, &s.Tags, &s.Jump, &s.Online, &s.Seen); err != nil {
			return nil, nil, err
		}
		out[s.ID] = s
		order = append(order, s.ID)
	}
	return out, order, rows.Err()
}

// folders are the tenant's folders, by ID.
func (m *Module) folders(ctx context.Context) (map[string]Folder, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,COALESCE(parent_id::text,'') FROM remote_connection_folders WHERE tenant_id=$1 ORDER BY lower(name)`, int64(tenant.Of(ctx)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Folder{}
	for rows.Next() {
		var f Folder
		if err = rows.Scan(&f.ID, &f.Name, &f.ParentID); err != nil {
			return nil, err
		}
		out[f.ID] = f
	}
	return out, rows.Err()
}

// ancestors are a folder and the folders above it, nearest first.
func ancestors(folders map[string]Folder, id string) []string {
	out := []string{}
	for id != "" && len(out) <= maxDepth*2 && !slices.Contains(out, id) {
		out = append(out, id)
		id = folders[id].ParentID
	}
	return out
}

const connectionColumns = `c.id::text,c.name,COALESCE(c.folder_id::text,''),c.protocol,c.environment_id,c.host,c.port,c.login,c.workspace_id,c.credential_id,
 COALESCE((SELECT r.name FROM connection_resources r WHERE r.id::text=c.credential_id AND r.workspace_id::text=c.workspace_id%s),''),c.tags,c.description,c.recording,c.created_by,c.created_at,c.updated_at,c.rdp_security,c.certificate,c.fingerprints,c.wake_mac`

// columns are connectionColumns, with the Credential's name looked up in
// the connection's own tenant.
func (m *Module) columns(ctx context.Context) string {
	f := ""
	if strings.Contains(m.ownedBy(ctx, "connection_resources", "r", 1), "r.tenant_id") {
		f = " AND r.tenant_id=c.tenant_id"
	}
	return fmt.Sprintf(connectionColumns, f)
}

func scanConnection(row pgx.Row) (Connection, error) {
	var c Connection
	var created, updated time.Time
	err := row.Scan(&c.ID, &c.Name, &c.FolderID, &c.Protocol, &c.EnvironmentID, &c.Host, &c.Port, &c.Login, &c.Workspace, &c.Credential,
		&c.CredentialName, &c.Tags, &c.Description, &c.Recording, &c.CreatedBy, &created, &updated, &c.RDPSecurity, &c.Certificate, &c.Fingerprints, &c.WakeMAC)
	c.Source, c.CreatedAt, c.UpdatedAt = "saved", &created, &updated
	return c, err
}

// saved reads the tenant's saved connections.
func (m *Module) saved(ctx context.Context) ([]Connection, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+m.columns(ctx)+` FROM remote_connections c WHERE c.tenant_id=$1 ORDER BY lower(c.name)`, int64(tenant.Of(ctx)))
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

// one reads a connection by ID: a saved one, or a server's automatic one.
func (m *Module) one(ctx context.Context, id string) (Connection, error) {
	if envID, ok := strings.CutPrefix(id, inventoryPrefix); ok {
		s, found := m.agentServer(ctx, envID)
		if !found {
			return Connection{}, pgx.ErrNoRows
		}
		return inventory(s), nil
	}
	if !anyUUID.MatchString(id) {
		return Connection{}, pgx.ErrNoRows
	}
	c, err := scanConnection(m.DB.QueryRow(ctx, `SELECT `+m.columns(ctx)+` FROM remote_connections c WHERE c.id::text=$1 AND c.tenant_id=$2`, id, int64(tenant.Of(ctx))))
	if err == nil && c.Host == "" && terminals.Graphical(c.Protocol) {
		// A server's own desktop is known by the server's name.
		if s, ok := m.agentServer(ctx, c.EnvironmentID); ok {
			c.Environment = s.Name
		}
	}
	return c, err
}

// inventory is a server's automatic SSH connection.
func inventory(s server) Connection {
	tags := s.Tags
	if tags == nil {
		tags = []string{}
	}
	return Connection{ID: inventoryPrefix + s.ID, Source: "inventory", Name: s.Name, FolderID: ServersFolder, Protocol: "ssh",
		EnvironmentID: s.ID, Environment: s.Name, Port: 22, Tags: tags, Jump: s.Jump}
}

// finish fills in what a listing shows.
func finish(c *Connection, servers map[string]server) {
	if s, ok := servers[c.EnvironmentID]; ok {
		c.Environment = s.Name
		c.Jump = s.Jump
		c.Online, c.LastSeen = s.Online, s.Seen
	}
	c.Launchable = Launchable(c.Protocol)
	if !c.Launchable {
		c.Reason = strings.ToUpper(c.Protocol) + " connections launch in a later version; they are catalogued now"
	}
	if c.Tags == nil {
		c.Tags = []string{}
	}
}
