package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/rightsizing"
)

// TestRightSizingOnCore applies a recommendation through Core's real
// Approvals, authorization, container editor and audit trail.
func TestRightSizingOnCore(t *testing.T) {
	engine := newFakeEngine()
	id := strings.Repeat("0", 60) + "2000"
	const mib = 1 << 20
	engine.containers[id] = map[string]any{"Id": id, "Name": "/cache", "Config": map[string]any{"Image": "cache:1", "Env": []any{"PASSWORD=hunter2"}},
		"HostConfig": map[string]any{"NanoCpus": 2_000_000_000, "Memory": 2048 * mib}, "State": map[string]any{"Running": true, "Status": "running"}, "Mounts": []any{}, "NetworkSettings": map[string]any{"Networks": map[string]any{}}}
	// The fake engine keeps a replaced container's name and restart policy.
	engine.Extra = func(w http.ResponseWriter, r *http.Request, path string, _ []byte) bool {
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) != 3 || parts[2] != "rename" && parts[2] != "update" {
			return false
		}
		if c := engine.find(parts[1]); parts[2] == "rename" {
			c["Name"] = "/" + r.URL.Query().Get("name")
			w.WriteHeader(204)
		} else {
			_, _ = w.Write([]byte("{}"))
		}
		return true
	}
	f := newInfraFixture(t, "rightsizing", engine)
	oscar, bea := f.user("oscar", "operator"), f.user("bea", "admin")
	db := f.app.Auth.DB
	var server string
	if err := db.QueryRow(f.ctx, `SELECT id::text FROM environments WHERE name='engine'`).Scan(&server); err != nil {
		t.Fatal(err)
	}
	limit := func(now, want float64) rightsizing.Limit {
		return rightsizing.Limit{Limit: &now, Recommended: want, Change: "lower"}
	}
	value, _ := json.Marshal(rightsizing.Container{ServerID: server, Server: "engine", Name: "cache", CPU: limit(2, .25), Memory: limit(2048*mib, 256*mib),
		Verdict: "lower", Evidence: rightsizing.Evidence{From: time.Now().Add(-14 * 24 * time.Hour), To: time.Now(), Coverage: 99, Confidence: "high"}})
	if _, err := db.Exec(f.ctx, `INSERT INTO rightsizing_items(server_id,kind,name,value,computed_at) VALUES($1,'container','cache',$2,now())`, server, value); err != nil {
		t.Fatal(err)
	}
	in := rightsizing.RequestInput{ServerID: server, Container: "cache", CPU: .25, Memory: 256 * mib}
	f.call(oscar, "POST", "/api/right-sizing/requests", in, 403)
	var q rightsizing.Request
	f.decode(f.call(f.admin, "POST", "/api/right-sizing/requests", in, 201), &q)
	if q.State != "approval" || q.ApprovalID == "" {
		t.Fatalf("%+v", q)
	}
	jobs := func() (n int) {
		t.Helper()
		if err := db.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE kind='container.replace'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Nothing happens before the answer, and an operator may not give it.
	f.call(oscar, "POST", "/api/approvals/"+q.ApprovalID+"/approve", map[string]any{}, 404)
	if jobs() != 0 {
		t.Fatal("the container is replaced before the approval")
	}
	f.call(bea, "POST", "/api/approvals/"+q.ApprovalID+"/approve", map[string]any{}, 200)
	var report rightsizing.Report
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		f.decode(f.call(f.admin, "GET", "/api/right-sizing/requests", nil, 200), &report)
		if s := report.Requests[0].State; s == "applied" || s == "failed" {
			break
		}
	}
	if q = report.Requests[0]; q.State != "applied" || q.ExecutionID == "" || report.MemoryFreed != 1792*mib || jobs() != 1 {
		var output string
		_ = db.QueryRow(f.ctx, `SELECT output FROM jobs WHERE id::text=$1`, q.ExecutionID).Scan(&output)
		t.Fatalf("%+v\n%s", report, output)
	}
	created := engine.seen("POST /containers/create")
	if len(created) != 1 {
		t.Fatalf("created: %v", created)
	}
	for _, want := range []string{`"Memory":268435456`, `"MemorySwap":536870912`, `"NanoCpus":250000000`, `"Image":"cache:1"`} {
		if !strings.Contains(created[0], want) {
			t.Errorf("%s is missing from %s", want, created[0])
		}
	}
	// Everything is audited as the change of the person who asked, and what
	// Core's API did for them says that it came from right-sizing.
	rows, err := db.Query(f.ctx, `SELECT action||' '||COALESCE(details->>'route','')||' '||actor||' '||COALESCE(details->>'via','') FROM audit WHERE actor LIKE 'infra-admin%' ORDER BY action`)
	if err != nil {
		t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	trail := strings.Join(list, "\n")
	for _, want := range []string{`(?m)^rightsizing\.request `, `(?m)^rightsizing\.apply `, `(?m)/replace infra-admin.*right-sizing`} {
		if !regexp.MustCompile(want).MatchString(trail) {
			t.Errorf("%s is missing from the audit trail:\n%s", want, trail)
		}
	}
	// The container keeps its environment; the trail does not.
	if !strings.Contains(created[0], "hunter2") {
		t.Errorf("the environment is missing from %s", created[0])
	}
	var leaked bool
	if err := db.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM audit WHERE details::text LIKE '%hunter2%')`).Scan(&leaked); err != nil || leaked {
		t.Errorf("the audit trail holds an environment value: %v %v", leaked, err)
	}
}
