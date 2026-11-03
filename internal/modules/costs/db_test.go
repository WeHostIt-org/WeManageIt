package costs

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

const (
	s1 = "11111111-1111-4111-8111-111111111111"
	s2 = "22222222-2222-4222-8222-222222222222"
)

func testDB(t *testing.T) *pgxpool.Pool {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "costs_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	// The columns of Core's tables the Cost view reads.
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version));


CREATE TABLE IF NOT EXISTS inventory_assets(id uuid PRIMARY KEY,key text NOT NULL UNIQUE,kind text NOT NULL,name text NOT NULL DEFAULT '',facts jsonb NOT NULL DEFAULT '{}',
 perm_kind text NOT NULL DEFAULT '',perm_id text NOT NULL DEFAULT '',merged_into uuid,state text NOT NULL DEFAULT 'present');
CREATE TABLE IF NOT EXISTS inventory_edges(id uuid PRIMARY KEY,from_id uuid NOT NULL,to_id uuid NOT NULL,type text NOT NULL,state text NOT NULL DEFAULT 'active');`); err != nil {
		t.Fatal(err)
	}
	return db
}

type fakePlugin struct {
	mu    sync.Mutex
	pages map[string][]string // month → pages
	calls int
}

func (f *fakePlugin) lines(_ context.Context, plugin, conn, month, cursor string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	pages := f.pages[month]
	i := 0
	if cursor != "" {
		i = int(cursor[1] - '0')
	}
	if i >= len(pages) {
		return json.RawMessage(`{"lines":[],"cursor":null,"months":[]}`), nil
	}
	next := "null"
	if i+1 < len(pages) {
		next = `"p` + string(rune('0'+i+1)) + `"`
	}
	return json.RawMessage(`{"lines":[` + pages[i] + `],"cursor":` + next + `,"months":[{"month":"2026-10","closed":false,"source":"usage"},{"month":"2026-09","closed":true,"source":"invoice"}]}`), nil
}

func ovhLine(kind, id, month, amount, currency, lineKind, origin, scope string) string {
	ref := "null"
	if kind != "" {
		ref = `{"provider":"ovh","connection":"c1","scope":"` + scope + `","kind":"ovh:` + kind + `","id":"` + id + `"}`
	}
	return `{"ref":` + ref + `,"scope":"` + scope + `","month":"` + month + `","amount":{"amount":"` + amount + `","currency":"` + currency + `"},"kind":"` + lineKind +
		`","source":"` + origin + `","service":"` + kind + `","description":"` + kind + ` ` + id + `","labels":{}}`
}

func asUser(r *http.Request, id, role string) *http.Request {
	return r.WithContext(platform.WithUser(r.Context(), platform.User{ID: id, Username: id, Role: role}))
}

func TestCostView(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, db); err != nil {
		t.Fatal("second New:", err)
	}
	now := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO environments(id,name,endpoint,tags) VALUES($1,'web-01','','{env:production,web}'),($2,'db-01','','{env:staging}')`, s1, s2)
	exec(`INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'web','')`, platform.ID(), s1)
	srv, ded, vol, ins := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	exec(`INSERT INTO inventory_assets(id,key,kind,perm_kind,perm_id) VALUES($1,'server:'||$2,'server','server',$2)`, srv, s1)
	exec(`INSERT INTO inventory_assets(id,key,kind,merged_into) VALUES($1,'wemanageit.ovh:dedicated:c1/ns1','wemanageit.ovh:dedicated',$2)`, ded, srv)
	exec(`INSERT INTO inventory_assets(id,key,kind) VALUES($1,'wemanageit.ovh:volume:c1/vol1','wemanageit.ovh:volume'),($2,'wemanageit.ovh:instance:c1/i-9','wemanageit.ovh:instance')`, vol, ins)
	exec(`INSERT INTO inventory_edges VALUES($1,$2,$3,'stores-on','active')`, platform.ID(), vol, ded)
	exec(`INSERT INTO cost_rates VALUES('2026-10-15','USD',2),('2026-09-30','USD',2)`)
	for d := 1; d <= 15; d++ {
		day := time.Date(2026, 10, d, 0, 0, 0, 0, time.UTC)
		exec(`INSERT INTO cost_usage_daily VALUES($1,$2,'web','web-1',3,1),($1,$2,'web','web-2',3,1),($1,$2,'db','db-1',2,6)`, day, s1)
	}

	plugin := &fakePlugin{pages: map[string][]string{
		"2026-10": {
			ovhLine("dedicated", "ns1", "2026-10", "100", "EUR", "estimate", "usage", "service:ns1") + "," + ovhLine("volume", "vol1", "2026-10", "10", "EUR", "estimate", "usage", "service:vol1"),
			ovhLine("instance", "i-9", "2026-10", "20", "USD", "estimate", "usage", "service:p1") + "," + ovhLine("", "", "2026-10", "5", "EUR", "actual", "invoice", "account") + "," +
				ovhLine("dedicated", "ns1", "2026-10", "210", "EUR", "forecast", "usage", "service:ns1"),
		},
		"2026-09": {
			ovhLine("dedicated", "ns1", "2026-09", "200", "EUR", "actual", "invoice", "service:ns1") + "," + ovhLine("dedicated", "ns1", "2026-09", "180", "EUR", "estimate", "usage", "service:ns1") + "," +
				ovhLine("dedicated", "ns1", "2026-09", "1", "EURO", "estimate", "usage", "service:ns1"),
		},
	}}
	m.Sources = func(context.Context) ([]PluginSource, error) {
		return []PluginSource{{Plugin: "wemanageit.ovh", Name: "OVHcloud", Connection: "c1", Label: "OVHcloud · Main", Every: 6 * time.Hour, Months: 2}}, nil
	}
	m.Lines = plugin.lines
	var raised []alerts.Event
	m.Raise = func(_ context.Context, e alerts.Event) error { raised = append(raised, e); return nil }
	m.Resolve = func(context.Context, string, string) error { return nil }
	readable := map[string]bool{s2: true}
	m.CanRead = func(_ context.Context, user, kind, id string) bool { return readable[id] }

	if !m.pollSources(ctx) {
		t.Fatal("nothing read")
	}
	var invalid int
	var errText string
	if err := db.QueryRow(ctx, `SELECT invalid,error FROM cost_sources WHERE id='plugin:wemanageit.ovh:c1'`).Scan(&invalid, &errText); err != nil || invalid != 1 || errText != "" {
		t.Fatalf("source invalid=%d error=%q %v", invalid, errText, err)
	}
	// Due again only after its interval.
	calls := plugin.calls
	m.pollSources(ctx)
	if plugin.calls != calls {
		t.Fatal("read again before its interval")
	}
	att := map[string]string{}
	rows, _ := db.Query(ctx, `SELECT ref_kind||'/'||ref_id||'/'||kind, attributed||':'||COALESCE(server_id::text,'') FROM cost_lines WHERE month='2026-10-01'`)
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		att[k] = v
	}
	rows.Close()
	if att["ovh:dedicated/ns1/estimate"] != "asset:"+s1 || att["ovh:volume/vol1/estimate"] != "edge:"+s1 || att["ovh:instance/i-9/estimate"] != "unattached:" || att["//actual"] != "account:" {
		t.Fatalf("attribution %v", att)
	}
	var superseded bool
	if err := db.QueryRow(ctx, `SELECT superseded FROM cost_lines WHERE month='2026-09-01' AND kind='estimate'`).Scan(&superseded); err != nil || !superseded {
		t.Fatalf("September's estimate is not superseded: %v", err)
	}

	// A manual cost on db-01: half of October has passed.
	h := http.NewServeMux()
	m.Register(h)
	call := func(method, path, body, user, role string) *httptest.ResponseRecorder {
		t.Helper()
		r := asUser(httptest.NewRequest(method, path, bytes.NewBufferString(body)), user, role)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/api/costs/manual", `{"name":"Rack","category":"Colocation","targetKind":"server","target":"`+s2+`","amount":{"amount":"31","currency":"EUR"},"cadence":"monthly","starts":"2026-01"}`, "admin1", "admin"); w.Code != 200 {
		t.Fatalf("manual: %d %s", w.Code, w.Body)
	}
	w := call("GET", "/api/costs/summary", "", "admin1", "admin")
	var sum Summary
	json.Unmarshal(w.Body.Bytes(), &sum)
	// 100 + 10 + 20 USD (10 EUR) + 5 + 15.50 (half of 31).
	if w.Code != 200 || sum.Spend.Amount != "140.50" || sum.Forecast.Amount != "241.00" || sum.LastMonth.Amount != "231.00" || sum.Unattached.Amount != "15.00" {
		t.Fatalf("summary %d %s", w.Code, w.Body)
	}
	// web-01's 110 splits half and half by CPU and memory: web used 6 of 8
	// cores and 2 of 8 GiB, db the rest.
	w = call("GET", "/api/costs/breakdown?by=stack", "", "admin1", "admin")
	var bd Breakdown
	json.Unmarshal(w.Body.Bytes(), &bd)
	got := map[string]string{}
	for _, r := range bd.Rows {
		got[r.Label] = r.Spend.Amount
	}
	if got["web"] != "55.00" || got["db"] != "55.00" || bd.Rows[0].StackID == "" && bd.Rows[1].StackID == "" {
		t.Fatalf("stacks %s", w.Body)
	}
	w = call("GET", "/api/costs/breakdown?by=environment", "", "admin1", "admin")
	if !strings.Contains(w.Body.String(), `"label":"production"`) || !strings.Contains(w.Body.String(), `"label":"staging"`) {
		t.Fatalf("environments %s", w.Body)
	}
	// Someone with View Costs who can read only db-01.
	w = call("GET", "/api/costs/summary", "", "viewer1", "viewer")
	json.Unmarshal(w.Body.Bytes(), &sum)
	if sum.Spend.Amount != "15.50" || !sum.Restricted || len(sum.Sources) != 0 || sum.Unattached.Amount != "0.00" {
		t.Fatalf("restricted summary %s", w.Body)
	}
	if w := call("GET", "/api/costs/servers/"+s1, "", "viewer1", "viewer"); w.Code != 404 {
		t.Fatalf("unreadable Server: %d", w.Code)
	}
	if w := call("GET", "/api/costs/breakdown?by=unattached", "", "viewer1", "viewer"); !strings.Contains(w.Body.String(), `"rows":[]`) {
		t.Fatalf("unattached for a viewer: %s", w.Body)
	}
	if w := call("GET", "/api/costs/manual", "", "viewer1", "viewer"); w.Code != 403 {
		t.Fatalf("manual costs for a viewer: %d", w.Code)
	}
	w = call("GET", "/api/costs/servers/"+s1, "", "admin1", "admin")
	var sc ServerCost
	json.Unmarshal(w.Body.Bytes(), &sc)
	if sc.Spend.Amount != "110.00" || len(sc.Stacks) != 2 || sc.EstimatedDays != 1 || sc.Days != 16 {
		t.Fatalf("server %s", w.Body)
	}

	// A budget of 200 a month: forecast 241 passes it.
	if w := call("POST", "/api/costs/budgets", `{"name":"All","scopeKind":"all","amount":{"amount":"200","currency":"EUR"},"enabled":true,"onForecast":true}`, "admin1", "admin"); w.Code != 200 {
		t.Fatalf("budget %d %s", w.Code, w.Body)
	}
	time.Sleep(200 * time.Millisecond) // the save checks budgets in the background
	raised = nil
	m.checkBudgets(ctx)
	if len(raised) != 1 || raised[0].Level != "warning" || raised[0].Type != alerts.CostBudget || strings.Contains(raised[0].Message, "EUR") {
		t.Fatalf("raised %+v", raised)
	}

	// Assigning the unmatched instance ties it to db-01.
	if w := call("POST", "/api/costs/assignments", `{"ref":"ovh:instance/i-9","serverId":"`+s2+`"}`, "admin1", "admin"); w.Code != 200 {
		t.Fatalf("assign %d %s", w.Code, w.Body)
	}
	var server string
	if err := db.QueryRow(ctx, `SELECT attributed||':'||server_id FROM cost_lines WHERE ref_id='i-9'`).Scan(&server); err != nil || server != "assigned:"+s2 {
		t.Fatalf("assigned %q %v", server, err)
	}
	// A read that fails changes nothing.
	m.Lines = func(context.Context, string, string, string, string) (json.RawMessage, error) {
		return json.RawMessage(`not json`), nil
	}
	if err := m.ReadSource(ctx, "plugin:wemanageit.ovh:c1"); err == nil {
		t.Fatal("a bad answer was accepted")
	}
	var n int
	db.QueryRow(ctx, `SELECT count(*) FROM cost_lines`).Scan(&n)
	if n != 7 {
		t.Fatalf("lines after a failed read: %d", n)
	}
	// Settings need the current version.
	if w := call("PUT", "/api/costs/settings", `{"currency":"USD","allocation":"even","idle":"spread","ecb":false,"version":0}`, "admin1", "admin"); w.Code != 200 {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	if w := call("PUT", "/api/costs/settings", `{"currency":"USD","allocation":"even","idle":"spread","version":0}`, "admin1", "admin"); w.Code != 409 {
		t.Fatalf("stale settings %d", w.Code)
	}
	w = call("GET", "/api/costs/summary", "", "admin1", "admin")
	json.Unmarshal(w.Body.Bytes(), &sum)
	if sum.Currency != "USD" || sum.Spend.Amount != "281.00" {
		t.Fatalf("in USD %s", w.Body)
	}
}

// TestRollupAndNodes reads a day's container use from Observe and splits
// a Proxmox node's cost over its Guests by their configured vCPUs.
func TestRollupAndNodes(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 3, 6, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	var asked []string
	m.Vector = func(_ context.Context, expr string, at time.Time) ([]Sample, error) {
		asked = append(asked, at.Format("2006-01-02"))
		l := func(stack, name string) map[string]string {
			return map[string]string{"wmi_environment": s1, "container_label_com_docker_compose_project": stack, "name": name}
		}
		switch expr {
		case cpuExpr:
			return []Sample{{l("web", "web-1"), 7200}, {l("", "loose"), 3600}, {map[string]string{"wmi_environment": "not-a-server"}, 1}}, nil
		case memExpr:
			return []Sample{{l("web", "web-1"), gib}, {l("", "loose"), 2 * gib}}, nil
		case coreExpr:
			return []Sample{{map[string]string{"wmi_environment": s1}, 4}}, nil
		}
		return []Sample{{map[string]string{"wmi_environment": s1}, 8 * gib}}, nil
	}
	n, err := m.rollup(ctx, now)
	if err != nil || n != backfill {
		t.Fatalf("rollup %d %v", n, err)
	}
	var cpu, mem float64
	if err := db.QueryRow(ctx, `SELECT cpu_core_hours,mem_gib_hours FROM cost_usage_daily WHERE day='2026-10-02' AND stack='web'`).Scan(&cpu, &mem); err != nil || cpu != 2 || mem != 24 {
		t.Fatalf("web on 2 October: %v %v %v", cpu, mem, err)
	}
	var loose int
	db.QueryRow(ctx, `SELECT count(*) FROM cost_usage_daily WHERE stack=$1`, noStack).Scan(&loose)
	if loose != backfill {
		t.Fatalf("containers outside a Stack: %d", loose)
	}
	// Read days are not read again.
	if n, _ := m.rollup(ctx, now); n != 0 {
		t.Fatalf("read again: %d", n)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO environments(id,name,endpoint) VALUES($1,'guest-a','')`, s1)
	node, ga, gb, srv := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	exec(`INSERT INTO inventory_assets(id,key,kind,name) VALUES($1,'proxmox-node:pve1/n1','proxmox-node','n1')`, node)
	exec(`INSERT INTO inventory_assets(id,key,kind,name,facts) VALUES($1,'proxmox-guest:pve1/100','proxmox-guest','a','{"cpus":6}'),($2,'proxmox-guest:pve1/101','proxmox-guest','b','{"cpus":2}')`, ga, gb)
	exec(`INSERT INTO inventory_assets(id,key,kind,perm_kind,perm_id,merged_into) VALUES($1,'server:'||$2,'server','server',$2,$3)`, srv, s1, ga)
	exec(`INSERT INTO inventory_edges VALUES($1,$2,$3,'runs-on','active'),($4,$5,$3,'runs-on','active')`, platform.ID(), ga, node, platform.ID(), gb)
	exec(`INSERT INTO cost_manual(id,name,category,target_kind,target,amount,currency,cadence,starts,split) VALUES($1,'n1','Hardware','proxmox-node','pve1/n1',80,'EUR','monthly','2026-09-01','cpu')`, platform.ID())
	s := defaultSettings()
	lg, err := m.build(ctx, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), s)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, e := range lg.Entries {
		got[e.ServerID+"|"+e.Label] += e.Spend
	}
	if got[s1+"|n1"] != 60_000_000 || got["|n1: Guest b (no Server)"] != 20_000_000 {
		t.Fatalf("node split %v", got)
	}
}
