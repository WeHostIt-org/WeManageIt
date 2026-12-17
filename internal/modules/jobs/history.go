package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/secretscan"
)

// maxSearched bounds how many executions a content search decrypts.
const maxSearched = 2000

// history lists executions, newest first, with filters: state (one or
// several, comma-separated), kind,
// resource (a runnable such as action:<id>), tag, actor, resolved, a
// date range (from, to: RFC 3339) and a content search (q) over labels
// and decrypted output.
func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	// state is one state or several, comma-separated.
	states := []string{}
	for _, s := range strings.Split(q.Get("state"), ",") {
		switch s {
		case "":
		case "pending", "running", "succeeded", "failed", "cancelled":
			states = append(states, s)
		default:
			platform.Error(w, 400, "Invalid execution state")
			return
		}
	}
	before := int64(0)
	if raw := q.Get("before"); raw != "" {
		var err error
		if before, err = strconv.ParseInt(raw, 10, 64); err != nil || before < 1 {
			platform.Error(w, 400, "Invalid page cursor")
			return
		}
	}
	var from, to *time.Time
	for _, p := range []struct {
		name   string
		target **time.Time
	}{{"from", &from}, {"to", &to}} {
		if raw := q.Get(p.name); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				platform.Error(w, 400, "Dates are RFC 3339, such as 2026-10-11T00:00:00Z")
				return
			}
			*p.target = &t
		}
	}
	resolved := q.Get("resolved")
	if resolved != "" && resolved != "true" && resolved != "false" {
		platform.Error(w, 400, "resolved is true or false")
		return
	}
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	limit := 50
	scan := limit
	if search != "" {
		scan = maxSearched
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+`,output FROM jobs WHERE (cardinality($1::text[])=0 OR state=ANY($1)) AND ($2::bigint=0 OR sequence<$2)
 AND ($3='' OR kind=$3) AND ($4='' OR resource=$4) AND ($5='-' OR tag=$5) AND ($6='' OR actor=$6)
 AND ($7='' OR ($7='true')=(resolved_at IS NOT NULL)) AND ($8::timestamptz IS NULL OR created_at>=$8) AND ($9::timestamptz IS NULL OR created_at<$9)
 AND kind<>ALL($11::text[]) ORDER BY sequence DESC LIMIT $10`, states, before, q.Get("kind"), q.Get("resource"), tagFilter(q), q.Get("actor"), resolved, from, to, scan, hiddenKinds(r.Context()))
	if err != nil {
		platform.Error(w, 500, "Could not load executions")
		return
	}
	defer rows.Close()
	items := []Job{}
	searched, last := 0, int64(0)
	for rows.Next() {
		var sealed string
		var progress []byte
		var j Job
		if err = rows.Scan(&j.ID, &j.Sequence, &j.Kind, &j.Resource, &j.Label, &j.Actor, &j.State, &j.CancelRequested, &j.Interrupted, &j.CreatedAt, &j.StartedAt, &j.FinishedAt,
			&j.ParentID, &j.StageIndex, &j.Tag, &j.Priority, &j.RunAfter, &j.Remote, &j.PeakMemory, &j.ResolvedAt, &j.ResolvedBy, &j.Resolution, &progress, &j.Scrubbed, &sealed); err != nil {
			platform.Error(w, 500, "Could not read executions")
			return
		}
		if len(progress) > 0 {
			j.Progress = &Progress{}
			_ = json.Unmarshal(progress, j.Progress)
		}
		searched++
		last = j.Sequence
		if search != "" && !strings.Contains(strings.ToLower(j.Label), search) {
			text, err := m.Vault.Open(sealed)
			// An AI client searches output as it may read it: masked, so a
			// search cannot find out a secret one character at a time.
			if _, isAI := platform.AIPrincipalFrom(r.Context()); isAI && err == nil {
				text = secretscan.Mask(text, true)
			}
			if err != nil || !strings.Contains(strings.ToLower(text), search) {
				continue
			}
		}
		items = append(items, j)
		if len(items) == limit {
			break
		}
	}
	next := int64(0)
	if len(items) == limit {
		next = items[len(items)-1].Sequence
	} else if search != "" && searched == scan {
		// The search stopped at its bound; continue below the last one read.
		next = last
	}
	platform.JSON(w, 200, map[string]any{"items": items, "nextCursor": next, "searched": searched})
}

// tagFilter is the tag filter: "-" for any tag.
func tagFilter(q map[string][]string) string {
	if v, ok := q["tag"]; ok && len(v) > 0 {
		return v[0]
	}
	return "-"
}

// Details are an execution's inputs (secrets redacted), result and
// progress, for the run view.
type Details struct {
	Job
	Inputs any             `json:"inputs,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
}

func (m *Module) details(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	j, err := m.Get(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, "Execution unavailable")
		return
	}
	if hidden(w, r, j.Kind) {
		return
	}
	d := Details{Job: j}
	if in, ok := m.inspectors[j.Kind]; ok && !j.Scrubbed {
		var sealed string
		if m.DB.QueryRow(r.Context(), `SELECT payload FROM jobs WHERE id::text=$1`, id).Scan(&sealed) == nil {
			if raw, err := m.Vault.Open(sealed); err == nil && in.inputs != nil {
				d.Inputs = in.inputs([]byte(raw))
			}
		}
		if in.result != nil && j.State == "succeeded" {
			d.Result = in.result(r.Context(), id)
		}
	}
	platform.JSON(w, 200, d)
}

type ResolveInput struct {
	// Resolved marks the run resolved, or clears it.
	Resolved bool   `json:"resolved"`
	Note     string `json:"note"`
}

// resolve marks a failed or cancelled run as resolved, with a note.
func (m *Module) resolve(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ResolveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Note) > 500 {
		platform.Error(w, 400, "Use a note of up to 500 characters")
		return
	}
	if current, err := m.Get(r.Context(), r.PathValue("id")); err == nil && hidden(w, r, current.Kind) {
		return
	}
	u := platform.CurrentUser(r)
	var err error
	var tag interface{ RowsAffected() int64 }
	if in.Resolved {
		tag, err = m.DB.Exec(r.Context(), `UPDATE jobs SET resolved_at=now(),resolved_by=$2,resolution=$3 WHERE id::text=$1 AND state IN ('failed','cancelled')`, r.PathValue("id"), u.Username, in.Note)
	} else {
		tag, err = m.DB.Exec(r.Context(), `UPDATE jobs SET resolved_at=NULL,resolved_by='',resolution='' WHERE id::text=$1`, r.PathValue("id"))
	}
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only failed or cancelled executions are resolved")
		return
	}
	platform.Audit(m.DB, r, "job.resolve", r.PathValue("id"), fmt.Sprint(in.Resolved))
	j, _ := m.Get(r.Context(), r.PathValue("id"))
	j.Output = ""
	platform.JSON(w, 200, j)
}

// RunRetention deletes finished executions past their retention periods,
// hourly, until ctx ends.
func (m *Module) RunRetention(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n, err := m.Prune(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Execution retention failed", "error", err)
		} else if n > 0 {
			slog.InfoContext(ctx, "Execution retention removed executions", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Prune deletes finished executions older than their retention period:
// informational ones (succeeded without interruption) and those with
// warnings or errors (failed, cancelled or interrupted) each have their
// own. Rows that refer to them are detached (nullable references) or
// deleted with them.
func (m *Module) Prune(ctx context.Context) (int64, error) {
	s, err := m.Configuration(ctx)
	if err != nil || (s.RetentionDays <= 0 && s.problemDays() <= 0) {
		return 0, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `CREATE TEMP TABLE expired ON COMMIT DROP AS SELECT id FROM jobs WHERE state NOT IN ('pending','running')
 AND ((state='succeeded' AND NOT interrupted AND $1>0 AND finished_at<now()-make_interval(days=>$1))
  OR ((state<>'succeeded' OR interrupted) AND $2>0 AND finished_at<now()-make_interval(days=>$2)))
 AND NOT EXISTS(SELECT 1 FROM jobs c WHERE c.parent_id=jobs.id AND c.state IN ('pending','running')) LIMIT 5000`, s.RetentionDays, s.problemDays()); err != nil {
		return 0, err
	}
	// Every foreign key to jobs: cascading ones follow on their own.
	rows, err := tx.Query(ctx, `SELECT c.conrelid::regclass::text,a.attname,c.confdeltype,a.attnotnull FROM pg_constraint c
 JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=c.conkey[1]
 WHERE c.contype='f' AND c.confrelid='jobs'::regclass AND c.connamespace=(SELECT oid FROM pg_namespace WHERE nspname=current_schema())`)
	if err != nil {
		return 0, err
	}
	type ref struct {
		table, column string
		action        string
		notNull       bool
	}
	var refs []ref
	for rows.Next() {
		var f ref
		var action byte
		if rows.Scan(&f.table, &f.column, &action, &f.notNull) == nil {
			f.action = string(action)
			refs = append(refs, f)
		}
	}
	rows.Close()
	for _, f := range refs {
		if f.action == "c" || f.action == "n" {
			continue
		}
		q := fmt.Sprintf(`UPDATE %s SET %s=NULL WHERE %s IN (SELECT id FROM expired)`, f.table, quoteIdent(f.column), quoteIdent(f.column))
		if f.notNull {
			q = fmt.Sprintf(`DELETE FROM %s WHERE %s IN (SELECT id FROM expired)`, f.table, quoteIdent(f.column))
		}
		if f.table == "jobs" {
			// Children of expired parents expire with them.
			q = `UPDATE jobs SET parent_id=NULL WHERE parent_id IN (SELECT id FROM expired) AND id NOT IN (SELECT id FROM expired)`
		}
		if _, err = tx.Exec(ctx, q); err != nil {
			return 0, fmt.Errorf("detaching %s.%s: %w", f.table, f.column, err)
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE jobs SET parent_id=NULL WHERE parent_id IN (SELECT id FROM expired)`); err != nil {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM jobs WHERE id IN (SELECT id FROM expired)`)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		if err = audit(ctx, tx, "retention", "job.prune", fmt.Sprint(tag.RowsAffected()), "success"); err != nil {
			return 0, err
		}
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// hiddenKinds are the kinds of execution ctx may not list.
func hiddenKinds(ctx context.Context) []string {
	if InstanceAdmin(ctx) {
		return []string{}
	}
	return AdminOnlyKinds()
}
