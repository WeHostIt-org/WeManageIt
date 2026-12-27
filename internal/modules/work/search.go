package work

// Search with WQL, its suggestions, export, quick lookup for Ctrl+K and
// bulk edits of results (WK4).

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
)

// Limits of search.
const (
	maxExport = 10000
	maxBulk   = 200
	// Searches, suggestions and quick lookups a minute per person.
	searchesPerMinute = 120
	suggestsPerMinute = 600
	// Per-person limits a minute, kept in work_rate.
	exportsPerMinute = 10
	bulksPerMinute   = 10
)

// SearchInput is a WQL search; GET takes the same as query parameters.
type SearchInput struct {
	WQL    string `json:"wql"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
	// Sort (a field of ORDER BY) and Dir (asc or desc) sort the results in
	// place of the query's ORDER BY.
	Sort string `json:"sort"`
	Dir  string `json:"dir"`
	// Group puts the issues of one status, assignee, priority, type or
	// sprint together, before that order.
	Group string `json:"group"`
	// Columns are more columns to answer, separated by commas.
	Columns string `json:"columns"`
}

// scopeOf is who a request's query runs for.
func (m *Module) scopeOf(ctx context.Context, r *http.Request, v Viewer) (wqlScope, error) {
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return wqlScope{}, err
	}
	s := wqlScope{sees: v.sees, tenant: tenantOf(ctx), userID: v.UserID, projects: []string{}, admin: []string{}, edit: []string{}, now: m.now(), groups: []string{}, all: v.Admin}
	for g := range v.Groups {
		s.groups = append(s.groups, g)
	}
	for id, c := range cans {
		if c["browse"] {
			s.projects = append(s.projects, id)
		}
		if c["edit"] {
			s.edit = append(s.edit, id)
		}
		if c["administer"] {
			s.admin = append(s.admin, id)
		}
	}
	if r != nil && m.API != nil {
		s.assets = func(ctx context.Context, q string) []string {
			var page struct {
				Items []struct {
					ID string `json:"id"`
				} `json:"items"`
			}
			ids := []string{}
			if m.read(ctx, r, "/api/inventory/assets?limit=200&q="+url.QueryEscape(Cut(q, 200)), &page) == nil {
				for _, a := range page.Items {
					ids = append(ids, a.ID)
				}
			}
			return ids
		}
	}
	return s, nil
}

// run parses and compiles a query for a scope.
func (m *Module) run(ctx context.Context, s wqlScope, wql string) (compiled, error) {
	q, err := ParseWQL(wql)
	if err != nil {
		return compiled{}, err
	}
	return m.compileWQL(ctx, q, s)
}

// failWQL answers a query error with where it went wrong.
func failWQL(w http.ResponseWriter, err error) {
	var we *WQLError
	if errors.As(err, &we) {
		platform.JSON(w, 400, map[string]any{"error": we.Message, "wql": we})
		return
	}
	fail(w, err, "Search")
}

// queryTimeout bounds each statement of a Work query.
const queryTimeout = "5s"

// readQuery runs Work's queries over issues in a read-only transaction
// with a statement timeout, so one costly query cannot hold the database.
func (m *Module) readQuery(ctx context.Context, f func(q querier) error) error {
	err := pgx.BeginTxFunc(ctx, m.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+queryTimeout+"'"); err != nil {
			return err
		}
		return f(tx)
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "57014" {
		return refuse(422, "This query took too long; narrow it down")
	}
	return err
}

func (m *Module) searchPage(ctx context.Context, c compiled, offset, limit int) (IssuePage, error) {
	var page IssuePage
	err := m.readQuery(ctx, func(q querier) error {
		var err error
		page, err = m.pageOf(ctx, q, c, offset, limit)
		return err
	})
	return page, err
}

func (m *Module) pageOf(ctx context.Context, q querier, c compiled, offset, limit int) (IssuePage, error) {
	var total int
	if err := q.QueryRow(ctx, `SELECT count(*)`+rowJoins+` WHERE `+c.where, c.args...).Scan(&total); err != nil {
		return IssuePage{}, err
	}
	args := append(append([]any{}, c.args...), limit, offset)
	items, err := collectRows(q.Query(ctx, `SELECT `+rowColumns+rowJoins+` WHERE `+c.where+` ORDER BY `+c.order+fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...))
	if err != nil {
		return IssuePage{}, err
	}
	return IssuePage{Items: items, Total: total, Offset: offset, Limit: limit}, nil
}

func (m *Module) search(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Search")
		return
	}
	var in SearchInput
	if r.Method == http.MethodPost {
		if !platform.Decode(w, r, &in) {
			return
		}
	} else {
		q := r.URL.Query()
		in.WQL = q.Get("wql")
		in.Offset, _ = strconv.Atoi(q.Get("offset"))
		in.Limit, _ = strconv.Atoi(q.Get("limit"))
		in.Sort, in.Dir, in.Group, in.Columns = q.Get("sort"), q.Get("dir"), q.Get("group"), q.Get("columns")
	}
	if in.Limit <= 0 || in.Limit > 200 {
		in.Limit = 50
	}
	if in.Offset < 0 || in.Offset > 100000 {
		in.Offset = 0
	}
	if err := m.allow(ctx, platform.CurrentUser(r).ID, "search", searchesPerMinute); err != nil {
		fail(w, err, "Search")
		return
	}
	s, err := m.scopeOf(ctx, r, m.viewer(r))
	if err != nil {
		fail(w, err, "Search")
		return
	}
	c, err := m.run(ctx, s, in.WQL)
	if err != nil {
		failWQL(w, err)
		return
	}
	if chosen, _ := m.sortOf(ctx, in.Sort, in.Dir); chosen != "" {
		c.order = chosen
	}
	c.order = m.grouped(ctx, in.Group, c.order)
	page, err := m.searchPage(ctx, c, in.Offset, in.Limit)
	if err == nil {
		err = m.addColumns(ctx, m.viewer(r), page.Items, columnsOf(in.Columns))
	}
	if err != nil {
		fail(w, err, "Search")
		return
	}
	platform.JSON(w, 200, page)
}

// csvCell keeps a spreadsheet from reading a cell as a formula.
func csvCell(s string) string {
	// Spreadsheets skip leading spaces before reading a formula.
	if t := strings.TrimLeft(s, " \t\r\n\u00a0\u3000"); t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
		return "'" + s
	}
	return s
}

// export answers a search's issues as CSV or JSON, at most 10,000.
func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	format := q.Get("format")
	if format != "csv" && format != "json" && format != "xlsx" {
		platform.Error(w, 400, "format is csv, json or xlsx")
		return
	}
	v := m.viewer(r)
	if err := m.allow(ctx, v.UserID, "export", exportsPerMinute); err != nil {
		fail(w, err, "Export")
		return
	}
	s, err := m.scopeOf(ctx, r, v)
	if err != nil {
		fail(w, err, "Export")
		return
	}
	c, err := m.run(ctx, s, q.Get("wql"))
	if err != nil {
		failWQL(w, err)
		return
	}
	page, err := m.searchPage(ctx, c, 0, maxExport)
	if err != nil {
		fail(w, err, "Export")
		return
	}
	platform.Audit(m.DB, r, "work.export", fmt.Sprintf("%d issues as %s", len(page.Items), format), "success")
	name := "work-issues-" + m.now().UTC().Format("2006-01-02")
	if format == "json" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		platform.JSON(w, 200, page.Items)
		return
	}
	head := []string{"Key", "Summary", "Type", "Status", "Priority", "Assignee", "Labels", "Story Points", "Size", "Due", "Created", "Updated"}
	if format == "xlsx" {
		rows := make([][]xlsxCell, len(page.Items))
		for i, x := range page.Items {
			rows[i] = []xlsxCell{cellText(x.Key), cellText(x.Summary), cellText(x.TypeName), cellText(x.StatusName), cellText(x.Priority), cellText(x.AssigneeName),
				cellText(strings.Join(x.Labels, " ")), {num: x.StoryPoints}, cellText(x.Size), cellText(deref(x.DueDate)), cellText(x.CreatedAt.UTC().Format(time.RFC3339)), cellText(x.UpdatedAt.UTC().Format(time.RFC3339))}
		}
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.xlsx"`)
		_ = writeXLSX(w, "Issues", head, rows)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	out := csv.NewWriter(w)
	_ = out.Write(head)
	for _, x := range page.Items {
		_ = out.Write([]string{csvCell(x.Key), csvCell(x.Summary), csvCell(x.TypeName), csvCell(x.StatusName), x.Priority, csvCell(x.AssigneeName),
			csvCell(strings.Join(x.Labels, " ")), floatString(x.StoryPoints), x.Size, deref(x.DueDate), x.CreatedAt.UTC().Format(time.RFC3339), x.UpdatedAt.UTC().Format(time.RFC3339)})
	}
	out.Flush()
}

// quick finds issues by key or words for Ctrl+K: at most 8.
func (m *Module) quick(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	text := strings.TrimSpace(Cut(r.URL.Query().Get("q"), 200))
	out := []IssueRow{}
	if len([]rune(text)) < 2 {
		platform.JSON(w, 200, out)
		return
	}
	if err := m.allow(ctx, platform.CurrentUser(r).ID, "quick", searchesPerMinute); err != nil {
		fail(w, err, "Search")
		return
	}
	s, err := m.scopeOf(ctx, nil, m.viewer(r))
	if err != nil {
		fail(w, err, "Search")
		return
	}
	cond := "(i.key=upper($3) OR i.id IN (SELECT issue_id FROM work_issue_keys WHERE tenant_id=$1 AND old_key=upper($3)) OR (i.archived_at IS NULL AND (i.search @@ plainto_tsquery('simple',$3) OR i.summary ILIKE $4)))"
	items, err := collectRows(m.DB.Query(ctx, `SELECT `+rowColumns+rowJoins+` WHERE i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND `+s.sees("i")+` AND `+cond+`
 ORDER BY (i.key=upper($3)) DESC,i.updated_at DESC LIMIT 8`, s.tenant, s.projects, text, "%"+likeEscape(text)+"%"))
	if err != nil {
		fail(w, err, "Search")
		return
	}
	if items != nil {
		out = items
	}
	platform.JSON(w, 200, out)
}

// suggest answers what may come at a point of a query: fields, operators,
// values (only those the caller may see) and keywords.
func (m *Module) suggest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	text := Cut(q.Get("q"), maxWQL)
	pos, err := strconv.Atoi(q.Get("pos"))
	if err != nil || pos > len(text) {
		pos = len(text)
	}
	if err := m.allow(ctx, platform.CurrentUser(r).ID, "suggest", suggestsPerMinute); err != nil {
		fail(w, err, "Suggestions")
		return
	}
	kind, field, prefix, from := suggestAt(text, pos)
	out := WQLSuggestion{Kind: kind, From: from, To: pos, Items: []WQLSuggestItem{}}
	add := func(value, label string) {
		if len(out.Items) >= 20 {
			return
		}
		lp := strings.ToLower(strings.Trim(prefix, `"'`))
		if lp != "" && !strings.Contains(strings.ToLower(value), lp) && !strings.Contains(strings.ToLower(label), lp) {
			return
		}
		out.Items = append(out.Items, WQLSuggestItem{value, label})
	}
	v := m.viewer(r)
	switch kind {
	case "field":
		sc, err := m.scopeOf(ctx, nil, v)
		if err != nil {
			fail(w, err, "Suggestions")
			return
		}
		for _, f := range fieldNames() {
			add(f, wqlFields[f].label)
		}
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (position,name) name,view_access FROM work_field_defs WHERE tenant_id=$1 AND NOT archived AND (project_id IS NULL OR project_id::text=ANY($2)) ORDER BY position,name,view_access DESC LIMIT 200`, tenantOf(ctx), sc.projects)
		if err == nil {
			for rows.Next() {
				var name, access string
				// Fields only administrators read are not offered to others.
				if rows.Scan(&name, &access) == nil && (access != "administer" || len(sc.admin) > 0) {
					add(strconv.Quote(name), name+" (custom field)")
				}
			}
			rows.Close()
		}
		add("NOT", "Not")
	case "operator":
		for _, o := range []string{"=", "!=", "~", "!~", "IN", "NOT IN", "IS EMPTY", "IS NOT EMPTY", ">", ">=", "<", "<=", "WAS", "WAS NOT", "WAS IN", "CHANGED"} {
			add(o, o)
		}
	case "past":
		out.Kind = "keyword"
		for _, k := range []string{"FROM", "TO", "BY", "AFTER", "BEFORE", "DURING", "AND", "OR", "ORDER BY"} {
			add(k, k)
		}
	case "keyword":
		for _, k := range []string{"AND", "OR", "ORDER BY", "EMPTY", "NOT EMPTY"} {
			add(k, k)
		}
	case "order":
		for _, f := range orderFields {
			add(f, titleish(f))
		}
	case "value":
		if err := m.values(ctx, r, v, field, add); err != nil {
			fail(w, err, "Suggestions")
			return
		}
	}
	platform.JSON(w, 200, out)
}

// values suggests a field's values from what the caller may see.
func (m *Module) values(ctx context.Context, r *http.Request, v Viewer, field string, add func(value, label string)) error {
	t := tenantOf(ctx)
	fromRows := func(sql string, args ...any) error {
		rows, err := m.DB.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var value, label string
			if err := rows.Scan(&value, &label); err != nil {
				return err
			}
			add(quoteWQL(value), label)
		}
		return rows.Err()
	}
	s, err := m.scopeOf(ctx, nil, v)
	if err != nil {
		return err
	}
	switch field {
	case "project":
		return fromRows(`SELECT key,key||' · '||name FROM work_projects WHERE tenant_id=$1 AND id::text=ANY($2) AND archived_at IS NULL ORDER BY key`, t, s.projects)
	case "type":
		return fromRows(`SELECT name,name FROM work_issue_types WHERE tenant_id=$1 AND NOT archived ORDER BY position`, t)
	case "status":
		return fromRows(`SELECT name,name FROM work_statuses WHERE tenant_id=$1 AND NOT archived AND (project_id IS NULL OR project_id::text=ANY($2)) GROUP BY name ORDER BY min(position)`, t, s.projects)
	case "statusCategory":
		for _, c := range []string{"To Do", "In Progress", "Done"} {
			add(strconv.Quote(c), c)
		}
	case "priority":
		c, err := m.choices(ctx)
		if err != nil {
			return err
		}
		for _, p := range c.Priorities {
			add(p.ID, p.Name)
		}
	case "resolution":
		c, err := m.choices(ctx)
		if err != nil {
			return err
		}
		for _, p := range c.Resolutions {
			add(p.ID, p.Name)
		}
		add("EMPTY", "None")
	case "flagged", "archived":
		add("true", "Yes")
		add("false", "No")
	case "size":
		for _, p := range Sizes {
			add(p, strings.ToUpper(p))
		}
	case "assignee", "reporter", "watcher", "creator", "voter", "worklogAuthor":
		add("currentUser()", "You")
		add(`membersOf("")`, "Members of a Team or Group")
		if field == "assignee" || field == "reporter" {
			add("EMPTY", "Nobody")
		}
		return fromRows(`SELECT u.username,u.username FROM users u WHERE u.status='active' AND COALESCE(to_jsonb(u)->>'kind','person')='person' AND `+memberOf+` ORDER BY lower(u.username) LIMIT 200`, t)
	case "sprint":
		add("activeSprints()", "Sprints Under Way")
		add("openSprints()", "Sprints Not Closed")
		add("futureSprints()", "Sprints Not Started")
		add("closedSprints()", "Closed Sprints")
		return fromRows(`SELECT name,name FROM work_sprints WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) AND state<>'closed' ORDER BY name LIMIT 100`, t, s.projects)
	case "labels":
		return fromRows(`SELECT l,l FROM (SELECT DISTINCT unnest(i.labels) l FROM work_issues i WHERE i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND `+s.sees("i")+`) x ORDER BY l LIMIT 200`, t, s.projects)
	case "component":
		return fromRows(`SELECT DISTINCT name,name FROM work_components WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) AND NOT archived ORDER BY name LIMIT 200`, t, s.projects)
	case "key":
		add("watchedIssues()", "Issues You Watch")
		add("votedIssues()", "Issues You Voted For")
		add("myApprovals()", "Waiting for Your Approval")
		add("pendingApprovals()", "Waiting for an Approval")
		add(`linkedIssues("")`, "Issues Linked to an Issue")
		add(`childIssuesOf("")`, "Every Level Under an Issue")
		add(`updatedBy("", -14d)`, "Changed by a Person")
		add("issueHistory()", "Issues You Opened Lately")
	case "fixVersion", "affectedVersion":
		add("unreleasedVersions()", "Versions Not Released")
		add("releasedVersions()", "Released Versions")
		add("earliestUnreleasedVersion()", "Next Version to Release")
		add("latestReleasedVersion()", "Last Released Version")
		return fromRows(`SELECT DISTINCT name,name FROM work_versions WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) AND NOT archived ORDER BY name LIMIT 200`, t, s.projects)
	case "created", "updated", "resolved", "due", "start", "worklogDate", "lastViewed":
		for _, d := range []string{"-1d", "-7d", "-30d", "startOfDay()", "startOfWeek()", "startOfMonth()", "startOfYear()", "now()"} {
			add(d, d)
		}
	case "comment", "summary", "description", "text", "worklogComment":
		add(`""`, "Words to Find")
	case "attachments":
		add("EMPTY", "None")
	case "timeSpent", "originalEstimate", "remainingEstimate":
		for _, d := range []string{"30m", "2h", "1d", "1w"} {
			add(d, d)
		}
	case "level":
		return fromRows(`SELECT DISTINCT name,name FROM work_security_levels WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) AND NOT archived ORDER BY name LIMIT 100`, t, s.projects)
	case "issueLinkType":
		return fromRows(`SELECT x.n,x.n FROM (SELECT name n FROM work_link_types WHERE tenant_id=$1 UNION SELECT outward FROM work_link_types WHERE tenant_id=$1 UNION SELECT inward FROM work_link_types WHERE tenant_id=$1) x ORDER BY 1 LIMIT 100`, t)
	case "requestType":
		return fromRows(`SELECT DISTINCT name,name FROM work_request_types WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) ORDER BY name LIMIT 100`, t, s.projects)
	case "form":
		return fromRows(`SELECT DISTINCT name,name FROM work_forms WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) ORDER BY name LIMIT 100`, t, s.projects)
	case "organisation":
		return fromRows(`SELECT DISTINCT o.name,o.name FROM work_orgs o JOIN work_issues i ON i.org_id=o.id AND i.tenant_id=o.tenant_id WHERE o.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND `+s.sees("i")+` ORDER BY o.name LIMIT 100`, t, s.projects)
	case "sla":
		for _, f := range slaFunctionNames {
			add(f, titleish(strings.TrimSuffix(f, "()")))
		}
		return fromRows(`SELECT DISTINCT name,name FROM work_slas WHERE tenant_id=$1 AND project_id=ANY($2::uuid[]) ORDER BY name LIMIT 100`, t, s.projects)
	case "filter":
		return fromRows(`SELECT f.name,f.name FROM work_filters f WHERE f.tenant_id=$1 AND `+visibleSQL("f")+` ORDER BY lower(f.name) LIMIT 100`, t, v.UserID, groupsOf(v))
	case "asset":
		add(`assetsOf("")`, "Assets Matching a Search")
	}
	return nil
}

// BulkInput changes many issues at once: keys, or a query's results. The
// fields, dates and estimates follow the same rules as a single change.
// statusId moves issues through their workflows, moveTo to another project;
// watch is watch or unwatch; end is archive or trash, done last.
type BulkInput struct {
	Keys          []string                   `json:"keys"`
	WQL           string                     `json:"wql"`
	Priority      string                     `json:"priority"`
	AssigneeID    *string                    `json:"assigneeId"`
	AddLabels     []string                   `json:"addLabels"`
	RemoveLabels  []string                   `json:"removeLabels"`
	StartDate     *string                    `json:"startDate"`
	DueDate       *string                    `json:"dueDate"`
	StoryPoints   *float64                   `json:"storyPoints"`
	ParentID      *string                    `json:"parentId"`
	ComponentIDs  *[]string                  `json:"componentIds"`
	FixVersionIDs *[]string                  `json:"fixVersionIds"`
	SecurityID    *string                    `json:"securityId"`
	Fields        map[string]json.RawMessage `json:"fields"`
	StatusID      string                     `json:"statusId"`
	Resolution    string                     `json:"resolution"`
	Flagged       *bool                      `json:"flagged"`
	Watch         string                     `json:"watch"`
	MoveTo        string                     `json:"moveTo"`
	End           string                     `json:"end"`
}

// edits says whether the change edits fields of the issue itself.
func (in BulkInput) edits() bool {
	return in.Priority != "" || in.AssigneeID != nil || len(in.AddLabels) > 0 || len(in.RemoveLabels) > 0 || in.StartDate != nil || in.DueDate != nil || in.StoryPoints != nil ||
		in.ParentID != nil || in.ComponentIDs != nil || in.FixVersionIDs != nil || in.SecurityID != nil || len(in.Fields) > 0
}

func (in BulkInput) check() error {
	if !in.edits() && in.StatusID == "" && in.Flagged == nil && in.Watch == "" && in.MoveTo == "" && in.End == "" {
		return refuse(400, "Choose a change")
	}
	if in.Watch != "" && in.Watch != "watch" && in.Watch != "unwatch" {
		return refuse(400, "watch is watch or unwatch")
	}
	if in.End != "" && in.End != "archive" && in.End != "trash" {
		return refuse(400, "end is archive or trash")
	}
	return nil
}

// bulkOne makes a bulk change to one issue, step by step through the issue
// API as the caller. It stops at the first step refused.
func (m *Module) bulkOne(ctx context.Context, r *http.Request, v Viewer, in BulkInput, key string) (string, error) {
	x, _, _, err := m.issue(ctx, v, key)
	if err != nil {
		return Cut(key, 30), refuse(404, "Not found")
	}
	base := "/api/work/issues/" + x.id
	done := 0
	call := func(method, path string, body map[string]any) error {
		var payload any
		if body != nil {
			payload = body
		}
		status, raw, err := m.callJSON(ctx, r, method, base+path, payload)
		if err == nil && status < 300 {
			done++
			return nil
		}
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = "Not changed"
		}
		if done > 0 {
			e.Error = "Partly changed. " + e.Error
		}
		return refuse(409, Cut(e.Error, 200))
	}
	// Each step names the revision the step before left.
	revision := func() int {
		n := 0
		_ = m.DB.QueryRow(ctx, `SELECT revision FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&n)
		return n
	}
	if in.edits() {
		body := map[string]any{"revision": x.revision}
		if in.Priority != "" {
			body["priority"] = in.Priority
		}
		if in.AssigneeID != nil {
			body["assigneeId"] = *in.AssigneeID
		}
		if in.StartDate != nil {
			body["startDate"] = *in.StartDate
		}
		if in.DueDate != nil {
			body["dueDate"] = *in.DueDate
		}
		if in.StoryPoints != nil {
			body["storyPoints"] = *in.StoryPoints
		}
		if in.ParentID != nil {
			body["parentId"] = *in.ParentID
		}
		if in.ComponentIDs != nil {
			body["componentIds"] = *in.ComponentIDs
		}
		if in.FixVersionIDs != nil {
			body["fixVersionIds"] = *in.FixVersionIDs
		}
		if in.SecurityID != nil {
			body["securityId"] = *in.SecurityID
		}
		if len(in.Fields) > 0 {
			body["fields"] = in.Fields
		}
		if len(in.AddLabels) > 0 || len(in.RemoveLabels) > 0 {
			var labels []string
			_ = m.DB.QueryRow(ctx, `SELECT labels FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&labels)
			next := []string{}
			for _, l := range labels {
				if !containsFold(in.RemoveLabels, l) {
					next = append(next, l)
				}
			}
			for _, l := range in.AddLabels {
				if !containsFold(next, l) {
					next = append(next, l)
				}
			}
			body["labels"] = next
		}
		if err := call("PUT", "", body); err != nil {
			return x.key, err
		}
	}
	if in.Flagged != nil {
		if err := call("PUT", "/flag", map[string]any{"flagged": *in.Flagged}); err != nil {
			return x.key, err
		}
	}
	if in.StatusID != "" && in.StatusID != x.statusID {
		if err := call("POST", "/transition", map[string]any{"statusId": in.StatusID, "resolution": in.Resolution, "revision": revision()}); err != nil {
			return x.key, err
		}
	}
	if in.Watch != "" {
		if err := call(map[string]string{"watch": "POST", "unwatch": "DELETE"}[in.Watch], "/watchers", nil); err != nil {
			return x.key, err
		}
	}
	if in.MoveTo != "" {
		if err := call("POST", "/move", map[string]any{"projectId": in.MoveTo, "revision": revision()}); err != nil {
			return x.key, err
		}
	}
	switch in.End {
	case "archive":
		err = call("POST", "/archive", nil)
	case "trash":
		err = call("DELETE", "", nil)
	}
	return x.key, err
}

// BulkResult says what changed and what did not, issue by issue.
type BulkResult struct {
	Changed []string      `json:"changed"`
	Failed  []BulkFailure `json:"failed"`
}

// BulkFailure is one issue that did not change.
type BulkFailure struct {
	Key     string `json:"key"`
	Message string `json:"message"`
}

// bulk changes each issue through the issue API as the caller, so every
// change has its own rights check, history, notices and audit entry.
func (m *Module) bulk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in BulkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.API == nil {
		platform.Error(w, 503, "Bulk changes are not available")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients may not change issues in bulk")
		return
	}
	if err := in.check(); err != nil {
		fail(w, err, "Bulk")
		return
	}
	v := m.viewer(r)
	if err := m.allow(ctx, v.UserID, "bulk", bulksPerMinute); err != nil {
		fail(w, err, "Bulk")
		return
	}
	keys := in.Keys
	if in.WQL != "" {
		s, err := m.scopeOf(ctx, r, v)
		if err != nil {
			fail(w, err, "Bulk")
			return
		}
		c, err := m.run(ctx, s, in.WQL)
		if err != nil {
			failWQL(w, err)
			return
		}
		page, err := m.searchPage(ctx, c, 0, maxBulk+1)
		if err != nil {
			fail(w, err, "Bulk")
			return
		}
		keys = nil
		for _, x := range page.Items {
			keys = append(keys, x.Key)
		}
	}
	if len(keys) == 0 {
		platform.Error(w, 400, "Name the issues to change")
		return
	}
	if len(keys) > maxBulk {
		platform.Error(w, 400, fmt.Sprintf("Change at most %d issues at once", maxBulk))
		return
	}
	out := BulkResult{Changed: []string{}, Failed: []BulkFailure{}}
	for _, key := range keys {
		name, err := m.bulkOne(ctx, r, v, in, key)
		if err != nil {
			out.Failed = append(out.Failed, BulkFailure{name, err.Error()})
			continue
		}
		out.Changed = append(out.Changed, name)
	}
	platform.Audit(m.DB, r, "work.bulk", fmt.Sprintf("%d changed, %d not", len(out.Changed), len(out.Failed)), "success")
	platform.JSON(w, 200, out)
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
