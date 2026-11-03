package stepca

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/addons"
	"wemanageit/internal/platform"
	ca "wemanageit/internal/stepca"
	"wemanageit/internal/stepca/stepcatest"
)

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "stepca_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS iam_groups(id uuid PRIMARY KEY,name text NOT NULL,everyone boolean NOT NULL DEFAULT false);
CREATE TABLE IF NOT EXISTS iam_group_members(group_id uuid NOT NULL REFERENCES iam_groups(id) ON DELETE CASCADE,user_id uuid NOT NULL,PRIMARY KEY(group_id,user_id));`); err != nil {
		t.Fatal(err)
	}
	return db
}

// files is the add-on's container: the fake step-ca's authorities, and
// ca.json registering the provisioners it is given.
type files struct {
	srv       *stepcatest.Server
	config    []byte
	restarted int
}

func (f *files) ServiceContainer(context.Context, string, string, string) (string, error) {
	return "c0ffee", nil
}

func (f *files) ReadFile(_ context.Context, _, _ string, name string) ([]byte, error) {
	switch name {
	case ca.RootPath:
		return []byte(f.srv.RootPEM()), nil
	case ca.IntermediatePath:
		return []byte(f.srv.IntermediatePEM()), nil
	case ca.SSHUserCAPath:
		return ssh.MarshalAuthorizedKey(f.srv.UserCA.PublicKey()), nil
	case ca.SSHHostCAPath:
		return ssh.MarshalAuthorizedKey(f.srv.HostCA.PublicKey()), nil
	}
	return nil, errors.New("no such file")
}

func (f *files) WriteFile(_ context.Context, _, _ string, name string, data []byte, uid, _ int, mode int64) error {
	if name != ca.ConfigPath || uid != stepUID || mode != 0o600 {
		return fmt.Errorf("unexpected write %s %d %o", name, uid, mode)
	}
	var cfg struct {
		Authority struct {
			Provisioners []struct {
				Name string `json:"name"`
				Key  struct {
					X string `json:"x"`
				} `json:"key"`
			} `json:"provisioners"`
		} `json:"authority"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	for _, p := range cfg.Authority.Provisioners {
		x, err := base64.RawURLEncoding.DecodeString(p.Key.X)
		if err != nil {
			return err
		}
		f.srv.Add(p.Name, ed25519.PublicKey(x))
	}
	f.config = data
	return nil
}

func (f *files) Restart(context.Context, string, string) error { f.restarted++; return nil }

const envID = "6f1b8a52-6d5c-4a8e-9a77-2a7d0cdbd001"

func fixture(t *testing.T) (*Module, *stepcatest.Server, *files) {
	t.Helper()
	db := testDB(t)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	m, err := New(context.Background(), db, vault)
	if err != nil {
		t.Fatal(err)
	}
	srv := stepcatest.New(nil)
	t.Cleanup(srv.Close)
	f := &files{srv: srv}
	host, port, _ := net.SplitHostPort(srv.Address())
	m.Files, m.Retry, m.Instance = f, 10*time.Millisecond, "test"
	m.Deployments = func(context.Context, string) ([]addons.Deployment, error) {
		return []addons.Deployment{{ID: "inst-1", EnvironmentID: envID, Environment: "core-host", Project: "wmi-step-ca", Status: "running", Endpoint: "agent://" + envID,
			Values: map[string]string{"ADDRESS": host, "PORT": port, "PASSWORD": "correct-horse-battery-staple"}}}, nil
	}
	m.StepUp = func(http.ResponseWriter, *http.Request) bool { return true }
	if _, err = db.Exec(context.Background(), `INSERT INTO environments(id,name,endpoint,tags) VALUES($1,'web',$2,'{web}')`, envID, "agent://"+envID); err != nil {
		t.Fatal(err)
	}
	return m, srv, f
}

func TestInitialiseIssueAndRevoke(t *testing.T) {
	m, srv, f := fixture(t)
	ctx := context.Background()
	st, err := m.Status(ctx)
	if err != nil || st.State != "not-initialised" || len(st.Installations) != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	if m.Issuing(ctx) {
		t.Fatal("issuing before initialisation")
	}
	kit, warning, err := m.Initialise(ctx, "", "tester")
	if err != nil || warning != "" || kit == nil {
		t.Fatal(kit, warning, err)
	}
	if kit.Password != "correct-horse-battery-staple" || kit.RootFingerprint != ca.Fingerprint(srv.Root) || f.restarted != 1 {
		t.Fatalf("recovery kit %+v, restarts %d", kit, f.restarted)
	}
	if bytes.Contains(f.config, []byte("wmi-bootstrap")) || !bytes.Contains(f.config, []byte(`"step-ca"`)) {
		t.Fatal("ca.json keeps the bootstrap provisioner or misses the authority's name")
	}
	// Sealed: the provisioner keys are not stored in the clear.
	var sealed string
	m.DB.QueryRow(ctx, `SELECT agents_key FROM stepca_state`).Scan(&sealed)
	if _, err = base64.StdEncoding.DecodeString(sealed); err == nil && len(sealed) == 88 {
		t.Fatal("provisioner key stored unsealed")
	}
	// Again for the same installation: same provisioners, no kit.
	if kit, _, err = m.Initialise(ctx, "inst-1", "tester"); err != nil || kit != nil {
		t.Fatal("re-initialise", kit, err)
	}
	if st, _ = m.Status(ctx); st.State != "ready" || st.Root == nil || st.Root.Fingerprint != ca.Fingerprint(srv.Root) {
		t.Fatalf("status %+v", st)
	}
	for _, bad := range []Settings{{AgentLifetimeDays: 7, Access: "direct"}, {AgentLifetimeDays: 30, Access: "elsewhere"}, {AgentLifetimeDays: 30, Access: "direct", Address: "a/b"}} {
		if m.Configure(ctx, bad, "tester") == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if err = m.Configure(ctx, Settings{UseAgents: true, UseSSH: true, AgentLifetimeDays: 21, Access: "direct"}, "tester"); err != nil {
		t.Fatal(err)
	}
	if f.restarted != 3 || !bytes.Contains(f.config, []byte(`"defaultTLSCertDuration": "504h0m0s"`)) {
		t.Fatal("lifetime change did not rewrite ca.json", f.restarted)
	}
	if !m.Issuing(ctx) {
		t.Fatal("not issuing after Use For Agents")
	}

	_, key, _ := ed25519.GenerateKey(rand.Reader)
	csr, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	leaf, inter, err := m.Issue(ctx, envID, csr)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(srv.Root)
	pool := x509.NewCertPool()
	for _, c := range inter {
		pool.AddCert(c)
	}
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatal(err)
	}
	if leaf.Subject.CommonName != envID || len(leaf.URIs) != 1 || leaf.URIs[0].String() != "urn:wemanageit:test:agent:"+envID {
		t.Fatalf("subject %s URIs %v", leaf.Subject.CommonName, leaf.URIs)
	}

	// Revocations are queued and reported on the next round.
	serial := leaf.SerialNumber.String()
	m.Revoked(ctx, []string{serial})
	m.Tick(ctx)
	if _, ok := srv.Revoked[serial]; !ok {
		t.Fatal("revocation not reported")
	}
	var reported bool
	m.DB.QueryRow(ctx, `SELECT reported_at IS NOT NULL FROM stepca_revocations WHERE serial=$1`, serial).Scan(&reported)
	if !reported {
		t.Fatal("revocation not marked reported")
	}

	// Down: retried, then the error is one agents treat as unavailable.
	srv.SetDown(true)
	if _, _, err = m.Issue(ctx, envID, csr); err == nil || !ca.Unavailable(err) {
		t.Fatal("issued while down", err)
	}
	m.Tick(ctx)
	if st, _ = m.Status(ctx); st.State != "unreachable" {
		t.Fatalf("status while down %+v", st.State)
	}
	srv.SetDown(false)
}

// sshd is an in-process SSH server that trusts the fake's user authority,
// presents a host certificate (or only its key) and greets the login.
type sshd struct {
	ln      net.Listener
	hostKey ssh.Signer
	config  *ssh.ServerConfig
	mu      sync.Mutex
	certID  string
}

func newSSHD(t *testing.T, srv *stepcatest.Server, certified bool, logins ...string) *sshd {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, _ := ssh.NewSignerFromKey(priv)
	d := &sshd{hostKey: hostKey}
	checker := &ssh.CertChecker{
		IsUserAuthority:          func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), srv.UserCA.PublicKey().Marshal()) },
		SupportedCriticalOptions: []string{"source-address"},
	}
	d.config = &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		cert, ok := key.(*ssh.Certificate)
		if !ok {
			return nil, errors.New("certificates only")
		}
		allowed := false
		for _, l := range logins {
			allowed = allowed || l == c.User()
		}
		if !allowed {
			return nil, errors.New("no principals file")
		}
		d.mu.Lock()
		d.certID = cert.KeyId
		d.mu.Unlock()
		return checker.Authenticate(c, key)
	}}
	if certified {
		cert := &ssh.Certificate{Key: hostKey.PublicKey(), CertType: ssh.HostCert, ValidPrincipals: []string{"web"}, ValidAfter: 0, ValidBefore: ssh.CertTimeInfinity}
		if err := cert.SignCert(rand.Reader, srv.HostCA); err != nil {
			t.Fatal(err)
		}
		signer, _ := ssh.NewCertSigner(cert, hostKey)
		d.config.AddHostKey(signer)
	} else {
		d.config.AddHostKey(hostKey)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d.ln = ln
	t.Cleanup(func() { ln.Close() })
	go d.serve()
	return d
}

func (d *sshd) serve() {
	for {
		c, err := d.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			conn, chans, reqs, err := ssh.NewServerConn(c, d.config)
			if err != nil {
				c.Close()
				return
			}
			go ssh.DiscardRequests(reqs)
			for nc := range chans {
				ch, requests, _ := nc.Accept()
				go func() {
					for req := range requests {
						switch req.Type {
						case "pty-req", "window-change":
							req.Reply(true, nil)
						case "shell":
							req.Reply(true, nil)
							io.WriteString(ch, "hello "+conn.User()+"\r\n")
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
							ch.Close()
						default:
							req.Reply(false, nil)
						}
					}
				}()
			}
		}()
	}
}

func (d *sshd) port() int { return d.ln.Addr().(*net.TCPAddr).Port }

func ready(t *testing.T, m *Module, d *sshd) {
	t.Helper()
	_, err := m.DB.Exec(context.Background(), `INSERT INTO ssh_hosts(environment_id,state,host_key,port,principals) VALUES($1,'ready',$2,$3,'{web}')
 ON CONFLICT (environment_id) DO UPDATE SET state='ready',host_key=$2,port=$3`, envID, authorized(d.hostKey.PublicKey()), d.port())
	if err != nil {
		t.Fatal(err)
	}
}

func call(t *testing.T, m *Module, method, path string, in any, role string, want int) []byte {
	t.Helper()
	mux := http.NewServeMux()
	m.Register(mux)
	b, _ := json.Marshal(in)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "6f1b8a52-6d5c-4a8e-9a77-2a7d0cdbd0ff", Username: "tester", Role: role}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}

func TestSSHLogin(t *testing.T) {
	m, srv, _ := fixture(t)
	ctx := context.Background()
	if _, _, err := m.Initialise(ctx, "", "tester"); err != nil {
		t.Fatal(err)
	}
	if err := m.Configure(ctx, Settings{UseSSH: true, AgentLifetimeDays: 30, Access: "direct"}, "tester"); err != nil {
		t.Fatal(err)
	}
	m.Tunnel = func(ctx context.Context, agent string, port int) (net.Conn, error) {
		if agent != envID {
			return nil, errors.New("wrong agent")
		}
		return net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	}
	admin := platform.User{ID: "6f1b8a52-6d5c-4a8e-9a77-2a7d0cdbd0ff", Username: "tester", Role: "admin"}
	operator := platform.User{ID: "6f1b8a52-6d5c-4a8e-9a77-2a7d0cdbd0fe", Username: "ops", Role: "operator"}

	// Rules: only administrators manage them; bad logins are refused.
	call(t, m, "POST", "/api/ssh-logins", Rule{SubjectKind: "role", Subject: "admin", Logins: []string{"deploy"}}, "operator", 403)
	call(t, m, "POST", "/api/ssh-logins", Rule{SubjectKind: "role", Subject: "admin", Logins: []string{"../x"}}, "admin", 400)
	call(t, m, "POST", "/api/ssh-logins", Rule{SubjectKind: "role", Subject: "admin", Logins: []string{"deploy"}, ServerTags: []string{"web"}}, "admin", 200)
	var rule Rule
	json.Unmarshal(call(t, m, "POST", "/api/ssh-logins", Rule{SubjectKind: "role", Subject: "admin", Logins: []string{"root"}, StepUp: true}, "admin", 200), &rule)
	call(t, m, "POST", "/api/ssh-logins", Rule{SubjectKind: "role", Subject: "admin", Logins: []string{"deploy"}, ServerTags: []string{"db"}}, "admin", 200)

	allowed, err := m.LoginsFor(ctx, admin, envID)
	if err != nil || len(allowed) != 2 || allowed[0].Login != "deploy" || allowed[1].Login != "root" || !allowed[1].StepUp {
		t.Fatalf("logins %+v %v", allowed, err)
	}
	if mine, _ := m.LoginsFor(ctx, operator, envID); len(mine) != 0 {
		t.Fatalf("operator logins %+v", mine)
	}
	if logins, _ := m.hostLogins(ctx, envID); strings.Join(logins, ",") != "deploy,root" {
		t.Fatalf("host logins %v", logins)
	}

	if _, err = m.Open(ctx, admin, envID, envID, "deploy", "s1", 80, 24); err == nil {
		t.Fatal("SSH Login before the Server was set up")
	}
	d := newSSHD(t, srv, true, "deploy", "root")
	ready(t, m, d)

	read := func(s io.Reader) string {
		b, _ := io.ReadAll(s)
		return string(b)
	}
	s, err := m.Open(ctx, admin, envID, envID, "deploy", "s1", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if out := read(s); !strings.Contains(out, "hello deploy") {
		t.Fatalf("output %q", out)
	}
	if s.ExitCode() != 0 {
		t.Fatal("exit code", s.ExitCode())
	}
	s.Close()
	d.mu.Lock()
	if d.certID != "wmi:tester:s1" {
		t.Fatalf("certificate key ID %q", d.certID)
	}
	d.mu.Unlock()

	// A rule asking for step-up refuses without it.
	if !m.NeedsStepUp(ctx, admin, envID, "root") {
		t.Fatal("root rule needs step-up")
	}
	if _, err = m.Login(ctx, admin, envID, "root", "s2", false); !errors.Is(err, ErrStepUp) {
		t.Fatal("root without step-up", err)
	}
	if _, err = m.Open(ctx, operator, envID, envID, "deploy", "s3", 80, 24); err == nil {
		t.Fatal("login without a rule")
	}

	// A host key Core did not pin, without a certificate, is refused; the
	// pinned key alone is accepted (an expired host certificate).
	other := newSSHD(t, srv, false, "deploy")
	ready(t, m, d)
	_, err = m.DB.Exec(ctx, `UPDATE ssh_hosts SET port=$2 WHERE environment_id=$1`, envID, other.port())
	if _, err = m.Open(ctx, admin, envID, envID, "deploy", "s4", 80, 24); err == nil || !strings.Contains(err.Error(), "host key") {
		t.Fatal("unknown host key accepted", err)
	}
	ready(t, m, other)
	if s, err = m.Open(ctx, admin, envID, envID, "deploy", "s5", 80, 24); err != nil {
		t.Fatal("pinned host key refused", err)
	}
	s.Close()

	// Removing a rule takes its logins away.
	call(t, m, "DELETE", "/api/ssh-logins/"+rule.ID, nil, "admin", 200)
	if logins, _ := m.hostLogins(ctx, envID); strings.Join(logins, ",") != "deploy" {
		t.Fatalf("host logins after removal %v", logins)
	}
	// Require SSH Login.
	call(t, m, "PUT", "/api/servers/"+envID+"/ssh", hostInput{RequireSSH: true}, "admin", 200)
	if !m.RequireSSH(ctx, envID) {
		t.Fatal("Require SSH Login not saved")
	}
	var mine map[string]any
	json.Unmarshal(call(t, m, "GET", "/api/ssh-logins/mine?server="+envID, nil, "viewer", 200), &mine)
	if mine["ready"] != true || mine["requireSsh"] != true {
		t.Fatalf("mine %v", mine)
	}
}
