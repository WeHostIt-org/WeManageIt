package builders

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

type fixture struct {
	t     *testing.T
	ctx   context.Context
	m     *Module
	queue *jobs.Module
	// online servers; forgotten and revoked record the agent hooks' calls.
	mu        sync.Mutex
	online    map[string]bool
	forgotten []string
	revoked   []string
	keys      map[string]string
	admin     platform.User
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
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
	schema := "builders_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	// Executions are only recorded here, never run.
	queue.Handle("build.run", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, vault); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	f := &fixture{t: t, ctx: ctx, m: m, queue: queue, online: map[string]bool{}, keys: map[string]string{}}
	m.Poll = 20 * time.Millisecond
	m.Online = func(_ context.Context, id string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.online[id] }
	m.Forget = func(_ context.Context, id string) error {
		f.mu.Lock()
		f.forgotten = append(f.forgotten, id)
		f.mu.Unlock()
		_, err := db.Exec(context.Background(), `DELETE FROM environments WHERE id::text=$1`, id)
		return err
	}
	m.RevokeKey = func(_ context.Context, id string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.revoked = append(f.revoked, id)
		return nil
	}
	m.IssueKey = func(_ context.Context, name string, tags []string, ttl time.Duration, uses int) (string, string, error) {
		if uses != 1 || ttl > time.Hour || len(tags) != 1 {
			t.Errorf("key %s: %v %v %d", name, tags, ttl, uses)
		}
		id := platform.ID()
		f.mu.Lock()
		f.keys[id] = "token-" + id[:8]
		f.mu.Unlock()
		return id, "token-" + id[:8], nil
	}
	m.PublicURL = func(context.Context) string { return "https://core.example.org/" }
	return f
}

// server adds a Docker environment, optionally agent-managed.
func (f *fixture) server(name string, agent bool) string {
	id := platform.ID()
	endpoint := "https://" + name + ":2376"
	if agent {
		endpoint = "agent://" + id
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, id, name, endpoint); err != nil {
		f.t.Fatal(err)
	}
	f.mu.Lock()
	f.online[id] = true
	f.mu.Unlock()
	return id
}

// running returns a context for a new running execution.
func (f *fixture) running() (context.Context, string) {
	if f.admin.ID == "" {
		f.admin = platform.User{ID: platform.ID(), Username: "admin", Role: "admin"}
		if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'admin','x','admin')`, f.admin.ID); err != nil {
			f.t.Fatal(err)
		}
	}
	j, err := f.queue.Enqueue(f.ctx, f.admin, "build.run", "test:"+platform.ID(), "test", map[string]string{})
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err = f.m.DB.Exec(f.ctx, `UPDATE jobs SET state='running',started_at=now() WHERE id=$1`, j.ID); err != nil {
		f.t.Fatal(err)
	}
	return jobs.WithCurrent(f.ctx, j.ID), j.ID
}

func (f *fixture) save(b Builder) string {
	f.t.Helper()
	if err := f.m.validate(f.ctx, &b); err != nil {
		f.t.Fatal(err)
	}
	id := platform.ID()
	cfg := []byte("{}")
	sealed := ""
	if b.AWS != nil {
		cfg, _ = json.Marshal(b.AWS)
		sealed = f.m.Vault.Seal("secret-key")
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO builders(id,name,kind,environment_ids,slots,aws,aws_secret,updated_by) VALUES($1,$2,$3,$4::uuid[],$5,$6,$7,'test')`, id, b.Name, b.Kind, b.EnvironmentIDs, b.Slots, cfg, sealed); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func TestServerPools(t *testing.T) {
	f := newFixture(t)
	a, b := f.server("build-a", true), f.server("build-b", true)
	direct := f.server("engine", false)
	offline := f.server("build-c", true)
	f.online[offline] = false
	pool := f.save(Builder{Name: "pool", Kind: "servers", EnvironmentIDs: []string{a, b, offline}})
	var out bytes.Buffer

	// Simultaneous runs go to different servers.
	ctx1, _ := f.running()
	ctx2, _ := f.running()
	l1, err := f.m.Acquire(ctx1, pool, true, &out)
	if err != nil {
		t.Fatal(err)
	}
	l2, err := f.m.Acquire(ctx2, pool, true, &out)
	if err != nil || l1.EnvironmentID == l2.EnvironmentID || l2.EnvironmentID == offline {
		t.Fatalf("spread: %v %v %v", l1, l2, err)
	}
	// A third waits until a slot frees.
	ctx3, _ := f.running()
	got := make(chan *Lease)
	go func() {
		l, err := f.m.Acquire(ctx3, pool, true, io.Discard)
		if err != nil {
			t.Error(err)
		}
		got <- l
	}()
	select {
	case <-got:
		t.Fatal("a third run did not wait")
	case <-time.After(200 * time.Millisecond):
	}
	l1.Release()
	l1.Release()
	select {
	case l3 := <-got:
		if l3.EnvironmentID != l1.EnvironmentID {
			t.Fatalf("freed slot not reused: %v", l3)
		}
		l3.Release()
	case <-time.After(5 * time.Second):
		t.Fatal("waiting run never started")
	}
	if !strings.Contains(out.String(), "running on build-") {
		t.Fatalf("output: %s", out.String())
	}
	// A slot held by an execution that ended is freed.
	f.m.DB.Exec(f.ctx, `UPDATE jobs SET state='failed',finished_at=now() WHERE id::text=$1`, jobs.Current(ctx2))
	ctx4, _ := f.running()
	ctx5, _ := f.running()
	if _, err = f.m.Acquire(ctx4, pool, true, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err = f.m.Acquire(ctx5, pool, true, io.Discard); err != nil {
		t.Fatal("stale slot not freed:", err)
	}
	// Cancelling a waiting run returns.
	waitCtx, cancel := context.WithCancel(ctx1)
	cancel()
	if _, err = f.m.Acquire(waitCtx, pool, true, io.Discard); err == nil {
		t.Fatal("cancelled wait succeeded")
	}

	// Slots allow several runs per server; agentOnly skips direct engines.
	mixed := f.save(Builder{Name: "mixed", Kind: "servers", EnvironmentIDs: []string{direct, a}, Slots: 2})
	if err := f.m.Exists(f.ctx, mixed, true); err == nil {
		t.Fatal("a pool with a direct engine accepted for checkouts")
	}
	if err := f.m.Exists(f.ctx, pool, true); err != nil {
		t.Fatal(err)
	}
	ctx6, _ := f.running()
	l6, err := f.m.Acquire(ctx6, mixed, false, io.Discard)
	if err != nil || l6.EnvironmentID != direct {
		t.Fatalf("idle direct engine not chosen: %v %v", l6, err)
	}
	ctx7, _ := f.running()
	if l7, err := f.m.Acquire(ctx7, mixed, false, io.Discard); err != nil || l7.EnvironmentID != a {
		t.Fatalf("least busy server not chosen: %v %v", l7, err)
	}
	ctx8, _ := f.running()
	if l8, err := f.m.Acquire(ctx8, mixed, false, io.Discard); err != nil || l8.EnvironmentID == "" {
		t.Fatalf("second slot: %v %v", l8, err)
	}

	// Validation.
	for name, bad := range map[string]Builder{
		"no servers":     {Name: "x", Kind: "servers"},
		"unknown server": {Name: "x", Kind: "servers", EnvironmentIDs: []string{platform.ID()}},
		"slots":          {Name: "x", Kind: "servers", EnvironmentIDs: []string{a}, Slots: 17},
		"name":           {Name: "Bad Name", Kind: "servers", EnvironmentIDs: []string{a}},
		"kind":           {Name: "x", Kind: "gcp"},
		"aws missing":    {Name: "x", Kind: "aws"},
		"region":         {Name: "x", Kind: "aws", AWS: &AWS{Region: "mars", AccessKeyID: "AKIAEXAMPLEKEY123", ImageID: "ami-0123456789abcdef0", InstanceType: "c7i.large"}},
		"ami":            {Name: "x", Kind: "aws", AWS: &AWS{Region: "us-east-1", AccessKeyID: "AKIAEXAMPLEKEY123", ImageID: "ubuntu", InstanceType: "c7i.large"}},
		"spot price":     {Name: "x", Kind: "aws", AWS: &AWS{Region: "us-east-1", AccessKeyID: "AKIAEXAMPLEKEY123", ImageID: "ami-0123456789abcdef0", InstanceType: "c7i.large", SpotMaxPrice: "0.1"}},
		"core url":       {Name: "x", Kind: "aws", AWS: &AWS{Region: "us-east-1", AccessKeyID: "AKIAEXAMPLEKEY123", ImageID: "ami-0123456789abcdef0", InstanceType: "c7i.large", CoreURL: "http://core"}},
		"times":          {Name: "x", Kind: "aws", AWS: &AWS{Region: "us-east-1", AccessKeyID: "AKIAEXAMPLEKEY123", ImageID: "ami-0123456789abcdef0", InstanceType: "c7i.large", BootMinutes: 30, MaxMinutes: 20}},
	} {
		if err := f.m.validate(f.ctx, &bad); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// fakeEC2 answers RunInstances and TerminateInstances.
type fakeEC2 struct {
	mu         sync.Mutex
	calls      []url.Values
	spotRefuse bool
	dryRun     bool
	next       int
}

func (e *fakeEC2) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	v, _ := url.ParseQuery(string(body))
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIAEXAMPLEKEY123/") || !strings.Contains(r.Header.Get("Authorization"), "/eu-west-1/ec2/aws4_request") {
		w.WriteHeader(401)
		return
	}
	e.calls = append(e.calls, v)
	fail := func(code string) {
		w.WriteHeader(400)
		fmt.Fprintf(w, `<Response><Errors><Error><Code>%s</Code><Message>%s happened</Message></Error></Errors></Response>`, code, code)
	}
	switch v.Get("Action") {
	case "RunInstances":
		if v.Get("DryRun") == "true" {
			fail("DryRunOperation")
			return
		}
		if e.spotRefuse && v.Get("InstanceMarketOptions.MarketType") == "spot" {
			fail("InsufficientInstanceCapacity")
			return
		}
		e.next++
		fmt.Fprintf(w, `<RunInstancesResponse><instancesSet><item><instanceId>i-%017d</instanceId></item></instancesSet></RunInstancesResponse>`, e.next)
	case "TerminateInstances":
		if v.Get("InstanceId.1") == "i-gone" {
			fail("InvalidInstanceID.NotFound")
			return
		}
		io.WriteString(w, `<TerminateInstancesResponse/>`)
	default:
		fail("UnsupportedOperation")
	}
}

func (e *fakeEC2) find(action string) []url.Values {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []url.Values
	for _, c := range e.calls {
		if c.Get("Action") == action {
			out = append(out, c)
		}
	}
	return out
}

func TestAWSInstances(t *testing.T) {
	f := newFixture(t)
	aws := &fakeEC2{}
	srv := httptest.NewServer(aws)
	defer srv.Close()
	f.m.EC2Endpoint = func(region string) string { return srv.URL + "/" + region }
	cfg := func(spot, fallback bool, max int) *AWS {
		return &AWS{Region: "eu-west-1", AccessKeyID: "AKIAEXAMPLEKEY123", ImageID: "ami-0123456789abcdef0", InstanceType: "c7i.large",
			SubnetID: "subnet-0123abcd", SecurityGroupIDs: []string{"sg-0123abcd"}, Spot: spot, OnDemandFallback: fallback, MaxInstances: max,
			Setup: "echo it's set up", BootMinutes: 2, MaxMinutes: 60, AgentImage: "registry.example.com/wemanageit/agent:latest"}
	}
	// No CA on the Builder: instances get Core's own authority.
	f.m.CoreCA = func(context.Context) string {
		return "-----BEGIN CERTIFICATE-----\nMIICORE\n-----END CERTIFICATE-----"
	}
	builder := f.save(Builder{Name: "cloud", Kind: "aws", AWS: cfg(true, true, 1)})

	// The agent "connects" when an environment with the instance's name
	// appears, as enrollment creates it.
	enroll := func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			var name string
			if f.m.DB.QueryRow(f.ctx, `SELECT agent_name FROM builder_instances WHERE state='starting' ORDER BY launched_at DESC LIMIT 1`).Scan(&name) == nil {
				f.server(name, true)
				return
			}
		}
		t.Error("instance never started")
	}
	aws.spotRefuse = true
	ctx, job := f.running()
	go enroll()
	var out bytes.Buffer
	lease, err := f.m.Acquire(ctx, builder, true, &out)
	if err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	runs := aws.find("RunInstances")
	if len(runs) != 2 || runs[0].Get("InstanceMarketOptions.MarketType") != "spot" || runs[1].Get("InstanceMarketOptions.MarketType") != "" {
		t.Fatalf("spot then on-demand: %v", runs)
	}
	r := runs[1]
	ud, _ := base64.StdEncoding.DecodeString(r.Get("UserData"))
	user := string(ud)
	for _, want := range []string{"enrollment.key", "token-", "'-core=https://core.example.org'", "'-name=" + lease.Name + "'", "'-builds'", "-checkouts=", "core-ca.pem", base64.StdEncoding.EncodeToString([]byte("-----BEGIN CERTIFICATE-----\nMIICORE\n-----END CERTIFICATE-----\n")), "echo it's set up", "sleep 3600; shutdown -h now", "registry.example.com/wemanageit/agent:latest"} {
		if !strings.Contains(user, want) {
			t.Errorf("user data lacks %q:\n%s", want, user)
		}
	}
	if r.Get("InstanceType") != "c7i.large" || r.Get("SubnetId") != "subnet-0123abcd" || r.Get("SecurityGroupId.1") != "sg-0123abcd" || r.Get("InstanceInitiatedShutdownBehavior") != "terminate" || r.Get("TagSpecification.1.Tag.2.Value") != "cloud" {
		t.Fatalf("launch parameters: %v", r)
	}
	if !strings.Contains(out.String(), "Spot capacity was refused") || !strings.Contains(out.String(), "is ready") {
		t.Fatalf("output: %s", out.String())
	}
	var instance, state, recorded string
	f.m.DB.QueryRow(f.ctx, `SELECT instance_id,state,job_id FROM builder_instances`).Scan(&instance, &state, &recorded)
	if state != "ready" || recorded != job || !strings.HasPrefix(instance, "i-") {
		t.Fatalf("instance record: %s %s %s", instance, state, recorded)
	}

	// A second run waits: the Builder allows one instance.
	ctx2, _ := f.running()
	waiting, cancel := context.WithTimeout(ctx2, 300*time.Millisecond)
	defer cancel()
	var waitOut bytes.Buffer
	if _, err = f.m.Acquire(waiting, builder, true, &waitOut); err == nil || !strings.Contains(waitOut.String(), "waiting for one to finish") {
		t.Fatalf("instance limit: %v %s", err, waitOut.String())
	}

	// Release terminates the instance, forgets its server and revokes the key.
	lease.Release()
	if term := aws.find("TerminateInstances"); len(term) != 1 || term[0].Get("InstanceId.1") != instance {
		t.Fatalf("terminate: %v", term)
	}
	f.m.DB.QueryRow(f.ctx, `SELECT state FROM builder_instances`).Scan(&state)
	if state != "terminated" || len(f.forgotten) != 1 || len(f.revoked) != 1 {
		t.Fatalf("teardown: %s %v %v", state, f.forgotten, f.revoked)
	}

	// An agent that never connects fails the run and still terminates.
	ctx3, _ := f.running()
	start := time.Now()
	f.m.DB.Exec(f.ctx, `UPDATE builders SET aws=jsonb_set(aws,'{bootMinutes}','0')`)
	if _, err = f.m.Acquire(ctx3, builder, true, io.Discard); err == nil || !strings.Contains(err.Error(), "did not connect") || time.Since(start) > 10*time.Second {
		t.Fatalf("boot timeout: %v", err)
	}
	if term := aws.find("TerminateInstances"); len(term) != 2 {
		t.Fatalf("failed instance not terminated: %v", term)
	}

	// The reaper terminates instances whose execution ended, as after a
	// crash, and retries ones AWS could not terminate.
	ctx4, job4 := f.running()
	f.m.DB.Exec(f.ctx, `INSERT INTO builder_instances(id,builder_id,region,instance_id,agent_name,job_id,state) VALUES($1,$2,'eu-west-1','i-lost','wmi-builder-lost',$3,'ready'),($4,$2,'eu-west-1','i-gone','wmi-builder-gone','','terminating')`,
		platform.ID(), builder, job4, platform.ID())
	f.m.Reap(ctx4)
	var open int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM builder_instances WHERE ended_at IS NULL`).Scan(&open)
	if open != 1 {
		t.Fatalf("reaper ended a running execution's instance or kept a gone one: %d open", open)
	}
	f.m.DB.Exec(f.ctx, `UPDATE jobs SET state='cancelled',finished_at=now() WHERE id::text=$1`, job4)
	f.m.Reap(f.ctx)
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM builder_instances WHERE ended_at IS NULL`).Scan(&open)
	if open != 0 {
		t.Fatalf("reaper left %d instances", open)
	}

	// The access check is a dry run.
	mux := http.NewServeMux()
	f.m.Register(mux)
	req := httptest.NewRequest("POST", "/api/builders/"+builder+"/check", nil)
	req = req.WithContext(platform.WithUser(req.Context(), platform.User{Username: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) || aws.find("RunInstances")[len(aws.find("RunInstances"))-1].Get("DryRun") != "true" {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	// The list never returns the secret.
	req = httptest.NewRequest("GET", "/api/builders", nil)
	req = req.WithContext(platform.WithUser(req.Context(), platform.User{Username: "admin", Role: "admin"}))
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret-key") || !strings.Contains(w.Body.String(), `"hasSecret":true`) || !strings.Contains(w.Body.String(), `"instances":[`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
}

func TestUserDataQuoting(t *testing.T) {
	s := userData(AWS{AgentImage: "img", MaxMinutes: 10}, "https://c", "n", "k'ey")
	if !strings.Contains(s, `'k'\''ey'`) || strings.Contains(s, "core-ca.pem") {
		t.Fatal(s)
	}
}
