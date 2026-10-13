package workspaces

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

type FolderOwner struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// Folder groups a workspace's items. Its owners manage it together with
// the workspace's administrators.
type Folder struct {
	ID          string        `json:"id"`
	WorkspaceID string        `json:"workspaceId"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Owners      []FolderOwner `json:"owners"`
	// Restricted hides the folder's items from members who are not
	// workspace admins, its owners or named in its permissions.
	Restricted bool      `json:"restricted"`
	Version    int       `json:"version"`
	Items      int       `json:"items"`
	CreatedAt  time.Time `json:"createdAt"`
	CreatedBy  string    `json:"createdBy"`
	// CanManage reports whether the caller may change the folder.
	CanManage bool `json:"canManage"`
}

type FolderInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Owners      []string `json:"owners"`
	Restricted  bool     `json:"restricted"`
	Version     int      `json:"version"`
}

const folderColumns = `f.id,f.workspace_id,f.name,f.description,f.restricted,f.version,f.created_at,f.created_by,
 (SELECT count(*) FROM actions WHERE folder_id=f.id)+(SELECT count(*) FROM flows WHERE folder_id=f.id)+(SELECT count(*) FROM apps WHERE folder_id=f.id)+(SELECT count(*) FROM procedures WHERE folder_id=f.id)+(SELECT count(*) FROM schedules WHERE folder_id=f.id),
 COALESCE((SELECT json_agg(json_build_object('id',u.id,'username',u.username) ORDER BY lower(u.username)) FROM users u WHERE u.id=ANY(f.owners)),'[]')`

func (m *Module) folders(w http.ResponseWriter, r *http.Request) {
	a, ok := m.require(w, r, viewer)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+folderColumns+` FROM workspace_folders f WHERE f.workspace_id::text=$1 ORDER BY lower(f.name)`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load folders")
		return
	}
	defer rows.Close()
	me := platform.CurrentUser(r).ID
	out := []Folder{}
	for rows.Next() {
		var f Folder
		if err = rows.Scan(&f.ID, &f.WorkspaceID, &f.Name, &f.Description, &f.Restricted, &f.Version, &f.CreatedAt, &f.CreatedBy, &f.Items, &f.Owners); err != nil {
			platform.Error(w, 500, "Could not read folders")
			return
		}
		f.CanManage = a.Manage() || slices.ContainsFunc(f.Owners, func(o FolderOwner) bool { return o.ID == me })
		out = append(out, f)
	}
	platform.JSON(w, 200, out)
}

func (in *FolderInput) validate() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Owners == nil {
		in.Owners = []string{}
	}
	slices.Sort(in.Owners)
	in.Owners = slices.Compact(in.Owners)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || strings.Contains(in.Name, "/"):
		return errors.New("Use a folder name of 1–80 characters without a slash")
	case utf8.RuneCountInString(in.Description) > 500:
		return errors.New("Use a description of up to 500 characters")
	case len(in.Owners) > 32:
		return errors.New("A folder can have up to 32 owners")
	}
	return nil
}

// owns reports whether the caller owns a folder of the workspace.
func (m *Module) owns(r *http.Request, folder string) bool {
	var ok bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM workspace_folders WHERE id::text=$1 AND workspace_id::text=$2 AND $3::uuid=ANY(owners))`,
		folder, r.PathValue("id"), platform.CurrentUser(r).ID).Scan(&ok)
	return ok
}

func (m *Module) saveFolder(w http.ResponseWriter, r *http.Request) {
	folder := r.PathValue("folder")
	if _, ok := m.require(w, r, func(a access) bool { return a.Manage() || (folder != "" && m.owns(r, folder)) }); !ok {
		return
	}
	var in FolderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	workspace := r.PathValue("id")
	var members int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=ANY($2)`, workspace, in.Owners).Scan(&members); err != nil || members != len(in.Owners) {
		platform.Error(w, 400, "Folder owners must be members of the workspace")
		return
	}
	user := platform.CurrentUser(r).Username
	var err error
	if folder == "" {
		folder = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO workspace_folders(id,workspace_id,name,description,owners,created_by,restricted) VALUES($1,$2,$3,$4,$5::uuid[],$6,$7)`,
			folder, workspace, in.Name, in.Description, in.Owners, user, in.Restricted)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE workspace_folders SET name=$3,description=$4,owners=$5::uuid[],restricted=$7,version=version+1 WHERE id::text=$1 AND workspace_id::text=$2 AND version=$6`,
			folder, workspace, in.Name, in.Description, in.Owners, in.Version, in.Restricted)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The folder is missing or changed since you opened it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "A folder with this name already exists in the workspace")
		return
	}
	platform.Audit(m.DB, r, "workspace.folder.save", folder, "success")
	var f Folder
	if err = m.DB.QueryRow(r.Context(), `SELECT `+folderColumns+` FROM workspace_folders f WHERE f.id::text=$1`, folder).Scan(&f.ID, &f.WorkspaceID, &f.Name, &f.Description, &f.Restricted, &f.Version, &f.CreatedAt, &f.CreatedBy, &f.Items, &f.Owners); err != nil {
		platform.Error(w, 500, "Could not load the folder")
		return
	}
	f.CanManage = true
	platform.JSON(w, 200, f)
}

// removeFolder deletes an empty folder.
func (m *Module) removeFolder(w http.ResponseWriter, r *http.Request) {
	folder := r.PathValue("folder")
	if _, ok := m.require(w, r, func(a access) bool { return a.Manage() || m.owns(r, folder) }); !ok {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	var items int
	if err := m.DB.QueryRow(r.Context(), `SELECT (SELECT count(*) FROM actions WHERE folder_id::text=$1)+(SELECT count(*) FROM flows WHERE folder_id::text=$1)+(SELECT count(*) FROM apps WHERE folder_id::text=$1)+(SELECT count(*) FROM procedures WHERE folder_id::text=$1)+(SELECT count(*) FROM schedules WHERE folder_id::text=$1)`, folder).Scan(&items); err != nil {
		platform.Error(w, 500, "Could not check the folder")
		return
	}
	if items > 0 {
		platform.Error(w, 409, "Move the folder's items out first")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM workspace_folders WHERE id::text=$1 AND workspace_id::text=$2 AND version=$3`, folder, r.PathValue("id"), in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The folder is missing or changed since you opened it")
		return
	}
	platform.Audit(m.DB, r, "workspace.folder.delete", folder, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
