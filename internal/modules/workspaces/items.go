package workspaces

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type RunSummary struct {
	ID    string    `json:"id"`
	State string    `json:"state"`
	Actor string    `json:"actor"`
	At    time.Time `json:"at"`
}

// Item is one entry of a workspace's catalog, whatever its kind.
type Item struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Detail summarizes the kind: a schedule's expression, a procedure's stages.
	Detail    string      `json:"detail"`
	FolderID  *string     `json:"folderId"`
	Folder    string      `json:"folder"`
	Tags      []string    `json:"tags"`
	UpdatedAt time.Time   `json:"updatedAt"`
	UpdatedBy string      `json:"updatedBy"`
	LastRun   *RunSummary `json:"lastRun"`
}

type ScheduleDetail struct {
	// A Schedule runs a Procedure or a Flow.
	ProcedureID  string    `json:"procedureId"`
	Procedure    string    `json:"procedure"`
	FlowID       string    `json:"flowId"`
	Flow         string    `json:"flow"`
	Expression   string    `json:"expression"`
	Timezone     string    `json:"timezone"`
	MissedPolicy string    `json:"missedPolicy"`
	Enabled      bool      `json:"enabled"`
	NextRun      time.Time `json:"nextRun"`
	Owner        string    `json:"owner"`
}

// ItemDetail is what members read about an item: its definition and runs.
// Secrets such as webhook secrets are never included.
type ItemDetail struct {
	Item
	Version   int             `json:"version"`
	Script    string          `json:"script,omitempty"`
	Arguments map[string]any  `json:"arguments,omitempty"`
	Stages    json.RawMessage `json:"stages,omitempty"`
	// Flow is an Outline Flow's OpenFlow definition.
	Flow json.RawMessage `json:"flow,omitempty"`
	// Graph is a Builder Flow's graph: its nodes and connections.
	Graph    json.RawMessage `json:"graph,omitempty"`
	Webhook  bool            `json:"webhook,omitempty"`
	Schedule *ScheduleDetail `json:"schedule,omitempty"`
	Runs     []RunSummary    `json:"runs"`
}

// WorkspaceRun is an execution with the result its Action or Flow
// returned, and a Flow run's steps.
type WorkspaceRun struct {
	jobs.Job
	Result json.RawMessage `json:"result,omitempty"`
	Steps  json.RawMessage `json:"steps,omitempty"`
}

type FolderAssignment struct {
	FolderID *string `json:"folderId"`
}

type MoveInput struct {
	WorkspaceID string `json:"workspaceId"`
}

type MoveResult struct {
	Moved []Item `json:"moved"`
}

// catalog lists every item of a workspace, with its folder, tags and last run.
const catalog = `
SELECT 'action' AS kind,a.id::text AS id,a.name AS name,a.description AS description,'' AS detail,a.folder_id::text AS folder_id,COALESCE(f.name,'') AS folder,
 COALESCE(md.tags,'{}') AS tags,a.updated_at AS updated_at,a.updated_by AS updated_by,lr.id AS run_id,lr.state AS run_state,lr.actor AS run_actor,lr.at AS run_at
 FROM actions a LEFT JOIN workspace_folders f ON f.id=a.folder_id LEFT JOIN resource_metadata md ON md.kind='action' AND md.id=a.id::text
 LEFT JOIN LATERAL (SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) at FROM jobs WHERE resource='action:'||a.id ORDER BY sequence DESC LIMIT 1) lr ON true
 WHERE a.workspace_id::text=$1
UNION ALL
SELECT 'flow',fl.id::text,fl.name,fl.description,'',fl.folder_id::text,COALESCE(f.name,''),COALESCE(md.tags,'{}'),fl.updated_at,fl.updated_by,lr.id,lr.state,lr.actor,lr.at
 FROM flows fl LEFT JOIN workspace_folders f ON f.id=fl.folder_id LEFT JOIN resource_metadata md ON md.kind='flow' AND md.id=fl.id::text
 LEFT JOIN LATERAL (SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) at FROM jobs WHERE resource=ANY(ARRAY(SELECT 'flow:'||fl.id||CASE WHEN g=0 THEN '' ELSE '#'||g END FROM generate_series(0,fl.slots-1) g)) ORDER BY sequence DESC LIMIT 1) lr ON true
 WHERE fl.workspace_id::text=$1
UNION ALL
SELECT 'app',ap.id::text,ap.name,ap.description,ap.framework||' · /apps/'||ap.path,ap.folder_id::text,COALESCE(f.name,''),COALESCE(md.tags,'{}'),ap.updated_at,ap.updated_by,lr.id,lr.state,lr.actor,lr.at
 FROM apps ap LEFT JOIN workspace_folders f ON f.id=ap.folder_id LEFT JOIN resource_metadata md ON md.kind='app' AND md.id=ap.id::text
 LEFT JOIN LATERAL (SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) at FROM jobs WHERE resource='app:'||ap.id ORDER BY sequence DESC LIMIT 1) lr ON true
 WHERE ap.workspace_id::text=$1 AND NOT ap.draft
UNION ALL
SELECT 'procedure',p.id::text,p.name,p.description,jsonb_array_length(p.definition)||' stages',p.folder_id::text,COALESCE(f.name,''),COALESCE(md.tags,'{}'),p.updated_at,'',lr.id,lr.state,lr.actor,lr.at
 FROM procedures p LEFT JOIN workspace_folders f ON f.id=p.folder_id LEFT JOIN resource_metadata md ON md.kind='procedure' AND md.id=p.id::text
 LEFT JOIN LATERAL (SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) at FROM jobs WHERE resource='procedure:'||p.id ORDER BY sequence DESC LIMIT 1) lr ON true
 WHERE p.workspace_id::text=$1
UNION ALL
SELECT 'schedule',s.id::text,s.name,'',s.expression||' '||s.timezone||CASE WHEN s.enabled THEN '' ELSE ' (disabled)' END,s.folder_id::text,COALESCE(f.name,''),COALESCE(md.tags,'{}'),s.updated_at,'',lr.id,lr.state,lr.actor,lr.at
 FROM schedules s LEFT JOIN workspace_folders f ON f.id=s.folder_id LEFT JOIN resource_metadata md ON md.kind='schedule' AND md.id=s.id::text
 LEFT JOIN LATERAL (SELECT j.id::text,j.state,j.actor,COALESCE(j.finished_at,j.started_at,j.created_at) at FROM schedule_occurrences o JOIN jobs j ON j.id=o.job_id WHERE o.schedule_id=s.id ORDER BY o.id DESC LIMIT 1) lr ON true
 WHERE s.workspace_id::text=$1
UNION ALL
SELECT 'resource',cr.id::text,cr.name,cr.description,cr.type,cr.folder_id::text,COALESCE(f.name,''),COALESCE(md.tags,'{}'),cr.updated_at,cr.updated_by,NULL,NULL,NULL,NULL::timestamptz
 FROM connection_resources cr LEFT JOIN workspace_folders f ON f.id=cr.folder_id LEFT JOIN resource_metadata md ON md.kind='resource' AND md.id=cr.id::text
 WHERE cr.workspace_id::text=$1
UNION ALL
SELECT 'pipeline',pl.id::text,pl.name,pl.description,'',pl.folder_id::text,COALESCE(f.name,''),COALESCE(md.tags,'{}'),pl.updated_at,pl.updated_by,lr.id,lr.state,lr.actor,lr.at
 FROM pipelines pl LEFT JOIN workspace_folders f ON f.id=pl.folder_id LEFT JOIN resource_metadata md ON md.kind='pipeline' AND md.id=pl.id::text
 LEFT JOIN LATERAL (SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) at FROM jobs WHERE resource='pipeline:'||pl.id ORDER BY sequence DESC LIMIT 1) lr ON true
 WHERE pl.workspace_id::text=$1`

func scanItem(row pgx.Row) (Item, error) {
	var it Item
	var runID, state, actor *string
	var at *time.Time
	err := row.Scan(&it.Kind, &it.ID, &it.Name, &it.Description, &it.Detail, &it.FolderID, &it.Folder, &it.Tags, &it.UpdatedAt, &it.UpdatedBy, &runID, &state, &actor, &at)
	if err == nil && runID != nil {
		it.LastRun = &RunSummary{ID: *runID, State: *state, Actor: *actor, At: *at}
	}
	return it, err
}

// catalogItems loads a workspace's catalog, optionally one item.
func (m *Module) catalogItems(r *http.Request, workspace, kind, id string) ([]Item, error) {
	query, args := `SELECT * FROM (`+catalog+`) c`, []any{workspace}
	if id != "" {
		query += ` WHERE c.kind=$2 AND c.id=$3`
		args = append(args, kind, id)
	}
	rows, err := m.DB.Query(r.Context(), query+` ORDER BY 3,1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// items lists the catalog, filtered by kind, folder (an ID, or none), tag
// and text in names and descriptions. Content search is /search.
func (m *Module) items(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, viewer); !ok {
		return
	}
	all, err := m.catalogItems(r, r.PathValue("id"), "", "")
	if err != nil {
		platform.Error(w, 500, "Could not load the workspace's items")
		return
	}
	q := r.URL.Query()
	kind, folder, tag, text := q.Get("kind"), q.Get("folder"), q.Get("tag"), strings.ToLower(strings.TrimSpace(q.Get("q")))
	out := []Item{}
	for _, it := range m.visible(r, all) {
		switch {
		case kind != "" && it.Kind != kind,
			folder == "none" && it.FolderID != nil,
			folder != "" && folder != "none" && (it.FolderID == nil || *it.FolderID != folder),
			tag != "" && !slices.Contains(it.Tags, tag),
			text != "" && !strings.Contains(strings.ToLower(it.Name+"\n"+it.Description), text):
			continue
		}
		out = append(out, it)
	}
	platform.JSON(w, 200, out)
}

func validKind(w http.ResponseWriter, kind string) bool {
	if _, ok := kinds[kind]; !ok {
		platform.Error(w, 404, "Unknown item kind")
		return false
	}
	return true
}

const runLimit = 20

func (m *Module) item(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, viewer); !ok {
		return
	}
	kind, id := r.PathValue("kind"), r.PathValue("item")
	if !validKind(w, kind) {
		return
	}
	list, err := m.catalogItems(r, r.PathValue("id"), kind, id)
	if err != nil || len(m.visible(r, list)) != 1 {
		platform.Error(w, 404, "Item not found")
		return
	}
	d := ItemDetail{Item: list[0], Runs: []RunSummary{}}
	ctx := r.Context()
	var runs pgx.Rows
	switch kind {
	case "action":
		var script string
		var arguments []byte
		if err = m.DB.QueryRow(ctx, `SELECT version,script,arguments FROM actions WHERE id::text=$1`, id).Scan(&d.Version, &script, &arguments); err == nil {
			if d.Script, err = m.Vault.Open(script); err == nil {
				err = json.Unmarshal(arguments, &d.Arguments)
			}
		}
		if err == nil {
			runs, err = m.DB.Query(ctx, `SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) FROM jobs WHERE resource='action:'||$1 ORDER BY sequence DESC LIMIT $2`, id, runLimit)
		}
	case "flow":
		var sealed, def, kind string
		if err = m.DB.QueryRow(ctx, `SELECT version,definition,kind FROM flows WHERE id::text=$1`, id).Scan(&d.Version, &sealed, &kind); err == nil {
			if def, err = m.Vault.Open(sealed); err == nil {
				if kind == "graph" {
					d.Graph = json.RawMessage(def)
				} else {
					d.Flow = json.RawMessage(def)
				}
				runs, err = m.DB.Query(ctx, `SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) FROM jobs WHERE resource=ANY(ARRAY(SELECT 'flow:'||f.id||CASE WHEN g=0 THEN '' ELSE '#'||g END FROM flows f, generate_series(0,f.slots-1) g WHERE f.id::text=$1)) ORDER BY sequence DESC LIMIT $2`, id, runLimit)
			}
		}
	case "app":
		if err = m.DB.QueryRow(ctx, `SELECT version FROM apps WHERE id::text=$1`, id).Scan(&d.Version); err == nil {
			runs, err = m.DB.Query(ctx, `SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) FROM jobs WHERE resource='app:'||$1 ORDER BY sequence DESC LIMIT $2`, id, runLimit)
		}
	case "procedure":
		if err = m.DB.QueryRow(ctx, `SELECT version,definition,webhook FROM procedures WHERE id::text=$1`, id).Scan(&d.Version, &d.Stages, &d.Webhook); err == nil {
			runs, err = m.DB.Query(ctx, `SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) FROM jobs WHERE resource='procedure:'||$1 ORDER BY sequence DESC LIMIT $2`, id, runLimit)
		}
	case "pipeline":
		if err = m.DB.QueryRow(ctx, `SELECT version FROM pipelines WHERE id::text=$1`, id).Scan(&d.Version); err == nil {
			runs, err = m.DB.Query(ctx, `SELECT id::text,state,actor,COALESCE(finished_at,started_at,created_at) FROM jobs WHERE resource='pipeline:'||$1 ORDER BY sequence DESC LIMIT $2`, id, runLimit)
		}
	case "resource":
		// Resources have no runs; their fields are read through the
		// resources API, which hides secrets.
		if err = m.DB.QueryRow(ctx, `SELECT version FROM connection_resources WHERE id::text=$1`, id).Scan(&d.Version); err == nil {
			platform.JSON(w, 200, d)
			return
		}
	case "schedule":
		s := ScheduleDetail{}
		if err = m.DB.QueryRow(ctx, `SELECT s.version,COALESCE(s.procedure_id::text,''),COALESCE(p.name,''),COALESCE(s.flow_id::text,''),COALESCE(fl.name,''),s.expression,s.timezone,s.missed_policy,s.enabled,s.next_run,u.username
 FROM schedules s LEFT JOIN procedures p ON p.id=s.procedure_id LEFT JOIN flows fl ON fl.id=s.flow_id JOIN users u ON u.id=s.owner_id WHERE s.id::text=$1`, id).Scan(&d.Version, &s.ProcedureID, &s.Procedure, &s.FlowID, &s.Flow, &s.Expression, &s.Timezone, &s.MissedPolicy, &s.Enabled, &s.NextRun, &s.Owner); err == nil {
			d.Schedule = &s
			runs, err = m.DB.Query(ctx, `SELECT j.id::text,j.state,j.actor,COALESCE(j.finished_at,j.started_at,j.created_at) FROM schedule_occurrences o JOIN jobs j ON j.id=o.job_id WHERE o.schedule_id::text=$1 ORDER BY o.id DESC LIMIT $2`, id, runLimit)
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the item")
		return
	}
	defer runs.Close()
	for runs.Next() {
		var run RunSummary
		if err = runs.Scan(&run.ID, &run.State, &run.Actor, &run.At); err != nil {
			platform.Error(w, 500, "Could not read runs")
			return
		}
		d.Runs = append(d.Runs, run)
	}
	platform.JSON(w, 200, d)
}

// run returns an execution of one of the workspace's items with its output.
func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, viewer); !ok {
		return
	}
	// The item the execution ran; a restricted folder's runs are hidden
	// like its items.
	var kind, item string
	_ = m.DB.QueryRow(r.Context(), `SELECT k,i FROM jobs j, LATERAL (
 SELECT 'action',a.id::text FROM actions a WHERE j.resource='action:'||a.id AND a.workspace_id::text=$2 UNION ALL
 SELECT 'procedure',p.id::text FROM procedures p WHERE j.resource='procedure:'||p.id AND p.workspace_id::text=$2 UNION ALL
 SELECT 'flow',f.id::text FROM flows f WHERE split_part(j.resource,'#',1)='flow:'||f.id AND f.workspace_id::text=$2 UNION ALL
 SELECT 'flow',f.id::text FROM jobs p JOIN flows f ON split_part(p.resource,'#',1)='flow:'||f.id WHERE p.id=j.parent_id AND f.workspace_id::text=$2) x(k,i)
 WHERE j.id::text=$1 LIMIT 1`, r.PathValue("job"), r.PathValue("id")).Scan(&kind, &item)
	if item == "" {
		platform.Error(w, 404, "Execution not found in this workspace")
		return
	}
	if m.levelOf(r, kind, item) < 1 {
		platform.Error(w, 404, "Execution not found in this workspace")
		return
	}
	j, err := m.Jobs.Get(r.Context(), r.PathValue("job"))
	if err != nil {
		platform.Error(w, 404, "Execution unavailable")
		return
	}
	out := WorkspaceRun{Job: j}
	var raw []byte
	if m.DB.QueryRow(r.Context(), `SELECT result FROM action_results WHERE job_id::text=$1`, j.ID).Scan(&raw) == nil && raw != nil {
		out.Result = raw
	}
	var steps []byte
	if m.DB.QueryRow(r.Context(), `SELECT result,steps FROM flow_runs WHERE job_id::text=$1`, j.ID).Scan(&raw, &steps) == nil {
		if raw != nil {
			out.Result = raw
		}
		out.Steps = steps
	}
	platform.JSON(w, 200, out)
}

// assign puts an item in a folder of its workspace, or takes it out.
func (m *Module) assign(w http.ResponseWriter, r *http.Request) {
	a, ok := m.require(w, r, viewer)
	if !ok {
		return
	}
	kind, id, workspace := r.PathValue("kind"), r.PathValue("item"), r.PathValue("id")
	if !validKind(w, kind) {
		return
	}
	// Workspace admins, and people who may edit the item.
	if !a.Manage() && m.levelOf(r, kind, id) < 3 {
		platform.Error(w, 403, "You do not have permission for this operation")
		return
	}
	var in FolderAssignment
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.FolderID != nil && *in.FolderID == "" {
		in.FolderID = nil
	}
	if in.FolderID != nil {
		var ok bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM workspace_folders WHERE id::text=$1 AND workspace_id::text=$2)`, *in.FolderID, workspace).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Choose a folder of this workspace")
			return
		}
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE `+kinds[kind].table+` SET folder_id=$3::uuid,updated_at=now() WHERE id::text=$1 AND workspace_id::text=$2`, id, workspace, in.FolderID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Item not found")
		return
	}
	platform.Audit(m.DB, r, "workspace.item.folder", kind+":"+id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// move transfers an item to another workspace, leaving its folder behind.
// A Procedure or Flow takes its Schedules along; a Schedule follows them.
func (m *Module) move(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.require(w, r, access.Items); !ok {
		return
	}
	kind, id, from := r.PathValue("kind"), r.PathValue("item"), r.PathValue("id")
	if !validKind(w, kind) {
		return
	}
	var in MoveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !Exists(r.Context(), m.DB, in.WorkspaceID) || in.WorkspaceID == from {
		platform.Error(w, 400, "Choose another existing workspace")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Workspace storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	fail := func(status int, message string) {
		platform.Error(w, status, message)
	}
	if kind == "schedule" {
		var same bool
		if err = tx.QueryRow(r.Context(), `SELECT COALESCE(p.workspace_id,fl.workspace_id)::text=$2 FROM schedules s LEFT JOIN procedures p ON p.id=s.procedure_id LEFT JOIN flows fl ON fl.id=s.flow_id WHERE s.id::text=$1 AND s.workspace_id::text=$3`, id, in.WorkspaceID, from).Scan(&same); err != nil {
			fail(404, "Item not found")
			return
		}
		if !same {
			fail(409, "A Schedule stays with what it runs; move its Procedure or Flow instead")
			return
		}
	}
	moved := [][2]string{{kind, id}}
	if kind == "procedure" || kind == "flow" {
		rows, err := tx.Query(r.Context(), `SELECT id::text FROM schedules WHERE procedure_id::text=$1 OR flow_id::text=$1`, id)
		if err != nil {
			fail(500, "Could not load the Schedules")
			return
		}
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				moved = append(moved, [2]string{"schedule", s})
			}
		}
		rows.Close()
	}
	for _, it := range moved {
		tag, err := tx.Exec(r.Context(), `UPDATE `+kinds[it[0]].table+` SET workspace_id=$2::uuid,folder_id=NULL,updated_at=now() WHERE id::text=$1 AND workspace_id::text=$3`, it[1], in.WorkspaceID, from)
		if err != nil {
			fail(409, "An item with the same name already exists in that workspace; rename one first")
			return
		}
		if tag.RowsAffected() == 0 {
			fail(404, "Item not found")
			return
		}
	}
	if tx.Commit(r.Context()) != nil {
		fail(500, "Could not move the item")
		return
	}
	out := MoveResult{Moved: []Item{}}
	for _, it := range moved {
		platform.Audit(m.DB, r, "workspace.item.move", it[0]+":"+it[1]+":"+in.WorkspaceID, "success")
		if list, err := m.catalogItems(r, in.WorkspaceID, it[0], it[1]); err == nil && len(list) == 1 {
			out.Moved = append(out.Moved, list[0])
		}
	}
	platform.JSON(w, 200, out)
}
