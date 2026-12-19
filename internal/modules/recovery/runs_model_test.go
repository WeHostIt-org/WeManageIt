package recovery

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

// modelExecutor checks, as each step's work starts, that what it waits
// for is satisfied, and counts the starts.
type modelExecutor struct {
	*fakeExecutor
	r        *runFixture
	d        Definition
	problems []string
}

func (e *modelExecutor) Start(ctx context.Context, w Work) (Outcome, error) {
	byID, _, err := loadSteps(ctx, e.r.db, int64(tenant.Platform), w.RunID)
	if err == nil {
		e.checkReady(byID, w.StepID)
	}
	return e.fakeExecutor.Start(ctx, w)
}

func satisfied(row *stepRow) bool {
	return row != nil && (row.State == stSucceeded || row.State == stSkipped && (row.SkipBy == skipPerson || row.SkipBy == skipCondition))
}

func (e *modelExecutor) checkReady(rows map[string]*stepRow, id string) {
	for si, st := range e.d.Stages {
		for _, s := range st.Steps {
			if s.ID != id {
				continue
			}
			for _, dep := range s.DependsOn {
				if !satisfied(rows[dep]) {
					e.problems = append(e.problems, fmt.Sprintf("%s started while %s is %s", id, dep, rows[dep].State))
				}
			}
			// Every earlier stage of the same mode is clear.
			for _, earlier := range e.d.Stages[:si] {
				if earlier.Rollback != st.Rollback {
					continue
				}
				for _, o := range earlier.Steps {
					row := rows[o.ID]
					if !terminal(row.State) || (row.State == stFailed || row.State == stCancelled) && !o.Optional {
						e.problems = append(e.problems, fmt.Sprintf("%s started while earlier stage step %s is %s", id, o.ID, row.State))
					}
				}
			}
		}
	}
}

// TestRunStateMachineModel drives runs through random failures, retries,
// skips, pauses, cancels, crashes and lost claims, and checks after every
// move that no step starts before what it waits for, no work starts twice
// without a person's decision, Succeeded means every step succeeded or was
// skipped on purpose, and every run ends or names what it waits for.
func TestRunStateMachineModel(t *testing.T) {
	b := actionStep("b", "a")
	b.Optional = true
	d := Definition{Stages: []Stage{
		{ID: "s1", Name: "One", Steps: []Step{actionStep("a"), b}},
		{ID: "s2", Name: "Two", Steps: []Step{actionStep("c"), actionStep("d", "c"), actionStep("e", "d")}},
		{ID: "rb", Name: "Undo", Rollback: true, Steps: []Step{actionStep("r1"), actionStep("r2", "r1")}},
	}}
	ids := []string{"a", "b", "c", "d", "e", "r1", "r2"}
	seeds := 6
	if testing.Short() {
		seeds = 2
	}
	for seed := int64(1); seed <= int64(seeds); seed++ {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			rnd := rand.New(rand.NewSource(seed))
			r := newRunFixture(t)
			ex := &modelExecutor{fakeExecutor: r.ex, r: r, d: d}
			r.m.Executors[StepAction] = ex
			plan := r.publish("Shop", d)
			run, code, body := r.start("admin", "admin", plan.ID, StartInput{})
			if code != 201 {
				t.Fatalf("start %d %s", code, body)
			}
			allowance := map[string]int{}
			for _, id := range ids {
				allowance[id] = 1
			}
			base := "/api/recovery/runs/" + run.ID
			check := func(when string) Run {
				t.Helper()
				got := r.run("admin", "admin", run.ID)
				if len(ex.problems) > 0 {
					t.Fatalf("%s: %v", when, ex.problems)
				}
				for _, id := range ids {
					if n := r.ex.count(id); n > allowance[id] {
						t.Fatalf("%s: %s started %d times, people allowed %d", when, id, n, allowance[id])
					}
				}
				if got.State == runSucceeded {
					rows := map[string]*stepRow{}
					for _, s := range got.Steps {
						rows[s.StepID] = &stepRow{State: s.State, SkipBy: s.SkipBy}
					}
					for _, st := range d.Stages {
						for _, s := range st.Steps {
							if !st.Rollback && !satisfied(rows[s.ID]) {
								t.Fatalf("%s: succeeded with %s %s (%s)", when, s.ID, rows[s.ID].State, rows[s.ID].SkipBy)
							}
						}
					}
				}
				if got.Next.Kind == "" || got.Next.Text == "" {
					t.Fatalf("%s: the run names nothing to do: %+v", when, got.Next)
				}
				return got
			}
			pick := func(got Run, states ...string) string {
				var c []string
				for _, s := range got.Steps {
					if slices.Contains(states, s.State) {
						c = append(c, s.StepID)
					}
				}
				if len(c) == 0 {
					return ""
				}
				return c[rnd.Intn(len(c))]
			}
			for i := 0; i < 40; i++ {
				got := check(fmt.Sprint("move ", i))
				if !slices.Contains(activeRunStates, got.State) {
					break
				}
				when := fmt.Sprint("move ", i)
				switch n := rnd.Intn(20); {
				case n < 6:
					id := ids[rnd.Intn(len(ids))]
					r.ex.set(id, []string{stSucceeded, stSucceeded, stFailed, stRunning}[rnd.Intn(4)], "model")
				case n < 10:
					r.clock = r.clock.Add(time.Duration(rnd.Intn(90)) * time.Second)
					r.tick()
				case n == 10:
					if id := pick(got, stFailed, stCancelled); id != "" {
						if code, _ := r.post("admin", "admin", base+"/steps/"+id+"/retry", StepChoice{}); code == 200 {
							allowance[id]++
						}
					}
				case n == 11:
					if id := pick(got, stDecision); id != "" {
						decision := []string{"again", "done", "failed"}[rnd.Intn(3)]
						if code, _ := r.post("admin", "admin", base+"/steps/"+id+"/decide", StepChoice{Decision: decision}); code == 200 && decision == "again" {
							allowance[id]++
						}
					}
				case n == 12:
					if id := pick(got, stPending, stFailed, stDecision); id != "" {
						r.post("admin", "admin", base+"/steps/"+id+"/skip", StepChoice{Note: "model"})
					}
				case n == 13:
					r.post("admin", "admin", base+"/pause", RunAction{})
				case n == 14:
					r.post("admin", "admin", base+"/resume", RunAction{})
				case n == 15:
					r.post("admin", "admin", base+"/rollback", RunAction{Reason: "model"})
				case n == 16:
					if rnd.Intn(4) == 0 {
						r.post("admin", "admin", base+"/cancel", RunAction{Reason: "model"})
					}
				case n == 17:
					// A Core claims a step and stops before starting it.
					if id := pick(got, stPending); id != "" {
						r.m.claim(r.ctx, int64(tenant.Platform), run.ID, id, got.Mode)
					}
				default:
					// Claims lapse.
					r.clock = r.clock.Add(leaseFor + time.Second)
					r.tick()
				}
				_ = when
			}
			// No more trouble: every remaining step succeeds. The run must end
			// or name what a person must do.
			for _, id := range ids {
				r.ex.set(id, stSucceeded, "")
			}
			for i := 0; i < 15; i++ {
				r.clock = r.clock.Add(leaseFor + time.Second)
				r.tick()
			}
			got := check("settled")
			if slices.Contains(activeRunStates, got.State) && !slices.Contains([]string{"decide", "retry", "complete", "resume", "approval"}, got.Next.Kind) {
				t.Fatalf("the run is %s and waits for nobody: %+v", got.State, got.Next)
			}
		})
	}
}
