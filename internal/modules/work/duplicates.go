package work

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Find Duplicates (docs/WORK.md): issues that look like the same one, in
// groups, and the clean-up that keeps one copy of each. Nothing is erased:
// an extra copy goes to the trash or is closed as a duplicate, and what a
// clean-up did is kept so that it can be undone.

// schemaV80 keeps the pairs people said are not duplicates, and what each
// clean-up did.
const schemaV80 = `
CREATE TABLE IF NOT EXISTS work_not_duplicates(
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 other_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(issue_id,other_id),
 CHECK(issue_id<other_id));
CREATE TABLE IF NOT EXISTS work_cleanups(
 id uuid PRIMARY KEY,
 keep_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 extra_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 how text NOT NULL CHECK(how IN ('trash','close')),
 did jsonb NOT NULL DEFAULT '{}',
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 undone_at timestamptz);
INSERT INTO module_migrations VALUES('work',80) ON CONFLICT DO NOTHING;`

// indexesV80 runs once the tables have their tenant_id.
const indexesV80 = `
CREATE INDEX IF NOT EXISTS work_cleanups_keep ON work_cleanups(tenant_id,keep_id);
CREATE INDEX IF NOT EXISTS work_not_duplicates_other ON work_not_duplicates(tenant_id,other_id);`

const (
	maxDuplicateIssues  = 20000 // compared by text, the newest first
	maxDuplicateGroups  = 300   // of each kind
	maxDuplicateCopies  = 20    // in a group
	maxCommonWord       = 200   // a word in more titles says too little
	scansPerMinute      = 20
	cleanupsPerMinute   = 400
	duplicateScanBudget = "15s"
)

// DuplicateIssue is one copy in a group.
type DuplicateIssue struct {
	ID             string    `json:"id"`
	Key            string    `json:"key"`
	ProjectID      string    `json:"projectId"`
	Summary        string    `json:"summary"`
	TypeName       string    `json:"typeName"`
	TypeIcon       string    `json:"typeIcon"`
	StatusName     string    `json:"statusName"`
	StatusCategory string    `json:"statusCategory"`
	AssigneeID     string    `json:"assigneeId"`
	AssigneeName   string    `json:"assigneeName"`
	Comments       int       `json:"comments"`
	Files          int       `json:"files"`
	Children       int       `json:"children"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// DuplicateGroup is a set of issues that look like the same one. kind is
// source (imported from the same issue), title (the same title) or text
// (titles or descriptions that are close).
type DuplicateGroup struct {
	Kind string `json:"kind"`
	// Source is the issue they were imported from; SourceURL its address.
	Source    string `json:"source,omitempty"`
	SourceURL string `json:"sourceUrl,omitempty"`
	// KeepID is the copy suggested to keep: the one worked on most, and of
	// equals the one made here first.
	KeepID string           `json:"keepId"`
	Issues []DuplicateIssue `json:"issues"`
}

// Duplicates are the groups found. truncated says there are more, or more
// issues than are compared.
type Duplicates struct {
	Groups    []DuplicateGroup `json:"groups"`
	Truncated bool             `json:"truncated"`
}

// dupIssue is an issue as the search for duplicates compares it.
type dupIssue struct {
	DuplicateIssue
	description, typeID, parentID string
	level, number                 int
	title                         string
	words, text                   map[string]bool
}

// listDuplicates finds groups of duplicates among the issues the caller may
// browse, or those that touch one project.
func (m *Module) listDuplicates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	project := ""
	if ref := r.URL.Query().Get("project"); ref != "" {
		p, _, err := m.project(ctx, v, ref)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		project = p.ID
	}
	if err := m.allow(ctx, v.UserID, "duplicates-all", scansPerMinute); err != nil {
		fail(w, err, "Duplicates")
		return
	}
	out, err := m.findDuplicates(ctx, v, project)
	if err != nil {
		fail(w, err, "Duplicates")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) findDuplicates(ctx context.Context, v Viewer, project string) (Duplicates, error) {
	out := Duplicates{Groups: []DuplicateGroup{}}
	_, projects, err := m.browsable(ctx, v)
	if err != nil {
		return out, err
	}
	// Archived projects are read-only: nothing there can be cleaned up.
	ids := []string{}
	for _, p := range projects {
		if p.ArchivedAt == nil {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	t := tenantOf(ctx)
	// Issues closed as duplicates are dealt with already.
	live := `i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND i.archived_at IS NULL AND i.resolution<>'duplicate' AND ` + v.sees("i")
	all := map[string]*dupIssue{}
	apart := map[[2]string]bool{}
	type source struct{ ref, url string }
	bySource := map[string][]string{} // what it was imported from → issues
	sources := map[string]source{}
	var order, open []string
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '`+duplicateScanBudget+`'`); err != nil {
			return err
		}
		// An address names one issue of one tracker. Without one (files), a
		// reference such as row-12 means nothing by itself: the title has to
		// be the same too.
		rows, err := tx.Query(ctx, `WITH made AS (SELECT r.issue_id,r.ref,r.url,CASE WHEN r.url<>'' THEN r.url ELSE r.source||chr(10)||lower(r.ref)||chr(10)||lower(i.summary) END k
  FROM work_import_refs r JOIN work_issues i ON i.id=r.issue_id AND i.tenant_id=r.tenant_id WHERE r.tenant_id=$1 AND `+live+`),
 twice AS (SELECT k FROM made GROUP BY k HAVING count(DISTINCT issue_id)>1)
 SELECT made.k,made.issue_id::text,made.ref,made.url FROM made JOIN twice USING(k) ORDER BY made.k,made.issue_id LIMIT 20000`, t, ids)
		if err != nil {
			return err
		}
		var k, id, ref, url string
		var wanted []string
		if _, err := pgx.ForEachRow(rows, []any{&k, &id, &ref, &url}, func() error {
			if _, ok := sources[k]; !ok {
				order = append(order, k)
				sources[k] = source{ref, url}
			}
			bySource[k] = append(bySource[k], id)
			wanted = append(wanted, id)
			return nil
		}); err != nil {
			return err
		}
		// Titles and texts are compared among open issues: what is done and
		// comes back every month is not a duplicate.
		rows, err = tx.Query(ctx, `SELECT i.id::text,i.key,i.project_id::text,i.summary,left(i.description,1000),i.type_id::text,t.name,t.icon,t.level,s.name,s.category,i.assignee_id,i.assignee_name,COALESCE(i.parent_id::text,''),i.number::int,i.updated_at
 FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE `+live+` AND (s.category<>'done' OR i.id=ANY($3::uuid[])) ORDER BY i.id=ANY($3::uuid[]) DESC,i.updated_at DESC,i.id LIMIT $4`, t, ids, wanted, maxDuplicateIssues+1)
		if err != nil {
			return err
		}
		var x dupIssue
		n := 0
		if _, err := pgx.ForEachRow(rows, []any{&x.ID, &x.Key, &x.ProjectID, &x.Summary, &x.description, &x.typeID, &x.TypeName, &x.TypeIcon, &x.level, &x.StatusName, &x.StatusCategory, &x.AssigneeID, &x.AssigneeName, &x.parentID, &x.number, &x.UpdatedAt}, func() error {
			if n++; n > maxDuplicateIssues {
				out.Truncated = true
				return nil
			}
			y := x
			all[y.ID] = &y
			if y.StatusCategory != "done" {
				open = append(open, y.ID)
			}
			return nil
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT issue_id::text,other_id::text FROM work_not_duplicates WHERE tenant_id=$1`, t)
		if err != nil {
			return err
		}
		var a, b string
		_, err = pgx.ForEachRow(rows, []any{&a, &b}, func() error { apart[[2]string{a, b}] = true; return nil })
		return err
	})
	if err != nil {
		return out, err
	}
	same := func(a, b string) bool {
		if a > b {
			a, b = b, a
		}
		return !apart[[2]string{a, b}]
	}
	taken := map[string]bool{}
	count := map[string]int{}
	add := func(kind string, src source, list []string) {
		g := DuplicateGroup{Kind: kind, Source: src.ref, SourceURL: src.url}
		touches := project == ""
		for _, id := range list {
			x := all[id]
			// A copy said to differ from every other one leaves the group.
			if x == nil || taken[id] || !slices.ContainsFunc(list, func(o string) bool { return o != id && all[o] != nil && !taken[o] && same(id, o) }) {
				continue
			}
			g.Issues = append(g.Issues, x.DuplicateIssue)
			touches = touches || x.ProjectID == project
		}
		if len(g.Issues) < 2 || !touches {
			return
		}
		if count[kind] >= maxDuplicateGroups {
			out.Truncated = true
			return
		}
		if len(g.Issues) > maxDuplicateCopies {
			g.Issues, out.Truncated = g.Issues[:maxDuplicateCopies], true
		}
		count[kind]++
		for _, x := range g.Issues {
			taken[x.ID] = true
		}
		out.Groups = append(out.Groups, g)
	}
	// The order is the one they were made in, so that lists read the same
	// each time.
	byKey := func(a, b string) int {
		x, y := all[a], all[b]
		if x == nil || y == nil {
			return strings.Compare(a, b)
		}
		return cmp.Or(strings.Compare(x.ProjectID, y.ProjectID), x.number-y.number)
	}
	slices.SortStableFunc(order, func(a, b string) int {
		return byKey(slices.MinFunc(bySource[a], byKey), slices.MinFunc(bySource[b], byKey))
	})
	for _, k := range order {
		slices.SortFunc(bySource[k], byKey)
		add("source", sources[k], bySource[k])
	}
	slices.SortFunc(open, byKey)
	rest := func() []string {
		return slices.DeleteFunc(slices.Clone(open), func(id string) bool { return taken[id] })
	}
	titles := map[string][]string{}
	order = nil
	for _, id := range rest() {
		x := all[id]
		x.title = strings.Join(strings.Fields(strings.ToLower(x.Summary)), " ")
		k := x.place() + x.title
		if titles[k] == nil {
			order = append(order, k)
		}
		titles[k] = append(titles[k], id)
	}
	for _, k := range order {
		if len(titles[k]) > 1 {
			add("title", source{}, titles[k])
		}
	}
	for _, list := range closeTexts(ctx, all, rest(), same) {
		add("text", source{}, list)
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	return out, m.weighCopies(ctx, v, out.Groups, all)
}

// place keeps sub-tasks of different parents apart (many have a "Write
// tests"), and an epic from an issue of the same name.
func (x *dupIssue) place() string {
	if x.level < 0 {
		return x.parentID + "\n"
	}
	return fmt.Sprint(x.level) + "\n"
}

// smallWords say nothing about what an issue is.
var smallWords = map[string]bool{"the": true, "and": true, "for": true, "from": true, "with": true, "that": true, "this": true, "when": true, "not": true, "are": true, "was": true, "has": true, "have": true,
	"can": true, "cannot": true, "does": true, "into": true, "after": true, "before": true, "add": true, "fix": true, "make": true, "should": true, "its": true, "they": true, "them": true, "you": true, "your": true}

// wordsOf are a text's words, without small ones; a plural counts as its
// singular.
func wordsOf(s string) map[string]bool {
	out := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if smallWords[f] || utf8.RuneCountInString(f) < 2 && !strings.ContainsAny(f, "0123456789") {
			continue
		}
		if len(f) > 3 && strings.HasSuffix(f, "s") && !strings.HasSuffix(f, "ss") {
			f = f[:len(f)-1]
		}
		out[f] = true
	}
	return out
}

// alike is how much of two sets of words is in both, from 0 to 1, and how
// many words are.
func alike(a, b map[string]bool) (float64, int) {
	if len(a) > len(b) {
		a, b = b, a
	}
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	if n == 0 {
		return 0, 0
	}
	return float64(n) / float64(len(a)+len(b)-n), n
}

// numbersOf are the words of a title with a digit: "Upgrade node 3" is not
// "Upgrade node 4".
func numbersOf(words map[string]bool) string {
	var out []string
	for w := range words {
		if strings.ContainsAny(w, "0123456789") {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// closeTexts groups issues whose titles share most of their words, or some
// of them while the descriptions are nearly the same. Each group is made
// around its first issue, so that a chain of small steps joins nothing.
func closeTexts(ctx context.Context, all map[string]*dupIssue, ids []string, same func(a, b string) bool) [][]string {
	holds := map[string][]string{} // word → issues with it in the title
	for _, id := range ids {
		x := all[id]
		x.words, x.text = wordsOf(x.Summary), wordsOf(x.description)
		for w := range x.words {
			holds[w] = append(holds[w], id)
		}
	}
	used := map[string]bool{}
	var out [][]string
	for n, id := range ids {
		if n%200 == 0 && ctx.Err() != nil {
			return nil
		}
		if used[id] {
			continue
		}
		x := all[id]
		seen := map[string]bool{id: true}
		list := []string{id}
		for w := range x.words {
			if len(holds[w]) > maxCommonWord {
				continue
			}
			for _, o := range holds[w] {
				if seen[o] {
					continue
				}
				seen[o] = true
				y := all[o]
				if used[o] || x.place() != y.place() || !same(id, o) || numbersOf(x.words) != numbersOf(y.words) {
					continue
				}
				title, shared := alike(x.words, y.words)
				text, _ := alike(x.text, y.text)
				enough := min(len(x.text), len(y.text)) >= 8
				if title >= 0.6 && shared >= 3 || title >= 0.3 && shared >= 2 && enough && text >= 0.6 || shared >= 1 && enough && text >= 0.85 {
					list = append(list, o)
				}
			}
		}
		if len(list) < 2 {
			continue
		}
		for _, o := range list {
			used[o] = true
		}
		slices.SortFunc(list, func(a, b string) int {
			return cmp.Or(strings.Compare(all[a].ProjectID, all[b].ProjectID), all[a].number-all[b].number)
		})
		out = append(out, list)
	}
	return out
}

// weighCopies counts what each copy holds and suggests the one to keep.
func (m *Module) weighCopies(ctx context.Context, v Viewer, groups []DuplicateGroup, all map[string]*dupIssue) error {
	ids := []string{}
	for _, g := range groups {
		for _, x := range g.Issues {
			ids = append(ids, x.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	// Comments only some people may read are not counted for anyone.
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,
 (SELECT count(*) FROM work_comments c WHERE c.tenant_id=$1 AND c.issue_id=i.id AND c.deleted_at IS NULL AND c.limit_kind=''),
 (SELECT count(*) FROM work_attachments a WHERE a.tenant_id=$1 AND a.issue_id=i.id AND `+sharedFile+`),
 (SELECT count(*) FROM work_issues c WHERE c.tenant_id=$1 AND c.parent_id=i.id AND c.deleted_at IS NULL AND `+v.sees("c")+`)
 FROM work_issues i WHERE i.tenant_id=$1 AND i.id=ANY($2::uuid[])`, tenantOf(ctx), ids)
	if err != nil {
		return err
	}
	type held struct{ comments, files, children int }
	counts := map[string]held{}
	var id string
	var h held
	if _, err := pgx.ForEachRow(rows, []any{&id, &h.comments, &h.files, &h.children}, func() error { counts[id] = h; return nil }); err != nil {
		return err
	}
	for i := range groups {
		best := -1
		for j := range groups[i].Issues {
			x := &groups[i].Issues[j]
			c := counts[x.ID]
			x.Comments, x.Files, x.Children = c.comments, c.files, c.children
			score := 2*(c.comments+c.files) + 4*c.children
			if x.StatusCategory != "todo" {
				score += 10
			}
			if x.AssigneeID != "" {
				score++
			}
			if score > best {
				best, groups[i].KeepID = score, x.ID
			}
		}
	}
	return nil
}

// sharedFile is the condition for a file, under the alias a, that everyone
// who reads the issue sees: no draft, and not in a limited comment.
const sharedFile = `a.deleted_at IS NULL AND NOT a.draft AND NOT EXISTS(SELECT 1 FROM work_comments lc WHERE lc.tenant_id=a.tenant_id AND lc.id=a.comment_id AND lc.limit_kind<>'')`

// NotDuplicatesInput says issues are not duplicates of each other, or takes
// that back.
type NotDuplicatesInput struct {
	IssueIDs []string `json:"issueIds"`
	Undo     bool     `json:"undo"`
}

// notDuplicates remembers, for everyone, that issues are not the same.
func (m *Module) notDuplicates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in NotDuplicatesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IssueIDs) < 2 || len(in.IssueIDs) > maxDuplicateCopies {
		platform.Error(w, 400, fmt.Sprintf("Name 2 to %d issues", maxDuplicateCopies))
		return
	}
	ids, keys := []string{}, []string{}
	for _, ref := range in.IssueIDs {
		x, _, can, err := m.issue(ctx, v, ref)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		if !can["edit_fields"] {
			platform.Error(w, 403, "You may not edit "+x.key)
			return
		}
		if !slices.Contains(ids, x.id) {
			ids, keys = append(ids, x.id), append(keys, x.key)
		}
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		sql := `INSERT INTO work_not_duplicates(tenant_id,issue_id,other_id,created_by) SELECT $1,a,b,$3 FROM unnest($2::uuid[]) a,unnest($2::uuid[]) b WHERE a<b ON CONFLICT DO NOTHING`
		args := []any{tenantOf(ctx), ids, v.UserID}
		if in.Undo {
			sql, args = `DELETE FROM work_not_duplicates WHERE tenant_id=$1 AND issue_id=ANY($2::uuid[]) AND other_id=ANY($2::uuid[])`, args[:2]
		}
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.duplicates.dismiss", Cut(strings.Join(keys, ", "), 200), "success", nil, map[string]any{"undo": in.Undo})
	})
	if err != nil {
		fail(w, err, "Duplicates")
		return
	}
	w.WriteHeader(204)
}

// CleanDuplicatesInput keeps one issue and takes its extra copies away: how
// is trash or close. copy brings the comments, files, links and watchers
// only an extra copy has over to the kept issue first.
type CleanDuplicatesInput struct {
	KeepID   string   `json:"keepId"`
	ExtraIDs []string `json:"extraIds"`
	How      string   `json:"how"`
	Copy     bool     `json:"copy"`
}

// CleanedDuplicates says which extra copies are gone and which are not. IDs
// name the clean-ups, to undo them.
type CleanedDuplicates struct {
	IDs     []string      `json:"ids"`
	Cleaned []string      `json:"cleaned"`
	Failed  []BulkFailure `json:"failed"`
}

// cleanupDid is what a clean-up changed, for undoing it.
type cleanupDid struct {
	Comments []string `json:"comments,omitempty"`
	Files    []string `json:"files,omitempty"`
	Links    []string `json:"links,omitempty"`
	Watchers []string `json:"watchers,omitempty"`
	// Refs are related items, kind and reference.
	Refs     [][2]string `json:"refs,omitempty"`
	Children []string    `json:"children,omitempty"`
	// Status and Resolution are those the extra copy had before it closed.
	Status     string `json:"status,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	Ended      bool   `json:"ended,omitempty"`
}

func (m *Module) cleanDuplicates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in CleanDuplicatesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.API == nil {
		platform.Error(w, 503, "Cleaning up duplicates is not available")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients may not clean up duplicates")
		return
	}
	if in.How != "trash" && in.How != "close" {
		platform.Error(w, 400, "how is trash or close")
		return
	}
	if len(in.ExtraIDs) == 0 || len(in.ExtraIDs) >= maxDuplicateCopies {
		platform.Error(w, 400, fmt.Sprintf("Name 1 to %d extra copies", maxDuplicateCopies-1))
		return
	}
	v := m.viewer(r)
	if err := m.allow(ctx, v.UserID, "cleanup", cleanupsPerMinute); err != nil {
		fail(w, err, "Duplicates")
		return
	}
	keep, p, can, err := m.issue(ctx, v, in.KeepID)
	if err == nil {
		err = writable(keep, p)
	}
	if err != nil {
		fail(w, err, "The issue to keep")
		return
	}
	out := CleanedDuplicates{IDs: []string{}, Cleaned: []string{}, Failed: []BulkFailure{}}
	for _, ref := range in.ExtraIDs {
		id, key, err := m.cleanOne(ctx, r, v, keep, p, can, ref, in)
		if err != nil {
			out.Failed = append(out.Failed, BulkFailure{key, err.Error()})
			continue
		}
		out.IDs, out.Cleaned = append(out.IDs, id), append(out.Cleaned, key)
	}
	platform.Audit(m.DB, r, "work.duplicates.clean", fmt.Sprintf("%s kept, %d %s, %d not", keep.key, len(out.Cleaned), map[string]string{"trash": "in the trash", "close": "closed"}[in.How], len(out.Failed)), "success")
	platform.JSON(w, 200, out)
}

// ask makes one change through the issue API as the caller, so it has its
// own rights check, history, notices and audit entry.
func (m *Module) ask(ctx context.Context, r *http.Request, method, path string, body any) error {
	status, raw, err := m.callJSON(ctx, r, method, "/api/work/issues/"+path, body)
	if err == nil && status < 300 {
		return nil
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	return refuse(409, Cut(cmp.Or(e.Error, "Not changed"), 200))
}

// cleanOne takes one extra copy away. When a step is refused, those before
// it are undone, so a copy is cleaned up whole or not at all.
func (m *Module) cleanOne(ctx context.Context, r *http.Request, v Viewer, keep issueRef, p projectRow, can Can, ref string, in CleanDuplicatesInput) (string, string, error) {
	x, xp, xcan, err := m.issue(ctx, v, ref)
	if err != nil {
		return "", Cut(ref, 40), refuse(404, "Not found")
	}
	if x.id == keep.id {
		return "", x.key, refuse(400, "This is the copy to keep")
	}
	if err := writable(x, xp); err != nil {
		return "", x.key, err
	}
	if in.How == "trash" && !xcan["delete"] {
		return "", x.key, refuse(403, "You may not delete issues in this project")
	}
	if in.How == "close" && !xcan["transition"] {
		return "", x.key, refuse(403, "You may not change the status of issues in this project")
	}
	// What a security level protects does not go where others read it.
	if in.Copy && x.securityID != "" && x.securityID != keep.securityID {
		return "", x.key, refuse(409, "It has a security level "+keep.key+" does not have; clean it up without bringing anything over")
	}
	var did cleanupDid
	id := platform.ID()
	note := func(ctx context.Context, q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) error {
		raw, _ := json.Marshal(did)
		var one int
		return q.QueryRow(ctx, `INSERT INTO work_cleanups(tenant_id,id,keep_id,extra_id,how,did,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(id) DO UPDATE SET did=EXCLUDED.did RETURNING 1`, tenantOf(ctx), id, keep.id, x.id, in.How, raw, v.UserID).Scan(&one)
	}
	// Written down before anything happens and after each step: a clean-up
	// cut short still says what it did.
	if err := note(ctx, m.DB); err != nil {
		return "", x.key, err
	}
	err = func() error {
		if in.Copy {
			err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
				if err := lockIssue(ctx, tx, keep.id); err != nil {
					return err
				}
				if err := m.bringOverTx(ctx, tx, v, keep, can, x, xcan, &did); err != nil {
					return err
				}
				return note(ctx, tx)
			})
			if err != nil {
				did = cleanupDid{}
				return err
			}
		}
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM work_issues WHERE tenant_id=$1 AND parent_id=$2::uuid AND deleted_at IS NULL ORDER BY number`, tenantOf(ctx), x.id)
		if err != nil {
			return err
		}
		children, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, c := range children {
			if c == keep.id {
				return refuse(409, "The copy to keep is its child issue")
			}
			if err := m.reparent(ctx, r, c, keep.id); err != nil {
				return refuse(409, Cut("A child issue could not move: "+err.Error(), 200))
			}
			did.Children = append(did.Children, c)
			if err := note(ctx, m.DB); err != nil {
				return err
			}
		}
		if in.How == "trash" {
			return m.ask(ctx, r, "DELETE", x.id, nil)
		}
		return m.closeDuplicate(ctx, r, v, x, keep, &did)
	}()
	if err == nil {
		did.Ended = true
		err = note(ctx, m.DB)
	}
	if err != nil {
		if left := m.revert(ctx, r, v, keep, x, in.How, did); len(left) > 0 {
			err = refuse(409, Cut(err.Error()+". "+strings.Join(left, " "), 400))
		}
		_, _ = m.DB.Exec(ctx, `UPDATE work_cleanups SET undone_at=now() WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id)
		return "", x.key, err
	}
	return id, x.key, nil
}

// reparent gives an issue another parent, at the revision it has.
func (m *Module) reparent(ctx context.Context, r *http.Request, id, parent string) error {
	var rev int
	if err := m.DB.QueryRow(ctx, `SELECT revision FROM work_issues WHERE tenant_id=$1 AND id=$2::uuid`, tenantOf(ctx), id).Scan(&rev); err != nil {
		return err
	}
	return m.ask(ctx, r, "PUT", id, map[string]any{"revision": rev, "parentId": parent})
}

// closeDuplicate moves an issue to a done status through its workflow, with
// the resolution Duplicate and a Duplicates link to the kept one. An issue
// that is done already only gets the resolution.
func (m *Module) closeDuplicate(ctx context.Context, r *http.Request, v Viewer, x, keep issueRef, did *cleanupDid) error {
	t := tenantOf(ctx)
	var category, resolution string
	if err := m.DB.QueryRow(ctx, `SELECT s.category,i.resolution FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id=$2::uuid`, t, x.id).Scan(&category, &resolution); err != nil {
		return err
	}
	var linkType string
	_ = m.DB.QueryRow(ctx, `SELECT id::text FROM work_link_types WHERE tenant_id=$1 AND lower(name)='duplicates' AND NOT archived`, t).Scan(&linkType)
	if linkType == "" {
		// Its name may have changed; the trash needs none.
		return refuse(409, "There is no link type named Duplicates; add one in Work Settings, or move the copy to the trash")
	}
	did.Resolution = resolution
	if category == "done" {
		err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			if err := setResolutionTx(ctx, tx, v, x.id, resolution, "duplicate"); err != nil {
				return err
			}
			return platform.AuditTx(ctx, tx, r, "work.issue.update", x.key, "success", nil, map[string]any{"fields": []string{"resolution"}})
		})
		if err != nil {
			return err
		}
	} else {
		s, err := readState(ctx, m.DB, x.id)
		if err != nil {
			return err
		}
		_, xp, xcan, err := m.issue(ctx, v, x.id)
		if err != nil {
			return err
		}
		_, def, err := m.issueWorkflow(ctx, v, x, s)
		if err != nil {
			return err
		}
		statuses, err := m.statuses(ctx)
		if err != nil {
			return err
		}
		done := map[string]bool{}
		for _, st := range statuses {
			done[st.ID] = st.Category == "done"
		}
		err = refuse(409, "Its workflow has no step to a done status that you may take without an approval")
		for _, tr := range usable(def, x.statusID, s, v, xcan, xp.LeadID) {
			if !done[tr.To] || tr.Approval != nil {
				continue
			}
			if err = m.ask(ctx, r, "POST", x.id+"/transition", map[string]any{"transition": tr.ID, "resolution": "duplicate"}); err == nil {
				did.Status = x.statusID
				break
			}
		}
		if err != nil {
			return err
		}
	}
	link := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO work_links(tenant_id,id,type_id,source_id,target_id,created_by) VALUES($1,$2,$3::uuid,$4::uuid,$5::uuid,$6) ON CONFLICT DO NOTHING`, t, link, linkType, x.id, keep.id, v.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		did.Links = append(did.Links, link)
	}
	return nil
}

func setResolutionTx(ctx context.Context, tx pgx.Tx, v Viewer, id, from, to string) error {
	if from == to {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE work_issues SET resolution=$3,revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id=$2::uuid`, tenantOf(ctx), id, to); err != nil {
		return err
	}
	return historyTx(ctx, tx, id, v, "resolution", from, to)
}

// bringOverTx gives the kept issue the comments, files, links, related items
// and watchers that only the extra copy has. The caller brings what they may
// read, and only with the rights to add it there themselves.
func (m *Module) bringOverTx(ctx context.Context, tx pgx.Tx, v Viewer, keep issueRef, can Can, x issueRef, xcan Can, did *cleanupDid) error {
	t := tenantOf(ctx)
	list := func(sql string, args ...any) ([]string, error) {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	// Comments keep their author and time. They become internal: who reads
	// the extra copy need not be who reads this one.
	comments, err := list(`SELECT c.id::text FROM work_comments c WHERE c.tenant_id=$1 AND c.issue_id=$2::uuid AND ($3='' OR c.id::text=$3) AND c.deleted_at IS NULL AND `+hears+`
 AND NOT EXISTS(SELECT 1 FROM work_comments k WHERE k.tenant_id=$1 AND k.issue_id=$8::uuid AND k.deleted_at IS NULL AND k.author_name=c.author_name AND k.body=c.body) ORDER BY c.created_at,c.id LIMIT 2000`,
		append(append([]any{t, x.id, ""}, hearsArgs(v, xcan)...), keep.id)...)
	if err != nil {
		return err
	}
	if len(comments) > 0 && !can["add_comments"] {
		return refuse(403, "You may not comment on "+keep.key)
	}
	for _, c := range comments {
		id := platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name,created_at,edited_at,limit_kind,limit_id,limit_name)
 SELECT tenant_id,$3::uuid,$4::uuid,body,'internal',author_id,author_name,created_at,edited_at,limit_kind,limit_id,limit_name FROM work_comments WHERE tenant_id=$1 AND id=$2::uuid`, t, c, id, keep.id); err != nil {
			return err
		}
		did.Comments = append(did.Comments, id)
	}
	// Files that differ in content, whatever they are called.
	files, err := list(`SELECT a.id::text FROM work_attachments a WHERE a.tenant_id=$1 AND a.issue_id=$2::uuid AND `+sharedFile+`
 AND NOT EXISTS(SELECT 1 FROM work_attachments k WHERE k.tenant_id=$1 AND k.issue_id=$3::uuid AND k.deleted_at IS NULL AND k.sha256=a.sha256) ORDER BY a.created_at,a.id LIMIT 500`, t, x.id, keep.id)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		if !can["attach"] {
			return refuse(403, "You may not attach files to "+keep.key)
		}
		var total int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(size),0) FROM work_attachments WHERE tenant_id=$1 AND id=ANY($2::uuid[])`, t, files).Scan(&total); err != nil {
			return err
		}
		if total > maxCloneBytes {
			return refuse(413, "Its files are too large to bring over; clean it up without bringing anything over")
		}
	}
	for _, f := range files {
		id := platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO work_attachments(tenant_id,id,issue_id,name,content_type,size,sha256,created_by,created_by_name,created_at,portal)
 SELECT tenant_id,$3::uuid,$4::uuid,name,content_type,size,sha256,created_by,created_by_name,created_at,false FROM work_attachments WHERE tenant_id=$1 AND id=$2::uuid`, t, f, id, keep.id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_attachment_chunks(tenant_id,attachment_id,n,data) SELECT tenant_id,$3::uuid,n,data FROM work_attachment_chunks WHERE tenant_id=$1 AND attachment_id=$2::uuid`, t, f, id); err != nil {
			return err
		}
		did.Files = append(did.Files, id)
	}
	// Links to issues the caller may see, and related items.
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return err
	}
	links, err := list(`SELECT l.id::text FROM work_links l JOIN work_issues i ON i.tenant_id=l.tenant_id AND i.id=CASE WHEN l.source_id=$2::uuid THEN l.target_id ELSE l.source_id END
 WHERE l.tenant_id=$1 AND (l.source_id=$2::uuid OR l.target_id=$2::uuid) AND i.id<>$4::uuid AND i.project_id::text=ANY($3) AND i.deleted_at IS NULL AND `+v.sees("i")+` LIMIT 200`, t, x.id, browseIDs(cans), keep.id)
	if err != nil {
		return err
	}
	if can["link"] {
		if did.Links, err = list(`INSERT INTO work_links(tenant_id,id,type_id,source_id,target_id,created_by) SELECT tenant_id,gen_random_uuid(),type_id,CASE WHEN source_id=$3::uuid THEN $2::uuid ELSE source_id END,CASE WHEN target_id=$3::uuid THEN $2::uuid ELSE target_id END,$4::text
 FROM work_links WHERE tenant_id=$1 AND id=ANY($5::uuid[]) ON CONFLICT DO NOTHING RETURNING id::text`, t, keep.id, x.id, v.UserID, links); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO work_refs(tenant_id,issue_id,kind,ref,title,url,created_by,created_at,updated_at,state) SELECT tenant_id,$3::uuid,kind,ref,title,url,$4,created_at,updated_at,state FROM work_refs WHERE tenant_id=$1 AND issue_id=$2::uuid
 ON CONFLICT DO NOTHING RETURNING kind,ref`, t, x.id, keep.id, v.UserID)
		if err != nil {
			return err
		}
		var kind, ref string
		if _, err := pgx.ForEachRow(rows, []any{&kind, &ref}, func() error { did.Refs = append(did.Refs, [2]string{kind, ref}); return nil }); err != nil {
			return err
		}
	} else if len(links) > 0 {
		return refuse(403, "You may not link "+keep.key)
	}
	// Watchers who may read the kept issue.
	watchers, err := list(`SELECT w.user_id FROM work_watchers w WHERE w.tenant_id=$1 AND w.issue_id=$2::uuid AND NOT EXISTS(SELECT 1 FROM work_watchers k WHERE k.tenant_id=$1 AND k.issue_id=$3::uuid AND k.user_id=w.user_id) LIMIT 500`, t, x.id, keep.id)
	if err != nil {
		return err
	}
	for _, uid := range watchers {
		u, ok := m.principal(ctx, uid)
		if !ok {
			continue
		}
		if _, _, _, err := m.issue(ctx, m.viewerOf(ctx, u), keep.id); err != nil {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_watchers(tenant_id,issue_id,user_id) VALUES($1,$2::uuid,$3) ON CONFLICT DO NOTHING`, t, keep.id, uid); err != nil {
			return err
		}
		did.Watchers = append(did.Watchers, uid)
	}
	if len(did.Comments)+len(did.Files)+len(did.Links)+len(did.Refs)+len(did.Watchers) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE work_issues SET updated_at=now() WHERE tenant_id=$1 AND id=$2::uuid`, t, keep.id); err != nil {
		return err
	}
	return historyTx(ctx, tx, keep.id, v, "duplicate", "", x.id)
}

// revert takes a clean-up's changes back, last first, and says in words what
// could not be.
func (m *Module) revert(ctx context.Context, r *http.Request, v Viewer, keep, x issueRef, how string, did cleanupDid) []string {
	t := tenantOf(ctx)
	left := []string{}
	switch {
	case how == "trash" && did.Ended:
		if err := m.ask(ctx, r, "POST", x.id+"/restore", nil); err != nil {
			return []string{x.key + " is still in the trash: " + err.Error() + "."}
		}
	case did.Status != "":
		if err := m.ask(ctx, r, "POST", x.id+"/transition", map[string]any{"statusId": did.Status}); err != nil {
			left = append(left, x.key+" is still closed: its workflow does not let it go back to the status it had.")
		}
	case how == "close" && did.Ended:
		if err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			return setResolutionTx(ctx, tx, v, x.id, "duplicate", did.Resolution)
		}); err != nil {
			left = append(left, x.key+" still has the resolution Duplicate.")
		}
	}
	for _, c := range did.Children {
		// One that was moved on since stays where it is.
		var now string
		if m.DB.QueryRow(ctx, `SELECT COALESCE(parent_id::text,'') FROM work_issues WHERE tenant_id=$1 AND id=$2::uuid AND deleted_at IS NULL`, t, c).Scan(&now) != nil || now != keep.id {
			continue
		}
		if err := m.reparent(ctx, r, c, x.id); err != nil {
			left = append(left, "A child issue stays with "+keep.key+": "+err.Error()+".")
		}
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_comments SET deleted_at=now(),deleted_by=$3 WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND deleted_at IS NULL`, t, did.Comments, v.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_attachments SET deleted_at=now(),deleted_by=$3 WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND deleted_at IS NULL`, t, did.Files, v.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_links WHERE tenant_id=$1 AND id=ANY($2::uuid[])`, t, did.Links); err != nil {
			return err
		}
		for _, ref := range did.Refs {
			if _, err := tx.Exec(ctx, `DELETE FROM work_refs WHERE tenant_id=$1 AND issue_id=$2::uuid AND kind=$3 AND ref=$4`, t, keep.id, ref[0], ref[1]); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_watchers WHERE tenant_id=$1 AND issue_id=$2::uuid AND user_id=ANY($3)`, t, keep.id, did.Watchers); err != nil {
			return err
		}
		if len(did.Comments)+len(did.Files)+len(did.Links)+len(did.Refs)+len(did.Watchers) == 0 || !did.Ended {
			return nil
		}
		return historyTx(ctx, tx, keep.id, v, "duplicate", x.id, "")
	})
	if err != nil {
		left = append(left, "What was brought over to "+keep.key+" is still there.")
	}
	return left
}

// UndoCleanupInput names clean-ups to undo.
type UndoCleanupInput struct {
	IDs []string `json:"ids"`
}

// UndoneCleanup says which copies are back, and what could not be undone.
type UndoneCleanup struct {
	Restored []string `json:"restored"`
	Problems []string `json:"problems"`
}

// undoCleanup takes clean-ups back: the extra copies return as they were,
// and what was brought over leaves the kept issue. Each person undoes their
// own.
func (m *Module) undoCleanup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in UndoCleanupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.API == nil {
		platform.Error(w, 503, "Cleaning up duplicates is not available")
		return
	}
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients may not clean up duplicates")
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) >= maxDuplicateCopies {
		platform.Error(w, 400, fmt.Sprintf("Name 1 to %d clean-ups", maxDuplicateCopies-1))
		return
	}
	if err := m.allow(ctx, v.UserID, "cleanup", cleanupsPerMinute); err != nil {
		fail(w, err, "Duplicates")
		return
	}
	out := UndoneCleanup{Restored: []string{}, Problems: []string{}}
	for _, id := range in.IDs {
		var keepID, extraID, how string
		var raw []byte
		// Claimed first, so that two clicks undo it once.
		if err := m.DB.QueryRow(ctx, `UPDATE work_cleanups SET undone_at=now() WHERE tenant_id=$1 AND id::text=$2 AND created_by=$3 AND undone_at IS NULL RETURNING keep_id::text,extra_id::text,how,did`, tenantOf(ctx), id, v.UserID).Scan(&keepID, &extraID, &how, &raw); err != nil {
			out.Problems = append(out.Problems, "That clean-up was undone already, or is not yours.")
			continue
		}
		var did cleanupDid
		keep, p, _, kerr := m.issue(ctx, v, keepID)
		x, _, _, xerr := m.issue(ctx, v, extraID)
		if kerr == nil {
			kerr = writable(keep, p)
		}
		if err := cmp.Or(json.Unmarshal(raw, &did), kerr, xerr); err != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE work_cleanups SET undone_at=NULL WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id)
			out.Problems = append(out.Problems, "A clean-up could not be undone: you may no longer change one of its issues.")
			continue
		}
		left := m.revert(ctx, r, v, keep, x, how, did)
		out.Problems = append(out.Problems, left...)
		if len(left) == 0 {
			out.Restored = append(out.Restored, x.key)
		}
	}
	platform.Audit(m.DB, r, "work.duplicates.undo", fmt.Sprintf("%d back, %d problems", len(out.Restored), len(out.Problems)), "success")
	platform.JSON(w, 200, out)
}
