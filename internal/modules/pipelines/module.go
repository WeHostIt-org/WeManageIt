// Package pipelines builds data pipelines from the SQL Actions of a
// workspace folder: each annotated Action is a model that builds one table
// or view in the workspace's data tables, its dependencies are the tables
// it reads, and a run materializes models in dependency order. Each run
// stages a model, tests and checks it against its contract, and publishes
// only when everything passes (table, view, append, merge or SCD2),
// keeping versioned snapshots with row counts that can be queried and
// rolled back. Models can be partitioned by time or key and backfilled,
// declare freshness and refresh when stale or when their sources change,
// and the pipeline can declare measures and dimensions (a semantic layer).
// See docs/AUTOMATION-PIPELINES.md.
package pipelines

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/datatables"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE pipelines(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id),folder_id uuid REFERENCES workspace_folders(id) ON DELETE SET NULL,
 name text NOT NULL,description text NOT NULL DEFAULT '',auto_refresh boolean NOT NULL DEFAULT false,run_on_source_change boolean NOT NULL DEFAULT false,
 semantic jsonb NOT NULL DEFAULT '{}',owner_id uuid NOT NULL,owner_name text NOT NULL,version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX pipelines_name ON pipelines(workspace_id,name);
CREATE TABLE pipeline_runs(id uuid PRIMARY KEY,pipeline_id uuid NOT NULL,job_id uuid,reason text NOT NULL DEFAULT '',models text[] NOT NULL DEFAULT '{}',
 partitions text[] NOT NULL DEFAULT '{}',state text NOT NULL DEFAULT 'pending',error text NOT NULL DEFAULT '',actor text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz);
CREATE INDEX pipeline_runs_pipeline ON pipeline_runs(pipeline_id,created_at DESC);
CREATE TABLE pipeline_model_runs(run_id uuid NOT NULL REFERENCES pipeline_runs(id) ON DELETE CASCADE,model text NOT NULL,partition text NOT NULL DEFAULT '',
 state text NOT NULL,rows bigint,tests jsonb NOT NULL DEFAULT '[]',columns jsonb NOT NULL DEFAULT '[]',error text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz,PRIMARY KEY(run_id,model,partition));
CREATE TABLE pipeline_model_state(pipeline_id uuid NOT NULL,model text NOT NULL,last_success timestamptz,last_rows bigint,columns jsonb NOT NULL DEFAULT '[]',
 PRIMARY KEY(pipeline_id,model));
CREATE TABLE pipeline_snapshots(pipeline_id uuid NOT NULL,model text NOT NULL,version integer NOT NULL,table_name text NOT NULL,rows bigint NOT NULL,
 columns jsonb NOT NULL DEFAULT '[]',reason text NOT NULL DEFAULT '',run_id uuid,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(pipeline_id,model,version));
CREATE TABLE pipeline_partitions(pipeline_id uuid NOT NULL,model text NOT NULL,partition text NOT NULL,rows bigint NOT NULL,materialized_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(pipeline_id,model,partition));
INSERT INTO module_migrations VALUES('pipelines',1);`

// Pipeline is a folder's models with how they refresh.
type Pipeline struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	FolderID    *string `json:"folderId"`
	Folder      string  `json:"folder"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	// AutoRefresh runs models whose freshness has lapsed;
	// RunOnSourceChange runs those whose sources were written.
	AutoRefresh       bool      `json:"autoRefresh"`
	RunOnSourceChange bool      `json:"runOnSourceChange"`
	Semantic          Semantic  `json:"semantic"`
	Owner             string    `json:"owner"`
	Version           int       `json:"version"`
	UpdatedAt         time.Time `json:"updatedAt"`
	UpdatedBy         string    `json:"updatedBy"`
	Access            string    `json:"access"`
}

// Detail is a pipeline with its models and their state.
type Detail struct {
	Pipeline
	Models []ModelState `json:"models"`
	// Sources are tables models read that no model builds.
	Sources []string `json:"sources"`
	// Problems are scripts in the folder that are not valid models.
	Problems []Model `json:"problems"`
	Error    string  `json:"error,omitempty"`
	Runs     []Run   `json:"runs"`
}

// ModelState is a model with its latest materialization.
type ModelState struct {
	Model
	LastSuccess *time.Time `json:"lastSuccess"`
	LastRows    *int64     `json:"lastRows"`
	Columns     []Column   `json:"columns"`
	// Fresh is fresh, stale, never (not built yet) or unset (no
	// freshness).
	Fresh      string      `json:"fresh"`
	Partitions []Partition `json:"-"`
	Built      []Built     `json:"partitions"`
}

// Built is a materialized partition.
type Built struct {
	Partition string    `json:"partition"`
	Rows      int64     `json:"rows"`
	At        time.Time `json:"at"`
}

// Input saves a pipeline.
type Input struct {
	WorkspaceID       string   `json:"workspaceId"`
	FolderID          string   `json:"folderId"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	AutoRefresh       bool     `json:"autoRefresh"`
	RunOnSourceChange bool     `json:"runOnSourceChange"`
	Semantic          Semantic `json:"semantic"`
	Version           int      `json:"version"`
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	Data  *datatables.Module
	// Trash snapshots a pipeline into its workspace's trash before it is
	// deleted.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
	// DuckDB runs a DuckDB model's script with the settings of its Action,
	// and returns the result it wrote.
	DuckDB func(ctx context.Context, actionID, script string, out io.Writer) (json.RawMessage, error)
	// Now is the clock; tests move it.
	Now func() time.Time
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module, data *datatables.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.pipelines.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='pipelines' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, Jobs: queue, Data: data, Now: time.Now}
	queue.Handle("pipeline.run", m.execute)
	return m, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pipelines", m.list)
	mux.HandleFunc("POST /api/pipelines", m.save)
	mux.HandleFunc("GET /api/pipelines/{id}", m.get)
	mux.HandleFunc("PUT /api/pipelines/{id}", m.save)
	mux.HandleFunc("DELETE /api/pipelines/{id}", m.remove)
	mux.HandleFunc("POST /api/pipelines/{id}/run", m.run)
	mux.HandleFunc("POST /api/pipelines/{id}/backfill", m.backfill)
	mux.HandleFunc("GET /api/pipelines/{id}/runs/{run}", m.runDetail)
	mux.HandleFunc("GET /api/pipelines/{id}/snapshots", m.snapshots)
	mux.HandleFunc("GET /api/pipelines/{id}/snapshots/rows", m.snapshotRows)
	mux.HandleFunc("POST /api/pipelines/{id}/rollback", m.rollback)
	mux.HandleFunc("POST /api/pipelines/{id}/metrics", m.metrics)
}

const pipelineColumns = `p.id::text,p.workspace_id::text,p.folder_id::text,COALESCE(f.name,''),p.name,p.description,p.auto_refresh,p.run_on_source_change,p.semantic,
 p.owner_name,p.version,p.updated_at,p.updated_by`
const from = ` FROM pipelines p LEFT JOIN workspace_folders f ON f.id=p.folder_id `

func scan(row pgx.Row) (Pipeline, error) {
	var p Pipeline
	var semantic []byte
	err := row.Scan(&p.ID, &p.WorkspaceID, &p.FolderID, &p.Folder, &p.Name, &p.Description, &p.AutoRefresh, &p.RunOnSourceChange, &semantic, &p.Owner, &p.Version, &p.UpdatedAt, &p.UpdatedBy)
	if err == nil {
		_ = json.Unmarshal(semantic, &p.Semantic)
	}
	return p, err
}

func access(level int) string {
	switch {
	case level >= 3:
		return "edit"
	case level == 2:
		return "run"
	}
	return "read"
}

func (m *Module) level(ctx context.Context, id string) int {
	level, _ := workspaces.ItemLevel(ctx, m.DB, workspaces.Caller(ctx), "pipeline", id)
	return level
}

// load reads a pipeline the caller may see, with at least need.
func (m *Module) load(w http.ResponseWriter, r *http.Request, need int) (Pipeline, bool) {
	p, err := scan(m.DB.QueryRow(r.Context(), `SELECT `+pipelineColumns+from+`WHERE p.id::text=$1`, r.PathValue("id")))
	level := 0
	if err == nil {
		level = m.level(r.Context(), p.ID)
	}
	switch {
	case err != nil || level == 0:
		platform.Error(w, 404, "Pipeline not found")
		return p, false
	case level < need:
		platform.Error(w, 403, "You do not have permission for this operation")
		return p, false
	}
	p.Access = access(level)
	return p, true
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	ws := r.URL.Query().Get("workspaceId")
	if ws == "" {
		ws = workspaces.DefaultID
	}
	if workspaces.Role(r.Context(), m.DB, ws, workspaces.Caller(r.Context())) == "" {
		platform.Error(w, 404, "Workspace not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+pipelineColumns+from+`WHERE p.workspace_id::text=$1 ORDER BY p.name`, ws)
	if err != nil {
		platform.Error(w, 500, "Could not load pipelines")
		return
	}
	var list []Pipeline
	for rows.Next() {
		if p, err := scan(rows); err == nil {
			list = append(list, p)
		}
	}
	rows.Close()
	out := []Pipeline{}
	for _, p := range list {
		if level := m.level(r.Context(), p.ID); level > 0 {
			p.Access = access(level)
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

var name = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,79}$`)

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	u := workspaces.Caller(ctx)
	id := r.PathValue("id")
	if id != "" {
		p, ok := m.load(w, r, 3)
		if !ok {
			return
		}
		in.WorkspaceID = p.WorkspaceID
	} else {
		if in.WorkspaceID == "" {
			in.WorkspaceID = workspaces.DefaultID
		}
		if !workspaces.CallerDevelops(ctx, m.DB, in.WorkspaceID) {
			platform.Error(w, 403, "Workspace developers and admins create pipelines")
			return
		}
	}
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case !name.MatchString(in.Name):
		platform.Error(w, 400, "Name the pipeline with 1–80 letters, digits, spaces, dots, dashes and underscores")
		return
	case utf8.RuneCountInString(in.Description) > 500:
		platform.Error(w, 400, "Keep the description to 500 characters")
		return
	}
	var folder *string
	if in.FolderID != "" {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_folders WHERE id::text=$1 AND workspace_id::text=$2)`, in.FolderID, in.WorkspaceID).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Choose the folder of this workspace that holds the models")
			return
		}
		folder = &in.FolderID
	} else {
		platform.Error(w, 400, "Choose the folder whose SQL Actions are the models")
		return
	}
	if err := in.Semantic.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	semantic, _ := json.Marshal(in.Semantic)
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(ctx, `INSERT INTO pipelines(id,workspace_id,folder_id,name,description,auto_refresh,run_on_source_change,semantic,owner_id,owner_name,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10)`, id, in.WorkspaceID, folder, in.Name, in.Description, in.AutoRefresh, in.RunOnSourceChange, semantic, u.ID, u.Username)
	} else {
		var tag pgconn.CommandTag
		// Automatic runs act as whoever saved the pipeline last.
		tag, err = m.DB.Exec(ctx, `UPDATE pipelines SET folder_id=$2,name=$3,description=$4,auto_refresh=$5,run_on_source_change=$6,semantic=$7,owner_id=$8,owner_name=$9,
 updated_by=$9,updated_at=now(),version=version+1 WHERE id::text=$1 AND version=$10`, id, folder, in.Name, in.Description, in.AutoRefresh, in.RunOnSourceChange, semantic, u.ID, u.Username, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone changed this pipeline; reload it")
			return
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "A pipeline named "+in.Name+" already exists in this workspace")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the pipeline")
		return
	}
	platform.Audit(m.DB, r, "pipeline.save", id, "success")
	r.SetPathValue("id", id)
	m.get(w, r)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 3)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Pipeline storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if m.Trash != nil {
		if err = m.Trash(ctx, tx, "pipeline", p.ID, workspaces.Caller(ctx).Username); err != nil {
			platform.Error(w, 500, "Could not move the pipeline to the trash")
			return
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM pipelines WHERE id::text=$1`, p.ID); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not delete the pipeline")
		return
	}
	platform.Audit(m.DB, r, "pipeline.delete", p.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// models parses the deployed SQL Actions of a pipeline's folder. Scripts
// that are not valid models come back as problems.
func (m *Module) models(ctx context.Context, p Pipeline, schema string) ([]Model, []Model, error) {
	if p.FolderID == nil {
		return nil, nil, errors.New("The pipeline's folder was deleted; choose another")
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,script,version,runtime FROM actions WHERE folder_id::text=$1 AND runtime IN ('sql','duckdb') ORDER BY name`, *p.FolderID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var models, problems []Model
	for rows.Next() {
		var id, action, sealed, runtime string
		var version int
		if err := rows.Scan(&id, &action, &sealed, &version, &runtime); err != nil {
			return nil, nil, err
		}
		script, err := m.Vault.Open(sealed)
		if err != nil {
			return nil, nil, errors.New("Could not decrypt the script of " + action)
		}
		engine := "postgresql"
		if runtime == "duckdb" {
			engine = "duckdb"
		}
		model, err := Parse(script, engine, schema)
		model.ActionID, model.Action, model.Version = id, action, version
		if err != nil {
			model.Error = err.Error()
			problems = append(problems, model)
			continue
		}
		models = append(models, model)
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	ordered, err := Graph(models)
	return ordered, problems, err
}

// schemaOf is the first schema of the workspace's data tables.
func (m *Module) schemaOf(ctx context.Context, workspace string) string {
	var path []string
	_ = m.DB.QueryRow(ctx, `SELECT search_path FROM workspace_datatables WHERE workspace_id::text=$1`, workspace).Scan(&path)
	if len(path) == 0 {
		return "public"
	}
	return path[0]
}

func (m *Module) detail(ctx context.Context, p Pipeline) Detail {
	d := Detail{Pipeline: p, Models: []ModelState{}, Sources: []string{}, Problems: []Model{}, Runs: []Run{}}
	models, problems, err := m.models(ctx, p, m.schemaOf(ctx, p.WorkspaceID))
	if err != nil {
		d.Error = err.Error()
	}
	if problems != nil {
		d.Problems = problems
	}
	built := map[string]bool{}
	for _, md := range models {
		built[md.Name] = true
	}
	for _, md := range models {
		s := ModelState{Model: md, Columns: []Column{}, Built: []Built{}}
		var cols []byte
		_ = m.DB.QueryRow(ctx, `SELECT last_success,last_rows,columns FROM pipeline_model_state WHERE pipeline_id::text=$1 AND model=$2`, p.ID, md.Name).Scan(&s.LastSuccess, &s.LastRows, &cols)
		_ = json.Unmarshal(cols, &s.Columns)
		if s.Columns == nil {
			s.Columns = []Column{}
		}
		s.Fresh = freshness(md, s.LastSuccess, m.Now())
		if md.Partition != nil {
			rows, err := m.DB.Query(ctx, `SELECT partition,rows,materialized_at FROM pipeline_partitions WHERE pipeline_id::text=$1 AND model=$2 ORDER BY partition DESC LIMIT 60`, p.ID, md.Name)
			if err == nil {
				for rows.Next() {
					var b Built
					if rows.Scan(&b.Partition, &b.Rows, &b.At) == nil {
						s.Built = append(s.Built, b)
					}
				}
				rows.Close()
			}
		}
		d.Models = append(d.Models, s)
		for _, r := range md.Reads {
			if !built[r] && !contains(d.Sources, r) {
				d.Sources = append(d.Sources, r)
			}
		}
	}
	d.Runs = m.recentRuns(ctx, p.ID, 20)
	return d
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// freshness says whether a model is within its freshness.
func freshness(md Model, last *time.Time, now time.Time) string {
	switch {
	case md.Freshness == 0:
		return "unset"
	case last == nil:
		return "never"
	case now.Sub(*last) > md.Freshness:
		return "stale"
	}
	return "fresh"
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 1)
	if !ok {
		return
	}
	platform.JSON(w, 200, m.detail(r.Context(), p))
}
