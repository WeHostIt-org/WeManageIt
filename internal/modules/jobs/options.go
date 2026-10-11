package jobs

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// schemaControls (version 4) adds worker tags, priorities, debouncing,
// remote execution, peak memory, resolution, progress and scrubbing.
const schemaControls = `
ALTER TABLE jobs ADD COLUMN tag text NOT NULL DEFAULT '', ADD COLUMN priority integer NOT NULL DEFAULT 0,
 ADD COLUMN debounce_key text, ADD COLUMN run_after timestamptz, ADD COLUMN remote boolean NOT NULL DEFAULT false,
 ADD COLUMN peak_memory bigint, ADD COLUMN resolved_at timestamptz, ADD COLUMN resolved_by text NOT NULL DEFAULT '',
 ADD COLUMN resolution text NOT NULL DEFAULT '', ADD COLUMN progress jsonb, ADD COLUMN scrubbed boolean NOT NULL DEFAULT false;
CREATE INDEX jobs_pending ON jobs(tag,priority DESC,sequence) WHERE state='pending';
CREATE INDEX jobs_debounce ON jobs(debounce_key) WHERE state='pending' AND debounce_key IS NOT NULL;
CREATE INDEX jobs_resource_history ON jobs(resource,sequence DESC);
CREATE INDEX jobs_created ON jobs(created_at);
INSERT INTO module_migrations VALUES('jobs',4);`

// Options route an execution: the worker tag that runs it, its priority
// (higher first), and debouncing (a newer execution with the same key
// replaces a pending one, and waits this long before it may start).
type Options struct {
	Tag             string
	Priority        int
	DebounceSeconds int
	DebounceKey     string
}

// Route sets how executions of a kind are routed, read from their payload.
func (m *Module) Route(kind string, fn func(resource string, payload []byte) Options) {
	m.routes[kind] = fn
}

func (m *Module) options(kind, resource string, payload []byte) Options {
	var o Options
	if fn := m.routes[kind]; fn != nil {
		o = fn(resource, payload)
	}
	o.Tag = strings.TrimSpace(o.Tag)
	if o.Priority < -100 {
		o.Priority = -100
	}
	if o.Priority > 100 {
		o.Priority = 100
	}
	if o.DebounceSeconds > 3600 {
		o.DebounceSeconds = 3600
	}
	if o.DebounceSeconds > 0 && o.DebounceKey == "" {
		o.DebounceKey = resource
	}
	return o
}

// debounce cancels pending executions a new one supersedes, and returns
// when the new one may start.
func debounce(ctx context.Context, tx pgx.Tx, o Options, actor string) (*time.Time, error) {
	if o.DebounceSeconds <= 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `UPDATE jobs SET state='cancelled',cancel_requested=true,finished_at=now() WHERE debounce_key=$1 AND state='pending' RETURNING id`, o.DebounceKey)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err = audit(ctx, tx, actor, "job.debounced", id, "cancelled"); err != nil {
			return nil, err
		}
	}
	at := time.Now().Add(time.Duration(o.DebounceSeconds) * time.Second)
	return &at, nil
}

// ReportMemory records an execution's peak memory in bytes; the largest
// report wins.
func (m *Module) ReportMemory(ctx context.Context, bytes int64) {
	id := ExecutionID(ctx)
	if id == "" || bytes <= 0 {
		return
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(c, `UPDATE jobs SET peak_memory=GREATEST(COALESCE(peak_memory,0),$2) WHERE id::text=$1`, id, bytes)
}

// Progress is an execution's latest structured progress: what a script
// printed as WMI_PROGRESS {"percent": 40, "message": "…"}.
type Progress struct {
	Percent *float64       `json:"percent,omitempty"`
	Message string         `json:"message,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
	Events  int            `json:"events"`
}

var progressLine = regexp.MustCompile(`(?m)WMI_PROGRESS (\{.*\})\s*$`)

// progressOf reads the latest progress from output.
func progressOf(output string) *Progress {
	matches := progressLine.FindAllStringSubmatch(output, -1)
	if len(matches) == 0 {
		return nil
	}
	var p Progress
	var raw map[string]any
	if json.Unmarshal([]byte(matches[len(matches)-1][1]), &raw) != nil {
		return nil
	}
	if v, ok := raw["percent"].(float64); ok {
		if v < 0 {
			v = 0
		}
		if v > 100 {
			v = 100
		}
		p.Percent = &v
	}
	p.Message, _ = raw["message"].(string)
	delete(raw, "percent")
	delete(raw, "message")
	if len(raw) > 0 {
		p.Data = raw
	}
	p.Events = len(matches)
	return &p
}

// Inspect registers how an execution kind shows its inputs (with secrets
// redacted) and its result.
func (m *Module) Inspect(kind string, inputs func(payload []byte) any, result func(ctx context.Context, id string) json.RawMessage) {
	m.inspectors[kind] = inspector{inputs, result}
}

type inspector struct {
	inputs func(payload []byte) any
	result func(ctx context.Context, id string) json.RawMessage
}

// Scrubbed are what Scrub leaves of an execution.
const Scrubbed = "[Arguments, output and result deleted after use]"

// Scrub deletes an execution's arguments, output and result, keeping its
// record: for steps that handle data that must not be kept.
func (m *Module) Scrub(ctx context.Context, id string) error {
	if _, err := m.DB.Exec(ctx, `UPDATE jobs SET payload=$2,output=$3,scrubbed=true,progress=NULL WHERE id::text=$1 AND state NOT IN ('pending','running')`,
		id, m.Vault.Seal("{}"), m.Vault.Seal(Scrubbed)); err != nil {
		return err
	}
	for _, fn := range m.scrubbers {
		fn(ctx, id)
	}
	return nil
}

// OnScrub registers what else Scrub deletes, such as stored results.
func (m *Module) OnScrub(fn func(ctx context.Context, id string)) {
	m.scrubbers = append(m.scrubbers, fn)
}

// progressJSON is output's latest progress as JSON, or nil.
func progressJSON(output string) any {
	p := progressOf(output)
	if p == nil {
		return nil
	}
	raw, _ := json.Marshal(p)
	return string(raw)
}
