package work

import (
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/tenancy"
)

// TestWorkPerformance measures the hot read paths on a seeded tenant:
// 20,000 issues in one project (2,000 of them open on its board) beside
// four other projects of 5,000 each. It runs when WMI_PERF=1 and fails
// when a median passes the budget; the medians are logged, and
// docs/WORK.md records them.
func TestWorkPerformance(t *testing.T) {
	if os.Getenv("WMI_PERF") != "1" {
		t.Skip("WMI_PERF=1 runs the performance measurements")
	}
	h := newHarness(t)
	admin := h.person("perf-admin", "admin", "")
	types := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	ty := types[slices.IndexFunc(types, func(x IssueType) bool { return x.Name == "Task" })].ID
	var first Issue
	for _, key := range []string{"PRF", "OA", "OB", "OC", "OD"} {
		h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: key, Name: "Perf " + key, Template: "kanban"}, 201)
		x := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: key, TypeID: ty, Summary: "Seed"}, 201))
		if key == "PRF" {
			first = x
		}
		n := 5000
		if key == "PRF" {
			n = 20000
		}
		// Copies of the first issue: 10% open, the rest done long ago, a
		// due date on every fifth, words for search.
		if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_issues(tenant_id,id,project_id,number,key,type_id,summary,status_id,priority,reporter_id,reporter_name,
 assignee_id,assignee_name,labels,workflow_id,rank,search,created_at,updated_at,resolved_at,due_date,start_date)
 SELECT i.tenant_id,gen_random_uuid(),i.project_id,i.number+g,$2||'-'||(i.number+g),i.type_id,'Seeded '||(ARRAY['backup','disk','network','login','deploy'])[1+g%5]||' issue '||g,
 CASE WHEN g%10=0 THEN i.status_id ELSE (SELECT s.id FROM work_statuses s WHERE s.tenant_id=i.tenant_id AND s.category='done' ORDER BY s.position LIMIT 1) END,
 i.priority,i.reporter_id,i.reporter_name,CASE WHEN g%3=0 THEN $3 ELSE '' END,CASE WHEN g%3=0 THEN 'perf-admin' ELSE '' END,
 CASE WHEN g%7=0 THEN ARRAY['ops'] ELSE '{}' END,i.workflow_id,lpad(g::text,10,'0'),to_tsvector('simple','Seeded '||(ARRAY['backup','disk','network','login','deploy'])[1+g%5]||' issue '||g),
 now()-make_interval(mins=>g),now()-make_interval(mins=>g),CASE WHEN g%10=0 THEN NULL ELSE now()-interval '200 days' END,
 CASE WHEN g%5=0 THEN current_date+(g%80) END,CASE WHEN g%5=0 THEN current_date+(g%80)-3 END
 FROM work_issues i, generate_series(1,$4) g WHERE i.id=$1::uuid`, x.ID, key, admin.id, n); err != nil {
			t.Fatal(err)
		}
	}
	// Core builds these online at start (tenancy.TenantIndexes).
	for _, ix := range tenancy.TenantIndexes {
		if ix.Table == "work_issues" {
			if _, err := h.m.DB.Exec(h.ctx, `CREATE INDEX IF NOT EXISTS `+ix.Name+` ON work_issues `+ix.Def); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := h.m.DB.Exec(h.ctx, `ANALYZE work_issues, work_statuses, work_issue_types, work_projects`); err != nil {
		t.Fatal(err)
	}
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "PRF", Name: "Flow", Kind: "kanban"}, 201)).ID
	paths := []struct{ name, path string }{
		{"Issue list, newest", "/api/work/issues?project=PRF"},
		{"Issue list, created", "/api/work/issues?project=PRF&sort=created"},
		{"Issue list, open and mine", "/api/work/issues?project=PRF&category=open&assignee=me"},
		{"Issue list, status", "/api/work/issues?project=PRF&status=" + first.StatusID},
		{"Issue list, text", "/api/work/issues?project=PRF&q=network"},
		{"Issue list, all projects", "/api/work/issues"},
		{"Issue view", "/api/work/issues/PRF-15000"},
		{"Board (2,000 open cards)", "/api/work/boards/" + board + "/cards"},
		{"Timeline", "/api/work/timeline?projects=PRF&level=0"},
	}
	budget := 750 * time.Millisecond
	if os.Getenv("WMI_PERF_EXPLAIN") == "1" {
		var pid string
		_ = h.m.DB.QueryRow(h.ctx, `SELECT id::text FROM work_projects WHERE key='PRF'`).Scan(&pid)
		for _, q := range []string{`SELECT count(*)` + rowJoins + ` WHERE i.tenant_id=1 AND i.project_id=ANY($1::uuid[]) AND i.deleted_at IS NULL`,
			`SELECT i.id::text,i.key,i.summary,i.rank` + rowJoins + ` LEFT JOIN work_issues e ON e.id=i.parent_id AND e.tenant_id=i.tenant_id AND e.deleted_at IS NULL WHERE i.tenant_id=1 AND i.project_id=($1::uuid[])[1] AND i.deleted_at IS NULL AND t.level>=-1 AND (s.category<>'done' OR i.resolved_at IS NULL OR i.resolved_at > now()-make_interval(days=>14)) ORDER BY i.rank COLLATE "C",i.number LIMIT 2001`} {
			rows, _ := h.m.DB.Query(h.ctx, `EXPLAIN ANALYZE `+q, []string{pid})
			for rows.Next() {
				var line string
				_ = rows.Scan(&line)
				t.Log(line)
			}
			rows.Close()
		}
	}
	var report []string
	for _, p := range paths {
		var took []time.Duration
		for range 5 {
			start := time.Now()
			rec := h.resp200(admin, p.path)
			took = append(took, time.Since(start))
			if rec.Code != 200 {
				t.Fatalf("%s: %d %s", p.name, rec.Code, rec.Body.String())
			}
		}
		slices.Sort(took)
		med := took[len(took)/2]
		report = append(report, fmt.Sprintf("| %s | %d ms |", p.name, med.Milliseconds()))
		if med > budget {
			t.Errorf("%s: median %v is over the %v budget", p.name, med, budget)
		}
	}
	t.Log("\n| Read | Median |\n| --- | --- |\n" + strings.Join(report, "\n"))
}

func (h *harness) resp200(p person, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("X-Test-User", p.id)
	req.Header.Set("X-Test-Name", p.name)
	req.Header.Set("X-Test-Role", p.role)
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec
}
