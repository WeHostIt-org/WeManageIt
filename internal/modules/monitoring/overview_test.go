package monitoring

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

func TestInfrastructureOverview(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "infra_overview_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	if _, err = agents.New(ctx, db, vault); err != nil {
		t.Fatal(err)
	}
	// The tenancy migration adds tenant_id in a whole Core.
	if _, err = db.Exec(ctx, `ALTER TABLE environments ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;ALTER TABLE agents ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1`); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(sql, err)
		}
	}
	// The tables the overview reads from other modules, reduced to the
	// columns it uses.
	exec(`CREATE TABLE alerts(id bigserial PRIMARY KEY,key text NOT NULL,type text NOT NULL,level text NOT NULL,environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 resource_kind text NOT NULL DEFAULT '',resource_id text NOT NULL DEFAULT '',resource_name text NOT NULL DEFAULT '',title text NOT NULL,message text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz);
CREATE TABLE incidents(id uuid PRIMARY KEY,number bigint NOT NULL,title text NOT NULL,state text NOT NULL);
CREATE TABLE incident_signals(id bigserial PRIMARY KEY,incident_id uuid NOT NULL REFERENCES incidents(id),alert_id bigint REFERENCES alerts(id));
CREATE TABLE image_update_status(environment_id uuid NOT NULL,image text NOT NULL,state text NOT NULL,checked_at timestamptz NOT NULL DEFAULT now(),available_since timestamptz,PRIMARY KEY(environment_id,image));
CREATE TABLE jobs(id uuid PRIMARY KEY,kind text NOT NULL,resource text NOT NULL,label text NOT NULL,state text NOT NULL,finished_at timestamptz)`)

	alpha, beta, hidden, kube, direct := platform.ID(), platform.ID(), platform.ID(), platform.ID(), platform.ID()
	for id, name := range map[string]string{alpha: "alpha", beta: "beta", hidden: "hidden", kube: "kube", direct: "direct"} {
		endpoint, kind := "agent://"+id, "docker"
		switch id {
		case direct:
			endpoint = "unix:///var/run/docker.sock"
		case kube:
			endpoint, kind = "https://kube.example:6443", "kubernetes"
		}
		exec(`INSERT INTO environments(id,name,endpoint,kind) VALUES($1,$2,$3,$4)`, id, name, endpoint, kind)
	}
	// alpha's agent is online; beta's was last seen ten minutes ago; hidden's
	// is offline too but the viewer may not see it.
	exec(`INSERT INTO agents(id,approved,last_seen) VALUES($1,true,now()),($2,true,now()-interval '10 minutes'),($3,true,now()-interval '10 minutes')`, alpha, beta, hidden)

	cpu := 20.0
	env := &environments.Module{DB: db, Vault: vault, AgentStats: func(_ context.Context, id string) (*http.Response, error) {
		if id != alpha {
			return nil, errors.New("Server is offline or revoked")
		}
		return reply(fmt.Sprintf(`{"cpuPercent":%g,`, cpu) + `"memoryTotal":1000,"memoryUsed":500,"diskTotal":1000,"diskUsed":300,"disks":[]}`), nil
	}}
	m, err := New(ctx, db, env)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	shop, blog, secret := platform.ID(), platform.ID(), platform.ID()
	exec(`INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$4,'shop',''),($2,$4,'blog',''),($3,$4,'secret','')`, shop, blog, secret, alpha)
	// The viewer reads every server but hidden, and every stack but secret.
	reacher := func(r *http.Request, level string) platform.Reach {
		return func(kind, id string) bool {
			if kind == "" {
				return false
			}
			return !(kind == "server" && id == hidden) && !(kind == "stack" && id == secret)
		}
	}
	get := func() Infrastructure {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/infrastructure/overview", nil)
		c := platform.WithUser(ctx, platform.User{Username: "viewer-user", Role: "viewer"})
		r = r.WithContext(platform.WithReacher(c, reacher))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("overview: %d %s", w.Code, w.Body.String())
		}
		var out Infrastructure
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Empty: servers and counts, nothing needs attention but beta's agent.
	o := get()
	names := []string{}
	for _, s := range o.Servers {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "alpha,beta,direct,kube" {
		t.Fatalf("servers must leave out what the viewer may not read: %v", names)
	}
	if o.Counts.Servers != 4 || o.Counts.Online != 1 || o.Counts.Offline != 1 || o.LiveSeconds != LiveSeconds || o.IntervalSeconds != 60 {
		t.Fatalf("counts: %+v", o)
	}
	if len(o.Items) != 1 || o.Items[0].Source != "agent" || o.Items[0].EnvironmentID != beta || o.Items[0].Level != "critical" {
		t.Fatalf("offline agent: %+v", o.Items)
	}
	for _, s := range o.Servers {
		if (s.Name == "alpha") != (s.Agent != nil && s.Agent.Online) || (s.Name == "direct" && s.Agent != nil) || (s.Name == "kube" && s.Kind != "kubernetes") {
			t.Fatalf("agent state: %+v", s)
		}
	}
	// Opening the page asks the active Core to sample live.
	var watched bool
	db.QueryRow(ctx, `SELECT live_until>now() FROM monitoring_settings`).Scan(&watched)
	if !watched {
		t.Fatal("the overview must ask for live sampling")
	}

	// Live samples update the latest value only: no history, no alerts.
	if err = m.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	cpu = 99
	if err = m.SampleLive(ctx); err != nil {
		t.Fatal(err)
	}
	var history, opened int
	db.QueryRow(ctx, `SELECT count(*) FROM host_metrics WHERE environment_id=$1`, alpha).Scan(&history)
	db.QueryRow(ctx, `SELECT count(*) FROM monitoring_alerts`).Scan(&opened)
	if history != 1 || opened != 0 {
		t.Fatalf("live samples must not add history (%d) or open alerts (%d)", history, opened)
	}
	server := func(o Infrastructure, name string) ServerState {
		for _, s := range o.Servers {
			if s.Name == name {
				return s
			}
		}
		t.Fatalf("no server %s", name)
		return ServerState{}
	}
	if l := server(get(), "alpha").Latest; l == nil || l.CPU != 99 {
		t.Fatalf("the latest value must be the live sample: %+v", l)
	}
	// A newer collection wins over an older live sample.
	exec(`UPDATE host_metrics_live SET at=at-interval '1 minute'`)
	cpu = 30
	if err = m.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	if l := server(get(), "alpha").Latest; l == nil || l.CPU != 30 {
		t.Fatalf("the newest sample must win: %+v", l)
	}

	// Threshold breaches, alerts, image updates and failed deployments.
	cpu = 96
	time.Sleep(10 * time.Millisecond)
	if err = m.Collect(ctx); err != nil {
		t.Fatal(err)
	}
	var usage, kubeAlert, hiddenAlert, secretAlert, shopAlert int64
	scan := func(dst *int64, sql string, args ...any) {
		t.Helper()
		if err := db.QueryRow(ctx, sql+` RETURNING id`, args...).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	scan(&usage, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,title) VALUES('usage:'||$1::text||':cpu','server_usage_cpu','critical',$1::uuid,'environment',$1::text,'CPU')`, alpha)
	scan(&kubeAlert, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title) VALUES('k','container_state','warning',$1::uuid,'container',$1::text||'/web','web','web stopped')`, kube)
	scan(&hiddenAlert, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,title) VALUES('h','container_state','critical',$1::uuid,'container',$1::text||'/x','x stopped')`, hidden)
	scan(&secretAlert, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,title) VALUES('s','stack_state','warning',$1,'stack',$2,'secret unhealthy')`, alpha, secret)
	scan(&shopAlert, `INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title) VALUES('stack:'||$2::text,'stack_state','warning',$1,'stack',$2::text,'shop','shop unhealthy')`, alpha, shop)
	exec(`INSERT INTO alerts(key,type,level,environment_id,title) VALUES('i','image_update','info',$1,'info alerts stay out'),('old','container_state','critical',$1,'resolved')`, alpha)
	exec(`UPDATE alerts SET resolved_at=now() WHERE key='old'`)
	open, closed := platform.ID(), platform.ID()
	exec(`INSERT INTO incidents VALUES($1,14,'Shop down','acknowledged'),($2,9,'Old','resolved')`, open, closed)
	exec(`INSERT INTO incident_signals(incident_id,alert_id) VALUES($1,$3),($1,$4),($2,$5)`, open, closed, usage, shopAlert, kubeAlert)
	exec(`INSERT INTO image_update_status(environment_id,image,state) VALUES($1,'nginx','available'),($1,'redis','available'),($1,'pg','current'),($2,'nginx','available')`, alpha, hidden)
	deploy := func(stack, state, age string) {
		exec(`INSERT INTO jobs VALUES($1,'compose.deploy','compose:agent://'||$2::text||':'||$3::text,$3::text||' · alpha',$4,now()-$5::interval)`, platform.ID(), alpha, stack, state, age)
	}
	deploy("shop", "failed", "1 hour")
	deploy("shop", "succeeded", "2 hours")
	deploy("blog", "failed", "2 hours")
	deploy("blog", "succeeded", "1 hour")
	deploy("secret", "failed", "1 hour")
	deploy("legacy", "failed", "3 hours")
	deploy("ancient", "failed", "30 hours")

	o = get()
	got := []string{}
	for _, it := range o.Items {
		incident := ""
		if it.Incident != nil {
			incident = fmt.Sprintf("#%d", it.Incident.Number)
		}
		got = append(got, it.Level+" "+it.Source+" "+it.Category+" "+it.ResourceName+" "+it.Page+incident)
	}
	want := []string{
		"critical threshold Server alpha Monitoring#14",
		"critical agent Server beta Servers",
		"warning alert Kubernetes web Kubernetes",
		"warning alert Stack shop Compose stacks#14",
		"warning deployment Deployment legacy Executions",
		"warning deployment Deployment shop Executions",
		"info image-updates Image update alpha Image updates",
	}
	sort.Strings(got[2:6])
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("items:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, it := range o.Items {
		if it.Source == "deployment" && it.ResourceName == "shop" && (it.ResourceKind != "stack" || it.ResourceID != shop || it.JobID == "") {
			t.Fatalf("a failed deployment names its stack and execution: %+v", it)
		}
	}
	c := o.Counts
	if c.Critical != 2 || c.Warnings != 4 || c.Firing != 3 || c.ImageUpdates != 2 || c.FailedDeployments != 2 || len(o.Unavailable) != 0 {
		t.Fatalf("counts: %+v unavailable %v", c, o.Unavailable)
	}

	// An open unreachable alert replaces the offline agent item.
	exec(`INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title) VALUES('server:'||$1::text,'server_unreachable','critical',$1::uuid,'environment',$1::text,'beta','beta unreachable')`, beta)
	agentItems := 0
	for _, it := range get().Items {
		if it.EnvironmentID == beta && (it.Source == "agent" || it.Source == "alert") {
			agentItems++
		}
	}
	if agentItems != 1 {
		t.Fatalf("beta must be listed once, got %d", agentItems)
	}

	// A source that cannot be read is named; the rest still shows.
	exec(`ALTER TABLE alerts RENAME TO alerts_gone`)
	exec(`DROP TABLE jobs`)
	o = get()
	if strings.Join(o.Unavailable, ",") != "alerts,deployments" || len(o.Servers) != 4 || o.Counts.ImageUpdates != 2 {
		t.Fatalf("partial overview: %+v", o)
	}
}
