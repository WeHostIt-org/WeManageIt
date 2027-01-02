package work

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// How a person likes their issue lists: the columns, the view beside them
// and whether single-key shortcuts work.

// schemaV23 adds the preferences.
const schemaV23 = `
CREATE TABLE IF NOT EXISTS work_preferences(
 user_id text PRIMARY KEY,
 columns text[] NOT NULL DEFAULT '{}' CHECK(cardinality(columns)<=30),
 view text NOT NULL DEFAULT 'list' CHECK(view IN('list','split')),
 shortcuts boolean NOT NULL DEFAULT true,
 updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('work',23) ON CONFLICT DO NOTHING;`

// schemaV37 lets a filter remember how a project's list showed it.
const schemaV37 = `
ALTER TABLE work_filters ADD COLUMN IF NOT EXISTS view jsonb;
INSERT INTO module_migrations VALUES('work',37) ON CONFLICT DO NOTHING;`

// schemaV36 adds the details a person pinned.
const schemaV36 = `
ALTER TABLE work_preferences ADD COLUMN IF NOT EXISTS pinned_fields text[] NOT NULL DEFAULT '{}' CHECK(cardinality(pinned_fields)<=30);
INSERT INTO module_migrations VALUES('work',36) ON CONFLICT DO NOTHING;`

// schemaV61 keeps whether an issue opens beside a project's page or over it.
const schemaV61 = `
ALTER TABLE work_preferences ADD COLUMN IF NOT EXISTS issue_opens text NOT NULL DEFAULT 'panel' CHECK(issue_opens IN('panel','popup'));
INSERT INTO module_migrations VALUES('work',61) ON CONFLICT DO NOTHING;`

// ListColumns are the columns a list may show beside the key and the
// summary; a custom field is cf: and its ID.
var ListColumns = []string{"type", "status", "resolution", "priority", "assignee", "reporter", "labels", "components", "fixVersions", "sprint", "parent",
	"start", "due", "storyPoints", "size", "estimate", "spent", "created", "updated", "resolved", "rank"}

// extraColumns are the ones a list row does not carry by itself.
var extraColumns = []string{"reporter", "components", "fixVersions", "sprint", "parent", "start", "estimate", "spent", "resolved"}

var defaultListColumns = []string{"status", "priority", "assignee", "updated"}

const maxListColumns = 30

// WorkPreferences is how the caller likes Work.
type WorkPreferences struct {
	// Columns are the list columns after Key and Summary, in order.
	Columns []string `json:"columns"`
	// View is list, or split: the chosen issue beside the list.
	View string `json:"view"`
	// IssueOpens is panel, or popup: how an issue chosen on a project's page
	// opens, beside the page or over it. Left out, it stays as it is.
	IssueOpens string `json:"issueOpens"`
	// Shortcuts says whether single-key shortcuts work.
	Shortcuts bool `json:"shortcuts"`
	// PinnedFields are the details shown first on an issue, in order: a
	// field's name, or a custom field's ID. Left out, they stay as they are.
	PinnedFields []string `json:"pinnedFields"`
	// Workday is the tenant's working day and week, for writing durations;
	// it changes in Work settings, not here.
	Workday Workday `json:"workday"`
}

func (m *Module) preferences(ctx context.Context, userID string) (WorkPreferences, error) {
	p := WorkPreferences{Columns: slices.Clone(defaultListColumns), View: "list", IssueOpens: "panel", Shortcuts: true, PinnedFields: []string{}}
	err := m.DB.QueryRow(ctx, `SELECT columns,view,shortcuts,pinned_fields,issue_opens FROM work_preferences WHERE tenant_id=$1 AND user_id=$2`, tenantOf(ctx), userID).Scan(&p.Columns, &p.View, &p.Shortcuts, &p.PinnedFields, &p.IssueOpens)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	if err == nil {
		p.Workday, err = m.workday(ctx)
	}
	return p, err
}

func (m *Module) getPreferences(w http.ResponseWriter, r *http.Request) {
	p, err := m.preferences(r.Context(), m.viewer(r).UserID)
	if err != nil {
		fail(w, err, "Preferences")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) putPreferences(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in WorkPreferences
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Columns = unique(in.Columns)
	if len(in.Columns) > maxListColumns {
		platform.Error(w, 400, "Choose at most "+itoa(maxListColumns)+" columns")
		return
	}
	for _, c := range in.Columns {
		if !validColumn(c) {
			platform.Error(w, 400, "columns are "+strings.Join(ListColumns, ", ")+" and cf: with a custom field's ID")
			return
		}
	}
	if in.View != "list" && in.View != "split" {
		platform.Error(w, 400, "view is list or split")
		return
	}
	if in.IssueOpens != "" && in.IssueOpens != "panel" && in.IssueOpens != "popup" {
		platform.Error(w, 400, "issueOpens is panel or popup")
		return
	}
	if in.PinnedFields != nil {
		in.PinnedFields = unique(in.PinnedFields)
	}
	if len(in.PinnedFields) > maxListColumns || slices.ContainsFunc(in.PinnedFields, func(f string) bool { return f == "" || len(f) > 100 }) {
		platform.Error(w, 400, "Pin at most "+itoa(maxListColumns)+" fields, each a name or an ID of up to 100 characters")
		return
	}
	if err := m.DB.QueryRow(ctx, `INSERT INTO work_preferences(tenant_id,user_id,columns,view,shortcuts,pinned_fields,issue_opens) VALUES($1,$2,$3,$4,$5,COALESCE($6::text[],'{}'),COALESCE(NULLIF($7,''),'panel'))
 ON CONFLICT(tenant_id,user_id) DO UPDATE SET columns=EXCLUDED.columns,view=EXCLUDED.view,shortcuts=EXCLUDED.shortcuts,
  pinned_fields=COALESCE($6::text[],work_preferences.pinned_fields),issue_opens=COALESCE(NULLIF($7,''),work_preferences.issue_opens),updated_at=now() RETURNING pinned_fields,issue_opens`, tenantOf(ctx), v.UserID, in.Columns, in.View, in.Shortcuts, in.PinnedFields, in.IssueOpens).Scan(&in.PinnedFields, &in.IssueOpens); err != nil {
		fail(w, err, "Preferences")
		return
	}
	in.Workday, _ = m.workday(ctx)
	platform.JSON(w, 200, in)
}

func validColumn(c string) bool {
	id, custom := strings.CutPrefix(c, "cf:")
	return custom && uuidPattern.MatchString(id) || slices.Contains(ListColumns, c)
}

// columnsOf reads the columns a request asks for, leaving out unknown ones.
func columnsOf(list string) []string {
	var out []string
	for _, c := range strings.Split(list, ",") {
		if c = strings.TrimSpace(c); validColumn(c) && len(out) < maxListColumns {
			out = append(out, c)
		}
	}
	return out
}

// addColumns fills rows with the columns asked for that a row does not carry:
// names and dates as text in Extra, custom fields as stored in Custom. A
// parent the caller may not see and a field they may not read stay out.
func (m *Module) addColumns(ctx context.Context, v Viewer, items []IssueRow, columns []string) error {
	if len(items) == 0 {
		return nil
	}
	t := tenantOf(ctx)
	at := make(map[string]*IssueRow, len(items))
	ids := make([]string, len(items))
	for i := range items {
		at[items[i].ID], ids[i] = &items[i], items[i].ID
	}
	if slices.ContainsFunc(columns, func(c string) bool { return slices.Contains(extraColumns, c) }) {
		kin, err := m.kin(ctx, v)
		if err != nil {
			return err
		}
		rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.reporter_name,
 COALESCE((SELECT string_agg(c.name,', ' ORDER BY c.name) FROM work_components c WHERE c.tenant_id=i.tenant_id AND c.id=ANY(i.component_ids)),''),
 COALESCE((SELECT string_agg(x.name,', ' ORDER BY x.name) FROM work_versions x WHERE x.tenant_id=i.tenant_id AND x.id=ANY(i.fix_version_ids)),''),
 COALESCE((SELECT s.name FROM work_sprints s WHERE s.tenant_id=i.tenant_id AND s.id=i.sprint_id),''),
 COALESCE((SELECT p.key FROM work_issues p WHERE p.tenant_id=i.tenant_id AND p.id=i.parent_id AND p.deleted_at IS NULL AND `+kin("p")+`),''),
 COALESCE(to_char(i.start_date,'YYYY-MM-DD'),''),i.original_estimate,i.time_spent,i.resolved_at
 FROM work_issues i WHERE i.tenant_id=$1 AND i.id=ANY($2::uuid[])`, t, ids)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, reporter, components, versions, sprint, parent, start string
			var estimate *int
			var spent int
			var resolved *time.Time
			if err := rows.Scan(&id, &reporter, &components, &versions, &sprint, &parent, &start, &estimate, &spent, &resolved); err != nil {
				return err
			}
			all := map[string]string{"reporter": reporter, "components": components, "fixVersions": versions, "sprint": sprint, "parent": parent, "start": start, "estimate": intString(estimate)}
			if spent > 0 {
				all["spent"] = strconv.Itoa(spent)
			}
			if resolved != nil {
				all["resolved"] = resolved.UTC().Format(time.RFC3339)
			}
			x := at[id]
			x.Extra = map[string]string{}
			for _, c := range columns {
				if all[c] != "" {
					x.Extra[c] = all[c]
				}
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
	}
	var want []string
	for _, c := range columns {
		if id, ok := strings.CutPrefix(c, "cf:"); ok {
			want = append(want, id)
		}
	}
	if len(want) == 0 {
		return nil
	}
	fields, err := m.fields(ctx)
	if err != nil {
		return err
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT issue_id::text,field_id::text,value FROM work_field_values WHERE tenant_id=$1 AND issue_id=ANY($2::uuid[]) AND field_id=ANY($3::uuid[])`, t, ids, want)
	if err != nil {
		return err
	}
	type cell struct {
		issue, field string
		value        []byte
	}
	cells, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cell, error) {
		var c cell
		return c, row.Scan(&c.issue, &c.field, &c.value)
	})
	if err != nil {
		return err
	}
	// A person shows by name.
	people := map[string]string{}
	rows, err = m.DB.Query(ctx, `SELECT u.id::text,COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username) FROM users u
 WHERE u.id::text IN(SELECT x.value#>>'{}' FROM work_field_values x WHERE x.tenant_id=$1 AND x.issue_id=ANY($2::uuid[]) AND x.field_id=ANY($3::uuid[]) AND jsonb_typeof(x.value)='string') AND `+memberOf, t, ids, want)
	if err != nil {
		return err
	}
	var id, name string
	if _, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error { people[id] = name; return nil }); err != nil {
		return err
	}
	for _, c := range cells {
		x := at[c.issue]
		i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == c.field })
		if i < 0 || !fields[i].visible(cans[x.ProjectID]) {
			continue
		}
		var who string
		if fields[i].Type == "user" && json.Unmarshal(c.value, &who) == nil && people[who] != "" {
			c.value, _ = json.Marshal(people[who])
		}
		if x.Custom == nil {
			x.Custom = map[string]json.RawMessage{}
		}
		x.Custom[c.field] = c.value
	}
	calc, err := m.calculate(ctx, v, fields, func(f Field) bool { return slices.Contains(want, f.ID) }, ids)
	if err != nil {
		return err
	}
	for id, values := range calc {
		x := at[id]
		for field, value := range values {
			i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == field })
			if !fields[i].visible(cans[x.ProjectID]) {
				continue
			}
			if x.Custom == nil {
				x.Custom = map[string]json.RawMessage{}
			}
			x.Custom[field] = value
		}
	}
	return nil
}

// orderSQL sorts issues i, with their type t and status s, by a field of
// orderFields. The caller adds what breaks ties.
func (m *Module) orderSQL(ctx context.Context, field string, desc bool) []string {
	dir := " ASC"
	if desc {
		dir = " DESC"
	}
	switch field {
	case "priority":
		return []string{m.byPriority(ctx) + dir}
	case "key":
		return []string{"i.project_id" + dir, "i.number" + dir}
	case "type":
		return []string{"t.name" + dir}
	case "status":
		return []string{"s.name" + dir}
	case "assignee", "reporter":
		// Nobody comes last either way.
		return []string{"(i." + field + "_name='')", "lower(i." + field + "_name)" + dir}
	case "size":
		return []string{"array_position(ARRAY['xs','s','m','l','xl','xxl'],i.size)" + dir + " NULLS LAST"}
	case "labels":
		return []string{"(SELECT min(lower(l)) FROM unnest(i.labels) l)" + dir + " NULLS LAST"}
	case "component":
		return []string{"(SELECT min(lower(o.name)) FROM work_components o WHERE o.tenant_id=i.tenant_id AND o.id=ANY(i.component_ids))" + dir + " NULLS LAST"}
	case "fixVersion":
		return []string{"(SELECT min(lower(o.name)) FROM work_versions o WHERE o.tenant_id=i.tenant_id AND o.id=ANY(i.fix_version_ids))" + dir + " NULLS LAST"}
	case "sprint":
		return []string{"(SELECT lower(o.name) FROM work_sprints o WHERE o.tenant_id=i.tenant_id AND o.id=i.sprint_id)" + dir + " NULLS LAST", "i.sprint_id"}
	case "rank":
		return []string{`i.rank COLLATE "C"` + dir}
	}
	col := map[string]string{"created": "created_at", "updated": "updated_at", "summary": "summary", "due": "due_date", "start": "start_date", "resolved": "resolved_at", "storyPoints": "story_points",
		"votes": "votes", "timeSpent": "time_spent", "originalEstimate": "original_estimate", "remainingEstimate": "remaining_estimate"}[field]
	return []string{"i." + col + dir + " NULLS LAST"}
}

// groupFields are what a list may be grouped by: one value an issue.
var groupFields = []string{"status", "assignee", "priority", "type", "sprint"}

// sortOf reads sort and dir from a request: the ORDER BY it names, or
// nothing for a request without dir (each list keeps its own default).
func (m *Module) sortOf(ctx context.Context, sort, dir string) (string, string) {
	sort = canonicalField(sort)
	if dir != "asc" && dir != "desc" || !slices.Contains(orderFields, sort) {
		return "", ""
	}
	return strings.Join(append(m.orderSQL(ctx, sort, dir == "desc"), "i.updated_at DESC", "i.id"), ","), sort
}

// grouped puts the issues of one group together, before the order in them.
func (m *Module) grouped(ctx context.Context, group, order string) string {
	if !slices.Contains(groupFields, group) {
		return order
	}
	return strings.Join(m.orderSQL(ctx, group, false), ",") + "," + order
}
