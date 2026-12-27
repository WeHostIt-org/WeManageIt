package work

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// This file holds who may read one comment (a limit narrows an internal
// comment to a group or to people with a right in the project), and issue
// templates.

// schemaV27 adds comment limits and issue templates.
const schemaV27 = `
ALTER TABLE work_comments ADD COLUMN IF NOT EXISTS limit_kind text NOT NULL DEFAULT '' CHECK(limit_kind IN ('','group','permission')),
 ADD COLUMN IF NOT EXISTS limit_id text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS limit_name text NOT NULL DEFAULT '';
ALTER TABLE work_comments DROP CONSTRAINT IF EXISTS work_comments_limit_internal;
ALTER TABLE work_comments ADD CONSTRAINT work_comments_limit_internal CHECK(limit_kind='' OR visibility='internal');
CREATE TABLE IF NOT EXISTS work_issue_templates(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 type_id uuid REFERENCES work_issue_types(id) ON DELETE RESTRICT,
 content jsonb NOT NULL,
 archived boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS work_issue_templates_name ON work_issue_templates(project_id,lower(name));
INSERT INTO module_migrations VALUES('work',27) ON CONFLICT DO NOTHING;`

// schemaV33 ties files pasted into a comment to it. A draft is such a file
// before its comment is posted: only the person who added it sees it.
const schemaV33 = `
ALTER TABLE work_attachments ADD COLUMN IF NOT EXISTS comment_id uuid REFERENCES work_comments(id) ON DELETE RESTRICT,
 ADD COLUMN IF NOT EXISTS draft boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('work',33) ON CONFLICT DO NOTHING;`

// indexesV33 makes a person's marks and preferences theirs in each tenant.
// It runs once the tables have their tenant_id.
const indexesV33 = `
ALTER TABLE work_preferences DROP CONSTRAINT IF EXISTS work_preferences_pkey;
ALTER TABLE work_preferences ADD PRIMARY KEY(tenant_id,user_id);
ALTER TABLE work_marks DROP CONSTRAINT IF EXISTS work_marks_pkey;
ALTER TABLE work_marks ADD PRIMARY KEY(tenant_id,user_id,kind,item_id);`

// indexesV34 finds the drafts a person has waiting, and those too old.
const indexesV34 = `
CREATE INDEX IF NOT EXISTS work_attachments_drafts ON work_attachments(tenant_id,created_by) WHERE draft AND deleted_at IS NULL;
INSERT INTO module_migrations VALUES('work',34) ON CONFLICT DO NOTHING;`

// CommentLimit narrows who reads an internal comment: the members of a
// group, or the people with a right in the project (edit or administer).
// An empty kind is no limit.
type CommentLimit struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// limitRights are the project rights a comment may be limited to.
var limitRights = []CommentLimit{
	{Kind: "permission", ID: "edit", Name: "People Who May Edit Issues"},
	{Kind: "permission", ID: "administer", Name: "Project Administrators"},
}

// hears is the SQL condition for the comments, under the alias c, a person
// with the rights can may read. It takes four arguments from $n on: whether
// they are an administrator, their ID, their rights and their groups. The
// author, the project's lead and administrators read every comment.
const hears = `($4::boolean OR c.limit_kind='' OR c.author_id=$5 OR (c.limit_kind='permission' AND c.limit_id=ANY($6::text[])) OR (c.limit_kind='group' AND c.limit_id=ANY($7::text[]))
 OR EXISTS(SELECT 1 FROM work_issues li JOIN work_projects lp ON lp.id=li.project_id AND lp.tenant_id=li.tenant_id WHERE li.id=c.issue_id AND li.tenant_id=c.tenant_id AND lp.lead_id<>'' AND lp.lead_id=$5))`

func hearsArgs(v Viewer, can Can) []any {
	groups := make([]string, 0, len(v.Groups))
	for g := range v.Groups {
		groups = append(groups, g)
	}
	return []any{v.Admin, v.UserID, can.List(), groups}
}

// hearing keeps the notices of the people who may read a comment.
func (m *Module) hearing(ctx context.Context, issueID, commentID string, notices []Notice) []Notice {
	return slices.DeleteFunc(notices, func(n Notice) bool {
		u, ok := m.principal(ctx, n.UserID)
		if !ok {
			return true
		}
		v := m.viewerOf(ctx, u)
		_, _, can, err := m.issue(ctx, v, issueID)
		if err != nil {
			return true
		}
		list, err := m.comments(ctx, v, can, issueID, commentID)
		return err != nil || len(list) == 0
	})
}

// commentLimits are the limits a person may choose: groups they are in
// (every group for an administrator) and rights they hold.
func (m *Module) commentLimits(ctx context.Context, v Viewer, can Can) ([]CommentLimit, error) {
	groups := make([]string, 0, len(v.Groups))
	for g := range v.Groups {
		groups = append(groups, g)
	}
	rows, err := m.DB.Query(ctx, `SELECT 'group',id::text,name FROM iam_groups WHERE tenant_id=$1 AND ($2::boolean OR id::text=ANY($3)) ORDER BY lower(name) LIMIT 500`, tenantOf(ctx), v.Admin, groups)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CommentLimit])
	if err != nil {
		return nil, err
	}
	out := []CommentLimit{}
	for _, l := range limitRights {
		if can[l.ID] {
			out = append(out, l)
		}
	}
	return append(out, list...), nil
}

// checkLimit checks a limit someone sets on a comment and names it. Nobody
// limits a comment to people they are not one of.
func (m *Module) checkLimit(ctx context.Context, v Viewer, can Can, visibility string, l *CommentLimit) (CommentLimit, error) {
	if l == nil || l.Kind == "" {
		return CommentLimit{}, nil
	}
	if visibility != "internal" {
		return CommentLimit{}, refuse(400, "Only an internal comment can be limited to a group or role")
	}
	list, err := m.commentLimits(ctx, v, can)
	if err != nil {
		return CommentLimit{}, err
	}
	if i := slices.IndexFunc(list, func(x CommentLimit) bool { return x.Kind == l.Kind && x.ID == l.ID }); i >= 0 {
		return list[i], nil
	}
	return CommentLimit{}, refuse(400, "Limit the comment to a group you are in or a right you hold here")
}

func (m *Module) listCommentLimits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	_, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	list, err := m.commentLimits(ctx, v, can)
	if err != nil {
		fail(w, err, "Comment limits")
		return
	}
	platform.JSON(w, 200, list)
}

// Issue templates.

// TemplateContent is what a template puts in a new issue. Fields are custom
// field values by field ID; creating the issue checks them.
type TemplateContent struct {
	Summary     string         `json:"summary"`
	Description string         `json:"description"`
	Priority    string         `json:"priority"`
	Labels      []string       `json:"labels"`
	Fields      map[string]any `json:"fields"`
}

// IssueTemplate starts a new issue of a project. An empty typeId offers it
// for every type.
type IssueTemplate struct {
	ID        string          `json:"id"`
	ProjectID string          `json:"projectId"`
	Name      string          `json:"name"`
	TypeID    string          `json:"typeId"`
	Content   TemplateContent `json:"content"`
	Archived  bool            `json:"archived"`
	Version   int             `json:"version"`
}

// IssueTemplateInput creates or changes a template.
type IssueTemplateInput struct {
	Name     string          `json:"name"`
	TypeID   string          `json:"typeId"`
	Content  TemplateContent `json:"content"`
	Archived bool            `json:"archived"`
	Version  int             `json:"version"`
}

const maxTemplates = 100

func (m *Module) templates(ctx context.Context, projectID string) ([]IssueTemplate, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,project_id::text,name,COALESCE(type_id::text,''),content,archived,version FROM work_issue_templates
 WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY lower(name)`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (IssueTemplate, error) {
		var x IssueTemplate
		var raw []byte
		if err := row.Scan(&x.ID, &x.ProjectID, &x.Name, &x.TypeID, &raw, &x.Archived, &x.Version); err != nil {
			return x, err
		}
		return x, json.Unmarshal(raw, &x.Content)
	})
	if list == nil {
		list = []IssueTemplate{}
	}
	return list, err
}

// listTemplates answers a project's templates to anyone who may browse it.
func (m *Module) listTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	list, err := m.templates(ctx, p.ID)
	if err != nil {
		fail(w, err, "Issue templates")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) templateInput(ctx context.Context, p projectRow, in IssueTemplateInput) (IssueTemplateInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.TypeID != "" && !slices.Contains(p.IssueTypeIDs, in.TypeID) {
		return in, refuse(400, "typeId is not an issue type of this project")
	}
	c := &in.Content
	if c.Summary, err = line(c.Summary, 255, "Summary"); err != nil {
		return in, err
	}
	if c.Description, err = clean(c.Description, 65536, "Description"); err != nil {
		return in, err
	}
	if c.Priority != "" {
		if err := m.checkPriority(ctx, c.Priority); err != nil {
			return in, err
		}
	}
	if len(c.Labels) > 20 {
		return in, refuse(400, "A template sets at most 20 labels")
	}
	for i := range c.Labels {
		if c.Labels[i], err = line(c.Labels[i], 60, "Label"); err != nil {
			return in, err
		}
	}
	if c.Labels == nil {
		c.Labels = []string{}
	}
	if c.Fields == nil {
		c.Fields = map[string]any{}
	}
	ids := make([]string, 0, len(c.Fields))
	for id := range c.Fields {
		ids = append(ids, id)
	}
	if len(ids) > 0 {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM work_field_defs WHERE tenant_id=$1 AND id::text=ANY($2)`, tenantOf(ctx), ids).Scan(&n); err != nil {
			return in, err
		}
		if n != len(ids) {
			return in, refuse(400, "fields names a field that does not exist")
		}
		if raw, err := json.Marshal(c.Fields); err != nil || len(raw) > 32768 {
			return in, refuse(400, "The template's field values are too large")
		}
	}
	return in, nil
}

func (m *Module) createTemplate(w http.ResponseWriter, r *http.Request) {
	p, can, err := m.project(r.Context(), m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators manage issue templates")
		return
	}
	m.saveTemplate(w, r, p, "")
}

func (m *Module) updateTemplate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, err := m.owning(r, "work_issue_templates", id, "administer")
	if err != nil {
		fail(w, err, "Issue template")
		return
	}
	m.saveTemplate(w, r, p, id)
}

func (m *Module) saveTemplate(w http.ResponseWriter, r *http.Request, p projectRow, id string) {
	ctx := r.Context()
	var in IssueTemplateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := m.templateInput(ctx, p, in)
	if err != nil {
		fail(w, err, "Issue template")
		return
	}
	t := tenantOf(ctx)
	raw, _ := json.Marshal(in.Content)
	status, action := 200, "work.template.update"
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			// The project's row is locked, so the list stays bounded.
			var n int
			if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM work_issue_templates x WHERE x.tenant_id=$1 AND x.project_id=p.id) FROM work_projects p WHERE p.tenant_id=$1 AND p.id::text=$2 FOR UPDATE`, t, p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= maxTemplates {
				return refuse(409, "A project has at most 100 issue templates")
			}
			id, status, action = platform.ID(), 201, "work.template.create"
			if _, err := tx.Exec(ctx, `INSERT INTO work_issue_templates(tenant_id,id,project_id,name,type_id,content,archived) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7)`,
				t, id, p.ID, in.Name, in.TypeID, raw, in.Archived); err != nil {
				if isUnique(err) {
					return refuse(409, "The project has an issue template with that name")
				}
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_issue_templates SET name=$4,type_id=NULLIF($5,'')::uuid,content=$6,archived=$7,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$3`,
				t, id, in.Version, in.Name, in.TypeID, raw, in.Archived)
			if isUnique(err) {
				return refuse(409, "The project has an issue template with that name")
			}
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(409, "Someone changed this issue template; reload it and try again")
			}
		}
		return platform.AuditTx(ctx, tx, r, action, p.Key+"/"+in.Name, "success", nil, map[string]any{"id": id, "archived": in.Archived})
	})
	if err != nil {
		fail(w, err, "Issue template")
		return
	}
	list, err := m.templates(ctx, p.ID)
	if err != nil {
		fail(w, err, "Issue template")
		return
	}
	i := slices.IndexFunc(list, func(x IssueTemplate) bool { return x.ID == id })
	if i < 0 {
		fail(w, errNotFound, "Issue template")
		return
	}
	platform.JSON(w, status, list[i])
}
