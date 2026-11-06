package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
)

// mailbox is an SMTP server that keeps what it receives.
type mailbox struct {
	mu   sync.Mutex
	mail []string
}

type mailboxSession struct {
	b    *mailbox
	rcpt []string
}

func (s *mailboxSession) AuthMechanisms() []string { return []string{"PLAIN"} }
func (s *mailboxSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, pass string) error {
		if user != "mailer" || pass != "smtp-pass-word" {
			return errors.New("invalid credentials")
		}
		return nil
	}), nil
}
func (s *mailboxSession) Mail(string, *smtp.MailOptions) error { return nil }
func (s *mailboxSession) Rcpt(to string, _ *smtp.RcptOptions) error {
	s.rcpt = append(s.rcpt, to)
	return nil
}
func (s *mailboxSession) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	s.b.mu.Lock()
	s.b.mail = append(s.b.mail, strings.Join(s.rcpt, ",")+"\n"+string(b))
	s.b.mu.Unlock()
	return err
}
func (s *mailboxSession) Reset()        { s.rcpt = nil }
func (s *mailboxSession) Logout() error { return nil }

// TestIntegrationNodes runs a graph Flow with the Database and Send Email
// nodes through the whole server: Connection Resources picked in their
// slots, opened as the run's user, one credential.use audit entry per node
// run, flow.node entries for changes only, and no secret in the run's
// records. Object Storage is covered by the flows package's tests.
func TestIntegrationNodes(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "integrations", 61)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "vic", "password": "vic-password", "role": "viewer"}, 201)

	// An SMTP server that wants a password.
	box := &mailbox{}
	s := smtp.NewServer(smtp.BackendFunc(func(*smtp.Conn) (smtp.Session, error) { return &mailboxSession{b: box}, nil }))
	s.Domain, s.AllowInsecureAuth, s.ErrorLog = "localhost", true, log.New(io.Discard, "", 0)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	defer s.Close()
	smtpHost, port, _ := net.SplitHostPort(l.Addr().String())
	smtpPort, _ := strconv.Atoi(port)

	// The resources: this test's PostgreSQL server, and the SMTP server.
	pg, _ := url.Parse(raw)
	pgPort, _ := strconv.Atoi(cmpOr(pg.Port(), "5432"))
	pgPassword, _ := pg.User.Password()
	dbID := idOf(call(admin, "POST", "/api/connection-resources", map[string]any{"name": "warehouse", "type": "postgresql", "value": map[string]any{
		"host": pg.Hostname(), "port": pgPort, "user": pg.User.Username(), "password": cmpOr(pgPassword, "pg-unused-pass"), "dbname": strings.TrimPrefix(pg.Path, "/"),
		"sslmode": "disable"}}, 200))
	mailID := idOf(call(admin, "POST", "/api/connection-resources", map[string]any{"name": "mailer", "type": "smtp", "value": map[string]any{
		"host": smtpHost, "port": smtpPort, "user": "mailer", "password": "smtp-pass-word", "from": "Flows <flows@example.com>"}}, 200))

	// Node slots pick Connection Resources of their types.
	var list struct{ Credentials []struct{ ID, Type string } }
	json.Unmarshal(call(admin, "GET", "/api/credentials?types=postgresql,mysql,mssql", nil, 200), &list)
	if len(list.Credentials) != 1 || list.Credentials[0].ID != dbID {
		t.Fatalf("database picker: %+v", list)
	}

	// Opening a resource needs use access, in the run's workspace.
	var rootID, vicID, workspace string
	db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='root'`).Scan(&rootID)
	db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='vic'`).Scan(&vicID)
	db.QueryRow(ctx, `SELECT workspace_id::text FROM connection_resources WHERE id::text=$1`, dbID).Scan(&workspace)
	res := core.app.Flows.Resources
	use := credentials.Use{Workspace: workspace, UserID: vicID, Job: platform.ID(), Flow: "probe", Node: "n", Credential: dbID}
	if _, err := res.Resource(ctx, use, "postgresql"); err == nil {
		t.Fatal("a viewer opened a database resource")
	}
	use.UserID = rootID
	if _, err := res.Resource(ctx, use, "smtp"); err == nil {
		t.Fatal("a postgresql resource opened as smtp")
	}
	use.Workspace = platform.ID()
	if _, err := res.Resource(ctx, use, "postgresql"); err == nil {
		t.Fatal("a resource opened from another workspace")
	}

	table := "integ_" + strings.ReplaceAll(platform.ID(), "-", "")[:12]
	defer db.Exec(context.Background(), "DROP TABLE IF EXISTS public."+table)
	node := func(id, name, typ string, params map[string]any, cred string) map[string]any {
		n := map[string]any{"id": id, "name": name, "type": typ, "position": []float64{0, 0}, "parameters": params}
		if cred != "" {
			n["credentials"] = map[string]string{"credential": cred}
		}
		return n
	}
	edge := func(from, to string) map[string]any {
		return map[string]any{"id": from + "-" + to, "source": from, "target": to}
	}
	flow := idOf(call(admin, "POST", "/api/flows", map[string]any{"name": "integrations", "kind": "graph", "graph": map[string]any{
		"nodes": []any{
			node("start", "Start", "trigger.manual", nil, ""),
			node("create", "Create", "core.database", map[string]any{"query": "CREATE TABLE public." + table + " (id integer PRIMARY KEY, name text)"}, dbID),
			node("insert", "Insert", "core.database", map[string]any{"operation": "insert", "schema": "public", "table": table, "dataMode": "mapping",
				"mapping": []any{map[string]any{"name": "id", "value": "{{ 7 }}"}, map[string]any{"name": "name", "value": "web1"}}}, dbID),
			node("select", "Select", "core.database", map[string]any{"operation": "select", "schema": "public", "table": table,
				"where": []any{map[string]any{"column": "id", "value": "{{ 7 }}"}}}, dbID),
			node("mail", "Mail", "core.sendEmail", map[string]any{"to": "ops@example.com", "subject": "Row {{ $json.name }}", "text": "id {{ $json.id }}"}, mailID),
		},
		"edges": []any{edge("start", "create"), edge("create", "insert"), edge("insert", "select"), edge("select", "mail")},
	}}, 200))
	var f struct{ Version int }
	json.Unmarshal(call(admin, "GET", "/api/flows/"+flow, nil, 200), &f)
	job := idOf(call(admin, "POST", "/api/flows/"+flow+"/run", map[string]any{"version": f.Version, "input": map[string]any{}}, 202))
	var run struct {
		State string
		Nodes []struct{ Path, State, Error string }
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		req, _ := http.NewRequestWithContext(ctx, "GET", core.srv.URL+"/api/flow-runs/"+job, nil)
		if res, err := admin.Do(req); err == nil {
			json.NewDecoder(res.Body).Decode(&run)
			res.Body.Close()
		}
		if run.State == "succeeded" || run.State == "failed" {
			break
		}
	}
	if run.State != "succeeded" {
		t.Fatalf("run %s: %+v", run.State, run.Nodes)
	}
	box.mu.Lock()
	if len(box.mail) != 1 || !strings.HasPrefix(box.mail[0], "ops@example.com\n") || !strings.Contains(box.mail[0], "Subject: Row web1") || !strings.Contains(box.mail[0], "id 7") {
		t.Fatalf("mail: %q", box.mail)
	}
	box.mu.Unlock()

	audited := func(action, resource string) int {
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action=$1 AND resource=$2`, action, resource).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// One credential.use per node run (plus the refused openings above),
	// and flow.node entries for the changes only.
	var uses int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='credential.use' AND resource=$1 AND outcome='success'`, dbID).Scan(&uses)
	if uses != 3 || audited("credential.use", mailID) != 1 {
		t.Fatalf("credential.use: %d for the database, %d for the mailer", uses, audited("credential.use", mailID))
	}
	if audited("flow.node.database.executeQuery", dbID) != 1 || audited("flow.node.database.insert", dbID) != 1 ||
		audited("flow.node.database.select", dbID) != 0 || audited("flow.node.email.send", mailID) != 1 {
		t.Fatal("flow.node audit entries are not one per change")
	}
	// No secret reaches the run's records.
	var j struct{ Output string }
	json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
	nodes := string(call(admin, "GET", "/api/flow-runs/"+job+"/nodes/mail", nil, 200)) + string(call(admin, "GET", "/api/flow-runs/"+job, nil, 200))
	if strings.Contains(j.Output+nodes, "smtp-pass-word") || (pgPassword != "" && strings.Contains(j.Output+nodes, pgPassword)) {
		t.Fatal("a secret reached the run's records")
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
