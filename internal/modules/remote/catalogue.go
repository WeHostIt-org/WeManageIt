package remote

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// catalogue is what u sees: every connection for administrators; for
// anyone else the connections they hold Connect access to on servers they
// may already open terminals on, and the folders that hold them.
func (m *Module) catalogue(ctx context.Context, u platform.User) (Catalogue, error) {
	out := Catalogue{Folders: []Folder{}, Connections: []Connection{}, Manage: u.Role == "admin"}
	servers, order, err := m.agentServers(ctx)
	if err != nil {
		return out, err
	}
	folders, err := m.folders(ctx)
	if err != nil {
		return out, err
	}
	saved, err := m.saved(ctx)
	if err != nil {
		return out, err
	}
	g, err := m.gateFor(ctx, u)
	if err != nil {
		return out, err
	}
	stars := m.favourites(ctx, u.ID)
	all := make([]Connection, 0, len(order)+len(saved))
	for _, id := range order {
		all = append(all, inventory(servers[id]))
	}
	for _, c := range saved {
		if _, ok := servers[c.EnvironmentID]; !ok {
			// Its server is gone (or no longer agent-managed): administrators
			// still see it, to fix or remove it.
			if u.Role != "admin" {
				continue
			}
		}
		all = append(all, c)
	}
	shown := map[string]bool{}
	for _, c := range all {
		v := g.judge(ctx, m, c)
		if !v.Visible {
			continue
		}
		withVerdict(&c, v)
		finish(&c, servers)
		c.Favourite = stars[c.ID]
		forViewer(&c, u)
		out.Connections = append(out.Connections, c)
		for _, f := range ancestors(folders, c.FolderID) {
			shown[f] = true
		}
	}
	own := []Folder{}
	for _, f := range folders {
		if u.Role == "admin" || shown[f.ID] {
			own = append(own, f)
		}
	}
	slices.SortFunc(own, func(a, b Folder) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	if u.Role == "admin" || shown[ServersFolder] {
		out.Folders = append(out.Folders, Folder{ID: ServersFolder, Name: "Servers", Automatic: true})
	}
	out.Folders = append(out.Folders, own...)
	return out, nil
}

// withVerdict adds what the person may do with a connection to its entry.
func withVerdict(c *Connection, v verdict) {
	c.Access, c.AccessNote = "open", ""
	if !v.Open {
		c.Access, c.AccessNote = "closed", v.Why
		if v.Request {
			c.Access = "request"
		}
	}
	c.CanRequest, c.CanBreakGlass = v.Request, v.BreakGlass
	if v.Grant != nil {
		c.GrantUntil, c.BreakGlassActive = v.Grant.ExpiresAt, v.Grant.BreakGlass
	}
}

func (m *Module) favourites(ctx context.Context, userID string) map[string]bool {
	out := map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT connection_id FROM remote_favourites WHERE user_id::text=$1 AND tenant_id=$2`, userID, int64(tenant.Of(ctx)))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	c, err := m.catalogue(r.Context(), person(r))
	if err != nil {
		platform.Error(w, 500, "Could not load connections")
		return
	}
	platform.JSON(w, 200, c)
}

// visible finds a connection the person may see (and so launch), or
// answers 404: a connection they may not use is not shown to exist.
func (m *Module) visible(w http.ResponseWriter, r *http.Request) (Connection, bool) {
	ctx := r.Context()
	u := person(r)
	c, err := m.one(ctx, r.PathValue("id"))
	if err == nil {
		g, gerr := m.gateFor(ctx, u)
		if gerr != nil {
			platform.Error(w, 500, "Could not load the connection")
			return c, false
		}
		v := g.judge(ctx, m, c)
		if !v.Visible {
			err = pgx.ErrNoRows
		} else {
			withVerdict(&c, v)
		}
	}
	if err != nil {
		platform.Error(w, 404, "Connection not found")
		return c, false
	}
	servers, _, _ := m.agentServers(ctx)
	finish(&c, servers)
	c.Favourite = m.favourites(ctx, u.ID)[c.ID]
	forViewer(&c, u)
	return c, true
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if c, ok := m.visible(w, r); ok {
		platform.JSON(w, 200, c)
	}
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if err := m.validate(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO remote_connections(name,folder_id,protocol,environment_id,host,port,login,workspace_id,credential_id,tags,description,created_by,tenant_id,recording,rdp_security,certificate,fingerprints,wake_mac)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18) RETURNING id::text`,
		in.Name, nullable(in.FolderID), in.Protocol, in.EnvironmentID, in.Host, in.Port, in.Login, in.Workspace, in.Credential, in.Tags, in.Description,
		platform.CurrentUser(r).Username, int64(tenant.Of(ctx)), in.Recording, in.RDPSecurity, in.Certificate, in.Fingerprints, in.WakeMAC).Scan(&id)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.connection.create", "remote-connection:"+id, "success", nil, in); err == nil && in.Certificate == "ignore" {
		err = platform.AuditTx(ctx, tx, r, "remote.connection.certificate.ignore", "remote-connection:"+id, "success", nil, map[string]any{"name": in.Name})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	r.SetPathValue("id", id)
	if c, ok := m.visible(w, r); ok {
		m.applyRules(context.WithoutCancel(r.Context()))
		platform.JSON(w, 201, c)
	}
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if strings.HasPrefix(id, inventoryPrefix) {
		platform.Error(w, 400, "A server's automatic connection follows the server; save a new connection to change it")
		return
	}
	before, err := m.one(ctx, id)
	if err != nil {
		platform.Error(w, 404, "Connection not found")
		return
	}
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err = m.validate(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE remote_connections SET name=$3,folder_id=$4,protocol=$5,environment_id=$6,host=$7,port=$8,login=$9,workspace_id=$10,credential_id=$11,
 tags=$12,description=$13,recording=$14,rdp_security=$15,certificate=$16,fingerprints=$17,wake_mac=$18,updated_at=now() WHERE id::text=$1 AND tenant_id=$2`, before.ID, int64(tenant.Of(ctx)), in.Name, nullable(in.FolderID), in.Protocol, in.EnvironmentID,
		in.Host, in.Port, in.Login, in.Workspace, in.Credential, in.Tags, in.Description, in.Recording, in.RDPSecurity, in.Certificate, in.Fingerprints, in.WakeMAC); err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.connection.update", "remote-connection:"+before.ID, "success", inputOf(before), in); err == nil && in.Certificate == "ignore" && before.Certificate != "ignore" {
		err = platform.AuditTx(ctx, tx, r, "remote.connection.certificate.ignore", "remote-connection:"+before.ID, "success", nil, map[string]any{"name": in.Name})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	m.forgetGates()
	if c, ok := m.visible(w, r); ok {
		m.applyRules(context.WithoutCancel(r.Context()))
		platform.JSON(w, 200, c)
	}
}

// inputOf is a connection as its input, for the audit trail.
func inputOf(c Connection) ConnectionInput {
	return ConnectionInput{Name: c.Name, FolderID: c.FolderID, Protocol: c.Protocol, EnvironmentID: c.EnvironmentID, Host: c.Host, Port: c.Port,
		Login: c.Login, Workspace: c.Workspace, Credential: c.Credential, Tags: c.Tags, Description: c.Description, Recording: c.Recording,
		RDPSecurity: c.RDPSecurity, Certificate: c.Certificate, Fingerprints: c.Fingerprints, WakeMAC: c.WakeMAC}
}

// remove takes a saved connection out of the catalogue, with its Connect
// access and favourites. Nothing on the host changes.
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if strings.HasPrefix(id, inventoryPrefix) {
		platform.Error(w, 400, "A server's automatic connection goes when the server does")
		return
	}
	before, err := m.one(ctx, id)
	if err != nil {
		platform.Error(w, 404, "Connection not found")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	defer tx.Rollback(ctx)
	t := int64(tenant.Of(ctx))
	_, err = tx.Exec(ctx, `DELETE FROM remote_connection_access WHERE scope='connection' AND scope_id=$1 AND tenant_id=$2`, before.ID, t)
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM remote_favourites WHERE connection_id=$1 AND tenant_id=$2`, before.ID, t)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM remote_connections WHERE id::text=$1 AND tenant_id=$2`, before.ID, t)
	}
	if err != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.connection.delete", "remote-connection:"+before.ID, "success", inputOf(before), nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	m.forgetGates()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// star adds a connection the person may launch to their favourites.
// Favourites are personal preferences, so they are not audited.
func (m *Module) star(w http.ResponseWriter, r *http.Request) {
	c, ok := m.visible(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if _, err := m.DB.Exec(ctx, `INSERT INTO remote_favourites(user_id,connection_id,tenant_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`,
		platform.CurrentUser(r).ID, c.ID, int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not save the favourite")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) unstar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, err := m.DB.Exec(ctx, `DELETE FROM remote_favourites WHERE user_id::text=$1 AND connection_id=$2 AND tenant_id=$3`,
		platform.CurrentUser(r).ID, r.PathValue("id"), int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not remove the favourite")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// checkFolder validates a folder; id is the folder being changed, if any.
func (m *Module) checkFolder(ctx context.Context, id string, in *FolderInput) error {
	var ok bool
	if in.Name, ok = cleanText(in.Name, maxName); !ok || in.Name == "" {
		return errors.New("Enter a name of up to 80 characters")
	}
	if strings.EqualFold(in.Name, "Servers") {
		return errors.New("Servers is the automatic folder; choose another name")
	}
	in.ParentID = strings.TrimSpace(in.ParentID)
	if in.ParentID == "" {
		return nil
	}
	folders, err := m.folders(ctx)
	if err != nil {
		return err
	}
	if _, ok := folders[in.ParentID]; !ok {
		return errors.New("Choose a parent folder that exists")
	}
	chain := ancestors(folders, in.ParentID)
	if id != "" && slices.Contains(chain, id) {
		return errors.New("A folder cannot go inside itself")
	}
	if len(chain) >= maxDepth {
		return errors.New("Folders go at most 8 levels deep")
	}
	return nil
}

func (m *Module) createFolder(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in FolderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if err := m.checkFolder(ctx, "", &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	defer tx.Rollback(ctx)
	f := Folder{Name: in.Name, ParentID: in.ParentID}
	if err = tx.QueryRow(ctx, `INSERT INTO remote_connection_folders(name,parent_id,created_by,tenant_id) VALUES($1,$2,$3,$4) RETURNING id::text`,
		in.Name, nullable(in.ParentID), platform.CurrentUser(r).Username, int64(tenant.Of(ctx))).Scan(&f.ID); err != nil {
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.folder.create", "remote-folder:"+f.ID, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	platform.JSON(w, 201, f)
}

func (m *Module) updateFolder(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	folders, err := m.folders(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	before, ok := folders[id]
	if !ok {
		platform.Error(w, 404, "Folder not found")
		return
	}
	var in FolderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err = m.checkFolder(ctx, id, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE remote_connection_folders SET name=$3,parent_id=$4,updated_at=now() WHERE id::text=$1 AND tenant_id=$2`,
		id, int64(tenant.Of(ctx)), in.Name, nullable(in.ParentID)); err != nil {
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.folder.update", "remote-folder:"+id, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	platform.JSON(w, 200, Folder{ID: id, Name: in.Name, ParentID: in.ParentID})
}

// removeFolder removes an empty folder and the Connect access granted on
// it.
func (m *Module) removeFolder(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	t := int64(tenant.Of(ctx))
	folders, err := m.folders(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the folder")
		return
	}
	before, ok := folders[id]
	if !ok {
		platform.Error(w, 404, "Folder not found")
		return
	}
	var used bool
	if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM remote_connections WHERE folder_id::text=$1 AND tenant_id=$2)
 OR EXISTS(SELECT 1 FROM remote_connection_folders WHERE parent_id::text=$1 AND tenant_id=$2)`, id, t).Scan(&used); err != nil || used {
		platform.Error(w, 409, "Move the folder's connections and folders out first")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the folder")
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `DELETE FROM remote_connection_access WHERE scope='folder' AND scope_id=$1 AND tenant_id=$2`, id, t)
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM remote_connection_folders WHERE id::text=$1 AND tenant_id=$2`, id, t)
	}
	if err != nil {
		platform.Error(w, 500, "Could not remove the folder")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.folder.delete", "remote-folder:"+id, "success", before, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the folder")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
