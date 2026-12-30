package work

// The customer portal's API (/portal-api/, WK6). Customers (accounts of
// kind customer) reach nothing else; staff may use it too. Every answer is
// built here, apart from the staff API: a request shows its summary, its
// description, its status, public comments and files marked for the
// portal, never internal notes, history, people's addresses or other
// fields. A desk or request the caller may not use is "not found", the
// same as one that does not exist.
//
// A person may use a desk when they may browse its project, when it lets
// every customer in, or when its access list names them or one of their
// organisations. They see a request they raised, or one shared with one of
// their organisations, while they may still use its desk.

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

const (
	portalRequestsPerMinute = 10
	portalCommentsPerMinute = 30
	portalUploadsPerMinute  = 10
	portalReadsPerMinute    = 120
)

// PortalHome is what the portal opens with.
type PortalHome struct {
	Name     string        `json:"name"`
	Customer bool          `json:"customer"`
	Desks    []PortalDesk  `json:"desks"`
	Orgs     []PortalOrg   `json:"orgs"`
	Recent   []PortalBrief `json:"recent"`
}

// PortalOrg is one of the caller's organisations.
type PortalOrg struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PortalDesk is a desk as customers see it.
type PortalDesk struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Intro     string `json:"intro"`
	Accent    string `json:"accent"`
	Footer    string `json:"footer"`
	Logo      bool   `json:"logo"`
	Knowledge bool   `json:"knowledge"`
	CSAT      bool   `json:"csat"`
	// Answers says questions are answered from the knowledge base by AI.
	Answers           bool                `json:"answers"`
	Announcement      string              `json:"announcement"`
	AnnouncementLevel string              `json:"announcementLevel"`
	RequestTypes      []PortalRequestType `json:"requestTypes"`
}

// PortalRequestType is a request type with its form, hidden fields left
// out.
type PortalRequestType struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Group       string        `json:"group"`
	Icon        string        `json:"icon"`
	Fields      []PortalField `json:"fields"`
	// PluginForm is a plugin's form the request type adds, if any.
	PluginForm *PortalPluginForm `json:"pluginForm,omitempty"`
}

// PortalField is one field of a request form.
type PortalField struct {
	FieldID  string          `json:"fieldId"`
	Label    string          `json:"label"`
	Help     string          `json:"help"`
	Type     string          `json:"type"`
	Required bool            `json:"required"`
	Options  []Option        `json:"options"`
	Default  json.RawMessage `json:"default,omitempty"`
	ShowWhen *ShowWhen       `json:"showWhen,omitempty"`
}

// PortalRequestInput raises a request.
type PortalRequestInput struct {
	RequestTypeID string                     `json:"requestTypeId"`
	Summary       string                     `json:"summary"`
	Description   string                     `json:"description"`
	Fields        map[string]json.RawMessage `json:"fields"`
	// OrgID shares the request with one of the caller's organisations.
	OrgID string `json:"orgId"`
	// PluginValues answer the request type's plugin form, by field name.
	PluginValues map[string]any `json:"pluginValues,omitempty"`
}

// PortalBrief is a request in a list.
type PortalBrief struct {
	Key            string    `json:"key"`
	Summary        string    `json:"summary"`
	Status         string    `json:"status"`
	StatusCategory string    `json:"statusCategory"`
	Desk           string    `json:"desk"`
	Mine           bool      `json:"mine"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// PortalRequest is one request as its customers see it.
type PortalRequest struct {
	PortalBrief
	DeskKey     string             `json:"deskKey"`
	Description string             `json:"description"`
	RequestType string             `json:"requestType"`
	Reporter    string             `json:"reporter"`
	Org         string             `json:"org"`
	OrgID       string             `json:"orgId"`
	Resolved    bool               `json:"resolved"`
	CanRate     bool               `json:"canRate"`
	Rating      *int               `json:"rating"`
	Comments    []PortalComment    `json:"comments"`
	Files       []PortalAttachment `json:"files"`
	// Approvals are the questions the caller was asked.
	Approvals []PortalApproval `json:"approvals"`
	// Participants also see the request and hear of replies.
	Participants []Participant `json:"participants"`
	// Me is the caller's ID, so they can leave.
	Me string `json:"me"`
}

// PortalComment is a public comment.
type PortalComment struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	Author    string    `json:"author"`
	Agent     bool      `json:"agent"`
	CreatedAt time.Time `json:"createdAt"`
}

// PortalAttachment is a file shown on the portal.
type PortalAttachment struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	ContentType string    `json:"contentType"`
	Size        int       `json:"size"`
	CreatedAt   time.Time `json:"createdAt"`
}

// CSATInput rates a resolved request.
type CSATInput struct {
	Rating  int    `json:"rating"`
	Comment string `json:"comment"`
}

// RegisterPortal adds the portal's API (/portal-api/…) to mux.
func (m *Module) RegisterPortal(mux *http.ServeMux) {
	mux.HandleFunc("GET /portal-api/me", m.portalHome)
	mux.HandleFunc("GET /portal-api/desks/{desk}", m.portalDesk)
	mux.HandleFunc("GET /portal-api/desks/{desk}/logo", m.portalLogo)
	mux.HandleFunc("GET /portal-api/desks/{desk}/articles", m.portalArticles)
	mux.HandleFunc("GET /portal-api/desks/{desk}/articles/{id}", m.portalArticle)
	mux.HandleFunc("POST /portal-api/desks/{desk}/articles/{id}/feedback", m.portalFeedback)
	mux.HandleFunc("POST /portal-api/desks/{desk}/requests", m.portalCreate)
	mux.HandleFunc("GET /portal-api/requests", m.portalList)
	mux.HandleFunc("GET /portal-api/requests/{key}", m.portalGet)
	mux.HandleFunc("POST /portal-api/requests/{key}/comments", m.portalComment)
	mux.HandleFunc("POST /portal-api/requests/{key}/attachments", m.portalUpload)
	mux.HandleFunc("GET /portal-api/requests/{key}/attachments/{id}", m.portalDownload)
	mux.HandleFunc("POST /portal-api/requests/{key}/rating", m.portalRate)
	mux.HandleFunc("PUT /portal-api/requests/{key}/share", m.portalShare)
	mux.HandleFunc("POST /portal-api/desks/{desk}/ask", m.portalAsk)
	mux.HandleFunc("POST /portal-api/requests/{key}/approvals/{id}", m.portalDecide)
	mux.HandleFunc("POST /portal-api/requests/{key}/participants", m.portalParticipants)
	mux.HandleFunc("DELETE /portal-api/requests/{key}/participants/{id}", m.portalParticipants)
}

var errNoDesk = refuse(404, "Not found")

// orgsOf lists a person's organisations.
func (m *Module) orgsOf(ctx context.Context, userID string) []PortalOrg {
	rows, err := m.DB.Query(ctx, `SELECT o.id::text,o.name FROM work_org_members x JOIN work_orgs o ON o.id=x.org_id AND o.tenant_id=x.tenant_id WHERE x.tenant_id=$1 AND x.user_id=$2 ORDER BY o.name LIMIT 100`,
		tenantOf(ctx), userID)
	if err != nil {
		return []PortalOrg{}
	}
	list, _ := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PortalOrg, error) {
		var o PortalOrg
		return o, row.Scan(&o.ID, &o.Name)
	})
	if list == nil {
		list = []PortalOrg{}
	}
	return list
}

// isCustomer says whether a person is a customer account.
func (m *Module) isCustomer(ctx context.Context, userID string) bool {
	var kind string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(to_jsonb(u)->>'kind','') FROM users u WHERE u.id::text=$1`, userID).Scan(&kind)
	return kind == "customer"
}

// deskFor finds a desk the caller may use, by project key or ID.
func (m *Module) deskFor(ctx context.Context, v Viewer, ref string) (projectRow, Desk, error) {
	if v.UserID == "" || ref == "" || len(ref) > 64 {
		return projectRow{}, Desk{}, errNoDesk
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+` FROM work_projects p WHERE p.tenant_id=$1 AND (p.key=upper($2) OR p.id::text=$2) AND p.archived_at IS NULL`, tenantOf(ctx), ref))
	if err != nil {
		return projectRow{}, Desk{}, errNoDesk
	}
	d := m.deskOf(ctx, m.DB, p.ID)
	if !d.Enabled {
		return projectRow{}, Desk{}, errNoDesk
	}
	if !v.Limited {
		if _, _, err := m.project(ctx, v, p.ID); err == nil {
			return p, d, nil
		}
	}
	if d.AllCustomers && m.isCustomer(ctx, v.UserID) {
		return p, d, nil
	}
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_desk_access a WHERE a.tenant_id=$1 AND a.project_id::text=$2 AND (
 (a.kind='user' AND a.principal_id=$3) OR (a.kind='org' AND EXISTS(SELECT 1 FROM work_org_members x WHERE x.tenant_id=a.tenant_id AND x.org_id::text=a.principal_id AND x.user_id=$3))))`,
		tenantOf(ctx), p.ID, v.UserID).Scan(&ok)
	if !ok {
		return projectRow{}, Desk{}, errNoDesk
	}
	return p, d, nil
}

// portalIssue is a request the caller may see.
type portalIssue struct {
	id, key, projectID, reporterID, orgID string
	p                                     projectRow
	desk                                  Desk
}

// portalRequest finds a request the caller may see: they raised it, they
// take part in it, it is shared with one of their organisations, or they
// may browse its project; and they may still use its desk.
func (m *Module) portalRequest(ctx context.Context, v Viewer, key string) (portalIssue, error) {
	var x portalIssue
	var org *string
	var takes bool
	if v.UserID == "" || len(key) > 40 || m.DB.QueryRow(ctx, `SELECT i.id::text,i.key,i.project_id::text,i.reporter_id,i.org_id::text,`+takesPart("$3")+` FROM work_issues i
 WHERE i.tenant_id=$1 AND i.key=upper($2) AND i.request_type_id IS NOT NULL AND i.deleted_at IS NULL AND `+v.sees("i"), tenantOf(ctx), key, v.UserID).Scan(&x.id, &x.key, &x.projectID, &x.reporterID, &org, &takes) != nil {
		return x, errNoDesk
	}
	if org != nil {
		x.orgID = *org
	}
	p, d, err := m.deskFor(ctx, v, x.projectID)
	if err != nil {
		return x, errNoDesk
	}
	x.p, x.desk = p, d
	if x.reporterID == v.UserID || takes {
		return x, nil
	}
	if x.orgID != "" && slices.ContainsFunc(m.orgsOf(ctx, v.UserID), func(o PortalOrg) bool { return o.ID == x.orgID }) {
		return x, nil
	}
	if !v.Limited {
		if _, _, err := m.project(ctx, v, p.ID); err == nil {
			return x, nil
		}
	}
	return x, errNoDesk
}

// portalRead counts a portal read against the caller's limit.
func (m *Module) portalRead(w http.ResponseWriter, r *http.Request, v Viewer) bool {
	if err := m.allow(r.Context(), v.UserID, "portal-read", portalReadsPerMinute); err != nil {
		fail(w, err, "Portal")
		return false
	}
	return true
}

func (m *Module) portalHome(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if v.UserID == "" {
		platform.Error(w, 401, "Sign in")
		return
	}
	if !m.portalRead(w, r, v) {
		return
	}
	out := PortalHome{Name: v.Name, Customer: m.isCustomer(ctx, v.UserID), Desks: []PortalDesk{}, Orgs: m.orgsOf(ctx, v.UserID), Recent: []PortalBrief{}}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM work_projects WHERE tenant_id=$1 AND archived_at IS NULL AND desk->>'enabled'='true' ORDER BY name LIMIT 500`, tenantOf(ctx))
	if err == nil {
		ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, id := range ids {
			if p, d, err := m.deskFor(ctx, v, id); err == nil {
				said, level := d.announcement(m.now())
				out.Desks = append(out.Desks, PortalDesk{Announcement: said, AnnouncementLevel: level, Key: p.Key, Name: deskName(p, d), Intro: d.Intro, Accent: d.Accent, Footer: d.Footer, Logo: d.Logo, Knowledge: d.KnowledgeSpace != "", CSAT: d.CSAT, RequestTypes: []PortalRequestType{}})
			}
		}
	}
	if list, err := m.portalBriefs(ctx, v, "all", 5); err == nil {
		out.Recent = list
	}
	platform.JSON(w, 200, out)
}

func deskName(p projectRow, d Desk) string {
	if d.Name != "" {
		return d.Name
	}
	return p.Name
}

func (m *Module) portalDesk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if !m.portalRead(w, r, v) {
		return
	}
	p, d, err := m.deskFor(ctx, v, r.PathValue("desk"))
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	types, err := m.requestTypes(ctx, p.ID, false)
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	fields, err := m.fields(ctx)
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	byID := map[string]Field{}
	for _, f := range fields {
		byID[f.ID] = f
	}
	said, level := d.announcement(m.now())
	out := PortalDesk{Announcement: said, AnnouncementLevel: level, Answers: d.Answers && d.KnowledgeSpace != "" && m.AI != nil, Key: p.Key, Name: deskName(p, d), Intro: d.Intro, Accent: d.Accent, Footer: d.Footer, Logo: d.Logo, Knowledge: d.KnowledgeSpace != "", CSAT: d.CSAT, RequestTypes: []PortalRequestType{}}
	for _, t := range types {
		pt := PortalRequestType{ID: t.ID, Name: t.Name, Description: t.Description, Group: t.Group, Icon: t.Icon, Fields: askedFields(t.Fields, byID)}
		if t.PluginForm != "" {
			form, err := m.requestForm(ctx, p, t.PluginForm)
			if err != nil {
				// A form no longer allowed: the request type is not offered.
				continue
			}
			pt.PluginForm = form
		}
		out.RequestTypes = append(out.RequestTypes, pt)
	}
	platform.JSON(w, 200, out)
}

// askedFields are a form's fields as the person filling it in sees them.
func askedFields(list []RequestField, byID map[string]Field) []PortalField {
	out := []PortalField{}
	for _, x := range list {
		f, ok := byID[x.FieldID]
		if !ok || x.Hidden || f.Archived {
			continue
		}
		label := x.Label
		if label == "" {
			label = f.Name
		}
		opts := slices.Clone(x.Assets)
		if opts == nil {
			opts = []Option{}
		}
		for _, o := range f.Options {
			if !o.Disabled {
				opts = append(opts, Option{ID: o.ID, Value: o.Value})
			}
		}
		out = append(out, PortalField{FieldID: f.ID, Label: label, Help: x.Help, Type: f.Type, Required: x.Required, Options: opts, Default: x.Default, ShowWhen: x.ShowWhen})
	}
	return out
}

// rawText reads a submitted value as text, to compare it with ShowWhen.
func rawText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return strings.Join(list, ",")
	}
	return strings.Trim(string(raw), `"`)
}

func (m *Module) portalCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, desk, err := m.deskFor(ctx, v, r.PathValue("desk"))
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	var in PortalRequestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.allow(ctx, v.UserID, "portal-request", portalRequestsPerMinute); err != nil {
		fail(w, err, "Request")
		return
	}
	if err := m.allow(ctx, "desk:"+p.ID, "portal-desk-request", desk.RequestsPerMinute); err != nil {
		fail(w, err, "Request")
		return
	}
	_, key, err := m.raise(ctx, r, v, v, p, desk, in)
	if err != nil {
		fail(w, err, "Request")
		return
	}
	out, err := m.portalLoad(ctx, v, key)
	if err != nil {
		fail(w, err, "Request")
		return
	}
	platform.JSON(w, 201, out)
}

// raise makes a request of a customer's (v): the customer themselves, or
// an agent (actor) for them. It answers the issue's ID and key.
func (m *Module) raise(ctx context.Context, r *http.Request, actor, v Viewer, p projectRow, desk Desk, in PortalRequestInput) (string, string, error) {
	types, err := m.requestTypes(ctx, p.ID, false)
	if err != nil {
		return "", "", err
	}
	i := slices.IndexFunc(types, func(t RequestType) bool { return t.ID == in.RequestTypeID })
	if i < 0 {
		return "", "", refuse(400, "Choose a request type")
	}
	rt := types[i]
	c := checked{portal: true}
	if actor.UserID != v.UserID {
		c.reporter = &v
	}
	if c.summary, err = line(in.Summary, 255, "Summary"); err != nil || c.summary == "" {
		return "", "", refuse(400, "Say what you need in the summary (at most 255 characters)")
	}
	if c.description, err = clean(in.Description, 32768, "Description"); err != nil {
		return "", "", err
	}
	ty, err := m.checkType(ctx, p, rt.TypeID)
	if err != nil {
		return "", "", err
	}
	c.typeID, c.typeName, c.level, c.priority = ty.ID, ty.Name, ty.Level, m.usualPriority(ctx)
	c.labels, c.components, c.fixVersions, c.affectedVersions = []string{}, []string{}, []string{}, []string{}
	fields, err := m.fields(ctx)
	if err != nil {
		return "", "", err
	}
	byID := map[string]Field{}
	for _, f := range fields {
		byID[f.ID] = f
	}
	values, err := takeAnswers(rt.Fields, byID, in.Fields)
	if err != nil {
		return "", "", err
	}
	if rt.PluginForm != "" {
		if len(in.PluginValues) > 40 {
			return "", "", refuse(400, "Too many form values")
		}
		// A budget for the desk and a smaller one for each customer.
		if err := m.allow(ctx, "desk:"+p.ID, "portal-plugin-form", pluginCallsPerMinute); err != nil {
			return "", "", err
		}
		if err := m.allow(ctx, v.UserID, "portal-plugin-form", portalFormsPerMinute); err != nil {
			return "", "", err
		}
		text, err := m.pluginFormText(ctx, p, rt, in.PluginValues)
		if err != nil {
			return "", "", err
		}
		if text != "" {
			c.description = Cut(strings.TrimSpace(c.description+"\n\n"+text), 32768)
		}
	}
	// The desk's on-call person takes new requests, when they may be
	// assigned here; otherwise the request is unassigned.
	if desk.OnCallSchedule != "" && m.OnCall != nil {
		if people, err := m.OnCall(ctx, desk.OnCallSchedule); err == nil && len(people) > 0 {
			// The desk's project row carries no rules: check them afresh.
			if name, ok := m.person(ctx, people[0]); ok && m.CanBrowseProject(ctx, people[0], p.ID) {
				c.assigneeID, c.assigneeName = people[0], name
			}
		}
	}
	var org *string
	if in.OrgID != "" {
		if !slices.ContainsFunc(m.orgsOf(ctx, v.UserID), func(o PortalOrg) bool { return o.ID == in.OrgID }) {
			return "", "", refuse(400, "Share with one of your organisations")
		}
		org = &in.OrgID
	}
	id, key, err := m.insertIssue(ctx, r, actor, p, c, values, func(tx pgx.Tx, id string) error {
		_, err := tx.Exec(ctx, `UPDATE work_issues SET request_type_id=$3,org_id=$4 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id, rt.ID, org)
		return err
	})
	if err == nil {
		// The customer does not wait for a plugin to answer.
		go m.linkCustomerAssets(context.WithoutCancel(ctx), p, id, key, c.summary, v.UserID)
		if slices.Contains(desk.PageTypes, rt.ID) {
			m.pageDesk(ctx, p.ID, desk, key, "New request "+key+": "+rt.Name)
		}
	}
	return id, key, err
}

// takeAnswers reads what someone filled in on a form: a hidden field takes
// its default, and one that was not shown takes nothing.
func takeAnswers(list []RequestField, byID map[string]Field, answers map[string]json.RawMessage) (map[string]*stored, error) {
	values := map[string]*stored{}
	given := map[string]json.RawMessage{}
	for _, x := range list {
		f, ok := byID[x.FieldID]
		if !ok || f.Archived {
			continue
		}
		raw := answers[x.FieldID]
		if x.Hidden {
			raw = x.Default
		} else if x.ShowWhen != nil && rawText(given[x.ShowWhen.FieldID]) != x.ShowWhen.Equals {
			// Not shown: nothing is taken for it.
			continue
		}
		s, err := f.normalize(raw)
		if err != nil {
			return nil, refuse(400, Cut(labelOf(x, f)+": "+err.Error(), 300))
		}
		if s == nil && x.Required {
			return nil, refuse(400, labelOf(x, f)+" is required")
		}
		if id := rawText(raw); f.Type == "asset" && s != nil && !slices.ContainsFunc(x.Assets, func(o Option) bool { return o.ID == id }) {
			return nil, refuse(400, labelOf(x, f)+": choose one of the list")
		}
		given[x.FieldID] = raw
		if s != nil {
			values[f.ID] = s
		}
	}
	return values, nil
}

func labelOf(x RequestField, f Field) string {
	if x.Label != "" {
		return x.Label
	}
	return f.Name
}

// portalBriefs lists the requests the caller may see: scope mine (raised by
// them), org (shared with their organisations), participant or all.
func (m *Module) portalBriefs(ctx context.Context, v Viewer, scope string, limit int) ([]PortalBrief, error) {
	orgs := []string{}
	for _, o := range m.orgsOf(ctx, v.UserID) {
		orgs = append(orgs, o.ID)
	}
	rows, err := m.DB.Query(ctx, `SELECT i.key,i.summary,s.name,i.status_id::text,s.category,i.project_id::text,i.reporter_id=$2,i.created_at,i.updated_at FROM work_issues i
 JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.request_type_id IS NOT NULL AND i.deleted_at IS NULL AND `+v.sees("i")+` AND (
  ($3 IN ('all','mine') AND i.reporter_id=$2) OR ($3 IN ('all','org') AND i.org_id::text=ANY($4)) OR ($3 IN ('all','participant') AND `+takesPart("$2")+`))
 ORDER BY i.updated_at DESC LIMIT 500`, tenantOf(ctx), v.UserID, scope, orgs)
	if err != nil {
		return nil, err
	}
	type row struct {
		b           PortalBrief
		pid, status string
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.b.Key, &x.b.Summary, &x.b.Status, &x.status, &x.b.StatusCategory, &x.pid, &x.b.Mine, &x.b.CreatedAt, &x.b.UpdatedAt)
	})
	if err != nil {
		return nil, err
	}
	desks, set := map[string]string{}, map[string]Desk{}
	out := []PortalBrief{}
	for _, x := range all {
		name, seen := desks[x.pid]
		if !seen {
			if p, d, err := m.deskFor(ctx, v, x.pid); err == nil {
				name, set[x.pid] = deskName(p, d), d
			}
			desks[x.pid] = name
		}
		if name == "" {
			continue
		}
		x.b.Desk, x.b.Status = name, set[x.pid].customerStatus(x.status, x.b.Status)
		out = append(out, x.b)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *Module) portalList(w http.ResponseWriter, r *http.Request) {
	v := m.viewer(r)
	if !m.portalRead(w, r, v) {
		return
	}
	scope := r.URL.Query().Get("scope")
	if scope != "mine" && scope != "org" && scope != "participant" {
		scope = "all"
	}
	list, err := m.portalBriefs(r.Context(), v, scope, 200)
	if err != nil {
		fail(w, err, "Requests")
		return
	}
	platform.JSON(w, 200, list)
}

// portalLoad builds a request's portal view.
func (m *Module) portalLoad(ctx context.Context, v Viewer, key string) (PortalRequest, error) {
	x, err := m.portalRequest(ctx, v, key)
	if err != nil {
		return PortalRequest{}, err
	}
	var out PortalRequest
	var status string
	var resolved *time.Time
	t := tenantOf(ctx)
	if err := m.DB.QueryRow(ctx, `SELECT i.key,i.summary,s.name,s.id::text,s.category,i.reporter_id=$3,i.created_at,i.updated_at,i.description,COALESCE(rt.name,''),i.reporter_name,
 COALESCE(o.name,''),COALESCE(i.org_id::text,''),i.resolved_at FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 LEFT JOIN work_request_types rt ON rt.id=i.request_type_id AND rt.tenant_id=i.tenant_id LEFT JOIN work_orgs o ON o.id=i.org_id AND o.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.id::text=$2`, t, x.id, v.UserID).Scan(&out.Key, &out.Summary, &out.Status, &status, &out.StatusCategory, &out.Mine, &out.CreatedAt, &out.UpdatedAt,
		&out.Description, &out.RequestType, &out.Reporter, &out.Org, &out.OrgID, &resolved); err != nil {
		return out, err
	}
	out.Desk, out.DeskKey, out.Resolved = deskName(x.p, x.desk), x.p.Key, resolved != nil
	out.Status = x.desk.customerStatus(status, out.Status)
	// Customers see a customer's name as written, and staff by their display
	// name (never their username), or as Support when the desk hides names.
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.body,
 CASE WHEN a.agent THEN (CASE WHEN $3 THEN 'Support' ELSE COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),'Support') END) ELSE c.author_name END,
 a.agent,c.created_at
 FROM work_comments c JOIN work_issues i ON i.id=c.issue_id AND i.tenant_id=c.tenant_id LEFT JOIN users u ON u.id::text=c.author_id
 CROSS JOIN LATERAL (SELECT c.author_id<>i.reporter_id AND COALESCE(to_jsonb(u)->>'kind','')<>'customer' AS agent) a WHERE c.tenant_id=$1 AND c.issue_id::text=$2 AND c.visibility='public' AND c.deleted_at IS NULL ORDER BY c.created_at LIMIT 500`, t, x.id, x.desk.HideAgentNames)
	if err != nil {
		return out, err
	}
	out.Comments, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (PortalComment, error) {
		var c PortalComment
		return c, row.Scan(&c.ID, &c.Body, &c.Author, &c.Agent, &c.CreatedAt)
	})
	if err != nil {
		return out, err
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text,name,content_type,size,created_at FROM work_attachments WHERE tenant_id=$1 AND issue_id::text=$2 AND portal AND deleted_at IS NULL ORDER BY created_at LIMIT 100`, t, x.id)
	if err != nil {
		return out, err
	}
	out.Files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (PortalAttachment, error) {
		var a PortalAttachment
		return a, row.Scan(&a.ID, &a.Name, &a.ContentType, &a.Size, &a.CreatedAt)
	})
	if err != nil {
		return out, err
	}
	if out.Participants, err = m.participantsOf(ctx, x.id, true, x.desk.HideAgentNames); err != nil {
		return out, err
	}
	if out.Approvals, err = m.portalApprovals(ctx, x.id, v.UserID); err != nil {
		return out, err
	}
	out.Me = v.UserID
	if out.Comments == nil {
		out.Comments = []PortalComment{}
	}
	if out.Files == nil {
		out.Files = []PortalAttachment{}
	}
	var rating int
	if m.DB.QueryRow(ctx, `SELECT rating FROM work_csat WHERE tenant_id=$1 AND issue_id::text=$2`, t, x.id).Scan(&rating) == nil {
		out.Rating = &rating
	}
	out.CanRate = x.desk.CSAT && out.Resolved && out.Mine && out.Rating == nil
	return out, nil
}

func (m *Module) portalGet(w http.ResponseWriter, r *http.Request) {
	v := m.viewer(r)
	if !m.portalRead(w, r, v) {
		return
	}
	out, err := m.portalLoad(r.Context(), v, r.PathValue("key"))
	if err != nil {
		fail(w, err, "Request")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) portalComment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, err := m.portalRequest(ctx, v, r.PathValue("key"))
	if err != nil {
		fail(w, err, "Request")
		return
	}
	var in CommentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	body, err := clean(in.Body, 65536, "Comment")
	if err != nil || strings.TrimSpace(body) == "" {
		platform.Error(w, 400, "Write a comment (at most 65536 characters)")
		return
	}
	if err := m.allow(ctx, v.UserID, "portal-comment", portalCommentsPerMinute); err != nil {
		fail(w, err, "Comment")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name) VALUES($1,$2,$3,$4,'public',$5,$6)`,
			tenantOf(ctx), id, x.id, body, v.UserID, v.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id); err != nil {
			return err
		}
		if err := stampResponse(ctx, tx, x.id, x.reporterID, v); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.comment.create", x.key, "success", nil, map[string]string{"comment": id, "visibility": "public", "via": "portal"})
	})
	if err != nil {
		fail(w, err, "Comment")
		return
	}
	m.activity(ctx, x.p, x.id, "commented", v.UserID, v.Name)
	if staffReply(x.reporterID, v) {
		m.tellCustomer(ctx, x.id, "reply", "New Reply", v.UserID)
	}
	out, err := m.portalLoad(ctx, v, x.key)
	if err != nil {
		fail(w, err, "Request")
		return
	}
	platform.JSON(w, 201, out)
}

func (m *Module) portalUpload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, err := m.portalRequest(ctx, v, r.PathValue("key"))
	if err != nil {
		fail(w, err, "Request")
		return
	}
	if err := m.allow(ctx, v.UserID, "portal-upload", portalUploadsPerMinute); err != nil {
		fail(w, err, "File")
		return
	}
	m.storeUpload(w, r, v, issueRef{id: x.id, key: x.key, projectID: x.projectID}, true)
}

func (m *Module) portalDownload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, err := m.portalRequest(ctx, v, r.PathValue("key"))
	if err != nil {
		fail(w, err, "Request")
		return
	}
	var a Attachment
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT id::text,issue_id::text,name,content_type,size FROM work_attachments WHERE tenant_id=$1 AND id::text=$2 AND issue_id::text=$3 AND portal AND deleted_at IS NULL`,
		tenantOf(ctx), id, x.id).Scan(&a.ID, &a.IssueID, &a.Name, &a.ContentType, &a.Size) != nil {
		platform.Error(w, 404, "Not found")
		return
	}
	m.sendFile(w, r, a)
}

func (m *Module) portalRate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	out, err := m.portalLoad(ctx, v, r.PathValue("key"))
	if err != nil {
		fail(w, err, "Request")
		return
	}
	var in CSATInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !out.CanRate {
		platform.Error(w, 409, "This request cannot be rated")
		return
	}
	comment, err := clean(in.Comment, 2000, "Comment")
	if err != nil || in.Rating < 1 || in.Rating > 5 {
		platform.Error(w, 400, "Rate from 1 to 5, with a comment of at most 2000 characters")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO work_csat(tenant_id,issue_id,rating,comment,user_id) SELECT $1,id,$3,$4,$5 FROM work_issues WHERE tenant_id=$1 AND key=$2 ON CONFLICT DO NOTHING`,
			tenantOf(ctx), out.Key, in.Rating, comment, v.UserID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "This request was already rated")
		}
		return platform.AuditTx(ctx, tx, r, "work.csat.create", out.Key, "success", nil, map[string]int{"rating": in.Rating})
	})
	if err != nil {
		fail(w, err, "Rating")
		return
	}
	out, _ = m.portalLoad(ctx, v, out.Key)
	platform.JSON(w, 200, out)
}

// portalShare shares a request with one of the reporter's organisations, or
// stops sharing it (empty orgId). Only the reporter may.
func (m *Module) portalShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, err := m.portalRequest(ctx, v, r.PathValue("key"))
	if err != nil {
		fail(w, err, "Request")
		return
	}
	if x.reporterID != v.UserID {
		platform.Error(w, 403, "Only the person who raised the request shares it")
		return
	}
	var in struct {
		OrgID string `json:"orgId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	var org *string
	if in.OrgID != "" {
		if !slices.ContainsFunc(m.orgsOf(ctx, v.UserID), func(o PortalOrg) bool { return o.ID == in.OrgID }) {
			platform.Error(w, 400, "Share with one of your organisations")
			return
		}
		org = &in.OrgID
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET org_id=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, org); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.request.share", x.key, "success", nil, map[string]string{"org": in.OrgID})
	})
	if err != nil {
		fail(w, err, "Request")
		return
	}
	out, _ := m.portalLoad(ctx, v, x.key)
	platform.JSON(w, 200, out)
}

// knowledgeOf answers a desk's knowledge base space, if it still is public.
func (m *Module) knowledgeOf(ctx context.Context, d Desk) (string, error) {
	if d.KnowledgeSpace == "" || m.Knowledge == nil {
		return "", errNoDesk
	}
	id, public, err := m.Knowledge.Space(ctx, d.KnowledgeSpace)
	if err != nil || !public {
		return "", errNoDesk
	}
	return id, nil
}

func (m *Module) portalArticles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if !m.portalRead(w, r, v) {
		return
	}
	_, d, err := m.deskFor(ctx, v, r.PathValue("desk"))
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	space, err := m.knowledgeOf(ctx, d)
	if err != nil {
		platform.JSON(w, 200, []Article{})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 200 {
		q = q[:200]
	}
	list, err := m.Knowledge.Search(ctx, space, q, 10)
	if err != nil {
		fail(w, err, "Articles")
		return
	}
	if list == nil {
		list = []Article{}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) portalArticle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if !m.portalRead(w, r, v) {
		return
	}
	_, d, err := m.deskFor(ctx, v, r.PathValue("desk"))
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	space, err := m.knowledgeOf(ctx, d)
	if err != nil {
		fail(w, err, "Article")
		return
	}
	a, err := m.Knowledge.Article(ctx, space, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Not found")
		return
	}
	platform.JSON(w, 200, a)
}

func (m *Module) portalFeedback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, d, err := m.deskFor(ctx, v, r.PathValue("desk"))
	if err != nil {
		fail(w, err, "Desk")
		return
	}
	var in struct {
		Helpful bool `json:"helpful"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	space, err := m.knowledgeOf(ctx, d)
	if err != nil {
		fail(w, err, "Article")
		return
	}
	if err := m.allow(ctx, v.UserID, "portal-feedback", portalCommentsPerMinute); err != nil {
		fail(w, err, "Feedback")
		return
	}
	a, err := m.Knowledge.Article(ctx, space, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Not found")
		return
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO work_kb_feedback(tenant_id,project_id,page_id,user_id,helpful) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT (tenant_id,project_id,page_id,user_id) DO UPDATE SET helpful=EXCLUDED.helpful,created_at=now()`, tenantOf(ctx), p.ID, a.ID, v.UserID, in.Helpful); err != nil {
		fail(w, err, "Feedback")
		return
	}
	w.WriteHeader(204)
}

// KBFeedback is how helpful customers found an article.
type KBFeedback struct {
	PageID     string `json:"pageId"`
	Title      string `json:"title"`
	Helpful    int    `json:"helpful"`
	NotHelpful int    `json:"notHelpful"`
}

func (m *Module) kbFeedback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT page_id::text,count(*) FILTER (WHERE helpful),count(*) FILTER (WHERE NOT helpful) FROM work_kb_feedback
 WHERE tenant_id=$1 AND project_id::text=$2 GROUP BY page_id ORDER BY 3 DESC,2 DESC LIMIT 50`, tenantOf(ctx), p.ID)
	if err != nil {
		fail(w, err, "Feedback")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (KBFeedback, error) {
		var f KBFeedback
		return f, row.Scan(&f.PageID, &f.Helpful, &f.NotHelpful)
	})
	if err != nil {
		fail(w, err, "Feedback")
		return
	}
	space, _ := m.knowledgeOf(ctx, m.deskOf(ctx, m.DB, p.ID))
	out := []KBFeedback{}
	for _, f := range list {
		if space != "" {
			if a, err := m.Knowledge.Article(ctx, space, f.PageID); err == nil {
				f.Title = a.Title
			}
		}
		out = append(out, f)
	}
	platform.JSON(w, 200, out)
}

// setPortalFile shows a file to the request's customers, or stops.
func (m *Module) setPortalFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, x, p, can, err := m.attachmentRow(r)
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not change files in this project")
		return
	}
	var in struct {
		Portal bool `json:"portal"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Portal && m.guarded(ctx, a.ID) {
		platform.Error(w, 409, "This file belongs to a comment only some people may read")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_attachments SET portal=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), a.ID, in.Portal); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.attachment.portal", x.key, "success", nil, map[string]any{"attachment": a.ID, "portal": in.Portal})
	})
	if err != nil {
		fail(w, err, "Attachment")
		return
	}
	a.Portal = in.Portal
	platform.JSON(w, 200, a)
}
