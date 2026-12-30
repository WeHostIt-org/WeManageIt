package deliverymetrics

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
)

const (
	serverA = "00000000-0000-0000-0000-0000000000a1"
	serverB = "00000000-0000-0000-0000-0000000000b1"
	stackA  = "00000000-0000-0000-0000-0000000000a2"
	stackB  = "00000000-0000-0000-0000-0000000000b2"
)

// Only the columns the module reads, of tables other modules own.
const others = `CREATE TABLE change_events(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),at timestamptz NOT NULL,kind text NOT NULL,class text NOT NULL,label text NOT NULL,resource text NOT NULL DEFAULT '',
 servers uuid[] NOT NULL DEFAULT '{}',stacks uuid[] NOT NULL DEFAULT '{}',actor text NOT NULL DEFAULT 'someone',decision text NOT NULL DEFAULT 'allowed',job_id uuid,state text NOT NULL,finished_at timestamptz);
CREATE TABLE incidents(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),number bigint NOT NULL,title text NOT NULL,severity smallint NOT NULL DEFAULT 2,triggered_at timestamptz NOT NULL,mitigated_at timestamptz,resolved_at timestamptz,
 resolve_reason text NOT NULL DEFAULT '',suppressed text NOT NULL DEFAULT '',merged_into uuid,tenant_id bigint NOT NULL DEFAULT 1);
CREATE TABLE incident_resources(incident_id uuid NOT NULL,kind text NOT NULL,resource_id text NOT NULL,environment_id uuid);
CREATE TABLE alerts(resource_kind text,resource_id text,type text,level text,started_at timestamptz);`

type bench struct {
	t     *testing.T
	m     *Module
	db    *pgxpool.Pool
	now   time.Time
	sent  []string
	asked int
}

func newBench(t *testing.T) *bench {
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
	schema := "deliverymetrics_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, db: db, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)}
	b.exec(others)
	for range 2 { // the schema is repeatable
		if b.m, err = New(ctx, db, vault); err != nil {
			t.Fatal(err)
		}
	}
	b.m.now = func() time.Time { return b.now }
	b.m.Notify = func(_ context.Context, _, title, message string) error {
		b.sent = append(b.sent, title+"\n"+message)
		return nil
	}
	b.m.CommitTime = func(_ context.Context, _, sha string) (time.Time, string, error) {
		b.asked++
		if sha == "bad0000" {
			return time.Time{}, "", errors.New("gone")
		}
		return b.now.Add(-50 * time.Hour), "https://git.example.com/commit/" + sha, nil
	}
	b.exec(`INSERT INTO environments(id,name,endpoint,tags) VALUES($1,'one','agent://a','{env:production}'),($2,'two','agent://b','{env:staging}')`, serverA, serverB)
	b.exec(`INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'shop',''),($3,$4,'blog','')`, stackA, serverA, stackB, serverB)
	return b
}

func (b *bench) exec(sql string, args ...any) {
	b.t.Helper()
	if _, err := b.db.Exec(b.t.Context(), sql, args...); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) ago(hours float64) time.Time {
	return b.now.Add(-time.Duration(hours * float64(time.Hour)))
}

func (b *bench) change(hours float64, stack, server, state, commit string) {
	b.t.Helper()
	b.exec(`INSERT INTO change_events(at,kind,class,label,servers,stacks,state,finished_at) VALUES($1,'compose.deploy','deploys','shop · one',$2::text[]::uuid[],$3::text[]::uuid[],$4,$5)`, b.ago(hours).Add(-time.Minute), []string{server}, []string{stack}, state, b.ago(hours))
	if commit != "" {
		b.exec(`INSERT INTO stack_deployments(stack_id,commit,deployed_at,record) VALUES($1,$2,$3,'')`, stack, commit, b.ago(hours).Add(-time.Second))
	}
}

func (b *bench) step() {
	b.t.Helper()
	if err := b.m.step(b.t.Context()); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) do(method, path string, body any, role string, reach func(kind, id string) bool) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	ctx := platform.WithUser(r.Context(), platform.User{ID: "u", Username: "someone", Role: role})
	if reach != nil {
		ctx = platform.WithReacher(ctx, func(*http.Request, string) platform.Reach {
			return func(kind, id string) bool { return id != "" && reach(kind, id) }
		})
	}
	return b.serve(r.WithContext(ctx))
}

func (b *bench) serve(r *http.Request) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	b.m.Register(mux)
	b.m.RegisterPublic(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func into[T any](t *testing.T, w *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var out T
	if w.Code != status {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCollectAndRead(t *testing.T) {
	b := newBench(t)
	b.change(30, stackA, serverA, "succeeded", "aaaaaaa")
	b.change(20, stackA, serverA, "succeeded", "bad0000")
	b.change(10, stackA, serverA, "failed", "")
	b.change(5, stackB, serverB, "succeeded", "ccccccc")
	b.exec(`INSERT INTO change_events(at,kind,class,label,decision,state) VALUES($1,'compose.deploy','deploys','refused','blocked','succeeded'),($1,'backup.restore','restores','other class','allowed','succeeded'),($1,'compose.deploy','deploys','running','allowed','running')`, b.ago(4))
	b.exec(`INSERT INTO incidents(id,number,title,triggered_at,resolved_at) VALUES($1,7,'Shop is down',$2,$3)`, serverB, b.ago(19), b.ago(17))
	b.exec(`INSERT INTO incident_resources(incident_id,kind,resource_id) VALUES($1,'stack',$2)`, serverB, stackA)
	for range 4 {
		b.step()
	}
	if b.asked != 5 { // two found at once, one given up after three tries
		t.Fatal("commits were asked for", b.asked, "times")
	}
	o := into[Overview](t, b.do("GET", "/api/delivery-metrics?days=7", nil, "viewer", nil), 200)
	s := o.Summary
	if s.Deployments != 2 || s.Failure.Count != 3 || s.Failed != 2 || s.Lead.Count != 1 || *s.Lead.Value != 20*hour || s.Incidents != 1 || *s.Restore.Value != 2*hour || o.Manage || len(o.Services) != 1 || !slices.Equal(o.Environments, []string{"production", "staging"}) {
		t.Fatalf("%+v", o)
	}
	if o = into[Overview](t, b.do("GET", "/api/delivery-metrics?days=7&environment=staging", nil, "viewer", nil), 200); o.Summary.Deployments != 1 {
		t.Fatalf("%+v", o.Summary)
	}
	list := into[DeploymentList](t, b.do("GET", "/api/delivery-metrics/deployments?days=7&metric=failed", nil, "viewer", nil), 200)
	if list.Total != 2 || !slices.Equal(list.Items[0].Failures, []string{"failed"}) || !slices.Equal(list.Items[1].Failures, []string{"incident"}) {
		t.Fatalf("%+v", list)
	}
	// Nothing says who deployed.
	if strings.Contains(b.do("GET", "/api/delivery-metrics/deployments?days=7", nil, "admin", nil).Body.String(), "someone") {
		t.Fatal("a person is named")
	}
	for _, bad := range []string{"?days=0", "?days=x", "?from=yesterday", "?from=2020-01-01T00:00:00Z"} {
		if w := b.do("GET", "/api/delivery-metrics"+bad, nil, "viewer", nil); w.Code != 400 {
			t.Error(bad, w.Code)
		}
	}
	// A definition changes the past.
	v := into[SettingsView](t, b.do("GET", "/api/delivery-metrics/settings", nil, "admin", nil), 200)
	v.Definitions.FailedDeploys, v.Definitions.IncidentHours = false, 0
	v = into[SettingsView](t, b.do("PUT", "/api/delivery-metrics/settings", v.Settings, "admin", nil), 200)
	if o = into[Overview](t, b.do("GET", "/api/delivery-metrics?days=7", nil, "viewer", nil), 200); o.Summary.Failed != 0 {
		t.Fatalf("%+v", o.Summary)
	}
	// Retention.
	v.KeepDays = 30
	into[SettingsView](t, b.do("PUT", "/api/delivery-metrics/settings", v.Settings, "admin", nil), 200)
	b.now = b.now.AddDate(0, 0, 40)
	b.step()
	var n, audits int
	if b.db.QueryRow(t.Context(), `SELECT count(*),(SELECT count(*) FROM audit WHERE action='deliverymetrics.settings') FROM delivery_metric_deployments`).Scan(&n, &audits); n != 0 || audits != 2 {
		t.Fatal(n, audits)
	}
}

func TestVisibility(t *testing.T) {
	b := newBench(t)
	b.change(3, stackA, serverA, "succeeded", "")
	b.change(3, stackB, serverB, "succeeded", "")
	b.exec(`INSERT INTO incidents(id,number,title,triggered_at,resolved_at) VALUES($1,7,'Shop is down',$3,$4),($2,8,'Nobody knows what',$3,$4)`, serverA, serverB, b.ago(2), b.ago(1))
	b.exec(`INSERT INTO incident_resources(incident_id,kind,resource_id) VALUES($1,'stack',$2)`, serverA, stackA)
	b.step()
	onlyA := func(kind, id string) bool { return kind == "stack" && id == stackA }
	onlyB := func(kind, id string) bool { return kind == "stack" && id == stackB }
	path := "?days=1&environment=production"
	if x := into[Overview](t, b.do("GET", "/api/delivery-metrics"+path, nil, "viewer", onlyA), 200); x.Summary.Deployments != 1 || x.Summary.Incidents != 1 || slices.Contains(x.Environments, "staging") {
		t.Fatalf("%+v", x)
	}
	b.m.IncidentsVisible = func(*http.Request, []string) map[string]bool { return nil }
	if x := into[IncidentList](t, b.do("GET", "/api/delivery-metrics/incidents"+path, nil, "viewer", onlyA), 200); x.Total != 1 || x.Items[0].Title != "" || x.Items[0].ID != "" {
		t.Fatalf("%+v", x)
	}
	services := into[[]Service](t, b.do("GET", "/api/delivery-metrics/services", nil, "viewer", nil), 200)
	a := services[slices.IndexFunc(services, func(s Service) bool { return s.StackID == stackA })]
	// Another's service by its ID shows nothing.
	for _, p := range []string{"", "/deployments", "/incidents", "/export"} {
		if w := b.do("GET", "/api/delivery-metrics"+p+path+"&service="+a.ID, nil, "viewer", onlyB); w.Code != 200 || strings.Contains(w.Body.String(), "shop") || strings.Contains(w.Body.String(), "Shop") {
			t.Error(p, w.Code, w.Body)
		}
	}
	if list := into[[]Service](t, b.do("GET", "/api/delivery-metrics/services", nil, "viewer", onlyB), 200); len(list) != 1 || list[0].StackID != stackB {
		t.Fatalf("%+v", list)
	}
	for _, x := range [][2]string{{"PUT", "/services/" + a.ID}, {"PUT", "/settings"}, {"GET", "/sources"}, {"POST", "/sources"}, {"PUT", "/sources/" + a.ID}, {"POST", "/sources/" + a.ID + "/rotate"}, {"DELETE", "/sources/" + a.ID}, {"POST", "/report"}} {
		if w := b.do(x[0], "/api/delivery-metrics"+x[1], map[string]any{}, "operator", nil); w.Code != 403 {
			t.Error(x, w.Code)
		}
	}
}

func TestServicesMerge(t *testing.T) {
	b := newBench(t)
	b.change(3, stackA, serverA, "succeeded", "")
	b.change(2, stackB, serverB, "succeeded", "")
	b.step()
	list := into[[]Service](t, b.do("GET", "/api/delivery-metrics/services", nil, "admin", nil), 200)
	blog, shop := list[0], list[1]
	put := func(s Service, in ServiceInput) int {
		in.Revision = s.Revision
		return b.do("PUT", "/api/delivery-metrics/services/"+s.ID, in, "admin", nil).Code
	}
	if put(shop, ServiceInput{MergedInto: shop.ID}) != 400 || put(blog, ServiceInput{MergedInto: shop.ID, Environment: "production"}) != 200 || put(shop, ServiceInput{MergedInto: blog.ID}) != 400 || put(blog, ServiceInput{}) != 409 {
		t.Fatal("merges")
	}
	if put(shop, ServiceInput{Name: "Store", Team: "Web"}) != 200 {
		t.Fatal("rename")
	}
	b.change(1, stackA, serverA, "succeeded", "")
	b.step()
	o := into[Overview](t, b.do("GET", "/api/delivery-metrics?days=1&team=web", nil, "admin", nil), 200)
	if o.Summary.Deployments != 3 || len(o.Services) != 1 || o.Services[0].Name != "Store" {
		t.Fatalf("%+v", o.Services)
	}
}

func (b *bench) hook(source SourceSecret, body string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", source.Path, strings.NewReader(body))
	for k, v := range header {
		r.Header.Set(k, v)
	}
	return b.serve(r)
}

func TestWebhooks(t *testing.T) {
	b := newBench(t)
	add := func(kind string) SourceSecret {
		return into[SourceSecret](t, b.do("POST", "/api/delivery-metrics/sources", SourceInput{Name: kind, Kind: kind, Enabled: true}, "admin", nil), 201)
	}
	gitlab, github, generic := add("gitlab"), add("github"), add("generic")
	passed := map[string]int{}
	b.m.Delivered = func(_ context.Context, source, event, _ string, body []byte) {
		if len(body) == 0 || (event == "deployment_status" && source != github.ID) {
			t.Errorf("passed on %s %q", source, event)
		}
		passed[source]++
	}
	defer func() {
		// Every delivery taken from a Git source, and none refused.
		if passed[gitlab.ID] < 5 || passed[github.ID] < 1 || passed[generic.ID] != 0 {
			t.Errorf("passed on %v", passed)
		}
	}()
	const sha1 = "0123456789abcdef0123456789abcdef01234567"
	stamp := func(hours float64) string { return b.ago(hours).Format("2006-01-02 15:04:05 -0700") }
	gl := map[string]string{"X-Gitlab-Token": gitlab.Secret}
	deploy := func(status string, hours float64) string {
		return fmt.Sprintf(`{"object_kind":"deployment","status":%q,"status_changed_at":%q,"deployment_id":15,"deployable_url":"javascript:alert(1)","environment":"eu/live","environment_tier":"production","commit_url":"https://git.example.com/a/b/-/commit/%s","commit_title":"Add cart","ref":"main","user":{"name":"Someone Real"},"project":{"path_with_namespace":"team/shop"}}`, status, stamp(hours), sha1)
	}
	for _, x := range []struct {
		body, want string
	}{
		{deploy("running", 3), "not finished"}, {deploy("success", 2), "Recorded"},
		{deploy("failed", 2.5), "Recorded"}, // late: the later state stays
		// The commit comes after its deployment.
		{fmt.Sprintf(`{"object_kind":"push","commits":[{"id":%q,"timestamp":%q}]}`, sha1, b.ago(6).Format(time.RFC3339)), "Recorded"},
		{`{"object_kind":"issue"}`, "Ignored"},
	} {
		if w := b.hook(gitlab, x.body, gl); w.Code != 200 || !strings.Contains(w.Body.String(), x.want) {
			t.Fatalf("%s: %d %s", x.want, w.Code, w.Body)
		}
	}
	list := into[DeploymentList](t, b.do("GET", "/api/delivery-metrics/deployments?days=1", nil, "admin", nil), 200)
	if list.Total != 1 || list.Items[0].State != "succeeded" || list.Items[0].LeadSeconds == nil || *list.Items[0].LeadSeconds != 4*hour || list.Items[0].URL != "" || list.Items[0].Service != "team/shop" {
		t.Fatalf("%+v", list)
	}
	ghBody := fmt.Sprintf(`{"deployment":{"id":4,"sha":%q,"ref":"hotfix/cart","environment":"production"},"deployment_status":{"state":"success","created_at":%q,"log_url":"https://ci.example.com/4"},"repository":{"full_name":"team/api"}}`, sha1, b.ago(1).Format(time.RFC3339))
	mac := hmac.New(sha256.New, []byte(github.Secret))
	mac.Write([]byte(ghBody))
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if w := b.hook(github, ghBody, map[string]string{"X-GitHub-Event": "deployment_status", "X-Hub-Signature-256": sig}); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := b.hook(github, ghBody+" ", map[string]string{"X-GitHub-Event": "deployment_status", "X-Hub-Signature-256": sig}); w.Code != 401 {
		t.Fatal("a changed body is accepted")
	}
	bearer := map[string]string{"Authorization": "Bearer " + generic.Secret}
	if w := b.hook(generic, `{"id":"1","service":"=cmd()","state":"succeeded","environment":"live","url":"https://ci.example.com/1"}`, bearer); w.Code != 200 {
		t.Fatal(w.Body)
	}
	for _, bad := range []string{`nope`, `{}`, `{"id":"1","service":"x","state":"maybe"}`, `{"id":"1","service":"x","state":"failed","at":"2999-01-01T00:00:00Z"}`} {
		if w := b.hook(generic, bad, bearer); w.Code != 400 {
			t.Error(bad, w.Code)
		}
	}
	b.now = b.now.Add(time.Second)
	if w := b.do("GET", "/api/delivery-metrics/export?days=1", nil, "admin", nil); !strings.Contains(w.Body.String(), "'=cmd()") {
		t.Fatal(w.Body)
	}
	// Wrong, missing, another source's and disabled ones answer alike.
	refusals := []*httptest.ResponseRecorder{b.hook(gitlab, deploy("success", 1), nil), b.hook(gitlab, deploy("success", 1), map[string]string{"X-Gitlab-Token": generic.Secret}),
		b.hook(SourceSecret{Path: hookPath(platform.ID())}, `{}`, gl), b.hook(SourceSecret{Path: hookPath("x")}, `{}`, gl)}
	rotated := into[SourceSecret](t, b.do("POST", "/api/delivery-metrics/sources/"+gitlab.ID+"/rotate", nil, "admin", nil), 200)
	refusals = append(refusals, b.hook(gitlab, `{"object_kind":"issue"}`, gl))
	if w := b.hook(gitlab, `{"object_kind":"issue"}`, map[string]string{"X-Gitlab-Token": rotated.Secret}); w.Code != 200 {
		t.Fatal(w.Body)
	}
	into[Source](t, b.do("PUT", "/api/delivery-metrics/sources/"+generic.ID, SourceInput{Name: "generic", Kind: "generic", Revision: 1}, "admin", nil), 200)
	refusals = append(refusals, b.hook(generic, `{"id":"1","service":"x","state":"failed"}`, bearer))
	for i, w := range refusals {
		if w.Code != 401 || w.Body.String() != refusals[0].Body.String() {
			t.Error(i, w.Code, w.Body)
		}
	}
	if w := b.hook(github, strings.Repeat("x", maxHookBody+1), map[string]string{"X-Hub-Signature-256": sig}); w.Code != 413 {
		t.Error(w.Code)
	}
	last := 0
	for range hookPerMinute + 1 {
		last = b.hook(github, `{}`, map[string]string{"X-Hub-Signature-256": func() string {
			mac := hmac.New(sha256.New, []byte(github.Secret))
			mac.Write([]byte(`{}`))
			return "sha256=" + hex.EncodeToString(mac.Sum(nil))
		}()}).Code
	}
	if last != 429 {
		t.Error("no limit", last)
	}
	// Secrets are in no list and no audit entry.
	var leaked int
	_ = b.db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM audit a WHERE a::text LIKE '%'||$1||'%' OR a::text LIKE '%'||$2||'%')+(SELECT count(*) FROM delivery_metric_sources WHERE secret LIKE '%'||$2||'%')`, gitlab.Secret, rotated.Secret).Scan(&leaked)
	if leaked != 0 || strings.Contains(b.do("GET", "/api/delivery-metrics/sources", nil, "admin", nil).Body.String(), rotated.Secret) {
		t.Fatal("a secret is shown")
	}
	// Removing a source keeps its deployments and their source's name,
	// unless both are to go.
	remove := func(s SourceSecret, query string, want int) {
		t.Helper()
		if w := b.do("DELETE", "/api/delivery-metrics/sources/"+s.ID+query, nil, "admin", nil); w.Code != want {
			t.Fatal(w.Code, w.Body)
		}
	}
	from := func() (out []string) {
		for _, d := range into[DeploymentList](t, b.do("GET", "/api/delivery-metrics/deployments?days=1", nil, "admin", nil), 200).Items {
			out = append(out, d.Source)
		}
		slices.Sort(out)
		return
	}
	remove(gitlab, "?deployments=some", 400)
	remove(gitlab, "", 200)
	if got := from(); !slices.Equal(got, []string{"generic", "github", "gitlab"}) {
		t.Fatal(got)
	}
	remove(github, "?deployments=keep", 200)
	remove(generic, "?deployments=remove", 200)
	if got := from(); !slices.Equal(got, []string{"github", "gitlab"}) {
		t.Fatal(got)
	}
	if list := into[[]Service](t, b.do("GET", "/api/delivery-metrics/services", nil, "admin", nil), 200); !slices.ContainsFunc(list, func(s Service) bool { return s.Name == "team/shop" && s.Origin == "gitlab" }) {
		t.Fatalf("%+v", list)
	}
}

func TestWeeklyReport(t *testing.T) {
	b := newBench(t)
	b.now = time.Date(b.now.Year(), b.now.Month(), b.now.Day(), 12, 0, 0, 0, time.UTC)
	b.change(3, stackA, serverA, "succeeded", "")
	v := into[SettingsView](t, b.do("GET", "/api/delivery-metrics/settings", nil, "admin", nil), 200)
	v.Report = Report{Weekly: true, Day: int(b.now.Weekday()), Hour: 9}
	into[SettingsView](t, b.do("PUT", "/api/delivery-metrics/settings", v.Settings, "admin", nil), 200)
	b.step()
	b.now = b.now.Add(time.Hour)
	b.step()
	if len(b.sent) != 1 || !strings.Contains(b.sent[0], "shop: 1 deployments, 0 failed") {
		t.Fatal(b.sent)
	}
	b.now = b.now.AddDate(0, 0, 7)
	b.step()
	if len(b.sent) != 2 {
		t.Fatal(len(b.sent))
	}
	if a, c := b.do("POST", "/api/delivery-metrics/report", nil, "admin", nil).Code, b.do("POST", "/api/delivery-metrics/report", nil, "admin", nil).Code; a != 200 || c != 429 {
		t.Fatal(a, c)
	}
}

// unread fails the test when a delivery's body is read.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body was read")
	return 0, io.EOF
}

// TestWebhookOrder refuses what it can before it reads a delivery, asks the
// database or opens a secret.
func TestWebhookOrder(t *testing.T) {
	b := newBench(t)
	s := into[SourceSecret](t, b.do("POST", "/api/delivery-metrics/sources", SourceInput{Name: "ci", Kind: "gitlab", Enabled: true}, "admin", nil), 201)
	post := func(path, from, token string) int {
		r := httptest.NewRequest("POST", path, unread{t})
		r.RemoteAddr = from
		if token != "" {
			r.Header.Set("X-Gitlab-Token", token)
		}
		return b.serve(r).Code
	}
	const one, other = "192.0.2.10:4000", "192.0.2.11:4000"
	if got := post(s.Path, one, ""); got != 401 {
		t.Error("no credential", got)
	}
	for range hookPerAddress - 1 {
		if got := post(hookPath(platform.ID()), one, "guess"); got != 401 {
			t.Fatal("unknown source", got)
		}
	}
	// Past the limit not even the database is asked: this source exists.
	if got := post(s.Path, one, s.Secret); got != 429 {
		t.Error("no limit for an address", got)
	}
	if got := post(hookPath(platform.ID()), other, "guess"); got != 401 {
		t.Error("another address waits too", got)
	}
	leave, _ := b.m.taking.Enter(intake.Seat{Key: "", Most: 1})
	for range hooksAtOnce - 1 {
		l, _ := b.m.taking.Enter(intake.Seat{Key: "", Most: hooksAtOnce})
		defer l()
	}
	if got := post(s.Path, other, s.Secret); got != 429 {
		t.Error("no limit at once", got)
	}
	leave()
	r := httptest.NewRequest("POST", s.Path, strings.NewReader(`{"object_kind":"issue"}`))
	r.RemoteAddr = other
	r.Header.Set("X-Gitlab-Token", s.Secret)
	if w := b.serve(r); w.Code != 200 {
		t.Error(w.Code, w.Body)
	}
}

func TestCell(t *testing.T) {
	for in, want := range map[string]string{"": "", "https://ci.example.com": "https://ci.example.com", "=1+1": "'=1+1", "@x": "'@x", "+1": "'+1", "-1": "'-1", "\t=1": "'\t=1", "\n=1": "'\n=1"} {
		if cell(in) != want {
			t.Errorf("%q %q", in, cell(in))
		}
	}
}
