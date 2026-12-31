package jobs

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/sections"
)

// groupDays is how far back groups look when from is not given.
const groupDays = 7

// JobGroup is the executions of one job on one target: the same kind and
// resource (or label, for work about no resource).
type JobGroup struct {
	// Key names the group; GET /api/jobs?group=<key> lists its executions.
	Key string `json:"key"`
	// Current says the job's last finished run failed and nobody resolved
	// it, whatever the filters.
	Current bool `json:"current"`
	// Runs, Failed and Unresolved count the executions that match.
	Runs       int       `json:"runs"`
	Failed     int       `json:"failed"`
	Unresolved int       `json:"unresolved"`
	FirstAt    time.Time `json:"firstAt"`
	LastAt     time.Time `json:"lastAt"`
	// FailedAt is when the newest matching failure ended.
	FailedAt *time.Time `json:"failedAt"`
	// Latest is the newest matching execution, without its output.
	Latest Job `json:"latest"`
}

// JobGroupPage is a page of groups, current failures first.
type JobGroupPage struct {
	Groups []JobGroup `json:"groups"`
	// Total is how many groups all pages hold: Failing of them fail now, and
	// Recovered had failures that are past.
	Total     int       `json:"total"`
	Failing   int       `json:"failing"`
	Recovered int       `json:"recovered"`
	Limit     int       `json:"limit"`
	Offset    int       `json:"offset"`
	From      time.Time `json:"from"`
}

const jobGroup = `md5(concat_ws(chr(31),kind,CASE WHEN resource<>'' THEN 'r'||resource ELSE 'l'||label END))`

// jobFilter holds the filters that history and groups share.
type jobFilter struct {
	states   []string
	from, to *time.Time
	resolved string
	// in is the kinds of the workspace asked for, those of every one when nil.
	in *sections.Match
}

// inWorkspace is the condition on a workspace's kinds and its parameters,
// numbered from first: always the same five, so queries do not change shape.
func (f jobFilter) inWorkspace(first int) string {
	return "(NOT $" + strconv.Itoa(first) + "::boolean OR " + sections.Match{}.SQL("kind", first+1) + ")"
}

func (f jobFilter) workspaceArgs() []any {
	if f.in == nil {
		return append([]any{false}, sections.JobsIn("").Args()...)
	}
	return append([]any{true}, f.in.Args()...)
}

func parseFilter(w http.ResponseWriter, r *http.Request) (jobFilter, bool) {
	f := jobFilter{states: []string{}}
	q := r.URL.Query()
	// state is one state or several, comma-separated.
	for _, s := range strings.Split(q.Get("state"), ",") {
		switch s {
		case "":
		case "pending", "running", "succeeded", "failed", "cancelled":
			f.states = append(f.states, s)
		default:
			platform.Error(w, 400, "Invalid execution state")
			return f, false
		}
	}
	for _, p := range []struct {
		name   string
		target **time.Time
	}{{"from", &f.from}, {"to", &f.to}} {
		if raw := q.Get(p.name); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				platform.Error(w, 400, "Dates are RFC 3339, such as 2026-10-11T00:00:00Z")
				return f, false
			}
			*p.target = &t
		}
	}
	f.resolved = q.Get("resolved")
	if f.resolved != "" && f.resolved != "true" && f.resolved != "false" {
		platform.Error(w, 400, "resolved is true or false")
		return f, false
	}
	if id := q.Get("workspace"); id != "" {
		if !pluginkit.ValidArea(id) {
			platform.Error(w, 400, "workspace must be a workspace's ID, such as infrastructure")
			return f, false
		}
		in := sections.JobsIn(id)
		f.in = &in
	}
	return f, true
}

// groups lists executions grouped by job and target: jobs that fail now,
// then those whose failures are past, then the rest, the newest first. The
// filters are history's; q finds labels and targets, not output.
func (m *Module) groups(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	f, ok := parseFilter(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page := JobGroupPage{Groups: []JobGroup{}, Limit: 50, From: time.Now().AddDate(0, 0, -groupDays)}
	if f.from != nil {
		page.From = *f.from
	}
	for _, p := range []struct {
		name     string
		to       *int
		low, top int
	}{{"limit", &page.Limit, 1, 200}, {"offset", &page.Offset, 0, 1_000_000}} {
		if v := q.Get(p.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < p.low || n > p.top {
				platform.Error(w, 400, p.name+" must be from "+strconv.Itoa(p.low)+" to "+strconv.Itoa(p.top))
				return
			}
			*p.to = n
		}
	}
	// Whether a job fails now is read from all its runs since from, so a
	// filter such as state=failed does not make every job look failing.
	grouped := `WITH g AS (SELECT key,count(*) FILTER(WHERE m) AS runs,count(*) FILTER(WHERE m AND state='failed') AS failed,
  count(*) FILTER(WHERE m AND state='failed' AND resolved_at IS NULL) AS unresolved,min(created_at) FILTER(WHERE m) AS first,max(created_at) FILTER(WHERE m) AS last,
  max(COALESCE(finished_at,created_at)) FILTER(WHERE m AND state='failed') AS failed_at,(array_agg(id ORDER BY sequence DESC) FILTER(WHERE m))[1] AS latest,max(sequence) FILTER(WHERE m) AS top,
  COALESCE((array_agg(state='failed' AND resolved_at IS NULL ORDER BY sequence DESC) FILTER(WHERE state IN ('succeeded','failed')))[1],false) AS current
 FROM (SELECT id,sequence,state,resolved_at,created_at,finished_at,` + jobGroup + ` AS key,
  ((cardinality($2::text[])=0 OR state=ANY($2)) AND ($3='' OR kind=$3) AND ($4='' OR resource=$4) AND ($5='-' OR tag=$5) AND ($6='' OR actor=$6)
   AND ($7='' OR ($7='true')=(resolved_at IS NOT NULL)) AND ($8::timestamptz IS NULL OR created_at<$8) AND ($9='' OR strpos(lower(label||' '||resource),lower($9))>0) AND ` + f.inWorkspace(11) + `) AS m
  FROM jobs WHERE created_at>=$1 AND kind<>ALL($10::text[])) j GROUP BY key HAVING bool_or(m)) `
	args := []any{page.From, f.states, q.Get("kind"), q.Get("resource"), tagFilter(q), q.Get("actor"), f.resolved, f.to, strings.TrimSpace(q.Get("q")), hiddenKinds(r.Context())}
	args = append(args, f.workspaceArgs()...)
	err := pgx.BeginTxFunc(r.Context(), m.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), grouped+`SELECT count(*),count(*) FILTER(WHERE current),count(*) FILTER(WHERE failed>0 AND NOT current) FROM g`, args...).
			Scan(&page.Total, &page.Failing, &page.Recovered); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), grouped+`SELECT key,current,runs,failed,unresolved,first,last,failed_at,latest::text FROM g
 ORDER BY current DESC,(failed>0) DESC,top DESC LIMIT $16 OFFSET $17`, append(args, page.Limit, page.Offset)...)
		if err != nil {
			return err
		}
		ids := []string{}
		if page.Groups, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (JobGroup, error) {
			var g JobGroup
			err := row.Scan(&g.Key, &g.Current, &g.Runs, &g.Failed, &g.Unresolved, &g.FirstAt, &g.LastAt, &g.FailedAt, &g.Latest.ID)
			ids = append(ids, g.Latest.ID)
			return g, err
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(r.Context(), `SELECT `+columns+` FROM jobs WHERE id=ANY($1::uuid[])`, ids); err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Job, error) { return scan(row) })
		if err != nil {
			return err
		}
		found := map[string]Job{}
		for _, j := range list {
			j.Workspace = sections.WorkspaceOfJob(j.Kind)
			found[j.ID] = j
		}
		for i := range page.Groups {
			page.Groups[i].Latest = found[page.Groups[i].Latest.ID]
		}
		return nil
	})
	if err != nil {
		platform.Error(w, 500, "Could not load executions")
		return
	}
	platform.JSON(w, 200, page)
}
