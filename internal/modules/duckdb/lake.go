package duckdb

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Lake is a workspace's DuckLake: tables kept as Parquet files in its
// storage, with their catalog in its data tables database.
type Lake struct {
	Configured bool `json:"configured"`
	// Folder holds the files in the workspace's storage, and Schema the
	// catalog in the data tables database.
	Folder       string     `json:"folder"`
	Schema       string     `json:"schema"`
	ConfiguredBy string     `json:"configuredBy"`
	ConfiguredAt *time.Time `json:"configuredAt"`
	// Ready is false while the workspace has no storage or data tables.
	Ready  bool        `json:"ready"`
	Bytes  int64       `json:"bytes"`
	Tables []LakeTable `json:"tables"`
	Error  string      `json:"error,omitempty"`
}

// LakeTable is a table of the lake, as its catalog describes it.
type LakeTable struct {
	Name    string `json:"name"`
	Rows    int64  `json:"rows"`
	Files   int64  `json:"files"`
	Bytes   int64  `json:"bytes"`
	Columns int64  `json:"columns"`
	// Snapshot is the lake's snapshot that last changed the table's files.
	Snapshot int64 `json:"snapshot"`
}

// LakeInput chooses where the lake is kept.
type LakeInput struct {
	Folder string `json:"folder"`
	Schema string `json:"schema"`
}

var folderName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}(/[A-Za-z0-9][A-Za-z0-9_-]{0,63}){0,5}$`)

func (m *Module) config(ctx context.Context, workspace string) (Lake, error) {
	l := Lake{Folder: "lake", Schema: "wmi_lake", Tables: []LakeTable{}}
	err := m.DB.QueryRow(ctx, `SELECT folder,meta_schema,configured_by,configured_at FROM workspace_ducklake WHERE workspace_id::text=$1`, workspace).
		Scan(&l.Folder, &l.Schema, &l.ConfiguredBy, &l.ConfiguredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, errors.New("Could not load the workspace's DuckLake settings")
	}
	l.Configured = true
	return l, nil
}

// HasLake says whether a workspace keeps DuckLake tables.
func (m *Module) HasLake(ctx context.Context, workspace string) bool {
	l, err := m.config(ctx, workspace)
	return err == nil && l.Configured
}

func (m *Module) getLake(w http.ResponseWriter, r *http.Request) {
	if !m.caller(w, r, "viewer") {
		return
	}
	m.lake(w, r)
}

func (m *Module) lake(w http.ResponseWriter, r *http.Request) {
	ctx, ws := r.Context(), r.PathValue("id")
	l, err := m.config(ctx, ws)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	var data bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_datatables WHERE workspace_id::text=$1)`, ws).Scan(&data)
	l.Ready = data && m.HasStorage != nil && m.HasStorage(ctx, ws)
	if l.Configured && l.Ready {
		if err := m.readCatalog(ctx, ws, &l); err != nil {
			l.Error = err.Error()
		}
	}
	platform.JSON(w, 200, l)
}

// readCatalog reads the lake's tables from its catalog in the data tables
// database. A lake nothing was written to has no catalog yet.
func (m *Module) readCatalog(ctx context.Context, workspace string, l *Lake) error {
	conn, _, err := m.Data.Connect(ctx, workspace, "")
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	at := pgx.Identifier{l.Schema}.Sanitize()
	var exists bool
	if err = conn.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, at+".ducklake_table").Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := conn.Query(ctx, strings.ReplaceAll(`SELECT CASE WHEN s.schema_name='main' THEN t.table_name ELSE s.schema_name||'.'||t.table_name END,
 COALESCE((SELECT record_count FROM @.ducklake_table_stats x WHERE x.table_id=t.table_id),0),
 f.files,f.bytes,(SELECT count(*) FROM @.ducklake_column c WHERE c.table_id=t.table_id AND c.end_snapshot IS NULL AND c.parent_column IS NULL),
 GREATEST(t.begin_snapshot,f.latest)
 FROM @.ducklake_table t JOIN @.ducklake_schema s ON s.schema_id=t.schema_id AND s.end_snapshot IS NULL
 CROSS JOIN LATERAL (SELECT count(*) AS files,COALESCE(sum(d.file_size_bytes),0)::bigint AS bytes,COALESCE(max(d.begin_snapshot),0) AS latest
  FROM @.ducklake_data_file d WHERE d.table_id=t.table_id AND d.end_snapshot IS NULL) f
 WHERE t.end_snapshot IS NULL ORDER BY 1 LIMIT 1000`, "@", at))
	if err != nil {
		return errors.New("The lake's catalog cannot be read: " + err.Error())
	}
	defer rows.Close()
	for rows.Next() {
		var t LakeTable
		if err = rows.Scan(&t.Name, &t.Rows, &t.Files, &t.Bytes, &t.Columns, &t.Snapshot); err != nil {
			return err
		}
		l.Bytes += t.Bytes
		l.Tables = append(l.Tables, t)
	}
	return rows.Err()
}

func (m *Module) saveLake(w http.ResponseWriter, r *http.Request) {
	var in LakeInput
	if !m.caller(w, r, "admin") || !platform.Decode(w, r, &in) {
		return
	}
	ctx, ws := r.Context(), r.PathValue("id")
	in.Folder, in.Schema = strings.Trim(strings.TrimSpace(in.Folder), "/"), strings.TrimSpace(in.Schema)
	switch {
	case !folderName.MatchString(in.Folder):
		platform.Error(w, 400, "Name the folder with letters, digits, dashes and underscores, such as lake")
		return
	case !libraryName.MatchString(in.Schema):
		platform.Error(w, 400, "Name the catalog's schema with lower-case letters, digits and underscores, such as wmi_lake")
		return
	case m.HasStorage == nil || !m.HasStorage(ctx, ws):
		platform.Error(w, 409, "Choose the workspace's storage first; the lake keeps its files there")
		return
	}
	old, err := m.config(ctx, ws)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	conn, _, err := m.Data.Connect(ctx, ws, "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if _, err = conn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS `+pgx.Identifier{in.Schema}.Sanitize()); err != nil {
		platform.Error(w, 409, "The catalog's schema could not be created: "+err.Error())
		return
	}
	if old.Configured && old.Schema == in.Schema && old.Folder != in.Folder {
		// The catalog holds where its files are.
		probe := old
		if m.readCatalog(ctx, ws, &probe) != nil || len(probe.Tables) > 0 {
			platform.Error(w, 409, "This catalog has tables in the folder "+old.Folder+"; choose another schema to start a new lake")
			return
		}
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO workspace_ducklake(workspace_id,folder,meta_schema,configured_by) VALUES($1,$2,$3,$4)
 ON CONFLICT(workspace_id) DO UPDATE SET folder=$2,meta_schema=$3,configured_by=$4,configured_at=now()`, ws, in.Folder, in.Schema, workspaces.Caller(ctx).Username); err != nil {
		platform.Error(w, 500, "Could not save the DuckLake settings")
		return
	}
	platform.Audit(m.DB, r, "workspace.ducklake.set", ws, "success")
	m.lake(w, r)
}

func (m *Module) deleteLake(w http.ResponseWriter, r *http.Request) {
	if !m.caller(w, r, "admin") {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM workspace_ducklake WHERE workspace_id::text=$1`, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not turn off DuckLake tables")
		return
	}
	platform.Audit(m.DB, r, "workspace.ducklake.unset", r.PathValue("id"), "success")
	m.lake(w, r)
}
