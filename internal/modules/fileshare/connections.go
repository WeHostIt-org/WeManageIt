package fileshare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// File Connections (design §12.1, phase F6): servers WeManageIt reaches as
// a client, over SFTP (an ssh Credential with pinned host keys), FTPS or
// WebDAV (a basic_auth Credential: user and password), to browse, to put
// a gateway share in front of (source remote), or as a Transfer Job end.
// Every dial goes through the egress guard: cloud metadata never, private
// networks only for connections an instance administrator saved.

// connectionProtocols are the protocols a connection may use now.
var connectionProtocols = map[string]string{"sftp": "ssh", "ftps": "basic_auth", "webdav": "basic_auth"}

// ConnectionOptions are a connection's protocol settings.
type ConnectionOptions struct {
	// TLS is explicit (AUTH TLS) or implicit, for FTPS.
	TLS string `json:"tls,omitempty"`
	// PinCertificate refuses the server when its certificate is not the
	// one seen when the connection was saved (FTPS and WebDAV); then a
	// self-signed certificate is accepted too.
	PinCertificate bool `json:"pinCertificate,omitempty"`
	// Certificate is the pinned certificate's SHA-256 fingerprint.
	Certificate string `json:"certificate,omitempty"`
}

// FileConnection is a saved client connection.
type FileConnection struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Protocol       string            `json:"protocol"`
	Host           string            `json:"host"`
	Port           int               `json:"port"`
	BasePath       string            `json:"basePath"`
	WorkspaceID    string            `json:"workspaceId"`
	CredentialID   string            `json:"credentialId"`
	CredentialName string            `json:"credentialName"`
	ViaEnvironment string            `json:"viaEnvironmentId,omitempty"`
	Options        ConnectionOptions `json:"options"`
	// AdminSaved says an instance administrator saved it last: only then
	// may it reach private networks.
	AdminSaved bool      `json:"adminSaved"`
	SavedBy    string    `json:"savedBy"`
	SavedByID  string    `json:"-"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
	Version    int       `json:"version"`
	// LastCheck and LastResult are the last test or use that failed or
	// passed.
	LastCheck  *time.Time `json:"lastCheck"`
	LastResult string     `json:"lastResult"`
	LastOK     bool       `json:"lastOk"`
	// UsedBy names the shares (and later jobs) that use it.
	UsedBy []string `json:"usedBy"`
	// Source is connection, or ssh-server for an SSH Server listed here
	// (read-through; it is changed under Infrastructure → SSH Servers).
	Source string `json:"source"`
}

// FileConnectionInput adds or changes a connection.
type FileConnectionInput struct {
	Name           string            `json:"name"`
	Protocol       string            `json:"protocol"`
	Host           string            `json:"host"`
	Port           int               `json:"port"`
	BasePath       string            `json:"basePath"`
	WorkspaceID    string            `json:"workspaceId"`
	CredentialID   string            `json:"credentialId"`
	ViaEnvironment string            `json:"viaEnvironmentId"`
	Options        ConnectionOptions `json:"options"`
	Version        int               `json:"version"`
}

const connectionColumns = `c.id::text,c.name,c.protocol,c.host,c.port,c.base_path,c.workspace_id::text,coalesce(c.credential_id::text,''),coalesce(r.name,''),
 coalesce(c.via_environment_id::text,''),c.options,c.admin_saved,coalesce(u.username,''),coalesce(c.saved_by::text,''),c.created_at,c.updated_at,c.version,
 c.last_check,c.last_result,c.last_ok,
 coalesce((SELECT array_agg(s.name ORDER BY s.name) FROM file_shares s WHERE s.connection_id=c.id AND s.state='active'),'{}')`

const connectionFrom = ` FROM file_connections c LEFT JOIN connection_resources r ON r.id=c.credential_id AND r.workspace_id=c.workspace_id LEFT JOIN users u ON u.id=c.saved_by`

func scanConnection(row pgx.Row) (FileConnection, error) {
	var c FileConnection
	var opts []byte
	err := row.Scan(&c.ID, &c.Name, &c.Protocol, &c.Host, &c.Port, &c.BasePath, &c.WorkspaceID, &c.CredentialID, &c.CredentialName, &c.ViaEnvironment, &opts, &c.AdminSaved,
		&c.SavedBy, &c.SavedByID, &c.CreatedAt, &c.UpdatedAt, &c.Version, &c.LastCheck, &c.LastResult, &c.LastOK, &c.UsedBy)
	_ = json.Unmarshal(opts, &c.Options)
	c.Source = "connection"
	return c, err
}

func (m *Module) connection(ctx context.Context, id string) (FileConnection, error) {
	if !uuidPattern.MatchString(id) {
		return FileConnection{}, &hostinfo.Error{Status: 404, Message: "File Connection not found"}
	}
	c, err := scanConnection(m.DB.QueryRow(ctx, `SELECT `+connectionColumns+connectionFrom+` WHERE c.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, &hostinfo.Error{Status: 404, Message: "File Connection not found"}
	}
	return c, err
}

func (m *Module) listConnections(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "File Connections need File sharing management")
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+connectionColumns+connectionFrom+` ORDER BY lower(c.name)`)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	out := []FileConnection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			fail(w, err)
			return
		}
		out = append(out, c)
	}
	rows.Close()
	// SSH Servers are SFTP connections too, for administrators (who manage
	// them): one list of the places WeManageIt reaches as a client.
	if platform.CurrentUser(r).Role == "admin" {
		rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.name,s.host,s.port,s.start_path,s.workspace_id::text,s.credential_id::text,coalesce(c.name,''),s.created_at,s.updated_at
 FROM ssh_servers s LEFT JOIN connection_resources c ON c.id=s.credential_id AND c.workspace_id=s.workspace_id ORDER BY lower(s.name)`)
		if err == nil {
			for rows.Next() {
				c := FileConnection{Protocol: "sftp", Source: "ssh-server", AdminSaved: true, UsedBy: []string{}}
				if rows.Scan(&c.ID, &c.Name, &c.Host, &c.Port, &c.BasePath, &c.WorkspaceID, &c.CredentialID, &c.CredentialName, &c.CreatedAt, &c.UpdatedAt) == nil {
					out = append(out, c)
				}
			}
			rows.Close()
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getConnection(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "File Connections need File sharing management")
		return
	}
	c, err := m.connection(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, c)
}

// checkConnection validates input; private is set when the host resolves
// to a private address (only administrators may save those).
func (m *Module) checkConnection(ctx context.Context, in *FileConnectionInput) (private bool, err error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.ToLower(strings.Trim(strings.TrimSpace(in.Host), "[]"))
	if in.Name == "" || len(in.Name) > 100 {
		return false, badRequest("Name is required, up to 100 characters")
	}
	kind, ok := connectionProtocols[in.Protocol]
	if !ok {
		if in.Protocol == "smb" || in.Protocol == "nfs" {
			return false, badRequest("SMB and NFS connections come with LAN connectors, later")
		}
		return false, badRequest("Protocol must be sftp, ftps or webdav")
	}
	if in.Host == "" || len(in.Host) > 253 || (strings.ContainsAny(in.Host, "/@ ?#\\:") && net.ParseIP(in.Host) == nil) {
		return false, badRequest("Host must be a host name or address, without a port")
	}
	if in.Port == 0 {
		in.Port = map[string]int{"sftp": 22, "ftps": 21, "webdav": 443}[in.Protocol]
		if in.Protocol == "ftps" && in.Options.TLS == "implicit" {
			in.Port = 990
		}
	}
	if in.Port < 1 || in.Port > 65535 {
		return false, badRequest("Port must be between 1 and 65535")
	}
	if in.BasePath == "" {
		in.BasePath = "/"
	}
	if in.BasePath, err = CleanPath(in.BasePath); err != nil {
		return false, err
	}
	switch in.Protocol {
	case "ftps":
		if in.Options.TLS == "" {
			in.Options.TLS = "explicit"
		}
		if in.Options.TLS != "explicit" && in.Options.TLS != "implicit" {
			return false, badRequest("TLS is explicit or implicit")
		}
	case "sftp":
		in.Options = ConnectionOptions{}
	default:
		in.Options.TLS = ""
	}
	if !in.Options.PinCertificate {
		in.Options.Certificate = ""
	}
	if in.ViaEnvironment != "" {
		return false, badRequest("Reaching a connection through a server (Via Server) is not available in this version; connect from Core")
	}
	var typ string
	if !uuidPattern.MatchString(in.CredentialID) || !uuidPattern.MatchString(in.WorkspaceID) ||
		m.DB.QueryRow(ctx, `SELECT type FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`, in.CredentialID, in.WorkspaceID).Scan(&typ) != nil {
		return false, badRequest("Choose a Credential from the workspace")
	}
	if typ != kind {
		if kind == "ssh" {
			return false, badRequest("SFTP needs an SSH Credential")
		}
		return false, badRequest("FTPS and WebDAV need a Basic Auth Credential (user and password)")
	}
	if ip, err := netip.ParseAddr(in.Host); err == nil {
		if probe.IsMetadata(ip) {
			return false, badRequest("Cloud metadata addresses are never reachable")
		}
		return probe.IsPrivate(ip), nil
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, _ := net.DefaultResolver.LookupNetIP(rctx, "ip", in.Host)
	for _, a := range addrs {
		if probe.IsMetadata(a) || probe.IsPrivate(a.Unmap()) {
			return true, nil
		}
	}
	return false, nil
}

func (m *Module) saveConnection(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "File Connections need File sharing management")
		return
	}
	ctx := r.Context()
	var cur *FileConnection
	if id := r.PathValue("id"); id != "" {
		c, err := m.connection(ctx, id)
		if err != nil {
			fail(w, err)
			return
		}
		cur = &c
	}
	var in FileConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if cur != nil && in.Protocol == "" {
		in.Protocol = cur.Protocol
	}
	if cur != nil && in.Protocol != cur.Protocol {
		platform.Error(w, 400, "The protocol cannot change; add another connection")
		return
	}
	private, err := m.checkConnection(ctx, &in)
	if err != nil {
		fail(w, err)
		return
	}
	u := platform.CurrentUser(r)
	admin := u.Role == "admin"
	if private && !admin {
		platform.Error(w, 403, in.Host+" is on a private network: only an instance administrator can save this connection")
		return
	}
	if cur != nil && cur.AdminSaved && !admin && (in.Host != cur.Host || in.Port != cur.Port) {
		platform.Error(w, 403, "An administrator saved this connection; only an administrator can change where it goes")
		return
	}
	// The saver must be allowed to use the Credential.
	if m.Resources != nil {
		use := credentials.Use{Workspace: in.WorkspaceID, UserID: u.ID, Flow: "File Connection " + in.Name, Node: "File Sharing", Credential: in.CredentialID}
		res, err := m.Resources.Resource(ctx, use, connectionProtocols[in.Protocol])
		if err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
		if err := credentialAllows(res, in.Protocol, in.Host, in.Port); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	// Pinning learns the certificate now, from the saver's own check.
	if in.Options.PinCertificate && in.Protocol != "sftp" {
		keep := cur != nil && cur.Options.Certificate != "" && cur.Host == in.Host && cur.Port == in.Port && in.Options.Certificate == cur.Options.Certificate
		if !keep {
			fp, err := m.fetchCertificate(ctx, in, private && admin)
			if err != nil {
				platform.Error(w, 502, "Could not read the server's certificate to pin it: "+err.Error())
				return
			}
			in.Options.Certificate = fp
		}
	}
	opts, _ := json.Marshal(in.Options)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	id := platform.ID()
	action := "fileshare.connection.create"
	if cur == nil {
		_, err = tx.Exec(ctx, `INSERT INTO file_connections(id,name,protocol,host,port,base_path,workspace_id,credential_id,options,admin_saved,saved_by,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)`, id, in.Name, in.Protocol, in.Host, in.Port, in.BasePath, in.WorkspaceID, in.CredentialID, opts, admin, nullable(u.ID))
	} else {
		id, action = cur.ID, "fileshare.connection.update"
		var tag interface{ RowsAffected() int64 }
		t, e := tx.Exec(ctx, `UPDATE file_connections SET name=$2,host=$3,port=$4,base_path=$5,workspace_id=$6,credential_id=$7,options=$8,admin_saved=$9,saved_by=$10,
 updated_at=now(),version=version+1 WHERE id=$1 AND version=$11`, id, in.Name, in.Host, in.Port, in.BasePath, in.WorkspaceID, in.CredentialID, opts, admin, nullable(u.ID), in.Version)
		tag, err = t, e
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone else changed this connection; reload and try again")
			return
		}
	}
	if err != nil {
		if unique(err) {
			platform.Error(w, 409, "A connection with this name already exists")
			return
		}
		fail(w, err)
		return
	}
	details := map[string]any{"name": in.Name, "protocol": in.Protocol, "host": in.Host, "port": in.Port, "basePath": in.BasePath, "credential": in.CredentialID,
		"tls": in.Options.TLS, "pinned": in.Options.Certificate, "adminSaved": admin}
	if cur != nil {
		details["was"] = map[string]any{"name": cur.Name, "host": cur.Host, "port": cur.Port, "basePath": cur.BasePath, "credential": cur.CredentialID, "pinned": cur.Options.Certificate}
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, action, id, "success", details)); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.dropRemote(id)
	out, err := m.connection(ctx, id)
	if err != nil {
		fail(w, err)
		return
	}
	status := 200
	if cur == nil {
		status = 201
	}
	platform.JSON(w, status, out)
}

// credentialAllows checks the Credential's allowed hosts.
func credentialAllows(res credentials.Resource, protocol, host string, port int) error {
	hosts, err := connresources.ParseHosts(fmt.Sprint(res.Values["allowedHosts"]))
	if err != nil {
		return fmt.Errorf("the Credential %s has no usable allowed hosts: %w", res.Name, err)
	}
	scheme := map[string]string{"sftp": "ssh", "ftps": "ftps", "webdav": "https"}[protocol]
	u := &url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(port))}
	if !connresources.HostAllowed(hosts, u) {
		return fmt.Errorf("the Credential %s may not be used for %s; add the host to its allowed hosts", res.Name, u.Host)
	}
	return nil
}

// ConnectionTest is a test's answer.
type ConnectionTest struct {
	OK      bool    `json:"ok"`
	Message string  `json:"message"`
	Entries int     `json:"entries"`
	Seconds float64 `json:"seconds"`
}

func (m *Module) testConnection(w http.ResponseWriter, r *http.Request) {
	if !m.manager(r) {
		platform.Error(w, 403, "File Connections need File sharing management")
		return
	}
	ctx := r.Context()
	c, err := m.connection(ctx, r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	start := time.Now()
	out := ConnectionTest{}
	fs, err := m.openRemote(ctx, c, platform.CurrentUser(r).ID, "/")
	if err == nil {
		var list []Entry
		list, err = fs.List(ctx, "/")
		out.Entries = len(list)
	}
	out.Seconds = time.Since(start).Seconds()
	if err != nil {
		out.Message = remoteMessage(err)
	} else {
		out.OK, out.Message = true, fmt.Sprintf("Connected · %d entries", out.Entries)
	}
	m.noteCheck(context.WithoutCancel(ctx), c.ID, out.OK, out.Message)
	platform.JSON(w, 200, out)
}

func (m *Module) noteCheck(ctx context.Context, id string, ok bool, msg string) {
	if len(msg) > 300 {
		msg = msg[:300]
	}
	_, _ = m.DB.Exec(ctx, `UPDATE file_connections SET last_check=now(),last_ok=$2,last_result=$3 WHERE id=$1`, id, ok, msg)
}

func remoteMessage(err error) string {
	var h *hostinfo.Error
	if errors.As(err, &h) {
		return h.Message
	}
	return err.Error()
}

// browse is GET /api/file-connections/{id}/files?path=: a folder's
// listing, as the caller (who needs use of the Credential).
func (m *Module) browseConnection(w http.ResponseWriter, r *http.Request) {
	fs, c, ok := m.connectionFS(w, r)
	if !ok {
		return
	}
	p, err := CleanPath(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	list, err := fs.List(r.Context(), p)
	if err != nil {
		m.noteCheck(context.WithoutCancel(r.Context()), c.ID, false, remoteMessage(err))
		fail(w, err)
		return
	}
	platform.JSON(w, 200, Listing{Path: p, Entries: list})
}

func (m *Module) downloadConnection(w http.ResponseWriter, r *http.Request) {
	fs, c, ok := m.connectionFS(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := CleanPath(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err)
		return
	}
	f, size, err := fs.Open(ctx, p)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "fileshare.connection.download", c.ID, "success", map[string]any{"path": p, "bytes": size}))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(p)))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = f.WriteTo(extending(w))
}

func (m *Module) connectionFS(w http.ResponseWriter, r *http.Request) (FS, FileConnection, bool) {
	if !m.manager(r) {
		platform.Error(w, 403, "File Connections need File sharing management")
		return nil, FileConnection{}, false
	}
	c, err := m.connection(r.Context(), r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return nil, c, false
	}
	fs, err := m.openRemote(r.Context(), c, platform.CurrentUser(r).ID, "/")
	if err != nil {
		m.noteCheck(context.WithoutCancel(r.Context()), c.ID, false, remoteMessage(err))
		fail(w, err)
		return nil, c, false
	}
	return fs, c, true
}
