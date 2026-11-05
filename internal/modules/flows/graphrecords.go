package flows

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
)

// schemaGraph adds graph Flows: the kind of a Flow and a run, every saved
// version of a Flow, and a record per node of a graph run.
const schemaGraph = `
ALTER TABLE flows ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'openflow', ADD COLUMN IF NOT EXISTS slots integer NOT NULL DEFAULT 1;
ALTER TABLE flow_runs ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'openflow';
CREATE TABLE IF NOT EXISTS flow_versions (
 flow_id uuid NOT NULL, version integer NOT NULL, kind text NOT NULL, definition text NOT NULL,
 saved_by text NOT NULL DEFAULT '', saved_at timestamptz NOT NULL DEFAULT now(), note text NOT NULL DEFAULT '',
 PRIMARY KEY (flow_id, version)
);
CREATE TABLE IF NOT EXISTS flow_node_runs (
 job_id uuid NOT NULL REFERENCES flow_runs(job_id) ON DELETE CASCADE, path text NOT NULL, run_index integer NOT NULL DEFAULT 0,
 node_id text NOT NULL, node_name text NOT NULL, node_type text NOT NULL, state text NOT NULL,
 started_at timestamptz NOT NULL, finished_at timestamptz, duration_ms bigint, attempts integer NOT NULL DEFAULT 0,
 child_jobs uuid[] NOT NULL DEFAULT '{}', input_counts integer[] NOT NULL DEFAULT '{}', output_counts integer[] NOT NULL DEFAULT '{}',
 output jsonb, legacy jsonb, error text NOT NULL DEFAULT '', note text NOT NULL DEFAULT '',
 PRIMARY KEY (job_id, path, run_index)
);
CREATE INDEX IF NOT EXISTS flow_node_runs_node ON flow_node_runs(job_id, node_id);
`

// NodeRun records one node of a graph run, for the run view. Nodes of a
// sub-Flow have paths such as sub>node; a perItem sub-Flow's, sub[2]>node.
type NodeRun struct {
	Path string `json:"path"`
	// RunIndex is the pass, for nodes inside a loop: 0, 1, 2…
	RunIndex     int        `json:"runIndex,omitempty"`
	NodeID       string     `json:"nodeId"`
	Name         string     `json:"name"`
	Type         string     `json:"type"`
	State        string     `json:"state"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
	DurationMs   *int64     `json:"durationMs,omitempty"`
	Attempts     int        `json:"attempts,omitempty"`
	JobIDs       []string   `json:"jobIds,omitempty"`
	InputCounts  []int      `json:"inputCounts"`
	OutputCounts []int      `json:"outputCounts"`
	Error        string     `json:"error,omitempty"`
	Note         string     `json:"note,omitempty"`
}

// nodeError is a node failure with the node that failed.
type nodeError struct {
	Node string
	Err  error
}

func (e *nodeError) Error() string { return "Node " + e.Node + ": " + e.Err.Error() }
func (e *nodeError) Unwrap() error { return e.Err }

// legacyRec is how a node's raw values are kept.
type legacyRec struct {
	Value any            `json:"value,omitempty"`
	Has   bool           `json:"has,omitempty"`
	Items map[string]any `json:"items,omitempty"`
	// Loop is a loop node's progress.
	Loop *loopState `json:"loop,omitempty"`
}

// saveNodeRuns writes the records that changed, masked, at most every
// poll interval; the OpenFlow sub-Flows' step records go with them.
func (m *Module) saveNodeRuns(ctx context.Context, r *graphRun) {
	type row struct {
		rec    NodeRun
		output []byte
		legacy []byte
	}
	var rows []row
	var secrets, files []string
	r.store.mu.Lock()
	for _, n := range r.store.recs {
		if !n.dirty {
			continue
		}
		n.dirty = false
		out := row{rec: n.NodeRun}
		if n.outputs != nil {
			out.output, _ = json.Marshal(n.outputs)
			files = append(files, binaryIDs(n.outputs)...)
		}
		if n.hasLegacy || n.itemLegacy != nil || n.loop != nil {
			l := legacyRec{Value: n.legacy, Has: n.hasLegacy, Loop: n.loop}
			if n.itemLegacy != nil {
				l.Items = map[string]any{}
				for k, v := range n.itemLegacy {
					l.Items[strconv.Itoa(k)] = v
				}
			}
			out.legacy, _ = json.Marshal(l)
		}
		rows = append(rows, out)
	}
	secrets = append(secrets, r.store.secrets...)
	of := r.store.openflow
	r.store.mu.Unlock()
	if of != nil {
		of.save(ctx, false)
	}
	if len(rows) == 0 {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	mask := func(b []byte) any {
		if b == nil {
			return nil
		}
		s := m.Jobs.MaskText(cleanup, r.parent, string(b))
		for _, v := range secrets {
			if len(v) >= jobs.MinMask {
				s = strings.ReplaceAll(s, v, jobs.Masked)
			}
		}
		return s
	}
	for _, w := range rows {
		n := w.rec
		jobIDs := n.JobIDs
		if jobIDs == nil {
			jobIDs = []string{}
		}
		_, _ = m.DB.Exec(cleanup, `INSERT INTO flow_node_runs(job_id,path,node_id,node_name,node_type,state,started_at,finished_at,duration_ms,attempts,child_jobs,input_counts,output_counts,output,legacy,error,note,run_index)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::uuid[],$12,$13,$14::jsonb,$15::jsonb,$16,$17,$18)
 ON CONFLICT (job_id,path,run_index) DO UPDATE SET node_name=EXCLUDED.node_name,state=EXCLUDED.state,started_at=EXCLUDED.started_at,finished_at=EXCLUDED.finished_at,
 duration_ms=EXCLUDED.duration_ms,attempts=EXCLUDED.attempts,child_jobs=EXCLUDED.child_jobs,input_counts=EXCLUDED.input_counts,output_counts=EXCLUDED.output_counts,
 output=EXCLUDED.output,legacy=EXCLUDED.legacy,error=EXCLUDED.error,note=EXCLUDED.note`,
			r.id, n.Path, n.NodeID, n.Name, n.Type, n.State, n.StartedAt, n.FinishedAt, n.DurationMs, n.Attempts, jobIDs,
			nonNil(n.InputCounts), nonNil(n.OutputCounts), mask(w.output), mask(w.legacy), m.Jobs.MaskText(cleanup, r.parent, n.Error), n.Note, n.RunIndex)
	}
	m.referBinary(cleanup, r.p.WorkspaceID, r.id, "", files)
	_, _ = m.DB.Exec(cleanup, `UPDATE flow_runs SET updated_at=now() WHERE job_id::text=$1`, r.id)
}

func nonNil(v []int) []int {
	if v == nil {
		return []int{}
	}
	return v
}

// loadNodeRuns gives a resumed or restarted run its records so far.
func (m *Module) loadNodeRuns(ctx context.Context, r *graphRun) {
	rows, err := m.DB.Query(ctx, `SELECT path,node_id,node_name,node_type,state,started_at,finished_at,duration_ms,attempts,child_jobs::text[],input_counts,output_counts,output,legacy,error,note,run_index
 FROM flow_node_runs WHERE job_id::text=$1 ORDER BY run_index`, r.id)
	if err != nil {
		return
	}
	defer rows.Close()
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	for rows.Next() {
		n := &nodeRec{}
		var output, legacy []byte
		if rows.Scan(&n.Path, &n.NodeID, &n.Name, &n.Type, &n.State, &n.StartedAt, &n.FinishedAt, &n.DurationMs, &n.Attempts, &n.JobIDs,
			&n.InputCounts, &n.OutputCounts, &output, &legacy, &n.Error, &n.Note, &n.RunIndex) != nil {
			continue
		}
		if output != nil {
			_ = json.Unmarshal(output, &n.outputs)
		}
		if legacy != nil {
			var l legacyRec
			if json.Unmarshal(legacy, &l) == nil {
				n.legacy, n.hasLegacy = l.Value, l.Has
				n.loop = l.Loop
				if l.Items != nil {
					n.itemLegacy = map[int]any{}
					for k, v := range l.Items {
						if i, err := strconv.Atoi(k); err == nil {
							n.itemLegacy[i] = v
						}
					}
				}
			}
		}
		b, _ := json.Marshal(n.outputs)
		r.store.size += len(b)
		// An earlier pass of a node inside a loop is kept as it was.
		if prev := r.store.recs[n.Path]; prev != nil && prev.RunIndex < n.RunIndex {
			r.store.recs[archiveKey(n.Path, prev.RunIndex)] = prev
		}
		if n.RunIndex > 0 {
			if r.store.passes == nil {
				r.store.passes = map[string]int{}
			}
			r.store.passes[n.Path] = n.RunIndex
		}
		r.store.recs[n.Path] = n
	}
	if r.store.openflow == nil && len(r.p.Subflows) > 0 {
		of := &run{m: m, p: r.p, id: r.id, parent: r.parent, actor: r.actor, out: r.out}
		of.p.Root = OpenFlow{}
		m.reload(ctx, of)
		r.store.openflow = of
	}
}

// copyNodeRuns gives a restarted run the finished records of the nodes
// before the one it restarts from, from the run it restarts.
func (m *Module) copyNodeRuns(ctx context.Context, p plan, job string) int {
	again := downstream(p.Graph, p.From)
	for id := range p.Again {
		again[id] = true
	}
	skip := make([]string, 0, len(again))
	for id := range again {
		skip = append(skip, id)
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO flow_node_runs(job_id,path,run_index,node_id,node_name,node_type,state,started_at,finished_at,duration_ms,attempts,child_jobs,input_counts,output_counts,output,legacy,error,note)
 SELECT $1,path,run_index,node_id,node_name,node_type,state,started_at,finished_at,duration_ms,attempts,child_jobs,input_counts,output_counts,output,legacy,error,note
 FROM flow_node_runs WHERE job_id::text=$2 AND state IN ('succeeded','skipped','pinned','continued') AND NOT (split_part(split_part(path,'>',1),'[',1) = ANY($3))
 ON CONFLICT DO NOTHING`, job, p.RestartOf, skip)
	if err != nil {
		return 0
	}
	// The files the kept results carry stay while this run does.
	_, _ = m.DB.Exec(ctx, `INSERT INTO flow_binary_refs(file_id,job_id) SELECT file_id,$1 FROM flow_binary_refs WHERE job_id::text=$2 ON CONFLICT DO NOTHING`, job, p.RestartOf)
	return int(tag.RowsAffected())
}

// nodeRuns are a graph run's node records, without their items.
func (m *Module) nodeRuns(ctx context.Context, job string) []NodeRun {
	out := []NodeRun{}
	rows, err := m.DB.Query(ctx, `SELECT path,node_id,node_name,node_type,state,started_at,finished_at,duration_ms,attempts,child_jobs::text[],input_counts,output_counts,error,note,run_index
 FROM flow_node_runs WHERE job_id::text=$1 ORDER BY started_at,path,run_index`, job)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n NodeRun
		if rows.Scan(&n.Path, &n.NodeID, &n.Name, &n.Type, &n.State, &n.StartedAt, &n.FinishedAt, &n.DurationMs, &n.Attempts, &n.JobIDs,
			&n.InputCounts, &n.OutputCounts, &n.Error, &n.Note, &n.RunIndex) == nil {
			out = append(out, n)
		}
	}
	return out
}
