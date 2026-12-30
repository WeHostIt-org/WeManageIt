package flows

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaExecutions links runs to their automatic retries and Error Flow
// runs, and records how each run started.
const schemaExecutions = `
ALTER TABLE flow_runs ADD COLUMN IF NOT EXISTS source text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS retry_of uuid, ADD COLUMN IF NOT EXISTS attempt integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS retry_job uuid, ADD COLUMN IF NOT EXISTS retry_at timestamptz,
 ADD COLUMN IF NOT EXISTS error_flow_job uuid, ADD COLUMN IF NOT EXISTS error_of uuid;
CREATE INDEX IF NOT EXISTS flow_runs_retry_of ON flow_runs(retry_of) WHERE retry_of IS NOT NULL;
`

// RunMatch is where a search matched a run: a node's output or error.
type RunMatch struct {
	Path    string `json:"path"`
	Node    string `json:"node"`
	Side    string `json:"side"`
	Snippet string `json:"snippet"`
}

// runState and runFinished are a run's state and end, from its first
// execution (j), its latest (cj) and its own record (fr).
const (
	runState    = `CASE WHEN fr.state<>'' THEN fr.state ELSE COALESCE(cj.state,j.state) END`
	runFinished = `CASE WHEN fr.state='waiting' THEN NULL WHEN fr.state='cancelled' THEN fr.updated_at ELSE COALESCE(cj.finished_at,j.finished_at) END`
	runColumns  = `j.id,` + runState + `,j.actor,fr.test,fr.version,fr.skipped,j.created_at,COALESCE(j.started_at,GREATEST(j.created_at,j.run_after)),` + runFinished + `,j.sequence,fr.source,
 COALESCE(fr.retry_of::text,''),fr.attempt,COALESCE(fr.retry_job::text,''),fr.retry_at,COALESCE(fr.error_flow_job::text,''),COALESCE(fr.error_of::text,''),COALESCE(rj.state,'')`
	runFrom = ` FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id LEFT JOIN jobs cj ON cj.id=fr.current_job LEFT JOIN jobs rj ON rj.id=fr.retry_job`
)

func (run *RunInfo) targets() []any {
	return []any{&run.JobID, &run.State, &run.Actor, &run.Test, &run.Version, &run.Skipped, &run.CreatedAt, &run.StartedAt, &run.FinishedAt, &run.Number, &run.Source,
		&run.RetryOf, &run.Attempt, &run.RetryJob, &run.RetryAt, &run.ErrorFlowJob, &run.ErrorOf, &run.RetryState}
}

// runStates are the run list's state filters.
var runStates = map[string][]string{
	"failed":  {"failed", "timed_out", "lost"},
	"running": {"pending", "running"},
	"waiting": {"waiting"},
}

// searchField is a field:value search's field: a JSON path of names.
var searchField = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\.[A-Za-z_][A-Za-z0-9_]*){0,7}:`)

// searching holds the users with a search running, one each.
var searching sync.Map

// runs lists a Flow's runs, newest first, 50 at a time: before is the
// number to list from. q searches the runs' node outputs and errors, as
// they were saved (masked), within the last 30 days or, with older, all.
func (m *Module) runs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	args := []any{r.PathValue("id")}
	where := []string{"fr.flow_id::text=$1"}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if s := q.Get("state"); s != "" {
		states, ok := runStates[s]
		if !ok {
			platform.Error(w, 400, "state is failed, running or waiting")
			return
		}
		where = append(where, runState+"=ANY("+arg(states)+")")
	}
	if b := q.Get("before"); b != "" {
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil {
			platform.Error(w, 400, "before is a run number")
			return
		}
		where = append(where, "j.sequence<"+arg(n))
	}
	text := strings.TrimSpace(q.Get("q"))
	match := ""
	if text != "" {
		if len([]rune(text)) < 3 || len(text) > 200 {
			platform.Error(w, 400, "Search for 3 to 200 characters")
			return
		}
		if q.Get("older") != "1" {
			where = append(where, "j.created_at>now()-interval '30 days'")
		}
		if f := searchField.FindString(text); f != "" {
			field, value := f[:len(f)-1], strings.TrimSpace(text[len(f):])
			var v any = value
			if json.Unmarshal([]byte(value), &v) != nil {
				v = value
			}
			vars, _ := json.Marshal(map[string]any{"v": v})
			// Items are [handle][item]{json}; the field is under json.
			path := "strict $[*][*].json." + field + " ? (@ == $v)"
			p, vs := arg(path), arg(string(vars))
			label := arg(field + " = ")
			match = `SELECT nr.path,nr.node_name,'output',` + label + `||left(jsonb_path_query_first(nr.output,` + p + `::jsonpath,` + vs + `::jsonb,true)::text,160)
 FROM flow_node_runs nr WHERE nr.job_id=fr.job_id AND jsonb_path_exists(nr.output,` + p + `::jsonpath,` + vs + `::jsonb,true) ORDER BY nr.started_at LIMIT 1`
		} else {
			like := arg("%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text) + "%")
			lower := arg(strings.ToLower(text))
			snippet := func(col string) string {
				return `substr(` + col + `,greatest(strpos(lower(` + col + `),` + lower + `)-60,1),160)`
			}
			match = `SELECT nr.path,nr.node_name,CASE WHEN nr.error ILIKE ` + like + ` THEN 'error' ELSE 'output' END,
 CASE WHEN nr.error ILIKE ` + like + ` THEN ` + snippet("nr.error") + ` ELSE ` + snippet("nr.output::text") + ` END
 FROM flow_node_runs nr WHERE nr.job_id=fr.job_id AND (nr.error ILIKE ` + like + ` OR nr.output::text ILIKE ` + like + `) ORDER BY nr.started_at LIMIT 1`
		}
	}
	sql := `SELECT ` + runColumns
	if match != "" {
		sql += `,mt.path,mt.node_name,mt.side,mt.snippet` + runFrom + ` JOIN LATERAL (` + match + `) mt(path,node_name,side,snippet) ON true`
	} else {
		sql += runFrom
	}
	sql += ` WHERE ` + strings.Join(where, " AND ") + ` ORDER BY j.sequence DESC LIMIT 50`
	ctx := r.Context()
	if match != "" {
		user := platform.CurrentUser(r).ID
		if _, busy := searching.LoadOrStore(user, true); busy {
			platform.Error(w, 429, "Wait for your last search to finish")
			return
		}
		defer searching.Delete(user)
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	rows, err := m.DB.Query(ctx, sql, args...)
	if err != nil {
		if ctx.Err() != nil {
			platform.Error(w, 504, "The search took too long; search for something more specific")
			return
		}
		platform.Error(w, 500, "Could not load runs")
		return
	}
	defer rows.Close()
	out := []RunInfo{}
	for rows.Next() {
		var run RunInfo
		targets := run.targets()
		var mt RunMatch
		if match != "" {
			targets = append(targets, &mt.Path, &mt.Node, &mt.Side, &mt.Snippet)
		}
		if err = rows.Scan(targets...); err != nil {
			platform.Error(w, 500, "Could not read runs")
			return
		}
		if match != "" {
			run.Match = &mt
		}
		out = append(out, run)
	}
	if rows.Err() != nil && ctx.Err() != nil {
		platform.Error(w, 504, "The search took too long; search for something more specific")
		return
	}
	platform.JSON(w, 200, out)
}

// failedNode is the top-level node a failed graph run failed at: the one
// whose record failed first.
func failedNode(store *graphStore) string {
	store.mu.Lock()
	defer store.mu.Unlock()
	var recs []*nodeRec
	for _, n := range store.recs {
		if n.State == "failed" {
			recs = append(recs, n)
		}
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].StartedAt.Before(recs[j].StartedAt) })
	if len(recs) == 0 {
		return ""
	}
	id := recs[0].Path
	if i := strings.IndexAny(id, "[>"); i >= 0 {
		id = id[:i]
	}
	return id
}

// maxRetryWait caps the wait before an automatic retry.
const maxRetryWait = 6 * time.Hour

// retryWait is how long a run's attempt-th retry waits: minutes, doubling.
func retryWait(minutes, attempt int) time.Duration {
	wait := time.Duration(minutes) * time.Minute
	for i := 1; i < attempt && wait < maxRetryWait; i++ {
		wait *= 2
	}
	return min(wait, maxRetryWait)
}

// afterFailure follows a graph run that failed for good: it queues the
// next automatic retry, or once there are none left, the Error Flow. It
// does each at most once per run, as the run's owner, who needs run access
// to the Flow (and to the Error Flow).
func (m *Module) afterFailure(ctx context.Context, p plan, run, failed string, cause error, out io.Writer) {
	if p.Test || p.Graph == nil {
		return
	}
	s := p.Graph.Settings
	if s.Retry == nil && (s.ErrorFlow == "" || p.Source == "errorFlow") {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	var actorID, actor, root string
	var number int64
	var attempt int
	var followed bool
	var started time.Time
	if tx.QueryRow(ctx, `SELECT j.actor_id::text,j.actor,COALESCE(fr.retry_of,fr.job_id)::text,fr.attempt,fr.retry_job IS NOT NULL OR fr.error_flow_job IS NOT NULL,j.sequence,j.created_at
 FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id WHERE fr.job_id::text=$1 FOR UPDATE OF fr`, run).Scan(&actorID, &actor, &root, &attempt, &followed, &number, &started) != nil || followed {
		return
	}
	owner := platform.User{ID: actorID, Username: actor}
	// A rejected or expired Approval is an answer, not a failure to retry.
	approval := false
	if n := p.Graph.node(failed); n != nil && n.Type == "core.approval" {
		approval = true
	}
	if rt := s.Retry; rt != nil && attempt < rt.Attempts && !approval {
		next := p
		next.RunID, next.Destination, next.Again, next.RestartOf, next.From = "", "", nil, "", ""
		next.Source, next.RetryOf, next.Attempt = "retry", root, attempt+1
		if rt.From != "start" && failed != "" {
			next.RestartOf, next.From = run, failed
		}
		at := time.Now().Add(retryWait(rt.Minutes, attempt+1))
		octx, u, err := m.runOwner(ctx, tx, actorID, p.FlowID, "")
		if err == nil {
			err = m.subFlowsAllowed(ctx, tx, ownRole(octx, u), p)
		}
		if err != nil {
			fmt.Fprintln(out, "Not retrying: "+err.Error()+".")
			m.blocked(ctx, owner, p.FlowID, run, "retry: "+err.Error())
			return
		}
		label := fmt.Sprintf("Flow: %s (retry %d of %d)", p.Name, attempt+1, rt.Attempts)
		j, err := m.Jobs.EnqueueTx(octx, tx, u, "flow.run", "flow-retry:"+run, label, next)
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE jobs SET run_after=$2 WHERE id::text=$1`, j.ID, at)
		}
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE flow_runs SET retry_job=$2,retry_at=$3 WHERE job_id::text=$1`, run, j.ID, at)
		}
		if err == nil {
			err = tx.Commit(ctx)
		}
		if err != nil {
			fmt.Fprintf(out, "Could not queue retry %d: %v\n", attempt+1, err)
			return
		}
		where := "the start"
		if next.From != "" {
			where = failed
		}
		fmt.Fprintf(out, "Retry %d of %d queued for %s, from %s.\n", attempt+1, rt.Attempts, at.UTC().Format(time.RFC3339), where)
		m.started(ctx, m.DB, owner, p.FlowID, j.ID, "retry")
		return
	}
	if s.ErrorFlow == "" || p.Source == "errorFlow" {
		return
	}
	f, err := m.load(ctx, "", s.ErrorFlow)
	if err != nil || f.WorkspaceID != p.WorkspaceID || f.ID == p.FlowID {
		fmt.Fprintln(out, "The Error Flow no longer exists in this workspace.")
		return
	}
	base := ""
	if m.Approvals != nil && m.Approvals.Base != nil {
		base = strings.TrimRight(m.Approvals.Base(ctx), "/")
	}
	nodeName := ""
	if n := p.Graph.node(failed); n != nil {
		nodeName = n.Name
	}
	execution := map[string]any{
		"id": run, "number": number, "url": base + "/#Executions?run=" + run, "state": "failed", "error": m.Jobs.MaskText(ctx, run, cause.Error()),
		"node": failed, "nodeName": nodeName, "attempt": attempt, "startedAt": started, "finishedAt": time.Now().UTC(),
	}
	if root != run {
		execution["retryOf"] = root
	}
	input := map[string]any{"execution": execution, "flow": map[string]any{"id": p.FlowID, "name": p.Name, "version": p.Version}}
	ep, err := m.planFlow(ctx, f, input, false)
	if err != nil {
		fmt.Fprintf(out, "Could not start the Error Flow %s: %v\n", f.Name, err)
		return
	}
	octx, u, err := m.runOwner(ctx, tx, actorID, f.ID, "")
	if err != nil {
		fmt.Fprintf(out, "Not starting the Error Flow %s: %v.\n", f.Name, err)
		m.blocked(ctx, owner, f.ID, run, "Error Flow: "+err.Error())
		return
	}
	// The Error Flow runs its current definition as the failed run's owner,
	// so it needs the same review as a scheduled start (H-4).
	if err = m.reviewedStart(octx, tx, u, f, ep, run, "Error Flow"); err != nil {
		fmt.Fprintf(out, "Not starting the Error Flow %s: %v.\n", f.Name, err)
		return
	}
	ep.Source, ep.ErrorOf = "errorFlow", run
	j, err := m.Jobs.EnqueueTx(octx, tx, u, "flow.run", "flow-error:"+run, "Flow: "+f.Name+" (Error Flow of "+p.Name+")", ep)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE flow_runs SET error_flow_job=$2 WHERE job_id::text=$1`, run, j.ID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fmt.Fprintf(out, "Could not start the Error Flow %s: %v\n", f.Name, err)
		return
	}
	fmt.Fprintf(out, "Started the Error Flow %s.\n", f.Name)
	m.started(ctx, m.DB, owner, f.ID, j.ID, "errorFlow")
}

// checkErrorFlow checks a graph Flow's Error Flow on save: another Flow
// of the same workspace.
func (m *Module) checkErrorFlow(ctx context.Context, workspace, id string, g *Graph) error {
	if g == nil || g.Settings.ErrorFlow == "" {
		return nil
	}
	var ws string
	err := m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM flows WHERE id::text=$1`, g.Settings.ErrorFlow).Scan(&ws)
	if err == pgx.ErrNoRows || (err == nil && ws != workspace) {
		return fmt.Errorf("Choose an Error Flow from this workspace")
	}
	if err != nil {
		return err
	}
	if g.Settings.ErrorFlow == id {
		return fmt.Errorf("A Flow cannot be its own Error Flow")
	}
	return nil
}

// cancelRetry cancels the automatic retry a failed run is waiting for,
// and with it any later ones.
func (m *Module) cancelRetry(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	job := r.PathValue("job")
	var retry string
	if m.DB.QueryRow(r.Context(), `SELECT rj.id::text FROM flow_runs fr JOIN jobs rj ON rj.id=fr.retry_job WHERE fr.job_id::text=$1 AND rj.state='pending'`, job).Scan(&retry) != nil {
		platform.Error(w, 409, "This run is not waiting for a retry")
		return
	}
	if _, err := m.Jobs.Cancel(r.Context(), platform.CurrentUser(r), retry); err != nil {
		platform.Error(w, 409, "The retry has already started; cancel that run instead")
		return
	}
	platform.Audit(m.DB, r, "flow.run.retry.cancel", job, "success")
	run, err := m.Run(r.Context(), job)
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	platform.JSON(w, 200, run)
}
