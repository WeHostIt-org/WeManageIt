package secanalytics

// Cases (phase SA3) are security investigations: a title, severity,
// status, assignee, the evidence gathered (detection hits, alerts, copied
// security events, traffic, file changes, log lines and audit entries),
// indicators (addresses, hosts, users, Servers), notes, tasks, uploads,
// links, the responses taken through CrowdSec or Fail2ban, and an
// activity timeline. A Case can link to an Incident: the Incident is the
// operational response (paging, on-call, status pages, reviews) and the
// Case the security investigation and its evidence.
//
// Who sees a Case is decided in the query (caseVisible): administrators;
// its assignee and the people it is shared with; everyone else only when
// it is tied to at least one Server and they may read every Server it is
// tied to. A Case tied to no Server is for administrators unless it is
// assigned or shared.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
)

// casesSchema is phase SA3: Cases and their items, and a rule's choice to
// open or add to a Case on a hit.
const casesSchema = `
ALTER TABLE sec_rules ADD COLUMN case_mode text NOT NULL DEFAULT 'none' CHECK(case_mode IN ('none','open','append'));
CREATE TABLE sec_cases(
 id uuid PRIMARY KEY, number bigserial UNIQUE, title text NOT NULL, summary text NOT NULL DEFAULT '',
 severity text NOT NULL CHECK(severity IN ('informational','low','medium','high','critical')),
 status text NOT NULL CHECK(status IN ('new','investigating','contained','closed')),
 assignee_id text NOT NULL DEFAULT '', environments uuid[] NOT NULL DEFAULT '{}', shared_with text[] NOT NULL DEFAULT '{}',
 tags jsonb NOT NULL DEFAULT '[]', incident_id text NOT NULL DEFAULT '', merged_into uuid REFERENCES sec_cases(id) ON DELETE SET NULL,
 rule_id uuid REFERENCES sec_rules(id) ON DELETE SET NULL, auto_key text NOT NULL DEFAULT '',
 respond_by timestamptz, resolve_by timestamptz, responded_at timestamptz, closed_at timestamptz,
 closure text NOT NULL DEFAULT '', lessons text NOT NULL DEFAULT '', overdue text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, created_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL, updated_by text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1);
CREATE INDEX sec_cases_updated ON sec_cases(updated_at DESC, number DESC);
CREATE INDEX sec_cases_auto ON sec_cases(auto_key) WHERE status <> 'closed';
CREATE INDEX sec_cases_envs ON sec_cases USING gin(environments);
CREATE TABLE sec_case_items(
 id bigserial PRIMARY KEY, case_id uuid NOT NULL REFERENCES sec_cases(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('detection','alert','record','indicator','note','task','link','upload','response','incident','activity')),
 source text NOT NULL DEFAULT '', ref text NOT NULL DEFAULT '', environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,
 title text NOT NULL DEFAULT '', body text NOT NULL DEFAULT '', data jsonb NOT NULL DEFAULT '{}', samples jsonb NOT NULL DEFAULT '[]',
 observed_at timestamptz, done boolean NOT NULL DEFAULT false, file_id text NOT NULL DEFAULT '', file_size bigint NOT NULL DEFAULT 0,
 file_type text NOT NULL DEFAULT '', ip_truncated boolean NOT NULL DEFAULT false,
 created_at timestamptz NOT NULL, created_by text NOT NULL DEFAULT '');
CREATE INDEX sec_case_items_case ON sec_case_items(case_id, id);
CREATE INDEX sec_case_items_ref ON sec_case_items(kind, ref);
CREATE INDEX sec_case_items_untruncated ON sec_case_items(observed_at) WHERE NOT ip_truncated;
INSERT INTO module_migrations VALUES('secanalytics',3);`

// CasesRight lets its holder open and work on the Cases they can see
// (administrators always may).
const CasesRight = "cases.work"

// CaseStatuses, in order.
var CaseStatuses = []string{"new", "investigating", "contained", "closed"}

// Closures are why a Case was closed.
var Closures = []string{"resolved", "false_positive", "benign", "duplicate", "other"}

// CaseModes are what a rule's new hit does with Cases: nothing, open a
// Case of its own, or add to the open Case of the same rule and Server.
var CaseModes = []string{"none", "open", "append"}

// Item kinds a person adds.
var addableKinds = []string{"detection", "alert", "record", "indicator", "note", "task", "link"}

// IndicatorTypes are what an indicator names.
var IndicatorTypes = []string{"ip", "host", "user", "server"}

// Limits.
const (
	maxCaseItems   = 2000
	maxUploadBytes = 10 << 20
	// maxCaseUploadBytes is what all of a Case's uploaded files may hold.
	maxCaseUploadBytes = 250 << 20
	// maxRuleCasesPerDay is how many Cases one rule opens in a day.
	maxRuleCasesPerDay = 100
	maxCasesListed     = 500
	maxNoteChars       = 20000
)

// CaseSettings are the Cases settings, kept under "seccases".
type CaseSettings struct {
	// Responses offers actions on a Case (off by default): banning an
	// address, isolating a Server, rotating a secret, closing an account.
	// Each has its own rights and approvals.
	Responses bool `json:"responses"`
	// KeepClosedDays is how long a closed Case is kept (30-3650).
	KeepClosedDays int `json:"keepClosedDays"`
	// SLA are the response and resolution targets per severity, in hours
	// (0 is none).
	SLA     map[string]SLA `json:"sla"`
	Version int            `json:"version"`
}

// SLA is a severity's targets: respond (leave New) and resolve (close)
// within so many hours of opening.
type SLA struct {
	RespondHours int `json:"respondHours"`
	ResolveHours int `json:"resolveHours"`
}

func defaultCaseSettings() CaseSettings {
	return CaseSettings{KeepClosedDays: 365, SLA: map[string]SLA{
		"critical":      {1, 24},
		"high":          {4, 72},
		"medium":        {24, 168},
		"low":           {72, 720},
		"informational": {168, 0},
	}}
}

func (s *CaseSettings) normalize() {
	d := defaultCaseSettings()
	if s.KeepClosedDays == 0 {
		s.KeepClosedDays = d.KeepClosedDays
	}
	if s.SLA == nil {
		s.SLA = map[string]SLA{}
	}
	for _, sev := range Severities {
		if _, ok := s.SLA[sev]; !ok {
			s.SLA[sev] = d.SLA[sev]
		}
	}
}

func (s CaseSettings) validate() error {
	if s.KeepClosedDays < 30 || s.KeepClosedDays > 3650 {
		return errors.New("Closed Cases are kept 30-3,650 days")
	}
	for k, v := range s.SLA {
		if !contains(Severities, k) {
			return fmt.Errorf("Unknown severity %s", k)
		}
		if v.RespondHours < 0 || v.RespondHours > 8760 || v.ResolveHours < 0 || v.ResolveHours > 8760 {
			return errors.New("Targets are 0-8,760 hours")
		}
	}
	return nil
}

type cachedCaseSettings struct {
	mu sync.Mutex
	at time.Time
	s  CaseSettings
}

var caseSettingsCache sync.Map // *Module -> *cachedCaseSettings

// CaseSettings reads the Cases settings, kept for 2 seconds.
func (m *Module) CaseSettings(ctx context.Context) (CaseSettings, error) {
	v, _ := caseSettingsCache.LoadOrStore(m, &cachedCaseSettings{})
	c := v.(*cachedCaseSettings)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && m.now().Sub(c.at) < 2*time.Second {
		return c.s, nil
	}
	s, err := readCaseSettings(ctx, m.DB)
	if err == nil {
		c.s, c.at = s, m.now()
	}
	return s, err
}

func (m *Module) forgetCaseSettings() {
	if v, ok := caseSettingsCache.Load(m); ok {
		c := v.(*cachedCaseSettings)
		c.mu.Lock()
		c.at = time.Time{}
		c.mu.Unlock()
	}
}

func readCaseSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (CaseSettings, error) {
	s := defaultCaseSettings()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key='seccases'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil {
		return defaultCaseSettings(), nil
	}
	s.normalize()
	return s, nil
}

// Case is a security investigation.
type Case struct {
	ID       string `json:"id"`
	Number   int64  `json:"number"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Severity string `json:"severity"`
	// Status is new, investigating, contained or closed.
	Status       string       `json:"status"`
	AssigneeID   string       `json:"assigneeId"`
	AssigneeName string       `json:"assigneeName"`
	Servers      []CaseServer `json:"servers"`
	SharedWith   []CasePerson `json:"sharedWith"`
	Tags         []string     `json:"tags"`
	Mitre        []string     `json:"mitre"`
	// Incident is the linked Incident, when the reader may open it;
	// IncidentHidden says one is linked that they may not.
	Incident       *CaseIncident `json:"incident,omitempty"`
	IncidentHidden bool          `json:"incidentHidden,omitempty"`
	// IncidentID is the linked Incident's ID, checked against the reader.
	IncidentID  string     `json:"-"`
	MergedInto  *int64     `json:"mergedInto,omitempty"`
	RuleID      string     `json:"ruleId,omitempty"`
	RuleName    string     `json:"ruleName,omitempty"`
	RespondBy   *time.Time `json:"respondBy,omitempty"`
	ResolveBy   *time.Time `json:"resolveBy,omitempty"`
	RespondedAt *time.Time `json:"respondedAt,omitempty"`
	ClosedAt    *time.Time `json:"closedAt,omitempty"`
	// Overdue is respond or resolve when that target has passed.
	Overdue   string    `json:"overdue"`
	Closure   string    `json:"closure"`
	Lessons   string    `json:"lessons"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
	Version   int       `json:"version"`
	Evidence  int       `json:"evidence"`
	Tasks     int       `json:"tasks"`
	OpenTasks int       `json:"openTasks"`
	// Can lists what the reader may do: edit (and share), respond.
	Can []string `json:"can"`
	// Items are the timeline, oldest first (one Case only).
	Items []CaseItem `json:"items,omitempty"`
}

// CaseServer is a Server a Case is tied to.
type CaseServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CasePerson is a person a Case is assigned or shared to.
type CasePerson struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CaseIncident is a linked Incident.
type CaseIncident struct {
	ID     string `json:"id"`
	Number int64  `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
}

// IncidentRef is what Cases needs of an Incident.
type IncidentRef = CaseIncident

// CaseItem is one entry of a Case's timeline.
type CaseItem struct {
	ID int64 `json:"id"`
	// Kind is detection, alert, record (a security event, traffic, file
	// change, log line or audit entry, by Source), indicator, note, task,
	// link, upload, response, incident or activity.
	Kind          string              `json:"kind"`
	Source        string              `json:"source,omitempty"`
	Ref           string              `json:"ref,omitempty"`
	EnvironmentID string              `json:"environmentId,omitempty"`
	Server        string              `json:"server,omitempty"`
	Title         string              `json:"title"`
	Body          string              `json:"body,omitempty"`
	Data          map[string]string   `json:"data"`
	Samples       []map[string]string `json:"samples,omitempty"`
	ObservedAt    *time.Time          `json:"observedAt,omitempty"`
	Done          bool                `json:"done,omitempty"`
	FileName      string              `json:"fileName,omitempty"`
	FileSize      int64               `json:"fileSize,omitempty"`
	FileType      string              `json:"fileType,omitempty"`
	// Truncated says addresses were cut to their network (older than the
	// full-address period).
	Truncated bool      `json:"truncated,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
	// State is a response's request state, read live (approval, queued,
	// running, done, partial, failed, rejected).
	State string `json:"state,omitempty"`
}

// viewerOf is who reads Cases: their id, whether they are an
// administrator, the Servers they may read and whether they hold the
// Security cases right.
type caseViewer struct {
	id     string
	name   string
	admin  bool
	envs   []string
	worker bool
}

func (m *Module) caseViewer(ctx context.Context, u platform.User) (caseViewer, error) {
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return caseViewer{}, err
	}
	v := caseViewer{id: u.ID, name: actor(u), admin: realAdmin(ctx, u), envs: sc.Envs}
	v.worker = v.admin || (m.HasRight != nil && m.HasRight(ctx, u.ID, CasesRight))
	return v, nil
}

// caseVisible is the condition a Case row c must meet for a reader:
// $1 administrator, $2 their id, $3 the Servers they may read. A Case tied
// to Servers is readable when every one of them that still exists is; a
// Case tied to none only by administrators, its assignee and the people it
// is shared with.
const caseVisible = `($1 OR (c.assignee_id<>'' AND c.assignee_id=$2) OR $2=ANY(c.shared_with)
 OR (EXISTS(SELECT 1 FROM environments x WHERE x.id=ANY(c.environments))
  AND NOT EXISTS(SELECT 1 FROM environments x WHERE x.id=ANY(c.environments) AND NOT x.id::text=ANY($3::text[]))))`

const caseColumns = `c.id::text,c.number,c.title,c.summary,c.severity,c.status,c.assignee_id,COALESCE(au.username,''),c.environments::text[],c.shared_with,c.tags,
 c.incident_id,(SELECT t.number FROM sec_cases t WHERE t.id=c.merged_into),COALESCE(c.rule_id::text,''),COALESCE(r.name,''),c.respond_by,c.resolve_by,c.responded_at,c.closed_at,
 c.overdue,c.closure,c.lessons,c.created_at,c.created_by,c.updated_at,c.updated_by,c.version,
 (SELECT count(*) FROM sec_case_items i WHERE i.case_id=c.id AND i.kind IN ('detection','alert','record','indicator','upload')),
 (SELECT count(*) FROM sec_case_items i WHERE i.case_id=c.id AND i.kind='task'),
 (SELECT count(*) FROM sec_case_items i WHERE i.case_id=c.id AND i.kind='task' AND NOT i.done)`

const caseFrom = ` FROM sec_cases c LEFT JOIN users au ON au.id::text=c.assignee_id AND c.assignee_id<>'' LEFT JOIN sec_rules r ON r.id=c.rule_id`

func scanCase(row pgx.Row) (Case, []string, error) {
	var c Case
	var envs []string
	var tags []byte
	var shared []string
	err := row.Scan(&c.ID, &c.Number, &c.Title, &c.Summary, &c.Severity, &c.Status, &c.AssigneeID, &c.AssigneeName, &envs, &shared, &tags,
		&c.IncidentID, &c.MergedInto, &c.RuleID, &c.RuleName, &c.RespondBy, &c.ResolveBy, &c.RespondedAt, &c.ClosedAt,
		&c.Overdue, &c.Closure, &c.Lessons, &c.CreatedAt, &c.CreatedBy, &c.UpdatedAt, &c.UpdatedBy, &c.Version,
		&c.Evidence, &c.Tasks, &c.OpenTasks)
	_ = json.Unmarshal(tags, &c.Tags)
	if c.Tags == nil {
		c.Tags = []string{}
	}
	c.Mitre = Mitre(c.Tags)
	c.SharedWith = []CasePerson{}
	for _, id := range shared {
		c.SharedWith = append(c.SharedWith, CasePerson{ID: id})
	}
	c.Servers = []CaseServer{}
	c.Can = []string{}
	return c, envs, err
}

// caseFilter narrows a list of Cases.
type caseFilter struct {
	ID       string
	Number   int64
	Status   string // open (not closed), closed, or a status
	Severity string
	Assignee string // me, none, or an id
	Query    string
	Limit    int
	Before   int64
}

// readCases lists the Cases a viewer may see, newest first.
func (m *Module) readCases(ctx context.Context, v caseViewer, f caseFilter) ([]Case, error) {
	args := []any{v.admin, v.id, v.envs}
	where := []string{caseVisible}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if f.ID != "" {
		add("c.id::text=?", f.ID)
	}
	if f.Number > 0 {
		add("c.number=?", f.Number)
	}
	switch f.Status {
	case "", "all":
	case "open":
		where = append(where, "c.status<>'closed'")
	default:
		add("c.status=?", f.Status)
	}
	if f.Severity != "" {
		add("c.severity=?", f.Severity)
	}
	switch f.Assignee {
	case "":
	case "me":
		add("c.assignee_id=?", v.id)
	case "none":
		where = append(where, "c.assignee_id=''")
	default:
		add("c.assignee_id=?", f.Assignee)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		if n, err := strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(q), "CASE-"), 10, 64); err == nil {
			add("c.number=?", n)
		} else {
			add("(c.title ILIKE ? OR c.summary ILIKE ?)", "%"+likeEscape(q)+"%")
			// Both ? are the same argument.
		}
	}
	if f.Before > 0 {
		add("c.number<?", f.Before)
	}
	limit := f.Limit
	if limit <= 0 || limit > maxCasesListed {
		limit = 100
	}
	args = append(args, limit)
	rows, err := m.DB.Query(ctx, `SELECT `+caseColumns+caseFrom+` WHERE `+strings.Join(where, " AND ")+
		` ORDER BY c.status='closed', c.number DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Case{}
	var envs [][]string
	for rows.Next() {
		c, e, err := scanCase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
		envs = append(envs, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	m.fillCases(ctx, v, out, envs)
	return out, nil
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// fillCases adds Server and people names, Overdue and Can.
func (m *Module) fillCases(ctx context.Context, v caseViewer, list []Case, envs [][]string) {
	names := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments`); err == nil {
		for rows.Next() {
			var id, n string
			if rows.Scan(&id, &n) == nil {
				names[id] = n
			}
		}
		rows.Close()
	}
	people := map[string]string{}
	ids := []string{}
	for _, c := range list {
		for _, p := range c.SharedWith {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) > 0 {
		if rows, err := m.DB.Query(ctx, `SELECT id::text,username FROM users WHERE id::text=ANY($1)`, ids); err == nil {
			for rows.Next() {
				var id, n string
				if rows.Scan(&id, &n) == nil {
					people[id] = n
				}
			}
			rows.Close()
		}
	}
	s, _ := m.CaseSettings(ctx)
	now := m.now()
	for i := range list {
		c := &list[i]
		for _, id := range envs[i] {
			if n, ok := names[id]; ok {
				c.Servers = append(c.Servers, CaseServer{ID: id, Name: n})
			}
		}
		sort.Slice(c.Servers, func(a, b int) bool { return c.Servers[a].Name < c.Servers[b].Name })
		for j := range c.SharedWith {
			c.SharedWith[j].Name = people[c.SharedWith[j].ID]
			if c.SharedWith[j].Name == "" {
				c.SharedWith[j].Name = c.SharedWith[j].ID
			}
		}
		c.Overdue = overdueOf(*c, now)
		if v.admin || v.worker || (c.AssigneeID != "" && c.AssigneeID == v.id) {
			c.Can = append(c.Can, "edit")
			if s.Responses && c.Status != "closed" {
				c.Can = append(c.Can, "respond")
			}
		}
	}
}

// overdueOf says which target of an open Case has passed.
func overdueOf(c Case, now time.Time) string {
	if c.Status == "closed" {
		return ""
	}
	if c.RespondedAt == nil && c.RespondBy != nil && now.After(*c.RespondBy) {
		return "respond"
	}
	if c.ResolveBy != nil && now.After(*c.ResolveBy) {
		return "resolve"
	}
	return ""
}

// readCase reads one Case the viewer may see, with its items; ref is its
// ID or number (CASE-12 or 12).
func (m *Module) readCase(ctx context.Context, v caseViewer, ref string) (Case, error) {
	f := caseFilter{Status: "all", Limit: 1}
	ref = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(ref)), "CASE-")
	if n, err := strconv.ParseInt(ref, 10, 64); err == nil {
		f.Number = n
	} else if isUUID(ref) {
		f.ID = strings.ToLower(ref)
	} else {
		return Case{}, errNoCase
	}
	list, err := m.readCases(ctx, v, f)
	if err != nil {
		return Case{}, err
	}
	if len(list) == 0 {
		return Case{}, errNoCase
	}
	c := list[0]
	c.Items, err = m.caseItems(ctx, c.ID)
	return c, err
}

var errNoCase = errors.New("No such Case")

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool { return uuidPattern.MatchString(s) }

func (m *Module) caseItems(ctx context.Context, id string) ([]CaseItem, error) {
	rows, err := m.DB.Query(ctx, `SELECT i.id,i.kind,i.source,i.ref,COALESCE(i.environment_id::text,''),COALESCE(e.name,''),i.title,i.body,i.data,i.samples,i.observed_at,i.done,
 i.file_id<>'',i.file_size,i.file_type,i.ip_truncated,i.created_at,i.created_by
 FROM sec_case_items i LEFT JOIN environments e ON e.id=i.environment_id WHERE i.case_id::text=$1 ORDER BY i.id LIMIT $2`, id, maxCaseItems+500)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CaseItem{}
	for rows.Next() {
		var it CaseItem
		var data, samples []byte
		var hasFile bool
		if err := rows.Scan(&it.ID, &it.Kind, &it.Source, &it.Ref, &it.EnvironmentID, &it.Server, &it.Title, &it.Body, &data, &samples, &it.ObservedAt, &it.Done,
			&hasFile, &it.FileSize, &it.FileType, &it.Truncated, &it.CreatedAt, &it.CreatedBy); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(data, &it.Data)
		if it.Data == nil {
			it.Data = map[string]string{}
		}
		_ = json.Unmarshal(samples, &it.Samples)
		if hasFile {
			it.FileName = it.Data["fileName"]
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// newItem is an item to insert.
type newItem struct {
	Kind, Source, Ref, Env, Title, Body string
	Data                                map[string]string
	Samples                             []map[string]string
	ObservedAt                          *time.Time
	FileID                              string
	FileSize                            int64
	FileType                            string
	Truncated                           bool
}

// addItem inserts an item, ties the Case to its Server and touches it.
func addItem(ctx context.Context, tx pgx.Tx, caseID, by string, now time.Time, it newItem) error {
	if it.Data == nil {
		it.Data = map[string]string{}
	}
	if it.Samples == nil {
		it.Samples = []map[string]string{}
	}
	var env any
	if it.Env != "" {
		env = it.Env
	}
	data, _ := json.Marshal(it.Data)
	samples, _ := json.Marshal(it.Samples)
	if _, err := tx.Exec(ctx, `INSERT INTO sec_case_items(case_id,kind,source,ref,environment_id,title,body,data,samples,observed_at,file_id,file_size,file_type,ip_truncated,created_at,created_by)
 VALUES($1::uuid,$2,$3,$4,$5::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		caseID, it.Kind, it.Source, it.Ref, env, clip(it.Title, 500), clip(it.Body, maxNoteChars), data, samples, it.ObservedAt, it.FileID, it.FileSize, it.FileType, it.Truncated, now, by); err != nil {
		return err
	}
	if it.Env != "" {
		if _, err := tx.Exec(ctx, `UPDATE sec_cases SET environments=array_append(environments,$2::uuid) WHERE id::text=$1 AND NOT $2::uuid=ANY(environments)`, caseID, it.Env); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE sec_cases SET updated_at=$2,updated_by=$3 WHERE id::text=$1`, caseID, now, by)
	return err
}

// activity records a change on the timeline.
func activity(ctx context.Context, tx pgx.Tx, caseID, by string, now time.Time, text string) error {
	return addItem(ctx, tx, caseID, by, now, newItem{Kind: "activity", Title: text})
}

// itemCount is how many items a Case has.
func itemCount(ctx context.Context, tx pgx.Tx, caseID string) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM sec_case_items WHERE case_id::text=$1`, caseID).Scan(&n)
	return n, err
}

// slaTimes are the targets of a Case opened at, for its severity.
func slaTimes(s CaseSettings, severity string, opened time.Time) (respond, resolve *time.Time) {
	t := s.SLA[severity]
	if t.RespondHours > 0 {
		x := opened.Add(time.Duration(t.RespondHours) * time.Hour)
		respond = &x
	}
	if t.ResolveHours > 0 {
		x := opened.Add(time.Duration(t.ResolveHours) * time.Hour)
		resolve = &x
	}
	return
}

// insertCase creates a Case and returns its ID and number.
func (m *Module) insertCase(ctx context.Context, tx pgx.Tx, c Case, envs []string, autoKey, by string, now time.Time) (string, int64, error) {
	s, _ := m.CaseSettings(ctx)
	respond, resolve := slaTimes(s, c.Severity, now)
	id := platform.ID()
	if envs == nil {
		envs = []string{}
	}
	shared := []string{}
	for _, p := range c.SharedWith {
		shared = append(shared, p.ID)
	}
	tags, _ := json.Marshal(c.Tags)
	var rule any
	if c.RuleID != "" {
		rule = c.RuleID
	}
	var number int64
	err := tx.QueryRow(ctx, `INSERT INTO sec_cases(id,title,summary,severity,status,assignee_id,environments,shared_with,tags,rule_id,auto_key,respond_by,resolve_by,created_at,created_by,updated_at,updated_by)
 VALUES($1,$2,$3,$4,'new',$5,$6::uuid[],$7,$8,$9::uuid,$10,$11,$12,$13,$14,$13,$14) RETURNING number`,
		id, c.Title, c.Summary, c.Severity, c.AssigneeID, envs, shared, tags, rule, autoKey, respond, resolve, now, by).Scan(&number)
	return id, number, err
}

// caseFromHit opens or adds to a Case for a rule's new hit, inside the
// transaction that records the hit (mode open or append).
func (m *Module) caseFromHit(ctx context.Context, tx pgx.Tx, r *ruleRun, h *hit, detectionID int64, samples []map[string]string, now time.Time) error {
	mode := r.Case
	if mode != "open" && mode != "append" {
		return nil
	}
	autoKey := "rule:" + r.ID + ":" + h.Env
	var caseID string
	if mode == "append" {
		err := tx.QueryRow(ctx, `SELECT id::text FROM sec_cases WHERE auto_key=$1 AND status<>'closed' ORDER BY number DESC LIMIT 1 FOR UPDATE`, autoKey).Scan(&caseID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if caseID != "" {
			if n, err := itemCount(ctx, tx, caseID); err != nil || n >= maxCaseItems {
				return err
			}
		}
	}
	if caseID == "" {
		// A noisy rule (one Case per Server or per hit) stops opening Cases
		// at a daily cap; its detections and alerts still record each hit.
		var opened int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM sec_cases WHERE rule_id::text=$1 AND created_by='detections' AND created_at>$2`,
			r.ID, now.Add(-24*time.Hour)).Scan(&opened); err != nil {
			return err
		}
		if opened >= maxRuleCasesPerDay {
			r.casesCapped = true
			return nil
		}
		title := r.Name
		if h.Server != "" {
			title += " on " + h.Server
		}
		envs := []string{}
		if h.Env != "" {
			envs = append(envs, h.Env)
		}
		var err error
		caseID, _, err = m.insertCase(ctx, tx, Case{Title: clip(title, 200), Severity: r.Severity, Tags: r.Tags, RuleID: r.ID,
			Summary: "Opened by the detection rule " + r.Name + "."}, envs, autoKey, "detections", now)
		if err != nil {
			return err
		}
		if err = activity(ctx, tx, caseID, "detections", now, "Opened by the rule "+r.Name); err != nil {
			return err
		}
		h.opened = caseID
	}
	return addItem(ctx, tx, caseID, "detections", now, detectionItem(Detection{ID: detectionID, RuleName: r.Name, Severity: r.Severity, Source: r.c.def.Source,
		EnvironmentID: h.Env, Server: h.Server, Group: h.Group, Count: h.Count, FirstAt: h.First, LastAt: h.Last, Samples: samples}))
}

// detectionItem is the copy of a hit kept on a Case.
func detectionItem(d Detection) newItem {
	data := map[string]string{"rule": d.RuleName, "severity": d.Severity, "count": strconv.Itoa(d.Count),
		"firstAt": d.FirstAt.UTC().Format(time.RFC3339), "lastAt": d.LastAt.UTC().Format(time.RFC3339)}
	for k, v := range d.Group {
		data["group."+k] = v
	}
	samples := d.Samples
	if samples == nil {
		samples = []map[string]string{}
	}
	for _, s := range samples {
		redactSample(s)
	}
	at := d.LastAt
	title := d.RuleName
	if d.Server != "" {
		title += " on " + d.Server
	}
	return newItem{Kind: "detection", Source: d.Source, Ref: strconv.FormatInt(d.ID, 10), Env: d.EnvironmentID, Title: title, Data: data, Samples: samples, ObservedAt: &at, Truncated: d.Truncated}
}

// freeText are the fields of copied records that hold free text, where
// credentials are masked.
var freeText = []string{"body", "path", "userAgent", "resource", "detail", "message", "title"}

// redactSample masks what looks like a credential in a copied record's
// free text, keeping hashes and addresses.
func redactSample(s map[string]string) {
	for _, f := range freeText {
		if v := s[f]; v != "" {
			s[f] = search.RedactText(v)
		}
	}
}

// maskCaseItem truncates the addresses of an item, like the event store's.
func maskCaseItem(source string, data map[string]string, samples []map[string]string, title, body string) (string, string) {
	if source != "" {
		maskSample(source, data)
	}
	for k, v := range data {
		if !strings.HasPrefix(k, "group.") && k != "value" && k != "message" {
			continue
		}
		if _, err := netip.ParsePrefix(v); err == nil {
			data[k] = maskAddress(v)
		} else if _, err := netip.ParseAddr(v); err == nil {
			data[k] = maskAddress(v)
		} else {
			data[k] = maskFree(v)
		}
	}
	for _, s := range samples {
		if source != "" {
			maskSample(source, s)
		}
	}
	return maskFree(title), maskFree(body)
}

// maskFree truncates the addresses in free text, leaving ranges (an
// address followed by a slash) as they are, so masking twice changes
// nothing.
func maskFree(s string) string {
	locs := addrInText.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, l := range locs {
		b.WriteString(s[last:l[0]])
		a := s[l[0]:l[1]]
		if _, err := netip.ParseAddr(a); err == nil && !(l[1] < len(s) && s[l[1]] == '/') {
			a = maskAddress(a)
		}
		b.WriteString(a)
		last = l[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// truncateCases cuts the addresses of Case items observed before cutoff
// (notes and indicators by when they were added), like hits and events.
// Uploads are never opened, so they are kept as they were uploaded.
func (m *Module) truncateCases(ctx context.Context, cutoff time.Time) (int, error) {
	done := 0
	for {
		rows, err := m.DB.Query(ctx, `SELECT id,source,title,body,data,samples FROM sec_case_items
 WHERE NOT ip_truncated AND kind<>'upload' AND COALESCE(observed_at,created_at) < $1 ORDER BY id LIMIT 500`, cutoff)
		if err != nil {
			return done, err
		}
		type item struct {
			id            int64
			title, body   string
			data, samples []byte
		}
		var items []item
		for rows.Next() {
			var it item
			var source string
			var d, s []byte
			if err := rows.Scan(&it.id, &source, &it.title, &it.body, &d, &s); err != nil {
				rows.Close()
				return done, err
			}
			var data map[string]string
			var samples []map[string]string
			_ = json.Unmarshal(d, &data)
			_ = json.Unmarshal(s, &samples)
			if data == nil {
				data = map[string]string{}
			}
			if samples == nil {
				samples = []map[string]string{}
			}
			it.title, it.body = maskCaseItem(source, data, samples, it.title, it.body)
			it.data, _ = json.Marshal(data)
			it.samples, _ = json.Marshal(samples)
			items = append(items, it)
		}
		rows.Close()
		if len(items) == 0 {
			return done, nil
		}
		for _, it := range items {
			if _, err := m.DB.Exec(ctx, `UPDATE sec_case_items SET title=$2,body=$3,data=$4,samples=$5,ip_truncated=true WHERE id=$1`, it.id, it.title, it.body, it.data, it.samples); err != nil {
				return done, err
			}
			done++
		}
	}
}

// caseUpkeep truncates addresses, removes closed Cases past their keeping
// time with their uploads, and raises or resolves overdue alerts.
func (m *Module) caseUpkeep(ctx context.Context) error {
	_, fullIPDays := m.retention(ctx)
	now := m.now()
	if _, err := m.truncateCases(ctx, now.Add(-time.Duration(fullIPDays)*24*time.Hour)); err != nil {
		return err
	}
	s, err := m.CaseSettings(ctx)
	if err != nil {
		return err
	}
	cutoff := now.Add(-time.Duration(s.KeepClosedDays) * 24 * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT i.file_id FROM sec_case_items i JOIN sec_cases c ON c.id=i.case_id WHERE c.status='closed' AND c.closed_at < $1 AND i.file_id<>''`, cutoff)
	if err != nil {
		return err
	}
	var files []string
	for rows.Next() {
		var f string
		if rows.Scan(&f) == nil {
			files = append(files, f)
		}
	}
	rows.Close()
	if m.Files != nil {
		for _, f := range files {
			_ = m.Files.Forget(ctx, f)
		}
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM sec_cases WHERE status='closed' AND closed_at < $1`, cutoff)
	if err != nil {
		return err
	}
	if n := tag.RowsAffected(); n > 0 {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "retention", Action: "cases.retention", Resource: "sec_cases", Outcome: "success",
			Details: map[string]any{"removed": n, "keepClosedDays": s.KeepClosedDays}})
	}
	return m.caseDeadlines(ctx)
}

// caseDeadlines raises an alert for each open Case whose target passed,
// and resolves it once the Case responds or closes.
func (m *Module) caseDeadlines(ctx context.Context) error {
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT `+caseColumns+caseFrom+` WHERE c.overdue<>'' OR (c.status<>'closed' AND ((c.responded_at IS NULL AND c.respond_by < $1) OR c.resolve_by < $1)) LIMIT 1000`, now)
	if err != nil {
		return err
	}
	var list []Case
	var envs [][]string
	for rows.Next() {
		c, e, err := scanCase(rows)
		if err != nil {
			rows.Close()
			return err
		}
		list = append(list, c)
		envs = append(envs, e)
	}
	rows.Close()
	for i, c := range list {
		want := overdueOf(c, now)
		if want == c.Overdue {
			continue
		}
		if _, err := m.DB.Exec(ctx, `UPDATE sec_cases SET overdue=$2 WHERE id::text=$1`, c.ID, want); err != nil {
			return err
		}
		key := "security_case_overdue:" + c.ID
		if want == "" {
			if m.Resolve != nil {
				_ = m.Resolve(ctx, key, "CASE-"+strconv.FormatInt(c.Number, 10)+" is no longer overdue")
			}
			continue
		}
		if m.Raise == nil {
			continue
		}
		what := "has not been responded to"
		if want == "resolve" {
			what = "is past its resolution target"
		}
		e := alerts.Event{Key: key, Type: alerts.SecurityCaseOverdue, Level: alertLevel(c.Severity),
			Title: fmt.Sprintf("Case CASE-%d is overdue", c.Number), Message: fmt.Sprintf("CASE-%d %s %s", c.Number, c.Title, what),
			Details: map[string]string{"case": "CASE-" + strconv.FormatInt(c.Number, 10), "severity": c.Severity, "target": want}}
		// A Case of one Server routes like that Server's alerts.
		if len(envs[i]) == 1 {
			e.EnvironmentID = envs[i][0]
			e.ResourceKind, e.ResourceID = "environment", envs[i][0]
		}
		if err := m.Raise(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// validIndicator checks an indicator's value.
func validIndicator(typ, value string) (string, error) {
	value = strings.TrimSpace(value)
	switch typ {
	case "ip":
		if a, err := netip.ParseAddr(value); err == nil {
			return a.Unmap().String(), nil
		}
		if p, err := netip.ParsePrefix(value); err == nil {
			return p.Masked().String(), nil
		}
		return "", errors.New("Give an IP address or range, such as 203.0.113.5 or 203.0.113.0/24")
	case "host":
		if len(value) == 0 || len(value) > 253 || strings.ContainsAny(value, " \t\r\n/\\") {
			return "", errors.New("Give a host name of up to 253 characters")
		}
		return strings.ToLower(value), nil
	case "user":
		if len(value) == 0 || len(value) > 200 || strings.ContainsAny(value, "\r\n\x00") {
			return "", errors.New("Give a user name of up to 200 characters")
		}
		return value, nil
	case "server":
		if !isUUID(value) {
			return "", errors.New("Choose a Server")
		}
		return strings.ToLower(value), nil
	}
	return "", errors.New("An indicator is an ip, host, user or server")
}

// statusLabel is a status as the timeline names it.
func statusLabel(s string) string {
	switch s {
	case "new":
		return "New"
	case "investigating":
		return "Investigating"
	case "contained":
		return "Contained"
	case "closed":
		return "Closed"
	}
	return s
}
