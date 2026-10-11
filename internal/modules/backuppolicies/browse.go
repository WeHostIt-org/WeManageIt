package backuppolicies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Listing is a directory of a catalog snapshot, read through Server's
// agent. Origin says Server made the snapshot; otherwise another agent
// with access to the repository read it, as when the original host is
// lost.
type Listing struct {
	agentprotocol.BackupListing
	Path          string `json:"path"`
	Server        string `json:"server"`
	EnvironmentID string `json:"environmentId"`
	Origin        bool   `json:"origin"`
}

// browseServer picks the server to read a snapshot through: the one asked
// for, else the one that made it while it is online, else another online
// server with the agent.
func (m *Module) browseServer(ctx context.Context, asked, host string) (string, string, error) {
	if asked != "" {
		name, err := m.agentServer(ctx, asked)
		return asked, name, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments WHERE endpoint LIKE 'agent://%' AND kind='docker' ORDER BY name=$1 DESC,name`, host)
	if err != nil {
		return "", "", err
	}
	type server struct{ id, name string }
	servers := []server{}
	for rows.Next() {
		var s server
		if rows.Scan(&s.id, &s.name) == nil {
			servers = append(servers, s)
		}
	}
	rows.Close()
	for _, s := range servers {
		if m.Online != nil && m.Online(ctx, s.id) {
			return s.id, s.name, nil
		}
	}
	return "", "", errors.New("No server with the agent is online to read the repository from")
}

// browseSnapshot lists a directory (path, default /) of a catalog snapshot
// through an agent (environmentId, or chosen as browseServer does).
func (m *Module) browseSnapshot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	dir := r.URL.Query().Get("path")
	if dir == "" {
		dir = "/"
	}
	if !strings.HasPrefix(dir, "/") || path.Clean(dir) != dir || !clean(dir) || len(dir) > 4096 {
		platform.Error(w, 400, "Choose an absolute directory in the snapshot, such as /srv/app")
		return
	}
	var snapshot, host string
	var repository *string
	if m.DB.QueryRow(r.Context(), `SELECT snapshot,host,repository_id::text FROM backup_snapshots WHERE id::text=$1`, r.PathValue("id")).Scan(&snapshot, &host, &repository) != nil {
		platform.Error(w, 404, "Snapshot not found")
		return
	}
	if repository == nil {
		platform.Error(w, 409, "This snapshot's repository was removed from WeManageIt; add it again with its password to browse it")
		return
	}
	asked := r.URL.Query().Get("environmentId")
	env, server, err := m.browseServer(r.Context(), asked, host)
	if err != nil {
		code := 409
		if asked != "" {
			code = 400
		}
		platform.Error(w, code, err.Error())
		return
	}
	dest, _, err := m.destination(r.Context(), *repository)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	if m.Agent == nil {
		platform.Error(w, 503, "Server agents are unavailable")
		return
	}
	var buf bytes.Buffer
	if err := m.agent(r.Context(), env, "browse", agentprotocol.Backup{Name: "browse", Destinations: []agentprotocol.BackupDestination{dest},
		Browse: &agentprotocol.BackupBrowse{Snapshot: snapshot, Path: dir}}, &buf); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := Listing{Path: dir, Server: server, EnvironmentID: env, Origin: server == host}
	if json.Unmarshal(buf.Bytes(), &out.BackupListing) != nil {
		platform.Error(w, 502, "The server's agent cannot browse snapshots; upgrade it")
		return
	}
	if out.Error != "" {
		platform.Error(w, 502, "Could not read the snapshot: "+out.Error)
		return
	}
	if out.Missing {
		platform.Error(w, 404, "The snapshot has no directory "+dir)
		return
	}
	platform.JSON(w, 200, out)
}
