package work

// The service desk (WK6) turns a project into a help desk: customers raise
// requests through the portal (portal.go) from request types, and agents
// work them as issues with queues, SLAs (sla.go), canned responses and a
// knowledge base.
//
// Customers are accounts of kind customer (auth): they hold no project
// rights. A desk says who may use it: named people, organisations, or every
// customer account of the tenant. Everything here is for the desk's own
// staff: project administrators change it, people who may browse the
// project read it, and customer email addresses are masked unless the
// caller administers the project.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Desk is a project's service desk settings.
type Desk struct {
	Enabled bool `json:"enabled"`
	// Name is the portal's title for this desk; empty uses the project's.
	Name  string `json:"name"`
	Intro string `json:"intro"`
	// AllCustomers lets every customer account of the tenant use the desk;
	// otherwise only the people and organisations in its access list.
	AllCustomers bool `json:"allCustomers"`
	// KnowledgeSpace is the key of a public Docs space published to the
	// portal; empty has no knowledge base.
	KnowledgeSpace string `json:"knowledgeSpace"`
	// CSAT asks customers to rate resolved requests.
	CSAT bool `json:"csat"`
	// CustomerQuotaMb is how many megabytes of files each customer may
	// upload through the portal, across the tenant's desks.
	CustomerQuotaMb int `json:"customerQuotaMb"`
	// DeskQuotaMb is how many megabytes of files customers may upload to
	// this desk's requests in all.
	DeskQuotaMb int `json:"deskQuotaMb"`
	// RequestsPerMinute is how many requests customers may raise on this
	// desk a minute in all (each customer also has their own limit).
	RequestsPerMinute int `json:"requestsPerMinute"`
	// HideAgentNames shows every staff reply to customers as from Support;
	// otherwise they see the display name of the member of staff.
	HideAgentNames bool `json:"hideAgentNames"`
	// InCalendarFeed puts the desk's requests in people's Work calendar
	// feeds; by default calendar apps do not get them.
	InCalendarFeed bool `json:"inCalendarFeed"`
	// OnCallSchedule assigns new portal requests to whoever is on call on
	// it, when they may be assigned in the project (WK10).
	OnCallSchedule string `json:"onCallSchedule"`
	// EscalationPolicy is paged, through an incident, for a new request of
	// one of PageTypes (request type IDs) and, with PageOnBreach, when a
	// request misses an SLA.
	EscalationPolicy string   `json:"escalationPolicy"`
	PageTypes        []string `json:"pageTypes"`
	PageOnBreach     bool     `json:"pageOnBreach"`
	// Accent and Footer brand the portal for this desk: the accent is one
	// of the theme's tones (default, calm, warm or plain), so contrast
	// follows each person's theme; the footer is plain text.
	Accent string `json:"accent"`
	Footer string `json:"footer"`
	// Logo says the desk has a logo (set through its own route).
	Logo bool `json:"logo"`
	// Announcement is a notice over the desk's portal pages, until a date
	// (AnnouncementUntil, included) when one is set; its level is info or
	// warning.
	Announcement      string `json:"announcement"`
	AnnouncementLevel string `json:"announcementLevel"`
	AnnouncementUntil string `json:"announcementUntil"`
	// StatusNames are the names customers read for statuses, by status ID;
	// others keep their own name.
	StatusNames map[string]string `json:"statusNames"`
	// Answers lets customers ask a question that AI answers from the
	// knowledge base's articles; AnswersAs is who turned it on, whose AI
	// rights it uses.
	Answers   bool   `json:"answers"`
	AnswersAs string `json:"answersAs,omitempty"`
	// MailFrom is the address email to the desk's customers comes from,
	// under the desk's name; empty is WeManageIt's own. Only instance
	// administrators set it.
	MailFrom string `json:"mailFrom"`
	// OnCallNow names who is on call now (read only).
	OnCallNow string `json:"onCallNow,omitempty"`
}

// Desk limit defaults and bounds, used when a desk leaves them at zero.
const (
	defaultCustomerQuotaMb   = 200
	defaultDeskQuotaMb       = 10240
	defaultRequestsPerMinute = 30
)

// withDefaults fills the limits a desk left at zero.
func (d Desk) withDefaults() Desk {
	if d.CustomerQuotaMb <= 0 {
		d.CustomerQuotaMb = defaultCustomerQuotaMb
	}
	if d.DeskQuotaMb <= 0 {
		d.DeskQuotaMb = defaultDeskQuotaMb
	}
	if d.RequestsPerMinute <= 0 {
		d.RequestsPerMinute = defaultRequestsPerMinute
	}
	if d.AnnouncementLevel == "" {
		d.AnnouncementLevel = "info"
	}
	if d.PageTypes == nil {
		d.PageTypes = []string{}
	}
	if d.StatusNames == nil {
		d.StatusNames = map[string]string{}
	}
	return d
}

// portalQuota refuses a customer's upload of size bytes that would take
// them past their quota, or the desk past its own. Customers' uploads are
// counted; files staff show on the portal are not. The desk is locked, so
// uploads at once cannot both pass.
func (m *Module) portalQuota(ctx context.Context, tx pgx.Tx, projectID, userID string, size int64) error {
	d := m.deskOf(ctx, tx, projectID)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('wmi.work.desk-quota:'||$1::text,0))`, projectID); err != nil {
		return err
	}
	t := tenantOf(ctx)
	var mine, desk int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size),0) FROM work_attachments WHERE tenant_id=$1 AND created_by=$2 AND portal AND deleted_at IS NULL`, t, userID).Scan(&mine); err != nil {
		return err
	}
	if mine+size > int64(d.CustomerQuotaMb)<<20 {
		return refuse(413, fmt.Sprintf("You may upload at most %d MB of files; ask the support team to remove old ones", d.CustomerQuotaMb))
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(a.size),0) FROM work_attachments a JOIN work_issues i ON i.id=a.issue_id AND i.tenant_id=a.tenant_id
 WHERE a.tenant_id=$1 AND i.project_id::text=$2 AND a.portal AND a.deleted_at IS NULL AND EXISTS(SELECT 1 FROM users u WHERE u.id::text=a.created_by AND to_jsonb(u)->>'kind'='customer')`, t, projectID).Scan(&desk); err != nil {
		return err
	}
	if desk+size > int64(d.DeskQuotaMb)<<20 {
		return refuse(413, "This desk takes no more files just now; describe the problem in a comment instead")
	}
	return nil
}

// RequestField is one field of a request form: a custom field that applies
// to the request type's issue type, with the form's own label, help and
// default. A hidden field is never shown and takes its default; a field
// with ShowWhen is shown (and required) only while another field of the
// form has that value.
type RequestField struct {
	FieldID  string          `json:"fieldId"`
	Label    string          `json:"label"`
	Help     string          `json:"help"`
	Required bool            `json:"required"`
	Hidden   bool            `json:"hidden"`
	Default  json.RawMessage `json:"default,omitempty"`
	ShowWhen *ShowWhen       `json:"showWhen,omitempty"`
	// Assets are what an asset field offers: assets by ID, under names
	// customers know. Customers see no others.
	Assets []Option `json:"assets,omitempty"`
}

// ShowWhen names the field and the value (an option ID, or text) that show
// a conditional field.
type ShowWhen struct {
	FieldID string `json:"fieldId"`
	Equals  string `json:"equals"`
}

// RequestType is what customers choose in the request catalogue.
type RequestType struct {
	ID          string         `json:"id"`
	ProjectID   string         `json:"projectId"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Group       string         `json:"group"`
	Icon        string         `json:"icon"`
	TypeID      string         `json:"typeId"`
	Fields      []RequestField `json:"fields"`
	Position    int            `json:"position"`
	Hidden      bool           `json:"hidden"`
	// PluginForm names a plugin's request form (plugin/form) the portal
	// adds to this request type (plugin API 16); empty for none.
	PluginForm string `json:"pluginForm"`
}

// Org is a customers' organisation: its members share requests.
type Org struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Members []OrgMember `json:"members"`
}

// OrgMember is a person in an organisation.
type OrgMember struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
}

// DeskAccess is one entry of who may use a desk: a person or an
// organisation.
type DeskAccess struct {
	Kind        string `json:"kind"`
	PrincipalID string `json:"principalId"`
	Name        string `json:"name"`
}

// Customer is a customer account as the desk's staff see it.
type Customer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	// Masked says the address was masked for the caller.
	Masked bool     `json:"masked"`
	Orgs   []string `json:"orgs"`
}

// CustomerInput creates a customer account.
type CustomerInput struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	OrgID       string `json:"orgId"`
	// SendSetup emails a link to set a password.
	SendSetup bool `json:"sendSetup"`
}

// CustomerAccounts makes customer accounts (auth): Create returns the new
// account's ID; SendSetup emails it a set-up link to the portal.
type CustomerAccounts interface {
	CreateCustomer(ctx context.Context, username, displayName, email string) (string, error)
	SendSetup(ctx context.Context, userID, ip, portal string) error
}

// Article is a knowledge base page published to the portal.
type Article struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	Body      string    `json:"body,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Knowledge reads a public Docs space for the portal (docs.Module): only
// pages no deny narrows. Space answers the space's ID for a key, and
// whether it is public.
type Knowledge interface {
	Space(ctx context.Context, ref string) (id string, public bool, err error)
	Search(ctx context.Context, spaceID, q string, limit int) ([]Article, error)
	Article(ctx context.Context, spaceID, pageID string) (Article, error)
	// Draft saves an article drafted from a request, as the person making
	// the request r, where only the space's administrators see it until
	// one of them publishes it; it answers the page's ID.
	Draft(ctx context.Context, r *http.Request, spaceID, title, body string) (string, error)
}

// requestFieldTypes are the custom field types a request form may hold:
// none of them names people or other records, and an asset field offers
// only the assets its form lists.
var requestFieldTypes = []string{"text", "longtext", "url", "number", "date", "select", "multiselect", "checkbox", "asset"}

// deskOf reads a project's desk settings.
func (m *Module) deskOf(ctx context.Context, q querier, projectID string) Desk {
	var raw []byte
	var d Desk
	var logo bool
	if q.QueryRow(ctx, `SELECT desk,portal_logo IS NOT NULL FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&raw, &logo) == nil {
		_ = json.Unmarshal(raw, &d)
	}
	d.Logo, d.OnCallNow = logo, ""
	return d.withDefaults()
}

// pageDesk pages a desk's escalation policy about a request. Incidents have
// their own readers, so the page names the request and leaves out what the
// customer wrote.
func (m *Module) pageDesk(ctx context.Context, projectID string, d Desk, key, title string) {
	if !d.Enabled || d.EscalationPolicy == "" || m.PagePolicy == nil {
		return
	}
	if err := m.PagePolicy(ctx, d.EscalationPolicy, "desk:"+projectID, key, Cut(title, 200), "Open the request in Work: #work/"+key); err != nil {
		slog.Warn("work: on-call not paged for a request", "request", key, "error", err)
	}
}

func (m *Module) getDesk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	d := m.deskOf(ctx, m.DB, p.ID)
	// Who is on call is for the desk's administrators only.
	if d.OnCallSchedule != "" && m.OnCall != nil && can["administer"] {
		if people, err := m.OnCall(ctx, d.OnCallSchedule); err == nil && len(people) > 0 {
			d.OnCallNow, _ = m.person(ctx, people[0])
		}
	}
	d.AnswersAs = ""
	platform.JSON(w, 200, d)
}

func (m *Module) putDesk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change its service desk")
		return
	}
	var in Desk
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Name, err = line(in.Name, 120, "Portal name"); err == nil {
		in.Intro, err = clean(in.Intro, 2000, "Introduction")
	}
	if err == nil {
		in.Footer, err = clean(in.Footer, 300, "Footer")
	}
	if in.Accent == "" {
		in.Accent = "default"
	}
	if err == nil && !slices.Contains(portalAccents, in.Accent) {
		err = refuse(400, "accent is default, calm, warm or plain")
	}
	if err == nil && in.OnCallSchedule != "" && in.OnCallSchedule != m.deskOf(ctx, m.DB, p.ID).OnCallSchedule {
		// A new schedule must exist, and the caller must be staff who may
		// read on-call schedules.
		if !uuidPattern.MatchString(in.OnCallSchedule) || m.OnCallExists == nil || m.viewer(r).Limited || !m.OnCallExists(ctx, in.OnCallSchedule) {
			err = refuse(400, "Choose an on-call schedule")
		}
	}
	was := m.deskOf(ctx, m.DB, p.ID)
	if err == nil && in.EscalationPolicy != "" && in.EscalationPolicy != was.EscalationPolicy {
		// As for the schedule.
		if !uuidPattern.MatchString(in.EscalationPolicy) || m.PolicyExists == nil || m.viewer(r).Limited || !m.PolicyExists(ctx, in.EscalationPolicy) {
			err = refuse(400, "Choose an escalation policy")
		}
	}
	if err == nil && (len(in.PageTypes) > 200 || slices.ContainsFunc(in.PageTypes, func(id string) bool { return !uuidPattern.MatchString(id) })) {
		err = refuse(400, "pageTypes names up to 200 request types by their IDs")
	}
	if err == nil {
		in, err = m.checkDeskExtras(ctx, m.viewer(r), platform.CurrentUser(r), p, in, was)
	}
	in.Logo = was.Logo
	in.OnCallNow = ""
	in = in.withDefaults()
	if err == nil && (in.CustomerQuotaMb > 102400 || in.DeskQuotaMb > 1048576 || in.RequestsPerMinute > 10000) {
		err = refuse(400, "Limits are at most 102400 MB a customer, 1048576 MB a desk and 10000 requests a minute")
	}
	if err != nil {
		fail(w, err, "Service desk")
		return
	}
	in.KnowledgeSpace = strings.TrimSpace(in.KnowledgeSpace)
	if in.KnowledgeSpace != "" {
		if m.Knowledge == nil {
			platform.Error(w, 409, "The knowledge base needs Docs")
			return
		}
		if _, public, err := m.Knowledge.Space(ctx, in.KnowledgeSpace); err != nil || !public {
			platform.Error(w, 400, "Choose a public Docs space: everything in it is shown to customers")
			return
		}
	}
	raw, _ := json.Marshal(in)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET desk=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID, raw); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.desk.update", p.Key, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Service desk")
		return
	}
	in.AnswersAs = ""
	platform.JSON(w, 200, in)
}

const requestTypeColumns = `id::text,project_id::text,name,description,grp,icon,type_id::text,fields,position,hidden,plugin_form`

func scanRequestType(row pgx.Row) (RequestType, error) {
	var t RequestType
	var raw []byte
	err := row.Scan(&t.ID, &t.ProjectID, &t.Name, &t.Description, &t.Group, &t.Icon, &t.TypeID, &raw, &t.Position, &t.Hidden, &t.PluginForm)
	if err == nil {
		_ = json.Unmarshal(raw, &t.Fields)
	}
	if t.Fields == nil {
		t.Fields = []RequestField{}
	}
	return t, err
}

// requestTypes lists a project's request types, hidden ones too when all.
func (m *Module) requestTypes(ctx context.Context, projectID string, all bool) ([]RequestType, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+requestTypeColumns+` FROM work_request_types WHERE tenant_id=$1 AND project_id::text=$2 AND ($3 OR NOT hidden) ORDER BY position,name LIMIT 200`,
		tenantOf(ctx), projectID, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RequestType, error) { return scanRequestType(row) })
}

func (m *Module) listRequestTypes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	list, err := m.requestTypes(ctx, p.ID, true)
	if err != nil {
		fail(w, err, "Request types")
		return
	}
	platform.JSON(w, 200, list)
}

// checkRequestType checks a request type against the project: its issue
// type is the project's, and its fields are custom fields of the allowed
// types that apply to it.
func (m *Module) checkRequestType(ctx context.Context, r *http.Request, p projectRow, in RequestType, id string) (RequestType, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name the request type")
	}
	if in.Description, err = clean(in.Description, 500, "Description"); err != nil {
		return in, err
	}
	if in.Group, err = line(in.Group, 60, "Group"); err != nil {
		return in, err
	}
	if in.Icon == "" {
		in.Icon = "help"
	}
	if !iconPattern.MatchString(in.Icon) {
		return in, refuse(400, "An icon is a name such as help or server")
	}
	if !slices.Contains(p.IssueTypeIDs, in.TypeID) {
		return in, refuse(400, "Choose one of the project's issue types")
	}
	if len(in.Fields) > 30 {
		return in, refuse(400, "A request form holds at most 30 fields")
	}
	fields, err := m.fields(ctx)
	if err != nil {
		return in, err
	}
	byID := map[string]Field{}
	for _, f := range fields {
		byID[f.ID] = f
	}
	offered := map[string][]Option{}
	if id != "" {
		if list, err := m.requestTypes(ctx, p.ID, true); err == nil {
			for _, t := range list {
				for _, x := range t.Fields {
					if t.ID == id {
						offered[x.FieldID] = x.Assets
					}
				}
			}
		}
	}
	if in.Fields, err = m.checkFormFields(ctx, r, p.ID, in.TypeID, in.Fields, byID, offered, "of the issue type, once"); err != nil {
		return in, err
	}
	if in.PluginForm = strings.TrimSpace(in.PluginForm); in.PluginForm != "" {
		if !pluginRef.MatchString(in.PluginForm) {
			return in, refuse(400, "pluginForm names a plugin's request form, such as example-plugin/access")
		}
		if _, err := m.requestForm(ctx, p, in.PluginForm); err != nil {
			return in, err
		}
	}
	return in, nil
}

// checkFormFields checks what a form asks: each field once, of an allowed
// type, with a default that fits, shown depending only on fields above it.
// offered are the assets the form already offered, by field.
func (m *Module) checkFormFields(ctx context.Context, r *http.Request, projectID, typeID string, list []RequestField, byID map[string]Field, offered map[string][]Option, which string) ([]RequestField, error) {
	seen := map[string]bool{}
	for i, x := range list {
		var err error
		f, ok := byID[x.FieldID]
		if !ok || f.Archived || !f.appliesTo(projectID, typeID) || !slices.Contains(requestFieldTypes, f.Type) || seen[x.FieldID] {
			return nil, refuse(400, "Each form field is a text, number, date, choice, checkbox or asset field "+which)
		}
		seen[x.FieldID] = true
		if f.Type == "asset" {
			if x.Assets, err = m.checkAssetOptions(ctx, r, x.Assets, offered[x.FieldID]); err != nil {
				return nil, err
			}
			if x.Hidden || (len(x.Default) > 0 && string(x.Default) != "null") {
				return nil, refuse(400, "An asset field is shown, without a default")
			}
		} else {
			x.Assets = nil
		}
		if x.Label, err = line(x.Label, 80, "Label"); err != nil {
			return nil, err
		}
		if x.Help, err = line(x.Help, 300, "Help"); err != nil {
			return nil, err
		}
		if len(x.Default) > 0 && string(x.Default) != "null" {
			if _, err := f.normalize(x.Default); err != nil {
				return nil, refuse(400, "The default of "+f.Name+" is not a valid value")
			}
		}
		if x.Hidden && (len(x.Default) == 0 || string(x.Default) == "null") && x.Required {
			return nil, refuse(400, "A hidden required field needs a default")
		}
		if x.ShowWhen != nil {
			if x.ShowWhen.FieldID == x.FieldID || !slices.ContainsFunc(list[:i], func(o RequestField) bool { return o.FieldID == x.ShowWhen.FieldID }) {
				return nil, refuse(400, "A field is shown depending on a field above it")
			}
			if x.ShowWhen.Equals, err = line(x.ShowWhen.Equals, 200, "Value"); err != nil {
				return nil, err
			}
		}
		list[i] = x
	}
	if list == nil {
		list = []RequestField{}
	}
	return list, nil
}

func (m *Module) createRequestType(w http.ResponseWriter, r *http.Request) {
	m.saveRequestType(w, r, "")
}

func (m *Module) updateRequestType(w http.ResponseWriter, r *http.Request) {
	m.saveRequestType(w, r, r.PathValue("id"))
}

func (m *Module) saveRequestType(w http.ResponseWriter, r *http.Request, id string) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change request types")
		return
	}
	var in RequestType
	if !platform.Decode(w, r, &in) {
		return
	}
	if in, err = m.checkRequestType(ctx, r, p, in, id); err != nil {
		fail(w, err, "Request type")
		return
	}
	fields, _ := json.Marshal(in.Fields)
	t := tenantOf(ctx)
	code := 200
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_request_types WHERE tenant_id=$1 AND project_id::text=$2`, t, p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= 100 {
				return refuse(409, "A desk holds at most 100 request types")
			}
			id, code = platform.ID(), 201
			if _, err := tx.Exec(ctx, `INSERT INTO work_request_types(tenant_id,id,project_id,name,description,grp,icon,type_id,fields,position,hidden,plugin_form) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
				t, id, p.ID, in.Name, in.Description, in.Group, in.Icon, in.TypeID, fields, in.Position, in.Hidden, in.PluginForm); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_request_types SET name=$4,description=$5,grp=$6,icon=$7,type_id=$8,fields=$9,position=$10,hidden=$11,plugin_form=$12,updated_at=now()
 WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3`, t, id, p.ID, in.Name, in.Description, in.Group, in.Icon, in.TypeID, fields, in.Position, in.Hidden, in.PluginForm)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(404, "Request type not found")
			}
		}
		return platform.AuditTx(ctx, tx, r, map[int]string{200: "work.request_type.update", 201: "work.request_type.create"}[code], p.Key+"/"+in.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Request type")
		return
	}
	out, err := scanRequestType(m.DB.QueryRow(ctx, `SELECT `+requestTypeColumns+` FROM work_request_types WHERE tenant_id=$1 AND id::text=$2`, t, id))
	if err != nil {
		fail(w, err, "Request type")
		return
	}
	platform.JSON(w, code, out)
}

// deleteRequestType removes a request type no request uses; one in use is
// hidden instead.
func (m *Module) deleteRequestType(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change request types")
		return
	}
	t, id := tenantOf(ctx), r.PathValue("id")
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issues WHERE tenant_id=$1 AND request_type_id::text=$2)`, t, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return refuse(409, "Requests use this type; hide it instead")
		}
		tag, err := tx.Exec(ctx, `DELETE FROM work_request_types WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3`, t, id, p.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(404, "Request type not found")
		}
		return platform.AuditTx(ctx, tx, r, "work.request_type.delete", p.Key+"/"+id, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Request type")
		return
	}
	w.WriteHeader(204)
}

// administeredDesks answers the service desks a person administers (nil
// for none). Instance administrators see every organisation and customer;
// a desk administrator only those on their own desks' access lists.
func (m *Module) administeredDesks(ctx context.Context, v Viewer) []string {
	if v.Limited || v.UserID == "" {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM work_projects WHERE tenant_id=$1 AND archived_at IS NULL AND desk->>'enabled'='true' LIMIT 500`, tenantOf(ctx))
	if err != nil {
		return nil
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	var out []string
	for _, id := range ids {
		if _, can, err := m.project(ctx, v, id); err == nil && can["administer"] {
			out = append(out, id)
		}
	}
	return out
}

// onDesks limits organisations (o) or customers (u) to the access lists of
// the desks given as the parameter $n: an organisation on a list, or a
// person on one directly or through an organisation on one.
func onDesks(kind string, n int) string {
	p := "$" + strconv.Itoa(n) + "::text[]"
	if kind == "org" {
		return `EXISTS(SELECT 1 FROM work_desk_access a WHERE a.tenant_id=o.tenant_id AND a.kind='org' AND a.principal_id=o.id::text AND a.project_id::text=ANY(` + p + `))`
	}
	return `EXISTS(SELECT 1 FROM work_desk_access a WHERE a.tenant_id=$1 AND a.project_id::text=ANY(` + p + `) AND ((a.kind='user' AND a.principal_id=u.id::text)
 OR (a.kind='org' AND EXISTS(SELECT 1 FROM work_org_members x WHERE x.tenant_id=a.tenant_id AND x.org_id::text=a.principal_id AND x.user_id=u.id::text))))`
}

func (m *Module) listOrgs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	desks := m.administeredDesks(ctx, v)
	if !v.Admin && len(desks) == 0 {
		platform.Error(w, 403, "Only service desk administrators see organisations")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT o.id::text,o.name,COALESCE(json_agg(json_build_object('userId',x.user_id,'name',COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username,'')) ORDER BY u.username) FILTER (WHERE x.user_id IS NOT NULL),'[]')
 FROM work_orgs o LEFT JOIN work_org_members x ON x.org_id=o.id AND x.tenant_id=o.tenant_id LEFT JOIN users u ON u.id::text=x.user_id
 WHERE o.tenant_id=$1 AND ($2 OR `+onDesks("org", 3)+`) GROUP BY o.id,o.name ORDER BY o.name LIMIT 1000`, tenantOf(ctx), v.Admin, desks)
	if err != nil {
		fail(w, err, "Organisations")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Org, error) {
		var o Org
		var raw []byte
		err := row.Scan(&o.ID, &o.Name, &raw)
		_ = json.Unmarshal(raw, &o.Members)
		return o, err
	})
	if err != nil {
		fail(w, err, "Organisations")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) createOrg(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !m.viewer(r).Admin {
		platform.Error(w, 403, "Only instance administrators change organisations")
		return
	}
	var in Org
	if !platform.Decode(w, r, &in) {
		return
	}
	name, err := line(in.Name, 120, "Name")
	if err == nil && name == "" {
		err = refuse(400, "Name the organisation")
	}
	if err != nil {
		fail(w, err, "Organisation")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_orgs(tenant_id,id,name,created_by) VALUES($1,$2,$3,$4)`, tenantOf(ctx), id, name, platform.CurrentUser(r).ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.org.create", name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Organisation")
		return
	}
	m.orgsChanged(ctx)
	platform.JSON(w, 201, Org{ID: id, Name: name, Members: []OrgMember{}})
}

// orgMember adds (PUT) or removes (DELETE) a person of the tenant.
func (m *Module) orgMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !m.viewer(r).Admin {
		platform.Error(w, 403, "Only instance administrators change organisations")
		return
	}
	org, user := r.PathValue("id"), r.PathValue("user")
	t := tenantOf(ctx)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if tx.QueryRow(ctx, `SELECT name FROM work_orgs WHERE tenant_id=$1 AND id::text=$2`, t, org).Scan(&name) != nil {
			return refuse(404, "Organisation not found")
		}
		if r.Method == http.MethodDelete {
			if _, err := tx.Exec(ctx, `DELETE FROM work_org_members WHERE tenant_id=$1 AND org_id::text=$2 AND user_id=$3`, t, org, user); err != nil {
				return err
			}
			return platform.AuditTx(ctx, tx, r, "work.org.member.remove", name+"/"+user, "success", nil, nil)
		}
		if _, ok := m.principal(ctx, user); !ok {
			return refuse(404, "Person not found")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_org_members(tenant_id,org_id,user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, t, org, user); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.org.member.add", name+"/"+user, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Organisation")
		return
	}
	m.orgsChanged(ctx)
	w.WriteHeader(204)
}

// orgsChanged tells the Business workspace, whose companies they are.
func (m *Module) orgsChanged(ctx context.Context) {
	if m.OrgsChanged != nil {
		m.OrgsChanged(ctx)
	}
}

func (m *Module) getDeskAccess(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators see who may use the desk")
		return
	}
	list, err := m.deskAccess(ctx, p.ID)
	if err != nil {
		fail(w, err, "Desk access")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) deskAccess(ctx context.Context, projectID string) ([]DeskAccess, error) {
	rows, err := m.DB.Query(ctx, `SELECT a.kind,a.principal_id,COALESCE(o.name,NULLIF(to_jsonb(u)->>'display_name',''),u.username,'') FROM work_desk_access a
 LEFT JOIN work_orgs o ON a.kind='org' AND o.id::text=a.principal_id AND o.tenant_id=a.tenant_id
 LEFT JOIN users u ON a.kind='user' AND u.id::text=a.principal_id
 WHERE a.tenant_id=$1 AND a.project_id::text=$2 ORDER BY a.kind,3 LIMIT 2000`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DeskAccess, error) {
		var a DeskAccess
		return a, row.Scan(&a.Kind, &a.PrincipalID, &a.Name)
	})
}

func (m *Module) putDeskAccess(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change who may use the desk")
		return
	}
	var in []DeskAccess
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in) > 2000 {
		platform.Error(w, 400, "At most 2000 entries")
		return
	}
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM work_desk_access WHERE tenant_id=$1 AND project_id::text=$2`, t, p.ID); err != nil {
			return err
		}
		for _, a := range in {
			switch a.Kind {
			case "org":
				var ok bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_orgs WHERE tenant_id=$1 AND id::text=$2)`, t, a.PrincipalID).Scan(&ok); err != nil || !ok {
					return refuse(400, "An organisation was not found")
				}
			case "user":
				if _, ok := m.principal(ctx, a.PrincipalID); !ok {
					return refuse(400, "A person was not found")
				}
			default:
				return refuse(400, "kind is user or org")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO work_desk_access(tenant_id,project_id,kind,principal_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, t, p.ID, a.Kind, a.PrincipalID); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.desk.access", p.Key, "success", nil, map[string]int{"entries": len(in)})
	})
	if err != nil {
		fail(w, err, "Desk access")
		return
	}
	list, _ := m.deskAccess(ctx, p.ID)
	platform.JSON(w, 200, list)
}

// mask hides most of an email address.
func mask(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 1 {
		if email == "" {
			return ""
		}
		return "***"
	}
	return email[:1] + "***" + email[at:]
}

// listCustomers lists the tenant's customer accounts for service desk
// administrators; only instance administrators see whole addresses.
func (m *Module) listCustomers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	desks := m.administeredDesks(ctx, v)
	if !v.Admin && len(desks) == 0 {
		platform.Error(w, 403, "Only service desk administrators see customers")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 100 {
		q = q[:100]
	}
	rows, err := m.DB.Query(ctx, `SELECT u.id::text,COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username),COALESCE(to_jsonb(u)->>'email',''),
 COALESCE((SELECT array_agg(o.name ORDER BY o.name) FROM work_org_members x JOIN work_orgs o ON o.id=x.org_id AND o.tenant_id=x.tenant_id WHERE x.tenant_id=$1 AND x.user_id=u.id::text),'{}')
 FROM users u WHERE to_jsonb(u)->>'kind'='customer' AND u.status='active' AND `+memberOf+` AND ($2='' OR u.username ILIKE '%'||$2||'%' OR to_jsonb(u)->>'display_name' ILIKE '%'||$2||'%')
 AND ($3 OR `+onDesks("user", 4)+`)
 ORDER BY u.username LIMIT 200`, tenantOf(ctx), q, v.Admin, desks)
	if err != nil {
		fail(w, err, "Customers")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Customer, error) {
		var c Customer
		err := row.Scan(&c.ID, &c.Name, &c.Email, &c.Orgs)
		if !v.Admin {
			c.Email, c.Masked = mask(c.Email), c.Email != ""
		}
		return c, err
	})
	if err != nil {
		fail(w, err, "Customers")
		return
	}
	platform.JSON(w, 200, list)
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,62}$`)

// createCustomer makes a customer account (instance administrators), and
// may put it in an organisation and send it a set-up link.
func (m *Module) createCustomer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !m.viewer(r).Admin {
		platform.Error(w, 403, "Only instance administrators create customer accounts")
		return
	}
	if m.Customers == nil {
		platform.Error(w, 409, "Customer accounts are not available here")
		return
	}
	var in CustomerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	in.Email = strings.TrimSpace(in.Email)
	name, err := line(in.DisplayName, 120, "Name")
	if err != nil || !usernamePattern.MatchString(in.Username) || len(in.Email) > 254 || (in.Email != "" && !strings.Contains(in.Email, "@")) {
		platform.Error(w, 400, "A customer needs a username (letters, digits, . _ -), and a valid email address if any")
		return
	}
	if in.SendSetup && in.Email == "" {
		platform.Error(w, 400, "A set-up link needs an email address")
		return
	}
	if in.OrgID != "" {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_orgs WHERE tenant_id=$1 AND id::text=$2)`, tenantOf(ctx), in.OrgID).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Organisation not found")
			return
		}
	}
	id, err := m.Customers.CreateCustomer(ctx, in.Username, name, in.Email)
	if err != nil {
		var he httpError
		if errors.As(err, &he) {
			fail(w, err, "Customer")
			return
		}
		platform.Error(w, 409, "The customer was not created: the username or address may be taken, or a member of staff goes by that name")
		return
	}
	if in.OrgID != "" {
		_, _ = m.DB.Exec(ctx, `INSERT INTO work_org_members(tenant_id,org_id,user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, tenantOf(ctx), in.OrgID, id)
		m.orgsChanged(ctx)
	}
	platform.Audit(m.DB, r, "work.customer.create", in.Username, "success")
	sent := false
	if in.SendSetup {
		sent = m.Customers.SendSetup(ctx, id, platform.ClientIP(r), "Support") == nil
	}
	platform.JSON(w, 201, map[string]any{"id": id, "setupSent": sent})
}

// resendSetup sends a local customer a new set-up link (instance
// administrators); earlier links stop working.
func (m *Module) resendSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !m.viewer(r).Admin {
		platform.Error(w, 403, "Only instance administrators send set-up links")
		return
	}
	id := r.PathValue("id")
	if m.Customers == nil || !uuidPattern.MatchString(id) || !m.isCustomer(ctx, id) {
		platform.Error(w, 404, "Customer not found")
		return
	}
	if err := m.Customers.SendSetup(ctx, id, platform.ClientIP(r), "Support"); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "work.customer.setup", id, "success")
	w.WriteHeader(204)
}
