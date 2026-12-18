package work

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// TestRankHelpers: ranks never pass their bounds and stay short.
func TestRankHelpers(t *testing.T) {
	// Nothing sorts between a rank and itself followed by 0, nor after b.
	for _, c := range [][2]string{{"h", "h0"}, {"b", "a"}, {"q", "q"}} {
		if r, ok := Between(c[0], c[1]); ok {
			t.Fatalf("Between(%q, %q) = %q", c[0], c[1], r)
		}
	}
	// Appending keeps the length (WK3 review finding 1: about 768 issues).
	r := ""
	for i := 0; i < 20000; i++ {
		next := nextRank(r)
		if next <= r || len(next) > len(firstRank) {
			t.Fatalf("after %q came %q", r, next)
		}
		r = next
	}
	// Spreading puts n sorted ranks strictly inside the bounds.
	for _, c := range [][2]string{{"", ""}, {"h", "h1"}, {"h0001", "h00011"}, {"a", ""}, {"", "0001"}, {"azzzz", "b"}} {
		got, ok := spread(c[0], c[1], 200)
		if !ok {
			t.Fatalf("spread(%q, %q) failed", c[0], c[1])
		}
		if !sort.StringsAreSorted(got) || got[0] <= c[0] || (c[1] != "" && got[len(got)-1] >= c[1]) {
			t.Fatalf("spread(%q, %q) = %v…", c[0], c[1], got[:3])
		}
		for i := 1; i < len(got); i++ {
			if got[i] == got[i-1] {
				t.Fatal("duplicate rank")
			}
		}
	}
	// Random inserts with spreading never break the order.
	ranks := []string{}
	for i := 0; i < 3000; i++ {
		j := rand.Intn(len(ranks) + 1)
		if i%2 == 0 {
			j = 0
		}
		lo, hi := "", ""
		if j > 0 {
			lo = ranks[j-1]
		}
		if j < len(ranks) {
			hi = ranks[j]
		}
		r, ok := Between(lo, hi)
		if !ok || len(r) > maxRank {
			ranks, _ = spread("", "", len(ranks))
			continue
		}
		ranks = append(ranks[:j], append([]string{r}, ranks[j:]...)...)
	}
	if !sort.StringsAreSorted(ranks) {
		t.Fatal("ranks out of order")
	}
}

func TestRankReview(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "RK", Name: "Ranks", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/RK/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/RK/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment", "delete"}},
	}}, 200)

	// 1. Several thousand issues are created through the real path.
	var keys []string
	for i := 0; i < 2500; i++ {
		is := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "RK", TypeID: ty["Task"], Summary: fmt.Sprintf("Issue %d", i)}, 201))
		keys = append(keys, is.Key)
	}
	var longest, dup int
	if err := h.m.DB.QueryRow(ctxP, `SELECT max(length(rank)),count(*)-count(DISTINCT rank) FROM work_issues`).Scan(&longest, &dup); err != nil || longest > len(firstRank) || dup != 0 {
		t.Fatalf("ranks: longest %d, %d duplicates, %v", longest, dup, err)
	}
	inOrder := func(what string) {
		t.Helper()
		var bad int
		if err := h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM (SELECT rank,lag(rank) OVER (ORDER BY rank COLLATE "C") prev FROM work_issues WHERE deleted_at IS NULL) x WHERE rank=prev`).Scan(&bad); err != nil || bad != 0 {
			t.Fatalf("%s: %d equal ranks %v", what, bad, err)
		}
	}

	// 4 and 10. Ranking to the top again and again spreads out a window,
	// never past the column's limit; trashed issues keep their ranks.
	h.call(op, "DELETE", "/api/work/issues/"+keys[3], nil, 200)
	var trashedRank string
	_ = h.m.DB.QueryRow(ctxP, `SELECT rank FROM work_issues WHERE key=$1`, keys[3]).Scan(&trashedRank)
	top := keys[0]
	for i := 0; i < 600; i++ {
		k := keys[2400+i%100]
		h.call(op, "POST", "/api/work/issues/"+k+"/rank", RankInput{Before: top}, 204)
		top = k
	}
	if err := h.m.DB.QueryRow(ctxP, `SELECT max(length(rank)) FROM work_issues`).Scan(&longest); err != nil || longest > hardRank {
		t.Fatalf("longest rank %d", longest)
	}
	var first string
	_ = h.m.DB.QueryRow(ctxP, `SELECT key FROM work_issues WHERE deleted_at IS NULL ORDER BY rank COLLATE "C" LIMIT 1`).Scan(&first)
	if first != top {
		t.Fatalf("first is %s, want %s", first, top)
	}
	var nowRank string
	_ = h.m.DB.QueryRow(ctxP, `SELECT rank FROM work_issues WHERE key=$1`, keys[3]).Scan(&nowRank)
	if nowRank != trashedRank {
		t.Fatal("a trashed issue's rank changed")
	}
	inOrder("after ranking")

	// 5. Ranking and status changes at once never deadlock.
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "RK", Name: "Team", Kind: "kanban"}, 201))
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures []string
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k := keys[10+i%4]
			var rec int
			if i%2 == 0 {
				rec = h.resp(op, "POST", "/api/work/issues/"+k+"/rank", RankInput{Before: keys[20+i%3]}).Code
			} else {
				is := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+k, nil, 200))
				rec = h.resp(op, "POST", "/api/work/boards/"+board.ID+"/move", MoveInput{Issue: k, Column: 1 + i%2, After: keys[30], Revision: is.Revision}).Code
			}
			if rec >= 500 {
				mu.Lock()
				failures = append(failures, fmt.Sprint(rec))
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("server errors under concurrent moves: %v", failures)
	}

	// Sprints: a scrum board.
	scrum := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "RK", Name: "Sprints", Kind: "scrum"}, 201))
	sp := decode[Sprint](t, h.call(admin, "POST", "/api/work/boards/"+scrum.ID+"/sprints", SprintInput{Name: "S1"}, 201))
	other := decode[Sprint](t, h.call(admin, "POST", "/api/work/boards/"+scrum.ID+"/sprints", SprintInput{Name: "S2"}, 201))
	// 7. IDs work as well as keys, in any case.
	id100 := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+keys[100], nil, 200)).ID
	h.call(op, "POST", "/api/work/sprints/"+sp.ID+"/issues", SprintIssues{Add: []string{strings.ToUpper(id100), strings.ToLower(keys[101]), keys[102]}}, 200)
	// 6. Removing through another sprint's route is refused.
	h.call(op, "POST", "/api/work/sprints/"+other.ID+"/issues", SprintIssues{Remove: []string{keys[101]}}, 409)
	sp = decode[Sprint](t, h.call(admin, "GET", "/api/work/sprints/"+sp.ID, nil, 200))
	sp = decode[Sprint](t, h.call(admin, "POST", "/api/work/sprints/"+sp.ID+"/start", SprintInput{Version: sp.Version}, 200))
	// 3. An active sprint's scope needs Manage Sprints.
	h.call(op, "POST", "/api/work/sprints/"+sp.ID+"/issues", SprintIssues{Add: []string{keys[103]}}, 403)
	h.call(op, "POST", "/api/work/sprints/"+sp.ID+"/issues", SprintIssues{Remove: []string{keys[101]}}, 403)
	h.call(op, "POST", "/api/work/sprints/"+other.ID+"/issues", SprintIssues{Add: []string{keys[104]}}, 200)
	h.call(admin, "POST", "/api/work/sprints/"+sp.ID+"/issues", SprintIssues{Add: []string{keys[103]}}, 200)
	// 11. The list's totals agree with each sprint's.
	list := decode[[]Sprint](t, h.call(op, "GET", "/api/work/boards/"+scrum.ID+"/sprints", nil, 200))
	for _, s := range list {
		one := decode[Sprint](t, h.call(op, "GET", "/api/work/sprints/"+s.ID, nil, 200))
		if one.Issues != s.Issues || one.Estimate != s.Estimate || one.Done != s.Done {
			t.Fatalf("totals %+v vs %+v", s, one)
		}
	}
	// 8. A trashed issue leaves the sprint; restored, it comes back.
	h.call(op, "DELETE", "/api/work/issues/"+keys[102], nil, 200)
	h.call(op, "POST", "/api/work/issues/"+keys[102]+"/restore", nil, 200)
	kinds := func(key string) string {
		var out []string
		rows, _ := h.m.DB.Query(ctxP, `SELECT e.kind FROM work_sprint_events e JOIN work_issues i ON i.id=e.issue_id WHERE i.key=$1 ORDER BY e.id`, key)
		for rows.Next() {
			var k string
			_ = rows.Scan(&k)
			out = append(out, k)
		}
		rows.Close()
		return strings.Join(out, ",")
	}
	if got := kinds(keys[102]); got != "commit,removed,added" {
		t.Fatalf("events of a trashed and restored issue: %s", got)
	}
	// 9. A workflow's batch move records done and reopened.
	var done, todo string
	for _, s := range decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200)) {
		if s.Category == "done" && done == "" {
			done = s.ID
		}
		if s.Category == "todo" && todo == "" {
			todo = s.ID
		}
	}
	if err := pgx.BeginFunc(ctxP, h.m.DB, func(tx pgx.Tx) error {
		if err := moveBatchTx(ctxP, tx, 1, Viewer{UserID: admin.id, Name: "ada"}, []string{id100}, done); err != nil {
			return err
		}
		return moveBatchTx(ctxP, tx, 1, Viewer{UserID: admin.id, Name: "ada"}, []string{id100}, todo)
	}); err != nil {
		t.Fatal(err)
	}
	if got := kinds(keys[100]); got != "commit,done,reopened" {
		t.Fatalf("events of a batch-moved issue: %s", got)
	}

	// 12. Story points go up to 10,000, as the docs say.
	is := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+keys[200], nil, 200))
	h.call(op, "PUT", "/api/work/issues/"+keys[200], map[string]any{"revision": is.Revision, "storyPoints": 10001}, 400)
	h.call(op, "PUT", "/api/work/issues/"+keys[200], map[string]any{"revision": is.Revision, "storyPoints": 10000}, 200)

	// 2. Flow reports read by period and say when a limit cut them short;
	// reports are limited per person.
	saved := reportLog
	reportLog = 10
	rep := decode[Report](t, h.call(op, "GET", "/api/work/boards/"+board.ID+"/reports/cumulative-flow", nil, 200))
	reportLog = saved
	if !strings.Contains(rep.Note, "newest") {
		t.Fatalf("no note on a cut report: %q", rep.Note)
	}
	// The limit, independent of the clock and of how fast the machine is:
	// the person's count for this minute is already at the limit, so the
	// next report is refused. A minute that turns between the two steps
	// resets the count, so it is tried again (it cannot turn three times).
	limited := h.person("lim", "admin", "")
	ctxR := tenant.With(context.Background(), tenant.Platform)
	var limitedID string
	if err := h.m.DB.QueryRow(ctxR, `SELECT id::text FROM users WHERE username='lim'`).Scan(&limitedID); err != nil {
		t.Fatal(err)
	}
	refused := false
	for try := 0; try < 3 && !refused; try++ {
		if _, err := h.m.DB.Exec(ctxR, `INSERT INTO work_rate(tenant_id,user_id,kind,window_start,count) VALUES($3,$1,'report',date_trunc('minute',now()),$2)
 ON CONFLICT(tenant_id,user_id,kind) DO UPDATE SET window_start=date_trunc('minute',now()),count=$2`, limitedID, reportsPerMinute, int64(tenant.Platform)); err != nil {
			t.Fatal(err)
		}
		refused = h.resp(limited, "GET", "/api/work/boards/"+board.ID+"/reports/workload", nil).Code == http.StatusTooManyRequests
	}
	if !refused {
		t.Fatal("reports are not limited")
	}
	inOrder("at the end")
}
