package pipelines

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/datatables"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Every publication of a table model is kept as a version: a copy of the
// table as published, with its row count and columns, in the model's
// schema as <table>__v<version>. The last five versions are kept; any of
// them can be queried and the model rolled back to it, which publishes the
// old rows as a new version.

// Snapshot is a version of a model's table.
type Snapshot struct {
	Model     string    `json:"model"`
	Version   int       `json:"version"`
	Table     string    `json:"table"`
	Rows      int64     `json:"rows"`
	Columns   []Column  `json:"columns"`
	Reason    string    `json:"reason"`
	RunID     *string   `json:"runId"`
	CreatedAt time.Time `json:"createdAt"`
}

// RollbackInput restores a model's table to an earlier version.
type RollbackInput struct {
	Model   string `json:"model"`
	Version int    `json:"version"`
}

func snapshotName(model string, version int) string {
	schema, table, _ := strings.Cut(model, ".")
	suffix := fmt.Sprintf("__v%d", version)
	if len(table)+len(suffix) > 63 {
		table = table[:63-len(suffix)]
	}
	return schema + "." + table + suffix
}

// pending is a snapshot copied in a transaction, recorded once it commits.
type pending struct {
	pipeline, model, name, reason string
	version                       int
	rows                          int64
	columns                       []Column
	run                           any
}

// snapshot copies a just-published table as its next version.
func (m *Module) snapshot(ctx context.Context, tx pgx.Tx, pipeline, model string, runID any, reason string) (pending, error) {
	var version int
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(max(version),0)+1 FROM pipeline_snapshots WHERE pipeline_id::text=$1 AND model=$2`, pipeline, model).Scan(&version); err != nil {
		return pending{}, err
	}
	name := snapshotName(model, version)
	if _, err := tx.Exec(ctx, `DROP TABLE IF EXISTS `+quoted(name)); err != nil {
		return pending{}, err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE `+quoted(name)+` AS SELECT * FROM `+quoted(model)); err != nil {
		return pending{}, err
	}
	var rows int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+quoted(name)).Scan(&rows); err != nil {
		return pending{}, err
	}
	cols, err := tableColumns(ctx, tx, quoted(name))
	if err != nil {
		return pending{}, err
	}
	if runID == "" {
		runID = nil
	}
	return pending{pipeline: pipeline, model: model, name: name, reason: reason, version: version, rows: rows, columns: cols, run: runID}, nil
}

// record stores a committed snapshot.
func (m *Module) record(ctx context.Context, s pending) {
	encoded, _ := json.Marshal(s.columns)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO pipeline_snapshots(pipeline_id,model,version,table_name,rows,columns,reason,run_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		s.pipeline, s.model, s.version, s.name, s.rows, encoded, s.reason, s.run)
}

// pruneSnapshots drops all but the last keepSnapshots versions.
func (m *Module) pruneSnapshots(ctx context.Context, conn *pgx.Conn, pipeline, model string) {
	rows, err := m.DB.Query(ctx, `SELECT version,table_name FROM pipeline_snapshots WHERE pipeline_id::text=$1 AND model=$2 ORDER BY version DESC OFFSET $3`, pipeline, model, keepSnapshots)
	if err != nil {
		return
	}
	type old struct {
		version int
		table   string
	}
	var list []old
	for rows.Next() {
		var o old
		if rows.Scan(&o.version, &o.table) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	for _, o := range list {
		if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS `+quoted(o.table)); err == nil {
			_, _ = m.DB.Exec(ctx, `DELETE FROM pipeline_snapshots WHERE pipeline_id::text=$1 AND model=$2 AND version=$3`, pipeline, model, o.version)
		}
	}
}

func (m *Module) snapshots(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 1)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT model,version,table_name,rows,columns,reason,run_id::text,created_at FROM pipeline_snapshots
 WHERE pipeline_id::text=$1 AND ($2='' OR model=$2) ORDER BY model,version DESC`, p.ID, r.URL.Query().Get("model"))
	if err != nil {
		platform.Error(w, 500, "Could not load the snapshots")
		return
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var s Snapshot
		var cols []byte
		if rows.Scan(&s.Model, &s.Version, &s.Table, &s.Rows, &cols, &s.Reason, &s.RunID, &s.CreatedAt) == nil {
			_ = json.Unmarshal(cols, &s.Columns)
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

// snapshotRows queries an earlier version of a model's table.
func (m *Module) snapshotRows(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 1)
	if !ok {
		return
	}
	q := r.URL.Query()
	version, _ := strconv.Atoi(q.Get("version"))
	var table string
	if err := m.DB.QueryRow(r.Context(), `SELECT table_name FROM pipeline_snapshots WHERE pipeline_id::text=$1 AND model=$2 AND version=$3`, p.ID, q.Get("model"), version).Scan(&table); err != nil {
		platform.Error(w, 404, "No such version")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	conn, _, err := m.Data.Connect(r.Context(), p.WorkspaceID, "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	out, err := datatables.Run(r.Context(), conn, fmt.Sprintf(`SELECT * FROM %s LIMIT %d`, quoted(table), limit), nil, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// rollback publishes an earlier version's rows as the model's table.
func (m *Module) rollback(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 3)
	if !ok {
		return
	}
	var in RollbackInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var table string
	if err := m.DB.QueryRow(ctx, `SELECT table_name FROM pipeline_snapshots WHERE pipeline_id::text=$1 AND model=$2 AND version=$3`, p.ID, in.Model, in.Version).Scan(&table); err != nil {
		platform.Error(w, 404, "No such version")
		return
	}
	conn, _, err := m.Data.Connect(ctx, p.WorkspaceID, "")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `DROP TABLE IF EXISTS `+quoted(in.Model)); err == nil {
		_, err = tx.Exec(ctx, `CREATE TABLE `+quoted(in.Model)+` AS SELECT * FROM `+quoted(table))
	}
	if err != nil {
		platform.Error(w, 400, "The rollback failed: "+err.Error())
		return
	}
	snap, err := m.snapshot(ctx, tx, p.ID, in.Model, "", fmt.Sprintf("rollback to version %d by %s", in.Version, workspaces.Caller(ctx).Username))
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "The rollback failed")
		return
	}
	m.record(ctx, snap)
	version, rows := snap.version, snap.rows
	_, _ = m.DB.Exec(ctx, `UPDATE pipeline_model_state SET last_rows=$3 WHERE pipeline_id::text=$1 AND model=$2`, p.ID, in.Model, rows)
	m.pruneSnapshots(ctx, conn, p.ID, in.Model)
	platform.Audit(m.DB, r, "pipeline.rollback", p.ID+"/"+in.Model, fmt.Sprintf("version %d", in.Version))
	platform.JSON(w, 200, map[string]any{"version": version, "rows": rows})
}
