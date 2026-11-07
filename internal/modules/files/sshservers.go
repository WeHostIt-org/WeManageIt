package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
	"wemanageit/internal/sshdial"
)

// MaxDownloadBytes bounds a file downloaded from an SSH Server.
const MaxDownloadBytes = 64 << 20

// SSHServer is a server reached over SFTP with an SSH Credential.
type SSHServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
	// Workspace and Credential name the SSH Credential that logs in.
	Workspace  string `json:"workspace"`
	Credential string `json:"credential"`
	// CredentialName is the Credential's name, empty when it was deleted.
	CredentialName string `json:"credentialName"`
	// StartPath is the folder the Files tab opens.
	StartPath string `json:"startPath"`
	// Environment links the server to an agent-managed environment, whose
	// Files tab then offers SFTP as a second route.
	Environment string    `json:"environment,omitempty"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

const serverColumns = `s.id::text,s.name,s.host,s.port,s.workspace_id::text,s.credential_id::text,coalesce(c.name,''),s.start_path,coalesce(s.environment_id::text,''),s.created_by,s.created_at,s.updated_at`
const serverFrom = ` FROM ssh_servers s LEFT JOIN connection_resources c ON c.id=s.credential_id AND c.workspace_id=s.workspace_id`

func scanServer(row pgx.Row) (SSHServer, error) {
	var s SSHServer
	err := row.Scan(&s.ID, &s.Name, &s.Host, &s.Port, &s.Workspace, &s.Credential, &s.CredentialName, &s.StartPath, &s.Environment, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt)
	return s, err
}

func (m *Module) server(ctx context.Context, id string) (SSHServer, error) {
	return scanServer(m.DB.QueryRow(ctx, `SELECT `+serverColumns+serverFrom+` WHERE s.id::text=$1`, id))
}

func (m *Module) listServers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := `SELECT ` + serverColumns + serverFrom
	args := []any{}
	if env := r.URL.Query().Get("environment"); env != "" {
		q += ` WHERE s.environment_id::text=$1`
		args = append(args, env)
	}
	rows, err := m.DB.Query(r.Context(), q+` ORDER BY s.name`, args...)
	if err != nil {
		platform.Error(w, 500, "Could not load SSH Servers")
		return
	}
	defer rows.Close()
	out := []SSHServer{}
	for rows.Next() {
		s, err := scanServer(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load SSH Servers")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getServer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.server(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "SSH Server not found")
		return
	}
	platform.JSON(w, 200, s)
}

// ServerInput is an SSH Server's settings.
type ServerInput struct {
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Workspace   string `json:"workspace"`
	Credential  string `json:"credential"`
	StartPath   string `json:"startPath"`
	Environment string `json:"environment"`
}

func (m *Module) validate(ctx context.Context, in *ServerInput) error {
	in.Name, in.Host = strings.TrimSpace(in.Name), strings.ToLower(strings.Trim(strings.TrimSpace(in.Host), "[]"))
	if in.Name == "" || len(in.Name) > 100 {
		return errors.New("Name is required, up to 100 characters")
	}
	if in.Host == "" || len(in.Host) > 253 || strings.ContainsAny(in.Host, "/@ ?#\\:") && net.ParseIP(in.Host) == nil {
		return errors.New("Host must be a host name or address, without a port")
	}
	if in.Port == 0 {
		in.Port = 22
	}
	if in.Port < 1 || in.Port > 65535 {
		return errors.New("Port must be between 1 and 65535")
	}
	if in.StartPath == "" {
		in.StartPath = "/"
	}
	p, err := hostinfo.CleanPath(in.StartPath)
	if err != nil {
		return errors.New("Start folder must be an absolute path")
	}
	in.StartPath = p
	var kind string
	if m.DB.QueryRow(ctx, `SELECT type FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`, in.Credential, in.Workspace).Scan(&kind) != nil {
		return errors.New("Choose an SSH Credential from the workspace")
	}
	if kind != "ssh" {
		return errors.New("The Credential must be an SSH Credential")
	}
	if in.Environment != "" {
		if _, _, err := m.Environments.Get(ctx, in.Environment); err != nil {
			return errors.New("The linked server does not exist")
		}
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (m *Module) createServer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ServerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.validate(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := platform.ID()
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save SSH Server")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `INSERT INTO ssh_servers(id,name,host,port,workspace_id,credential_id,start_path,environment_id,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, in.Name, in.Host, in.Port, in.Workspace, in.Credential, in.StartPath, nullable(in.Environment), platform.CurrentUser(r).Username); err != nil {
		if strings.Contains(err.Error(), "duplicate") {
			platform.Error(w, 409, "An SSH Server with that name already exists")
			return
		}
		platform.Error(w, 500, "Could not save SSH Server")
		return
	}
	if err = platform.AuditTx(r.Context(), tx, r, "files.ssh-server.create", id, "success", nil, in); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save SSH Server")
		return
	}
	s, _ := m.server(r.Context(), id)
	platform.JSON(w, 201, s)
}

func (m *Module) updateServer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	before, err := m.server(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "SSH Server not found")
		return
	}
	var in ServerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err = m.validate(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save SSH Server")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `UPDATE ssh_servers SET name=$2,host=$3,port=$4,workspace_id=$5,credential_id=$6,start_path=$7,environment_id=$8,updated_at=now() WHERE id::text=$1`,
		before.ID, in.Name, in.Host, in.Port, in.Workspace, in.Credential, in.StartPath, nullable(in.Environment)); err != nil {
		if strings.Contains(err.Error(), "duplicate") {
			platform.Error(w, 409, "An SSH Server with that name already exists")
			return
		}
		platform.Error(w, 500, "Could not save SSH Server")
		return
	}
	if err = platform.AuditTx(r.Context(), tx, r, "files.ssh-server.update", before.ID, "success", before, in); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save SSH Server")
		return
	}
	s, _ := m.server(r.Context(), before.ID)
	platform.JSON(w, 200, s)
}

// deleteServer removes the SSH Server from WeManageIt; the server and its
// files are not touched.
func (m *Module) deleteServer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	before, err := m.server(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "SSH Server not found")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not remove SSH Server")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `DELETE FROM ssh_servers WHERE id::text=$1`, before.ID); err != nil {
		platform.Error(w, 500, "Could not remove SSH Server")
		return
	}
	if err = platform.AuditTx(r.Context(), tx, r, "files.ssh-server.delete", before.ID, "success", before, nil); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not remove SSH Server")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// dialServer is replaced in tests.
var dialServer = func(ctx context.Context, l *sshdial.Login, host string, port int) (*sftpBackend, error) {
	// Only administrators add SSH Servers and choose their hosts, so private
	// networks are allowed; cloud metadata addresses never are.
	cl, err := l.Dial(ctx, func(t time.Duration) *net.Dialer { return probe.GuardedDialer(true, t) }, host, port, 20*time.Second)
	if err != nil {
		return nil, err
	}
	return newSFTP(cl)
}

// connect opens an SSH Server's SFTP session as the request's user, who
// needs use access to its Credential.
func (m *Module) connect(w http.ResponseWriter, r *http.Request) (*sftpBackend, SSHServer, func(error), bool) {
	if !platform.RequireRole(w, r, "admin") {
		return nil, SSHServer{}, nil, false
	}
	s, err := m.server(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "SSH Server not found")
		return nil, s, nil, false
	}
	if m.Resources == nil {
		platform.Error(w, 502, "Credentials are unavailable")
		return nil, s, nil, false
	}
	use := credentials.Use{Workspace: s.Workspace, UserID: platform.CurrentUser(r).ID, Flow: "SSH Server " + s.Name, Node: "Files", Credential: s.Credential}
	done := func(err error) {
		if m.Service != nil {
			m.Service.Done(context.WithoutCancel(r.Context()), use, err)
		}
	}
	res, err := m.Resources.Resource(r.Context(), use, "ssh")
	if err != nil {
		done(err)
		platform.Error(w, 403, err.Error())
		return nil, s, nil, false
	}
	login, err := sshdial.LoginOf(res.Name, res.AdminSaved, res.Values)
	if err != nil {
		done(err)
		platform.Error(w, 400, err.Error())
		return nil, s, nil, false
	}
	be, err := dialServer(r.Context(), login, s.Host, s.Port)
	if err != nil {
		done(err)
		platform.Error(w, 502, err.Error())
		return nil, s, nil, false
	}
	return be, s, done, true
}

func (m *Module) sftpList(w http.ResponseWriter, r *http.Request) {
	be, _, done, ok := m.connect(w, r)
	if !ok {
		return
	}
	defer be.close()
	l, err := be.list(r.URL.Query().Get("path"))
	done(err)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, l)
}

// sftpContent reads a file for the editor (hostinfo.File, at most 8 MiB).
func (m *Module) sftpContent(w http.ResponseWriter, r *http.Request) {
	be, s, done, ok := m.connect(w, r)
	if !ok {
		return
	}
	defer be.close()
	f, err := be.read(r.URL.Query().Get("path"))
	done(err)
	m.audit(r, "files.download", "sftp:"+s.ID, r.URL.Query().Get("path"), err, map[string]any{})
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, f)
}

// sftpDownload streams a file as an attachment, at most MaxDownloadBytes.
func (m *Module) sftpDownload(w http.ResponseWriter, r *http.Request) {
	be, s, done, ok := m.connect(w, r)
	if !ok {
		return
	}
	defer be.close()
	f, info, clean, err := be.open(r.URL.Query().Get("path"), MaxDownloadBytes)
	if err != nil {
		done(err)
		m.audit(r, "files.download", "sftp:"+s.ID, r.URL.Query().Get("path"), err, map[string]any{})
		fail(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", sanitize(info.Name())))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, err = io.Copy(w, io.LimitReader(f, info.Size()))
	done(err)
	m.audit(r, "files.download", "sftp:"+s.ID, clean, err, map[string]any{"bytes": info.Size()})
}

func sanitize(name string) string {
	return strings.Map(func(c rune) rune {
		if c < 32 || c == '"' || c == '\\' || c == 127 {
			return '_'
		}
		return c
	}, name)
}

func (m *Module) sftpWrite(w http.ResponseWriter, r *http.Request) {
	be, s, done, ok := m.connect(w, r)
	if !ok {
		return
	}
	defer be.close()
	m.write(w, r, be, "sftp:"+s.ID)
	done(nil)
}

func (m *Module) sftpChange(w http.ResponseWriter, r *http.Request) {
	be, s, done, ok := m.connect(w, r)
	if !ok {
		return
	}
	defer be.close()
	m.change(w, r, be, "sftp:"+s.ID)
	done(nil)
}
