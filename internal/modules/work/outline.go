package work

import (
	"cmp"
	"context"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// The levels above issues on a board: a project's outline of initiatives
// and epics, and the board of one level or of one of them. An initiative may
// hold epics of other projects; each keeps its own project, whose rights
// decide who sees it and who may change it.

// maxOutline is the most initiatives and epics an outline lists.
const maxOutline = 2000

// OutlineItem is an initiative or an epic. ParentID names an item that the
// outline also lists, or is empty. Open and Done count the child issues the
// person may see.
type OutlineItem struct {
	ID             string `json:"id"`
	Key            string `json:"key"`
	ProjectID      string `json:"projectId"`
	ProjectKey     string `json:"projectKey"`
	Summary        string `json:"summary"`
	TypeName       string `json:"typeName"`
	TypeIcon       string `json:"typeIcon"`
	Level          int    `json:"level"`
	StatusName     string `json:"statusName"`
	StatusCategory string `json:"statusCategory"`
	ParentID       string `json:"parentId"`
	Revision       int    `json:"revision"`
	Open           int    `json:"open"`
	Done           int    `json:"done"`
	// CanEdit says the person may move the item to another parent.
	CanEdit bool `json:"canEdit"`
}

// Outline is a project's initiatives and epics.
type Outline struct {
	Items     []OutlineItem `json:"items"`
	Truncated bool          `json:"truncated"`
}

// kin is the condition for parents and children, which may be of another
// project: the person may browse it, and its security level lets them in.
func (m *Module) kin(ctx context.Context, v Viewer) (func(alias string) string, error) {
	if v.Admin {
		return v.sees, nil
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return nil, err
	}
	in := "false"
	if ids := browseIDs(cans); len(ids) > 0 {
		in = ""
		for i, id := range ids {
			if i > 0 {
				in += ","
			}
			in += "'" + id + "'::uuid"
		}
	}
	return func(alias string) string {
		if in == "false" {
			return "false"
		}
		return "(" + alias + ".project_id IN (" + in + ") AND " + v.sees(alias) + ")"
	}, nil
}

// outline lists a project's initiatives and epics, the epics of other
// projects its initiatives hold, and the initiatives of other projects that
// hold its epics. An epic that is done and in no initiative is left out.
func (m *Module) outline(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	cans, projects, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Outline")
		return
	}
	kin, err := m.kin(ctx, v)
	if err != nil {
		fail(w, err, "Outline")
		return
	}
	keys := map[string]projectRow{}
	for _, x := range projects {
		keys[x.ID] = x
	}
	live := func(a string) string {
		return a + ".tenant_id=$1 AND " + a + ".deleted_at IS NULL AND " + a + ".archived_at IS NULL AND " + kin(a)
	}
	rows, err := m.DB.Query(ctx, `WITH RECURSIVE up AS (
  SELECT i.id,i.parent_id FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id WHERE `+live("i")+` AND i.project_id::text=$2 AND t.level>=1
  UNION SELECT i.id,i.parent_id FROM work_issues i JOIN up ON up.parent_id=i.id WHERE `+live("i")+`),
 tree AS (SELECT id FROM up UNION SELECT i.id FROM work_issues i JOIN tree ON i.parent_id=tree.id JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id WHERE `+live("i")+` AND t.level>=1)
 SELECT i.id::text,i.key,i.project_id::text,i.summary,t.name,t.icon,t.level,s.name,s.category,COALESCE(i.parent_id::text,''),i.revision,i.reporter_id,i.assignee_id,k.open,k.done`+rowJoins+` JOIN tree ON tree.id=i.id
 CROSS JOIN LATERAL (SELECT count(*) FILTER (WHERE cs.category<>'done') open,count(*) FILTER (WHERE cs.category='done') done FROM work_issues c JOIN work_statuses cs ON cs.id=c.status_id AND cs.tenant_id=c.tenant_id
  WHERE c.parent_id=i.id AND `+live("c")+`) k
 ORDER BY t.level DESC,i.project_id::text<>$2,i.rank COLLATE "C",i.key LIMIT $3`, tenantOf(ctx), p.ID, maxOutline+1)
	if err != nil {
		fail(w, err, "Outline")
		return
	}
	out := Outline{Items: []OutlineItem{}}
	var x OutlineItem
	var reporter, assignee string
	_, err = pgx.ForEachRow(rows, []any{&x.ID, &x.Key, &x.ProjectID, &x.Summary, &x.TypeName, &x.TypeIcon, &x.Level, &x.StatusName, &x.StatusCategory, &x.ParentID, &x.Revision, &reporter, &assignee, &x.Open, &x.Done}, func() error {
		of := keys[x.ProjectID]
		x.ProjectKey = of.Key
		x.CanEdit = of.ArchivedAt == nil && cans[x.ProjectID].OnIssue(v, of.rules, reporter, assignee)["edit_fields"]
		out.Items = append(out.Items, x)
		return nil
	})
	if err != nil {
		fail(w, err, "Outline")
		return
	}
	if len(out.Items) > maxOutline {
		out.Items, out.Truncated = out.Items[:maxOutline], true
	}
	listed := map[string]bool{}
	for _, x := range out.Items {
		listed[x.ID] = true
	}
	for i := range out.Items {
		if !listed[out.Items[i].ParentID] {
			out.Items[i].ParentID = ""
		}
	}
	out.Items = slices.DeleteFunc(out.Items, func(x OutlineItem) bool {
		return x.Level == 1 && x.ParentID == "" && x.StatusCategory == "done"
	})
	platform.JSON(w, 200, out)
}

// boardScopes are the words "in" takes beside an issue's key.
const (
	inInitiatives = "initiatives"
	inNone        = "none"
)

// levelCards is a board's columns with the cards of a level above its
// issues: the project's initiatives (in=initiatives), its epics in no
// initiative (in=none), or what an initiative or epic holds (its key).
// The board's filter, limits and sprint are about its issues, so they do
// not apply.
func (m *Module) levelCards(ctx context.Context, r *http.Request, v Viewer, b Board, in string) (BoardView, error) {
	out := BoardView{Board: b, Sprints: []Sprint{}, Cards: []Card{}, Epics: []Epic{}, Broken: []string{}, Me: v.UserID}
	kin, err := m.kin(ctx, v)
	if err != nil {
		return out, err
	}
	args := []any{tenantOf(ctx)}
	cond := `i.tenant_id=$1 AND i.deleted_at IS NULL AND i.archived_at IS NULL AND ` + kin("i")
	switch in {
	case inInitiatives, inNone:
		args = append(args, b.ProjectID, cmp.Or(b.Config.DoneDays, 14))
		cond += ` AND i.project_id::text=$2 AND (s.category<>'done' OR i.resolved_at IS NULL OR i.resolved_at > now()-make_interval(days=>$3))`
		if in == inInitiatives {
			cond += ` AND t.level=2`
		} else {
			cond += ` AND t.level=1 AND NOT EXISTS(SELECT 1 FROM work_issues q WHERE q.id=i.parent_id AND q.tenant_id=i.tenant_id AND q.deleted_at IS NULL AND ` + kin("q") + `)`
		}
	default:
		x, _, _, err := m.issue(ctx, v, in)
		if err != nil {
			return out, err
		}
		var level int
		if err := m.DB.QueryRow(ctx, `SELECT level FROM work_issue_types WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.typeID).Scan(&level); err != nil {
			return out, err
		}
		if level < 1 || x.deleted {
			return out, refuse(400, "in is initiatives, none, or the key of an initiative or epic")
		}
		args = append(args, x.id)
		cond += ` AND i.parent_id=$2::uuid`
	}
	cards, err := m.readCards(ctx, v, cond, args)
	if err != nil {
		return out, err
	}
	if len(cards) > maxCards {
		cards, out.Truncated = cards[:maxCards], true
	}
	if cards, _, err = m.queryCards(ctx, r, BoardConfig{Colours: b.Config.Colours}, cards); err != nil {
		return out, err
	}
	if len(cards) > 0 {
		out.Cards = cards
	}
	cols, err := m.everyStatus(ctx, b.Config.Columns)
	if err != nil {
		return out, err
	}
	out.Columns = columnViews(cols, out.Cards)
	return out, nil
}

// everyStatus are a board's columns with every other status of the tenant
// put in one by its category, so an epic shows whatever workflow it follows.
// They have no limits.
func (m *Module) everyStatus(ctx context.Context, cols []BoardColumn) ([]BoardColumn, error) {
	statuses, err := m.statuses(ctx)
	if err != nil {
		return nil, err
	}
	return placeStatuses(cols, statuses), nil
}

func placeStatuses(cols []BoardColumn, statuses []Status) []BoardColumn {
	out := slices.Clone(cols)
	if len(out) == 0 {
		return out
	}
	category := map[string]string{}
	for _, s := range statuses {
		category[s.ID] = s.Category
	}
	// Where a category goes: the first column that holds one of its
	// statuses (the last, for done), else the nearest end of the board.
	last := len(cols) - 1
	at := map[string]int{"todo": 0, "in_progress": min(1, last), "done": last}
	found, placed := map[string]bool{}, map[string]bool{}
	for i, c := range cols {
		out[i].Min, out[i].Max = 0, 0
		out[i].StatusIDs = slices.Clone(c.StatusIDs)
		for _, id := range c.StatusIDs {
			placed[id] = true
			if k := category[id]; k == "done" || !found[k] {
				at[k], found[k] = i, true
			}
		}
	}
	for _, s := range statuses {
		if !placed[s.ID] {
			i := at[s.Category]
			out[i].StatusIDs = append(out[i].StatusIDs, s.ID)
		}
	}
	return out
}
