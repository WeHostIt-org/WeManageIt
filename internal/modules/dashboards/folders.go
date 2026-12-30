package dashboards

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Access levels on a dashboard, folder or library panel.
const (
	levelNone = iota
	levelView
	levelEdit
	levelAdmin
)

var levelNames = []string{"", "view", "edit", "admin"}

func levelOf(name string) int { return max(slices.Index(levelNames, name), 0) }

const (
	maxFolders           = 1000
	maxFolderDepth       = 8
	maxFolderPermissions = 100
)

// Folder holds dashboards and library panels. Folders nest; a folder's
// permissions apply to everything in it and in the folders below it.
type Folder struct {
	ID       string `json:"id"`
	UID      string `json:"uid"`
	ParentID string `json:"parentId"`
	Title    string `json:"title"`
	// Owner is user or organization; OwnerID the owning user. The owner
	// has admin on the folder.
	Owner           string    `json:"owner"`
	OwnerID         string    `json:"ownerId"`
	ProvisionedFrom string    `json:"provisionedFrom,omitempty"`
	Access          string    `json:"access"`
	Dashboards      int       `json:"dashboards"`
	Version         int       `json:"version"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// FolderInput creates or changes a folder.
type FolderInput struct {
	Title string `json:"title"`
	// UID is optional on create; it cannot change.
	UID string `json:"uid,omitempty"`
	// ParentID nests the folder; empty puts it at the top.
	ParentID string `json:"parentId"`
	Version  int    `json:"version,omitempty"`
}

// FolderPermission gives a user or group view, edit or admin on a folder.
type FolderPermission struct {
	// PrincipalKind is user or group.
	PrincipalKind string `json:"principalKind"`
	PrincipalID   string `json:"principalId"`
	// Level is view, edit or admin.
	Level string `json:"level"`
	// Name is the user's or group's name, when it is known.
	Name string `json:"name,omitempty"`
}

// FolderPermissions are all of a folder's permissions.
type FolderPermissions struct {
	Permissions []FolderPermission `json:"permissions"`
}

type folderNode struct {
	id, parent, ownerKind, owner string
}

func (m *Module) loadFolderTree(ctx context.Context) (map[string]folderNode, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(parent_id::text,''),owner_kind,COALESCE(owner_id::text,'') FROM dashboard_folders LIMIT $1`, maxFolders*2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]folderNode{}
	for rows.Next() {
		var f folderNode
		if err := rows.Scan(&f.id, &f.parent, &f.ownerKind, &f.owner); err != nil {
			return nil, err
		}
		out[f.id] = f
	}
	return out, rows.Err()
}

// groupsOf lists the IAM groups the user belongs to, the Everyone group
// included. It is empty when the IAM tables are not there.
func (m *Module) groupsOf(ctx context.Context, user string) ([]string, error) {
	var present bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('iam_group_members') IS NOT NULL AND to_regclass('iam_groups') IS NOT NULL`).Scan(&present); err != nil || !present {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT group_id::text FROM iam_group_members WHERE user_id::text=$1 UNION SELECT id::text FROM iam_groups WHERE everyone`, user)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// folderLevels is the user's effective level on every folder they have
// any access to: the highest of the levels given on the folder and on the
// folders above it. Admins have admin everywhere.
func (m *Module) folderLevels(ctx context.Context, u platform.User) (map[string]int, error) {
	tree, err := m.loadFolderTree(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	if len(tree) == 0 {
		return out, nil
	}
	if u.Role == "admin" {
		for id := range tree {
			out[id] = levelAdmin
		}
		return out, nil
	}
	direct := map[string]int{}
	for id, f := range tree {
		if f.ownerKind == "user" && f.owner == u.ID && u.ID != "" {
			direct[id] = levelAdmin
		}
	}
	groups, err := m.groupsOf(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT folder_id::text,level FROM dashboard_folder_permissions
 WHERE (principal_kind='user' AND principal_id::text=$1) OR (principal_kind='group' AND principal_id::text=ANY($2))`, u.ID, groups)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, level string
		if err := rows.Scan(&id, &level); err != nil {
			return nil, err
		}
		direct[id] = max(direct[id], levelOf(level))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id := range tree {
		level := levelNone
		for cur, depth := id, 0; cur != "" && depth <= maxFolderDepth*2; depth++ {
			level = max(level, direct[cur])
			cur = tree[cur].parent
		}
		if level > levelNone {
			out[id] = level
		}
	}
	return out, nil
}

// needFolder checks that the user has at least level on the folder.
func (m *Module) needFolder(ctx context.Context, u platform.User, id string, level int) error {
	levels, err := m.folderLevels(ctx, u)
	if err != nil {
		return err
	}
	got, ok := levels[id]
	if !ok {
		return fail(404, "Folder not found")
	}
	if got < level {
		return fail(403, fmt.Sprintf("You need %s access to this folder", levelNames[level]))
	}
	return nil
}

const folderColumns = `id::text,uid,COALESCE(parent_id::text,''),title,owner_kind,COALESCE(owner_id::text,''),COALESCE(provisioned_from,''),
 (SELECT count(*) FROM dashboards d WHERE d.folder_id=f.id),version,created_at,updated_at`

func scanFolder(row pgx.Row) (Folder, error) {
	var f Folder
	err := row.Scan(&f.ID, &f.UID, &f.ParentID, &f.Title, &f.Owner, &f.OwnerID, &f.ProvisionedFrom, &f.Dashboards, &f.Version, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}

// folder loads a folder by ID or uid with the caller's level; 404 when
// the caller has no access.
func (m *Module) folder(ctx context.Context, u platform.User, ref string) (Folder, int, error) {
	f, err := scanFolder(m.DB.QueryRow(ctx, `SELECT `+folderColumns+` FROM dashboard_folders f WHERE id::text=$1 OR uid=$1`, ref))
	if errors.Is(err, pgx.ErrNoRows) {
		return Folder{}, levelNone, fail(404, "Folder not found")
	}
	if err != nil {
		return Folder{}, levelNone, err
	}
	levels, err := m.folderLevels(ctx, u)
	if err != nil {
		return Folder{}, levelNone, err
	}
	level := levels[f.ID]
	if level == levelNone {
		return Folder{}, levelNone, fail(404, "Folder not found")
	}
	f.Access = levelNames[level]
	return f, level, nil
}

func (m *Module) listFolders(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	levels, err := m.folderLevels(r.Context(), u)
	if err != nil {
		platform.Error(w, 500, "Could not load the folders")
		return
	}
	ids := []string{}
	for id := range levels {
		ids = append(ids, id)
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+folderColumns+` FROM dashboard_folders f WHERE id::text=ANY($1) ORDER BY lower(title),created_at`, ids)
	if err != nil {
		platform.Error(w, 500, "Could not load the folders")
		return
	}
	defer rows.Close()
	out := []Folder{}
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load the folders")
			return
		}
		f.Access = levelNames[levels[f.ID]]
		out = append(out, f)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load the folders")
		return
	}
	platform.JSON(w, 200, out)
}

func checkFolderInput(in *FolderInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 80 || strings.ContainsAny(in.Title, "\x00\n\r\t") {
		return errors.New("Name the folder in up to 80 characters")
	}
	if in.UID != "" && !uidPattern.MatchString(in.UID) {
		return errors.New("uid holds up to 40 letters, digits, dashes and underscores")
	}
	if in.ParentID != "" && !uuidish.MatchString(in.ParentID) {
		return errors.New("parentId must be a folder's ID")
	}
	return nil
}

// depthBelow is how many folders deep the folder is (1 at the top).
func depthOf(tree map[string]folderNode, id string) int {
	d := 0
	for cur := id; cur != "" && d <= maxFolderDepth*2; cur = tree[cur].parent {
		d++
	}
	return d
}

// heightOf is how many levels the folder's subtree has (1 for no children).
func heightOf(tree map[string]folderNode, id string) int {
	h := 1
	for cid, f := range tree {
		if f.parent == id && cid != id {
			h = max(h, 1+heightOf(tree, cid))
		}
	}
	return h
}

func (m *Module) createFolder(w http.ResponseWriter, r *http.Request) {
	var in FolderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	if err := checkFolderInput(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tree, err := m.loadFolderTree(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not create the folder")
		return
	}
	if len(tree) >= maxFolders {
		platform.Error(w, 400, fmt.Sprintf("There can be up to %d folders", maxFolders))
		return
	}
	var parent *string
	if in.ParentID != "" {
		if err := m.needFolder(r.Context(), u, in.ParentID, levelEdit); err != nil {
			answer(w, err, "Could not create the folder")
			return
		}
		if depthOf(tree, in.ParentID) >= maxFolderDepth {
			platform.Error(w, 400, fmt.Sprintf("Folders nest up to %d deep", maxFolderDepth))
			return
		}
		parent = &in.ParentID
	}
	if in.UID == "" {
		in.UID = newUID()
	}
	id := platform.ID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO dashboard_folders(id,uid,parent_id,title,owner_kind,owner_id,created_by)
 VALUES($1,$2,$3,$4,'user',(SELECT id FROM users WHERE id::text=$5),(SELECT id FROM users WHERE id::text=$5))`, id, in.UID, parent, in.Title, u.ID); err != nil {
		if uniqueViolation(err) {
			platform.Error(w, 409, "A folder with this name or uid already exists here")
			return
		}
		platform.Error(w, 500, "Could not create the folder")
		return
	}
	f, _, err := m.folder(r.Context(), u, id)
	if err != nil {
		answer(w, err, "Could not read the new folder")
		return
	}
	platform.JSON(w, 201, f)
}

func (m *Module) updateFolder(w http.ResponseWriter, r *http.Request) {
	var in FolderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	f, level, err := m.folder(r.Context(), u, r.PathValue("id"))
	if err != nil {
		answer(w, err, "Could not save the folder")
		return
	}
	if level < levelAdmin {
		platform.Error(w, 403, "You need admin access to this folder")
		return
	}
	if f.ProvisionedFrom != "" {
		platform.Error(w, 409, "This folder is provisioned from "+f.ProvisionedFrom)
		return
	}
	if err := checkFolderInput(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.UID != "" && in.UID != f.UID {
		platform.Error(w, 400, "A folder's uid cannot change")
		return
	}
	var parent *string
	if in.ParentID != "" {
		parent = &in.ParentID
	}
	if in.ParentID != f.ParentID {
		tree, err := m.loadFolderTree(r.Context())
		if err != nil {
			platform.Error(w, 500, "Could not save the folder")
			return
		}
		if in.ParentID != "" {
			for cur, d := in.ParentID, 0; cur != "" && d <= maxFolderDepth*2; cur, d = tree[cur].parent, d+1 {
				if cur == f.ID {
					platform.Error(w, 400, "A folder cannot move into itself or a folder inside it")
					return
				}
			}
			if err := m.needFolder(r.Context(), u, in.ParentID, levelEdit); err != nil {
				answer(w, err, "Could not save the folder")
				return
			}
			if depthOf(tree, in.ParentID)+heightOf(tree, f.ID) > maxFolderDepth {
				platform.Error(w, 400, fmt.Sprintf("Folders nest up to %d deep", maxFolderDepth))
				return
			}
		}
	}
	res, err := m.DB.Exec(r.Context(), `UPDATE dashboard_folders SET title=$2,parent_id=$3,version=version+1,updated_at=now() WHERE id::text=$1 AND ($4=0 OR version=$4)`,
		f.ID, in.Title, parent, in.Version)
	if err != nil {
		if uniqueViolation(err) {
			platform.Error(w, 409, "A folder with this name already exists here")
			return
		}
		platform.Error(w, 500, "Could not save the folder")
		return
	}
	if res.RowsAffected() == 0 {
		platform.Error(w, 409, "This folder changed elsewhere; reload it and try again")
		return
	}
	f, _, err = m.folder(r.Context(), u, f.ID)
	if err != nil {
		answer(w, err, "Could not read the folder")
		return
	}
	platform.JSON(w, 200, f)
}

func (m *Module) deleteFolder(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	f, level, err := m.folder(r.Context(), u, r.PathValue("id"))
	if err != nil {
		answer(w, err, "Could not delete the folder")
		return
	}
	if level < levelAdmin {
		platform.Error(w, 403, "You need admin access to this folder")
		return
	}
	if f.ProvisionedFrom != "" {
		platform.Error(w, 409, "This folder is provisioned from "+f.ProvisionedFrom+"; remove it there")
		return
	}
	var used bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM dashboards WHERE folder_id::text=$1) OR EXISTS(SELECT 1 FROM dashboard_folders WHERE parent_id::text=$1)
 OR EXISTS(SELECT 1 FROM dashboard_library_panels WHERE folder_id::text=$1)`, f.ID).Scan(&used); err != nil {
		platform.Error(w, 500, "Could not delete the folder")
		return
	}
	if used {
		platform.Error(w, 409, "Move or delete the dashboards, folders and library panels in this folder first")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM dashboard_folders WHERE id::text=$1`, f.ID); err != nil {
		platform.Error(w, 500, "Could not delete the folder")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) loadPermissions(ctx context.Context, folder string) ([]FolderPermission, error) {
	groupNames := `NULL::text`
	var present bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('iam_groups') IS NOT NULL`).Scan(&present); err != nil {
		return nil, err
	}
	if present {
		groupNames = `(SELECT g.name FROM iam_groups g WHERE g.id=p.principal_id)`
	}
	rows, err := m.DB.Query(ctx, `SELECT principal_kind,principal_id::text,level,COALESCE(CASE principal_kind WHEN 'user' THEN (SELECT u.username FROM users u WHERE u.id=p.principal_id)
 ELSE `+groupNames+` END,'') FROM dashboard_folder_permissions p WHERE folder_id::text=$1 ORDER BY principal_kind,level DESC,principal_id`, folder)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FolderPermission{}
	for rows.Next() {
		var p FolderPermission
		if err := rows.Scan(&p.PrincipalKind, &p.PrincipalID, &p.Level, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (m *Module) folderPermissions(w http.ResponseWriter, r *http.Request) {
	f, level, err := m.folder(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if err != nil {
		answer(w, err, "Could not load the folder's permissions")
		return
	}
	if level < levelAdmin {
		platform.Error(w, 403, "You need admin access to this folder")
		return
	}
	ps, err := m.loadPermissions(r.Context(), f.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the folder's permissions")
		return
	}
	platform.JSON(w, 200, FolderPermissions{Permissions: ps})
}

func (m *Module) saveFolderPermissions(w http.ResponseWriter, r *http.Request) {
	var in FolderPermissions
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	f, level, err := m.folder(r.Context(), u, r.PathValue("id"))
	if err != nil {
		answer(w, err, "Could not save the folder's permissions")
		return
	}
	if level < levelAdmin {
		platform.Error(w, 403, "You need admin access to this folder")
		return
	}
	if len(in.Permissions) > maxFolderPermissions {
		platform.Error(w, 400, fmt.Sprintf("A folder has up to %d permissions", maxFolderPermissions))
		return
	}
	var groupsPresent bool
	if err := m.DB.QueryRow(r.Context(), `SELECT to_regclass('iam_groups') IS NOT NULL`).Scan(&groupsPresent); err != nil {
		platform.Error(w, 500, "Could not save the folder's permissions")
		return
	}
	seen := map[string]bool{}
	for _, p := range in.Permissions {
		if p.PrincipalKind != "user" && p.PrincipalKind != "group" {
			platform.Error(w, 400, "principalKind is user or group")
			return
		}
		if levelOf(p.Level) == levelNone {
			platform.Error(w, 400, "level is view, edit or admin")
			return
		}
		if !uuidish.MatchString(p.PrincipalID) {
			platform.Error(w, 400, "principalId must be a user's or group's ID")
			return
		}
		key := p.PrincipalKind + ":" + p.PrincipalID
		if seen[key] {
			platform.Error(w, 400, "Each user and group is listed once")
			return
		}
		seen[key] = true
		var exists bool
		q := `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1)`
		if p.PrincipalKind == "group" {
			if !groupsPresent {
				platform.Error(w, 400, "There are no groups")
				return
			}
			q = `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1)`
		}
		if err := m.DB.QueryRow(r.Context(), q, p.PrincipalID).Scan(&exists); err != nil {
			platform.Error(w, 500, "Could not save the folder's permissions")
			return
		}
		if !exists {
			platform.Error(w, 400, fmt.Sprintf("There is no %s %s", p.PrincipalKind, p.PrincipalID))
			return
		}
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the folder's permissions")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err := tx.Exec(r.Context(), `DELETE FROM dashboard_folder_permissions WHERE folder_id::text=$1`, f.ID); err != nil {
		platform.Error(w, 500, "Could not save the folder's permissions")
		return
	}
	for _, p := range in.Permissions {
		if _, err := tx.Exec(r.Context(), `INSERT INTO dashboard_folder_permissions(folder_id,principal_kind,principal_id,level,created_by) VALUES($1,$2,$3,$4,$5)`,
			f.ID, p.PrincipalKind, p.PrincipalID, p.Level, nullUUID(u.ID)); err != nil {
			platform.Error(w, 500, "Could not save the folder's permissions")
			return
		}
	}
	if _, err := tx.Exec(r.Context(), `UPDATE dashboard_folders SET version=version+1,updated_at=now() WHERE id::text=$1`, f.ID); err != nil {
		platform.Error(w, 500, "Could not save the folder's permissions")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save the folder's permissions")
		return
	}
	ps, err := m.loadPermissions(r.Context(), f.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the folder's permissions")
		return
	}
	platform.JSON(w, 200, FolderPermissions{Permissions: ps})
}

func nullUUID(s string) *string {
	if uuidish.MatchString(s) {
		return &s
	}
	return nil
}
