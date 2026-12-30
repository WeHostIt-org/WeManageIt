package flows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"

	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// plan is a flow run as accepted: the definition, every script and Action
// step snapshotted, subflows resolved, and the inputs.
type plan struct {
	FlowID      string                      `json:"flowId"`
	Name        string                      `json:"name"`
	Version     int                         `json:"version"`
	WorkspaceID string                      `json:"workspaceId"`
	Test        bool                        `json:"test,omitempty"`
	Root        OpenFlow                    `json:"root"`
	Steps       map[string]actions.Snapshot `json:"steps"`
	Subflows    map[string]OpenFlow         `json:"subflows"`
	Input       map[string]any              `json:"input"`
	// Prior are step records a restarted run keeps: the steps before the
	// one it restarts from.
	Prior []StepRun `json:"prior,omitempty"`
	// RunID is the run a resumed execution continues: its first
	// execution's ID.
	RunID string `json:"runId,omitempty"`
	// Kind is graph for a graph Flow's run, whose definition is Graph and
	// whose sub-Flows' graphs are SubGraphs, by node path.
	Kind      string           `json:"kind,omitempty"`
	Graph     *Graph           `json:"graph,omitempty"`
	SubGraphs map[string]Graph `json:"subGraphs,omitempty"`
	// Trigger names the trigger node a graph run starts at; empty is the
	// first Start.
	Trigger string `json:"trigger,omitempty"`
	// Chain are the Flows whose runs led to a WeManageIt Event that started
	// this one, for the loop guard.
	Chain []string `json:"chain,omitempty"`
	// Caps are the people whose access caps the request that started the
	// run (a run token's authors): the run's calls into Core carry them.
	Caps []string `json:"caps,omitempty"`
	// RestartOf is the graph run a restarted run continues from node From;
	// Again are approval nodes that ask again.
	RestartOf string `json:"restartOf,omitempty"`
	From      string `json:"from,omitempty"`
	// Destination is the node a test run stops at: only the nodes it
	// depends on run, and it.
	Destination string          `json:"destination,omitempty"`
	Again       map[string]bool `json:"again,omitempty"`
	// Evaluation marks a test run of an Evaluation's case: nodes that
	// change things are skipped (docs/FLOW-EVALUATIONS.md).
	Evaluation *EvalPlan `json:"evaluation,omitempty"`
	// Source is how the run started (RunInfo.Source); RetryOf and Attempt
	// mark an automatic retry, ErrorOf an Error Flow's run.
	Source  string `json:"source,omitempty"`
	RetryOf string `json:"retryOf,omitempty"`
	Attempt int    `json:"attempt,omitempty"`
	ErrorOf string `json:"errorOf,omitempty"`
	// SubFlowIDs are the saved Flows its Run Flow nodes and flow steps
	// run, which its owner needs run access to.
	SubFlowIDs []string `json:"subFlowIds,omitempty"`
	// editors are who last saved the subflows, for CheckReviewed.
	editors []string
}

// StepRun records one step of a run, for the run view. Loop iterations
// get their own records, with paths such as loop[2]/inner; subflow steps
// have paths such as sub>inner.
type StepRun struct {
	Path       string          `json:"path"`
	ID         string          `json:"id"`
	Summary    string          `json:"summary,omitempty"`
	Type       string          `json:"type"`
	State      string          `json:"state"`
	JobIDs     []string        `json:"jobIds,omitempty"`
	Attempts   int             `json:"attempts,omitempty"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	Error      string          `json:"error,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	Note       string          `json:"note,omitempty"`
}

const (
	maxRecords      = 2000
	maxRecordResult = 64 << 10
	maxWhile        = 1000
)

// signal is how a block of steps ended early.
type signal int

const (
	next     signal = iota
	breakOut        // a stop condition inside a loop: leave the loop
	stopFlow        // a stop condition elsewhere: end the run
)

// stepError is a step failure with the step that failed.
type stepError struct {
	Step string
	Err  error
}

func (e *stepError) Error() string { return "Step " + e.Step + ": " + e.Err.Error() }
func (e *stepError) Unwrap() error { return e.Err }

// run is one execution of a plan.
type run struct {
	m *Module
	p plan
	// id is the run's ID (its first execution); parent is this execution.
	id      string
	parent  string
	actor   platform.User
	prior   map[string]StepRun
	resume  any
	suspend map[string]bool
	// links builds an approval step's links from its path.
	links   func(path string) map[string]any
	out     io.Writer
	mu      sync.Mutex
	records []StepRun
	index   map[string]int
	stage   int
	dirty   bool
	// stopped is the result a stop condition ended the run with.
	stopped     any
	stopSkipped bool
	// skipStop is the last stop condition's skip_if_stopped.
	skipStop bool
	early    bool
}

// scope is where steps run: a flow or subflow, with its inputs and the
// results of its steps so far.
type scope struct {
	prefix   string // "" for the flow, "sub>" inside subflow step sub
	input    map[string]any
	results  map[string]any
	previous any
	mu       *sync.Mutex
}

func (s *scope) vars() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	results := map[string]any{}
	for k, v := range s.results {
		results[k] = v
	}
	return map[string]any{"flow_input": s.input, "results": results, "previous_result": s.previous}
}

func (s *scope) set(id string, v any) {
	s.mu.Lock()
	s.results[id] = v
	s.previous = v
	s.mu.Unlock()
}

// child is a scope for a loop iteration or branch: it shares results with
// its parent and adds iter to the inputs.
func (s *scope) child(iter map[string]any, previous any) *scope {
	in := s.input
	if iter != nil {
		in = map[string]any{}
		for k, v := range s.input {
			in[k] = v
		}
		in["iter"] = iter
	}
	return &scope{prefix: s.prefix, input: in, results: s.results, previous: previous, mu: s.mu}
}

func (r *run) record(path string, m *Step) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.index == nil {
		r.index = map[string]int{}
	}
	// A resumed run steps into a record it already has.
	if i, ok := r.index[path]; ok {
		r.records[i].State, r.records[i].FinishedAt, r.records[i].Error, r.records[i].Note = "running", nil, "", ""
		r.dirty = true
		return
	}
	if len(r.records) >= maxRecords {
		return
	}
	r.index[path] = len(r.records)
	r.records = append(r.records, StepRun{Path: path, ID: m.ID, Summary: m.Summary, Type: m.Value.Type, State: "running", StartedAt: time.Now().UTC()})
	r.dirty = true
}

func (r *run) update(path string, change func(s *StepRun)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i, ok := r.index[path]; ok {
		change(&r.records[i])
		r.dirty = true
	}
}

func (r *run) finish(path, state string, result any, err error) {
	raw, _ := json.Marshal(result)
	if len(raw) > maxRecordResult {
		raw, _ = json.Marshal(fmt.Sprintf("(%d bytes; too large to show)", len(raw)))
	}
	now := time.Now().UTC()
	r.update(path, func(s *StepRun) {
		s.State, s.FinishedAt = state, &now
		if result != nil {
			s.Result = raw
		}
		if err != nil {
			s.Error = err.Error()
		}
	})
}

// save writes the step records, at most every poll interval.
func (r *run) save(ctx context.Context, force bool) {
	r.mu.Lock()
	if !r.dirty && !force {
		r.mu.Unlock()
		return
	}
	raw, _ := json.Marshal(r.records)
	r.dirty = false
	r.mu.Unlock()
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = r.m.DB.Exec(cleanup, `UPDATE flow_runs SET steps=$2,updated_at=now() WHERE job_id::text=$1`, r.id, r.m.Jobs.MaskText(cleanup, r.parent, string(raw)))
}

func (r *run) logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Fprintf(r.out, format+"\n", args...)
}

// execute runs a flow: the coordinating execution, which queues each
// script step as a child execution and waits for it.
func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) (result error) {
	var p plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return errors.New("Invalid flow payload")
	}
	parent := jobs.ExecutionID(ctx)
	if parent == "" {
		return errors.New("Flow execution identity unavailable")
	}
	// The execution runs as the tenant it was queued for (jobs); it must be
	// its Flow's, whichever path queued it.
	if err := runsAsItsTenant(ctx, m.DB, p.FlowID); err != nil {
		return err
	}
	if err := checkTenantPlan(ctx, p); err != nil {
		return err
	}
	ctx, err := m.consume(ctx, parent, p)
	if err != nil {
		return err
	}
	if p.Kind == KindGraph {
		return m.executeGraph(ctx, p, parent, out)
	}
	r := &run{m: m, p: p, id: parent, parent: parent, out: out}
	if p.RunID != "" {
		r.id = p.RunID
		m.reload(ctx, r)
	} else {
		m.begin(ctx, parent, p)
		if len(p.Prior) > 0 {
			r.seed(p.Prior)
			fmt.Fprintf(out, "Restarted: %d earlier step records keep their results.\n", len(p.Prior))
		}
	}
	_ = m.DB.QueryRow(ctx, `SELECT actor_id::text,actor FROM jobs WHERE id::text=$1`, r.id).Scan(&r.actor.ID, &r.actor.Username)
	r.prepareApprovals(ctx)
	defer func() {
		if result != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = m.Jobs.CancelChildren(cleanup, parent)
		}
	}()
	// Save progress while the run goes.
	saving, stopSaving := context.WithCancel(ctx)
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		ticker := time.NewTicker(m.Jobs.PollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-saving.Done():
				return
			case <-ticker.C:
				r.save(ctx, false)
			}
		}
	}()
	defer func() {
		stopSaving()
		<-saved
		r.save(ctx, true)
	}()
	if p.RunID != "" {
		fmt.Fprintf(out, "Resuming %s after an approval; finished steps keep their results.\n", p.Name)
	} else if p.Test {
		fmt.Fprintf(out, "Test run of %s: mocked steps return their pinned results.\n", p.Name)
	} else {
		fmt.Fprintf(out, "Running %s version %d.\n", p.Name, p.Version)
	}
	root := &scope{input: p.Input, results: map[string]any{}, mu: &sync.Mutex{}}
	last, sig, err := r.modules(ctx, root, p.Root.Value.Modules, "", true)
	if errors.Is(err, errSuspended) {
		r.save(ctx, true)
		m.suspendRun(ctx, r)
		fmt.Fprintln(out, "Waiting for an approval; the run resumes on another execution once someone responds.")
		return nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("Flow stopped")
		}
		fmt.Fprintln(out, err.Error())
		if fm := p.Root.Value.FailureModule; fm != nil {
			fmt.Fprintln(out, "Running the failure handler.")
			failed := ""
			var se *stepError
			if errors.As(err, &se) {
				failed = se.Step
			}
			handler := root.child(nil, root.previous)
			handler.input = root.input
			errScope := map[string]any{"message": err.Error(), "step": failed}
			res, _, herr := r.step(ctx, handler, fm, fm.ID, map[string]any{"error": errScope})
			if herr != nil {
				fmt.Fprintf(out, "The failure handler failed too: %v\n", herr)
			} else {
				r.setResult(ctx, res, false)
			}
		}
		return errors.New("The flow failed")
	}
	if sig == stopFlow {
		last = r.stopped
		if r.stopSkipped {
			fmt.Fprintln(out, "Stopped early; the run is marked skipped.")
			_, _ = m.DB.Exec(ctx, `UPDATE flow_runs SET skipped=true WHERE job_id::text=$1`, r.id)
		} else {
			fmt.Fprintln(out, "Stopped early.")
		}
	}
	r.setResult(ctx, last, false)
	fmt.Fprintln(out, "Flow finished.")
	return nil
}

// setResult stores the run's result; an early result is kept separately.
func (r *run) setResult(ctx context.Context, v any, early bool) {
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > 1<<20 {
		r.logf("The result is not JSON of up to 1 MiB and was not kept.")
		return
	}
	column := "result"
	if early {
		column = "early_result"
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if sharedvalues.Guarded(cleanup, r.parent) {
		raw = []byte(r.m.Jobs.MaskText(cleanup, r.parent, string(raw)))
	}
	_, _ = r.m.DB.Exec(cleanup, `UPDATE flow_runs SET `+column+`=$2::json,updated_at=now() WHERE job_id::text=$1`, r.id, string(raw))
}

// modules runs steps in order. It returns the last result and the signal
// a stop condition raised: inside loops (and branches within them) it
// leaves the loop; at the top of a flow it ends the run.
func (r *run) modules(ctx context.Context, s *scope, mods []Step, prefix string, top bool) (any, signal, error) {
	var last any = s.previous
	for i := range mods {
		if err := ctx.Err(); err != nil {
			return nil, next, err
		}
		m := &mods[i]
		res, sig, err := r.step(ctx, s, m, prefix+m.ID, nil)
		if err != nil {
			return nil, next, err
		}
		if res == skipped {
			continue
		}
		last = res
		s.set(m.ID, res)
		if top && s.prefix == "" && r.p.Root.Value.EarlyReturn == m.ID && !r.early {
			r.early = true
			r.setResult(ctx, res, true)
			r.logf("Returned %s's result early; the remaining steps continue.", m.ID)
		}
		if sig == next && m.StopAfterIf != nil {
			vars := s.vars()
			vars["result"] = res
			stop, err := truthy(m.StopAfterIf.Expr, vars)
			if err != nil {
				return nil, next, &stepError{m.ID, err}
			}
			if stop {
				if m.StopAfterIf.ErrorMessage != "" {
					return nil, next, &stepError{m.ID, errors.New(m.StopAfterIf.ErrorMessage)}
				}
				r.update(prefix+m.ID, func(st *StepRun) { st.Note = "stop condition met" })
				r.logf("%s met its stop condition.", m.ID)
				r.mu.Lock()
				r.skipStop = m.StopAfterIf.SkipIfStopped
				r.mu.Unlock()
				sig = breakOut
			}
		}
		if sig != next {
			if top {
				r.stopped, r.stopSkipped = res, r.skipStop
				return res, stopFlow, nil
			}
			return res, breakOut, nil
		}
	}
	return last, next, nil
}

// skipped marks a step that did not run.
var skipped = &struct{ skipped bool }{true}

// step runs one step with its options: skip condition, mock, cache,
// retries, continue on error and sleep. extra adds variables (error, for
// the failure handler).
func (r *run) step(ctx context.Context, s *scope, m *Step, path string, extra map[string]any) (any, signal, error) {
	// A resumed run reuses what finished before it waited.
	if res, ok := r.reused(m, path); ok {
		return res, next, nil
	}
	waiting, wasWaiting := r.waitingBefore(m, path)
	r.record(path, m)
	vars := r.vars(s, path, m.ID)
	for k, v := range extra {
		vars[k] = v
	}
	if m.SkipIf != nil {
		skip, err := truthy(m.SkipIf.Expr, vars)
		if err != nil {
			r.finish(path, "failed", nil, err)
			return nil, next, &stepError{m.ID, err}
		}
		if skip {
			r.finish(path, "skipped", nil, nil)
			r.logf("%s skipped.", m.ID)
			return skipped, next, nil
		}
	}
	if m.Mock != nil && m.Mock.Enabled && r.p.Test {
		r.finish(path, "mocked", m.Mock.ReturnValue, nil)
		r.logf("%s: mocked.", m.ID)
		return m.Mock.ReturnValue, next, nil
	}
	var res any
	var sig signal
	var err error
	if wasWaiting {
		res = waiting
	} else {
		res, sig, err = r.attempts(ctx, s, m, path, vars)
	}
	if err == nil && m.Suspend != nil {
		res, err = r.approval(ctx, m, path, res, vars)
	}
	if errors.Is(err, errSuspended) {
		r.update(path, func(st *StepRun) {
			if st.State == "running" {
				st.State = "waiting"
			}
		})
		return nil, next, err
	}
	if err != nil {
		if ctx.Err() != nil {
			r.finish(path, "cancelled", nil, err)
			return nil, next, err
		}
		if m.ContinueOnError {
			res = map[string]any{"error": map[string]any{"message": err.Error(), "step": m.ID}}
			r.finish(path, "failed", res, err)
			r.update(path, func(st *StepRun) { st.Note = "continued after the failure" })
			r.logf("%s failed; continuing: %v", m.ID, err)
			return res, next, nil
		}
		r.finish(path, "failed", nil, err)
		var se *stepError
		if errors.As(err, &se) {
			return nil, next, err
		}
		return nil, next, &stepError{m.ID, err}
	}
	if m.Sleep != nil {
		seconds := 0.0
		v, err := transform(*m.Sleep, s.vars())
		if n, ok := v.(float64); err == nil && ok {
			seconds = n
		}
		if seconds > maxSleep {
			seconds = maxSleep
		}
		if seconds > 0 {
			r.logf("%s: sleeping %g seconds.", m.ID, seconds)
			r.update(path, func(st *StepRun) { st.Note = fmt.Sprintf("slept %gs", seconds) })
			select {
			case <-ctx.Done():
				return nil, next, ctx.Err()
			case <-time.After(time.Duration(seconds * float64(time.Second))):
			}
		}
	}
	return res, sig, nil
}

// attempts runs a step, retrying as configured.
func (r *run) attempts(ctx context.Context, s *scope, m *Step, path string, vars map[string]any) (any, signal, error) {
	tries, delay, multiplier := 1, 0, 1.0
	if rt := m.Retry; rt != nil {
		if rt.Constant != nil && rt.Constant.Attempts > 0 {
			tries, delay = 1+rt.Constant.Attempts, rt.Constant.Seconds
		}
		if e := rt.Exponential; e != nil && e.Attempts > 0 {
			tries, delay, multiplier = 1+e.Attempts, e.Seconds, e.Multiplier
		}
	}
	var lastErr error
	for attempt := 1; attempt <= tries; attempt++ {
		r.update(path, func(st *StepRun) { st.Attempts = attempt })
		res, sig, err := r.do(ctx, s, m, path, vars)
		if err == nil {
			return res, sig, nil
		}
		lastErr = err
		var se *stepError
		// Loops, branches and subflows are not retried as a whole; their
		// own steps retry.
		if ctx.Err() != nil || errors.As(err, &se) || errors.Is(err, errSuspended) || attempt == tries {
			break
		}
		wait := time.Duration(float64(delay)*math.Pow(multiplier, float64(attempt-1))) * time.Second
		r.logf("%s failed (attempt %d of %d): %v. Retrying in %s.", m.ID, attempt, tries, err, wait)
		select {
		case <-ctx.Done():
			return nil, next, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, next, lastErr
}

// do runs a step once.
func (r *run) do(ctx context.Context, s *scope, m *Step, path string, vars map[string]any) (any, signal, error) {
	v := &m.Value
	switch v.Type {
	case "identity":
		r.finish(path, "succeeded", s.previous, nil)
		return s.previous, next, nil
	case "rawscript", "script":
		args, err := inputs(v.InputTransforms, vars)
		if err != nil {
			return nil, next, err
		}
		key := ""
		if m.CacheTTL > 0 {
			def, _ := json.Marshal(m.Value)
			in, _ := json.Marshal(args)
			sum := sha256.Sum256([]byte(r.p.FlowID + "\n" + s.prefix + m.ID + "\n" + string(def) + "\n" + string(in)))
			key = hex.EncodeToString(sum[:])
			var cached []byte
			if r.m.DB.QueryRow(ctx, `SELECT result FROM flow_step_cache WHERE key=$1 AND expires_at>now()`, key).Scan(&cached) == nil {
				var res any
				_ = json.Unmarshal(cached, &res)
				r.finish(path, "cached", res, nil)
				r.logf("%s: cached result.", m.ID)
				return res, next, nil
			}
		}
		res, err := r.script(ctx, s, m, path, args)
		if err != nil {
			return nil, next, err
		}
		if key != "" && !m.DeleteAfterUse {
			raw, _ := json.Marshal(res)
			_, _ = r.m.DB.Exec(ctx, `INSERT INTO flow_step_cache(key,result,expires_at) VALUES($1,$2::json,now()+make_interval(secs => $3))
 ON CONFLICT (key) DO UPDATE SET result=EXCLUDED.result,expires_at=EXCLUDED.expires_at`, key, string(raw), m.CacheTTL)
		}
		if m.DeleteAfterUse {
			// The run's records keep no copy either.
			r.finish(path, "succeeded", nil, nil)
			r.update(path, func(st *StepRun) { st.Note = "deleted after use" })
		} else {
			r.finish(path, "succeeded", res, nil)
		}
		return res, next, nil
	case "plugin":
		// A plugin's Flow step runs in the coordinator, as whoever
		// started the run; the plugin checks its inputs and outputs.
		args, err := inputs(v.InputTransforms, vars)
		if err != nil {
			return nil, next, err
		}
		if r.m.Plugins == nil {
			return nil, next, errors.New("plugin steps are unavailable")
		}
		stepCtx := ctx
		if m.Timeout > 0 {
			var cancel context.CancelFunc
			stepCtx, cancel = context.WithTimeout(ctx, time.Duration(m.Timeout)*time.Second)
			defer cancel()
		}
		r.logf("%s: running %s.", m.ID, v.Path)
		res, err := r.m.Plugins.RunFlowStep(stepCtx, r.actor, v.Path, v.Connection, args, r.id+"/"+path)
		if err != nil {
			return nil, next, err
		}
		if m.DeleteAfterUse {
			r.finish(path, "succeeded", nil, nil)
			r.update(path, func(st *StepRun) { st.Note = "deleted after use" })
		} else {
			r.finish(path, "succeeded", res, nil)
		}
		return res, next, nil
	case "flow":
		args, err := inputs(v.InputTransforms, vars)
		if err != nil {
			return nil, next, err
		}
		sub, ok := r.p.Subflows[s.prefix+m.ID]
		if !ok {
			return nil, next, errors.New("the subflow was not resolved")
		}
		in, err := sub.Schema.Apply(args)
		if err != nil {
			return nil, next, err
		}
		r.logf("%s: running subflow %s.", m.ID, v.Path)
		inner := &scope{prefix: s.prefix + m.ID + ">", input: in, results: map[string]any{}, mu: &sync.Mutex{}}
		// A subflow's stop condition ends the subflow only.
		res, _, err := r.modules(ctx, inner, sub.Value.Modules, inner.prefix, true)
		if err != nil {
			return nil, next, err
		}
		r.finish(path, "succeeded", res, nil)
		return res, next, nil
	case "forloopflow":
		list, err := transform(*v.Iterator, vars)
		if err != nil {
			return nil, next, err
		}
		items, ok := list.([]any)
		if !ok {
			if list != nil {
				return nil, next, fmt.Errorf("the iterator returned %T, not a list", list)
			}
			items = []any{}
		}
		r.logf("%s: %d iterations.", m.ID, len(items))
		res, err := r.each(ctx, len(items), v.Parallel, v.Parallelism, func(ctx context.Context, i int) (any, signal, error) {
			body := s.child(map[string]any{"value": items[i], "index": i}, items[i])
			out, sig, err := r.modules(ctx, body, v.Modules, fmt.Sprintf("%s[%d]/", path, i), false)
			if err != nil && v.SkipFailures && ctx.Err() == nil && !errors.Is(err, errSuspended) {
				r.logf("%s iteration %d failed; skipping: %v", m.ID, i, err)
				return map[string]any{"error": map[string]any{"message": err.Error()}}, next, nil
			}
			return out, sig, err
		})
		if err != nil {
			return nil, next, err
		}
		r.finish(path, "succeeded", res, nil)
		return res, next, nil
	case "whileloopflow":
		results := []any{}
		for i := 0; ; i++ {
			if i >= maxWhile {
				return nil, next, fmt.Errorf("stopped after %d iterations; give a step a stop condition", maxWhile)
			}
			body := s.child(map[string]any{"index": i}, s.previous)
			out, sig, err := r.modules(ctx, body, v.Modules, fmt.Sprintf("%s[%d]/", path, i), false)
			if err != nil {
				if !v.SkipFailures || ctx.Err() != nil || errors.Is(err, errSuspended) {
					return nil, next, err
				}
				r.logf("%s iteration %d failed; skipping: %v", m.ID, i, err)
				out = map[string]any{"error": map[string]any{"message": err.Error()}}
			}
			results = append(results, out)
			if sig != next {
				break
			}
		}
		r.finish(path, "succeeded", results, nil)
		return results, next, nil
	case "branchone":
		chosen, label := v.Default, "default branch"
		for i, b := range v.Branches {
			ok, err := truthy(b.Expr, vars)
			if err != nil {
				return nil, next, fmt.Errorf("branch %d: %w", i+1, err)
			}
			if ok {
				chosen, label = b.Modules, fmt.Sprintf("branch %d", i+1)
				if b.Summary != "" {
					label += " (" + b.Summary + ")"
				}
				break
			}
		}
		r.logf("%s: %s.", m.ID, label)
		r.update(path, func(st *StepRun) { st.Note = label })
		res, sig, err := r.modules(ctx, s.child(nil, s.previous), chosen, path+"/", false)
		if err != nil {
			return nil, next, err
		}
		r.finish(path, "succeeded", res, nil)
		// A stop condition in the branch applies to the enclosing loop or flow.
		return res, sig, nil
	case "branchall":
		res, err := r.each(ctx, len(v.Branches), v.Parallel, v.Parallelism, func(ctx context.Context, i int) (any, signal, error) {
			b := v.Branches[i]
			out, sig, err := r.modules(ctx, s.child(nil, s.previous), b.Modules, fmt.Sprintf("%s[%d]/", path, i), false)
			if err != nil && b.SkipFailure && ctx.Err() == nil && !errors.Is(err, errSuspended) {
				r.logf("%s branch %d failed; continuing: %v", m.ID, i+1, err)
				return map[string]any{"error": map[string]any{"message": err.Error()}}, next, nil
			}
			return out, sig, err
		})
		if err != nil {
			return nil, next, err
		}
		r.finish(path, "succeeded", res, nil)
		return res, next, nil
	}
	return nil, next, fmt.Errorf("unknown step type %s", v.Type)
}

// each runs n iterations or branches, in order or in parallel, and returns
// their results in order. A stop condition in a sequential body ends the
// loop after it; parallel bodies all run.
func (r *run) each(ctx context.Context, n int, parallel bool, parallelism int, body func(context.Context, int) (any, signal, error)) ([]any, error) {
	results := make([]any, n)
	if !parallel {
		for i := 0; i < n; i++ {
			out, sig, err := body(ctx, i)
			if err != nil {
				return nil, err
			}
			results[i] = out
			if sig != next {
				return results[:i+1], nil
			}
		}
		return results, nil
	}
	if parallelism <= 0 || parallelism > maxParallelism {
		parallelism = maxParallelism
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, parallelism)
	var wg sync.WaitGroup
	var first error
	var once sync.Once
	var suspended bool
	var mu sync.Mutex
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			out, _, err := body(ctx, i)
			// Other branches run on while one waits for an approval.
			if errors.Is(err, errSuspended) {
				mu.Lock()
				suspended = true
				mu.Unlock()
				return
			}
			if err != nil {
				once.Do(func() { first = err; cancel() })
				return
			}
			results[i] = out
		}(i)
	}
	wg.Wait()
	if first == nil && suspended {
		return nil, errSuspended
	}
	return results, first
}

// script runs a script or Action step as a child execution and waits.
func (r *run) script(ctx context.Context, s *scope, m *Step, path string, args map[string]any) (any, error) {
	snap, ok := r.p.Steps[s.prefix+m.ID]
	if !ok {
		return nil, errors.New("the step was not resolved")
	}
	label := fmt.Sprintf("Flow %s: %s", r.p.Name, m.ID)
	if m.Summary != "" {
		label += " (" + m.Summary + ")"
	}
	// The step's tag and priority route its execution.
	if m.Value.Tag != "" {
		snap.Settings.Tag = m.Value.Tag
	}
	if m.Priority != 0 {
		snap.Settings.Priority = m.Priority
	}
	prepared, err := r.m.Actions.PrepareStep(snap, args, label, m.Timeout, r.p.Caps...)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.stage++
	stage := r.stage
	r.mu.Unlock()
	child, err := r.m.Jobs.EnqueueChild(ctx, r.parent, stage, prepared)
	if err != nil {
		return nil, err
	}
	r.update(path, func(st *StepRun) { st.JobIDs = append(st.JobIDs, child.ID) })
	r.logf("%s: queued %s [%s].", m.ID, child.Label, child.ID)
	res, err := r.m.awaitChild(ctx, child.ID, func(state string) { r.logf("%s: %s.", m.ID, state) })
	if err != nil {
		return nil, err
	}
	if m.DeleteAfterUse {
		// The flow has the result now; the execution keeps nothing.
		if err := r.m.Jobs.Scrub(context.WithoutCancel(ctx), child.ID); err != nil {
			r.logf("%s: could not delete the execution's data: %v", m.ID, err)
		} else {
			r.logf("%s: arguments, output and result deleted after use.", m.ID)
		}
	}
	return res, nil
}

// inputs evaluates a step's input transforms.
func inputs(transforms map[string]InputTransform, vars map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for name, t := range transforms {
		v, err := transform(t, vars)
		if err != nil {
			return nil, fmt.Errorf("input %s: %w", name, err)
		}
		if v != nil {
			out[name] = v
		}
	}
	return out, nil
}

func transform(t InputTransform, vars map[string]any) (any, error) {
	if t.Type == "javascript" {
		return evaluate(t.Expr, vars)
	}
	// Static values pass through JSON, as everything else does.
	raw, err := json.Marshal(t.Value)
	if err != nil {
		return nil, err
	}
	var v any
	err = json.Unmarshal(raw, &v)
	return v, err
}

// failureReason picks the line of a failed step's output that says why:
// the last error line, or else the last line before the execution's own
// closing messages.
func failureReason(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		switch {
		case l == "" || strings.HasPrefix(l, "Execution ") || strings.HasPrefix(l, "Action exited with status") || strings.HasPrefix(l, "at "):
			continue
		case strings.Contains(l, "Error") || strings.Contains(l, "error"):
			return short(l)
		case last == "":
			last = l
		}
	}
	return short(last)
}
