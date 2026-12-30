package flows

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/credentials"
	gitrepo "wemanageit/internal/modules/git"
)

// gitFixture is a local bare repository with two commits' worth of
// config files, and a helper to run git in a scratch clone of it.
type gitFixture struct {
	t    *testing.T
	root string
	bare string
}

func newGitFixture(t *testing.T) *gitFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	g := &gitFixture{t: t, root: root, bare: filepath.Join(root, "config.git")}
	src := filepath.Join(root, "src")
	_ = os.Mkdir(src, 0700)
	g.git(src, "init", "-q", "-b", "main")
	_ = os.MkdirAll(filepath.Join(src, "nginx"), 0700)
	_ = os.WriteFile(filepath.Join(src, "nginx", "site.conf"), []byte("server { listen 80; }\n"), 0600)
	_ = os.WriteFile(filepath.Join(src, "nginx", "tls.conf"), []byte("ssl_protocols TLSv1.3;\n"), 0600)
	_ = os.WriteFile(filepath.Join(src, "compose.yaml"), []byte("services: {}\n"), 0600)
	g.git(src, "add", ".")
	g.git(src, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "-m", "fixture")
	g.git(root, "clone", "-q", "--bare", src, g.bare)
	return g
}

func (g *gitFixture) git(dir string, args ...string) string {
	g.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(g.root, "empty"))
	b, err := cmd.CombinedOutput()
	if err != nil {
		g.t.Fatalf("git %v: %v %s", args, err, b)
	}
	return strings.TrimSpace(string(b))
}

// head is the bare repository's main.
func (g *gitFixture) head() string { return g.git(g.bare, "rev-parse", "main") }

// show is a file at main.
func (g *gitFixture) show(file string) string { return g.git(g.bare, "show", "main:"+file) }

func TestGitNodeOverSSH(t *testing.T) {
	g := newGitFixture(t)
	s := newTestSSH(t)
	f := newRemoteRig(t, s.resource(nil))
	repo := "ssh://git@" + s.addr + "/~ops/config.git"
	s.repos["~ops/config.git"] = g.bare

	// Clone or Pull: the head commit and its files.
	out := f.must("core.git", map[string]any{"operation": "clone", "repository": repo}, nil)
	j := out[0].JSON
	if j["commit"] != g.head() || j["count"] != 3 || fmt.Sprint(j["files"]) != "[map[path:compose.yaml size:13] map[path:nginx/site.conf size:22] map[path:nginx/tls.conf size:23]]" {
		t.Fatalf("clone: %v", j)
	}
	if s.users[0] != "git" || !strings.HasPrefix(s.execs[0], "git-upload-pack '~ops/config.git'") {
		t.Fatalf("logged in as the address's user and ran upload-pack: %v %v", s.users, s.execs)
	}
	folder := f.must("core.git", map[string]any{"operation": "clone", "repository": repo, "folder": "nginx"}, nil)
	if folder[0].JSON["count"] != 2 {
		t.Fatalf("folder: %v", folder[0].JSON)
	}

	// Read Files: matched files become items' files.
	read := f.must("core.git", map[string]any{"operation": "readFiles", "repository": repo, "paths": "nginx/*.conf, compose.yaml"}, nil)
	if len(read) != 3 || read[1].JSON["path"] != "nginx/site.conf" || string(f.bytes(read[1].Binary["data"])) != "server { listen 80; }\n" {
		t.Fatalf("read: %s", jsonString(jsonOf(read)))
	}
	_, err := f.run("core.git", map[string]any{"operation": "readFiles", "repository": repo, "paths": "missing.yaml"}, nil)
	wantErr(t, err, "missing.yaml is not a file")

	// Commit and Push: items' files (text or binary) and deletes as one
	// commit; the same again changes nothing.
	conf := f.put("tls.conf", "text/plain", []byte("ssl_protocols TLSv1.2 TLSv1.3;\n"))
	push := map[string]any{"operation": "commit", "repository": repo, "filePath": "{{ $json.path }}", "content": "{{ $json.text }}",
		"deletePaths": "compose.yaml", "message": "Update nginx", "authorName": "Ops Bot", "authorEmail": "ops@example.com"}
	in := []Item{{JSON: map[string]any{"path": "nginx/site.conf", "text": "server { listen 8080; }\n"}},
		{JSON: map[string]any{"path": "nginx/tls.conf"}, Binary: map[string]BinaryRef{"data": conf}}}
	before := g.head()
	res := f.must("core.git", push, in)
	if res[0].JSON["changed"] != true || res[0].JSON["commit"] != g.head() || g.head() == before {
		t.Fatalf("commit: %v", res[0].JSON)
	}
	if g.show("nginx/site.conf") != "server { listen 8080; }" || g.show("nginx/tls.conf") != "ssl_protocols TLSv1.2 TLSv1.3;" {
		t.Fatal("pushed content")
	}
	if log := g.git(g.bare, "log", "-1", "--format=%an <%ae>|%s|%P"); !strings.HasPrefix(log, "Ops Bot <ops@example.com>|Update nginx|"+before) {
		t.Fatalf("commit metadata: %s", log)
	}
	if ls := g.git(g.bare, "ls-tree", "-r", "--name-only", "main"); strings.Contains(ls, "compose.yaml") {
		t.Fatalf("deleted path still there: %s", ls)
	}
	again := f.must("core.git", push, in)
	if again[0].JSON["changed"] != false || again[0].JSON["commit"] != g.head() {
		t.Fatalf("no change: %v", again[0].JSON)
	}

	// Pushing asks for an Approval unless the SSH Credential runs
	// unattended; reading never does.
	a := newRemoteRig(t, s.resource(map[string]any{"unattended": false}))
	_, err = a.run("core.git", push, in[:1])
	wantErr(t, err, "approvals are unavailable")
	a.must("core.git", map[string]any{"operation": "clone", "repository": repo}, nil)

	// The bridge passes nothing but the configured repository: another
	// repository on the host is refused by its own path.
	_, err = f.run("core.git", map[string]any{"operation": "clone", "repository": "ssh://git@" + s.addr + "/other.git"}, nil)
	wantErr(t, err, "no such repository")
}

func TestGitNodeOverHTTPS(t *testing.T) {
	g := newGitFixture(t)
	git, _ := exec.LookPath("git")
	handler := &cgi.Handler{Path: git, Args: []string{"http-backend"}, Dir: g.root, Env: []string{"GIT_PROJECT_ROOT=" + g.root, "GIT_HTTP_EXPORT_ALL=1",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(g.root, "empty"), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.receivepack", "GIT_CONFIG_VALUE_0=true"}}
	var auths []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		if u, p, ok := r.BasicAuth(); !ok || u != "oauth2" || p != "glpat-token-1234" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	gitTestCA = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.TLS.Certificates[0].Certificate[0]}))
	defer func() { gitTestCA = "" }()
	repo := server.URL + "/config.git"
	res := &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: "gitlab-token", Type: "basic_auth",
		Values: map[string]any{"user": "oauth2", "password": "glpat-token-1234", "allowedHosts": "127.0.0.1"}}}}
	f := newRemoteRig(t, res)

	// 127.0.0.1 is private: refused until it is a private host.
	_, err := f.run("core.git", map[string]any{"operation": "clone", "repository": repo}, nil)
	wantErr(t, err, "private network address blocked")
	// So is a dbt project's repository, unless an administrator saved it.
	commit := ""
	fetch := func(private bool, token string) error {
		return f.m.ReadRepository(context.Background(), repo, "main", "oauth2", token, private, func(t *gitrepo.Tree) error { commit = t.Commit(); return nil })
	}
	wantErr(t, fetch(false, "glpat-token-1234"), "private network address blocked")
	if err := fetch(true, "glpat-token-1234"); err != nil || commit != g.head() {
		t.Fatalf("an administrator's repository: %v %s", err, commit)
	}
	if err := fetch(true, "wrong-token-98"); err == nil || strings.Contains(err.Error(), "wrong-token-98") {
		t.Fatalf("a wrong token: %v", err)
	}
	f.m.testSettings.PrivateHosts = []string{"127.0.0.1"}
	out := f.must("core.git", map[string]any{"operation": "clone", "repository": repo}, nil)
	if out[0].JSON["commit"] != g.head() || out[0].JSON["count"] != 3 {
		t.Fatalf("clone over HTTPS: %v", out[0].JSON)
	}
	read := f.must("core.git", map[string]any{"operation": "readFiles", "repository": repo, "paths": "compose.yaml", "binaryProperty": "file"}, nil)
	if string(f.bytes(read[0].Binary["file"])) != "services: {}\n" {
		t.Fatal("read over HTTPS")
	}
	// HTTPS pushes always ask for an Approval.
	_, err = f.run("core.git", map[string]any{"operation": "commit", "repository": repo, "filePath": "a.txt", "content": "x", "message": "m"}, nil)
	wantErr(t, err, "approvals are unavailable")

	// A wrong token fails without showing it; another host is refused.
	res.res["res"].Values["password"] = "wrong-token-99"
	_, err = f.run("core.git", map[string]any{"operation": "clone", "repository": repo}, nil)
	if err == nil || strings.Contains(err.Error(), "wrong-token-99") {
		t.Fatalf("wrong token: %v", err)
	}
	res.res["res"].Values["allowedHosts"] = "git.example.com"
	_, err = f.run("core.git", map[string]any{"operation": "clone", "repository": repo}, nil)
	wantErr(t, err, "may not be sent to 127.0.0.1")

	// Public repositories need no Credential, and metadata addresses are
	// always refused.
	pub := newRemoteRig(t, nil)
	_, err = pub.run("core.git", map[string]any{"operation": "clone", "repository": "https://169.254.169.254/x.git", "timeout": 20}, nil)
	wantErr(t, err, "metadata")
	_, err = pub.run("core.git", map[string]any{"operation": "commit", "repository": repo, "filePath": "a", "content": "x", "message": "m"}, nil)
	wantErr(t, err, "pushing needs a Credential")
	for _, a := range auths {
		if strings.Contains(a, "Proxy") {
			t.Fatal("the proxy's secret reached the server")
		}
	}
}

func TestGitRemotes(t *testing.T) {
	for raw, want := range map[string]string{
		"https://git.example.com/ops/config.git":      "https git.example.com:443  ",
		"https://git.example.com:8443/ops/config.git": "https git.example.com:8443  ",
		"git@git.example.com:ops/config.git":          "ssh git.example.com:22 git ops/config.git",
		"ssh://deploy@git.example.com:2222/srv/c.git": "ssh git.example.com:2222 deploy /srv/c.git",
		"ssh://git.example.com/~ops/c.git":            "ssh git.example.com:22  ~ops/c.git",
		"git.example.com:c.git":                       "ssh git.example.com:22  c.git",
	} {
		r, err := parseGitRemote(raw)
		kind := "https"
		if r.ssh {
			kind = "ssh"
		}
		if err != nil || fmt.Sprintf("%s %s %s %s", kind, r.address(), r.user, r.path) != want {
			t.Errorf("%s: %s %s %s %s %v", raw, kind, r.address(), r.user, r.path, err)
		}
	}
	for _, bad := range []string{"http://git.example.com/x.git", "https://u:p@git.example.com/x.git", "file:///srv/x.git", "/srv/x.git",
		"ext::sh -c x", "https://git.example.com/a/../b", "-oProxyCommand=x:y", "ssh://u:pw@h/x", "https://h/x?y=1"} {
		if _, err := parseGitRemote(bad); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	if p := checkProblems("core.git", map[string]any{"repository": "git@h:x.git"}); !strings.Contains(p, "SSH Credential") {
		t.Fatalf("SSH without a Credential: %s", p)
	}
	if p := checkProblems("core.git", map[string]any{"operation": "commit", "repository": "https://h/x.git"}); !strings.Contains(p, "message") || !strings.Contains(p, "file path") {
		t.Fatalf("commit checks: %s", p)
	}
}
