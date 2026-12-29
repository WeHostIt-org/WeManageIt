package errortracking

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Issue is one error of an application, however often it happened.
type Issue struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	Project   string `json:"project"`
	Number    int    `json:"number"`
	Title     string `json:"title"`
	// Culprit is where it happens.
	Culprit  string `json:"culprit"`
	Platform string `json:"platform"`
	Level    string `json:"level"`
	// Status is unresolved, resolved or ignored.
	Status string `json:"status"`
	// ResolvedIn is the release that fixed it; NextRelease says the next
	// one will.
	ResolvedIn    string     `json:"resolvedIn"`
	NextRelease   bool       `json:"nextRelease"`
	IgnoredUntil  *time.Time `json:"ignoredUntil"`
	IgnoredEvents *int64     `json:"ignoredEvents"`
	Assignee      string     `json:"assignee"`
	FirstAt       time.Time  `json:"firstAt"`
	LastAt        time.Time  `json:"lastAt"`
	Events        int64      `json:"events"`
	Users         int64      `json:"users"`
	FirstRelease  string     `json:"firstRelease"`
	LastRelease   string     `json:"lastRelease"`
	RegressedAt   *time.Time `json:"regressedAt"`
	Revision      int        `json:"revision"`
	// Trend counts events in equal parts of the time asked for.
	Trend []int64 `json:"trend"`
}

// IssueList is a page of issues.
type IssueList struct {
	Total int     `json:"total"`
	Items []Issue `json:"items"`
	// Environments are those the listed projects reported from.
	Environments []string `json:"environments"`
}

const issueColumns = `i.id::text,i.project_id::text,p.name,i.number,i.title,i.culprit,i.platform,i.level,i.status,i.resolved_in,i.next_release,i.ignored_until,i.ignored_events,i.assignee,i.first_at,i.last_at,i.events,i.users,i.first_release,i.last_release,i.regressed_at,i.revision`

func scanIssue(row pgx.CollectableRow) (x Issue, err error) {
	x.Trend = []int64{}
	err = row.Scan(&x.ID, &x.ProjectID, &x.Project, &x.Number, &x.Title, &x.Culprit, &x.Platform, &x.Level, &x.Status, &x.ResolvedIn, &x.NextRelease, &x.IgnoredUntil, &x.IgnoredEvents,
		&x.Assignee, &x.FirstAt, &x.LastAt, &x.Events, &x.Users, &x.FirstRelease, &x.LastRelease, &x.RegressedAt, &x.Revision)
	return
}

// span is the time a request asks for: days back, in hours for one day.
func (m *Module) span(r *http.Request) (from time.Time, step time.Duration, parts int) {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 || days > 365 {
		days = 14
	}
	now := m.now().UTC()
	if days == 1 {
		return now.Truncate(time.Hour).Add(-23 * time.Hour), time.Hour, 24
	}
	return now.Truncate(24*time.Hour).AddDate(0, 0, 1-days), 24 * time.Hour, days
}

func like(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

func (m *Module) listIssues(w http.ResponseWriter, r *http.Request) {
	out := IssueList{Items: []Issue{}, Environments: []string{}}
	if !m.reads(r) {
		platform.JSON(w, 200, out)
		return
	}
	q := r.URL.Query()
	from, step, parts := m.span(r)
	where, args := `i.tenant_id=$1 AND i.last_at>=$2`, []any{owner(r), from}
	add := func(sql string, v any) {
		args = append(args, v)
		where += " AND " + strings.ReplaceAll(sql, "$$", "$"+strconv.Itoa(len(args)))
	}
	if v := q.Get("project"); v != "" {
		if !uuidText.MatchString(v) {
			platform.Error(w, 400, "Unknown project")
			return
		}
		add(`i.project_id=$$`, v)
	}
	switch v := q.Get("status"); v {
	case "all":
	case "", "unresolved", "resolved", "ignored":
		if v == "" {
			v = "unresolved"
		}
		add(`i.status=$$`, v)
	default:
		platform.Error(w, 400, "status is unresolved, resolved, ignored or all")
		return
	}
	if v := line(q.Get("q"), 200); v != "" {
		add(`(i.title ILIKE $$ OR i.culprit ILIKE $$)`, like(v))
	}
	if v := q.Get("level"); v != "" {
		add(`i.level=$$`, v)
	}
	if v := q.Get("environment"); v != "" {
		add(`EXISTS(SELECT 1 FROM error_hours h WHERE h.issue_id=i.id AND h.hour>=$2 AND h.environment=$$)`, v)
	}
	if v := q.Get("release"); v != "" {
		add(`(i.first_release=$$ OR i.last_release=$$ OR EXISTS(SELECT 1 FROM error_events e WHERE e.issue_id=i.id AND e.release=$$))`, v)
	}
	switch v := q.Get("assignee"); v {
	case "":
	case "me":
		add(`i.assignee=$$`, platform.CurrentUser(r).Username)
	case "none":
		where += ` AND i.assignee=''`
	default:
		add(`i.assignee=$$`, v)
	}
	order, ok := map[string]string{"": "i.last_at DESC", "last": "i.last_at DESC", "first": "i.first_at DESC", "events": "i.events DESC", "users": "i.users DESC"}[q.Get("sort")]
	if !ok {
		platform.Error(w, 400, "sort is last, first, events or users")
		return
	}
	limit, offset := 50, 0
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 200 {
		limit = n
	}
	if n, err := strconv.Atoi(q.Get("offset")); err == nil && n > 0 && n <= 100_000 {
		offset = n
	}
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not load the issues") }
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM error_issues i WHERE `+where, args...).Scan(&out.Total); err != nil {
		fail()
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+issueColumns+` FROM error_issues i JOIN error_projects p ON p.id=i.project_id WHERE `+where+` ORDER BY `+order+`,i.id LIMIT `+strconv.Itoa(limit)+` OFFSET `+strconv.Itoa(offset), args...)
	if err == nil {
		out.Items, err = pgx.CollectRows(rows, scanIssue)
	}
	if err == nil {
		err = m.trends(ctx, out.Items, from, step, parts, q.Get("environment"))
	}
	if err == nil {
		rows, err = m.DB.Query(ctx, `SELECT DISTINCT environment FROM error_hours WHERE tenant_id=$1 AND hour>=$2 ORDER BY 1 LIMIT 100`, owner(r), from)
	}
	if err == nil {
		out.Environments, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil {
		fail()
		return
	}
	platform.JSON(w, 200, out)
}

// trends counts the events of issues in equal parts of a time.
func (m *Module) trends(ctx context.Context, list []Issue, from time.Time, step time.Duration, parts int, environment string) error {
	ids, at := []string{}, map[string]int{}
	for i := range list {
		ids = append(ids, list[i].ID)
		at[list[i].ID] = i
		list[i].Trend = make([]int64, parts)
	}
	rows, err := m.DB.Query(ctx, `SELECT issue_id::text,floor(extract(epoch FROM hour-$2::timestamptz)/$3)::int,sum(events)::bigint FROM error_hours WHERE issue_id=ANY($1::uuid[]) AND hour>=$2 AND ($4='' OR environment=$4) GROUP BY 1,2`,
		ids, from, int64(step.Seconds()), environment)
	if err != nil {
		return err
	}
	var id string
	var part int
	var n int64
	_, err = pgx.ForEachRow(rows, []any{&id, &part, &n}, func() error {
		if part >= 0 && part < parts {
			list[at[id]].Trend[part] = n
		}
		return nil
	})
	return err
}

// issue finds the issue a request names in the caller's own tenant.
func (m *Module) issue(w http.ResponseWriter, r *http.Request) (Issue, bool) {
	if id := r.PathValue("id"); uuidText.MatchString(id) && m.reads(r) {
		x, err := m.oneIssue(r.Context(), m.DB, owner(r), id)
		if err == nil {
			return x, true
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 500, "Could not load the issue")
			return Issue{}, false
		}
	}
	platform.Error(w, 404, "Issue not found")
	return Issue{}, false
}

func (m *Module) oneIssue(ctx context.Context, q querier, tenantID int64, id string) (Issue, error) {
	rows, err := q.Query(ctx, `SELECT `+issueColumns+` FROM error_issues i JOIN error_projects p ON p.id=i.project_id WHERE i.id=$1 AND i.tenant_id=$2`, id, tenantID)
	if err != nil {
		return Issue{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanIssue)
}

// mayTriage is issue for those who may change it.
func (m *Module) mayTriage(w http.ResponseWriter, r *http.Request) (Issue, bool) {
	x, ok := m.issue(w, r)
	if ok && !m.triages(r) {
		platform.Error(w, 403, "Changing issues needs the Operator role or the Errors right")
		return x, false
	}
	return x, ok
}

// Share is one value and how many of the kept events have it.
type Share struct {
	Value string `json:"value"`
	Count int64  `json:"count"`
}

// Tag is what the kept events say under one name.
type Tag struct {
	Name   string  `json:"name"`
	Values []Share `json:"values"`
}

// Group is one of the groups of events an issue is made of.
type Group struct {
	Hash  string `json:"hash"`
	Title string `json:"title"`
	Kept  int    `json:"kept"`
}

// IssueDetail is an issue with what its events have in common.
type IssueDetail struct {
	Issue
	From time.Time `json:"from"`
	// Hours is the length of one part of the trend.
	Hours        int       `json:"hours"`
	Environments []Share   `json:"environments"`
	Releases     []Share   `json:"releases"`
	Tags         []Tag     `json:"tags"`
	Groups       []Group   `json:"groups"`
	Deployed     []Release `json:"deployed"`
	// Stack is the one that runs the application, when the project names it.
	Stack string `json:"stack"`
	Kept  int    `json:"kept"`
}

func (m *Module) getIssue(w http.ResponseWriter, r *http.Request) {
	x, ok := m.issue(w, r)
	if !ok {
		return
	}
	d, err := m.detail(r, x)
	if err != nil {
		platform.Error(w, 500, "Could not load the issue")
		return
	}
	platform.JSON(w, 200, d)
}

func (m *Module) detail(r *http.Request, x Issue) (IssueDetail, error) {
	ctx := r.Context()
	from, step, parts := m.span(r)
	list := []Issue{x}
	if err := m.trends(ctx, list, from, step, parts, ""); err != nil {
		return IssueDetail{}, err
	}
	d := IssueDetail{Issue: list[0], From: from, Hours: int(step.Hours()), Tags: []Tag{}, Deployed: []Release{}}
	shares := func(sql string) ([]Share, error) {
		rows, err := m.DB.Query(ctx, sql, x.ID)
		if err != nil {
			return nil, err
		}
		out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Share])
		return append([]Share{}, out...), err
	}
	var err error
	if d.Environments, err = shares(`SELECT environment,sum(events)::bigint FROM error_hours WHERE issue_id=$1 GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 20`); err != nil {
		return d, err
	}
	if d.Releases, err = shares(`SELECT release,count(*) FROM error_events WHERE issue_id=$1 AND release<>'' GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 20`); err != nil {
		return d, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM error_events WHERE issue_id=$1`, x.ID).Scan(&d.Kept); err != nil {
		return d, err
	}
	rows, err := m.DB.Query(ctx, `SELECT t.key,t.value,count(*) FROM (SELECT data FROM error_events WHERE issue_id=$1 ORDER BY at DESC LIMIT 200) e,jsonb_each_text(e.data->'tags') t GROUP BY 1,2 ORDER BY 1,3 DESC,2`, x.ID)
	if err != nil {
		return d, err
	}
	var name, value string
	var n int64
	if _, err = pgx.ForEachRow(rows, []any{&name, &value, &n}, func() error {
		if k := len(d.Tags); k == 0 || d.Tags[k-1].Name != name {
			d.Tags = append(d.Tags, Tag{Name: name})
		}
		if t := &d.Tags[len(d.Tags)-1]; len(t.Values) < 10 {
			t.Values = append(t.Values, Share{value, n})
		}
		return nil
	}); err != nil {
		return d, err
	}
	rows, err = m.DB.Query(ctx, `SELECT encode(g.hash,'hex'),g.title,(SELECT count(*) FROM error_events e WHERE e.issue_id=g.issue_id AND e.hash=g.hash)::int FROM error_groups g WHERE g.issue_id=$1 ORDER BY 3 DESC,1 LIMIT 100`, x.ID)
	if err != nil {
		return d, err
	}
	if d.Groups, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Group]); err != nil {
		return d, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT COALESCE(settings->'deploys'->>'stack','') FROM error_projects WHERE id=$1`, x.ProjectID).Scan(&d.Stack); err != nil {
		return d, err
	}
	all, err := m.releases(ctx, x.ProjectID, owner(r))
	for _, v := range all {
		if at := v.CreatedAt; !at.Before(from) || (v.DeployedAt != nil && !v.DeployedAt.Before(from)) {
			d.Deployed = append(d.Deployed, v)
		}
	}
	return d, err
}

// IssueInput changes an issue.
type IssueInput struct {
	Status string `json:"status"`
	// ResolvedIn names the release that fixed it; NextRelease says the
	// next one will. Neither means it is fixed everywhere now.
	ResolvedIn  string `json:"resolvedIn"`
	NextRelease bool   `json:"nextRelease"`
	// IgnoreHours and IgnoreEvents end ignoring after a time or when it
	// happened that many times more; 0 is never.
	IgnoreHours  int    `json:"ignoreHours"`
	IgnoreEvents int64  `json:"ignoreEvents"`
	Assignee     string `json:"assignee"`
	Revision     int    `json:"revision"`
}

// person says whether a username is of someone who may have an issue of the
// caller's tenant.
func (m *Module) person(r *http.Request, name string) (ok bool, err error) {
	ctx, id := tenant.AsPlatform(r.Context()), owner(r)
	if id == int64(tenant.Platform) {
		err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username=$1)`, name).Scan(&ok)
		return
	}
	err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u JOIN tenant_members t ON t.user_id=u.id AND t.removed_at IS NULL WHERE u.username=$1 AND t.tenant_id=$2)`, name, id).Scan(&ok)
	return
}

func (m *Module) updateIssue(w http.ResponseWriter, r *http.Request) {
	x, ok := m.mayTriage(w, r)
	var in IssueInput
	if !ok || !platform.Decode(w, r, &in) {
		return
	}
	in.ResolvedIn, in.Assignee = line(in.ResolvedIn, 200), strings.TrimSpace(in.Assignee)
	msg := ""
	switch {
	case !slices.Contains([]string{"unresolved", "resolved", "ignored"}, in.Status):
		msg = "status is unresolved, resolved or ignored"
	case in.IgnoreHours < 0 || in.IgnoreHours > 24*365 || in.IgnoreEvents < 0 || in.IgnoreEvents > 1<<40:
		msg = "Ignore for up to a year, or for a number of further events"
	case in.ResolvedIn != "" && in.NextRelease:
		msg = "Name a release or choose the next one, not both"
	}
	ctx := r.Context()
	if msg == "" && in.Assignee != "" && in.Assignee != x.Assignee {
		known, err := m.person(r, in.Assignee)
		if err != nil {
			platform.Error(w, 500, "Could not save the issue")
			return
		}
		if !known {
			msg = "There is nobody named " + in.Assignee + " here"
		}
	}
	if msg == "" && in.ResolvedIn != "" {
		var known bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM error_releases WHERE project_id=$1 AND version=$2)`, x.ProjectID, in.ResolvedIn).Scan(&known); err != nil {
			platform.Error(w, 500, "Could not save the issue")
			return
		}
		if !known {
			msg = "The project has no release " + in.ResolvedIn
		}
	}
	if msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	now := m.now().UTC()
	resolvedAt, until, events := (*time.Time)(nil), (*time.Time)(nil), (*int64)(nil)
	switch in.Status {
	case "resolved":
		resolvedAt = &now
	case "ignored":
		if in.IgnoreHours > 0 {
			t := now.Add(time.Duration(in.IgnoreHours) * time.Hour)
			until = &t
		}
		if in.IgnoreEvents > 0 {
			n := x.Events + in.IgnoreEvents
			events = &n
		}
	}
	if in.Status != "resolved" {
		in.ResolvedIn, in.NextRelease = "", false
	}
	// Assigning someone keeps how the issue is resolved or ignored.
	keep := in.Status == x.Status && in.Assignee != x.Assignee
	tag, err := m.DB.Exec(ctx, `UPDATE error_issues SET status=$4,assignee=$5,revision=revision+1,
 resolved_at=CASE WHEN $11 THEN resolved_at ELSE $6 END,resolved_in=CASE WHEN $11 THEN resolved_in ELSE $7 END,next_release=CASE WHEN $11 THEN next_release ELSE $8 END,
 ignored_until=CASE WHEN $11 THEN ignored_until ELSE $9 END,ignored_events=CASE WHEN $11 THEN ignored_events ELSE $10 END WHERE id=$1 AND tenant_id=$2 AND revision=$3`,
		x.ID, owner(r), in.Revision, in.Status, in.Assignee, resolvedAt, in.ResolvedIn, in.NextRelease, until, events, keep)
	if err != nil {
		platform.Error(w, 500, "Could not save the issue")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The issue changed meanwhile; reload it")
		return
	}
	m.audited(r, "errors.issue.update", x.ID, map[string]string{"status": x.Status, "assignee": x.Assignee}, in)
	if x, ok = m.issue(w, r); ok {
		platform.JSON(w, 200, x)
	}
}

func (m *Module) deleteIssue(w http.ResponseWriter, r *http.Request) {
	x, ok := m.issue(w, r)
	if !ok || !m.mustManage(w, r) {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM error_issues WHERE id=$1 AND tenant_id=$2`, x.ID, owner(r)); err != nil {
		platform.Error(w, 500, "Could not delete the issue")
		return
	}
	m.audited(r, "errors.issue.delete", x.ID, map[string]string{"title": x.Title}, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// EventRow is one kept event in a list.
type EventRow struct {
	ID          string    `json:"id"`
	At          time.Time `json:"at"`
	Environment string    `json:"environment"`
	Release     string    `json:"release"`
	TraceID     string    `json:"traceId"`
	Hash        string    `json:"hash"`
}

func (m *Module) listEvents(w http.ResponseWriter, r *http.Request) {
	x, ok := m.issue(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT event_id,at,environment,release,trace_id,encode(hash,'hex') FROM error_events WHERE issue_id=$1 AND tenant_id=$2 ORDER BY at DESC,id LIMIT 200`, x.ID, owner(r))
	var list []EventRow
	if err == nil {
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[EventRow])
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the events")
		return
	}
	platform.JSON(w, 200, append([]EventRow{}, list...))
}

// EventView is an event with those before and after it.
type EventView struct {
	Event
	Older string `json:"older"`
	Newer string `json:"newer"`
}

func (m *Module) getEvent(w http.ResponseWriter, r *http.Request) {
	x, ok := m.issue(w, r)
	if !ok {
		return
	}
	id := strings.ToLower(r.PathValue("event"))
	where, args := `e.event_id=$3`, []any{x.ID, owner(r), id}
	if id == "latest" {
		where, args = `true`, args[:2]
	} else if !hex32.MatchString(id) {
		platform.Error(w, 404, "Event not found")
		return
	}
	ctx := r.Context()
	var out EventView
	var raw []byte
	var hidden []byte
	err := m.DB.QueryRow(ctx, `SELECT e.data,p.settings,
 COALESCE((SELECT o.event_id FROM error_events o WHERE o.issue_id=e.issue_id AND (o.at,o.id)<(e.at,e.id) ORDER BY o.at DESC,o.id DESC LIMIT 1),''),
 COALESCE((SELECT o.event_id FROM error_events o WHERE o.issue_id=e.issue_id AND (o.at,o.id)>(e.at,e.id) ORDER BY o.at,o.id LIMIT 1),'')
 FROM error_events e JOIN error_projects p ON p.id=e.project_id WHERE e.issue_id=$1 AND e.tenant_id=$2 AND `+where+` ORDER BY e.at DESC,e.id DESC LIMIT 1`, args...).Scan(&raw, &hidden, &out.Older, &out.Newer)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Event not found")
		return
	}
	set := defaults()
	if err = errors.Join(err, json.Unmarshal(raw, &out.Event), json.Unmarshal(hidden, &set)); err != nil {
		platform.Error(w, 500, "Could not load the event")
		return
	}
	// Source maps may have come after the event.
	plain := []*Frame{}
	for i := range out.Exceptions {
		for j := range out.Exceptions[i].Frames {
			if f := &out.Exceptions[i].Frames[j]; !f.Mapped {
				f.address = f.File
				plain = append(plain, f)
			}
		}
	}
	waiting, stop := context.WithTimeout(ctx, mapWait)
	m.resolve(waiting, tenant.ID(owner(r)), x.ProjectID, &out.Event)
	stop()
	s := newScrubber(set.Privacy)
	for _, f := range plain {
		if f.Mapped {
			f.Before, f.Code, f.After = s.lines(f.Before), s.text(f.Code), s.lines(f.After)
		}
	}
	platform.JSON(w, 200, out)
}

// MergeInput names issues that are the same error.
type MergeInput struct {
	Issues []string `json:"issues"`
}

// mergeIssue makes other issues of the project part of this one. Their
// later events come here too.
func (m *Module) mergeIssue(w http.ResponseWriter, r *http.Request) {
	x, ok := m.mayTriage(w, r)
	var in MergeInput
	if !ok || !platform.Decode(w, r, &in) {
		return
	}
	sort.Strings(in.Issues)
	in.Issues = slices.Compact(in.Issues)
	if len(in.Issues) == 0 || len(in.Issues) > 50 || slices.Contains(in.Issues, x.ID) || slices.ContainsFunc(in.Issues, func(s string) bool { return !uuidText.MatchString(s) }) {
		platform.Error(w, 400, "Name 1 to 50 other issues of the project")
		return
	}
	ctx := r.Context()
	found := false
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text FROM error_issues WHERE (id=ANY($1::uuid[]) OR id=$2) AND project_id=$3 AND tenant_id=$4 ORDER BY id FOR UPDATE`, in.Issues, x.ID, x.ProjectID, owner(r))
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if found = len(ids) == len(in.Issues)+1; !found {
			return nil
		}
		for _, sql := range []string{
			`UPDATE error_groups SET issue_id=$2 WHERE issue_id=ANY($1::uuid[])`,
			`UPDATE error_events SET issue_id=$2 WHERE issue_id=ANY($1::uuid[])`,
			`INSERT INTO error_hours(project_id,issue_id,hour,environment,events,tenant_id) SELECT project_id,$2,hour,environment,sum(events),tenant_id FROM error_hours WHERE issue_id=ANY($1::uuid[]) GROUP BY project_id,hour,environment,tenant_id
 ON CONFLICT(issue_id,hour,environment) DO UPDATE SET events=error_hours.events+EXCLUDED.events`,
			`INSERT INTO error_people(issue_id,person,tenant_id) SELECT DISTINCT $2::uuid,person,tenant_id FROM error_people WHERE issue_id=ANY($1::uuid[]) ON CONFLICT DO NOTHING`,
			`UPDATE error_issues i SET events=i.events+o.events,first_at=LEAST(i.first_at,o.first_at),last_at=GREATEST(i.last_at,o.last_at),first_release=CASE WHEN o.first_at<i.first_at THEN o.first_release ELSE i.first_release END,
 last_release=CASE WHEN o.last_at>i.last_at THEN o.last_release ELSE i.last_release END,users=(SELECT count(*) FROM error_people WHERE issue_id=$2),revision=i.revision+1
 FROM (SELECT sum(events)::bigint events,min(first_at) first_at,max(last_at) last_at,(array_agg(first_release ORDER BY first_at))[1] first_release,(array_agg(last_release ORDER BY last_at DESC))[1] last_release FROM error_issues WHERE id=ANY($1::uuid[])) o WHERE i.id=$2`,
			`DELETE FROM error_issues WHERE id=ANY($1::uuid[]) AND id<>$2`,
		} {
			if _, err = tx.Exec(ctx, sql, in.Issues, x.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		platform.Error(w, 500, "Could not merge the issues")
		return
	}
	if !found {
		platform.Error(w, 404, "Issue not found")
		return
	}
	m.audited(r, "errors.issue.merge", x.ID, nil, in)
	if x, ok = m.issue(w, r); ok {
		platform.JSON(w, 200, x)
	}
}

// SplitInput names the group of events that is another error.
type SplitInput struct {
	Hash string `json:"hash"`
}

// splitIssue makes one of an issue's groups an issue of its own again. Its
// numbers are those of its kept events: how the rest divides is not known.
func (m *Module) splitIssue(w http.ResponseWriter, r *http.Request) {
	x, ok := m.mayTriage(w, r)
	var in SplitInput
	if !ok || !platform.Decode(w, r, &in) {
		return
	}
	hash, err := hex.DecodeString(in.Hash)
	if err != nil || len(hash) != 32 {
		platform.Error(w, 400, "hash is one of the issue's groups")
		return
	}
	ctx := r.Context()
	id, msg := platform.ID(), ""
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var groups, kept int
		var name string
		if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(title) FILTER (WHERE hash=$2),''),(SELECT count(*) FROM error_events WHERE issue_id=$1 AND hash=$2) FROM error_groups WHERE issue_id=$1`, x.ID, hash).Scan(&groups, &name, &kept); err != nil {
			return err
		}
		switch {
		case name == "":
			msg = "hash is one of the issue's groups"
		case groups < 2:
			msg = "The issue has only this group"
		case kept == 0:
			msg = "No event of this group is kept, so there is nothing to split off"
		}
		if msg != "" {
			return nil
		}
		var raw []byte
		var latest Event
		if err := tx.QueryRow(ctx, `SELECT data FROM error_events WHERE issue_id=$1 AND hash=$2 ORDER BY at DESC LIMIT 1`, x.ID, hash).Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &latest); err != nil {
			return err
		}
		name, culprit := title(&latest)
		var number int
		if err := tx.QueryRow(ctx, `UPDATE error_projects SET last_issue=last_issue+1 WHERE id=$1 RETURNING last_issue`, x.ProjectID).Scan(&number); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO error_issues(id,project_id,number,title,culprit,platform,level,first_at,last_at,events,first_release,last_release,tenant_id)
 SELECT $1,$2,$3,$4,$10,$5,$6,min(at),max(at),count(*),(array_agg(release ORDER BY at))[1],(array_agg(release ORDER BY at DESC))[1],$7 FROM error_events WHERE issue_id=$8 AND hash=$9`,
			id, x.ProjectID, number, name, latest.Platform, latest.Level, owner(r), x.ID, hash, culprit); err != nil {
			return err
		}
		for _, sql := range []string{
			`UPDATE error_groups SET issue_id=$1 WHERE issue_id=$2 AND hash=$3`,
			`UPDATE error_events SET issue_id=$1 WHERE issue_id=$2 AND hash=$3`,
		} {
			if _, err := tx.Exec(ctx, sql, id, x.ID, hash); err != nil {
				return err
			}
		}
		for _, sql := range []string{
			`INSERT INTO error_hours(project_id,issue_id,hour,environment,events,tenant_id) SELECT project_id,issue_id,date_trunc('hour',at,'UTC'),environment,count(*),tenant_id FROM error_events WHERE issue_id=$1 GROUP BY 1,2,3,4,6`,
			`UPDATE error_hours h SET events=GREATEST(h.events-n.events,0) FROM error_hours n WHERE n.issue_id=$1 AND h.issue_id=$2 AND h.hour=n.hour AND h.environment=n.environment`,
			`UPDATE error_issues SET events=GREATEST(events-(SELECT events FROM error_issues WHERE id=$1),0),revision=revision+1 WHERE id=$2`,
		} {
			args := []any{id, x.ID}
			if !strings.Contains(sql, "$2") {
				args = args[:1]
			}
			if _, err := tx.Exec(ctx, sql, args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		platform.Error(w, 500, "Could not split the issue")
		return
	}
	if msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	m.audited(r, "errors.issue.split", x.ID, nil, map[string]string{"hash": in.Hash, "issue": id})
	r.SetPathValue("id", id)
	if x, ok = m.issue(w, r); ok {
		platform.JSON(w, 201, x)
	}
}
