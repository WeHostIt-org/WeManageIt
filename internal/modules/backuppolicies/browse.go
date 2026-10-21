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
// for, else the one that made it while it is online. The server receives
// the repository's credentials, so another server is never chosen by
// itself: it must be asked for (and, where confirmServer is used,
// confirmed).
func (m *Module) browseServer(ctx context.Context, asked, host string) (string, string, error) {
	if asked != "" {
		name, err := m.agentServer(ctx, asked)
		return asked, name, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments WHERE endpoint LIKE 'agent://%' AND kind='docker' AND name=$1 ORDER BY id`, host)
	if err != nil {
		return "", "", err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if m.Online != nil && m.Online(ctx, id) {
			return id, host, nil
		}
	}
	if len(ids) == 0 {
		return "", "", errors.New(host + " made this snapshot and is not a server with the agent. Choose the server to read the repository through; it receives the repository's credentials")
	}
	return "", "", errors.New(host + " made this snapshot and is offline. Choose another server to read the repository through; it receives the repository's credentials")
}

// confirmServer lets a server other than the one that made a snapshot read
// its repository only when confirm is that server's name: it receives the
// repository's credentials.
func confirmServer(server, host, confirm string) error {
	if server == host || confirm == server {
		return nil
	}
	return errors.New(host + " made this snapshot, not " + server + ". Reading it through " + server + " gives that server the repository's credentials; confirm with confirmServer " + server)
}

// browseSnapshot lists a directory (path, default /) of a catalog snapshot
// through an agent (environmentId, or chosen as browseServer does; another
// server than the one that made it needs confirmServer, its name).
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
	if err := confirmServer(server, host, r.URL.Query().Get("confirmServer")); err != nil {
		platform.Error(w, 400, err.Error())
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
