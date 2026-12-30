package dashboards

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/bundle"
)

// Folders and dashboards in an Observe provisioning bundle
// (docs/OBSERVABILITY.md#provisioning-as-code). What a bundle made belongs
// to the organization, carries its source and is read-only everywhere else
// until the bundle drops it.

// provisionedFolderID is the ID of the folder a bundle makes for a uid, so
// that the rest of the bundle can name it before it exists.
func provisionedFolderID(uid string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("wemanageit:dashboard-folder:"+uid)).String()
}

type provisionedFolder struct {
	Folder
	want  bundle.Folder
	perms []FolderPermission
	order int
}

type provisionedDashboard struct {
	id, folder string
	version    int
	in         Input
	provenance json.RawMessage
}

// Provision plans a bundle's folders and dashboards and, unless dry,
// applies them as u, all or nothing. It also returns the ID of every folder
// the bundle can name. A change with an error means nothing was applied.
func (m *Module) Provision(ctx context.Context, u platform.User, source string, folders []bundle.Folder, dashboards []bundle.Dashboard, dry bool) ([]bundle.Change, map[string]string, error) {
	changes := []bundle.Change{}
	bad := false
	note := func(kind, name, action string) {
		changes = append(changes, bundle.Change{Kind: kind, Name: name, Action: action})
	}
	refuse := func(kind, name, msg string) {
		bad = true
		changes = append(changes, bundle.Change{Kind: kind, Name: name, Action: "error", Error: msg})
	}

	// What there is.
	rows, err := m.DB.Query(ctx, `SELECT `+folderColumns+` FROM dashboard_folders f`)
	if err != nil {
		return nil, nil, err
	}
	have, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Folder, error) { return scanFolder(r) })
	if err != nil {
		return nil, nil, err
	}
	byUID, byID := map[string]Folder{}, map[string]Folder{}
	for _, f := range have {
		byUID[f.UID], byID[f.ID] = f, f
	}
	// Folders from elsewhere can be named; those of this source count only
	// while the bundle lists them.
	ids := map[string]string{}
	for _, f := range have {
		if f.ProvisionedFrom != source {
			ids[f.UID] = f.ID
		}
	}

	// Folders, each after the one it is in.
	want := map[string]bundle.Folder{}
	for _, f := range folders {
		if _, twice := want[f.UID]; twice {
			refuse("folder", f.Title, "the bundle names the uid "+f.UID+" twice")
		}
		want[f.UID] = f
	}
	depth := func(uid string) int {
		n := 0
		for at := uid; at != "" && n <= maxFolderDepth; n++ {
			if f, ok := want[at]; ok {
				at = f.Parent
			} else if f, ok := byUID[at]; ok {
				at = byID[f.ParentID].UID
			} else {
				at = ""
			}
		}
		return n
	}
	var save []provisionedFolder
	for _, f := range folders {
		p := provisionedFolder{want: f, order: depth(f.UID)}
		in := FolderInput{Title: f.Title, UID: f.UID}
		if err := checkFolderInput(&in); err != nil {
			refuse("folder", f.Title, err.Error())
			continue
		}
		p.want.Title = in.Title
		if f.UID == "" {
			refuse("folder", f.Title, "a provisioned folder needs a uid")
			continue
		}
		if p.order > maxFolderDepth {
			refuse("folder", f.Title, fmt.Sprintf("folders nest up to %d deep, and never into themselves", maxFolderDepth))
			continue
		}
		parent := ""
		if f.Parent != "" {
			_, listed := want[f.Parent]
			old, exists := byUID[f.Parent]
			if !listed && (!exists || old.ProvisionedFrom == source) {
				refuse("folder", f.Title, "there is no folder with the uid "+f.Parent)
				continue
			}
			if parent = provisionedFolderID(f.Parent); exists {
				parent = old.ID
			}
		}
		old, exists := byUID[f.UID]
		if exists && old.ProvisionedFrom != source {
			refuse("folder", f.Title, "a folder with the uid "+f.UID+" exists and is not from this source")
			continue
		}
		if f.Permissions != nil {
			if p.perms, err = m.namedPermissions(ctx, *f.Permissions); err != nil {
				refuse("folder", f.Title, err.Error())
				continue
			}
		}
		p.Folder = old
		if !exists {
			p.ID = provisionedFolderID(f.UID)
		}
		action := "create"
		if exists {
			action = "unchanged"
			if old.Title != p.want.Title || old.ParentID != parent {
				action = "update"
			} else if f.Permissions != nil {
				now, err := m.loadPermissions(ctx, old.ID)
				if err != nil {
					return nil, nil, err
				}
				if !samePermissions(now, p.perms) {
					action = "update"
				}
			}
		}
		p.ParentID = parent
		ids[f.UID] = p.ID
		note("folder", p.want.Title, action)
		if action != "unchanged" {
			save = append(save, p)
		}
	}
	slices.SortStableFunc(save, func(a, b provisionedFolder) int { return a.order - b.order })

	// Dashboards.
	dashes := map[string]Dashboard{}
	drows, err := m.DB.Query(ctx, `SELECT `+dashColumns+` FROM dashboards WHERE provisioned_from=$1`, source)
	if err != nil {
		return nil, nil, err
	}
	list, err := pgx.CollectRows(drows, func(r pgx.CollectableRow) (Dashboard, error) { return scan(r) })
	if err != nil {
		return nil, nil, err
	}
	for _, d := range list {
		dashes[d.UID] = d
	}
	wantDash := map[string]bool{}
	var saveDash []provisionedDashboard
	for i, d := range dashboards {
		p, name, err := m.provisionedInput(ctx, d)
		if name == "" {
			name = fmt.Sprintf("dashboard %d", i+1)
		}
		if err != nil {
			refuse("dashboard", name, err.Error())
			continue
		}
		uid := p.in.UID
		if wantDash[uid] {
			refuse("dashboard", name, "the bundle names the uid "+uid+" twice")
			continue
		}
		wantDash[uid] = true
		folder, ok := ids[d.Folder]
		if !ok {
			refuse("dashboard", name, "there is no folder with the uid "+quoteOrNone(d.Folder)+"; a provisioned dashboard needs one")
			continue
		}
		p.folder = folder
		if err := allowedFor(u.Role, p.in.Widgets, nil); err != nil {
			refuse("dashboard", name, err.Error())
			continue
		}
		if err := m.servedFor(p.in.Widgets, nil); err != nil {
			refuse("dashboard", name, err.Error())
			continue
		}
		if err := m.checkLibraryRefs(ctx, p.in.Widgets); err != nil {
			refuse("dashboard", name, err.Error())
			continue
		}
		old, exists := dashes[uid]
		if !exists {
			var taken bool
			if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dashboards WHERE uid=$1)`, uid).Scan(&taken); err != nil {
				return nil, nil, err
			}
			if taken {
				refuse("dashboard", name, "a dashboard with the uid "+uid+" exists and is not from this source")
				continue
			}
			note("dashboard", name, "create")
			saveDash = append(saveDash, p)
			continue
		}
		was := Input{Name: old.Name, Description: old.Description, Look: old.Look, Widgets: old.Widgets, Layouts: old.Layouts, Locked: old.Locked,
			Compact: &old.Compact, Columns: old.Columns, Time: old.Time, Variables: old.Variables, Annotations: old.Annotations, Links: old.Links,
			Tags: old.Tags, KeepColours: &old.KeepColours}
		if old.FolderID == folder && sameJSON(snapshotOf(was), snapshotOf(p.in)) {
			note("dashboard", name, "unchanged")
			continue
		}
		p.id, p.version = old.ID, old.Version
		note("dashboard", name, "update")
		saveDash = append(saveDash, p)
	}

	// What the bundle dropped. A folder goes only when nothing else is in it.
	var dropDash, dropFolders []string
	for _, d := range list {
		if !wantDash[d.UID] {
			dropDash = append(dropDash, d.ID)
			note("dashboard", d.Name, "delete")
		}
	}
	var gone []Folder
	for _, f := range have {
		if _, keep := want[f.UID]; f.ProvisionedFrom == source && !keep {
			gone = append(gone, f)
		}
	}
	// The deepest first.
	slices.SortStableFunc(gone, func(a, b Folder) int { return depth(b.UID) - depth(a.UID) })
	for _, f := range gone {
		dropFolders = append(dropFolders, f.ID)
	}
	for _, f := range gone {
		var used bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dashboards WHERE folder_id::text=$1 AND provisioned_from IS DISTINCT FROM $2)
 OR EXISTS(SELECT 1 FROM dashboard_folders WHERE parent_id::text=$1 AND id::text<>ALL($3)) OR EXISTS(SELECT 1 FROM dashboard_library_panels WHERE folder_id::text=$1)`, f.ID, source, dropFolders).Scan(&used); err != nil {
			return nil, nil, err
		}
		if used {
			refuse("folder", f.Title, "dropped from the bundle, but it holds dashboards, folders or library panels from elsewhere; move them first")
			continue
		}
		note("folder", f.Title, "delete")
	}
	if dry || bad {
		return changes, ids, nil
	}

	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	// Organization dashboards are written one bundle at a time, so their
	// link names stay unique.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.dashboards.provision'))`); err != nil {
		return nil, nil, err
	}
	for _, p := range save {
		var parent *string
		if p.ParentID != "" {
			parent = &p.ParentID
		}
		if _, err := tx.Exec(ctx, `INSERT INTO dashboard_folders(id,uid,parent_id,title,owner_kind,provisioned_from) VALUES($1,$2,$3,$4,'organization',$5)
 ON CONFLICT(id) DO UPDATE SET parent_id=EXCLUDED.parent_id,title=EXCLUDED.title,version=dashboard_folders.version+1,updated_at=now()`, p.ID, p.want.UID, parent, p.want.Title, source); err != nil {
			if uniqueViolation(err) {
				return append(changes, bundle.Change{Kind: "folder", Name: p.want.Title, Action: "error", Error: "another folder has this title there"}), ids, nil
			}
			return nil, nil, err
		}
		if p.want.Permissions == nil {
			continue
		}
		if _, err := tx.Exec(ctx, `DELETE FROM dashboard_folder_permissions WHERE folder_id::text=$1`, p.ID); err != nil {
			return nil, nil, err
		}
		for _, x := range p.perms {
			if _, err := tx.Exec(ctx, `INSERT INTO dashboard_folder_permissions(folder_id,principal_kind,principal_id,level,created_by) VALUES($1,$2,$3,$4,$5)`,
				p.ID, x.PrincipalKind, x.PrincipalID, x.Level, nullUUID(u.ID)); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, p := range saveDash {
		if err := m.writeProvisioned(ctx, tx, u, source, p); err != nil {
			return nil, nil, err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM dashboards WHERE id::text=ANY($1) AND provisioned_from=$2`, dropDash, source); err != nil {
		return nil, nil, err
	}
	for _, id := range dropFolders {
		if _, err := tx.Exec(ctx, `DELETE FROM dashboard_folders WHERE id::text=$1 AND provisioned_from=$2`, id, source); err != nil {
			return nil, nil, err
		}
	}
	return changes, ids, tx.Commit(ctx)
}

func (m *Module) writeProvisioned(ctx context.Context, tx pgx.Tx, u platform.User, source string, p provisionedDashboard) error {
	in := p.in
	var slug string
	base := slugify(in.Name)
	for i := 1; ; i++ {
		if slug = base; i > 1 {
			slug = fmt.Sprintf("%s-%d", base, i)
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dashboards WHERE owner_kind='organization' AND slug=$1 AND id::text<>$2)`, slug, p.id).Scan(&taken); err != nil {
			return err
		}
		if !taken {
			break
		}
	}
	version := 1
	in.Message = "Provisioned from " + truncate(source, 200)
	if p.id == "" {
		p.id = platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO dashboards(id,owner_kind,name,slug,description,look,widgets,layouts,locked,compact,uid,folder_id,columns,time,variables,annotations,links,tags,keep_colours,provenance,provisioned_from,created_by)
 VALUES($1,'organization',$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,(SELECT id FROM users WHERE id::text=$21))`,
			p.id, in.Name, slug, in.Description, in.Look, in.Widgets, in.Layouts, in.Locked, *in.Compact, in.UID, p.folder, in.Columns, in.Time, in.Variables,
			in.Annotations, in.Links, in.Tags, *in.KeepColours, p.provenance, source, u.ID); err != nil {
			return err
		}
	} else if err := tx.QueryRow(ctx, `UPDATE dashboards SET name=$2,slug=$3,description=$4,look=$5,widgets=$6,layouts=$7,locked=$8,compact=$9,folder_id=$10,columns=$11,
 time=$12,variables=$13,annotations=$14,links=$15,tags=$16,keep_colours=$17,provenance=$18,version=version+1,updated_at=now() WHERE id=$1 RETURNING version`,
		p.id, in.Name, slug, in.Description, in.Look, in.Widgets, in.Layouts, in.Locked, *in.Compact, p.folder, in.Columns, in.Time, in.Variables,
		in.Annotations, in.Links, in.Tags, *in.KeepColours, p.provenance).Scan(&version); err != nil {
		return err
	}
	return writeVersion(ctx, tx, p.id, version, in, u.ID)
}

// provisionedInput reads a bundle's dashboard. The name is returned with an
// error too, when it is known.
func (m *Module) provisionedInput(ctx context.Context, d bundle.Dashboard) (provisionedDashboard, string, error) {
	var p provisionedDashboard
	raw := []byte(d.Dashboard)
	var text string
	if json.Unmarshal(raw, &text) == nil {
		raw = []byte(text)
	}
	if emptyJSON(raw) {
		return p, d.UID, fmt.Errorf("there is no dashboard: give its JSON")
	}
	switch d.Format {
	case "", "wemanageit":
		// The API's answer for a dashboard holds more than can be set, such
		// as its ID: that is left out.
		if err := json.Unmarshal(raw, &p.in); err != nil {
			return p, d.UID, fmt.Errorf("this is not a dashboard's JSON: %v", err)
		}
		p.in.FolderID, p.in.Template, p.in.From = nil, "", ""
	case "grafana":
		plan, dash, err := m.convertGrafana(ctx, raw, d.Inputs, nil, d.KeepColours)
		if err != nil {
			return p, d.UID, err
		}
		p.in = dash
		if len(plan.Missing) > 0 {
			return p, dash.Name, fmt.Errorf("inputs: choose a data source for %s", strings.Join(plan.Missing, ", "))
		}
		p.provenance, _ = json.Marshal(map[string]any{"source": "grafana", "uid": plan.UID, "schemaVersion": plan.SchemaVersion,
			"importedAt": time.Now().UTC().Format(time.RFC3339), "report": plan.Result.Report})
	default:
		return p, d.UID, fmt.Errorf("format must be wemanageit or grafana")
	}
	if d.UID != "" {
		p.in.UID = d.UID
	}
	if p.in.UID == "" {
		return p, p.in.Name, fmt.Errorf("a provisioned dashboard needs a uid")
	}
	return p, p.in.Name, validate(&p.in)
}

// namedPermissions finds the groups and users a bundle names.
func (m *Module) namedPermissions(ctx context.Context, list []bundle.Permission) ([]FolderPermission, error) {
	if len(list) > maxFolderPermissions {
		return nil, fmt.Errorf("a folder has up to %d permissions", maxFolderPermissions)
	}
	var groups bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('iam_groups') IS NOT NULL`).Scan(&groups); err != nil {
		return nil, err
	}
	out := []FolderPermission{}
	for _, p := range list {
		x := FolderPermission{PrincipalKind: "group", Name: p.Group, Level: p.Level}
		q := `SELECT id::text FROM iam_groups WHERE lower(name)=lower($1) OR id::text=$1 ORDER BY name=$1 DESC LIMIT 1`
		switch {
		case (p.Group == "") == (p.User == ""):
			return nil, fmt.Errorf("permissions: name a group or a user")
		case levelOf(p.Level) == levelNone:
			return nil, fmt.Errorf("permissions: level is view, edit or admin")
		case p.User != "":
			x.PrincipalKind, x.Name = "user", p.User
			q = `SELECT id::text FROM users WHERE lower(username)=lower($1) OR id::text=$1 LIMIT 1`
		case !groups:
			return nil, fmt.Errorf("permissions: there are no groups")
		}
		if err := m.DB.QueryRow(ctx, q, x.Name).Scan(&x.PrincipalID); err != nil {
			return nil, fmt.Errorf("permissions: there is no %s named %s", x.PrincipalKind, x.Name)
		}
		if slices.ContainsFunc(out, func(o FolderPermission) bool {
			return o.PrincipalKind == x.PrincipalKind && o.PrincipalID == x.PrincipalID
		}) {
			return nil, fmt.Errorf("permissions: %s is listed twice", x.Name)
		}
		out = append(out, x)
	}
	return out, nil
}

func samePermissions(a, b []FolderPermission) bool {
	key := func(l []FolderPermission) string {
		out := []string{}
		for _, p := range l {
			out = append(out, p.PrincipalKind+":"+p.PrincipalID+":"+p.Level)
		}
		slices.Sort(out)
		return strings.Join(out, "\n")
	}
	return key(a) == key(b)
}

// sameJSON compares two values as JSON, whatever order and spacing their
// raw parts came in.
func sameJSON(a, b any) bool {
	plain := func(v any) []byte {
		raw, _ := json.Marshal(v)
		var x any
		_ = json.Unmarshal(raw, &x)
		out, _ := json.Marshal(x)
		return out
	}
	return bytes.Equal(plain(a), plain(b))
}

func quoteOrNone(s string) string {
	if s == "" {
		return `""`
	}
	return s
}
