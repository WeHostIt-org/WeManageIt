package pipelines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// keepSnapshots is how many versions of each table are kept.
const keepSnapshots = 5

// RunInput chooses what a run materializes: every model, or Models and,
// with Downstream, everything that depends on them; Partitions for
// partitioned models (YYYY-MM-DD for days, YYYY-MM for months, or key
// values).
type RunInput struct {
	Models     []string `json:"models"`
	Downstream bool     `json:"downstream"`
	Partitions []string `json:"partitions"`
}

// BackfillInput rebuilds a time-partitioned model's partitions from From
// to To (inclusive), with its downstream models.
type BackfillInput struct {
	Model string `json:"model"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// Run is a pipeline run.
type Run struct {
	ID         string     `json:"id"`
	JobID      *string    `json:"jobId"`
	Reason     string     `json:"reason"`
	Models     []string   `json:"models"`
	Partitions []string   `json:"partitions"`
	State      string     `json:"state"`
	Error      string     `json:"error"`
	Actor      string     `json:"actor"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Steps      []ModelRun `json:"steps,omitempty"`
	Queued     *jobs.Job  `json:"job,omitempty"`
}

// ModelRun is one model's (and partition's) materialization in a run.
type ModelRun struct {
	Model      string       `json:"model"`
	Partition  string       `json:"partition"`
	State      string       `json:"state"`
	Rows       *int64       `json:"rows"`
	Tests      []TestResult `json:"tests"`
	Columns    []Column     `json:"columns"`
	Error      string       `json:"error"`
	StartedAt  time.Time    `json:"startedAt"`
	FinishedAt *time.Time   `json:"finishedAt"`
}

// TestResult is a data test's outcome; Failing counts offending rows.
type TestResult struct {
	Test    Test  `json:"test"`
	Passed  bool  `json:"passed"`
	Failing int64 `json:"failing"`
}

type payload struct {
	PipelineID string   `json:"pipelineId"`
	RunID      string   `json:"runId"`
	Models     []string `json:"models"`
	Partitions []string `json:"partitions"`
}

func (m *Module) recentRuns(ctx context.Context, pipeline string, limit int) []Run {
	out := []Run{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,job_id::text,reason,models,partitions,state,error,actor,created_at,finished_at FROM pipeline_runs
 WHERE pipeline_id::text=$1 ORDER BY created_at DESC LIMIT $2`, pipeline, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r Run
		if rows.Scan(&r.ID, &r.JobID, &r.Reason, &r.Models, &r.Partitions, &r.State, &r.Error, &r.Actor, &r.CreatedAt, &r.FinishedAt) == nil {
			out = append(out, r)
		}
	}
	return out
}

func (m *Module) runDetail(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 1)
	if !ok {
		return
	}
	var run Run
	err := m.DB.QueryRow(r.Context(), `SELECT id::text,job_id::text,reason,models,partitions,state,error,actor,created_at,finished_at FROM pipeline_runs
 WHERE id::text=$1 AND pipeline_id::text=$2`, r.PathValue("run"), p.ID).
		Scan(&run.ID, &run.JobID, &run.Reason, &run.Models, &run.Partitions, &run.State, &run.Error, &run.Actor, &run.CreatedAt, &run.FinishedAt)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	run.Steps = []ModelRun{}
	rows, err := m.DB.Query(r.Context(), `SELECT model,partition,state,rows,tests,columns,error,started_at,finished_at FROM pipeline_model_runs WHERE run_id::text=$1 ORDER BY started_at,model`, run.ID)
	if err == nil {
		for rows.Next() {
			var s ModelRun
			var tests, cols []byte
			if rows.Scan(&s.Model, &s.Partition, &s.State, &s.Rows, &tests, &cols, &s.Error, &s.StartedAt, &s.FinishedAt) == nil {
				_ = json.Unmarshal(tests, &s.Tests)
				_ = json.Unmarshal(cols, &s.Columns)
				run.Steps = append(run.Steps, s)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, run)
}

// queue records and queues a run as u. People who are not instance
// administrators run through their workspace role, as a delegation the
// worker checks again when the run starts.
func (m *Module) queue(ctx context.Context, p Pipeline, u platform.User, reason string, models, partitions []string) (Run, jobs.Job, error) {
	runner := u
	if u.Role != "admin" {
		role := workspaces.Role(ctx, m.DB, p.WorkspaceID, u)
		if role != "admin" && role != "developer" && role != "operator" {
			return Run{}, jobs.Job{}, errors.New("You may not run this pipeline")
		}
		grant := "workspace:" + p.WorkspaceID + ":developer"
		if role == "operator" {
			// Operators run items they may run; the grant names the item.
			grant = "pipeline:" + p.ID + ":execute"
		}
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: grant, Role: u.Role})
		runner.Role = "admin"
	}
	run := Run{ID: platform.ID(), Reason: reason, Models: models, Partitions: partitions, State: "pending", Actor: u.Username}
	if run.Models == nil {
		run.Models = []string{}
	}
	if run.Partitions == nil {
		run.Partitions = []string{}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return run, jobs.Job{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO pipeline_runs(id,pipeline_id,reason,models,partitions,actor) VALUES($1,$2,$3,$4,$5,$6)`,
		run.ID, p.ID, reason, run.Models, run.Partitions, u.Username); err != nil {
		return run, jobs.Job{}, err
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, runner, "pipeline.run", "pipeline:"+p.ID, "Pipeline: "+p.Name, payload{PipelineID: p.ID, RunID: run.ID, Models: run.Models, Partitions: run.Partitions})
	if err != nil {
		return run, j, err
	}
	if _, err = tx.Exec(ctx, `UPDATE pipeline_runs SET job_id=$2 WHERE id=$1`, run.ID, j.ID); err != nil {
		return run, j, err
	}
	run.JobID = &j.ID
	return run, j, tx.Commit(ctx)
}

func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 2)
	if !ok {
		return
	}
	var in RunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	models, _, err := m.models(ctx, p, m.schemaOf(ctx, p.WorkspaceID))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	selected, err := selection(models, in.Models, in.Downstream)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for _, part := range in.Partitions {
		if len(part) > 100 || strings.ContainsAny(part, "\x00") {
			platform.Error(w, 400, "Partitions are up to 100 characters")
			return
		}
	}
	reason := "Run by " + workspaces.Caller(ctx).Username
	run, j, err := m.queue(ctx, p, workspaces.Caller(ctx), reason, selected, in.Partitions)
	if errors.Is(err, jobs.ErrBusy) {
		platform.Error(w, 409, "This pipeline is already running or queued")
		return
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pipeline.run", p.ID, "pending")
	run.Queued = &j
	platform.JSON(w, 202, run)
}

// selection resolves the models a run builds, in dependency order.
func selection(models []Model, chosen []string, downstream bool) ([]string, error) {
	all := []string{}
	for _, md := range models {
		all = append(all, md.Name)
	}
	if len(chosen) == 0 {
		return all, nil
	}
	for _, c := range chosen {
		if !slices.Contains(all, c) {
			return nil, fmt.Errorf("The pipeline has no model %s", c)
		}
	}
	if downstream {
		chosen = Downstream(models, chosen)
	}
	out := []string{}
	for _, n := range all {
		if slices.Contains(chosen, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// partitionsBetween lists a time grain's partitions from from to to.
func partitionsBetween(grain, from, to string) ([]string, error) {
	layout := "2006-01-02"
	if grain == "month" {
		layout = "2006-01"
	}
	start, err1 := time.Parse(layout, from)
	end, err2 := time.Parse(layout, to)
	if err1 != nil || err2 != nil || end.Before(start) {
		return nil, fmt.Errorf("Give the range as %s to %s, start first", layout, layout)
	}
	var out []string
	for t := start; !t.After(end); {
		out = append(out, t.Format(layout))
		if len(out) > 366 {
			return nil, errors.New("Backfill at most 366 partitions at once")
		}
		if grain == "month" {
			t = t.AddDate(0, 1, 0)
		} else {
			t = t.AddDate(0, 0, 1)
		}
	}
	return out, nil
}

func (m *Module) backfill(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, 2)
	if !ok {
		return
	}
	var in BackfillInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	models, _, err := m.models(ctx, p, m.schemaOf(ctx, p.WorkspaceID))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	i := slices.IndexFunc(models, func(md Model) bool { return md.Name == in.Model })
	if i < 0 || models[i].Partition == nil || models[i].Partition.Grain == "key" {
		platform.Error(w, 400, "Backfill a model partitioned by day or month")
		return
	}
	parts, err := partitionsBetween(models[i].Partition.Grain, in.From, in.To)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	selected, _ := selection(models, []string{in.Model}, true)
	run, j, err := m.queue(ctx, p, workspaces.Caller(ctx), fmt.Sprintf("Backfill of %s, %s to %s", in.Model, in.From, in.To), selected, parts)
	if errors.Is(err, jobs.ErrBusy) {
		platform.Error(w, 409, "This pipeline is already running or queued")
		return
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pipeline.backfill", p.ID, "pending")
	run.Queued = &j
	platform.JSON(w, 202, run)
}

// bounds turns a partition into the parameters its SQL filters by.
func bounds(part *Partition, value string) ([]any, string, error) {
	switch part.Grain {
	case "key":
		return []any{value}, "", nil
	case "day":
		t, err := time.Parse("2006-01-02", value)
		if err != nil {
			return nil, "", fmt.Errorf("Day partitions are YYYY-MM-DD, not %q", value)
		}
		return []any{t.Format("2006-01-02"), t.AddDate(0, 0, 1).Format("2006-01-02")}, "", nil
	case "month":
		t, err := time.Parse("2006-01", value)
		if err != nil {
			return nil, "", fmt.Errorf("Month partitions are YYYY-MM, not %q", value)
		}
		return []any{t.Format("2006-01-02"), t.AddDate(0, 1, 0).Format("2006-01-02")}, "", nil
	}
	return nil, "", errors.New("unknown partition grain")
}

// substitute replaces partition placeholders with parameters.
func substitute(sql string) string {
	return strings.NewReplacer("{{partition_start}}", "$1", "{{partition_end}}", "$2", "{{partition}}", "$1").Replace(sql)
}

func quoted(name string) string {
	schema, table, _ := strings.Cut(name, ".")
	return pgx.Identifier{schema, table}.Sanitize()
}

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in payload
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("Invalid pipeline run")
	}
	job := jobs.Current(ctx)
	finish := func(state string, err error) error {
		message := ""
		if err != nil {
			message = err.Error()
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pipeline_runs SET state=$2,error=$3,finished_at=now() WHERE id::text=$1`, in.RunID, state, message)
		return err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE pipeline_runs SET state='running' WHERE id::text=$1`, in.RunID)
	p, err := scan(m.DB.QueryRow(ctx, `SELECT `+pipelineColumns+from+`WHERE p.id::text=$1`, in.PipelineID))
	if err != nil {
		return finish("failed", errors.New("The pipeline was deleted"))
	}
	schema := m.schemaOf(ctx, p.WorkspaceID)
	models, _, err := m.models(ctx, p, schema)
	if err != nil {
		return finish("failed", err)
	}
	conn, _, err := m.Data.Connect(ctx, p.WorkspaceID, job)
	if err != nil {
		return finish("failed", err)
	}
	defer conn.Close(context.Background())
	failed := []string{}
	ran := 0
	for _, md := range models {
		if len(in.Models) > 0 && !slices.Contains(in.Models, md.Name) {
			continue
		}
		// A model whose upstream failed does not run on stale inputs.
		if blocked := slices.IndexFunc(md.Upstream, func(u string) bool { return slices.Contains(failed, u) }); blocked >= 0 {
			fmt.Fprintf(out, "%s: skipped, %s failed\n", md.Name, md.Upstream[blocked])
			m.recordStep(ctx, in.RunID, ModelRun{Model: md.Name, State: "skipped", Error: md.Upstream[blocked] + " failed", Tests: []TestResult{}, Columns: []Column{}})
			failed = append(failed, md.Name)
			continue
		}
		parts := []string{""}
		if md.Partition != nil {
			parts = in.Partitions
			if len(parts) == 0 {
				switch md.Partition.Grain {
				case "day":
					parts = []string{m.Now().UTC().Format("2006-01-02")}
				case "month":
					parts = []string{m.Now().UTC().Format("2006-01")}
				default:
					fmt.Fprintf(out, "%s: skipped, choose the key partitions to build\n", md.Name)
					m.recordStep(ctx, in.RunID, ModelRun{Model: md.Name, State: "skipped", Error: "no partitions chosen", Tests: []TestResult{}, Columns: []Column{}})
					continue
				}
			}
		}
		for _, part := range parts {
			ran++
			step := m.materialize(ctx, conn, p, md, part, in.RunID, out)
			m.recordStep(ctx, in.RunID, step)
			if step.State != "succeeded" {
				failed = append(failed, md.Name)
				break
			}
		}
	}
	if len(failed) > 0 {
		return finish("failed", fmt.Errorf("%d model(s) failed or were skipped: %s", len(failed), strings.Join(failed, ", ")))
	}
	fmt.Fprintf(out, "Pipeline run finished: %d materialization(s).\n", ran)
	return finish("succeeded", nil)
}

func (m *Module) recordStep(ctx context.Context, run string, s ModelRun) {
	tests, _ := json.Marshal(s.Tests)
	cols, _ := json.Marshal(s.Columns)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO pipeline_model_runs(run_id,model,partition,state,rows,tests,columns,error,started_at,finished_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,COALESCE($9,now()),now()) ON CONFLICT(run_id,model,partition) DO UPDATE SET state=$4,rows=$5,tests=$6,columns=$7,error=$8,finished_at=now()`,
		run, s.Model, s.Partition, s.State, s.Rows, tests, cols, s.Error, nullTime(s.StartedAt))
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// tableColumns reads a relation's columns.
func tableColumns(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, relation string) ([]Column, error) {
	rows, err := q.Query(ctx, `SELECT a.attname,format_type(a.atttypid,a.atttypmod) FROM pg_attribute a WHERE a.attrelid=to_regclass($1) AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum`, relation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Column{}
	for rows.Next() {
		var c Column
		if err := rows.Scan(&c.Name, &c.Type); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// typeMatches compares a contract type with PostgreSQL's name for it.
func typeMatches(contract, actual string) bool {
	actual = strings.ToLower(actual)
	aliases := map[string][]string{
		"timestamptz": {"timestamp with time zone"}, "timestamp": {"timestamp without time zone"}, "varchar": {"character varying"},
		"integer": {"integer"}, "bigint": {"bigint"}, "numeric": {"numeric"}, "real": {"real"}, "boolean": {"boolean"}, "text": {"text"},
	}
	if contract == actual || strings.HasPrefix(actual, contract+"(") {
		return true
	}
	for _, a := range aliases[contract] {
		if actual == a || strings.HasPrefix(actual, a+"(") {
			return true
		}
	}
	return false
}

// materialize builds one model (or one partition of it): stage, check,
// test, then publish with a snapshot, in one transaction.
func (m *Module) materialize(ctx context.Context, conn *pgx.Conn, p Pipeline, md Model, part string, runID string, out io.Writer) ModelRun {
	step := ModelRun{Model: md.Name, Partition: part, State: "failed", StartedAt: m.Now(), Tests: []TestResult{}, Columns: []Column{}}
	label := md.Name
	if part != "" {
		label += " [" + part + "]"
	}
	fail := func(err error) ModelRun {
		step.Error = err.Error()
		fmt.Fprintf(out, "%s: failed: %s\n", label, err)
		return step
	}
	// Consumer contracts: the columns this model needs upstream.
	for _, req := range md.Requires {
		if md.Engine == "duckdb" && strings.HasPrefix(req.Table, lakeSchema+".") {
			// The model's script checks these.
			continue
		}
		have, err := tableColumns(ctx, conn, quoted(req.Table))
		if err != nil {
			return fail(err)
		}
		for _, c := range req.Columns {
			if !slices.ContainsFunc(have, func(h Column) bool { return h.Name == c }) {
				return fail(fmt.Errorf("%s has no column %s that this model requires", req.Table, c))
			}
		}
	}
	params := []any{}
	if md.Partition != nil {
		var err error
		if params, _, err = bounds(md.Partition, part); err != nil {
			return fail(err)
		}
	}
	sql := substitute(md.SQL)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if md.Lake {
		return m.materializeLake(ctx, p, md, part, params, step, label, out)
	}
	stagedParams := params
	if md.Engine == "duckdb" {
		staging, err := m.stageDuckDB(ctx, conn, p, md, params, runID, out)
		if staging != "" {
			defer func() {
				_, _ = conn.Exec(context.WithoutCancel(ctx), `DROP TABLE IF EXISTS `+staging)
			}()
		}
		if err != nil {
			return fail(err)
		}
		sql, stagedParams = `SELECT * FROM `+staging, nil
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback(context.Background())
	// Each statement may take up to the run's timeout, not the console's.
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout = '30min'`); err != nil {
		return fail(err)
	}
	if _, err = tx.Exec(ctx, `CREATE TEMP TABLE wmi_stage ON COMMIT DROP AS `+sql, stagedParams...); err != nil {
		return fail(fmt.Errorf("the model's SQL failed: %w", err))
	}
	cols, err := tableColumns(ctx, tx, "pg_temp.wmi_stage")
	if err != nil {
		return fail(err)
	}
	step.Columns = cols
	// The model's own contract.
	for _, c := range md.Contract {
		i := slices.IndexFunc(cols, func(h Column) bool { return h.Name == c.Name })
		if i < 0 {
			return fail(fmt.Errorf("the contract names %s, which the SQL does not return", c.Name))
		}
		if !typeMatches(c.Type, cols[i].Type) {
			return fail(fmt.Errorf("the contract says %s is %s, the SQL returns %s", c.Name, c.Type, cols[i].Type))
		}
	}
	for _, k := range append(append([]string{}, md.Key...), partitionColumn(md)...) {
		if !slices.ContainsFunc(cols, func(h Column) bool { return h.Name == k }) {
			return fail(fmt.Errorf("the SQL returns no column %s", k))
		}
	}
	// Data tests, on what would be published.
	allPassed := true
	for _, t := range md.Tests {
		failing, err := runTest(ctx, tx, t)
		if err != nil {
			return fail(fmt.Errorf("test %s %s: %w", t.Kind, strings.Join(t.Columns, ","), err))
		}
		step.Tests = append(step.Tests, TestResult{Test: t, Passed: failing == 0, Failing: failing})
		if failing > 0 {
			allPassed = false
			fmt.Fprintf(out, "%s: test %s(%s) failed for %d row(s)\n", label, t.Kind, strings.Join(t.Columns, ","), failing)
		}
	}
	if !allPassed {
		// Nothing is published: the previous version stays (WMI-0895).
		step.Error = "data tests failed; the previous version is kept"
		fmt.Fprintf(out, "%s: not published, the previous version is kept\n", label)
		return step
	}
	target := quoted(md.Name)
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, target).Scan(&exists); err != nil {
		return fail(err)
	}
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = pgx.Identifier{c.Name}.Sanitize()
	}
	list := strings.Join(names, ", ")
	keyList := quoteAll(md.Key)
	switch md.Materialize {
	case "view":
		_, err = tx.Exec(ctx, `CREATE OR REPLACE VIEW `+target+` AS `+sql, params...)
	case "table":
		if md.Partition == nil {
			if exists {
				_, err = tx.Exec(ctx, `DROP TABLE `+target)
			}
			if err == nil {
				_, err = tx.Exec(ctx, `CREATE TABLE `+target+` AS SELECT * FROM wmi_stage`)
			}
			break
		}
		fallthrough
	case "append":
		if !exists {
			_, err = tx.Exec(ctx, `CREATE TABLE `+target+` AS SELECT * FROM wmi_stage WITH NO DATA`)
		}
		if err == nil && md.Partition != nil && md.Materialize == "table" {
			col := pgx.Identifier{md.Partition.Column}.Sanitize()
			if md.Partition.Grain == "key" {
				_, err = tx.Exec(ctx, `DELETE FROM `+target+` WHERE `+col+`::text=$1`, params[0])
			} else {
				_, err = tx.Exec(ctx, `DELETE FROM `+target+` WHERE `+col+` >= $1::date AND `+col+` < $2::date`, params...)
			}
		}
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO `+target+` (`+list+`) SELECT `+list+` FROM wmi_stage`)
		}
	case "merge":
		if !exists {
			_, err = tx.Exec(ctx, `CREATE TABLE `+target+` AS SELECT * FROM wmi_stage`)
		}
		// The key's index, which a rollback or a copy may not have.
		if err == nil {
			_, err = tx.Exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS `+pgx.Identifier{keyIndex(md.Name)}.Sanitize()+` ON `+target+` (`+keyList+`)`)
		}
		if err != nil || !exists {
			break
		}
		sets := []string{}
		for _, c := range cols {
			if !slices.Contains(md.Key, c.Name) {
				q := pgx.Identifier{c.Name}.Sanitize()
				sets = append(sets, q+"=EXCLUDED."+q)
			}
		}
		action := "DO NOTHING"
		if len(sets) > 0 {
			action = "DO UPDATE SET " + strings.Join(sets, ", ")
		}
		_, err = tx.Exec(ctx, `INSERT INTO `+target+` (`+list+`) SELECT `+list+` FROM wmi_stage ON CONFLICT (`+keyList+`) `+action)
	case "scd2":
		err = scd2(ctx, tx, target, cols, md.Key, exists)
	}
	if err != nil {
		return fail(fmt.Errorf("publishing failed: %w", err))
	}
	// Rows of the table, or of the partition just built.
	var rows int64
	count := `SELECT count(*) FROM ` + target
	if md.Partition != nil && md.Materialize == "table" {
		col := pgx.Identifier{md.Partition.Column}.Sanitize()
		if md.Partition.Grain == "key" {
			err = tx.QueryRow(ctx, count+` WHERE `+col+`::text=$1`, params[0]).Scan(&rows)
		} else {
			err = tx.QueryRow(ctx, count+` WHERE `+col+` >= $1::date AND `+col+` < $2::date`, params...).Scan(&rows)
		}
	} else {
		err = tx.QueryRow(ctx, count).Scan(&rows)
	}
	if err != nil {
		return fail(err)
	}
	version := 0
	var snap pending
	if md.Materialize != "view" {
		if snap, err = m.snapshot(ctx, tx, p.ID, md.Name, runID, label); err != nil {
			return fail(fmt.Errorf("the snapshot failed: %w", err))
		}
		version = snap.version
	}
	if err = tx.Commit(ctx); err != nil {
		return fail(err)
	}
	if version > 0 {
		m.record(ctx, snap)
	}
	m.built(ctx, p, md, part, rows, &step)
	if version > 0 {
		fmt.Fprintf(out, "%s: %s, %d row(s), version %d\n", label, md.Materialize, rows, version)
	} else {
		fmt.Fprintf(out, "%s: %s, %d row(s)\n", label, md.Materialize, rows)
	}
	m.pruneSnapshots(ctx, conn, p.ID, md.Name)
	return step
}

// built records a model's (or a partition's) successful build.
func (m *Module) built(ctx context.Context, p Pipeline, md Model, part string, rows int64, step *ModelRun) {
	step.State, step.Rows = "succeeded", &rows
	colsJSON, _ := json.Marshal(step.Columns)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO pipeline_model_state(pipeline_id,model,last_success,last_rows,columns) VALUES($1,$2,now(),$3,$4)
 ON CONFLICT(pipeline_id,model) DO UPDATE SET last_success=now(),last_rows=$3,columns=$4`, p.ID, md.Name, rows, colsJSON)
	if part != "" {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO pipeline_partitions(pipeline_id,model,partition,rows) VALUES($1,$2,$3,$4)
 ON CONFLICT(pipeline_id,model,partition) DO UPDATE SET rows=$4,materialized_at=now()`, p.ID, md.Name, part, rows)
	}
}

// keyIndex names a merge model's key index.
func keyIndex(model string) string {
	_, table, _ := strings.Cut(model, ".")
	if len(table) > 55 {
		table = table[:55]
	}
	return table + "__wmi_key"
}

func partitionColumn(md Model) []string {
	if md.Partition == nil {
		return nil
	}
	return []string{md.Partition.Column}
}

func quoteAll(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = pgx.Identifier{n}.Sanitize()
	}
	return strings.Join(q, ", ")
}

// runTest counts the staged rows that break a data test.
func runTest(ctx context.Context, tx pgx.Tx, t Test) (int64, error) {
	var sql string
	var args []any
	cols := quoteAll(t.Columns)
	switch t.Kind {
	case "unique":
		sql = `SELECT count(*) FROM (SELECT ` + cols + ` FROM wmi_stage GROUP BY ` + cols + ` HAVING count(*) > 1) d`
	case "not_null":
		parts := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			parts[i] = pgx.Identifier{c}.Sanitize() + " IS NULL"
		}
		sql = `SELECT count(*) FROM wmi_stage WHERE ` + strings.Join(parts, " OR ")
	case "accepted_values":
		sql = `SELECT count(*) FROM wmi_stage WHERE ` + cols + ` IS NOT NULL AND NOT (` + cols + `::text = ANY($1))`
		args = []any{t.Values}
	case "relationship":
		parts := strings.Split(t.Ref, ".")
		ref := pgx.Identifier{parts[0], parts[1]}.Sanitize()
		col := pgx.Identifier{parts[2]}.Sanitize()
		sql = `SELECT count(*) FROM wmi_stage s WHERE s.` + cols + ` IS NOT NULL AND NOT EXISTS (SELECT 1 FROM ` + ref + ` r WHERE r.` + col + ` = s.` + cols + `)`
	default:
		return 0, errors.New("unknown test")
	}
	var n int64
	err := tx.QueryRow(ctx, sql, args...).Scan(&n)
	return n, err
}

// scd2 keeps every version of each key's row: changed and removed rows are
// closed (valid_to, is_current false) and new versions inserted.
func scd2(ctx context.Context, tx pgx.Tx, target string, cols []Column, key []string, exists bool) error {
	if !exists {
		_, err := tx.Exec(ctx, `CREATE TABLE `+target+` AS SELECT s.*, now() AS valid_from, NULL::timestamptz AS valid_to, true AS is_current FROM wmi_stage s`)
		return err
	}
	var match, changed []string
	for _, k := range key {
		q := pgx.Identifier{k}.Sanitize()
		match = append(match, "s."+q+" = t."+q)
	}
	names := []string{}
	for _, c := range cols {
		q := pgx.Identifier{c.Name}.Sanitize()
		names = append(names, q)
		if !slices.Contains(key, c.Name) {
			changed = append(changed, "s."+q+" IS DISTINCT FROM t."+q)
		}
	}
	on := strings.Join(match, " AND ")
	differs := "false"
	if len(changed) > 0 {
		differs = strings.Join(changed, " OR ")
	}
	_, err := tx.Exec(ctx, `UPDATE `+target+` t SET valid_to = now(), is_current = false WHERE t.is_current AND (
 NOT EXISTS (SELECT 1 FROM wmi_stage s WHERE `+on+`) OR EXISTS (SELECT 1 FROM wmi_stage s WHERE `+on+` AND (`+differs+`)))`)
	if err != nil {
		return err
	}
	list := strings.Join(names, ", ")
	sel := make([]string, len(names))
	for i, n := range names {
		sel[i] = "s." + n
	}
	_, err = tx.Exec(ctx, `INSERT INTO `+target+` (`+list+`, valid_from, valid_to, is_current) SELECT `+strings.Join(sel, ", ")+`, now(), NULL, true FROM wmi_stage s
 WHERE NOT EXISTS (SELECT 1 FROM `+target+` t WHERE t.is_current AND `+on+`)`)
	return err
}
