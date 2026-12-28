package work

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// This file is shared schemes: the rights, notifications, workflows and
// screens of one project, kept under a name and applied to many projects at
// once. Applying writes them through each project's own settings, as the
// person applying; a project's settings can still be changed afterwards.

// schemaV32 adds schemes and which project uses which, and lets an import
// read a site through its API.
const schemaV32 = `
CREATE TABLE IF NOT EXISTS work_schemes(
 id uuid PRIMARY KEY,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 parts jsonb NOT NULL DEFAULT '{}',
 revision integer NOT NULL DEFAULT 1,
 archived boolean NOT NULL DEFAULT false,
 updated_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS work_scheme_uses(
 project_id uuid PRIMARY KEY REFERENCES work_projects(id) ON DELETE RESTRICT,
 scheme_id uuid NOT NULL REFERENCES work_schemes(id) ON DELETE RESTRICT,
 revision integer NOT NULL,
 applied_by_name text NOT NULL DEFAULT '',
 applied_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS work_scheme_uses_scheme ON work_scheme_uses(scheme_id);
ALTER TABLE work_import_jobs DROP CONSTRAINT IF EXISTS work_import_jobs_source_check;
ALTER TABLE work_import_jobs ADD CONSTRAINT work_import_jobs_source_check CHECK(source IN ('gitlab','jira','jira_csv','jira_json','jira_xml','trello','linear_csv','github_json'));
INSERT INTO module_migrations VALUES('work',32) ON CONFLICT DO NOTHING;`

// Scheme bounds, and the parts a scheme may hold.
const (
	maxSchemes             = 50
	maxSchemeProjects      = 50
	schemeAppliesPerMinute = 10
)

var schemeParts = []string{"rights", "notifications", "workflows", "screens"}

// SchemeParts are the settings a scheme holds; a part left out is not
// changed where the scheme is applied.
type SchemeParts struct {
	Rights        []Rule                `json:"rights,omitempty"`
	Notifications NotifyRules           `json:"notifications,omitempty"`
	NoticeTexts   map[string]NoticeText `json:"noticeTexts,omitempty"`
	Workflows     *ProjectWorkflows     `json:"workflows,omitempty"`
	Screens       []ScreenInput         `json:"screens,omitempty"`
	// Included names the parts, since one may be empty on purpose.
	Included []string `json:"included"`
}

// SchemeUse is a project a scheme was applied to. Behind says the scheme
// changed since.
type SchemeUse struct {
	ProjectID  string    `json:"projectId"`
	ProjectKey string    `json:"projectKey"`
	Name       string    `json:"name"`
	Behind     bool      `json:"behind"`
	AppliedBy  string    `json:"appliedBy"`
	AppliedAt  time.Time `json:"appliedAt"`
}

// Scheme is a named set of project settings.
type Scheme struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Parts       SchemeParts `json:"parts"`
	Revision    int         `json:"revision"`
	Archived    bool        `json:"archived"`
	UpdatedBy   string      `json:"updatedBy"`
	UpdatedAt   time.Time   `json:"updatedAt"`
	Uses        []SchemeUse `json:"uses"`
}

// SchemeInput creates or changes a scheme. FromProject takes the chosen
// parts from a project's settings; empty keeps the ones it has.
type SchemeInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	FromProject string   `json:"fromProject"`
	Include     []string `json:"include"`
	Archived    bool     `json:"archived"`
	Revision    int      `json:"revision"`
}

// SchemeApplyInput applies a scheme to projects; confirm says their
// settings may be replaced.
type SchemeApplyInput struct {
	Projects []string `json:"projects"`
	Confirm  bool     `json:"confirm"`
}

// SchemeApplied is what applying did to one project.
type SchemeApplied struct {
	ProjectKey string   `json:"projectKey"`
	Name       string   `json:"name"`
	Done       bool     `json:"done"`
	Problems   []string `json:"problems"`
}

func (m *Module) schemes(ctx context.Context, id string) ([]Scheme, error) {
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,parts,revision,archived,updated_by_name,updated_at FROM work_schemes WHERE tenant_id=$1 AND ($2='' OR id::text=$2) ORDER BY archived,lower(name),id`, t, id)
	if err != nil {
		return nil, err
	}
	out := []Scheme{}
	for rows.Next() {
		s := Scheme{Uses: []SchemeUse{}}
		var raw []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &raw, &s.Revision, &s.Archived, &s.UpdatedBy, &s.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(raw, &s.Parts)
		if s.Parts.Included == nil {
			s.Parts.Included = []string{}
		}
		out = append(out, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = m.DB.Query(ctx, `SELECT u.scheme_id::text,p.id::text,p.key,p.name,u.revision<s.revision,u.applied_by_name,u.applied_at FROM work_scheme_uses u
 JOIN work_schemes s ON s.tenant_id=u.tenant_id AND s.id=u.scheme_id JOIN work_projects p ON p.tenant_id=u.tenant_id AND p.id=u.project_id
 WHERE u.tenant_id=$1 AND ($2='' OR u.scheme_id::text=$2) ORDER BY lower(p.name),p.id`, t, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sid string
		var u SchemeUse
		if err := rows.Scan(&sid, &u.ProjectID, &u.ProjectKey, &u.Name, &u.Behind, &u.AppliedBy, &u.AppliedAt); err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(out, func(s Scheme) bool { return s.ID == sid }); i >= 0 {
			out[i].Uses = append(out[i].Uses, u)
		}
	}
	return out, rows.Err()
}

// schemeAdmin lets instance administrators through only: a scheme shows and
// sets who may do what in projects.
func (m *Module) schemeAdmin(w http.ResponseWriter, r *http.Request) (Viewer, bool) {
	v := m.viewer(r)
	if !v.Admin {
		platform.Error(w, 403, "Only administrators use shared schemes")
		return v, false
	}
	return v, true
}

func (m *Module) listSchemes(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.schemeAdmin(w, r); !ok {
		return
	}
	list, err := m.schemes(r.Context(), "")
	if err != nil {
		fail(w, err, "Schemes")
		return
	}
	platform.JSON(w, 200, list)
}

// captureScheme reads the chosen parts of a project's settings.
func (m *Module) captureScheme(ctx context.Context, r *http.Request, v Viewer, ref string, include []string) (SchemeParts, error) {
	parts := SchemeParts{Included: []string{}}
	p, can, err := m.project(ctx, v, ref)
	if err != nil {
		return parts, err
	}
	if !can["administer"] {
		return parts, refuse(403, "Only project administrators copy its settings")
	}
	for _, x := range schemeParts {
		if slices.Contains(include, x) {
			parts.Included = append(parts.Included, x)
		}
	}
	if len(parts.Included) == 0 || len(parts.Included) != len(unique(include)) {
		return parts, refuse(400, "Choose what the scheme holds: rights, notifications, workflows and screens")
	}
	for _, x := range parts.Included {
		switch x {
		case "rights":
			parts.Rights = p.rules
		case "notifications":
			parts.Notifications = m.notifyRules(ctx, p.ID)
			var raw []byte
			if err := m.DB.QueryRow(ctx, `SELECT notice_texts FROM work_projects WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), p.ID).Scan(&raw); err != nil {
				return parts, err
			}
			_ = json.Unmarshal(raw, &parts.NoticeTexts)
		case "workflows":
			wf, err := m.projectWorkflows(ctx, p.ID)
			if err != nil {
				return parts, err
			}
			for _, a := range append([]WorkflowAssignment{{WorkflowID: wf.Default}}, wf.Types...) {
				if x, err := m.workflow(ctx, a.WorkflowID); err == nil && x.OwnerID != "" {
					return parts, refuse(409, "The project uses a workflow of its own, "+x.Name+", which other projects cannot; leave out the workflows")
				}
			}
			// Whether a project moves freely is its own choice.
			wf.Free = nil
			parts.Workflows = &wf
		case "screens":
			if parts.Screens, err = m.ownScreens(ctx, p.ID); err != nil {
				return parts, err
			}
			fields, err := m.fields(ctx)
			if err != nil {
				return parts, err
			}
			// Other projects lack the fields this one owns.
			for i := range parts.Screens {
				parts.Screens[i].Fields = slices.DeleteFunc(parts.Screens[i].Fields, func(x string) bool {
					return slices.ContainsFunc(fields, func(f Field) bool { return f.OwnerID != "" && x == "cf:"+f.ID })
				})
			}
		}
	}
	return parts, nil
}

// ownScreens lists the screens set for one project.
func (m *Module) ownScreens(ctx context.Context, projectID string) ([]ScreenInput, error) {
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(type_id::text,''),kind,fields FROM work_screens WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY kind,type_id NULLS FIRST`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScreenInput
	for rows.Next() {
		var s ScreenInput
		if err := rows.Scan(&s.TypeID, &s.Kind, &s.Fields); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) saveScheme(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, ok := m.schemeAdmin(w, r)
	if !ok {
		return
	}
	var in SchemeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err == nil {
		in.Description, err = clean(in.Description, 500, "Description")
	}
	if err != nil {
		fail(w, err, "Scheme")
		return
	}
	if in.Name == "" {
		platform.Error(w, 400, "Name is required")
		return
	}
	id := r.PathValue("id")
	if id != "" && !uuidPattern.MatchString(id) {
		fail(w, errNotFound, "Scheme")
		return
	}
	if id == "" && in.FromProject == "" {
		platform.Error(w, 400, "Choose the project the scheme is taken from")
		return
	}
	var parts any
	if in.FromProject != "" {
		got, err := m.captureScheme(ctx, r, v, in.FromProject, in.Include)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		raw, _ := json.Marshal(got)
		parts = raw
	}
	status, action := 200, "work.scheme.update"
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if id == "" {
			id, status, action = platform.ID(), 201, "work.scheme.create"
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('work-schemes:'||$1::bigint::text,0))`, t); err != nil {
				return err
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_schemes WHERE tenant_id=$1 AND NOT archived`, t).Scan(&n); err != nil {
				return err
			}
			if n >= maxSchemes {
				return refuse(409, "At most "+strconv.Itoa(maxSchemes)+" schemes; archive one first")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO work_schemes(tenant_id,id,name,description,parts,updated_by_name) VALUES($1,$2,$3,$4,$5,$6)`, t, id, in.Name, in.Description, parts, v.Name); err != nil {
				return err
			}
		} else {
			// Only new settings make the projects using it fall behind.
			tag, err := tx.Exec(ctx, `UPDATE work_schemes SET name=$3,description=$4,archived=$5,parts=COALESCE($6::jsonb,parts),revision=revision+CASE WHEN $6::jsonb IS NULL THEN 0 ELSE 1 END,updated_by_name=$7,updated_at=now()
 WHERE tenant_id=$1 AND id::text=$2 AND revision=$8`, t, id, in.Name, in.Description, in.Archived, parts, v.Name, in.Revision)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				var there bool
				_ = tx.QueryRow(ctx, `SELECT true FROM work_schemes WHERE tenant_id=$1 AND id::text=$2`, t, id).Scan(&there)
				if !there {
					return errNotFound
				}
				return refuse(409, "Someone changed this scheme; reload it and try again")
			}
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", nil, map[string]any{"name": in.Name, "fromProject": in.FromProject, "include": in.Include, "archived": in.Archived})
	})
	if err != nil {
		fail(w, err, "Scheme")
		return
	}
	list, err := m.schemes(ctx, id)
	if err != nil || len(list) != 1 {
		fail(w, errNotFound, "Scheme")
		return
	}
	platform.JSON(w, status, list[0])
}

// schemePut writes one setting of a project through its API, and answers
// what was wrong.
func (m *Module) schemePut(ctx context.Context, r *http.Request, path string, body any) string {
	code, raw, err := m.callJSON(ctx, r, "PUT", path, body)
	if err != nil {
		return "it could not be saved"
	}
	if code == 200 {
		return ""
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return nonEmpty(Cut(e.Error, 300), "it was refused")
}

// applyScheme writes a scheme to projects, one after another: each project
// takes all it can, and says what it could not.
func (m *Module) applyScheme(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, ok := m.schemeAdmin(w, r)
	if !ok {
		return
	}
	var in SchemeApplyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Projects = unique(in.Projects)
	if len(in.Projects) == 0 || len(in.Projects) > maxSchemeProjects {
		platform.Error(w, 400, "Choose 1 to "+strconv.Itoa(maxSchemeProjects)+" projects")
		return
	}
	if !in.Confirm {
		platform.Error(w, 400, "Confirm replacing these settings of the projects")
		return
	}
	if m.API == nil {
		platform.Error(w, 503, "Schemes cannot be applied here")
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		fail(w, errNotFound, "Scheme")
		return
	}
	list, err := m.schemes(ctx, id)
	if err != nil || len(list) != 1 {
		fail(w, errNotFound, "Scheme")
		return
	}
	s := list[0]
	if s.Archived {
		platform.Error(w, 409, "The scheme is archived; restore it first")
		return
	}
	if err := m.allow(ctx, v.UserID, "scheme-apply", schemeAppliesPerMinute); err != nil {
		fail(w, err, "Scheme")
		return
	}
	out := []SchemeApplied{}
	for _, ref := range in.Projects {
		p, can, err := m.project(ctx, v, ref)
		if err != nil {
			out = append(out, SchemeApplied{ProjectKey: Cut(ref, 40), Problems: []string{"There is no such project"}})
			continue
		}
		x := SchemeApplied{ProjectKey: p.Key, Name: p.Name, Problems: []string{}}
		problem := func(what, why string) {
			if why != "" {
				x.Problems = append(x.Problems, what+": "+why)
			}
		}
		switch {
		case !can["administer"]:
			problem("Project", "you may not administer it")
		case p.ArchivedAt != nil:
			problem("Project", "it is archived")
		default:
			m.applyTo(ctx, r, p, s.Parts, problem)
		}
		x.Done = len(x.Problems) == 0
		if x.Done {
			if _, err := m.DB.Exec(ctx, `INSERT INTO work_scheme_uses(tenant_id,project_id,scheme_id,revision,applied_by_name) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(project_id) DO UPDATE SET scheme_id=EXCLUDED.scheme_id,revision=EXCLUDED.revision,applied_by_name=EXCLUDED.applied_by_name,applied_at=now()`, tenantOf(ctx), p.ID, s.ID, s.Revision, v.Name); err != nil {
				fail(w, err, "Scheme")
				return
			}
		}
		_ = platform.AuditTx(ctx, m.DB, r, "work.scheme.apply", p.Key, map[bool]string{true: "success", false: "failure"}[x.Done], nil, map[string]any{"scheme": s.ID, "name": s.Name, "problems": x.Problems})
		out = append(out, x)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) applyTo(ctx context.Context, r *http.Request, p projectRow, parts SchemeParts, problem func(what, why string)) {
	base := "/api/work/projects/" + p.ID
	for _, x := range parts.Included {
		switch x {
		case "workflows":
			wf := ProjectWorkflows{Default: parts.Workflows.Default, Types: []WorkflowAssignment{}}
			for _, a := range parts.Workflows.Types {
				// Types the project does not use are left out.
				if slices.Contains(p.IssueTypeIDs, a.TypeID) {
					wf.Types = append(wf.Types, a)
				}
			}
			problem("Workflows", m.schemePut(ctx, r, base+"/workflows", wf))
		case "notifications":
			problem("Notifications", m.schemePut(ctx, r, base+"/notifications", map[string]any{"rules": parts.Notifications}))
			texts := parts.NoticeTexts
			if texts == nil {
				texts = map[string]NoticeText{}
			}
			problem("Wording", m.schemePut(ctx, r, base+"/notice-texts", NoticeTexts{Texts: texts, Kinds: []string{}}))
		case "screens":
			have, err := m.ownScreens(ctx, p.ID)
			if err != nil {
				problem("Screens", "they could not be read")
				continue
			}
			want := slices.Clone(parts.Screens)
			for _, s := range have {
				// A screen the scheme does not have goes back to the shared one.
				if !slices.ContainsFunc(want, func(y ScreenInput) bool { return y.Kind == s.Kind && y.TypeID == s.TypeID }) {
					want = append(want, ScreenInput{Kind: s.Kind, TypeID: s.TypeID, Fields: []string{}})
				}
			}
			for _, s := range want {
				s.ProjectID = p.ID
				if why := m.schemePut(ctx, r, "/api/work/screens", s); why != "" {
					problem("Screens", why)
					break
				}
			}
		case "rights":
			rules := parts.Rights
			if rules == nil {
				rules = []Rule{}
			}
			problem("Rights", m.schemePut(ctx, r, base+"/rules", RulesInput{Rules: rules, Fingerprint: fingerprint(p.rules)}))
		}
	}
}
