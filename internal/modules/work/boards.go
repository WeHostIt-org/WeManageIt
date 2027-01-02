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

// Board shows one project's issues in columns of statuses: a kanban board
// shows the flow of work, a scrum board its active sprint (with a
// backlog and sprints).
type Board struct {
	ID         string      `json:"id"`
	ProjectID  string      `json:"projectId"`
	ProjectKey string      `json:"projectKey"`
	Name       string      `json:"name"`
	Kind       string      `json:"kind"`
	Config     BoardConfig `json:"config"`
	Archived   bool        `json:"archived"`
	Version    int         `json:"version"`
	UpdatedAt  time.Time   `json:"updatedAt"`
	// CanEdit and CanPlan say whether the caller changes the board and
	// manages its sprints.
	CanEdit bool `json:"canEdit"`
	CanPlan bool `json:"canPlan"`
}

// BoardConfig is how a board looks.
type BoardConfig struct {
	Columns      []BoardColumn `json:"columns"`
	Swimlane     string        `json:"swimlane"`
	QuickFilters []QuickFilter `json:"quickFilters"`
	CardFields   []string      `json:"cardFields"`
	Estimation   string        `json:"estimation"`
	DoneDays     int           `json:"doneDays"`
	// TypeIDs are the issue types whose issues are cards; none is every
	// standard type (level 0). Epics group cards and sub-tasks stay in their
	// parent's card, unless a board names their types.
	TypeIDs []string `json:"typeIds"`
	// Filter is a WQL query the board's cards must also match.
	Filter string `json:"filter"`
	// Lanes are the swimlanes when swimlane is query: each card goes in
	// the first lane whose WQL it matches, the rest in Everything Else.
	Lanes []QueryLane `json:"lanes"`
	// ProjectIDs are more projects whose issues a kanban board shows, beside
	// its own. Each person sees those of the projects they may browse.
	ProjectIDs []string `json:"projectIds"`
	// Backlog are the statuses a kanban board keeps in its backlog, off the
	// board; none is no backlog.
	Backlog []string `json:"backlog"`
	// ParallelSprints lets a scrum board run more than one sprint at once.
	ParallelSprints bool `json:"parallelSprints"`
	// Colours colour the cards their queries match, the first match winning.
	Colours []CardColour `json:"colours"`
}

// QueryLane is a swimlane holding the cards a WQL query matches.
type QueryLane struct {
	Name string `json:"name"`
	WQL  string `json:"wql"`
}

// BoardColumn is a column: the statuses it holds and its work in progress
// limits (0 is none). Limits warn; they do not refuse moves.
type BoardColumn struct {
	Name      string   `json:"name"`
	StatusIDs []string `json:"statusIds"`
	Min       int      `json:"min"`
	Max       int      `json:"max"`
	// Colour is the column's: red, amber, green, blue, violet or grey, or
	// empty for none.
	Colour string `json:"colour"`
}

// QuickFilter narrows the board with one click: field is assignee (value
// me, none or a person's ID), label, priority, type, component, epic (an
// epic's ID) or updated (value a number of days).
type QuickFilter struct {
	Name  string `json:"name"`
	Field string `json:"field"`
	Value string `json:"value"`
}

// BoardInput creates or changes a board.
type BoardInput struct {
	ProjectID string       `json:"projectId"`
	Name      string       `json:"name"`
	Kind      string       `json:"kind"`
	Config    *BoardConfig `json:"config"`
	Archived  bool         `json:"archived"`
	Version   int          `json:"version"`
}

// Card is an issue on a board.
type Card struct {
	ID               string    `json:"id"`
	Key              string    `json:"key"`
	Summary          string    `json:"summary"`
	TypeID           string    `json:"typeId"`
	TypeName         string    `json:"typeName"`
	TypeIcon         string    `json:"typeIcon"`
	StatusID         string    `json:"statusId"`
	StatusCategory   string    `json:"statusCategory"`
	Priority         string    `json:"priority"`
	AssigneeID       string    `json:"assigneeId"`
	AssigneeName     string    `json:"assigneeName"`
	Labels           []string  `json:"labels"`
	ComponentIDs     []string  `json:"componentIds"`
	DueDate          *string   `json:"dueDate"`
	StoryPoints      *float64  `json:"storyPoints"`
	Size             string    `json:"size"`
	OriginalEstimate *int      `json:"originalEstimate"`
	EpicID           string    `json:"epicId"`
	EpicKey          string    `json:"epicKey"`
	EpicSummary      string    `json:"epicSummary"`
	Rank             string    `json:"rank"`
	Revision         int       `json:"revision"`
	UpdatedAt        time.Time `json:"updatedAt"`
	Flagged          bool      `json:"flagged"`
	// Children counts the card's child issues, and ChildrenDone those done.
	Children     int `json:"children"`
	ChildrenDone int `json:"childrenDone"`
	// Lane is the query swimlane the card is in (len(lanes) for
	// Everything Else); 0 on other swimlanes.
	Lane int `json:"lane" db:"-"`
	// Colour is the board's card colour the card matches (its position), or
	// -1 for none.
	Colour int `json:"colour" db:"-"`
}

// BoardView is a board with its cards in rank order. Columns count the
// cards in them; Over says a limit is passed. A scrum board shows its
// active sprint (Sprint nil when none has started).
type BoardView struct {
	Board  Board   `json:"board"`
	Sprint *Sprint `json:"sprint"`
	// Sprints are the active sprints, when the board runs several.
	Sprints []Sprint     `json:"sprints"`
	Columns []ColumnView `json:"columns"`
	Cards   []Card       `json:"cards"`
	// Epics group the cards: the open epics of the board's projects, and
	// done ones that still have a card, in rank order.
	Epics     []Epic `json:"epics"`
	Truncated bool   `json:"truncated"`
	// Me is the caller's ID, for quick filters on my issues.
	Me string `json:"me"`
	// Broken names a board filter or lane query that no longer works; the
	// board loads without it. Only its administrators see why.
	Broken []string `json:"broken"`
}

// ColumnView is a column with its count.
type ColumnView struct {
	BoardColumn
	Count int  `json:"count"`
	Over  bool `json:"over"`
	Under bool `json:"under"`
}

// MoveInput moves a card to a column (by index), ranked before or after
// another card. revision is the card's.
type MoveInput struct {
	Issue    string `json:"issue"`
	Column   int    `json:"column"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Revision int    `json:"revision"`
	// In is what the board showed when it was not its own issues, as for
	// its cards: initiatives, none or the key of an initiative or epic. The
	// card may then be of any project the person may browse.
	In string `json:"in,omitempty"`
}

// maxCards is the most cards a board shows.
const maxCards = 5000

// maxBoardProjects is the most projects a board shows beside its own.
const maxBoardProjects = 20

var (
	boardKinds    = []string{"kanban", "scrum"}
	swimlanes     = []string{"none", "assignee", "epic", "priority", "query"}
	cardFields    = []string{"type", "priority", "assignee", "labels", "dueDate", "estimate", "epic", "components"}
	estimations   = []string{"points", "time", "size", "count"}
	filterFields  = []string{"assignee", "label", "priority", "type", "component", "epic", "updated"}
	defaultFields = []string{"type", "priority", "assignee", "labels", "estimate", "epic"}
)

// schemaV60 shows labels on the cards of the boards that still have the card
// fields every board began with; a board whose fields were chosen keeps them.
// Versions 47 to 59 are left to changes made at the same time.
const schemaV60 = `
UPDATE work_boards SET config=jsonb_set(config,'{cardFields}',config->'cardFields'||'["labels"]'::jsonb),version=version+1
 WHERE config->'cardFields' @> '["type","priority","assignee","estimate","epic"]' AND config->'cardFields' <@ '["type","priority","assignee","estimate","epic"]';
INSERT INTO module_migrations VALUES('work',60) ON CONFLICT DO NOTHING;`

const boardColumns = `b.id::text,b.project_id::text,p.key,b.name,b.kind,b.config,b.archived,b.version,b.updated_at`

func scanBoard(row pgx.Row) (Board, error) {
	var b Board
	var raw []byte
	err := row.Scan(&b.ID, &b.ProjectID, &b.ProjectKey, &b.Name, &b.Kind, &raw, &b.Archived, &b.Version, &b.UpdatedAt)
	if err == nil {
		_ = json.Unmarshal(raw, &b.Config)
		b.Config = filled(b.Config, b.Kind)
	}
	return b, err
}

// filled gives a stored configuration the defaults it lacks.
func filled(c BoardConfig, kind string) BoardConfig {
	if c.Swimlane == "" {
		c.Swimlane = "none"
	}
	if c.Estimation == "" {
		c.Estimation = "points"
		if kind == "kanban" {
			c.Estimation = "count"
		}
	}
	if c.CardFields == nil {
		c.CardFields = slices.Clone(defaultFields)
	}
	if c.QuickFilters == nil {
		c.QuickFilters = []QuickFilter{}
	}
	if c.Columns == nil {
		c.Columns = []BoardColumn{}
	}
	if c.TypeIDs == nil {
		c.TypeIDs = []string{}
	}
	if c.Lanes == nil {
		c.Lanes = []QueryLane{}
	}
	if c.DoneDays == 0 {
		c.DoneDays = 14
	}
	if c.ProjectIDs == nil {
		c.ProjectIDs = []string{}
	}
	if c.Backlog == nil {
		c.Backlog = []string{}
	}
	if c.Colours == nil {
		c.Colours = []CardColour{}
	}
	return c
}

// boardProjects are the projects whose issues the caller sees on a board:
// its own, and the others it names that they may browse.
func (m *Module) boardProjects(ctx context.Context, v Viewer, b Board) ([]string, error) {
	ids := []string{b.ProjectID}
	if b.Kind != "kanban" || len(b.Config.ProjectIDs) == 0 {
		return ids, nil
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return nil, err
	}
	for _, id := range b.Config.ProjectIDs {
		if cans[id]["browse"] && id != b.ProjectID {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// hideProjects takes the projects the person may not browse out of what a
// board says it shows.
func (m *Module) hideProjects(ctx context.Context, v Viewer, b *Board) error {
	if len(b.Config.ProjectIDs) == 0 {
		return nil
	}
	cans, _, err := m.browsable(ctx, v)
	b.Config.ProjectIDs = slices.DeleteFunc(b.Config.ProjectIDs, func(id string) bool { return !cans[id]["browse"] })
	return err
}

// checkProjects checks the other projects of a board. The person adds only
// projects they may browse; ones the board has (was) stay, seen or not.
func (m *Module) checkProjects(ctx context.Context, v Viewer, c *BoardConfig, kind, own string, was []string) error {
	c.ProjectIDs = slices.DeleteFunc(unique(c.ProjectIDs), func(id string) bool { return id == own })
	if len(c.ProjectIDs)+len(was) == 0 {
		return nil
	}
	if kind != "kanban" {
		return refuse(400, "Only kanban boards show more than one project")
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		return err
	}
	// The person was not shown these, so leaving them out takes none off.
	for _, id := range was {
		if !cans[id]["browse"] && !slices.Contains(c.ProjectIDs, id) {
			c.ProjectIDs = append(c.ProjectIDs, id)
		}
	}
	if len(c.ProjectIDs) > maxBoardProjects {
		return refuse(400, "A board shows at most 20 other projects")
	}
	for _, id := range c.ProjectIDs {
		if !cans[id]["browse"] && !slices.Contains(was, id) {
			return refuse(400, "projectIds names a project that was not found")
		}
	}
	return nil
}

// board finds a board in a project the caller may browse.
func (m *Module) board(ctx context.Context, v Viewer, id string) (Board, projectRow, Can, error) {
	if !uuidPattern.MatchString(id) {
		return Board{}, projectRow{}, nil, errNotFound
	}
	b, err := scanBoard(m.DB.QueryRow(ctx, `SELECT `+boardColumns+` FROM work_boards b JOIN work_projects p ON p.id=b.project_id AND p.tenant_id=b.tenant_id
 WHERE b.tenant_id=$1 AND b.id::text=$2`, tenantOf(ctx), id))
	if err != nil {
		return b, projectRow{}, nil, errNotFound
	}
	p, can, err := m.project(ctx, v, b.ProjectID)
	if err != nil {
		return b, p, nil, err
	}
	b.CanEdit, b.CanPlan = can["boards"], can["sprints"] && b.Kind == "scrum"
	return b, p, can, nil
}

func (m *Module) listBoards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Boards")
		return
	}
	v := m.viewer(r)
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Boards")
		return
	}
	ids := make([]string, 0, len(cans))
	for id := range cans {
		ids = append(ids, id)
	}
	if ref := r.URL.Query().Get("project"); ref != "" {
		p, _, err := m.project(ctx, v, ref)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		ids = []string{p.ID}
	}
	archived := r.URL.Query().Get("archived") == "true"
	rows, err := m.DB.Query(ctx, `SELECT `+boardColumns+` FROM work_boards b JOIN work_projects p ON p.id=b.project_id AND p.tenant_id=b.tenant_id
 WHERE b.tenant_id=$1 AND b.project_id=ANY($2::uuid[]) AND b.archived=$3 ORDER BY p.key,lower(b.name) LIMIT 500`, tenantOf(ctx), ids, archived)
	if err != nil {
		fail(w, err, "Boards")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Board, error) { return scanBoard(row) })
	if err != nil {
		fail(w, err, "Boards")
		return
	}
	for i := range list {
		c := cans[list[i].ProjectID]
		list[i].Config.ProjectIDs = slices.DeleteFunc(list[i].Config.ProjectIDs, func(id string) bool { return !cans[id]["browse"] })
		list[i].CanEdit, list[i].CanPlan = c["boards"], c["sprints"] && list[i].Kind == "scrum"
	}
	if list == nil {
		list = []Board{}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getBoard(w http.ResponseWriter, r *http.Request) {
	v := m.viewer(r)
	b, _, _, err := m.board(r.Context(), v, r.PathValue("id"))
	if err == nil {
		err = m.hideProjects(r.Context(), v, &b)
	}
	if err != nil {
		fail(w, err, "Board")
		return
	}
	platform.JSON(w, 200, b)
}

// defaultColumns are a column per status of the project's default
// workflow, in its order.
func defaultColumns(ctx context.Context, q querier, statuses []Status, projectID string) ([]BoardColumn, error) {
	wf, err := workflowOf(ctx, q, projectID, "")
	if err != nil {
		return nil, err
	}
	def, err := projectDefinition(ctx, q, projectID, wf)
	if err != nil {
		return nil, err
	}
	cols := []BoardColumn{}
	for _, id := range normalized(def).Statuses {
		if i := slices.IndexFunc(statuses, func(s Status) bool { return s.ID == id }); i >= 0 {
			cols = append(cols, BoardColumn{Name: statuses[i].Name, StatusIDs: []string{id}})
		}
	}
	return cols, nil
}

// firstBoardTx gives a new project its board, so its Board tab (and, for
// scrum, its Backlog tab) can be used at once.
func firstBoardTx(ctx context.Context, tx pgx.Tx, statuses []Status, projectID, kind, by string) error {
	cols, err := defaultColumns(ctx, tx, statuses, projectID)
	if err != nil {
		return err
	}
	if len(cols) == 0 || len(cols) > 20 {
		// A workflow no board can show as it is: an administrator makes one.
		return nil
	}
	raw, err := json.Marshal(filled(BoardConfig{Columns: cols}, kind))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO work_boards(tenant_id,id,project_id,name,kind,config,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		tenantOf(ctx), platform.ID(), projectID, map[string]string{"scrum": "Scrum Board", "kanban": "Kanban Board"}[kind], kind, raw, by)
	return err
}

// checkConfig checks a board's configuration against the tenant's
// statuses, issue types and the project's components.
func (m *Module) checkConfig(ctx context.Context, c BoardConfig, kind string) (BoardConfig, error) {
	c = filled(c, kind)
	if len(c.Columns) == 0 || len(c.Columns) > 20 {
		return c, refuse(400, "A board has 1 to 20 columns")
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		return c, err
	}
	seen := map[string]bool{}
	for i := range c.Columns {
		col := &c.Columns[i]
		if col.Name, err = line(col.Name, 60, "Column name"); err != nil || col.Name == "" {
			return c, refuse(400, "Every column has a name of at most 60 characters")
		}
		if len(col.StatusIDs) > 20 {
			return c, refuse(400, "A column holds at most 20 statuses")
		}
		for _, s := range col.StatusIDs {
			if !slices.ContainsFunc(statuses, func(x Status) bool { return x.ID == s }) {
				return c, refuse(400, "A column names a status that does not exist")
			}
			if seen[s] {
				return c, refuse(400, "A status belongs to one column only")
			}
			seen[s] = true
		}
		if col.StatusIDs == nil {
			col.StatusIDs = []string{}
		}
		if col.Colour != "" && !slices.Contains(cardColours, col.Colour) {
			return c, refuse(400, "A column colour is red, amber, green, blue, violet or grey, or empty for none")
		}
		if col.Min < 0 || col.Max < 0 || col.Min > 1000 || col.Max > 1000 || (col.Max > 0 && col.Min > col.Max) {
			return c, refuse(400, "Column limits are 0 to 1000, the least no more than the most")
		}
	}
	if err := checkPlanning(&c, kind, statuses); err != nil {
		return c, err
	}
	if !slices.Contains(swimlanes, c.Swimlane) {
		return c, refuse(400, "swimlane is "+strings.Join(swimlanes, ", "))
	}
	if !slices.Contains(estimations, c.Estimation) {
		return c, refuse(400, "estimation is "+strings.Join(estimations, ", "))
	}
	c.CardFields = unique(c.CardFields)
	for _, f := range c.CardFields {
		if !slices.Contains(cardFields, f) {
			return c, refuse(400, "cardFields are "+strings.Join(cardFields, ", "))
		}
	}
	if len(c.QuickFilters) > 20 {
		return c, refuse(400, "A board has at most 20 quick filters")
	}
	for i := range c.QuickFilters {
		q := &c.QuickFilters[i]
		if q.Name, err = line(q.Name, 40, "Quick filter name"); err != nil || q.Name == "" {
			return c, refuse(400, "Every quick filter has a name of at most 40 characters")
		}
		if !slices.Contains(filterFields, q.Field) {
			return c, refuse(400, "A quick filter's field is "+strings.Join(filterFields, ", "))
		}
		if q.Value, err = line(q.Value, 100, "Quick filter value"); err != nil {
			return c, err
		}
	}
	if c.Filter = strings.TrimSpace(c.Filter); c.Filter != "" {
		if _, err := ParseWQL(c.Filter); err != nil {
			return c, refuse(400, "The board filter does not parse: "+err.Error())
		}
	}
	if len(c.Lanes) > 10 {
		return c, refuse(400, "A board has at most 10 query swimlanes")
	}
	for i := range c.Lanes {
		l := &c.Lanes[i]
		if l.Name, err = line(l.Name, 40, "Swimlane name"); err != nil || l.Name == "" {
			return c, refuse(400, "Every query swimlane has a name of at most 40 characters")
		}
		if _, err := ParseWQL(l.WQL); err != nil || strings.TrimSpace(l.WQL) == "" {
			return c, refuse(400, "Swimlane "+l.Name+"'s query does not parse")
		}
	}
	if c.Swimlane == "query" && len(c.Lanes) == 0 {
		return c, refuse(400, "Query swimlanes need at least one swimlane")
	}
	if c.Lanes == nil {
		c.Lanes = []QueryLane{}
	}
	if c.DoneDays < 1 || c.DoneDays > 365 {
		return c, refuse(400, "doneDays is 1 to 365")
	}
	types, err := m.issueTypes(ctx)
	if err != nil {
		return c, err
	}
	c.TypeIDs = unique(c.TypeIDs)
	for _, id := range c.TypeIDs {
		if !slices.ContainsFunc(types, func(t IssueType) bool { return t.ID == id }) {
			return c, refuse(400, "typeIds names an issue type that does not exist")
		}
	}
	return c, nil
}

func (m *Module) createBoard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Board")
		return
	}
	v := m.viewer(r)
	var in BoardInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, can, err := m.project(ctx, v, in.ProjectID)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["boards"] {
		platform.Error(w, 403, "You may not manage boards in this project")
		return
	}
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The project is archived; restore it first")
		return
	}
	if !slices.Contains(boardKinds, in.Kind) {
		platform.Error(w, 400, "kind is kanban or scrum")
		return
	}
	if in.Name, err = line(in.Name, 80, "Name"); err != nil || in.Name == "" {
		platform.Error(w, 400, "Name is required and at most 80 characters")
		return
	}
	cfg := BoardConfig{}
	if in.Config != nil {
		cfg = *in.Config
	}
	if len(cfg.Columns) == 0 {
		statuses, err := m.statuses(ctx)
		if err == nil {
			cfg.Columns, err = defaultColumns(ctx, m.DB, statuses, p.ID)
		}
		if err != nil {
			fail(w, err, "Board")
			return
		}
	}
	if cfg, err = m.checkConfig(ctx, cfg, in.Kind); err == nil {
		err = m.checkProjects(ctx, v, &cfg, in.Kind, p.ID, nil)
	}
	if err != nil {
		fail(w, err, "Board")
		return
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM work_boards WHERE tenant_id=$1 AND project_id::text=$2`, tenantOf(ctx), p.ID).Scan(&n); err != nil {
		fail(w, err, "Board")
		return
	}
	if n >= 100 {
		platform.Error(w, 409, "A project has at most 100 boards")
		return
	}
	id := platform.ID()
	raw, _ := json.Marshal(cfg)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_boards(tenant_id,id,project_id,name,kind,config,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			tenantOf(ctx), id, p.ID, in.Name, in.Kind, raw, v.Name); err != nil {
			if isUnique(err) {
				return refuse(409, "The project has a board with that name")
			}
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.board.create", p.Key+"/"+in.Name, "success", nil, map[string]string{"kind": in.Kind})
	})
	if err != nil {
		fail(w, err, "Board")
		return
	}
	b, _, _, err := m.board(ctx, v, id)
	if err != nil {
		fail(w, err, "Board")
		return
	}
	platform.JSON(w, 201, b)
}

func (m *Module) updateBoard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	b, p, can, err := m.board(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Board")
		return
	}
	if !can["boards"] {
		platform.Error(w, 403, "You may not manage boards in this project")
		return
	}
	var in BoardInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Name, err = line(in.Name, 80, "Name"); err != nil || in.Name == "" {
		platform.Error(w, 400, "Name is required and at most 80 characters")
		return
	}
	cfg := b.Config
	if in.Config != nil {
		if cfg, err = m.checkConfig(ctx, *in.Config, b.Kind); err == nil {
			err = m.checkProjects(ctx, v, &cfg, b.Kind, p.ID, b.Config.ProjectIDs)
		}
		if err != nil {
			fail(w, err, "Board")
			return
		}
	}
	if p.ArchivedAt != nil && !in.Archived {
		platform.Error(w, 409, "The project is archived; restore it first")
		return
	}
	raw, _ := json.Marshal(cfg)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_boards SET name=$4,config=$5,archived=$6,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$3`,
			tenantOf(ctx), b.ID, in.Version, in.Name, raw, in.Archived)
		if err != nil {
			if isUnique(err) {
				return refuse(409, "The project has a board with that name")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this board; reload it and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.board.update", p.Key+"/"+in.Name, "success", map[string]any{"name": b.Name, "archived": b.Archived}, map[string]any{"name": in.Name, "archived": in.Archived})
	})
	if err != nil {
		fail(w, err, "Board")
		return
	}
	b, _, _, err = m.board(ctx, v, b.ID)
	if err == nil {
		err = m.hideProjects(ctx, v, &b)
	}
	if err != nil {
		fail(w, err, "Board")
		return
	}
	platform.JSON(w, 200, b)
}

// cards reads a board's cards: a scrum board's active sprint, or a kanban
// board's issues in its columns' statuses, without done ones older than
// doneDays.
func (m *Module) cards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	b, _, bcan, err := m.board(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Board")
		return
	}
	projects, err := m.boardProjects(ctx, v, b)
	if err == nil {
		err = m.hideProjects(ctx, v, &b)
	}
	if err != nil {
		fail(w, err, "Board")
		return
	}
	if in := r.URL.Query().Get("in"); in != "" {
		out, err := m.levelCards(ctx, r, v, b, in)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		platform.JSON(w, 200, out)
		return
	}
	out := BoardView{Board: b, Sprints: []Sprint{}, Cards: []Card{}, Epics: []Epic{}, Broken: []string{}, Me: platform.CurrentUser(r).ID}
	t := tenantOf(ctx)
	var statusIDs []string
	for _, c := range b.Config.Columns {
		statusIDs = append(statusIDs, c.StatusIDs...)
	}
	args := []any{t, projects, statusIDs}
	cond := `i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND i.archived_at IS NULL AND i.status_id=ANY($3::uuid[]) AND ` + v.sees("i")
	if len(b.Config.TypeIDs) > 0 {
		args = append(args, b.Config.TypeIDs)
		cond += ` AND i.type_id=ANY($4::uuid[])`
	} else {
		cond += ` AND t.level=0`
	}
	if b.Kind == "scrum" {
		sprints, err := m.sprints(ctx, v, b, "active")
		if err != nil {
			fail(w, err, "Board")
			return
		}
		if len(sprints) == 0 {
			out.Columns = columnViews(b.Config.Columns, nil)
			platform.JSON(w, 200, out)
			return
		}
		out.Sprint, out.Sprints = &sprints[0], sprints
		if i := slices.IndexFunc(sprints, func(s Sprint) bool { return s.ID == r.URL.Query().Get("sprint") }); i >= 0 {
			out.Sprint = &sprints[i]
		}
		args = append(args, out.Sprint.ID)
		cond += ` AND i.sprint_id=$` + itoa(len(args)) + `::uuid`
	} else {
		args = append(args, b.Config.DoneDays)
		cond += ` AND (s.category<>'done' OR i.resolved_at IS NULL OR i.resolved_at > now()-make_interval(days=>$` + itoa(len(args)) + `))`
	}
	cards, err := m.readCards(ctx, v, cond, args)
	if err != nil {
		fail(w, err, "Board")
		return
	}
	var broken []string
	if cards, broken, err = m.queryCards(ctx, r, b.Config, cards); err != nil {
		failWQL(w, err)
		return
	}
	if bcan["boards"] && broken != nil {
		out.Broken = broken
	}
	if len(cards) > maxCards {
		cards, out.Truncated = cards[:maxCards], true
	}
	if cards != nil {
		out.Cards = cards
	}
	var with []string
	for _, c := range out.Cards {
		if c.EpicID != "" && !slices.Contains(with, c.EpicID) {
			with = append(with, c.EpicID)
		}
	}
	if out.Epics, err = m.epics(ctx, v, projects, b.Config.Estimation, with); err != nil {
		fail(w, err, "Board")
		return
	}
	out.Columns = columnViews(b.Config.Columns, out.Cards)
	platform.JSON(w, 200, out)
}

// readCards reads the cards of the issues (i, of type t, in status s) that
// cond takes, in rank order, one past maxCards at most.
func (m *Module) readCards(ctx context.Context, v Viewer, cond string, args []any) ([]Card, error) {
	kin, err := m.kin(ctx, v)
	if err != nil {
		return nil, err
	}
	args = append(args, maxCards+1)
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.key,i.summary,i.type_id::text,t.name,t.icon,i.status_id::text,s.category,i.priority,i.assignee_id,i.assignee_name,i.labels,
 COALESCE((SELECT array_agg(x::text) FROM unnest(i.component_ids) x),'{}'),to_char(i.due_date,'YYYY-MM-DD'),i.story_points::float8,i.size,i.original_estimate,
 COALESCE(e.id::text,''),COALESCE(e.key,''),COALESCE(e.summary,''),i.rank,i.revision,i.updated_at,i.flagged_at IS NOT NULL,k.n,k.done`+rowJoins+`
 LEFT JOIN work_issues e ON e.tenant_id=i.tenant_id AND e.deleted_at IS NULL AND `+v.sees("e")+`
  AND e.id=CASE WHEN t.level<0 THEN (SELECT u.parent_id FROM work_issues u WHERE u.id=i.parent_id AND u.tenant_id=i.tenant_id) ELSE i.parent_id END
  AND EXISTS(SELECT 1 FROM work_issue_types et WHERE et.id=e.type_id AND et.tenant_id=e.tenant_id AND et.level=1)
 CROSS JOIN LATERAL (SELECT count(*) n,count(*) FILTER (WHERE cs.category='done') done FROM work_issues c JOIN work_statuses cs ON cs.id=c.status_id AND cs.tenant_id=c.tenant_id
  WHERE c.parent_id=i.id AND c.tenant_id=i.tenant_id AND c.deleted_at IS NULL AND c.archived_at IS NULL AND `+kin("c")+`) k
 WHERE `+cond+` ORDER BY i.rank COLLATE "C",i.number LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Card])
	for i := range cards {
		if cards[i].Labels == nil {
			cards[i].Labels = []string{}
		}
	}
	return cards, err
}

// queryCards applies a board's WQL filter and query swimlanes, each run
// for the person looking, over the cards already read.
//
// A filter or lane whose query no longer compiles (a field or value gone)
// is skipped and named in broken, so the board still loads.
func (m *Module) queryCards(ctx context.Context, r *http.Request, c BoardConfig, cards []Card) ([]Card, []string, error) {
	lanes := c.Swimlane == "query" && len(c.Lanes) > 0
	for i := range cards {
		cards[i].Colour = -1
	}
	if (c.Filter == "" && !lanes && len(c.Colours) == 0) || len(cards) == 0 {
		return cards, nil, nil
	}
	s, err := m.scopeOf(ctx, r, m.viewer(r))
	if err != nil {
		return nil, nil, err
	}
	var broken []string
	ids := make([]string, len(cards))
	for i, x := range cards {
		ids[i] = x.ID
	}
	matching := func(wql string) (map[string]bool, error) {
		q, err := m.run(ctx, s, wql)
		if err != nil {
			return nil, err
		}
		args := append(append([]any{}, q.args...), ids)
		var got []string
		err = m.readQuery(ctx, func(db querier) error {
			rows, err := db.Query(ctx, `SELECT i.id::text`+rowJoins+` WHERE `+q.where+` AND i.id=ANY($`+itoa(len(args))+`::uuid[])`, args...)
			if err != nil {
				return err
			}
			got, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		})
		set := make(map[string]bool, len(got))
		for _, id := range got {
			set[id] = true
		}
		return set, err
	}
	var we *WQLError
	if c.Filter != "" {
		keep, err := matching(c.Filter)
		switch {
		case errors.As(err, &we):
			broken = append(broken, "Board Filter: "+we.Message)
		case err != nil:
			return nil, nil, err
		default:
			cards = slices.DeleteFunc(cards, func(x Card) bool { return !keep[x.ID] })
		}
	}
	for ci := len(c.Colours) - 1; ci >= 0; ci-- {
		in, err := matching(c.Colours[ci].WQL)
		if errors.As(err, &we) {
			broken = append(broken, "Card Colour "+c.Colours[ci].Name+": "+we.Message)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		for i := range cards {
			if in[cards[i].ID] {
				cards[i].Colour = ci
			}
		}
	}
	if lanes {
		for i := range cards {
			cards[i].Lane = len(c.Lanes)
		}
		for li := len(c.Lanes) - 1; li >= 0; li-- {
			in, err := matching(c.Lanes[li].WQL)
			if errors.As(err, &we) {
				broken = append(broken, "Lane "+c.Lanes[li].Name+": "+we.Message)
				continue
			}
			if err != nil {
				return nil, nil, err
			}
			for i := range cards {
				if in[cards[i].ID] {
					cards[i].Lane = li
				}
			}
		}
	}
	return cards, broken, nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func columnViews(cols []BoardColumn, cards []Card) []ColumnView {
	out := make([]ColumnView, len(cols))
	for i, c := range cols {
		out[i].BoardColumn = c
		for _, card := range cards {
			if slices.Contains(c.StatusIDs, card.StatusID) {
				out[i].Count++
			}
		}
		out[i].Over = c.Max > 0 && out[i].Count > c.Max
		out[i].Under = c.Min > 0 && out[i].Count < c.Min
	}
	return out
}

// moveCard moves a card to a column through the first transition the
// person may use to one of its statuses, then ranks it. A transition that
// needs more (an approval, fields) is used from the issue instead. A card
// someone else moved meanwhile answers 409.
func (m *Module) moveCard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	b, _, _, err := m.board(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Board")
		return
	}
	projects, err := m.boardProjects(ctx, v, b)
	if err != nil {
		fail(w, err, "Board")
		return
	}
	var in MoveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if b.Archived {
		platform.Error(w, 409, "The board is archived")
		return
	}
	if in.Column < 0 || in.Column >= len(b.Config.Columns) {
		platform.Error(w, 400, "column is a column's position on the board")
		return
	}
	// p and can are the card's project, which decides what the person may do.
	x, p, can, err := m.issue(ctx, v, in.Issue)
	if err != nil || in.In == "" && !slices.Contains(projects, p.ID) {
		fail(w, errNotFound, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	cols := b.Config.Columns
	if in.In != "" {
		if cols, err = m.everyStatus(ctx, cols); err != nil {
			fail(w, err, "Board")
			return
		}
	}
	col := cols[in.Column]
	moved := false
	if !slices.Contains(col.StatusIDs, x.statusID) {
		if !can["transition"] {
			platform.Error(w, 403, "You may not change the status of issues in this project")
			return
		}
		s, err := readState(ctx, m.DB, x.id)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		_, def, err := m.issueWorkflow(ctx, v, x, s)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		usableNow := usable(def, x.statusID, s, v, can, p.LeadID)
		var tr *Transition
		for _, status := range col.StatusIDs {
			if i := slices.IndexFunc(usableNow, func(t Transition) bool { return t.To == status }); i >= 0 {
				tr = &usableNow[i]
				break
			}
		}
		if tr == nil {
			platform.Error(w, 409, "No transition you may use leads from this card's status to "+col.Name+". To let cards move anywhere, a project administrator turns on Move Freely in Project Settings, Workflows")
			return
		}
		if tr.Approval != nil || len(missing(*tr, s)) > 0 {
			platform.Error(w, 409, tr.Name+" needs more than a move: open "+x.key+" to use it")
			return
		}
		after, err := m.apply(ctx, r, v, can, x, p, *tr, TransitionInput{Transition: tr.ID, Revision: in.Revision}, nil, "", m.chainOf(ctx))
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		m.runAfter(ctx, x, p, after)
		moved = true
	} else if in.Revision != 0 && in.Revision != x.revision {
		platform.Error(w, 409, "Someone changed this issue; reload it and try again")
		return
	}
	if in.Before != "" || in.After != "" {
		if !can["schedule"] {
			if !moved {
				platform.Error(w, 403, "You may not rank issues in this project")
				return
			}
		} else if err := m.rank(ctx, r, v, x, p, RankInput{Before: in.Before, After: in.After}); err != nil {
			fail(w, err, "Issue")
			return
		}
	}
	w.WriteHeader(204)
}
