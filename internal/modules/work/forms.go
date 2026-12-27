package work

// Forms (docs/WORK.md, Forms): a project asks for issues with a form of its
// own fields. People who may create issues in the project fill it in under
// its Forms tab. A project administrator can also give one form a public
// link, off until then, for people without an account.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// schemaV40 adds a project's forms, and names the form an issue came from.
const schemaV40 = `
CREATE TABLE IF NOT EXISTS work_forms(
 id uuid PRIMARY KEY,
 project_id uuid NOT NULL REFERENCES work_projects(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=2000),
 type_id uuid NOT NULL,
 summary_label text NOT NULL DEFAULT '',
 fields jsonb NOT NULL DEFAULT '[]',
 thanks text NOT NULL DEFAULT '' CHECK(length(thanks)<=500),
 is_open boolean NOT NULL DEFAULT true,
 contact text NOT NULL DEFAULT 'optional' CHECK(contact IN ('none','optional','required')),
 public_key text NOT NULL DEFAULT '',
 public_by text NOT NULL DEFAULT '',
 public_by_name text NOT NULL DEFAULT '',
 public_at timestamptz,
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX IF NOT EXISTS work_forms_project ON work_forms(project_id);
CREATE UNIQUE INDEX IF NOT EXISTS work_forms_key ON work_forms(public_key) WHERE public_key<>'';
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS form_id uuid;
CREATE INDEX IF NOT EXISTS work_issues_form ON work_issues(form_id) WHERE form_id IS NOT NULL;
INSERT INTO module_migrations VALUES('work',40) ON CONFLICT DO NOTHING;`

const (
	maxForms = 100
	// Answers a minute: each person's in WeManageIt, each public form's in
	// all, and each address's over every public form.
	formAnswersPerMinute    = 20
	publicAnswersPerMinute  = 30
	publicAnswersPerAddress = 5
	publicReadsPerAddress   = 60
	publicAnswerLimit       = 256 << 10
)

// formParts are the issue's own fields a form can ask, by the ID its fields
// name them with. The summary is always asked, first.
var formParts = []Field{
	{ID: "description", Name: "Description", Type: "longtext"},
	{ID: "priority", Name: "Priority", Type: "select"},
	{ID: "dueDate", Name: "Due Date", Type: "date"},
	{ID: "components", Name: "Components", Type: "multiselect"},
}

// Form is a form of a project.
type Form struct {
	ID          string `json:"id"`
	ProjectID   string `json:"projectId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// TypeID is the issue type each answer opens.
	TypeID string `json:"typeId"`
	// SummaryLabel is what the form asks for the issue's summary; empty is
	// Summary.
	SummaryLabel string `json:"summaryLabel"`
	// Fields are the other questions, in order: a custom field by its ID, or
	// description, priority, dueDate or components.
	Fields []RequestField `json:"fields"`
	// Thanks is what a person reads after sending the form.
	Thanks string `json:"thanks"`
	// Open says the form takes answers.
	Open bool `json:"open"`
	// Contact says whether the public form asks who is answering: none,
	// optional or required.
	Contact string `json:"contact"`
	// PublicLink is the address of the public form, for those who manage
	// forms; empty when it has none. Public says that it has one.
	PublicLink string `json:"publicLink,omitempty"`
	Public     bool   `json:"public"`
	// PublicBy turned the public link on: its answers need this person's
	// right to create issues in the project.
	PublicBy string     `json:"publicBy,omitempty"`
	PublicAt *time.Time `json:"publicAt,omitempty"`
	// Answers counts the issues you may see that the form opened.
	Answers   int       `json:"answers"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Asks are the fields as a person filling the form in sees them.
	Asks []PortalField `json:"asks"`
}

// FormInput creates or changes a form.
type FormInput struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	TypeID       string         `json:"typeId"`
	SummaryLabel string         `json:"summaryLabel"`
	Fields       []RequestField `json:"fields"`
	Thanks       string         `json:"thanks"`
	Open         bool           `json:"open"`
	Contact      string         `json:"contact"`
	// Version is the version read, when changing a form.
	Version int `json:"version"`
}

// FormLinkInput turns a form's public link on or off. Turning on one that is
// on makes a new address; the old one stops working.
type FormLinkInput struct {
	On bool `json:"on"`
}

// FormAnswer is a filled-in form.
type FormAnswer struct {
	Summary string                     `json:"summary"`
	Fields  map[string]json.RawMessage `json:"fields"`
	// Name and Email say who answers a public form.
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	// Website is a field people do not see on the public form; an answer
	// that fills it in is thrown away.
	Website string `json:"website,omitempty"`
}

// FormSent is what became of an answer.
type FormSent struct {
	Thanks string `json:"thanks"`
	// Key is the new issue's, for people in WeManageIt.
	Key string `json:"key,omitempty"`
}

// PublicForm is a form as its public page shows it: nothing of the project
// but the questions.
type PublicForm struct {
	Name         string        `json:"name"`
	Description  string        `json:"description"`
	SummaryLabel string        `json:"summaryLabel"`
	Contact      string        `json:"contact"`
	Asks         []PortalField `json:"asks"`
}

const formColumns = `f.id::text,f.project_id::text,f.name,f.description,f.type_id::text,f.summary_label,f.fields,f.thanks,f.is_open,f.contact,f.public_key,f.public_by_name,f.public_at,f.version,f.updated_at`

func scanForm(row pgx.Row) (Form, error) {
	var f Form
	var raw []byte
	var key string
	if err := row.Scan(&f.ID, &f.ProjectID, &f.Name, &f.Description, &f.TypeID, &f.SummaryLabel, &raw, &f.Thanks, &f.Open, &f.Contact, &key, &f.PublicBy, &f.PublicAt, &f.Version, &f.UpdatedAt); err != nil {
		return f, err
	}
	f.Fields, f.Asks = []RequestField{}, []PortalField{}
	if key != "" {
		f.Public, f.PublicLink = true, "/public/forms/"+key
	}
	return f, json.Unmarshal(raw, &f.Fields)
}

// formFields are the fields a form of a project can ask, by ID: custom
// fields, and the issue's own.
func (m *Module) formFields(ctx context.Context, projectID string) (map[string]Field, error) {
	out := map[string]Field{}
	custom, err := m.fields(ctx)
	if err != nil {
		return nil, err
	}
	for _, f := range custom {
		// Assets are chosen by the people of the project, not named to others.
		if f.Type != "asset" {
			out[f.ID] = f
		}
	}
	for _, f := range formParts {
		switch f.ID {
		case "priority":
			c, err := m.choices(ctx)
			if err != nil {
				return nil, err
			}
			for _, p := range c.Priorities {
				f.Options = append(f.Options, Option{ID: p.ID, Value: p.Name, Disabled: p.Archived})
			}
		case "components":
			rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM work_components WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY lower(name) LIMIT 200`, tenantOf(ctx), projectID)
			if err != nil {
				return nil, err
			}
			if f.Options, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Option, error) {
				var o Option
				return o, row.Scan(&o.ID, &o.Value)
			}); err != nil {
				return nil, err
			}
		}
		out[f.ID] = f
	}
	return out, nil
}

// listForms lists a project's forms: every one for its administrators, and
// those that take answers for the people who may create issues.
func (m *Module) listForms(w http.ResponseWriter, r *http.Request) {
	ctx, v := r.Context(), m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+formColumns+` FROM work_forms f WHERE f.tenant_id=$1 AND f.project_id::text=$2 ORDER BY lower(f.name),f.id`, tenantOf(ctx), p.ID)
	if err != nil {
		fail(w, err, "Forms")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Form, error) { return scanForm(row) })
	if err != nil {
		fail(w, err, "Forms")
		return
	}
	byID, err := m.formFields(ctx, p.ID)
	if err != nil {
		fail(w, err, "Forms")
		return
	}
	counts := map[string]int{}
	rows, err = m.DB.Query(ctx, `SELECT i.form_id::text,count(*) FROM work_issues i WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.form_id IS NOT NULL AND i.deleted_at IS NULL AND `+v.sees("i")+` GROUP BY 1`, tenantOf(ctx), p.ID)
	if err != nil {
		fail(w, err, "Forms")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			fail(w, err, "Forms")
			return
		}
		counts[id] = n
	}
	if err := rows.Err(); err != nil {
		fail(w, err, "Forms")
		return
	}
	out := []Form{}
	for _, f := range list {
		if !can["forms"] {
			if !f.Open || !can["create"] {
				continue
			}
			f.PublicLink = ""
		}
		f.Answers, f.Asks = counts[f.ID], askedFields(f.Fields, byID)
		out = append(out, f)
	}
	platform.JSON(w, 200, out)
}

// form reads a form of a project.
func (m *Module) form(ctx context.Context, q querier, projectID, id string) (Form, error) {
	if !uuidPattern.MatchString(id) {
		return Form{}, errNotFound
	}
	return scanForm(q.QueryRow(ctx, `SELECT `+formColumns+` FROM work_forms f WHERE f.tenant_id=$1 AND f.project_id::text=$2 AND f.id::text=$3`, tenantOf(ctx), projectID, id))
}

// answerForm sends a form after a change.
func (m *Module) answerForm(w http.ResponseWriter, r *http.Request, code int, projectID, id string) {
	f, err := m.form(r.Context(), m.DB, projectID, id)
	if err != nil {
		fail(w, err, "Form")
		return
	}
	byID, err := m.formFields(r.Context(), projectID)
	if err != nil {
		fail(w, err, "Form")
		return
	}
	f.Asks = askedFields(f.Fields, byID)
	platform.JSON(w, code, f)
}

// formProject finds the project whose forms the caller may change.
func (m *Module) formProject(w http.ResponseWriter, r *http.Request) (projectRow, bool) {
	p, can, err := m.project(r.Context(), m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return p, false
	}
	if !can["forms"] {
		platform.Error(w, 403, "You may not manage forms in this project")
		return p, false
	}
	return p, true
}

func (m *Module) checkForm(ctx context.Context, r *http.Request, p projectRow, in FormInput) (FormInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name the form")
	}
	if in.Description, err = clean(in.Description, 2000, "Description"); err != nil {
		return in, err
	}
	if in.SummaryLabel, err = line(in.SummaryLabel, 120, "Summary question"); err != nil {
		return in, err
	}
	if in.Thanks, err = clean(in.Thanks, 500, "Thanks"); err != nil {
		return in, err
	}
	if in.Contact == "" {
		in.Contact = "optional"
	}
	if !slices.Contains([]string{"none", "optional", "required"}, in.Contact) {
		return in, refuse(400, "contact is none, optional or required")
	}
	ty, err := m.checkType(ctx, p, in.TypeID)
	if err != nil {
		return in, err
	}
	if ty.Level < 0 {
		return in, refuse(400, "A form opens issues that need no parent; choose another issue type")
	}
	if len(in.Fields) > 40 {
		return in, refuse(400, "A form asks at most 40 fields")
	}
	byID, err := m.formFields(ctx, p.ID)
	if err != nil {
		return in, err
	}
	in.Fields, err = m.checkFormFields(ctx, r, p.ID, in.TypeID, in.Fields, byID, nil, "of the issue type, once; assets are not asked")
	return in, err
}

func (m *Module) createForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, ok := m.formProject(w, r)
	if !ok {
		return
	}
	var in FormInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := m.checkForm(ctx, r, p, in)
	if err != nil {
		fail(w, err, "Form")
		return
	}
	id, t := platform.ID(), tenantOf(ctx)
	raw, _ := json.Marshal(in.Fields)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_forms WHERE tenant_id=$1 AND project_id::text=$2`, t, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxForms {
			return refuse(409, "A project holds at most "+strconv.Itoa(maxForms)+" forms")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_forms(tenant_id,id,project_id,name,description,type_id,summary_label,fields,thanks,is_open,contact,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			t, id, p.ID, in.Name, in.Description, in.TypeID, in.SummaryLabel, raw, in.Thanks, in.Open, in.Contact, m.viewer(r).UserID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.form.create", p.Key+"/"+in.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Form")
		return
	}
	m.answerForm(w, r, 201, p.ID, id)
}

func (m *Module) updateForm(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	p, ok := m.formProject(w, r)
	if !ok {
		return
	}
	var in FormInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := m.checkForm(ctx, r, p, in)
	if err != nil {
		fail(w, err, "Form")
		return
	}
	raw, _ := json.Marshal(in.Fields)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_forms SET name=$4,description=$5,type_id=$6,summary_label=$7,fields=$8,thanks=$9,is_open=$10,contact=$11,version=version+1,updated_at=now()
 WHERE tenant_id=$1 AND project_id::text=$2 AND id::text=$3 AND version=$12`, tenantOf(ctx), p.ID, id, in.Name, in.Description, in.TypeID, in.SummaryLabel, raw, in.Thanks, in.Open, in.Contact, in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if _, err := m.form(ctx, tx, p.ID, id); err != nil {
				return err
			}
			return refuse(409, "The form changed meanwhile; open it again")
		}
		return platform.AuditTx(ctx, tx, r, "work.form.update", p.Key+"/"+in.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Form")
		return
	}
	m.answerForm(w, r, 200, p.ID, id)
}

// deleteForm removes a form; the issues it opened stay.
func (m *Module) deleteForm(w http.ResponseWriter, r *http.Request) {
	ctx, t := r.Context(), tenantOf(r.Context())
	p, ok := m.formProject(w, r)
	if !ok {
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		f, err := m.form(ctx, tx, p.ID, r.PathValue("id"))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET form_id=NULL WHERE tenant_id=$1 AND form_id::text=$2`, t, f.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_forms WHERE tenant_id=$1 AND id::text=$2`, t, f.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.form.delete", p.Key+"/"+f.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Form")
		return
	}
	w.WriteHeader(204)
}

// linkForm turns a form's public link on, with a new address, or off.
func (m *Module) linkForm(w http.ResponseWriter, r *http.Request) {
	ctx, v := r.Context(), m.viewer(r)
	p, ok := m.formProject(w, r)
	if !ok {
		return
	}
	var in FormLinkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	key, action, by, name := "", "work.form.unpublish", "", ""
	if in.On {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			fail(w, err, "Form")
			return
		}
		key, action, by, name = base64.RawURLEncoding.EncodeToString(b), "work.form.publish", v.UserID, v.Name
		if _, ok := m.publicActor(ctx, by, p.ID); !ok {
			platform.Error(w, 403, "A public form creates issues in your name, and you may not create issues in this project")
			return
		}
	}
	f, err := m.form(ctx, m.DB, p.ID, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Form")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_forms SET public_key=$3,public_by=$4,public_by_name=$5,public_at=CASE WHEN $3='' THEN NULL ELSE now() END,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`,
			tenantOf(ctx), f.ID, key, by, name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, p.Key+"/"+f.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Form")
		return
	}
	m.answerForm(w, r, 200, p.ID, f.ID)
}

// submitForm opens an issue from a form, as the person who filled it in.
func (m *Module) submitForm(w http.ResponseWriter, r *http.Request) {
	ctx, v := r.Context(), m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["create"] {
		platform.Error(w, 403, "You may not create issues in this project")
		return
	}
	f, err := m.form(ctx, m.DB, p.ID, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Form")
		return
	}
	var in FormAnswer
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.allow(ctx, v.UserID, "form", formAnswersPerMinute); err != nil {
		fail(w, err, "Form")
		return
	}
	key, err := m.takeForm(ctx, r, v, p, f, in, nil)
	if err != nil {
		fail(w, err, "Form")
		return
	}
	platform.JSON(w, 201, FormSent{Thanks: f.Thanks, Key: key})
}

// takeForm opens the issue an answer asks for. from is who answered a public
// form; nil when it is the caller.
func (m *Module) takeForm(ctx context.Context, r *http.Request, v Viewer, p projectRow, f Form, in FormAnswer, from *Viewer) (string, error) {
	if !f.Open {
		return "", refuse(409, "This form no longer takes answers")
	}
	ty, err := m.checkType(ctx, p, f.TypeID)
	if err != nil {
		return "", refuse(409, "This form's issue type is no longer in use; its project's administrators can choose another")
	}
	c := checked{typeID: ty.ID, typeName: ty.Name, level: ty.Level, priority: m.usualPriority(ctx), portal: from != nil, reporter: from,
		labels: []string{}, components: []string{}, fixVersions: []string{}, affectedVersions: []string{}}
	if c.summary, err = line(in.Summary, 255, "Summary"); err != nil {
		return "", err
	}
	if c.summary == "" {
		label := f.SummaryLabel
		if label == "" {
			label = "Summary"
		}
		return "", refuse(400, label+" is required")
	}
	byID, err := m.formFields(ctx, p.ID)
	if err != nil {
		return "", err
	}
	values, err := takeAnswers(f.Fields, byID, in.Fields)
	if err != nil {
		return "", err
	}
	for _, part := range formParts {
		s := values[part.ID]
		delete(values, part.ID)
		if s == nil {
			continue
		}
		switch part.ID {
		case "description":
			err = json.Unmarshal(s.value, &c.description)
		case "priority":
			err = json.Unmarshal(s.value, &c.priority)
		case "dueDate":
			var d string
			err = json.Unmarshal(s.value, &d)
			c.dueDate = &d
		case "components":
			err = json.Unmarshal(s.value, &c.components)
		}
		if err != nil {
			return "", err
		}
	}
	if from != nil {
		who := "Sent with the public form " + f.Name
		if in.Name != "" {
			who += " by " + in.Name
		}
		if in.Email != "" {
			who += " <" + in.Email + ">"
		}
		c.description = strings.TrimSpace(c.description + "\n\n" + plainMarkdown(who))
	}
	_, key, err := m.insertIssue(ctx, r, v, p, c, values, func(tx pgx.Tx, id string) error {
		_, err := tx.Exec(ctx, `UPDATE work_issues SET form_id=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id, f.ID)
		return err
	})
	return key, err
}

// plainMarkdown writes text so that Markdown shows it as it is.
func plainMarkdown(s string) string {
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune("\\`*_{}[]<>()#+!|~@", c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// ---- The public form ----

// addressLimits count what each address asks of the public forms, in memory
// alone: strangers' addresses are not stored.
type addressLimits struct {
	mu     sync.Mutex
	minute int64
	counts map[string]int
}

func (l *addressLimits) allow(key string, now time.Time, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if minute := now.Unix() / 60; minute != l.minute || l.counts == nil {
		l.minute, l.counts = minute, map[string]int{}
	}
	// Far more addresses in a minute than people fill forms in from.
	if _, known := l.counts[key]; !known && len(l.counts) >= 20000 {
		return false
	}
	l.counts[key]++
	return l.counts[key] <= max
}

// registerPublicForms adds the public form's API. Its page is FormPage.
func (m *Module) registerPublicForms(mux *http.ServeMux) {
	mux.HandleFunc("GET /public/api/forms/{key}", m.publicForm)
	mux.HandleFunc("POST /public/api/forms/{key}", m.publicAnswer)
}

// publicActor is who a public form's issues are created as, while they are
// active and may still create issues in the project.
func (m *Module) publicActor(ctx context.Context, userID, projectID string) (platform.User, bool) {
	u, ok := m.principal(ctx, userID)
	if !ok {
		return u, false
	}
	_, can, err := m.project(ctx, m.viewerOf(ctx, u), projectID)
	return u, err == nil && can["create"]
}

// openForm finds a public form by its key. Any reason it does not open is
// the same bare 404.
func (m *Module) openForm(ctx context.Context, key string) (context.Context, projectRow, Form, platform.User, bool) {
	var p projectRow
	var f Form
	var u platform.User
	if len(key) < 20 || len(key) > 64 {
		return ctx, p, f, u, false
	}
	var t int64
	var projectID, id, by string
	// The form's own row says which tenant it is in, whatever the address.
	if m.DB.QueryRow(tenant.With(ctx, tenant.Platform), `SELECT tenant_id,project_id::text,id::text,public_by FROM work_forms WHERE public_key=$1 AND is_open`, key).Scan(&t, &projectID, &id, &by) != nil {
		return ctx, p, f, u, false
	}
	ctx = tenant.With(ctx, tenant.ID(t))
	u, ok := m.publicActor(ctx, by, projectID)
	if !ok {
		return ctx, p, f, u, false
	}
	ctx = platform.WithUser(ctx, u)
	p, _, err := m.project(ctx, m.viewerOf(ctx, u), projectID)
	if err != nil || p.ArchivedAt != nil {
		return ctx, p, f, u, false
	}
	f, err = m.form(ctx, m.DB, projectID, id)
	return ctx, p, f, u, err == nil
}

// anonymous drops what a visitor's browser says about who they are: a public
// form is the same for everyone. It keeps the address, for the limits.
func anonymous(w http.ResponseWriter, r *http.Request) string {
	addr := platform.ClientIP(r)
	r.Header.Del("Cookie")
	r.Header.Del("Authorization")
	r.Header.Del("X-Api-Key")
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	return addr
}

func busy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	platform.Error(w, 429, "Too many requests; wait a minute and try again")
}

func (m *Module) publicForm(w http.ResponseWriter, r *http.Request) {
	if !m.addresses.allow("read "+anonymous(w, r), m.now(), publicReadsPerAddress) {
		busy(w)
		return
	}
	ctx, p, f, _, ok := m.openForm(r.Context(), r.PathValue("key"))
	if !ok {
		platform.Error(w, 404, "This form is not open")
		return
	}
	byID, err := m.formFields(ctx, p.ID)
	if err != nil {
		fail(w, err, "Form")
		return
	}
	platform.JSON(w, 200, PublicForm{Name: f.Name, Description: f.Description, SummaryLabel: f.SummaryLabel, Contact: f.Contact, Asks: askedFields(f.Fields, byID)})
}

func (m *Module) publicAnswer(w http.ResponseWriter, r *http.Request) {
	addr := anonymous(w, r)
	// Outside /api, so the browser protection is asked for here.
	if r.Header.Get("X-WMI-Request") != "1" {
		platform.Error(w, 403, "Missing request protection header")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if u, err := url.Parse(origin); err != nil || !strings.EqualFold(u.Host, r.Host) {
			platform.Error(w, 403, "Cross-origin request rejected")
			return
		}
	}
	if !m.addresses.allow("send "+addr, m.now(), publicAnswersPerAddress) {
		busy(w)
		return
	}
	ctx, p, f, u, ok := m.openForm(r.Context(), r.PathValue("key"))
	if !ok {
		platform.Error(w, 404, "This form is not open")
		return
	}
	var in FormAnswer
	if !platform.DecodeLimit(w, r, &in, publicAnswerLimit) {
		return
	}
	if in.Website != "" {
		platform.JSON(w, 201, FormSent{Thanks: f.Thanks})
		return
	}
	if err := checkContact(&in, f.Contact); err != nil {
		fail(w, err, "Form")
		return
	}
	if err := m.allow(ctx, "form:"+f.ID, "public-form", publicAnswersPerMinute); err != nil {
		fail(w, err, "Form")
		return
	}
	// History and the audit log name the form beside whose right it used.
	ctx = platform.WithAutomation(ctx, "public form "+f.Name)
	from := Viewer{Name: "Public Form"}
	if in.Name != "" {
		from.Name = in.Name + " (Public Form)"
	}
	if _, err := m.takeForm(ctx, r.WithContext(ctx), m.viewerOf(ctx, u), p, f, in, &from); err != nil {
		fail(w, err, "Form")
		return
	}
	platform.JSON(w, 201, FormSent{Thanks: f.Thanks})
}

// checkContact checks who a public answer says it is from.
func checkContact(in *FormAnswer, contact string) error {
	if contact == "none" {
		in.Name, in.Email = "", ""
		return nil
	}
	var err error
	if in.Name, err = line(in.Name, 100, "Name"); err != nil {
		return err
	}
	if in.Email, err = line(in.Email, 254, "Email"); err != nil {
		return err
	}
	if in.Email != "" {
		a, err := mail.ParseAddress(in.Email)
		if err != nil || a.Address != in.Email {
			return refuse(400, "Give an email address such as name@example.com")
		}
	}
	if contact == "required" && (in.Name == "" || in.Email == "") {
		return refuse(400, "Say who you are: your name and email address")
	}
	return nil
}

// formPagePolicy is the public form page's Content-Security-Policy: its own
// scripts, styles and data only, and never framed.
const formPagePolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; manifest-src 'self'; frame-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

// FormPage serves the public form's page, apart from the app, at
// /public/forms/{key}. The page itself says when a form is not open.
func (m *Module) FormPage(file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.addresses.allow("read "+anonymous(w, r), m.now(), publicReadsPerAddress) {
			busy(w)
			return
		}
		b, err := os.ReadFile(file)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				fail(w, err, "Form")
				return
			}
			platform.Error(w, 503, "The page is not built")
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", formPagePolicy)
		h.Set("X-Frame-Options", "DENY")
		if _, _, _, _, ok := m.openForm(r.Context(), r.PathValue("key")); !ok {
			w.WriteHeader(404)
		}
		_, _ = w.Write(b)
	}
}
