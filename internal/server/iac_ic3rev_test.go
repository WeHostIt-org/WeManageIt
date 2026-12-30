package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac"
	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/platform"
)

// TestInfrastructureAnsibleSealsVariables (IC3 security review, from the
// reviewer's proof): an Ansible extra variable and a vault password
// changed between a check and its playbook run make the run refuse, as its
// Approval says. Fake engine, ansible-playbook and SSH signer only.
func TestInfrastructureAnsibleSealsVariables(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	const vaultPassword = "vault-Pa55-example-7781"
	const sshKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nfake-ssh-key-example-3321\n-----END OPENSSH PRIVATE KEY-----\n"
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "ops.git")
	os.MkdirAll(filepath.Join(source, "ops"), 0o700)
	gitCmd := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = source
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	gitServer := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Dir: root,
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}})
	defer gitServer.Close()
	gitCmd("init", "-b", "main")
	gitCmd("config", "user.name", "Test")
	gitCmd("config", "user.email", "test@example.com")
	os.WriteFile(filepath.Join(source, "ops", "site.yml"), []byte("- hosts: all\n  tasks:\n    - name: Install nginx\n      package: {name: nginx}\n"), 0o600)
	gitCmd("add", ".")
	gitCmd("commit", "-m", "site")
	gitCmd("clone", "--bare", source, bare)
	// A commit on another branch, as from a merge request: untrusted.
	gitCmd("checkout", "-b", "feature")
	os.WriteFile(filepath.Join(source, "ops", "site.yml"), []byte("- hosts: all\n  tasks: []\n"), 0o600)
	gitCmd("commit", "-am", "feature")
	feature := gitCmd("rev-parse", "HEAD")
	gitCmd("push", bare, "feature")

	engine := iactest.NewTLS()
	defer engine.Close()
	engine.Tool = iactest.FakeProvider
	f := newIacFixture(t)
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	id := func(b []byte) string {
		var v struct{ ID string }
		f.decode(b, &v)
		return v.ID
	}
	cert := engine.Server.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	runner := id(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": "runner", "endpoint": engine.Server.URL, "tags": []string{},
		"tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}}, 200))
	server := func(name string, tags ...string) string {
		return id(f.call(f.admin, "POST", "/api/environments", map[string]any{"name": name, "endpoint": "unix:///var/run/docker.sock", "tags": tags}, 200))
	}
	web1, web2, db1 := server("web-1", "web"), server("web 2", "web"), server("db-1", "db")
	noCert := server("web-3", "web")

	// step-ca's part: one key and certificate per run, for the hosts the
	// actor may log in to as the login.
	var signed []string
	var lifetimes []time.Duration
	f.app.IaC.RunnerSSH = func(_ context.Context, u platform.User, servers []string, login, keyID string, lifetime time.Duration) (iac.SSHAccess, error) {
		a := iac.SSHAccess{Hosts: map[string]iac.SSHHost{}, Skipped: map[string]string{}, KnownHosts: "@cert-authority web.example.com ssh-ed25519 AAAA\n"}
		if lifetime > 0 {
			signed = append(signed, u.Username+"/"+login+"/"+keyID)
			lifetimes = append(lifetimes, lifetime)
			a.PrivateKey, a.Certificate = sshKey, "ssh-ed25519-cert-v01@openssh.com AAAA fake"
		}
		for _, s := range servers {
			if s == noCert {
				a.Skipped[s] = "SSH certificates are not set up on it"
				continue
			}
			a.Hosts[s] = iac.SSHHost{Address: s[:8] + ".example.com", Port: 22}
		}
		return a, nil
	}

	gitCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: gitServer.Certificate().Raw}))
	account := id(f.call(f.admin, "POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": gitServer.URL, "username": "reader", "token": "x", "ca": gitCA}, 200))
	repo := id(f.call(f.admin, "POST", "/api/git/repositories", map[string]any{"name": "ops", "url": gitServer.URL + "/ops.git", "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	image := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "Ansible", "tool": "ansible", "version": "2.17", "image": "registry.example.com/ansible:2.17@sha256:" + strings.Repeat("b", 64)}, 201))
	projectInput := map[string]any{"name": "ops", "repositoryId": repo, "branch": "main", "path": "ops", "imageId": image}
	// A playbook project names its playbook.
	f.call(f.admin, "POST", "/api/iac/projects", projectInput, 400)
	projectInput["playbook"] = "../site.yml"
	f.call(f.admin, "POST", "/api/iac/projects", projectInput, 400)
	projectInput["playbook"] = "site.yml"
	project := id(f.call(f.admin, "POST", "/api/iac/projects", projectInput, 201))
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "fail_host", "kind": "ansible", "source": "value", "value": "nobody"}, 201)
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "default", "kind": "vault", "source": "value", "value": vaultPassword}, 201)
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "ANSIBLE_CONFIG", "kind": "env", "source": "value", "value": "/tmp/x"}, 400)
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/variables", map[string]any{"name": "ansible_user", "kind": "ansible", "source": "value", "value": "root"}, 400)

	envInput := map[string]any{"name": "production", "runnerKind": "server", "runnerId": runner, "network": "none", "approvals": 1, "safe": true}
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 400)
	envInput["serverTags"] = []string{"web"}
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 400)
	envInput["sshLogin"] = "Root!"
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 400)
	envInput["sshLogin"] = "deploy"
	envInput["servers"] = []string{db1}
	envInput["scheduleHours"] = 200
	f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 400)
	envInput["scheduleHours"] = 0
	envInput["checkLogin"] = "ansible-check"
	production := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", envInput, 201))

	type runView struct {
		ID, State, Error, Kind, ApprovalID, Tool, Limit, Tags, Trigger string
		Output                                                         string
		Untrusted                                                      bool
		Summary                                                        struct{ Change int }
		Hosts                                                          []struct {
			Host                                      string
			Ok, Changed, Failed, Unreachable, Skipped int
		}
		Tasks []struct {
			Task, Status string
			Hosts        []string
			Message      string
		}
	}
	read := func(run string) (runView, []byte) {
		var r runView
		b := f.call(f.admin, "GET", "/api/iac/runs/"+run, nil, 200)
		f.decode(b, &r)
		return r, b
	}
	wait := func(run string) (runView, []byte) {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if r, b := read(run); r.State != "queued" && r.State != "running" && r.State != "waiting" {
				return r, b
			}
		}
		t.Fatalf("run %s did not finish", run)
		return runView{}, nil
	}

	// A check: Servers tagged web or named, without the one with no SSH
	// certificate set up; grouped by tag and kind.
	c1, raw := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+production+"/plan", map[string]any{}, 202)))
	if c1.State != "planned" || c1.Tool != "ansible" || c1.Summary.Change != 3 || len(c1.Hosts) != 3 {
		t.Fatalf("check %+v %s", c1, raw)
	}
	last := engine.Containers()[len(engine.Containers())-1]
	var inv struct {
		All struct {
			Hosts map[string]struct {
				AnsibleHost string `json:"ansible_host"`
			}
			Children map[string]struct{ Hosts map[string]any }
			Vars     map[string]string
		}
	}
	if err := json.Unmarshal(last.Copied["work/.wmi-in/inventory.json"], &inv); err != nil {
		t.Fatal(err)
	}
	if len(inv.All.Hosts) != 3 || inv.All.Hosts["web_2"].AnsibleHost == "" || len(inv.All.Children["tag_web"].Hosts) != 2 || len(inv.All.Children["tag_db"].Hosts) != 1 || inv.All.Vars["ansible_user"] != "ansible-check" {
		t.Fatalf("inventory %s", last.Copied["work/.wmi-in/inventory.json"])
	}
	if _, ok := inv.All.Hosts["web-3"]; ok {
		t.Fatal("a Server without SSH certificates is in the inventory")
	}
	if string(last.Copied["work/.wmi-in/vault/default"]) != vaultPassword || !bytes.Contains(last.Copied["work/.wmi-in/extra.json"], []byte("fail_host")) {
		t.Fatal("the vault password, extra variables or callback were not copied in")
	}
	if env := iactest.Env(last.Copied); env["ANSIBLE_CONFIG"] != "/wmi/ansible.cfg" || env["WMI_MODE"] != "plan" || strings.Contains(string(last.Copied["wmi/env"]), vaultPassword) {
		t.Fatalf("environment %v", env)
	}
	// The last lines of the log may be stored just after the run's state.
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(c1.Output, "web-3") && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		c1, raw = read(c1.ID)
	}
	if !strings.Contains(c1.Output, "web-3") || strings.Contains(string(raw), "fake-ssh-key") {
		t.Fatalf("log %s", c1.Output)
	}
	if len(signed) != 1 || !strings.HasPrefix(signed[0], "inc-admin/ansible-check/iac:") {
		t.Fatalf("signed %v", signed)
	}

	// IC3 review: change the Ansible variable and the vault password after
	// the check, then approve: the apply should refuse, as the approval says.
	f.call(f.admin, "PUT", "/api/iac/variables/"+varID(f, "fail_host"), map[string]any{"name": "fail_host", "kind": "ansible", "source": "value", "value": "changed-after-check"}, 200)
	f.call(f.admin, "PUT", "/api/iac/variables/"+varID(f, "default"), map[string]any{"name": "default", "kind": "vault", "source": "value", "value": "another-vault-pass-9911"}, 200)
	c1Container := engine.Containers()[len(engine.Containers())-1].ID
	a1 := id(f.call(f.admin, "POST", "/api/iac/runs/"+c1.ID+"/apply", map[string]any{}, 202))
	w1, _ := read(a1)
	f.call(f.admin, "POST", "/api/approvals/"+w1.ApprovalID+"/approve", map[string]any{}, 200)
	r, raw2 := wait(a1)
	ap := engine.Containers()[len(engine.Containers())-1]
	if r.State == "applied" || !strings.Contains(r.Error, "changed since the plan") || ap.ID != c1Container {
		t.Fatalf("the playbook ran with variables changed after its check: %s", raw2)
	}
	// Only the vault password changed: refused too.
	c2, _ := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+production+"/plan", map[string]any{}, 202)))
	f.call(f.admin, "PUT", "/api/iac/variables/"+varID(f, "default"), map[string]any{"name": "default", "kind": "vault", "source": "value", "value": "third-vault-pass-4410"}, 200)
	a2 := id(f.call(f.admin, "POST", "/api/iac/runs/"+c2.ID+"/apply", map[string]any{}, 202))
	w2, _ := read(a2)
	f.call(f.admin, "POST", "/api/approvals/"+w2.ApprovalID+"/approve", map[string]any{}, 200)
	if r, raw := wait(a2); r.State == "applied" || !strings.Contains(r.Error, "changed since the plan") {
		t.Fatalf("the playbook ran with a vault password changed after its check: %s", raw)
	}
	_, _, _, _, _ = web1, web2, noCert, feature, lifetimes
}

func varID(f *incidentFixture, name string) string {
	var id string
	if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM iac_variables WHERE name=$1`, name).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}
