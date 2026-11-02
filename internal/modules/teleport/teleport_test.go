package teleport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	tp "wemanageit/internal/teleport"
	"wemanageit/internal/teleport/teleporttest"
)

// identityFile stands in for a Teleport identity file; it must never be
// shown, logged or stored in plain text.
const identityFile = "-----BEGIN RSA PRIVATE KEY-----\nsecret-identity-material\n-----END RSA PRIVATE KEY-----\n"

type harness struct {
	t        *testing.T
	ctx      context.Context
	db       *pgxpool.Pool
	m        *Module
	ap       *approvals.Module
	mux      *http.ServeMux
	cluster  *teleporttest.Cluster
	connects int
	// Users and Servers.
	alice, bob, carol platform.User
	web, dbServer     string
	mu                sync.Mutex
	logs              map[string][]Log
}

func setup(t *testing.T) *harness {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	name := "teleport_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); root.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); root.Close() })
	for _, s := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`,
		`CREATE TABLE IF NOT EXISTS workspace_groups(workspace_id uuid,name text,members uuid[])`,
		`CREATE TABLE IF NOT EXISTS workspace_members(workspace_id uuid,user_id uuid,role text)`,
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	ap, err := approvals.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	ap.StepUp = func(http.ResponseWriter, *http.Request) bool { return true }
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, ctx: ctx, db: db, m: m, ap: ap, mux: http.NewServeMux(), cluster: teleporttest.New("example.org"), logs: map[string][]Log{}}
	m.Connect = func(_ context.Context, proxy, identity string) (tp.Cluster, error) {
		if identity != identityFile {
			return nil, errors.New("not a Teleport identity file")
		}
		h.connects++
		return h.cluster, nil
	}
	h.web, h.dbServer = platform.ID(), platform.ID()
	for id, n := range map[string]string{h.web: "web1", h.dbServer: "db1"} {
		if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,'agent://x')`, id, n); err != nil {
			t.Fatal(err)
		}
	}
	m.Servers = func(context.Context) ([]ServerFacts, error) {
		return []ServerFacts{{ID: h.web, Name: "web1", Hostnames: []string{"web1.example.org"}, Addresses: []string{"10.0.0.5"}},
			{ID: h.dbServer, Name: "db1", Addresses: []string{"10.0.0.6"}}}, nil
	}
	m.Write = func(_ context.Context, source, env string, logs []Log) error {
		h.mu.Lock()
		h.logs[env] = append(h.logs[env], logs...)
		h.mu.Unlock()
		return nil
	}
	m.RegisterApprovals(ap)
	m.Register(h.mux)
	ap.Register(h.mux, http.NewServeMux())
	user := func(name, role, email string) platform.User {
		u := platform.User{ID: platform.ID(), Username: name, Role: role}
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,email) VALUES($1,$2,'x',$3,$4)`, u.ID, name, role, email); err != nil {
			t.Fatal(err)
		}
		return u
	}
	h.alice = user("alice", "admin", "alice@example.org")
	h.bob = user("bob", "operator", "bob@example.org")
	h.carol = user("carol", "admin", "")
	if _, err := db.Exec(ctx, `INSERT INTO workspace_members VALUES($1,$2,'member')`, workspaces.DefaultID, h.bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO workspace_groups VALUES($1,'ops',ARRAY[$2::uuid])`, workspaces.DefaultID, h.bob.ID); err != nil {
		t.Fatal(err)
	}
	h.cluster.LoginsOf = map[string][]string{"bot-wemanageit": {"deploy", "root"}, "alice@example.org": {"ubuntu", "alice"}}
	h.cluster.NodeList = []tp.Node{
		{ID: "n-web", Hostname: "web1.example.org", Addr: "10.0.0.5:3022"},
		{ID: "n-db", Hostname: "ip-10-0-0-6", Labels: map[string]string{ServerLabel: "db1"}},
		{ID: "n-other", Hostname: "build", Addr: "10.9.9.9:3022"},
	}
	return h
}

func (h *harness) call(u platform.User, method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw)).WithContext(platform.WithUser(h.ctx, u))
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	return w
}

func (h *harness) connect(in ConnectionInput) Connection {
	h.t.Helper()
	w := h.call(h.alice, "POST", "/api/teleport/connections", in)
	if w.Code != 201 {
		h.t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	var c Connection
	json.Unmarshal(w.Body.Bytes(), &c)
	return c
}

func input(mut func(*ConnectionInput)) ConnectionInput {
	in := ConnectionInput{Name: "Prod", ProxyAddress: "teleport.example.org", IdentityMode: "file", Identity: identityFile, UseServers: true}
	if mut != nil {
		mut(&in)
	}
	return in
}

// A connection stores its identity sealed and never shows or audits it;
// a switch is refused while Teleport is unreachable.
func TestConnectionKeepsIdentitySecret(t *testing.T) {
	h := setup(t)
	h.cluster.Down = true
	if w := h.call(h.alice, "POST", "/api/teleport/connections", input(nil)); w.Code != 409 || !strings.Contains(w.Body.String(), "once Core can reach Teleport") {
		t.Fatalf("an unreachable cluster with Servers on: %d %s", w.Code, w.Body)
	}
	h.cluster.Down = false
	if w := h.call(h.bob, "POST", "/api/teleport/connections", input(nil)); w.Code != 403 {
		t.Fatalf("an operator connected a cluster: %d", w.Code)
	}
	c := h.connect(input(nil))
	if c.Cluster != "example.org" || c.ProxyAddress != "teleport.example.org:443" || c.IdentityUser != "bot-wemanageit" || !c.HasIdentity {
		t.Fatalf("connection = %+v", c)
	}
	list := h.call(h.alice, "GET", "/api/teleport/connections", nil).Body.String()
	var sealed, audit string
	h.db.QueryRow(h.ctx, `SELECT identity_sealed FROM teleport_connections`).Scan(&sealed)
	h.db.QueryRow(h.ctx, `SELECT string_agg(coalesce(details::text,''),' ') FROM audit`).Scan(&audit)
	for where, s := range map[string]string{"list": list, "database": sealed, "audit": audit} {
		if strings.Contains(s, "secret-identity-material") {
			t.Errorf("the identity file is readable in the %s", where)
		}
	}
	// Editing without a new identity keeps the stored one.
	w := h.call(h.alice, "PUT", "/api/teleport/connections/"+c.ID, input(func(in *ConnectionInput) { in.Identity, in.Name = "", "Production" }))
	if w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	h.m.drop(c.ID)
	if _, err := h.m.cluster(h.ctx, mustLoad(t, h, c.ID)); err != nil {
		t.Fatalf("the stored identity no longer opens: %v", err)
	}
	// Disconnecting keeps everything and stops the work.
	if w := h.call(h.alice, "POST", "/api/teleport/connections/"+c.ID+"/disconnect", nil); w.Code != 200 {
		t.Fatalf("disconnect: %d %s", w.Code, w.Body)
	}
	if got := mustLoad(t, h, c.ID); got.State != "disconnected" {
		t.Fatalf("state = %s", got.State)
	}
}

func mustLoad(t *testing.T, h *harness, id string) Connection {
	t.Helper()
	c, err := h.m.load(h.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Nodes match Servers by label, then host name, then address; a manual
// mapping wins until it is dropped.
func TestNodesMatchServers(t *testing.T) {
	h := setup(t)
	c := h.connect(input(nil))
	h.m.Step(h.ctx)
	nodes := func() map[string]Node {
		var list []Node
		json.Unmarshal(h.call(h.alice, "GET", "/api/teleport/connections/"+c.ID+"/nodes", nil).Body.Bytes(), &list)
		out := map[string]Node{}
		for _, n := range list {
			out[n.ID] = n
		}
		return out
	}
	got := nodes()
	if got["n-web"].ServerID != h.web || got["n-web"].Match != "hostname" {
		t.Errorf("n-web = %+v", got["n-web"])
	}
	if got["n-db"].ServerID != h.dbServer || got["n-db"].Match != "label" {
		t.Errorf("n-db = %+v", got["n-db"])
	}
	if got["n-other"].ServerID != "" || got["n-other"].Match != "none" {
		t.Errorf("n-other = %+v", got["n-other"])
	}
	if w := h.call(h.alice, "PUT", "/api/teleport/connections/"+c.ID+"/nodes/n-other", NodeMapping{ServerID: h.web}); w.Code != 200 {
		t.Fatalf("map: %d %s", w.Code, w.Body)
	}
	h.m.soon(c.ID, "nodes")
	h.m.Step(h.ctx)
	if n := nodes()["n-other"]; n.ServerID != h.web || !n.Manual || n.Match != "manual" {
		t.Fatalf("a manual mapping was lost: %+v", n)
	}
	if w := h.call(h.alice, "DELETE", "/api/teleport/connections/"+c.ID+"/nodes/n-other", nil); w.Code != 200 {
		t.Fatalf("unmap: %d %s", w.Code, w.Body)
	}
	h.m.soon(c.ID, "nodes")
	h.m.Step(h.ctx)
	if n := nodes()["n-other"]; n.ServerID != "" || n.Manual {
		t.Fatalf("unmapped node = %+v", n)
	}
	// A node Teleport stops listing is marked gone, not deleted.
	h.cluster.Lock()
	h.cluster.NodeList = h.cluster.NodeList[:2]
	h.cluster.Unlock()
	h.m.soon(c.ID, "nodes")
	h.m.Step(h.ctx)
	if n, ok := nodes()["n-other"]; !ok || n.GoneAt == nil {
		t.Fatalf("a node no longer listed = %+v (kept %v)", n, ok)
	}
	var access ServerAccess
	json.Unmarshal(h.call(h.alice, "GET", "/api/servers/"+h.web+"/teleport", nil).Body.Bytes(), &access)
	if len(access.Nodes) != 1 || access.Nodes[0].ID != "n-web" || !strings.HasPrefix(access.Nodes[0].WebURL, "https://teleport.example.org/") {
		t.Fatalf("server access = %+v", access)
	}
}

// A Teleport Terminal impersonates the signed-in person's Teleport user,
// or uses Core's own identity limited to its service logins.
func TestTerminalsThroughTeleport(t *testing.T) {
	h := setup(t)
	h.connect(input(func(in *ConnectionInput) {
		in.UseTerminals, in.ConnectAs, in.ServiceLogins = true, "both", []string{"deploy"}
	}))
	h.m.Step(h.ctx)
	var logins Logins
	w := h.call(h.alice, "GET", "/api/servers/"+h.web+"/teleport/logins", nil)
	json.Unmarshal(w.Body.Bytes(), &logins)
	if w.Code != 200 || logins.User != "alice@example.org" || !slices.Equal(logins.Logins, []string{"ubuntu", "alice"}) {
		t.Fatalf("logins as user: %d %+v", w.Code, logins)
	}
	w = h.call(h.alice, "GET", "/api/servers/"+h.web+"/teleport/logins?as=wemanageit", nil)
	json.Unmarshal(w.Body.Bytes(), &logins)
	if !slices.Equal(logins.Logins, []string{"deploy"}) {
		t.Fatalf("service logins = %v (root must be filtered out)", logins.Logins)
	}
	s, err := h.m.Open(h.ctx, h.alice, h.web, "ubuntu", "user", "term-1", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	n, _ := s.Read(buf)
	if !strings.Contains(string(buf[:n]), "logged in as ubuntu@n-web") {
		t.Fatalf("greeting = %q", buf[:n])
	}
	s.Write([]byte("exit\n"))
	s.Close()
	var opened int
	h.db.QueryRow(h.ctx, `SELECT count(*) FROM audit WHERE action='teleport.terminal.open' AND resource=$1`, h.web).Scan(&opened)
	if opened != 1 {
		t.Errorf("terminal opens audited = %d", opened)
	}
	for _, tc := range []struct {
		user        platform.User
		server, as  string
		login, want string
	}{
		{h.alice, h.web, "user", "root", "does not allow the login root"},
		{h.alice, h.web, "wemanageit", "root", "does not allow the login root"},
		{h.carol, h.web, "user", "ubuntu", "You have no Teleport user"},
		{h.bob, h.web, "user", "ubuntu", "Teleport refused the certificate"},
		{h.alice, h.dbServer + "x", "user", "ubuntu", "not mapped to a Teleport node"},
	} {
		if _, err := h.m.Open(h.ctx, tc.user, tc.server, tc.login, tc.as, "t", 80, 24); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s as %s with %s: %v, want %q", tc.user.Username, tc.as, tc.login, err, tc.want)
		}
	}
	h.cluster.Lock()
	h.cluster.Impersonable = []string{}
	h.cluster.Unlock()
	if _, err := h.m.Open(h.ctx, h.alice, h.web, "ubuntu", "user", "t", 80, 24); err == nil || !strings.Contains(err.Error(), "refused WeManageIt's identity acting as") {
		t.Errorf("impersonation refused: %v", err)
	}
}

// Access requests open Approvals; answers given here are applied in
// Teleport, queued while it is down, and answers given in Teleport close
// the Approval.
func TestAccessRequestsAsApprovals(t *testing.T) {
	h := setup(t)
	c := h.connect(input(func(in *ConnectionInput) { in.UseRequests = true }))
	if w := h.call(h.alice, "PUT", "/api/teleport/connections/"+c.ID+"/rules", []Rule{{Match: "prod-*", Groups: []string{"nobody"}}}); w.Code != 400 {
		t.Fatalf("a rule naming a missing group: %d %s", w.Code, w.Body)
	}
	if w := h.call(h.alice, "PUT", "/api/teleport/connections/"+c.ID+"/rules", []Rule{{Match: "prod-*", Groups: []string{"ops"}}}); w.Code != 200 {
		t.Fatalf("rules: %d %s", w.Code, w.Body)
	}
	pending := func(id, user string, roles ...string) tp.AccessRequest {
		return tp.AccessRequest{ID: id, User: user, State: "pending", Roles: roles, Created: time.Now(), Expires: time.Now().Add(time.Hour)}
	}
	h.cluster.Requests = []tp.AccessRequest{pending("r1", "alice@example.org", "prod-admin"), pending("r2", "dave", "dev")}
	h.m.Step(h.ctx)
	approval := func(req string) approvals.Approval {
		t.Helper()
		a, err := h.ap.Get(h.ctx, approvalKind, c.ID+":"+req, "request")
		if err != nil {
			t.Fatalf("no Approval for %s: %v", req, err)
		}
		return a
	}
	if a := approval("r1"); !slices.Equal(a.Groups, []string{"ops"}) || !strings.Contains(a.Title, "alice@example.org") {
		t.Fatalf("r1's Approval = %+v", a)
	}
	if a := approval("r2"); !slices.Equal(a.Roles, []string{"admin"}) {
		t.Fatalf("a request no rule fits goes to administrators: %+v", a)
	}
	// Bob (in ops) approves r1; alice could not answer her own request.
	r1 := approval("r1")
	if w := h.call(h.alice, "POST", "/api/approvals/"+r1.ID+"/approve", map[string]any{}); w.Code != 403 {
		t.Fatalf("alice answered her own request: %d %s", w.Code, w.Body)
	}
	if w := h.call(h.bob, "POST", "/api/approvals/"+r1.ID+"/approve", map[string]any{}); w.Code != 200 {
		t.Fatalf("bob approves: %d %s", w.Code, w.Body)
	}
	if len(h.cluster.Updates) != 1 || h.cluster.Updates[0].ID != "r1" || !h.cluster.Updates[0].Approve || !slices.Equal(h.cluster.Updates[0].Annotations["wemanageit/approver"], []string{"bob"}) {
		t.Fatalf("Teleport updates = %+v", h.cluster.Updates)
	}
	var status ApprovalStatus
	json.Unmarshal(h.call(h.bob, "GET", "/api/teleport/approvals/"+r1.ID, nil).Body.Bytes(), &status)
	if status.ApplyState != "applied" || status.State != "approved" {
		t.Fatalf("status = %+v", status)
	}
	// Answered in Teleport: the Approval is settled with Teleport's reviewer.
	h.cluster.Lock()
	h.cluster.Requests[1].State, h.cluster.Requests[1].Reviewer, h.cluster.Requests[1].ResolveReason = "denied", "erin", "not now"
	h.cluster.Unlock()
	h.m.soon(c.ID, "requests")
	h.m.Step(h.ctx)
	if a := approval("r2"); a.State != "rejected" || a.Responder != "Teleport: erin" || a.Message != "not now" {
		t.Fatalf("r2 = %s by %s: %s", a.State, a.Responder, a.Message)
	}
	// While Teleport is down an answer is queued and applied later.
	h.cluster.Lock()
	h.cluster.Requests = append(h.cluster.Requests, pending("r3", "dave", "dev"), pending("r4", "dave", "dev"))
	h.cluster.Unlock()
	h.m.soon(c.ID, "requests")
	h.m.Step(h.ctx)
	h.cluster.Lock()
	h.cluster.Down = true
	h.cluster.Unlock()
	for _, req := range []string{"r3", "r4"} {
		if w := h.call(h.alice, "POST", "/api/approvals/"+approval(req).ID+"/approve", map[string]any{}); w.Code != 200 {
			t.Fatalf("approve %s: %d %s", req, w.Code, w.Body)
		}
	}
	applyState := func(req string) string {
		var s string
		h.db.QueryRow(h.ctx, `SELECT apply_state FROM teleport_requests WHERE request_id=$1`, req).Scan(&s)
		return s
	}
	if s := applyState("r3"); s != "pending" {
		t.Fatalf("r3 while down = %s", s)
	}
	// r4 is denied in Teleport meanwhile: a conflict, recorded in Audit.
	h.cluster.Lock()
	h.cluster.Down = false
	h.cluster.Requests[3].State = "denied"
	h.cluster.Unlock()
	h.db.Exec(h.ctx, `UPDATE teleport_requests SET next_at=now()-interval '1 second'`)
	h.m.soon(c.ID, "requests")
	h.m.Step(h.ctx)
	if s := applyState("r3"); s != "applied" {
		t.Fatalf("r3 once Teleport is back = %s", s)
	}
	if s := applyState("r4"); s != "conflict" {
		t.Fatalf("r4 answered both ways = %s", s)
	}
	var conflicts int
	h.db.QueryRow(h.ctx, `SELECT count(*) FROM audit WHERE action='teleport.approval.conflict'`).Scan(&conflicts)
	if conflicts != 1 {
		t.Fatalf("conflicts audited = %d", conflicts)
	}
}

// The audit log is read once per event: curated events go to Audit, all
// to Observe labelled with their Server, and join tokens never appear.
func TestEventsToAuditAndObserve(t *testing.T) {
	h := setup(t)
	c := h.connect(input(func(in *ConnectionInput) { in.UseEvents = true }))
	h.m.Step(h.ctx)
	ok := true
	now := time.Now()
	h.cluster.Emit(tp.Event{Type: "user.login", User: "alice@example.org", Time: now.Add(-time.Minute), Success: &ok})
	h.cluster.Emit(tp.Event{Type: "session.start", User: "alice@example.org", Login: "ubuntu", ServerID: "n-web", SessionID: "s-1", Time: now.Add(-50 * time.Second)})
	h.cluster.Emit(tp.Event{Type: "session.command", User: "alice@example.org", ServerID: "n-web", Time: now.Add(-40 * time.Second)})
	h.cluster.Emit(tp.Event{Type: "join_token.create", User: "admin", Time: now.Add(-30 * time.Second), Raw: json.RawMessage(`{"event":"join_token.create","name":"abcd-token-secret","uid":"uid-4"}`)})
	h.m.soon(c.ID, "events")
	h.m.Step(h.ctx)
	h.m.soon(c.ID, "events")
	h.m.Step(h.ctx)
	actions := map[string]int{}
	rows, _ := h.db.Query(h.ctx, `SELECT action,actor_id,resource,coalesce(details::text,'') FROM audit WHERE action LIKE 'teleport.%' AND action NOT LIKE 'teleport.connection%'`)
	for rows.Next() {
		var action, actorID, resource, details string
		rows.Scan(&action, &actorID, &resource, &details)
		actions[action]++
		if strings.Contains(details, "abcd-token-secret") {
			t.Errorf("a join token reached Audit: %s", details)
		}
		if action == "teleport.session.start" && (actorID != h.alice.ID || resource != h.web) {
			t.Errorf("session.start actor %q on %q", actorID, resource)
		}
	}
	rows.Close()
	if actions["teleport.user.login"] != 1 || actions["teleport.session.start"] != 1 || actions["teleport.join_token.create"] != 1 || actions["teleport.session.command"] != 0 {
		t.Fatalf("audited (each once, commands only in Observe) = %v", actions)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.logs[h.web]) != 2 || len(h.logs[""]) != 2 {
		t.Fatalf("Observe logs: %d on web1, %d unattributed", len(h.logs[h.web]), len(h.logs[""]))
	}
	for _, l := range append(h.logs[h.web], h.logs[""]...) {
		if strings.Contains(l.Body, "abcd-token-secret") {
			t.Errorf("a join token reached Observe: %s", l.Body)
		}
		if l.Labels["cluster"] != "example.org" || l.Labels["event"] == "" {
			t.Errorf("labels = %v", l.Labels)
		}
	}
	var sessions int
	h.db.QueryRow(h.ctx, `SELECT count(*) FROM teleport_sessions WHERE session_id='s-1'`).Scan(&sessions)
	if sessions != 1 {
		t.Fatalf("sessions = %d", sessions)
	}
}
