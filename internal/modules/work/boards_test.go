package work

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

// TestBetween: a rank always falls strictly between its neighbours, also
// after many inserts at the same place.
func TestBetween(t *testing.T) {
	first, _ := Between("", "")
	ranks := []string{first}
	for i := 0; i < 2000; i++ {
		j := rand.Intn(len(ranks) + 1)
		lo, hi := "", ""
		if j > 0 {
			lo = ranks[j-1]
		}
		if j < len(ranks) {
			hi = ranks[j]
		}
		if i%3 == 0 { // keep inserting at the front too
			j, lo, hi = 0, "", ranks[0]
		}
		r, ok := Between(lo, hi)
		if !ok {
			if len(lo) < maxRank && len(hi) < maxRank {
				t.Fatalf("no rank between %q and %q", lo, hi)
			}
			continue
		}
		if (lo != "" && r <= lo) || (hi != "" && r >= hi) {
			t.Fatalf("Between(%q, %q) = %q", lo, hi, r)
		}
		ranks = append(ranks[:j], append([]string{r}, ranks[j:]...)...)
	}
	if !sort.StringsAreSorted(ranks) {
		t.Fatal("ranks out of order")
	}
}

func TestBoardsAndSprints(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	stranger := h.person("sam", "operator", "")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment"}},
	}}, 200)

	// Boards: administrators make them; people who may browse see them.
	h.call(op, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Team", Kind: "scrum"}, 403)
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Team", Kind: "scrum"}, 201))
	h.call(stranger, "GET", "/api/work/boards/"+board.ID, nil, 404)
	if list := decode[[]Board](t, h.call(stranger, "GET", "/api/work/boards", nil, 200)); len(list) != 0 {
		t.Fatal("a stranger lists the board")
	}
	if len(board.Config.Columns) < 2 {
		t.Fatalf("columns %+v", board.Config.Columns)
	}

	var keys []string
	for i, pts := range []float64{3, 5, 8} {
		is := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: fmt.Sprintf("Task %d", i)}, 201))
		h.call(op, "PUT", "/api/work/issues/"+is.Key, map[string]any{"revision": is.Revision, "storyPoints": pts}, 200)
		keys = append(keys, is.Key)
	}

	// Planning a sprint needs Manage Sprints; ada administers.
	h.call(op, "POST", "/api/work/boards/"+board.ID+"/sprints", SprintInput{Name: "Sprint 1"}, 403)
	sp := decode[Sprint](t, h.call(admin, "POST", "/api/work/boards/"+board.ID+"/sprints", SprintInput{Name: "Sprint 1", Goal: "Ship"}, 201))
	h.call(op, "POST", "/api/work/sprints/"+sp.ID+"/issues", SprintIssues{Add: keys}, 200)
	sp = decode[Sprint](t, h.call(admin, "GET", "/api/work/sprints/"+sp.ID, nil, 200))
	if sp.Issues != 3 || sp.Estimate != 16 {
		t.Fatalf("planned %+v", sp)
	}
	sp = decode[Sprint](t, h.call(admin, "POST", "/api/work/sprints/"+sp.ID+"/start", SprintInput{Version: sp.Version}, 200))
	if sp.State != "active" {
		t.Fatalf("started %+v", sp)
	}
	burn := decode[Report](t, h.call(op, "GET", "/api/work/boards/"+board.ID+"/reports/burndown", nil, 200))
	if len(burn.Series) == 0 || len(burn.Series[0].Points) == 0 || burn.Series[0].Points[0].Value != 16 {
		t.Fatalf("burndown %+v", burn)
	}

	// Moving a card to the last column uses a transition to its status.
	view := decode[BoardView](t, h.call(op, "GET", "/api/work/boards/"+board.ID+"/cards", nil, 200))
	if len(view.Cards) != 3 || view.Sprint == nil {
		t.Fatalf("board %+v", view)
	}
	last := len(view.Columns) - 1
	card := view.Cards[0]
	h.call(stranger, "POST", "/api/work/boards/"+board.ID+"/move", MoveInput{Issue: card.Key, Column: last, Revision: card.Revision}, 404)
	h.call(op, "POST", "/api/work/boards/"+board.ID+"/move", MoveInput{Issue: card.Key, Column: last, Revision: card.Revision}, 204)
	// The same move from a stale revision is refused.
	h.call(op, "POST", "/api/work/boards/"+board.ID+"/move", MoveInput{Issue: card.Key, Column: 0, Revision: card.Revision}, 409)
	if is := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+card.Key, nil, 200)); is.StatusCategory != "done" {
		t.Fatalf("moved to %s", is.StatusName)
	}

	// Every report answers.
	for _, k := range ReportKinds {
		h.call(op, "GET", "/api/work/boards/"+board.ID+"/reports/"+k, nil, 200)
	}
	h.call(op, "GET", "/api/work/boards/"+board.ID+"/reports/nope", nil, 404)
	h.call(stranger, "GET", "/api/work/boards/"+board.ID+"/reports/burnup", nil, 404)

	// Completing carries what is not done to the backlog and keeps the
	// report.
	sp = decode[Sprint](t, h.call(admin, "GET", "/api/work/sprints/"+sp.ID, nil, 200))
	sp = decode[Sprint](t, h.call(admin, "POST", "/api/work/sprints/"+sp.ID+"/complete", CompleteInput{CarryTo: "backlog", Version: sp.Version}, 200))
	if sp.State != "closed" || sp.Report == nil || sp.Report.Committed != 16 || sp.Report.Completed != card.storyPoints() {
		t.Fatalf("completed %+v %+v", sp, sp.Report)
	}
	vel := decode[Report](t, h.call(op, "GET", "/api/work/boards/"+board.ID+"/reports/velocity", nil, 200))
	if len(vel.Categories) != 1 || vel.Bars[1].Values[0] != card.storyPoints() {
		t.Fatalf("velocity %+v", vel)
	}
	back := decode[Backlog](t, h.call(op, "GET", "/api/work/boards/"+board.ID+"/backlog", nil, 200))
	if back.Backlog.Total != 2 {
		t.Fatalf("backlog %+v", back.Backlog)
	}
	// A retrospective needs comment rights.
	h.call(stranger, "PUT", "/api/work/sprints/"+sp.ID+"/retro", RetroInput{WentWell: "x", Version: sp.Version}, 404)
	h.call(op, "PUT", "/api/work/sprints/"+sp.ID+"/retro", RetroInput{WentWell: "<b>Pairing</b>", Version: sp.Version}, 200)

	// Ranking at once from many people keeps every rank distinct.
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		is := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: fmt.Sprintf("Rank %d", i)}, 201))
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			h.call(op, "POST", "/api/work/issues/"+key+"/rank", RankInput{Before: keys[0]}, 204)
		}(is.Key)
	}
	wg.Wait()
	var dup int
	if err := h.m.DB.QueryRow(ctxP, `SELECT count(*)-count(DISTINCT rank) FROM work_issues`).Scan(&dup); err != nil || dup != 0 {
		t.Fatalf("%d duplicate ranks: %v", dup, err)
	}

	// Performance: a backlog of 20,000 issues pages and ranks fast; a
	// kanban board of 2,000 open cards loads fast.
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_issues(tenant_id,id,project_id,number,key,type_id,summary,status_id,workflow_id,reporter_id,reporter_name,rank,search)
 SELECT tenant_id,gen_random_uuid(),project_id,1000+g,'OPS-'||(1000+g),type_id,'Bulk '||g,status_id,workflow_id,reporter_id,reporter_name,'h'||lpad((1000+g)::text,12,'0'),search
 FROM work_issues, generate_series(1,20000) g WHERE key=$1`, keys[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `ANALYZE work_issues`); err != nil {
		t.Fatal(err)
	}
	// The backlog's ranking reads the rank index.
	var plan []string
	rows, err := h.m.DB.Query(ctxP, `EXPLAIN SELECT id FROM work_issues WHERE tenant_id=1 AND project_id=(SELECT project_id FROM work_issues WHERE key=$1) AND deleted_at IS NULL ORDER BY rank COLLATE "C" LIMIT 100 OFFSET 10000`, keys[1])
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		_ = rows.Scan(&line)
		plan = append(plan, line)
	}
	rows.Close()
	if !strings.Contains(strings.Join(plan, "\n"), "work_issues_rank") {
		t.Errorf("the backlog does not use the rank index:\n%s", strings.Join(plan, "\n"))
	}
	timed := perfBudget(t)
	timed("backlog page", 3*time.Second, func() {
		if b := decode[Backlog](t, h.call(op, "GET", "/api/work/boards/"+board.ID+"/backlog?limit=100&offset=10000", nil, 200)); len(b.Backlog.Items) != 100 {
			t.Fatalf("page of %d", len(b.Backlog.Items))
		}
	})
	timed("rank", 2*time.Second, func() {
		h.call(op, "POST", "/api/work/issues/OPS-15000/rank", RankInput{Before: "OPS-1001"}, 204)
	})
	kanban := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Flow", Kind: "kanban"}, 201))
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET deleted_at=now() WHERE number>3000`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `ANALYZE work_issues`); err != nil {
		t.Fatal(err)
	}
	timed("board of 2,000 cards", 4*time.Second, func() {
		if v := decode[BoardView](t, h.call(op, "GET", "/api/work/boards/"+kanban.ID+"/cards", nil, 200)); len(v.Cards) < 2000 {
			t.Fatalf("%d cards", len(v.Cards))
		}
	})
}

// perfBudget times work after one warm-up run, best of three. The budget
// fails the test only with WMI_PERF=1 (a quiet machine); otherwise the
// time is logged, as loaded CI runners vary.
func perfBudget(t *testing.T) func(what string, budget time.Duration, f func()) {
	strict := os.Getenv("WMI_PERF") == "1"
	return func(what string, budget time.Duration, f func()) {
		f()
		best := time.Duration(1 << 62)
		for i := 0; i < 3; i++ {
			start := time.Now()
			f()
			best = min(best, time.Since(start))
		}
		if strict && best > budget {
			t.Errorf("%s took %s, budget %s", what, best, budget)
		} else {
			t.Logf("%s took %s (budget %s)", what, best, budget)
		}
	}
}

func (c Card) storyPoints() float64 {
	if c.StoryPoints == nil {
		return 0
	}
	return *c.StoryPoints
}
