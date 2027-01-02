package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Priorities and Resolutions are the built-in lists; choices.go holds what
// a tenant makes of them.
var (
	Priorities  = []string{"highest", "high", "medium", "low", "lowest"}
	Resolutions = []string{"done", "wont_do", "duplicate", "cannot_reproduce"}
	// Sizes are T-shirt estimates, smallest first.
	Sizes = []string{"xs", "s", "m", "l", "xl", "xxl"}
)

// IssueRow is an issue in a list.
type IssueRow struct {
	ID             string     `json:"id"`
	Key            string     `json:"key"`
	ProjectID      string     `json:"projectId"`
	Summary        string     `json:"summary"`
	TypeID         string     `json:"typeId"`
	TypeName       string     `json:"typeName"`
	TypeIcon       string     `json:"typeIcon"`
	TypeLevel      int        `json:"typeLevel"`
	StatusID       string     `json:"statusId"`
	StatusName     string     `json:"statusName"`
	StatusCategory string     `json:"statusCategory"`
	Resolution     string     `json:"resolution"`
	Priority       string     `json:"priority"`
	AssigneeID     string     `json:"assigneeId"`
	AssigneeName   string     `json:"assigneeName"`
	Labels         []string   `json:"labels"`
	DueDate        *string    `json:"dueDate"`
	ParentID       string     `json:"parentId"`
	StoryPoints    *float64   `json:"storyPoints"`
	Size           string     `json:"size"`
	SprintID       string     `json:"sprintId"`
	Rank           string     `json:"rank"`
	Flagged        bool       `json:"flagged"`
	Revision       int        `json:"revision"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	DeletedAt      *time.Time `json:"deletedAt,omitempty"`
	// Extra and Custom hold the columns a list asked for that are not above:
	// text by column name, and custom field values by field ID.
	Extra  map[string]string          `json:"extra,omitempty"`
	Custom map[string]json.RawMessage `json:"custom,omitempty"`
}

// Issue is one issue with every field the caller may see.
type Issue struct {
	IssueRow
	ProjectKey string `json:"projectKey"`
	// RequestTypeID names the service desk request type of a request
	// raised on the portal; empty for other issues.
	RequestTypeID string `json:"requestTypeId"`
	// StartDate is when work on the issue is planned to start (the
	// timeline); empty when not planned.
	StartDate    string `json:"startDate"`
	Description  string `json:"description"`
	ReporterID   string `json:"reporterId"`
	ReporterName string `json:"reporterName"`
	// ReporterCustomer marks a reporter who is a customer.
	ReporterCustomer bool `json:"reporterCustomer"`
	// SprintName names the issue's sprint, empty for none.
	SprintName         string                     `json:"sprintName"`
	ComponentIDs       []string                   `json:"componentIds"`
	FixVersionIDs      []string                   `json:"fixVersionIds"`
	AffectedVersionIDs []string                   `json:"affectedVersionIds"`
	OriginalEstimate   *int                       `json:"originalEstimate"`
	RemainingEstimate  *int                       `json:"remainingEstimate"`
	TimeSpent          int                        `json:"timeSpent"`
	Votes              int                        `json:"votes"`
	ResolvedAt         *time.Time                 `json:"resolvedAt"`
	Fields             map[string]json.RawMessage `json:"fields"`
	Parent             *IssueRow                  `json:"parent"`
	Children           []IssueRow                 `json:"children"`
	Can                []string                   `json:"can"`
	Watching           bool                       `json:"watching"`
	Voted              bool                       `json:"voted"`
	Archived           bool                       `json:"archived"`
	// FlagNote says why a flagged issue is stuck.
	FlagNote string `json:"flagNote"`
	// ArchivedAt is when the issue itself was archived; archived is true for
	// an issue of an archived project too.
	ArchivedAt *time.Time `json:"archivedAt"`
	// SecurityID is the issue's security level, empty for none.
	SecurityID   string `json:"securityId"`
	SecurityName string `json:"securityName"`
	// Hidden says a change took the issue out of the caller's sight: only
	// its ID is answered.
	Hidden bool `json:"hidden,omitempty"`
}

// IssueInput creates an issue. parentId is the parent's ID or key;
// fields are custom field values by field ID.
type IssueInput struct {
	ProjectID          string                     `json:"projectId"`
	TypeID             string                     `json:"typeId"`
	Summary            string                     `json:"summary"`
	Description        string                     `json:"description"`
	Priority           string                     `json:"priority"`
	AssigneeID         string                     `json:"assigneeId"`
	Labels             []string                   `json:"labels"`
	ComponentIDs       []string                   `json:"componentIds"`
	FixVersionIDs      []string                   `json:"fixVersionIds"`
	AffectedVersionIDs []string                   `json:"affectedVersionIds"`
	StartDate          *string                    `json:"startDate"`
	DueDate            *string                    `json:"dueDate"`
	OriginalEstimate   *int                       `json:"originalEstimate"`
	StoryPoints        *float64                   `json:"storyPoints"`
	ParentID           string                     `json:"parentId"`
	Fields             map[string]json.RawMessage `json:"fields"`
	// SprintID puts the issue in a sprint of the project that is not
	// closed; it needs Edit Issues, and Manage Sprints for a started one.
	SprintID string `json:"sprintId"`
	// SecurityID sets the security level. Without it the issue takes its
	// parent's, or the project's default; none asks for no level.
	SecurityID string `json:"securityId"`
	// Workspace is the id of the workspace it is created in, when that is
	// not Work: it lists there too.
	Workspace string `json:"workspace,omitempty"`
}

// IssueUpdate changes the fields it names, from the issue's current
// revision. An empty dueDate, assigneeId, parentId or size clears it; an
// estimate or storyPoints of -1 clears it; a null custom field value
// clears it; an empty securityId takes the security level away.
type IssueUpdate struct {
	Revision           int                        `json:"revision"`
	TypeID             *string                    `json:"typeId"`
	Summary            *string                    `json:"summary"`
	Description        *string                    `json:"description"`
	Priority           *string                    `json:"priority"`
	AssigneeID         *string                    `json:"assigneeId"`
	ReporterID         *string                    `json:"reporterId"`
	Labels             *[]string                  `json:"labels"`
	ComponentIDs       *[]string                  `json:"componentIds"`
	FixVersionIDs      *[]string                  `json:"fixVersionIds"`
	AffectedVersionIDs *[]string                  `json:"affectedVersionIds"`
	DueDate            *string                    `json:"dueDate"`
	StartDate          *string                    `json:"startDate"`
	OriginalEstimate   *int                       `json:"originalEstimate"`
	RemainingEstimate  *int                       `json:"remainingEstimate"`
	ParentID           *string                    `json:"parentId"`
	StoryPoints        *float64                   `json:"storyPoints"`
	Size               *string                    `json:"size"`
	Fields             map[string]json.RawMessage `json:"fields"`
	SecurityID         *string                    `json:"securityId"`
}

// TransitionInput uses a transition: transition is its ID; statusId
// instead picks the first usable transition to that status. fields are
// custom field values to set with it, comment an internal comment.
type TransitionInput struct {
	Transition string                     `json:"transition"`
	StatusID   string                     `json:"statusId"`
	Resolution string                     `json:"resolution"`
	Revision   int                        `json:"revision"`
	Fields     map[string]json.RawMessage `json:"fields"`
	Comment    string                     `json:"comment"`
}

// IssuePage is a page of issues.
type IssuePage struct {
	Items  []IssueRow `json:"items"`
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
	Limit  int        `json:"limit"`
}

// Change is one entry of an issue's history.
type Change struct {
	Field     string    `json:"field"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	ActorID   string    `json:"actorId"`
	ActorName string    `json:"actorName"`
	At        time.Time `json:"at"`
}

// MyWork is the caller's own issues.
type MyWork struct {
	Assigned []IssueRow `json:"assigned"`
	Watching []IssueRow `json:"watching"`
	Recent   []IssueRow `json:"recent"`
}

const rowColumns = `i.id::text,i.key,i.project_id::text,i.summary,i.type_id::text,t.name,t.icon,t.level,i.status_id::text,s.name,s.category,i.resolution,i.priority,
 i.assignee_id,i.assignee_name,i.labels,to_char(i.due_date,'YYYY-MM-DD'),COALESCE(i.parent_id::text,''),i.story_points::float8,i.size,COALESCE(i.sprint_id::text,''),i.rank,
 i.flagged_at IS NOT NULL,i.revision,i.created_at,i.updated_at,i.deleted_at`

const rowJoins = ` FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id`

func scanRow(row pgx.Row) (IssueRow, error) {
	var x IssueRow
	err := row.Scan(&x.ID, &x.Key, &x.ProjectID, &x.Summary, &x.TypeID, &x.TypeName, &x.TypeIcon, &x.TypeLevel, &x.StatusID, &x.StatusName, &x.StatusCategory,
		&x.Resolution, &x.Priority, &x.AssigneeID, &x.AssigneeName, &x.Labels, &x.DueDate, &x.ParentID, &x.StoryPoints, &x.Size, &x.SprintID, &x.Rank, &x.Flagged, &x.Revision, &x.CreatedAt, &x.UpdatedAt, &x.DeletedAt)
	if x.Labels == nil {
		x.Labels = []string{}
	}
	return x, err
}

func collectRows(rows pgx.Rows, err error) ([]IssueRow, error) {
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (IssueRow, error) { return scanRow(row) })
	if out == nil {
		out = []IssueRow{}
	}
	return out, err
}

// issueRef is an issue as access checks need it.
type issueRef struct {
	id, key, projectID, typeID, statusID, assigneeID, reporterID, securityID string
	revision                                                                 int
	deleted, archived                                                        bool
}

// issue finds an issue by ID or key and decides the caller's permissions
// in its project. An issue they may not browse is not found; one in the
// trash is found only by those who may delete (and so restore) it.
func (m *Module) issue(ctx context.Context, v Viewer, ref string) (issueRef, projectRow, Can, error) {
	var x issueRef
	t := tenantOf(ctx)
	ref = strings.TrimSpace(ref)
	where := ""
	switch {
	case uuidPattern.MatchString(ref):
		where = "id::text=$2"
	case issueKeyPat.MatchString(strings.ToUpper(ref)):
		// A moved issue keeps answering to the keys it had.
		where, ref = "(key=$2 OR id IN (SELECT issue_id FROM work_issue_keys WHERE tenant_id=$1 AND old_key=$2))", strings.ToUpper(ref)
	default:
		return x, projectRow{}, nil, errNotFound
	}
	var deletedAt *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT id::text,key,project_id::text,type_id::text,status_id::text,assignee_id,reporter_id,COALESCE(security_id::text,''),revision,deleted_at,archived_at IS NOT NULL FROM work_issues WHERE tenant_id=$1 AND `+where,
		t, ref).Scan(&x.id, &x.key, &x.projectID, &x.typeID, &x.statusID, &x.assigneeID, &x.reporterID, &x.securityID, &x.revision, &deletedAt, &x.archived); err != nil {
		return x, projectRow{}, nil, errNotFound
	}
	x.deleted = deletedAt != nil
	p, can, err := m.project(ctx, v, x.projectID)
	if err != nil {
		return x, p, nil, err
	}
	if x.deleted && !can.OnIssue(v, p.rules, x.reporterID, x.assigneeID)["delete"] {
		return x, p, nil, errNotFound
	}
	if !v.seesIssue(x.securityID, x.assigneeID, x.reporterID) {
		return x, p, nil, errNotFound
	}
	return x, p, can.OnIssue(v, p.rules, x.reporterID, x.assigneeID), nil
}

// writable refuses changes to issues in the trash and in archived projects.
func writable(x issueRef, p projectRow) error {
	if x.deleted {
		return refuse(409, "The issue is in the trash; restore it first")
	}
	if p.ArchivedAt != nil {
		return refuse(409, "The project is archived; restore it first")
	}
	if x.archived {
		return refuse(409, "The issue is archived; bring it back first")
	}
	return nil
}

func (m *Module) listIssues(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Issues")
		return
	}
	v := m.viewer(r)
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Issues")
		return
	}
	q := r.URL.Query()
	trash := q.Get("trash") == "true"
	var ids []string
	for id, c := range cans {
		if !trash || c["delete"] {
			ids = append(ids, id)
		}
	}
	if ref := q.Get("project"); ref != "" {
		p, _, err := m.project(ctx, v, ref)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		if slices.Contains(ids, p.ID) {
			ids = []string{p.ID}
		} else {
			ids = nil
		}
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 || offset > 100000 {
		offset = 0
	}
	// The caller's projects are named in the query itself: issues of other
	// projects are never read for them.
	args := []any{tenantOf(ctx), ids}
	cond := []string{"i.tenant_id=$1", "i.project_id=ANY($2::uuid[])", v.sees("i")}
	add := func(c string, a any) {
		args = append(args, a)
		cond = append(cond, strings.ReplaceAll(c, "?", "$"+strconv.Itoa(len(args))))
	}
	if trash {
		cond = append(cond, "i.deleted_at IS NOT NULL")
	} else {
		cond = append(cond, "i.deleted_at IS NULL")
		// Archived issues are listed only when asked for.
		if q.Get("archived") == "true" {
			cond = append(cond, "i.archived_at IS NOT NULL")
		} else {
			cond = append(cond, "i.archived_at IS NULL")
		}
	}
	if id := q.Get("workspace"); id != "" {
		if err := madeIn(id); err != nil {
			fail(w, err, "Issues")
			return
		}
		in, more := m.inWorkspace(ctx, id, len(args)+1)
		args, cond = append(args, more...), append(cond, in)
	}
	if q.Get("flagged") == "true" {
		cond = append(cond, "i.flagged_at IS NOT NULL")
	}
	if text := strings.TrimSpace(q.Get("q")); text != "" {
		text = Cut(text, 200)
		if issueKeyPat.MatchString(strings.ToUpper(text)) {
			add("i.key=?", strings.ToUpper(text))
		} else {
			add("i.search @@ plainto_tsquery('simple',?)", text)
		}
	}
	switch a := q.Get("assignee"); {
	case a == "me":
		add("i.assignee_id=?", v.UserID)
	case a == "none":
		cond = append(cond, "i.assignee_id=''")
	case a != "":
		add("i.assignee_id=?", a)
	}
	if s := q.Get("status"); s != "" {
		if !uuidPattern.MatchString(s) {
			s = "00000000-0000-0000-0000-000000000000"
		}
		add("i.status_id=?::uuid", s)
	}
	byStatus := false
	switch c := q.Get("category"); c {
	case "todo", "in_progress", "done":
		add("s.category=?", c)
		byStatus = true
	case "open":
		cond = append(cond, "s.category<>'done'")
		byStatus = true
	}
	if t := q.Get("type"); t != "" {
		if !uuidPattern.MatchString(t) {
			t = "00000000-0000-0000-0000-000000000000"
		}
		add("i.type_id=?::uuid", t)
	}
	if l := q.Get("label"); l != "" {
		add("?=ANY(i.labels)", l)
	}
	if pr := q.Get("priority"); pr != "" {
		add("i.priority=?", pr)
	}
	if p := q.Get("parent"); p != "" {
		kin, err := m.kin(ctx, v)
		if err != nil {
			fail(w, err, "Issues")
			return
		}
		add("i.parent_id IN (SELECT x.id FROM work_issues x WHERE x.tenant_id=$1 AND (x.key=upper(?) OR x.id::text=?) AND "+kin("x")+")", p)
	}
	if q.Get("watching") == "true" {
		add("EXISTS(SELECT 1 FROM work_watchers wt WHERE wt.tenant_id=$1 AND wt.issue_id=i.id AND wt.user_id=?)", v.UserID)
	}
	order := "i.updated_at DESC,i.id"
	switch q.Get("sort") {
	case "created":
		order = "i.created_at DESC,i.id"
	case "key":
		order = "i.project_id,i.number"
	case "priority":
		order = m.byPriority(ctx) + ",i.updated_at DESC,i.id"
	case "due":
		order = "i.due_date NULLS LAST,i.id"
	}
	chosen, sorted := m.sortOf(ctx, q.Get("sort"), q.Get("dir"))
	if chosen != "" {
		order = chosen
	}
	group := q.Get("group")
	order = m.grouped(ctx, group, order)
	where := " WHERE " + strings.Join(cond, " AND ")
	// The page is chosen from the issues alone, so the newest-first and
	// key indexes serve it; statuses are joined only when a condition
	// names one. The page's rows are then read whole (WMI-1898).
	from := ` FROM work_issues i`
	if byStatus || sorted == "status" || group == "status" {
		from += ` JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id`
	}
	if sorted == "type" || group == "type" {
		from += ` JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id`
	}
	var total int
	if err := m.DB.QueryRow(ctx, `SELECT count(*)`+from+where, args...).Scan(&total); err != nil {
		fail(w, err, "Issues")
		return
	}
	args = append(args, limit, offset)
	rows, err := m.DB.Query(ctx, `SELECT i.id::text`+from+where+` ORDER BY `+order+fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		fail(w, err, "Issues")
		return
	}
	pageIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Issues")
		return
	}
	items, err := collectRows(m.DB.Query(ctx, `SELECT `+rowColumns+rowJoins+` WHERE i.tenant_id=$1 AND i.id=ANY($2::uuid[])`, tenantOf(ctx), pageIDs))
	if err == nil {
		at := make(map[string]int, len(pageIDs))
		for n, id := range pageIDs {
			at[id] = n
		}
		slices.SortFunc(items, func(a, b IssueRow) int { return at[a.ID] - at[b.ID] })
		err = m.addColumns(ctx, v, items, columnsOf(q.Get("columns")))
	}
	if err != nil {
		fail(w, err, "Issues")
		return
	}
	platform.JSON(w, 200, IssuePage{Items: items, Total: total, Offset: offset, Limit: limit})
}

// load reads one issue with its fields, as the caller may see it.
func (m *Module) load(ctx context.Context, v Viewer, x issueRef, p projectRow, can Can) (Issue, error) {
	t := tenantOf(ctx)
	var is Issue
	row := m.DB.QueryRow(ctx, `SELECT `+rowColumns+`,i.description,i.reporter_id,i.reporter_name,
 COALESCE((SELECT array_agg(c::text) FROM unnest(i.component_ids) c),'{}'),COALESCE((SELECT array_agg(c::text) FROM unnest(i.fix_version_ids) c),'{}'),
 COALESCE((SELECT array_agg(c::text) FROM unnest(i.affected_version_ids) c),'{}'),i.original_estimate,i.remaining_estimate,i.time_spent,i.votes,i.revision,i.resolved_at,COALESCE(i.request_type_id::text,''),COALESCE(to_char(i.start_date,'YYYY-MM-DD'),''),
 COALESCE(i.security_id::text,''),COALESCE((SELECT l.name FROM work_security_levels l WHERE l.id=i.security_id AND l.tenant_id=i.tenant_id),''),i.flag_note,i.archived_at,
 EXISTS(SELECT 1 FROM users u WHERE u.id::text=i.reporter_id AND to_jsonb(u)->>'kind'='customer'),
 COALESCE((SELECT s.name FROM work_sprints s WHERE s.id=i.sprint_id AND s.tenant_id=i.tenant_id),'')`+
		rowJoins+` WHERE i.tenant_id=$1 AND i.id::text=$2`, t, x.id)
	err := row.Scan(&is.ID, &is.Key, &is.ProjectID, &is.Summary, &is.TypeID, &is.TypeName, &is.TypeIcon, &is.TypeLevel, &is.StatusID, &is.StatusName, &is.StatusCategory,
		&is.Resolution, &is.Priority, &is.AssigneeID, &is.AssigneeName, &is.Labels, &is.DueDate, &is.ParentID, &is.StoryPoints, &is.Size, &is.SprintID, &is.Rank, &is.Flagged, &is.Revision, &is.CreatedAt, &is.UpdatedAt, &is.DeletedAt,
		&is.Description, &is.ReporterID, &is.ReporterName, &is.ComponentIDs, &is.FixVersionIDs, &is.AffectedVersionIDs, &is.OriginalEstimate, &is.RemainingEstimate,
		&is.TimeSpent, &is.Votes, &is.Revision, &is.ResolvedAt, &is.RequestTypeID, &is.StartDate, &is.SecurityID, &is.SecurityName, &is.FlagNote, &is.ArchivedAt, &is.ReporterCustomer, &is.SprintName)
	if err != nil {
		return is, err
	}
	if is.Labels == nil {
		is.Labels = []string{}
	}
	is.ProjectKey = p.Key
	is.Archived = p.ArchivedAt != nil || is.ArchivedAt != nil
	is.Can = can.List()
	is.Fields = map[string]json.RawMessage{}
	fields, err := m.fields(ctx)
	if err != nil {
		return is, err
	}
	rows, err := m.DB.Query(ctx, `SELECT field_id::text,value FROM work_field_values WHERE tenant_id=$1 AND issue_id::text=$2`, t, x.id)
	if err != nil {
		return is, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var val []byte
		if err := rows.Scan(&id, &val); err != nil {
			return is, err
		}
		if i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == id }); i >= 0 && fields[i].visible(can) {
			is.Fields[id] = val
		}
	}
	if err := rows.Err(); err != nil {
		return is, err
	}
	if calc, err := m.calculate(ctx, v, fields, func(f Field) bool { return f.visible(can) }, []string{x.id}); err != nil {
		return is, err
	} else {
		for id, val := range calc[x.id] {
			is.Fields[id] = val
		}
	}
	// An epic and its initiative may be of two projects.
	kin, err := m.kin(ctx, v)
	if err != nil {
		return is, err
	}
	if is.ParentID != "" {
		if par, err := scanRow(m.DB.QueryRow(ctx, `SELECT `+rowColumns+rowJoins+` WHERE i.tenant_id=$1 AND i.id::text=$2 AND i.deleted_at IS NULL AND `+kin("i"), t, is.ParentID)); err == nil {
			is.Parent = &par
		}
	}
	if is.Children, err = collectRows(m.DB.Query(ctx, `SELECT `+rowColumns+rowJoins+` WHERE i.tenant_id=$1 AND i.parent_id::text=$2 AND i.deleted_at IS NULL AND `+kin("i")+` ORDER BY i.project_id<>$3::uuid,i.project_id,i.number LIMIT 500`, t, x.id, x.projectID)); err != nil {
		return is, err
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_watchers WHERE tenant_id=$1 AND issue_id::text=$2 AND user_id=$3),EXISTS(SELECT 1 FROM work_votes WHERE tenant_id=$1 AND issue_id::text=$2 AND user_id=$3)`,
		t, x.id, v.UserID).Scan(&is.Watching, &is.Voted)
	return is, nil
}

func (m *Module) getIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	is, err := m.load(ctx, v, x, p, can)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if v.UserID != "" && r.URL.Query().Get("record") != "false" {
		t := tenantOf(ctx)
		_, _ = m.DB.Exec(ctx, `INSERT INTO work_recent(tenant_id,user_id,issue_id,viewed_at) VALUES($1,$2,$3,now()) ON CONFLICT(user_id,issue_id) DO UPDATE SET viewed_at=now()`, t, v.UserID, x.id)
		_, _ = m.DB.Exec(ctx, `DELETE FROM work_recent WHERE tenant_id=$1 AND user_id=$2 AND issue_id NOT IN (SELECT issue_id FROM work_recent WHERE tenant_id=$1 AND user_id=$2 ORDER BY viewed_at DESC LIMIT 50)`, t, v.UserID)
	}
	platform.JSON(w, 200, is)
}

// checked are the system values of an issue after validation.
type checked struct {
	typeID, typeName                          string
	level                                     int
	summary, description, priority            string
	assigneeID, assigneeName                  string
	labels                                    []string
	components, fixVersions, affectedVersions []string
	startDate, dueDate                        *string
	originalEstimate, remainingEstimate       *int
	storyPoints                               *float64
	parentID                                  *string
	// securityID is a chosen security level; openSecurity asks for none.
	securityID   *string
	openSecurity bool
	// portal says the request came from the portal: its text mentions no one.
	portal bool
	// reporter is the customer an agent raises a request for.
	reporter *Viewer
}

func (m *Module) checkType(ctx context.Context, p projectRow, typeID string) (IssueType, error) {
	types, err := m.issueTypes(ctx)
	if err != nil {
		return IssueType{}, err
	}
	for _, t := range types {
		if t.ID == typeID && !t.Archived && slices.Contains(p.IssueTypeIDs, t.ID) {
			return t, nil
		}
	}
	return IssueType{}, refuse(400, "The issue type is not enabled in this project")
}

// checkParent checks a parent for an issue at level: in the same project,
// not in the trash, one level above (a sub-task's parent is a standard
// issue). An epic's parent, or a higher one's, may be of another project
// that v may browse. It answers the parent's ID.
func (m *Module) checkParent(ctx context.Context, v Viewer, p projectRow, ref string, level int, self string) (string, error) {
	var id, project string
	var plevel int
	var deleted *time.Time
	err := m.DB.QueryRow(ctx, `SELECT i.id::text,i.project_id::text,t.level,i.deleted_at FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND (i.id::text=$2 OR i.key=upper($2))`, tenantOf(ctx), strings.TrimSpace(ref)).Scan(&id, &project, &plevel, &deleted)
	if err == nil && project != p.ID && level >= 1 {
		if x, home, _, e := m.issue(ctx, v, id); e != nil {
			err = e
		} else if home.ArchivedAt != nil || x.archived {
			return "", refuse(409, "The parent is archived; choose another one")
		}
	}
	if err != nil || deleted != nil || project != p.ID && level < 1 {
		if level >= 1 {
			return "", refuse(400, "The parent must be an issue you may see")
		}
		return "", refuse(400, "The parent must be an issue of the same project")
	}
	if id == self {
		return "", refuse(400, "An issue cannot be its own parent")
	}
	want := level + 1
	if level == -1 {
		want = 0
	}
	if plevel != want {
		return "", refuse(400, "The parent must be one level above the issue in the hierarchy")
	}
	return id, nil
}

func (m *Module) checkIDs(ctx context.Context, table, projectID string, ids []string, what string, current []string) ([]string, error) {
	ids = unique(ids)
	if len(ids) > 50 {
		return nil, refuse(400, "At most 50 "+what)
	}
	for _, id := range ids {
		if slices.Contains(current, id) {
			continue
		}
		var ok bool
		if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3 AND NOT archived)`,
			tenantOf(ctx), id, projectID).Scan(&ok) != nil || !ok {
			return nil, refuse(400, "Unknown "+what+" "+id)
		}
	}
	return ids, nil
}

func checkLabels(labels []string) ([]string, error) {
	labels = unique(labels)
	if len(labels) > 20 {
		return nil, refuse(400, "At most 20 labels")
	}
	for _, l := range labels {
		if !labelPattern.MatchString(l) {
			return nil, refuse(400, "Labels are letters, digits and _ . : / + - without spaces")
		}
	}
	return labels, nil
}

// Dates in Work fall between these years.
const (
	minYear = 1970
	maxYear = 2200
)

func checkDate(d *string) (*string, error) {
	if d == nil || *d == "" {
		return nil, nil
	}
	t, err := time.Parse("2006-01-02", *d)
	if err != nil {
		return nil, refuse(400, "Dates are written 2006-01-02")
	}
	if t.Year() < minYear || t.Year() > maxYear {
		return nil, refuse(400, "Dates are between 1970 and 2200")
	}
	return d, nil
}

func checkEstimate(e *int) (*int, error) {
	if e == nil || *e == -1 {
		return nil, nil
	}
	if *e < 0 || *e > 10000000 {
		return nil, refuse(400, "Estimates are whole minutes")
	}
	return e, nil
}

// assignable checks an assignee: a person who may browse the project.
func (m *Module) assignable(ctx context.Context, p projectRow, id string) (string, error) {
	if id == "" {
		return "", nil
	}
	name, ok := m.person(ctx, id)
	if !ok {
		return "", refuse(400, "The assignee is not a person here")
	}
	pu, ok := m.principal(ctx, id)
	if !ok {
		return "", refuse(400, "The assignee is not a person here")
	}
	pv := m.viewerOf(ctx, pu)
	if !Evaluate(pv, p.LeadID, p.rules)["browse"] {
		return "", refuse(400, "The assignee may not browse this project")
	}
	return name, nil
}

// fieldValues checks custom field values for an issue of a project and
// type. On create, missing values take their default and required ones
// must be there. It answers the values to write (nil clears).
func (m *Module) fieldValues(ctx context.Context, r *http.Request, p projectRow, typeID string, can Can, in map[string]json.RawMessage, create bool) (map[string]*stored, []Field, error) {
	fields, err := m.fields(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]*stored{}
	if len(in) > 100 {
		return nil, nil, refuse(400, "Too many fields")
	}
	for id, raw := range in {
		i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == id })
		if i < 0 || fields[i].Archived || !fields[i].appliesTo(p.ID, typeID) || !fields[i].visible(can) {
			return nil, nil, refuse(400, "Unknown field "+id)
		}
		f := fields[i]
		if !f.settable(can, create) {
			return nil, nil, refuse(403, "You may not change "+f.Name)
		}
		s, err := f.normalize(raw)
		if err != nil {
			return nil, nil, refuse(400, f.Name+": "+err.Error())
		}
		if s != nil {
			if err := m.checkRefs(ctx, r, p, f, s); err != nil {
				return nil, nil, err
			}
		}
		out[id] = s
	}
	if create {
		for _, f := range fields {
			if f.Archived || !f.appliesTo(p.ID, typeID) {
				continue
			}
			if _, given := out[f.ID]; given && out[f.ID] != nil {
				continue
			}
			if len(f.Default) > 0 {
				s, err := f.normalize(f.Default)
				if err == nil && s != nil {
					out[f.ID] = s
					continue
				}
			}
			if f.Required && f.settable(can, true) {
				return nil, nil, refuse(400, f.Name+" is required")
			}
		}
	}
	return out, fields, nil
}

// checkRefs checks that a value naming another row names one the caller
// may see.
func (m *Module) checkRefs(ctx context.Context, r *http.Request, p projectRow, f Field, s *stored) error {
	if f.Type == "plugin" {
		return m.pluginFieldValue(ctx, r, p, f, *s.text)
	}
	for _, id := range s.refs {
		ok := false
		switch f.Type {
		case "user":
			_, ok = m.person(ctx, id)
		case "group":
			_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE tenant_id=$1 AND id::text=$2)`, tenantOf(ctx), id).Scan(&ok)
		case "version":
			_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_versions WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3)`, tenantOf(ctx), id, p.ID).Scan(&ok)
		case "asset", "alert", "runbook":
			_, ok = m.reference(ctx, r, f.Type, id)
		}
		if !ok {
			return refuse(400, f.Name+": not found")
		}
	}
	return nil
}

func (m *Module) createIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in IssueInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Issue")
		return
	}
	p, can, err := m.project(ctx, v, in.ProjectID)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["create"] {
		platform.Error(w, 403, "You may not create issues in this project")
		return
	}
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The project is archived; restore it first")
		return
	}
	c, err := m.checkCreate(ctx, v, p, can, in)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if c.assigneeID == "" {
		c.assigneeID, c.assigneeName = m.componentLead(ctx, p, c.components)
	}
	switch in.SecurityID {
	case "":
	case "none":
		c.openSecurity = true
		_, err = m.chooseLevel(ctx, v, p, can, "")
	default:
		c.securityID = &in.SecurityID
		_, err = m.chooseLevel(ctx, v, p, can, in.SecurityID)
	}
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	values, _, err := m.fieldValues(ctx, r, p, c.typeID, can, in.Fields, true)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err = madeIn(in.Workspace); err != nil {
		fail(w, err, "Issue")
		return
	}
	var plan func(pgx.Tx, string) error
	if in.SprintID != "" {
		if !can["schedule"] {
			platform.Error(w, 403, "Putting an issue in a sprint needs Schedule Issues")
			return
		}
		plan = func(tx pgx.Tx, id string) error { return plannedTx(ctx, tx, v, p, can, id, in.SprintID) }
	}
	id, _, err := m.insertIssue(ctx, r, v, p, c, values, func(tx pgx.Tx, id string) error {
		if in.Workspace != "" {
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET made_in=$3 WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id, in.Workspace); err != nil {
				return err
			}
		}
		if plan != nil {
			return plan(tx, id)
		}
		return nil
	})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	x, p, can, err := m.issue(ctx, v, id)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	is, err := m.load(ctx, v, x, p, can)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	platform.JSON(w, 201, is)
}

// insertIssue creates a checked issue reported by v, in its workflow's
// first status, then notifies and emits its events. extra, if set, runs in
// the same transaction.
func (m *Module) insertIssue(ctx context.Context, r *http.Request, v Viewer, p projectRow, c checked, values map[string]*stored, extra func(tx pgx.Tx, id string) error) (string, string, error) {
	wf, err := workflowOf(ctx, m.DB, p.ID, c.typeID)
	if err != nil {
		return "", "", err
	}
	def, err := projectDefinition(ctx, m.DB, p.ID, wf)
	if err != nil || def.Initial == "" {
		return "", "", errors.Join(err, refuse(409, "The workflow has no first status"))
	}
	start := def.Initial
	reporter := v
	if c.reporter != nil {
		reporter = *c.reporter
	}
	id := platform.ID()
	var key string
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var number int64
		// The project's row is locked, so numbers are given one at a time.
		if err := tx.QueryRow(ctx, `UPDATE work_projects SET next_number=next_number+1 WHERE tenant_id=$1 AND id=$2 AND archived_at IS NULL RETURNING next_number-1`, t, p.ID).Scan(&number); err != nil {
			return refuse(409, "The project is archived; restore it first")
		}
		key = p.Key + "-" + strconv.FormatInt(number, 10)
		if _, err := tx.Exec(ctx, `INSERT INTO work_issues(tenant_id,id,project_id,number,key,type_id,summary,description,status_id,priority,reporter_id,reporter_name,assignee_id,assignee_name,
 labels,component_ids,fix_version_ids,affected_version_ids,due_date,original_estimate,remaining_estimate,parent_id,workflow_id,start_date,story_points,security_id,search)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$20,$21,$22,$25,$26,
 CASE WHEN $24::boolean THEN NULL ELSE COALESCE($23::uuid,(SELECT security_id FROM work_issues WHERE tenant_id=$1 AND id=$21::uuid),
  (SELECT id FROM work_security_levels WHERE tenant_id=$1 AND project_id=$3 AND is_default AND NOT archived)) END,
 setweight(to_tsvector('simple',$5||' '||$7),'A')||setweight(to_tsvector('simple',left($8,100000)),'C'))`,
			t, id, p.ID, number, key, c.typeID, c.summary, c.description, start, c.priority, reporter.UserID, reporter.Name, c.assigneeID, c.assigneeName,
			c.labels, c.components, c.fixVersions, c.affectedVersions, c.dueDate, c.originalEstimate, c.parentID, wf, c.securityID, c.openSecurity, c.startDate, c.storyPoints); err != nil {
			return err
		}
		for fid, s := range values {
			if s == nil {
				continue
			}
			if err := writeValue(ctx, tx, id, fid, s); err != nil {
				return err
			}
		}
		// The reporter watches what they report.
		if reporter.UserID != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO work_watchers(tenant_id,issue_id,user_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, t, id, reporter.UserID); err != nil {
				return err
			}
		}
		if err := historyTx(ctx, tx, id, v, "created", "", key); err != nil {
			return err
		}
		if err := enteredTx(ctx, tx, id, p.ID, "", start); err != nil {
			return err
		}
		if err := rankLastTx(ctx, tx, p.ID, id); err != nil {
			return err
		}
		if extra != nil {
			if err := extra(tx, id); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.create", key, "success", nil, map[string]any{"summary": c.summary, "type": c.typeName, "fields": len(values)})
	})
	if err != nil {
		return "", "", err
	}
	var notices []Notice
	if c.assigneeID != "" && c.assigneeID != v.UserID {
		notices = append(notices, Notice{UserID: c.assigneeID, Kind: "assigned", ActorID: v.UserID, Title: "Assigned to You: " + key, Body: c.summary, Link: "#work/" + key})
	}
	if !c.portal {
		notices = append(notices, noticesOf(m.mentions(ctx, c.description, v, key, c.summary))...)
	}
	m.send(ctx, p, notices)
	m.activity(ctx, p, id, "created", v.UserID, v.Name)
	return id, key, nil
}

func (m *Module) checkCreate(ctx context.Context, v Viewer, p projectRow, can Can, in IssueInput) (checked, error) {
	var c checked
	var err error
	ty, err := m.checkType(ctx, p, in.TypeID)
	if err != nil {
		return c, err
	}
	c.typeID, c.typeName, c.level = ty.ID, ty.Name, ty.Level
	if c.summary, err = line(in.Summary, 255, "Summary"); err != nil {
		return c, err
	}
	if c.summary == "" {
		return c, refuse(400, "Summary is required")
	}
	if c.description, err = clean(in.Description, 131072, "Description"); err != nil {
		return c, err
	}
	c.priority = in.Priority
	if c.priority == "" {
		c.priority = m.usualPriority(ctx)
	}
	if err := m.checkPriority(ctx, c.priority); err != nil {
		return c, err
	}
	if in.AssigneeID != "" {
		if !can["assign"] {
			return c, refuse(403, "You may not assign issues in this project")
		}
		if c.assigneeName, err = m.assignable(ctx, p, in.AssigneeID); err != nil {
			return c, err
		}
		c.assigneeID = in.AssigneeID
	}
	if c.labels, err = checkLabels(in.Labels); err != nil {
		return c, err
	}
	if c.components, err = m.checkIDs(ctx, "work_components", p.ID, in.ComponentIDs, "components", nil); err != nil {
		return c, err
	}
	if c.fixVersions, err = m.checkIDs(ctx, "work_versions", p.ID, in.FixVersionIDs, "versions", nil); err != nil {
		return c, err
	}
	if c.affectedVersions, err = m.checkIDs(ctx, "work_versions", p.ID, in.AffectedVersionIDs, "versions", nil); err != nil {
		return c, err
	}
	if c.dueDate, err = checkDate(in.DueDate); err != nil {
		return c, err
	}
	if c.startDate, err = checkDate(in.StartDate); err != nil {
		return c, err
	}
	if c.startDate != nil && c.dueDate != nil && *c.startDate > *c.dueDate {
		return c, refuse(400, "The start date is after the due date")
	}
	if c.originalEstimate, err = checkEstimate(in.OriginalEstimate); err != nil {
		return c, err
	}
	if in.StoryPoints != nil {
		if *in.StoryPoints < 0 || *in.StoryPoints > 10000 {
			return c, refuse(400, "storyPoints is 0 to 10000")
		}
		n := math.Round(*in.StoryPoints*100) / 100
		c.storyPoints = &n
	}
	if in.ParentID != "" {
		id, err := m.checkParent(ctx, v, p, in.ParentID, c.level, "")
		if err != nil {
			return c, err
		}
		c.parentID = &id
	} else if c.level == -1 {
		return c, refuse(400, "A sub-task needs a parent")
	}
	return c, nil
}

func writeValue(ctx context.Context, tx pgx.Tx, issueID, fieldID string, s *stored) error {
	_, err := tx.Exec(ctx, `INSERT INTO work_field_values(tenant_id,issue_id,field_id,value,text_value,num_value,date_value) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(issue_id,field_id) DO UPDATE SET value=EXCLUDED.value,text_value=EXCLUDED.text_value,num_value=EXCLUDED.num_value,date_value=EXCLUDED.date_value`,
		tenantOf(ctx), issueID, fieldID, s.value, s.text, s.num, s.date)
	return err
}

func historyTx(ctx context.Context, tx pgx.Tx, issueID string, v Viewer, field, from, to string) error {
	clip := func(s string) string { return Cut(s, 4000) }
	_, err := tx.Exec(ctx, `INSERT INTO work_history(tenant_id,issue_id,field,from_value,to_value,actor_id,actor_name) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		tenantOf(ctx), issueID, field, clip(from), clip(to), v.UserID, v.Name)
	return err
}

func (m *Module) updateIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	var in IssueUpdate
	if !platform.Decode(w, r, &in) {
		return
	}
	cur, err := m.load(ctx, v, x, p, can)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	// Each kind of change has its own right; what is not one of these is
	// editing the issue's fields.
	fieldsToo := !(in.TypeID == nil && in.Summary == nil && in.Description == nil && in.Priority == nil && in.Labels == nil &&
		in.ComponentIDs == nil && in.FixVersionIDs == nil && in.AffectedVersionIDs == nil && in.OriginalEstimate == nil && in.RemainingEstimate == nil &&
		in.ParentID == nil && in.StoryPoints == nil && in.Size == nil && in.SecurityID == nil && len(in.Fields) == 0 && (in.DueDate != nil || in.StartDate != nil || in.AssigneeID != nil || in.ReporterID != nil))
	if fieldsToo && !can["edit_fields"] {
		platform.Error(w, 403, "You may not edit issues in this project")
		return
	}
	redated := func(to, was *string) bool {
		return to != nil && (was == nil && *to != "" || was != nil && *was != *to)
	}
	if !can["schedule"] && (redated(in.DueDate, cur.DueDate) || redated(in.StartDate, &cur.StartDate)) {
		platform.Error(w, 403, "You may not schedule issues in this project")
		return
	}
	if in.AssigneeID != nil && *in.AssigneeID != cur.AssigneeID && !can["assign"] {
		platform.Error(w, 403, "You may not assign issues in this project")
		return
	}
	if in.ReporterID != nil && *in.ReporterID != cur.ReporterID && !can["change_reporter"] {
		platform.Error(w, 403, "You may not change the reporter in this project")
		return
	}
	var changes []change
	sets := []string{}
	args := []any{tenantOf(ctx), x.id, in.Revision}
	set := func(col string, val any) {
		args = append(args, val)
		sets = append(sets, col+"=$"+strconv.Itoa(len(args)))
	}
	typeID, level := cur.TypeID, cur.TypeLevel
	if in.TypeID != nil && *in.TypeID != cur.TypeID {
		ty, err := m.checkType(ctx, p, *in.TypeID)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		if ty.Level != cur.TypeLevel {
			if !p.FreeMoves {
				platform.Error(w, 400, "An issue changes only to a type at the same level")
				return
			}
			// What hangs on the level must fit the new one.
			var children bool
			if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issues WHERE tenant_id=$1 AND parent_id::text=$2 AND deleted_at IS NULL)`, tenantOf(ctx), x.id).Scan(&children); err != nil {
				fail(w, err, "Issue")
				return
			}
			if children {
				platform.Error(w, 409, "The issue has child issues, which "+ty.Name+" may not hold; give them another parent first")
				return
			}
			if ty.Level != 0 && cur.SprintID != "" {
				platform.Error(w, 409, "Take the issue out of its sprint first; "+ty.Name+" is not planned in sprints")
				return
			}
			if level = ty.Level; in.ParentID == nil {
				none := ""
				in.ParentID = &none
			}
		}
		// A type that follows another workflow moves the issue into it:
		// that is for project administrators, and never under a waiting
		// approval.
		var curWF *string
		if err := m.DB.QueryRow(ctx, `SELECT workflow_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&curWF); err != nil {
			fail(w, err, "Issue")
			return
		}
		nextWF, err := workflowOf(ctx, m.DB, p.ID, ty.ID)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		was := ""
		if curWF != nil {
			was = *curWF
		} else {
			was, _ = workflowOf(ctx, m.DB, p.ID, cur.TypeID)
		}
		if was != nextWF && !p.FreeMoves {
			if !can["administer"] {
				platform.Error(w, 403, "That type follows another workflow; only project administrators change to it")
				return
			}
			var waiting bool
			_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_pending_transitions WHERE tenant_id=$1 AND issue_id::text=$2 AND state IN ('waiting','applying'))`, tenantOf(ctx), x.id).Scan(&waiting)
			if waiting {
				platform.Error(w, 409, "A status change of this issue waits for an approval; withdraw it first")
				return
			}
		}
		typeID = ty.ID
		set("type_id", ty.ID)
		changes = append(changes, change{"type", cur.TypeName, ty.Name})
	}
	summary, description := cur.Summary, cur.Description
	if in.Summary != nil {
		s, err := line(*in.Summary, 255, "Summary")
		if err != nil || s == "" {
			platform.Error(w, 400, "Summary is required and one line of at most 255 characters")
			return
		}
		if s != cur.Summary {
			summary = s
			set("summary", s)
			changes = append(changes, change{"summary", cur.Summary, s})
		}
	}
	var newMentions string
	if in.Description != nil {
		d, err := clean(*in.Description, 131072, "Description")
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		if d != cur.Description {
			description = d
			set("description", d)
			changes = append(changes, change{"description", cur.Description, d})
			newMentions = d
		}
	}
	if in.Priority != nil && *in.Priority != cur.Priority {
		if err := m.checkPriority(ctx, *in.Priority); err != nil {
			fail(w, err, "Issue")
			return
		}
		set("priority", *in.Priority)
		changes = append(changes, change{"priority", cur.Priority, *in.Priority})
	}
	newAssignee := ""
	if in.AssigneeID != nil && *in.AssigneeID != cur.AssigneeID {
		name, err := m.assignable(ctx, p, *in.AssigneeID)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		set("assignee_id", *in.AssigneeID)
		set("assignee_name", name)
		changes = append(changes, change{"assignee", cur.AssigneeName, name})
		newAssignee = *in.AssigneeID
	}
	if in.ReporterID != nil && *in.ReporterID != cur.ReporterID {
		name, ok := m.person(ctx, *in.ReporterID)
		if !ok {
			platform.Error(w, 400, "The reporter is not a person here")
			return
		}
		set("reporter_id", *in.ReporterID)
		set("reporter_name", name)
		changes = append(changes, change{"reporter", cur.ReporterName, name})
	}
	if in.Labels != nil {
		l, err := checkLabels(*in.Labels)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		if strings.Join(l, ",") != strings.Join(cur.Labels, ",") {
			set("labels", l)
			changes = append(changes, change{"labels", strings.Join(cur.Labels, ", "), strings.Join(l, ", ")})
		}
	}
	for _, list := range []struct {
		in        *[]string
		cur       []string
		table     string
		col, what string
	}{{in.ComponentIDs, cur.ComponentIDs, "work_components", "component_ids", "components"}, {in.FixVersionIDs, cur.FixVersionIDs, "work_versions", "fix_version_ids", "fixVersions"},
		{in.AffectedVersionIDs, cur.AffectedVersionIDs, "work_versions", "affected_version_ids", "affectedVersions"}} {
		if list.in == nil {
			continue
		}
		ids, err := m.checkIDs(ctx, list.table, p.ID, *list.in, list.what, list.cur)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		if strings.Join(ids, ",") != strings.Join(list.cur, ",") {
			set(list.col, ids)
			changes = append(changes, change{list.what, strings.Join(list.cur, ", "), strings.Join(ids, ", ")})
		}
	}
	newStart, newDue := cur.StartDate, deref(cur.DueDate)
	if in.StartDate != nil {
		s, err := checkDate(in.StartDate)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		newStart = deref(s)
		if newStart != cur.StartDate {
			set("start_date", s)
			changes = append(changes, change{"startDate", cur.StartDate, newStart})
		}
	}
	if in.DueDate != nil {
		d, err := checkDate(in.DueDate)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		newDue = deref(d)
	}
	if newStart != "" && newDue != "" && newStart > newDue {
		platform.Error(w, 400, "The start date is after the due date")
		return
	}
	if in.DueDate != nil {
		d, _ := checkDate(in.DueDate)
		if deref(d) != deref(cur.DueDate) {
			set("due_date", d)
			// A new due date may breach again.
			sets = append(sets, "due_breached_at=NULL")
			changes = append(changes, change{"dueDate", deref(cur.DueDate), deref(d)})
		}
	}
	for _, e := range []struct {
		in  *int
		cur *int
		col string
	}{{in.OriginalEstimate, cur.OriginalEstimate, "original_estimate"}, {in.RemainingEstimate, cur.RemainingEstimate, "remaining_estimate"}} {
		if e.in == nil {
			continue
		}
		n, err := checkEstimate(e.in)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		if intString(n) != intString(e.cur) {
			set(e.col, n)
			changes = append(changes, change{map[string]string{"original_estimate": "originalEstimate", "remaining_estimate": "remainingEstimate"}[e.col], intString(e.cur), intString(n)})
		}
	}
	if in.ParentID != nil {
		var parent *string
		if *in.ParentID != "" {
			id, err := m.checkParent(ctx, v, p, *in.ParentID, level, x.id)
			if err != nil {
				fail(w, err, "Issue")
				return
			}
			parent = &id
		} else if level == -1 {
			platform.Error(w, 400, "A sub-task needs a parent")
			return
		}
		if deref(parent) != cur.ParentID {
			set("parent_id", parent)
			changes = append(changes, change{"parent", cur.ParentID, deref(parent)})
		}
	}
	if in.StoryPoints != nil {
		var pts *float64
		if *in.StoryPoints != -1 {
			if *in.StoryPoints < 0 || *in.StoryPoints > 10000 {
				platform.Error(w, 400, "storyPoints is 0 to 10000, or -1 to clear it")
				return
			}
			n := math.Round(*in.StoryPoints*100) / 100
			pts = &n
		}
		if floatString(pts) != floatString(cur.StoryPoints) {
			set("story_points", pts)
			changes = append(changes, change{"storyPoints", floatString(cur.StoryPoints), floatString(pts)})
		}
	}
	if in.Size != nil && *in.Size != cur.Size {
		if !slices.Contains(Sizes, *in.Size) && *in.Size != "" {
			platform.Error(w, 400, "size must be one of "+strings.Join(Sizes, ", ")+", or empty")
			return
		}
		set("size", *in.Size)
		changes = append(changes, change{"size", cur.Size, *in.Size})
	}
	if in.SecurityID != nil && *in.SecurityID != cur.SecurityID {
		name, err := m.chooseLevel(ctx, v, p, can, *in.SecurityID)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		var level *string
		if *in.SecurityID != "" {
			level = in.SecurityID
		}
		set("security_id", level)
		changes = append(changes, change{"security", cur.SecurityName, name})
	}
	values, fields, err := m.fieldValues(ctx, r, p, typeID, can, in.Fields, false)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	held := map[string]string{}
	if typeID != cur.TypeID {
		// A new type brings its own fields: values of fields that do not
		// apply to it are cleared (their history keeps them), its defaults
		// are given, and its required fields must have a value.
		rows, err := m.DB.Query(ctx, `SELECT field_id::text,value::text FROM work_field_values WHERE tenant_id=$1 AND issue_id::text=$2`, tenantOf(ctx), x.id)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		for rows.Next() {
			var id, val string
			if rows.Scan(&id, &val) == nil {
				held[id] = val
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			fail(w, err, "Issue")
			return
		}
		for _, f := range fields {
			_, given := values[f.ID]
			_, has := held[f.ID]
			switch {
			case !f.appliesTo(p.ID, typeID):
				if has {
					values[f.ID] = nil
				}
			case given || has || f.Archived:
			case len(f.Default) > 0:
				if s, err := f.normalize(f.Default); err == nil && s != nil {
					values[f.ID] = s
				}
			case f.Required && f.settable(can, false):
				platform.Error(w, 400, f.Name+" is required for this type")
				return
			}
		}
	}
	for fid, s := range values {
		before := string(cur.Fields[fid])
		if v, ok := held[fid]; ok {
			before = v
		}
		after := ""
		if s != nil {
			after = string(s.value)
		}
		if before != after {
			name := fid
			if i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == fid }); i >= 0 {
				name = fields[i].Name
			}
			changes = append(changes, change{"cf:" + fid + ":" + name, before, after})
		} else {
			delete(values, fid)
		}
	}
	if len(changes) == 0 {
		m.respondIssue(w, ctx, v, x.id, 200)
		return
	}
	args = append(args, summary, description)
	sets = append(sets, fmt.Sprintf("search=setweight(to_tsvector('simple',key||' '||$%d),'A')||setweight(to_tsvector('simple',left($%d,100000)),'C')", len(args)-1, len(args)))
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_issues SET `+strings.Join(sets, ",")+`,revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND revision=$3 AND deleted_at IS NULL`, args...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this issue; reload it and try again")
		}
		for fid, s := range values {
			if s == nil {
				if _, err := tx.Exec(ctx, `DELETE FROM work_field_values WHERE tenant_id=$1 AND issue_id::text=$2 AND field_id::text=$3`, tenantOf(ctx), x.id, fid); err != nil {
					return err
				}
			} else if err := writeValue(ctx, tx, x.id, fid, s); err != nil {
				return err
			}
		}
		// A changed estimate of an issue in a started sprint changes the
		// sprint's remaining work.
		if err := estimateChangedTx(ctx, tx, x.id, cur); err != nil {
			return err
		}
		// A new type may follow another workflow.
		if typeID != cur.TypeID {
			if err := placeTx(ctx, tx, v, x.id); err != nil {
				return err
			}
		}
		for _, c := range changes {
			if err := historyTx(ctx, tx, x.id, v, c.field, c.from, c.to); err != nil {
				return err
			}
		}
		fieldsChanged := make([]string, 0, len(changes))
		for _, c := range changes {
			fieldsChanged = append(fieldsChanged, c.field)
		}
		// A changed security level says from which to which.
		var before any
		after := map[string]any{"fields": fieldsChanged}
		for _, c := range changes {
			if c.field == "security" {
				before, after["security"] = map[string]string{"security": c.from}, c.to
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.update", x.key, "success", before, after)
	})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	var notices []Notice
	if newAssignee != "" && newAssignee != v.UserID {
		notices = append(notices, Notice{UserID: newAssignee, Kind: "assigned", ActorID: v.UserID, Title: "Assigned to You: " + x.key, Body: summary, Link: "#work/" + x.key})
	}
	if newMentions != "" {
		old := map[string]bool{}
		for _, n := range mentionPattern.FindAllStringSubmatch(cur.Description, -1) {
			old[strings.ToLower(n[1])] = true
		}
		for _, n := range m.mentions(ctx, newMentions, v, x.key, summary) {
			if !old[strings.ToLower(n.mention)] {
				notices = append(notices, n.Notice)
			}
		}
	}
	m.send(ctx, p, notices)
	m.activity(ctx, p, x.id, "updated", v.UserID, v.Name, changedNames(changes)...)
	m.respondIssue(w, ctx, v, x.id, 200)
}

// change is a field an update changes, as the history keeps it.
type change struct{ field, from, to string }

// changedNames are the fields a change touched, as Flows know them: a
// custom field by its name.
func changedNames(changes []change) []string {
	out := []string{}
	for _, c := range changes {
		name := c.field
		if parts := strings.SplitN(name, ":", 3); len(parts) == 3 {
			name = parts[2]
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func floatString(n *float64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatFloat(*n, 'f', -1, 64)
}

func intString(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

func (m *Module) respondIssue(w http.ResponseWriter, ctx context.Context, v Viewer, id string, status int) {
	x, p, can, err := m.issue(ctx, v, id)
	if errors.Is(err, errNotFound) {
		// The change took the issue out of the caller's sight (its security
		// level, or an assignee it let in).
		platform.JSON(w, status, Issue{IssueRow: IssueRow{ID: id, Labels: []string{}}, Can: []string{}, Hidden: true})
		return
	}
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	is, err := m.load(ctx, v, x, p, can)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	platform.JSON(w, status, is)
}

func (m *Module) deleteIssue(w http.ResponseWriter, r *http.Request)  { m.trashIssue(w, r, true) }
func (m *Module) restoreIssue(w http.ResponseWriter, r *http.Request) { m.trashIssue(w, r, false) }

// trashIssue moves an issue to the trash or back. Nothing is removed: an
// issue in the trash keeps its key, fields, comments and history.
func (m *Module) trashIssue(w http.ResponseWriter, r *http.Request, del bool) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["delete"] {
		platform.Error(w, 403, "You may not delete issues in this project")
		return
	}
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The project is archived; restore it first")
		return
	}
	if del == x.deleted {
		m.respondIssue(w, ctx, v, x.id, 200)
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if del {
			var children int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_issues WHERE tenant_id=$1 AND parent_id::text=$2 AND deleted_at IS NULL`, tenantOf(ctx), x.id).Scan(&children); err != nil {
				return err
			}
			if children > 0 {
				return refuse(409, "The issue has child issues; move or delete them first")
			}
			_, err = tx.Exec(ctx, `UPDATE work_issues SET deleted_at=now(),deleted_by=$3,revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, v.Name)
		} else {
			var parentTrashed bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issues c JOIN work_issues p ON p.id=c.parent_id AND p.tenant_id=c.tenant_id
 WHERE c.tenant_id=$1 AND c.id::text=$2 AND p.deleted_at IS NOT NULL)`, tenantOf(ctx), x.id).Scan(&parentTrashed); err != nil {
				return err
			}
			if parentTrashed {
				return refuse(409, "The parent issue is in the trash; restore it first")
			}
			_, err = tx.Exec(ctx, `UPDATE work_issues SET deleted_at=NULL,deleted_by='',revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id)
		}
		if err != nil {
			return err
		}
		// A trashed issue leaves its started sprint's scope; restored, it
		// comes back (sprint reports and burndown follow).
		if sid := activeSprintOf(ctx, tx, x.id); sid != "" {
			e, err := readMeasures(ctx, tx, x.id)
			if err != nil {
				return err
			}
			if err := sprintEventTx(ctx, tx, sid, x.id, map[bool]string{true: "removed", false: "added"}[del], e); err != nil {
				return err
			}
			var done bool
			if err := tx.QueryRow(ctx, `SELECT st.category='done' FROM work_issues i JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2`, tenantOf(ctx), x.id).Scan(&done); err != nil {
				return err
			}
			if !del && done {
				if err := sprintEventTx(ctx, tx, sid, x.id, "done", e); err != nil {
					return err
				}
			}
		}
		action := map[bool]string{true: "work.issue.delete", false: "work.issue.restore"}[del]
		if err := historyTx(ctx, tx, x.id, v, map[bool]string{true: "trash", false: "restored"}[del], "", ""); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, x.key, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if del {
		m.emitFlows(ctx, x.id, "work.issue.deleted", v.Name, nil)
	}
	m.respondIssue(w, ctx, v, x.id, 200)
}

// partNames reads the components and versions a history names by id, and
// answers what turns a list of those ids into their names.
func (m *Module) partNames(ctx context.Context, list []Change) (func(string) string, error) {
	names, ids := map[string]string{}, []string{}
	for _, c := range list {
		if c.Field == "components" || c.Field == "fixVersions" || c.Field == "affectedVersions" {
			for _, id := range append(strings.Split(c.From, ", "), strings.Split(c.To, ", ")...) {
				if uuidPattern.MatchString(id) {
					ids = append(ids, id)
				}
			}
		}
	}
	if len(ids) > 0 {
		rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM work_components WHERE tenant_id=$1 AND id=ANY($2::uuid[]) UNION ALL SELECT id::text,name FROM work_versions WHERE tenant_id=$1 AND id=ANY($2::uuid[])`, tenantOf(ctx), ids)
		if err != nil {
			return nil, err
		}
		var id, name string
		if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil }); err != nil {
			return nil, err
		}
	}
	return func(s string) string {
		out := strings.Split(s, ", ")
		for i, id := range out {
			if n, ok := names[id]; ok {
				out[i] = n
			} else if uuidPattern.MatchString(id) {
				out[i] = "Deleted"
			}
		}
		return strings.Join(out, ", ")
	}, nil
}

func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, _, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	fields, err := m.fields(ctx)
	if err != nil {
		fail(w, err, "History")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT field,from_value,to_value,actor_id,actor_name,at FROM work_history WHERE tenant_id=$1 AND issue_id::text=$2 ORDER BY at,id LIMIT 2000`, tenantOf(ctx), x.id)
	if err != nil {
		fail(w, err, "History")
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Change])
	if err != nil {
		fail(w, err, "History")
		return
	}
	out := []Change{}
	keys := map[string]string{}
	// keyOf names a linked issue only to a reader who may browse it.
	keyOf := func(id string) string {
		if id == "" || !uuidPattern.MatchString(id) {
			return id
		}
		if k, ok := keys[id]; ok {
			return k
		}
		k := "a hidden issue"
		if o, _, _, err := m.issue(ctx, v, id); err == nil && !o.deleted {
			k = o.key
		}
		keys[id] = k
		return k
	}
	parts, err := m.partNames(ctx, list)
	if err != nil {
		fail(w, err, "History")
		return
	}
	for _, c := range list {
		switch c.Field {
		case "link", "clone", "parent", "duplicate":
			c.From, c.To = keyOf(c.From), keyOf(c.To)
		case "components", "fixVersions", "affectedVersions":
			c.From, c.To = parts(c.From), parts(c.To)
		}
		// Values of fields the caller may not see are left out.
		if rest, ok := strings.CutPrefix(c.Field, "cf:"); ok {
			id, _, _ := strings.Cut(rest, ":")
			if i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == id }); i >= 0 && !fields[i].visible(can) {
				continue
			}
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) myWork(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Your work")
		return
	}
	v := m.viewer(r)
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Your work")
		return
	}
	ids := make([]string, 0, len(cans))
	for id := range cans {
		ids = append(ids, id)
	}
	t := tenantOf(ctx)
	var out MyWork
	base := `SELECT ` + rowColumns + rowJoins + ` WHERE i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND i.archived_at IS NULL AND ` + v.sees("i")
	if out.Assigned, err = collectRows(m.DB.Query(ctx, base+` AND i.assignee_id=$3 AND s.category<>'done' ORDER BY `+m.byPriority(ctx)+`,i.updated_at DESC LIMIT 50`, t, ids, v.UserID)); err != nil {
		fail(w, err, "Your work")
		return
	}
	if out.Watching, err = collectRows(m.DB.Query(ctx, base+` AND EXISTS(SELECT 1 FROM work_watchers x WHERE x.tenant_id=$1 AND x.issue_id=i.id AND x.user_id=$3) AND s.category<>'done' ORDER BY i.updated_at DESC LIMIT 50`, t, ids, v.UserID)); err != nil {
		fail(w, err, "Your work")
		return
	}
	if out.Recent, err = collectRows(m.DB.Query(ctx, `SELECT `+rowColumns+rowJoins+` JOIN work_recent rc ON rc.issue_id=i.id AND rc.tenant_id=i.tenant_id AND rc.user_id=$3
 WHERE i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND `+v.sees("i")+` ORDER BY rc.viewed_at DESC LIMIT 20`, t, ids, v.UserID)); err != nil {
		fail(w, err, "Your work")
		return
	}
	platform.JSON(w, 200, out)
}
