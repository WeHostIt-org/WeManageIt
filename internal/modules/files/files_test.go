package files

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/sftp"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/hosts"
	"wemanageit/internal/platform"
	"wemanageit/internal/sshdial"
)

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

func database(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "files_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		root.Close()
	})
	return ctx, db
}

type caller struct {
	t   *testing.T
	ctx context.Context
	mux *http.ServeMux
}

func (c caller) do(role, method, path, body string, want int) []byte {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r = r.WithContext(platform.WithUser(c.ctx, platform.User{ID: platform.ID(), Username: role + "-user", Role: role}))
	w := httptest.NewRecorder()
	c.mux.ServeHTTP(w, r)
	if w.Code != want {
		c.t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}

// TestAgentFileChanges: changes need Host Management and Allow File Changes,
// turning the latter on asks for step-up, the agent gets the change and the
// staged content, and every change is recorded.
func TestAgentFileChanges(t *testing.T) {
	ctx, db := database(t)
	agentID, directID := platform.ID(), platform.ID()
	for id, endpoint := range map[string]string{agentID: "agent://" + agentID, directID: "unix:///var/run/docker.sock"} {
		if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, id, "env-"+id, endpoint); err != nil {
			t.Fatal(err)
		}
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	env := &environments.Module{DB: db, Vault: vault}
	if _, err := hosts.New(ctx, db, env); err != nil {
		t.Fatal(err)
	}
	type sent struct {
		action, path, content string
		change                hostinfo.Change
	}
	var got []sent
	answer := func() (*http.Response, error) {
		return reply(200, `{"entry":{"name":"a.txt","type":"file","size":2}}`), nil
	}
	env.AgentHostChange = func(_ context.Context, id, action, path string, c hostinfo.Change, content string) (*http.Response, error) {
		if id != agentID {
			t.Errorf("wrong agent %s", id)
		}
		s := sent{action: action, path: path, change: c}
		if content != "" {
			b, _ := os.ReadFile(content)
			s.content = string(b)
		}
		got = append(got, s)
		return answer()
	}
	m, err := New(ctx, db, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, env); err != nil {
		t.Fatal("migration must be repeatable", err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	c := caller{t, ctx, mux}
	base := "/api/environments/" + agentID + "/host/files"

	c.do("operator", "GET", base+"/settings", "", 403)
	c.do("admin", "GET", "/api/environments/"+directID+"/host/files/settings", "", 400)
	var s Settings
	_ = json.Unmarshal(c.do("admin", "GET", base+"/settings", "", 200), &s)
	if s.HostManagement || s.AllowChanges {
		t.Fatalf("defaults %+v", s)
	}
	c.do("admin", "PUT", base+"/content?path=/srv/a.txt", "hi", 403)
	if _, err = db.Exec(ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, agentID); err != nil {
		t.Fatal(err)
	}
	c.do("admin", "PUT", base+"/content?path=/srv/a.txt", "hi", 403)

	// Allowing changes needs step-up.
	c.do("admin", "PUT", base+"/settings", `{"allowChanges":true}`, 403)
	m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		platform.Error(w, 401, "Confirm it's you")
		return false
	}
	c.do("admin", "PUT", base+"/settings", `{"allowChanges":true}`, 401)
	m.StepUp = func(http.ResponseWriter, *http.Request) bool { return true }
	_ = json.Unmarshal(c.do("admin", "PUT", base+"/settings", `{"allowChanges":true}`, 200), &s)
	if !s.AllowChanges || s.UpdatedBy != "admin-user" {
		t.Fatalf("settings %+v", s)
	}

	var out Changed
	_ = json.Unmarshal(c.do("admin", "PUT", base+"/content?path=/srv/a.txt&create=1", "hi", 200), &out)
	if out.Entry == nil || out.Entry.Name != "a.txt" {
		t.Fatalf("entry %+v", out)
	}
	sum := strings.Repeat("ab", 32)
	c.do("admin", "PUT", base+"/content?path=/srv/a.txt&expect="+sum, "hello", 200)
	c.do("admin", "POST", base+"/change", `{"action":"delete","path":"/srv/old","recursive":true}`, 200)
	c.do("admin", "POST", base+"/change", `{"action":"rename","path":"/srv/a.txt","target":"/srv/b.txt"}`, 200)
	c.do("admin", "POST", base+"/change", `{"action":"write","path":"/srv/a.txt"}`, 400)
	c.do("admin", "POST", base+"/change", `{"action":"delete","path":"/"}`, 400)
	c.do("admin", "PUT", base+"/content?path=relative", "x", 400)
	want := []sent{
		{action: "write", path: "/srv/a.txt", content: "hi", change: hostinfo.Change{Create: true}},
		{action: "write", path: "/srv/a.txt", content: "hello", change: hostinfo.Change{Expect: sum}},
		{action: "delete", path: "/srv/old", change: hostinfo.Change{Recursive: true}},
		{action: "rename", path: "/srv/a.txt", change: hostinfo.Change{Target: "/srv/b.txt"}},
	}
	if len(got) != len(want) {
		t.Fatalf("sent %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("change %d: %+v want %+v", i, got[i], want[i])
		}
	}

	// Errors keep their status; an old agent is told to upgrade.
	answer = func() (*http.Response, error) {
		return reply(409, `{"message":"The file changed since it was opened. Reload it before saving."}`), nil
	}
	if b := c.do("admin", "PUT", base+"/content?path=/srv/a.txt&expect="+sum, "x", 409); !bytes.Contains(b, []byte("Reload")) {
		t.Fatalf("conflict %s", b)
	}
	answer = func() (*http.Response, error) { return reply(400, `{"message":"Unknown host operation"}`), nil }
	if b := c.do("admin", "POST", base+"/change", `{"action":"mkdir","path":"/srv/new"}`, 502); !bytes.Contains(b, []byte("Upgrade this server")) {
		t.Fatalf("old agent %s", b)
	}

	// Turning changes off needs no step-up and takes effect at once.
	m.StepUp = nil
	c.do("admin", "PUT", base+"/settings", `{"allowChanges":false}`, 200)
	c.do("admin", "POST", base+"/change", `{"action":"mkdir","path":"/srv/new"}`, 403)

	var n int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'files.%'`).Scan(&n)
	if n != 8 { // two settings changes, four changes, the 409 conflict and the old agent; 403s never reach the backend
		t.Errorf("audit entries %d", n)
	}
	var outcome string
	_ = db.QueryRow(ctx, `SELECT outcome FROM audit WHERE action='files.mkdir' ORDER BY id DESC LIMIT 1`).Scan(&outcome)
	if outcome != "failed" {
		t.Errorf("failed change recorded as %q", outcome)
	}
}

// memSFTP is an SFTP session on an in-memory file system.
func memSFTP(t *testing.T) *sftpBackend {
	t.Helper()
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	server := sftp.NewRequestServer(struct {
		io.Reader
		io.WriteCloser
	}{sr, sw}, sftp.InMemHandler())
	go server.Serve()
	client, err := sftp.NewClientPipe(cr, cw)
	if err != nil {
		t.Fatal(err)
	}
	// Closing waits for in-flight replies, so it must not block the test.
	t.Cleanup(func() { go func() { cr.Close(); sr.Close(); client.Close() }() })
	return &sftpBackend{c: client}
}

func staged(t *testing.T, content string) string {
	t.Helper()
	f := t.TempDir() + "/upload"
	if err := os.WriteFile(f, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func status(t *testing.T, err error) int {
	t.Helper()
	h, ok := err.(*hostinfo.Error)
	if !ok {
		t.Fatalf("not a host error: %v", err)
	}
	return h.Status
}

func TestSFTPChanges(t *testing.T) {
	ctx := context.Background()
	s := memSFTP(t)
	if _, err := s.change(ctx, "mkdir", "/srv", hostinfo.Change{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.change(ctx, "mkdir", "/srv", hostinfo.Change{}, ""); status(t, err) != 409 {
		t.Fatal("mkdir over a folder")
	}
	e, err := s.change(ctx, "write", "/srv/app.env", hostinfo.Change{Create: true}, staged(t, "A=1\n"))
	if err != nil || e.Name != "app.env" || e.Size != 4 {
		t.Fatalf("create %+v %v", e, err)
	}
	if _, err = s.change(ctx, "write", "/srv/app.env", hostinfo.Change{Create: true}, staged(t, "x")); status(t, err) != 409 {
		t.Fatal("create over a file")
	}
	f, err := s.read("/srv/app.env")
	if err != nil || string(f.Content) != "A=1\n" {
		t.Fatalf("read %+v %v", f, err)
	}
	if _, err = s.change(ctx, "write", "/srv/app.env", hostinfo.Change{Expect: strings.Repeat("0", 64)}, staged(t, "A=2\n")); status(t, err) != 409 {
		t.Fatal("stale edit saved")
	}
	if _, err = s.change(ctx, "write", "/srv/app.env", hostinfo.Change{Expect: f.SHA256}, staged(t, "A=2\n")); err != nil {
		t.Fatal(err)
	}
	if f, _ = s.read("/srv/app.env"); string(f.Content) != "A=2\n" {
		t.Fatalf("edit not saved: %q", f.Content)
	}
	if _, err = s.change(ctx, "write", "/srv/sub/x", hostinfo.Change{}, staged(t, "x")); err == nil {
		t.Fatal("wrote into a missing folder")
	}
	if _, err = s.change(ctx, "rename", "/srv", hostinfo.Change{Target: "/srv/in"}, ""); status(t, err) != 400 {
		t.Fatal("moved a folder into itself")
	}
	if _, err = s.change(ctx, "write", "/b.txt", hostinfo.Change{}, staged(t, "b")); err != nil {
		t.Fatal(err)
	}
	if _, err = s.change(ctx, "rename", "/b.txt", hostinfo.Change{Target: "/srv/app.env"}, ""); status(t, err) != 409 {
		t.Fatal("rename over a file")
	}
	if e, err = s.change(ctx, "rename", "/b.txt", hostinfo.Change{Target: "/srv/b.txt"}, ""); err != nil || e.Name != "b.txt" {
		t.Fatalf("rename %+v %v", e, err)
	}
	l, err := s.list("/srv")
	if err != nil || len(l.Entries) != 2 || l.Entries[0].Name != "app.env" || l.Entries[1].Name != "b.txt" {
		t.Fatalf("list %+v %v", l, err)
	}
	if _, err = s.change(ctx, "delete", "/srv", hostinfo.Change{}, ""); status(t, err) != 409 {
		t.Fatalf("deleted a folder that is not empty: %v", err)
	}
	if _, err = s.change(ctx, "delete", "/", hostinfo.Change{Recursive: true}, ""); status(t, err) != 400 {
		t.Fatal("deleted the root")
	}
	if _, err = s.change(ctx, "delete", "/srv", hostinfo.Change{Recursive: true}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.list("/srv"); status(t, err) != 404 {
		t.Fatalf("folder still there: %v", err)
	}
}

type fakeResources struct {
	values map[string]any
	used   []credentials.Use
}

func (f *fakeResources) Resource(_ context.Context, use credentials.Use, kinds ...string) (credentials.Resource, error) {
	f.used = append(f.used, use)
	return credentials.Resource{ID: use.Credential, Name: "deploy", Type: "ssh", Values: f.values, AdminSaved: true}, nil
}
func (f *fakeResources) Connect(context.Context, credentials.Use, credentials.Resource) (string, string, error) {
	return "", "", nil
}

// TestSSHServers: adding, listing and removing SSH Servers, and their Files
// routes over SFTP as the Credential's login.
func TestSSHServers(t *testing.T) {
	ctx, db := database(t)
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS connection_resources(id uuid PRIMARY KEY, workspace_id uuid NOT NULL, name text NOT NULL, type text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	ws, ssh, s3 := platform.ID(), platform.ID(), platform.ID()
	for id, kind := range map[string]string{ssh: "ssh", s3: "s3"} {
		if _, err := db.Exec(ctx, `INSERT INTO connection_resources(id,workspace_id,name,type) VALUES($1,$2,$3,$4)`, id, ws, kind+"-cred", kind); err != nil {
			t.Fatal(err)
		}
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m, err := New(ctx, db, &environments.Module{DB: db, Vault: vault})
	if err != nil {
		t.Fatal(err)
	}
	res := &fakeResources{values: map[string]any{"user": "deploy", "password": "pw", "hostKeys": "SHA256:x", "allowedHosts": "web-02.example.org"}}
	m.Resources = res
	mem := memSFTP(t)
	old := dialServer
	var dialled string
	dialServer = func(_ context.Context, l *sshdial.Login, host string, port int) (*sftpBackend, error) {
		dialled = l.User + "@" + host
		if err := l.Allows(host, port); err != nil {
			return nil, err
		}
		return &sftpBackend{c: mem.c, done: func() {}}, nil
	}
	t.Cleanup(func() { dialServer = old })
	mux := http.NewServeMux()
	m.Register(mux)
	c := caller{t, ctx, mux}

	input := func(over string) string {
		v := map[string]any{"name": "web-02", "host": "web-02.example.org", "workspace": ws, "credential": ssh}
		if over != "" {
			_ = json.Unmarshal([]byte("{"+over[1:]+"}"), &v)
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	c.do("operator", "POST", "/api/ssh-servers", input(""), 403)
	c.do("admin", "POST", "/api/ssh-servers", `{"name":"x","host":"h","workspace":"`+ws+`","credential":"`+s3+`"}`, 400)
	c.do("admin", "POST", "/api/ssh-servers", input(`,"host":"web-02:2222"`), 400)
	c.do("admin", "POST", "/api/ssh-servers", input(`,"port":70000`), 400)
	var server SSHServer
	_ = json.Unmarshal(c.do("admin", "POST", "/api/ssh-servers", input(""), 201), &server)
	if server.Port != 22 || server.StartPath != "/" || server.CredentialName != "ssh-cred" || server.CreatedBy != "admin-user" {
		t.Fatalf("server %+v", server)
	}
	c.do("admin", "POST", "/api/ssh-servers", input(""), 409)
	var list []SSHServer
	_ = json.Unmarshal(c.do("admin", "GET", "/api/ssh-servers", "", 200), &list)
	if len(list) != 1 {
		t.Fatalf("list %+v", list)
	}
	_ = json.Unmarshal(c.do("admin", "PUT", "/api/ssh-servers/"+server.ID, input(`,"port":2222,"startPath":"/srv/app/"`), 200), &server)
	if server.Port != 2222 || server.StartPath != "/srv/app" {
		t.Fatalf("updated %+v", server)
	}

	files := "/api/ssh-servers/" + server.ID + "/files"
	c.do("admin", "POST", files+"/change", `{"action":"mkdir","path":"/srv"}`, 200)
	c.do("admin", "PUT", files+"/content?path=/srv/app.env&create=1", "A=1\n", 200)
	if dialled != "deploy@web-02.example.org" || len(res.used) == 0 || res.used[0].Workspace != ws || res.used[0].Credential != ssh {
		t.Fatalf("dialled %q with %+v", dialled, res.used)
	}
	var l hostinfo.Listing
	_ = json.Unmarshal(c.do("admin", "GET", files+"?path=/srv", "", 200), &l)
	if len(l.Entries) != 1 || l.Entries[0].Name != "app.env" {
		t.Fatalf("listing %+v", l)
	}
	var f hostinfo.File
	_ = json.Unmarshal(c.do("admin", "GET", files+"/content?path=/srv/app.env", "", 200), &f)
	if string(f.Content) != "A=1\n" || f.SHA256 == "" {
		t.Fatalf("file %+v", f)
	}
	r := httptest.NewRequest("GET", files+"/download?path=/srv/app.env", nil)
	r = r.WithContext(platform.WithUser(ctx, platform.User{ID: platform.ID(), Username: "admin-user", Role: "admin"}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "A=1\n" || !strings.Contains(w.Header().Get("Content-Disposition"), `filename="app.env"`) {
		t.Fatalf("download %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	c.do("admin", "GET", files+"/content?path=/srv/missing", "", 404)

	// The Credential's allowed hosts still apply.
	c.do("admin", "PUT", "/api/ssh-servers/"+server.ID, input(`,"host":"other.example.org"`), 200)
	c.do("admin", "GET", files+"?path=/", "", 502)

	c.do("admin", "DELETE", "/api/ssh-servers/"+server.ID, "", 200)
	c.do("admin", "GET", "/api/ssh-servers/"+server.ID, "", 404)
	var n int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('files.mkdir','files.upload','files.download','files.ssh-server.create','files.ssh-server.update','files.ssh-server.delete')`).Scan(&n)
	if n != 9 { // create, two updates, delete, mkdir, upload, and three downloads (one failed)
		t.Errorf("audit entries %d", n)
	}
}
