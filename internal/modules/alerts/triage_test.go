package alerts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// asking calls the module's API as a person with a role and reach.
func (m *Module) asking(t *testing.T, id, role string, reach platform.Reach) func(method, path string, want int, out any) {
	t.Helper()
	mux := http.NewServeMux()
	m.Register(mux)
	return func(method, path string, want int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		ctx := platform.WithUser(r.Context(), platform.User{ID: id, Username: role, Role: role})
		if reach != nil {
			ctx = platform.WithReacher(ctx, func(*http.Request, string) platform.Reach { return reach })
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r.WithContext(ctx))
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func groupTitles(p AlertTriage) string {
	out := []string{}
	for _, g := range p.Groups {
		out = append(out, g.Alert.Title+"x"+strconv.Itoa(g.Count))
	}
	return strings.Join(out, "|")
}

func alertTitles(p AlertTriage) string {
	out := []string{}
	for _, a := range p.Alerts {
		out = append(out, a.Title)
	}
	return strings.Join(out, "|")
}

// TestTriage: the Alerts page's list is filtered, sorted critical first,
// grouped by rule and resource, counted and paged by the server.
func TestTriage(t *testing.T) {
	ctx := context.Background()
	m := setup(t)
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	s1, s2 := platform.ID(), platform.ID()
	for id, name := range map[string]string{s1: "edge", s2: "core"} {
		if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'agent://x')`, id, name); err != nil {
			t.Fatal(err)
		}
	}
	raise := func(e Event) {
		t.Helper()
		now = now.Add(time.Minute)
		if err := m.Raise(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	web := Event{Key: "container:web", Type: ContainerState, Level: "critical", EnvironmentID: s1, ResourceKind: "container", ResourceID: s1 + "/web", ResourceName: "web", Title: "web stopped", Message: "exit 137"}
	// The same container failed twice before; it is open again.
	first := now.Add(time.Minute)
	for range 2 {
		raise(web)
		if err := m.Resolve(ctx, web.Key, ""); err != nil {
			t.Fatal(err)
		}
	}
	raise(web)
	// Two rules about one stack are two groups; one rule with several keys
	// about it is one group.
	raise(Event{Key: "stack:shop", Type: StackState, Level: "warning", EnvironmentID: s2, ResourceKind: "stack", ResourceID: "st1", ResourceName: "shop", Title: "shop degraded"})
	raise(Event{Key: "compliance:shop:1", Type: Compliance, Level: "warning", EnvironmentID: s2, ResourceKind: "stack", ResourceID: "st1", ResourceName: "shop", Title: "shop finding"})
	raise(Event{Key: "compliance:shop:2", Type: Compliance, Level: "critical", EnvironmentID: s2, ResourceKind: "stack", ResourceID: "st1", ResourceName: "shop", Title: "shop critical finding"})
	// Rules inside a type stay apart, and so do conditions without a resource.
	raise(Event{Key: "obs:1", Type: ObservabilityRule, Level: "warning", Title: "Latency", Details: map[string]string{"rule_uid": "a"}})
	raise(Event{Key: "obs:2", Type: ObservabilityRule, Level: "warning", Title: "Errors 100%", Details: map[string]string{"rule_uid": "b"}})
	raise(Event{Key: "freeze", Type: ChangeFreeze, Level: "info", Title: "Freeze"})
	raise(Event{Key: "quota", Type: TenantQuota, Level: "critical", Title: "Tenant full"})

	admin := m.asking(t, platform.ID(), "admin", nil)
	viewer := m.asking(t, platform.ID(), "viewer", nil)
	read := func(ask func(string, string, int, any), query string) AlertTriage {
		t.Helper()
		var p AlertTriage
		ask("GET", "/api/alerts/triage"+query, 200, &p)
		return p
	}

	// Grouped and critical first by default.
	p := read(viewer, "")
	if got := groupTitles(p); !p.Grouped || got != "shop critical findingx2|web stoppedx1|Errors 100%x1|Latencyx1|shop degradedx1|Freezex1" || p.Total != 6 || p.Matching != 7 {
		t.Fatalf("groups %s, total %d, matching %d", got, p.Total, p.Matching)
	}
	if p.Counts != (AlertCounts{Open: 7, Critical: 2, Warning: 4, Info: 1}) {
		t.Fatalf("counts %+v", p.Counts)
	}
	if g := p.Groups[1]; g.Open != 1 || g.Earlier != 2 || p.Groups[0].Earlier != 0 {
		t.Fatalf("earlier %+v", g)
	}
	// Tenant quotas are for administrators.
	if c := read(admin, "").Counts; c.Critical != 3 || c.Open != 8 {
		t.Fatalf("admin counts %+v", c)
	}

	// The critical count is exactly the critical rows, whatever else filters.
	for _, q := range []string{"", "&environment=" + s2, "&q=SHOP", "&resource=stack:st1"} {
		want := read(viewer, "?grouped=false"+q).Counts.Critical
		p = read(viewer, "?state=open&level=critical&grouped=false"+q)

		if len(p.Alerts) != want || p.Total != want || p.Counts.Critical != want || want == 0 {
			t.Fatalf("%s: %d rows for a count of %d", q, len(p.Alerts), want)
		}
		for _, a := range p.Alerts {
			if a.Level != "critical" || a.ResolvedAt != nil {
				t.Fatalf("%s lists %+v", q, a)
			}
		}
		sum := 0
		for _, g := range read(viewer, "?level=critical"+q).Groups {
			sum += g.Count
		}
		if sum != want {
			t.Fatalf("%s: groups hold %d of %d", q, sum, want)
		}
	}

	// Flat: critical first, then the newest.
	if got := alertTitles(read(viewer, "?grouped=false")); got != "shop critical finding|web stopped|Errors 100%|Latency|shop finding|shop degraded|Freeze" {
		t.Fatalf("flat %s", got)
	}
	// With resolved ones, a group counts every occurrence, first and last.
	p = read(viewer, "?state=all&environment="+s1)
	if len(p.Groups) != 1 || p.Groups[0].Count != 3 || p.Groups[0].Open != 1 || p.Groups[0].Earlier != 0 || !p.Groups[0].FirstAt.Equal(first) || !p.Groups[0].LastAt.Equal(first.Add(2*time.Minute)) {
		t.Fatalf("history %+v", p.Groups)
	}
	// A group expands to its events.
	p = read(viewer, "?state=all&group="+p.Groups[0].Key)
	if p.Grouped || len(p.Alerts) != 3 || p.Alerts[0].ResolvedAt != nil || p.Alerts[1].ResolvedAt == nil {
		t.Fatalf("expanded %+v", p)
	}
	// Text matches literally, in the message and the Server's name too.
	for q, want := range map[string]string{"100%25": "Errors 100%x1", "137": "web stoppedx1", "EDGE": "web stoppedx1", "_": "", "nothing": ""} {
		if got := groupTitles(read(viewer, "?q="+q)); got != want {
			t.Errorf("q=%s: %s, want %s", q, got, want)
		}
	}
	if got := groupTitles(read(viewer, "?level=info,warning&resource=stack:st1")); got != "shop findingx1|shop degradedx1" {
		t.Fatalf("levels and resource: %s", got)
	}
	// Scopes to choose from do not shrink with the filters.
	p = read(viewer, "?level=info")
	if len(p.Servers) != 2 || p.Servers[0].Name != "core" || p.Servers[0].Count != 3 || len(p.Resources) != 2 || p.Resources[0].Name != "shop" || p.Resources[0].Environment != "core" {
		t.Fatalf("scopes %+v %+v", p.Servers, p.Resources)
	}

	// A workspace lists only its own alerts: rows, counts and choices. The
	// count of every workspace stays, under the other filters.
	everywhere := []AlertWorkspace{{"infrastructure", 2}, {"automation", 1}, {"security-access", 2}, {"observe", 2}}
	p = read(viewer, "?workspace=infrastructure")
	if got := groupTitles(p); got != "web stoppedx1|shop degradedx1" || p.Total != 2 || p.Counts != (AlertCounts{Open: 2, Critical: 1, Warning: 1}) || len(p.Resources) != 2 {
		t.Fatalf("workspace %s %+v %+v", got, p.Counts, p.Resources)
	}
	if !slices.Equal(p.Workspaces, everywhere) || !slices.Equal(read(viewer, "").Workspaces, everywhere) {
		t.Fatalf("workspaces %+v", p.Workspaces)
	}
	if p.Groups[0].Alert.Workspace != "infrastructure" || p.Groups[0].Earlier != 2 {
		t.Fatalf("workspace group %+v", p.Groups[0])
	}
	p = read(viewer, "?workspace=security-access&level=critical")
	if got := groupTitles(p); got != "shop critical findingx1" || !slices.Equal(p.Workspaces, []AlertWorkspace{{"infrastructure", 1}, {"security-access", 1}}) {
		t.Fatalf("workspace and level %s %+v", got, p.Workspaces)
	}
	if p = read(viewer, "?workspace=status"); len(p.Groups) != 0 || p.Counts.Open != 0 || !slices.Equal(p.Workspaces, everywhere) {
		t.Fatalf("empty workspace %+v", p)
	}

	// Pages follow on without repeats.
	seen := map[string]bool{}
	for offset := 0; offset < 6; offset += 2 {
		p = read(viewer, "?limit=2&offset="+strconv.Itoa(offset))
		if len(p.Groups) != 2 || p.Total != 6 {
			t.Fatalf("page at %d: %+v", offset, p)
		}
		for _, g := range p.Groups {
			seen[g.Key] = true
		}
	}
	if len(seen) != 6 {
		t.Fatalf("pages held %d groups", len(seen))
	}

	// Rows, counts and scopes leave out what a person may not read.
	limited := m.asking(t, platform.ID(), "operator", func(kind, id string) bool { return kind == "server" && id == s1 })
	p = read(limited, "")
	if !slices.Equal(p.Workspaces, []AlertWorkspace{{"infrastructure", 1}, {"automation", 1}, {"observe", 2}}) {
		t.Fatalf("scoped workspaces %+v", p.Workspaces)
	}
	if got := groupTitles(p); got != "web stoppedx1|Errors 100%x1|Latencyx1|Freezex1" || p.Counts.Critical != 1 || p.Counts.Open != 4 || len(p.Servers) != 1 {
		t.Fatalf("scoped %s %+v", got, p.Counts)
	}
	for _, q := range []string{"?state=closed", "?level=loud", "?resource=stack", "?workspace=nowhere", "?limit=0", "?limit=201", "?offset=-1", "?q=" + strings.Repeat("a", 201)} {
		viewer("GET", "/api/alerts/triage"+q, 400, nil)
	}
}

// TestTriageManyOpen: 148 open alerts are counted exactly and paged.
func TestTriageManyOpen(t *testing.T) {
	ctx := context.Background()
	m := setup(t)
	if _, err := m.DB.Exec(ctx, `INSERT INTO alerts(key,type,level,resource_kind,resource_id,resource_name,title) SELECT 'k'||i,'compliance',CASE WHEN i%4=0 THEN 'critical' ELSE 'warning' END,'stack','s'||(i%60),'s'||(i%60),'t'||i FROM generate_series(1,148) i`); err != nil {
		t.Fatal(err)
	}
	ask := m.asking(t, platform.ID(), "admin", nil)
	var p AlertTriage
	ask("GET", "/api/alerts/triage", 200, &p)
	if len(p.Groups) != 50 || p.Total != 60 || p.Matching != 148 || p.Counts.Open != 148 || p.Counts.Critical != 37 {
		t.Fatalf("%d groups of %d, %d alerts, %+v", len(p.Groups), p.Total, p.Matching, p.Counts)
	}
	for i := 1; i < len(p.Groups); i++ {
		if levels[p.Groups[i-1].Alert.Level] < levels[p.Groups[i].Alert.Level] {
			t.Fatal("not critical first")
		}
	}
}

// TestInboxCountsAndFilters: the unread count has no cap, and unread that
// needs attention is apart from the rest.
func TestInboxCountsAndFilters(t *testing.T) {
	ctx := context.Background()
	m := setup(t)
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'ada','x','operator')`, id); err != nil {
		t.Fatal(err)
	}
	env := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'hidden','agent://x')`, env); err != nil {
		t.Fatal(err)
	}
	// 1,200 old warnings, long resolved.
	if _, err := m.DB.Exec(ctx, `WITH a AS (INSERT INTO alerts(key,type,level,title,started_at,resolved_at) SELECT 'old'||i,'stack_state','warning','Old '||i,now()-interval '2 days',now()-interval '1 day' FROM generate_series(1,1200) i RETURNING id)
 INSERT INTO user_notifications(user_id,alert_id,event,created_at) SELECT $1,id,'open',now()-interval '2 days' FROM a`, id); err != nil {
		t.Fatal(err)
	}
	for _, e := range []Event{
		{Key: "b", Type: BackupRun, Level: "critical", Title: "Backup failed"},
		{Key: "s", Type: StackState, Level: "warning", Title: "Stack down"},
		{Key: "h", Type: StackState, Level: "critical", Title: "Not yours", EnvironmentID: env},
		{Key: "gone", Type: BackupRun, Level: "critical", Title: "Came and went"},
	} {
		if err := m.Raise(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Resolve(ctx, "gone", ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Notify(ctx, Event{Key: "glass", Type: RemoteBreakGlass, Level: "critical", Title: "Break-glass"}); err != nil {
		t.Fatal(err)
	}
	ask := m.asking(t, id, "operator", func(kind, _ string) bool { return kind != "" && kind != "server" })
	read := func(query string) Inbox {
		t.Helper()
		var in Inbox
		ask("GET", "/api/notifications"+query, 200, &in)
		return in
	}
	titles := func(in Inbox) string {
		out := []string{}
		for _, i := range in.Items {
			out = append(out, i.Title)
		}
		return strings.Join(out, "|")
	}
	in := read("?tab=unread&limit=5")
	// The 1,200, and: backup, stack, gone opened and resolved, break-glass.
	if in.Unread != 1205 || in.Attention != 3 || in.Levels != (InboxLevels{Critical: 4, Warning: 1201}) || len(in.Items) != 5 || in.NextBefore == 0 {
		t.Fatalf("unread %d, attention %d, %+v, %d items, next %d", in.Unread, in.Attention, in.Levels, len(in.Items), in.NextBefore)
	}
	if len(in.Types) != 3 || in.Types[0] != (InboxType{"alert.backup_run", 3}) || in.Types[2] != (InboxType{"alert.stack_state", 1201}) {
		t.Fatalf("types %+v", in.Types)
	}
	if got := titles(read("?tab=unread&attention=true")); got != "Break-glass|Stack down|Backup failed" {
		t.Fatalf("needs attention: %s", got)
	}
	if in = read("?tab=unread&attention=false&limit=200"); in.Unread != 1205 || len(in.Items) != 200 || in.Items[0].Title != "Came and went" {
		t.Fatalf("the rest: %d items, %d unread", len(in.Items), in.Unread)
	}
	if got := titles(read("?level=critical&type=alert.backup_run")); got != "Came and went|Came and went|Backup failed" {
		t.Fatalf("level and type: %s", got)
	}
	// Pages reach every notification once.
	seen, before := map[int64]bool{}, int64(0)
	for {
		q := "?limit=200"
		if before > 0 {
			q += "&before=" + strconv.FormatInt(before, 10)
		}
		in = read(q)
		for _, i := range in.Items {
			if seen[i.ID] {
				t.Fatalf("%d twice", i.ID)
			}
			seen[i.ID] = true
		}
		if before = in.NextBefore; before == 0 {
			break
		}
	}
	if len(seen) != 1205 {
		t.Fatalf("pages held %d", len(seen))
	}
	// Marking a filtered list read leaves the rest unread.
	var done map[string]int
	ask("POST", "/api/notifications/read?attention=false", 200, &done)
	if in = read(""); in.Unread != 3 || in.Attention != 3 {
		t.Fatalf("after reading the rest: %d unread, %d need attention", in.Unread, in.Attention)
	}
	ask("POST", "/api/notifications/read", 200, nil)
	if in = read(""); in.Unread != 0 || len(in.Types) != 0 {
		t.Fatalf("after reading all: %+v", in)
	}
	for _, q := range []string{"?level=loud", "?attention=maybe", "?before=x"} {
		ask("GET", "/api/notifications"+q, 400, nil)
	}
}
