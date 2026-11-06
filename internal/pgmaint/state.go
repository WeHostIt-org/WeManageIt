// Package pgmaint keeps Core's PostgreSQL right before Core starts: it
// moves the bundled database container to the pgvector image (Compose, when
// Core has the Docker socket) and rebuilds text indexes when the database
// orders text differently than when they were built. While it works, Core
// serves only a progress page (GET /api/maintenance); see
// docs/design/pgvector-migration.
package pgmaint

import (
	"sync"
	"time"
)

// Step statuses.
const (
	Waiting = "waiting"
	Running = "running"
	Done    = "done"
	Skipped = "skipped"
	Failed  = "failed"
)

// Outcomes of a maintenance run.
const (
	OutcomeRunning = "running"
	// OutcomeDone: everything planned happened.
	OutcomeDone = "done"
	// OutcomeKept: the image switch failed and the previous database was
	// kept; Core starts without pgvector.
	OutcomeKept = "kept"
	// OutcomeFailed: Core cannot start (the log says why).
	OutcomeFailed = "failed"
)

// Progress is a step's measurable progress. Nothing in it names a table,
// index or value: the page is public.
type Progress struct {
	Done       int64 `json:"done"`
	Total      int64 `json:"total"`
	BytesDone  int64 `json:"bytesDone"`
	BytesTotal int64 `json:"bytesTotal"`
	// ETASeconds is an estimate of the time left, 0 when unknown.
	ETASeconds int64 `json:"etaSeconds"`
}

// Step is one step on the progress page.
type Step struct {
	Key      string    `json:"key"`
	Label    string    `json:"label"`
	Status   string    `json:"status"`
	Detail   string    `json:"detail"`
	Progress *Progress `json:"progress,omitempty"`
}

// Snapshot is what GET /api/maintenance answers.
type Snapshot struct {
	Active bool `json:"active"`
	// Reason is pgvector (the image switch) or collation (only a rebuild).
	Reason     string     `json:"reason"`
	Version    string     `json:"version"`
	Outcome    string     `json:"outcome"`
	Message    string     `json:"message"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Steps      []Step     `json:"steps"`
}

// State is the progress of a maintenance run, safe for concurrent use.
type State struct {
	mu sync.Mutex
	s  Snapshot
}

// NewState starts a run with steps, all waiting.
func NewState(reason, version string, steps ...Step) *State {
	for i := range steps {
		steps[i].Status = Waiting
	}
	return &State{s: Snapshot{Active: true, Reason: reason, Version: version, Outcome: OutcomeRunning, StartedAt: time.Now().UTC(), Steps: steps}}
}

// Snapshot is a copy of the state.
func (st *State) Snapshot() Snapshot {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := st.s
	out.Steps = make([]Step, len(st.s.Steps))
	for i, s := range st.s.Steps {
		if s.Progress != nil {
			p := *s.Progress
			s.Progress = &p
		}
		out.Steps[i] = s
	}
	return out
}

func (st *State) step(key string, f func(*Step)) {
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.s.Steps {
		if st.s.Steps[i].Key == key {
			f(&st.s.Steps[i])
			return
		}
	}
}

// Set changes a step's status and detail; a done, skipped or failed step
// loses its progress bar.
func (st *State) Set(key, status, detail string) {
	st.step(key, func(s *Step) {
		s.Status, s.Detail = status, detail
		if status != Running {
			s.Progress = nil
		}
	})
}

// Report sets a running step's progress.
func (st *State) Report(key string, p Progress) {
	st.step(key, func(s *Step) { s.Progress = &p })
}

// Finish ends the run.
func (st *State) Finish(outcome, message string) {
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now().UTC()
	st.s.Outcome, st.s.Message, st.s.FinishedAt = outcome, message, &now
}

// Drop removes steps that will not run (the image switch's, when only a
// rebuild is needed).
func (st *State) Drop(keys ...string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	drop := map[string]bool{}
	for _, k := range keys {
		drop[k] = true
	}
	kept := st.s.Steps[:0]
	for _, s := range st.s.Steps {
		if !drop[s.Key] {
			kept = append(kept, s)
		}
	}
	st.s.Steps = kept
}

// SetReason changes the run's reason.
func (st *State) SetReason(reason string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.s.Reason = reason
}

// eta estimates the seconds left after fraction of the work took elapsed.
func eta(elapsed time.Duration, fraction float64) int64 {
	if fraction <= 0.01 || fraction >= 1 || elapsed < 3*time.Second {
		return 0
	}
	return int64(elapsed.Seconds() * (1 - fraction) / fraction)
}
