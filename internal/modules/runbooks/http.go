package runbooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
)

// Workspace access: viewers read Runbooks and their runs, operators start
// runs and do steps, developers edit and publish (workspaces.ItemLevel).
const (
	levelRead  = 1
	levelRun   = 2
	levelWrite = 3
)

func (m *Module) level(ctx context.Context, u platform.User, id string) int {
	if inTenant(ctx) {
		// A tenant has no workspaces: Viewers read, Operators and up write
		// and run.
		if u.Role == "operator" {
			return levelWrite
		}
		return levelRead
	}
	l, _ := workspaces.ItemLevel(ctx, m.DB, u, "runbook", id)
	return l
}

// inTenant reports work inside a tenant (docs/RUNBOOKS.md, "Inside a
// Tenant"): Runbooks there are written guides with checks and inputs.
// What reads the platform's modules (Actions, Procedures, Flows, approvals,
// shared values, Servers, folders) does not exist.
func inTenant(ctx context.Context) bool { return tenant.Of(ctx) != tenant.Platform }

// tenantWorkspace stands for the workspace of a tenant's Runbooks, so names
// are unique in each tenant.
func tenantWorkspace(id tenant.ID) string {
	return fmt.Sprintf("00000000-0000-4000-9000-%012x", int64(id))
}

func can(level int) []string {
	out := []string{}
	if level >= levelRun {
		out = append(out, "run")
	}
	if level >= levelWrite {
		out = append(out, "edit")
	}
	return out
}

const columns = `r.id::text,r.workspace_id::text,r.folder_id::text,r.name,r.description,COALESCE(u.username,''),r.published_version,r.draft,r.draft_by,r.draft_at,r.version,r.updated_at,r.deleted_at,
 (SELECT definition FROM runbook_versions v WHERE v.runbook_id=r.id AND v.version=r.published_version)`

const from = ` FROM runbooks r LEFT JOIN users u ON u.id=r.owner_id`

func scanRunbook(row pgx.Row) (Runbook, error) {
	var b Runbook
	var draft, published []byte
	err := row.Scan(&b.ID, &b.WorkspaceID, &b.FolderID, &b.Name, &b.Description, &b.Owner, &b.Published, &draft, &b.DraftBy, &b.DraftAt, &b.Version, &b.UpdatedAt, &b.DeletedAt, &published)
	if err != nil {
		return b, err
	}
	if len(draft) > 0 {
		b.Draft = &Definition{}
		_ = json.Unmarshal(draft, b.Draft)
	}
	if len(published) > 0 {
		b.Definition = &Definition{}
		_ = json.Unmarshal(published, b.Definition)
	}
	b.Links, b.Can = []Link{}, []string{}
	return b, nil
}

// load reads a Runbook the caller may read at least at level, or answers.
func (m *Module) load(w http.ResponseWriter, r *http.Request, id string, need int) (Runbook, bool) {
	ctx := r.Context()
	b, err := scanRunbook(m.DB.QueryRow(ctx, `SELECT `+columns+from+` WHERE r.id::text=$1`, id))
	level := 0
	if err == nil {
		level = m.level(ctx, platform.CurrentUser(r), b.ID)
	}
	if err != nil || level < levelRead {
		platform.Error(w, 404, "Runbook not found")
		return b, false
	}
	if level < need {
		if need >= levelWrite {
			platform.Error(w, 403, "You need the developer role in this Runbook's workspace to change it")
		} else {
			platform.Error(w, 403, "You need the operator role in this Runbook's workspace to run it")
		}
		return b, false
	}
	b.Can = can(level)
	b.Links, _ = m.links(ctx, b.ID)
	m.summaries(ctx, []*Runbook{&b})
	return b, true
}

func (m *Module) links(ctx context.Context, id string) ([]Link, error) {
	if inTenant(ctx) {
		return []Link{}, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT l.kind,l.ref,COALESCE(CASE l.kind WHEN 'environment' THEN (SELECT name FROM environments WHERE id::text=l.ref)
 WHEN 'stack' THEN (SELECT s.name || ' · ' || e.name FROM stacks s JOIN environments e ON e.id=s.environment_id WHERE s.id::text=l.ref)
 WHEN 'alerter' THEN (SELECT name FROM alerters WHERE id::text=l.ref) END,'')
 FROM runbook_links l WHERE l.runbook_id::text=$1 ORDER BY l.kind,l.ref`, id)
	if err != nil {
		return []Link{}, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		if err = rows.Scan(&l.Kind, &l.Ref, &l.Name); err != nil {
			return out, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// summaries adds each Runbook's last run and open run count.
func (m *Module) summaries(ctx context.Context, list []*Runbook) {
	for _, b := range list {
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM runbook_runs WHERE runbook_id::text=$1 AND state='running' AND NOT test`, b.ID).Scan(&b.OpenRuns)
		runs, err := m.runInfos(ctx, `WHERE r.runbook_id::text=$1 AND NOT r.test ORDER BY r.started_at DESC LIMIT 1`, b.ID)
		if err == nil && len(runs) == 1 {
			b.LastRun = &runs[0]
		}
	}
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	q := r.URL.Query()
	where := ` WHERE ($1='' OR r.workspace_id::text=$1) AND (r.deleted_at IS NOT NULL)=$2
 AND ($3='admin' OR EXISTS(SELECT 1 FROM workspace_members wm WHERE wm.workspace_id=r.workspace_id AND wm.user_id::text=$4))`
	args := []any{q.Get("workspace"), q.Get("deleted") == "true", u.Role, u.ID}
	if inTenant(ctx) {
		where, args = ` WHERE r.tenant_id=$1 AND (r.deleted_at IS NOT NULL)=$2`, []any{int64(tenant.Of(ctx)), args[1]}
	}
	rows, err := m.DB.Query(ctx, `SELECT `+columns+from+where+` ORDER BY lower(r.name)`, args...)
	if err != nil {
		platform.Error(w, 500, "Could not list Runbooks")
		return
	}
	all := []Runbook{}
	for rows.Next() {
		b, err := scanRunbook(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not list Runbooks")
			return
		}
		all = append(all, b)
	}
	rows.Close()
	out := []*Runbook{}
	for i := range all {
		b := &all[i]
		level := m.level(ctx, u, b.ID)
		if level < levelRead {
			continue
		}
		b.Can = can(level)
		b.Links, _ = m.links(ctx, b.ID)
		// Lists carry no definitions; the Runbook's own read does.
		steps := 0
		if b.Definition != nil {
			steps = len(b.Definition.Steps)
		}
		b.Definition, b.Draft = &Definition{Steps: make([]Step, 0, steps)}, nil
		out = append(out, b)
	}
	m.place(ctx, out)
	m.summaries(ctx, out)
	platform.JSON(w, 200, out)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if b, ok := m.load(w, r, r.PathValue("id"), levelRead); ok {
		platform.JSON(w, 200, b)
	}
}

func (m *Module) checkInput(ctx context.Context, in *Input) error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Name == "" || len(in.Name) > 80 || len(in.Description) > 1000 {
		return errors.New("Use a name up to 80 characters and a description up to 1000 characters")
	}
	if in.Draft != nil {
		return m.validate(ctx, in.Draft)
	}
	return nil
}

// validate checks a definition, and inside a tenant that its steps work
// there.
func (m *Module) validate(ctx context.Context, d *Definition) error {
	if err := d.Validate(m.Compile); err != nil || !inTenant(ctx) {
		return err
	}
	for i, s := range d.Steps {
		if s.Runs() || s.Kind == Approval {
			return fmt.Errorf("Step %d: Runbooks in a tenant have instructions, checks and inputs only", i+1)
		}
		if slices.ContainsFunc(s.Fields, func(f Field) bool { return f.Type == "secret" }) {
			return fmt.Errorf("Step %d: inputs in a tenant take text, numbers and choices", i+1)
		}
	}
	return nil
}

func uniqueName(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return httpError{409, "A Runbook with that name is already in this workspace"}
	}
	return err
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if inTenant(ctx) {
		if m.level(ctx, u, "") < levelWrite {
			platform.Error(w, 403, "Operators, Admins and Owners write Runbooks")
			return
		}
		in.WorkspaceID, in.FolderID = tenantWorkspace(tenant.Of(ctx)), nil
	} else {
		if in.WorkspaceID == "" {
			in.WorkspaceID = workspaces.DefaultID
		}
		if !workspaces.Exists(ctx, m.DB, in.WorkspaceID) {
			platform.Error(w, 400, "Unknown workspace")
			return
		}
		if !workspaces.RequireDeveloper(w, r, m.DB, in.WorkspaceID) {
			return
		}
	}
	if in.Draft == nil {
		in.Draft = &Definition{Steps: []Step{{ID: "step-1", Kind: Instruction, Title: "First step"}}}
	}
	if err := m.checkInput(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Area != "" && (inTenant(ctx) || !pluginkit.ValidArea(in.Area)) {
		platform.Error(w, 400, "area must be a workspace's ID, such as infrastructure")
		return
	}
	id := platform.ID()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO runbooks(id,workspace_id,folder_id,name,description,owner_id,draft,draft_by,draft_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,now())`,
			id, in.WorkspaceID, in.FolderID, in.Name, in.Description, u.ID, in.Draft, u.Username); err != nil {
			return uniqueName(err)
		}
		if in.Area != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO runbook_links(runbook_id,kind,ref) VALUES($1,'workspace',$2)`, id, in.Area); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "runbook.create", id, "success", nil, in)
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	if b, ok := m.load(w, r, id, levelRead); ok {
		platform.JSON(w, 201, b)
	}
}

// save changes the name, description, folder and draft. A draft of null
// keeps the current draft.
func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, ok := m.load(w, r, r.PathValue("id"), levelWrite)
	if !ok {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if b.DeletedAt != nil {
		platform.Error(w, 409, "Restore this Runbook before changing it")
		return
	}
	if err := m.checkInput(ctx, &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if inTenant(ctx) {
		in.FolderID = nil
	}
	u := platform.CurrentUser(r)
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE runbooks SET name=$3,description=$4,folder_id=$5,draft=COALESCE($6,draft),draft_by=CASE WHEN $6::jsonb IS NULL THEN draft_by ELSE $7 END,
 draft_at=CASE WHEN $6::jsonb IS NULL THEN draft_at ELSE now() END,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$2`,
			b.ID, in.Version, in.Name, in.Description, in.FolderID, in.Draft, u.Username)
		if err != nil {
			return uniqueName(err)
		}
		if tag.RowsAffected() == 0 {
			return httpError{409, "This Runbook changed since you loaded it"}
		}
		return platform.AuditTx(ctx, tx, r, "runbook.save", b.ID, "success", map[string]any{"name": b.Name, "version": b.Version}, map[string]any{"name": in.Name, "draft": in.Draft != nil})
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	m.get(w, r)
}

func (m *Module) discard(w http.ResponseWriter, r *http.Request) {
	m.change(w, r, "runbook.draft.discard", `UPDATE runbooks SET draft=NULL,draft_by='',draft_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$2 AND deleted_at IS NULL`)
}

func (m *Module) trash(w http.ResponseWriter, r *http.Request) {
	m.change(w, r, "runbook.trash", `UPDATE runbooks SET deleted_at=now(),deleted_by=$3,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$2 AND deleted_at IS NULL`)
}

func (m *Module) restore(w http.ResponseWriter, r *http.Request) {
	m.change(w, r, "runbook.restore", `UPDATE runbooks SET deleted_at=NULL,deleted_by='',version=version+1,updated_at=now() WHERE id::text=$1 AND version=$2 AND deleted_at IS NOT NULL`)
}

// change applies a versioned update ($1 id, $2 version, $3 the actor).
func (m *Module) change(w http.ResponseWriter, r *http.Request, action, query string) {
	ctx := r.Context()
	b, ok := m.load(w, r, r.PathValue("id"), levelWrite)
	if !ok {
		return
	}
	var in VersionRef
	if !platform.Decode(w, r, &in) {
		return
	}
	args := []any{b.ID, in.Version}
	if strings.Contains(query, "$3") {
		args = append(args, platform.CurrentUser(r).Username)
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, query, args...)
		if err != nil {
			return uniqueName(err)
		}
		if tag.RowsAffected() == 0 {
			return httpError{409, "This Runbook changed since you loaded it"}
		}
		return platform.AuditTx(ctx, tx, r, action, b.ID, "success", nil, map[string]any{"name": b.Name})
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	m.get(w, r)
}

func (m *Module) publish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, ok := m.load(w, r, r.PathValue("id"), levelWrite)
	if !ok {
		return
	}
	var in PublishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.ChangeNote = strings.TrimSpace(in.ChangeNote)
	if len(in.ChangeNote) > 1000 {
		platform.Error(w, 400, "Keep the change note under 1000 characters")
		return
	}
	if b.DeletedAt != nil || b.Draft == nil {
		platform.Error(w, 409, "There is no draft to publish")
		return
	}
	if err := m.validate(ctx, b.Draft); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	next := b.Published + 1
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE runbooks SET published_version=$3,draft=NULL,draft_by='',draft_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$2`, b.ID, in.Version, next)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{409, "This Runbook changed since you loaded it"}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO runbook_versions(runbook_id,version,definition,change_note,published_by) VALUES($1,$2,$3,$4,$5)`, b.ID, next, b.Draft, in.ChangeNote, u.Username); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "runbook.publish", b.ID, "success", nil, map[string]any{"name": b.Name, "version": next, "changeNote": in.ChangeNote})
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	m.get(w, r)
}

func (m *Module) versions(w http.ResponseWriter, r *http.Request) {
	b, ok := m.load(w, r, r.PathValue("id"), levelRead)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,change_note,published_by,published_at FROM runbook_versions WHERE runbook_id::text=$1 ORDER BY version DESC`, b.ID)
	if err != nil {
		platform.Error(w, 500, "Could not list versions")
		return
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		var v Version
		if err = rows.Scan(&v.Version, &v.ChangeNote, &v.PublishedBy, &v.PublishedAt); err != nil {
			platform.Error(w, 500, "Could not list versions")
			return
		}
		out = append(out, v)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) version(w http.ResponseWriter, r *http.Request) {
	b, ok := m.load(w, r, r.PathValue("id"), levelRead)
	if !ok {
		return
	}
	n, _ := strconv.Atoi(r.PathValue("version"))
	var v Version
	var raw []byte
	err := m.DB.QueryRow(r.Context(), `SELECT version,change_note,published_by,published_at,definition FROM runbook_versions WHERE runbook_id::text=$1 AND version=$2`, b.ID, n).
		Scan(&v.Version, &v.ChangeNote, &v.PublishedBy, &v.PublishedAt, &raw)
	if err != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	v.Definition = &Definition{}
	_ = json.Unmarshal(raw, v.Definition)
	platform.JSON(w, 200, v)
}

func (m *Module) saveLinks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, ok := m.load(w, r, r.PathValue("id"), levelWrite)
	if !ok {
		return
	}
	var in LinkList
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Links) > maxLinks {
		platform.Error(w, 400, "At most 50 links")
		return
	}
	u := platform.CurrentUser(r)
	seen := map[[2]string]bool{}
	links := []Link{}
	for i := 0; i < len(in.Links); i++ {
		l := in.Links[i]
		l.Ref = strings.TrimSpace(l.Ref)
		if !slices.Contains(linkKinds, l.Kind) || l.Ref == "" || len(l.Ref) > 200 {
			platform.Error(w, 400, "Each link is an environment, stack, asset, tag, alert-type, alerter or workspace with a reference")
			return
		}
		if types := alerts.CurrentTypes("", []string{l.Ref}); l.Kind == "alert-type" && len(types) > 1 {
			for _, t := range types {
				in.Links = append(in.Links, Link{Kind: l.Kind, Ref: t})
			}
			continue
		}
		switch l.Kind {
		case "environment", "stack":
			if !uuidRe.MatchString(l.Ref) || (m.CanRead != nil && !m.CanRead(ctx, u.ID, map[string]string{"environment": "server", "stack": "stack"}[l.Kind], l.Ref)) {
				platform.Error(w, 400, "Link only Servers and Stacks you can read")
				return
			}
		case "workspace":
			if !pluginkit.ValidArea(l.Ref) {
				platform.Error(w, 400, "A workspace link takes a workspace's ID, such as infrastructure")
				return
			}
		case "asset", "alerter":
			if !uuidRe.MatchString(l.Ref) {
				platform.Error(w, 400, "Asset and Alerter links take an ID")
				return
			}
		}
		key := [2]string{l.Kind, l.Ref}
		if !seen[key] {
			seen[key] = true
			links = append(links, Link{Kind: l.Kind, Ref: l.Ref})
		}
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM runbook_links WHERE runbook_id::text=$1`, b.ID); err != nil {
			return err
		}
		for _, l := range links {
			if _, err := tx.Exec(ctx, `INSERT INTO runbook_links(runbook_id,kind,ref) VALUES($1,$2,$3)`, b.ID, l.Kind, l.Ref); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE runbooks SET updated_at=now() WHERE id::text=$1`, b.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "runbook.links.save", b.ID, "success", b.Links, links)
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	m.get(w, r)
}
