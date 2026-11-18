// Package files is the Files tab: browsing and changing a server's files
// through its agent (host management) or over SFTP (SSH Servers). See
// docs/FILES.md.
//
// Through the agent, browsing stays the hosts module's (Host Management);
// changes need a second switch, Allow File Changes, which only an
// administrator who just confirmed it's them (step-up) turns on. SSH
// Servers are servers reached over SFTP with an SSH Credential; only
// administrators open their Files tab. Every change and download is
// recorded in Activity.
package files

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/fileshare"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Environments *environments.Module
	// Resources opens SSH Servers' Credentials; Service.Done records each
	// use of one.
	Resources credentials.Resources
	Service   credentials.Service
	// StepUp asks the user to confirm it's them before Allow File Changes
	// is turned on; without it the switch cannot be turned on.
	StepUp func(http.ResponseWriter, *http.Request) bool
	// Share opens file channels to agents (docs/design/file-sharing.md
	// §7): downloads and uploads without the host task's size limits, and
	// resumable uploads. Without it, or for agents that predate channels,
	// the agent route uses host tasks.
	Share *fileshare.Module
}

const schema = `CREATE TABLE IF NOT EXISTS host_file_changes (
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 allowed boolean NOT NULL DEFAULT false, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS ssh_servers (
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, host text NOT NULL, port integer NOT NULL DEFAULT 22,
 workspace_id uuid NOT NULL, credential_id uuid NOT NULL, start_path text NOT NULL DEFAULT '/',
 environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);`

func New(ctx context.Context, db *pgxpool.Pool, e *environments.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.files.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Environments: e}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/environments/{id}/host/files/settings", m.getSettings)
	mux.HandleFunc("PUT /api/environments/{id}/host/files/settings", m.putSettings)
	mux.HandleFunc("PUT /api/environments/{id}/host/files/content", m.agentWrite)
	mux.HandleFunc("POST /api/environments/{id}/host/files/change", m.agentChange)
	mux.HandleFunc("GET /api/environments/{id}/host/files/download", m.agentDownload)
	mux.HandleFunc("POST /api/environments/{id}/host/files/uploads", m.uploadStart)
	mux.HandleFunc("PATCH /api/environments/{id}/host/files/uploads/{upload}", m.uploadPiece)
	mux.HandleFunc("POST /api/environments/{id}/host/files/uploads/{upload}/commit", m.uploadCommit)
	mux.HandleFunc("DELETE /api/environments/{id}/host/files/uploads/{upload}", m.uploadAbort)

	mux.HandleFunc("GET /api/ssh-servers", m.listServers)
	mux.HandleFunc("POST /api/ssh-servers", m.createServer)
	mux.HandleFunc("GET /api/ssh-servers/{id}", m.getServer)
	mux.HandleFunc("PUT /api/ssh-servers/{id}", m.updateServer)
	mux.HandleFunc("DELETE /api/ssh-servers/{id}", m.deleteServer)
	mux.HandleFunc("GET /api/ssh-servers/{id}/files", m.sftpList)
	mux.HandleFunc("GET /api/ssh-servers/{id}/files/content", m.sftpContent)
	mux.HandleFunc("GET /api/ssh-servers/{id}/files/download", m.sftpDownload)
	mux.HandleFunc("PUT /api/ssh-servers/{id}/files/content", m.sftpWrite)
	mux.HandleFunc("POST /api/ssh-servers/{id}/files/change", m.sftpChange)
}

// Settings is a server's file-change switch, with Host Management's, which
// browsing needs.
type Settings struct {
	HostManagement bool   `json:"hostManagement"`
	AllowChanges   bool   `json:"allowChanges"`
	UpdatedBy      string `json:"updatedBy"`
}

// SettingsInput turns file changes on or off.
type SettingsInput struct {
	AllowChanges bool `json:"allowChanges"`
}

func (m *Module) settings(ctx context.Context, env string) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT coalesce((SELECT enabled FROM host_management WHERE environment_id=$1),false),
 coalesce(c.allowed,false),coalesce(c.updated_by,'') FROM (SELECT 1) one LEFT JOIN host_file_changes c ON c.environment_id=$1`, env).Scan(&s.HostManagement, &s.AllowChanges, &s.UpdatedBy)
	return s, err
}

// agentEnv loads an agent-managed environment for an administrator.
func (m *Module) agentEnv(w http.ResponseWriter, r *http.Request) (environments.Environment, string, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return environments.Environment{}, "", false
	}
	env, _, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Environment unavailable")
		return env, "", false
	}
	agent, ok := strings.CutPrefix(env.Endpoint, "agent://")
	if !ok {
		platform.Error(w, 400, "Changing files through the agent requires an agent-managed server; add an SSH Server to use SFTP")
		return env, "", false
	}
	return env, agent, true
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	env, _, ok := m.agentEnv(w, r)
	if !ok {
		return
	}
	s, err := m.settings(r.Context(), env.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load file settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	env, _, ok := m.agentEnv(w, r)
	if !ok {
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	before, err := m.settings(r.Context(), env.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load file settings")
		return
	}
	// Turning changes on asks for step-up; turning them off never does.
	if in.AllowChanges && !before.AllowChanges && (m.StepUp == nil || !m.StepUp(w, r)) {
		if m.StepUp == nil {
			platform.Error(w, 403, "File changes cannot be allowed on this Core")
		}
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save file settings")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `INSERT INTO host_file_changes(environment_id,allowed,updated_by,updated_at) VALUES($1,$2,$3,now())
 ON CONFLICT(environment_id) DO UPDATE SET allowed=EXCLUDED.allowed,updated_by=EXCLUDED.updated_by,updated_at=now()`, env.ID, in.AllowChanges, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save file settings")
		return
	}
	if err = platform.AuditTx(r.Context(), tx, r, "files.settings", env.ID, "changed", map[string]bool{"allowChanges": before.AllowChanges}, map[string]bool{"allowChanges": in.AllowChanges}); err != nil {
		platform.Error(w, 500, "Could not save file settings")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save file settings")
		return
	}
	s, _ := m.settings(r.Context(), env.ID)
	platform.JSON(w, 200, s)
}

// agentBackend checks both switches before every change, so turning either
// off takes effect at once.
func (m *Module) agentBackend(w http.ResponseWriter, r *http.Request) (backend, string, bool) {
	env, agent, ok := m.agentEnv(w, r)
	if !ok {
		return nil, "", false
	}
	s, err := m.settings(r.Context(), env.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load file settings")
		return nil, "", false
	}
	if !s.HostManagement {
		platform.Error(w, 403, "Host management is disabled for this environment")
		return nil, "", false
	}
	if !s.AllowChanges {
		platform.Error(w, 403, "File changes are not allowed on this server. Turn on Allow File Changes in its Files tab.")
		return nil, "", false
	}
	if m.Environments.AgentHostChange == nil {
		platform.Error(w, 502, "Agent transport unavailable")
		return nil, "", false
	}
	tasks := &agentBackend{change_: m.Environments.AgentHostChange, agent: agent, env: env.ID}
	if m.Share == nil {
		return tasks, "agent:" + env.ID, true
	}
	// Agents with the file channel take changes through it; older ones
	// through host tasks.
	return &channelBackend{share: m.Share, tasks: tasks}, "agent:" + env.ID, true
}

func (m *Module) agentWrite(w http.ResponseWriter, r *http.Request) {
	be, target, ok := m.agentBackend(w, r)
	if !ok {
		return
	}
	if cb, ok := be.(*channelBackend); ok && m.streamWrite(w, r, cb.tasks, target) {
		return
	}
	m.write(w, r, be, target)
}

func (m *Module) agentChange(w http.ResponseWriter, r *http.Request) {
	if be, target, ok := m.agentBackend(w, r); ok {
		m.change(w, r, be, target)
	}
}

// fail answers a backend error: a host error with its own status and
// message, anything else as 502 with its text.
func fail(w http.ResponseWriter, err error) {
	var h *hostinfo.Error
	if errors.As(err, &h) {
		platform.Error(w, h.Status, h.Message)
		return
	}
	platform.Error(w, 502, err.Error())
}

func decodeMessage(b []byte, fallback string) string {
	var failure struct{ Message string }
	if json.Unmarshal(b, &failure) != nil || failure.Message == "" {
		return fallback
	}
	return failure.Message
}
