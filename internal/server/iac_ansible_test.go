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

// TestInfrastructureAnsible covers phase IC3 (docs/IAC.md#ansible) with a
// fake Docker engine, a fake ansible-playbook and a fake SSH certificate
// signer: the inventory comes from Servers by tag and name, grouped, with
// Servers the run may not reach left out; a check runs in check
// mode with its results per host and task, masked; running the playbook
// goes through Approvals and runs on the checked hosts only; an untrusted
// commit only has its syntax checked, without hosts or SSH; and a schedule
// plans as the person who set it, pausing when they lose the right.
// Nothing here reaches a real engine, host or step-ca.
func TestInfrastructureAnsible(t *testing.T) {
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
		Output, HostAccess                                             string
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
	checkEnv := iactest.Env(last.Copied)
	if string(last.Copied["work/.wmi-in/vault/default"]) != vaultPassword || !bytes.Contains(last.Copied["work/.wmi-in/extra.json"], []byte("fail_host")) ||
		len(last.Copied["wmi/callbacks/"+checkEnv["ANSIBLE_CALLBACKS_ENABLED"]+".py"]) == 0 || len(last.Copied["wmi/callbacks/"+checkEnv["ANSIBLE_STDOUT_CALLBACK"]+".py"]) == 0 {
		t.Fatal("the vault password, extra variables or callbacks were not copied in")
	}
	if checkEnv["ANSIBLE_CONFIG"] != "/wmi/ansible.cfg" || checkEnv["WMI_MODE"] != "plan" || checkEnv["WMI_DIFF"] != "" || strings.Contains(string(last.Copied["wmi/env"]), vaultPassword) {
		t.Fatalf("environment %v", checkEnv)
	}
	// The repository cannot change how the run connects: Core's settings
	// come as extra variables, which win.
	if !bytes.Contains(last.Copied["work/.wmi-in/connection.json"], []byte(`"ansible_user":"ansible-check"`)) ||
		!bytes.Contains(last.Copied["work/.wmi-in/connection.json"], []byte(`"ansible_connection":"ssh"`)) {
		t.Fatalf("connection %s", last.Copied["work/.wmi-in/connection.json"])
	}
	// The certificate lasts the run's time limit and a margin.
	if len(lifetimes) != 1 || lifetimes[0] < 5*time.Minute || lifetimes[0] > time.Hour {
		t.Fatalf("lifetimes %v", lifetimes)
	}
	if !strings.Contains(c1.Output, "web-3") || strings.Contains(string(raw), "fake-ssh-key") {
		t.Fatalf("log %s", c1.Output)
	}
	if len(signed) != 1 || !strings.HasPrefix(signed[0], "inc-admin/ansible-check/iac:") {
		t.Fatalf("signed %v", signed)
	}

	// Running the playbook: through its Approval, on the checked hosts.
	a1 := id(f.call(f.admin, "POST", "/api/iac/runs/"+c1.ID+"/apply", map[string]any{}, 202))
	w1, _ := read(a1)
	f.call(f.admin, "POST", "/api/approvals/"+w1.ApprovalID+"/approve", map[string]any{}, 200)
	if r, raw := wait(a1); r.State != "applied" || len(r.Hosts) != 3 {
		t.Fatalf("playbook run %+v %s", r, raw)
	}
	if ap := engine.Containers()[len(engine.Containers())-1].Copied; iactest.Env(ap)["WMI_MODE"] != "apply" || !bytes.Contains(ap["work/.wmi-in/connection.json"], []byte(`"ansible_user":"deploy"`)) {
		t.Fatalf("apply environment %v", iactest.Env(ap))
	}
	if !strings.HasPrefix(signed[len(signed)-1], "inc-admin/deploy/") {
		t.Fatalf("the playbook run signed %v", signed)
	}

	// Limits: hosts and tags are checked, and the run keeps them.
	f.call(f.admin, "POST", "/api/iac/environments/"+production+"/plan", map[string]any{"limit": "web-1;rm"}, 400)
	c2, _ := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+production+"/plan", map[string]any{"limit": "web-1, db-1", "tags": "nginx"}, 202)))
	if c2.Limit != "web-1,db-1" || c2.Tags != "nginx" || len(c2.Hosts) != 2 {
		t.Fatalf("limited check %+v", c2)
	}

	// A failing host: grouped by task, and the vault password never shown.
	var fail string
	if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM iac_variables WHERE name='fail_host'`).Scan(&fail); err != nil {
		t.Fatal(err)
	}
	f.call(f.admin, "PUT", "/api/iac/variables/"+fail, map[string]any{"name": "fail_host", "kind": "ansible", "source": "value", "value": "db-1"}, 200)
	c3, raw := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+production+"/plan", map[string]any{}, 202)))
	if c3.State != "failed" || len(c3.Tasks) == 0 || c3.Tasks[0].Status != "failed" || c3.Tasks[0].Hosts[0] != "db-1" || bytes.Contains(raw, []byte(vaultPassword)) {
		t.Fatalf("failed check %+v %s", c3, raw)
	}
	f.call(f.admin, "POST", "/api/iac/runs/"+c3.ID+"/apply", map[string]any{}, 400)

	// An untrusted commit: syntax only, no hosts, no SSH, no vault.
	before := len(signed)
	u1, raw := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+production+"/plan", map[string]any{"commit": feature}, 202)))
	last = engine.Containers()[len(engine.Containers())-1]
	if !u1.Untrusted || u1.State == "failed" || len(signed) != before || len(last.Copied["work/.wmi-in/ssh/id"]) != 0 || len(last.Copied["work/.wmi-in/vault/default"]) != 0 || iactest.Env(last.Copied)["WMI_MODE"] != "syntax" {
		t.Fatalf("untrusted check %+v %s", u1, raw)
	}

	// Other tools name no Servers.
	tofu := id(f.call(f.admin, "POST", "/api/iac/runner-images", map[string]any{"name": "OpenTofu", "tool": "tofu", "version": "1.9.0", "image": "ghcr.io/opentofu/opentofu:1.9.0@sha256:" + strings.Repeat("a", 64)}, 201))
	tf := id(f.call(f.admin, "POST", "/api/iac/projects", map[string]any{"name": "network", "repositoryId": repo, "branch": "main", "path": "ops", "imageId": tofu}, 201))
	f.call(f.admin, "POST", "/api/iac/projects/"+tf+"/environments", map[string]any{"name": "x", "runnerKind": "server", "runnerId": runner, "network": "none", "backend": "none", "approvals": 1, "servers": []string{web1}, "sshLogin": "deploy"}, 400)
	_ = web2

	// Schedules: set by the admin, they plan as the admin; never apply.
	version := func() int {
		var p struct {
			Environments []struct {
				ID      string
				Version int
			}
		}
		f.decode(f.call(f.admin, "GET", "/api/iac/projects/"+project, nil, 200), &p)
		for _, e := range p.Environments {
			if e.ID == production {
				return e.Version
			}
		}
		return 0
	}
	envInput["scheduleHours"] = 6
	envInput["version"] = version()
	f.call(f.admin, "PUT", "/api/iac/environments/"+production, envInput, 200)
	var next time.Time
	var owner string
	if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT schedule_next,schedule_owner FROM iac_environments WHERE id=$1`, production).Scan(&next, &owner); err != nil || owner != "inc-admin" || time.Until(next) < 5*time.Hour {
		t.Fatalf("schedule %v %s %v", next, owner, err)
	}
	due := func() {
		if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_environments SET schedule_next=now()-interval '1 minute' WHERE id=$1`, production); err != nil {
			t.Fatal(err)
		}
	}
	scheduledRuns := func() int {
		var n int
		f.app.Jobs.DB.QueryRow(f.ctx, `SELECT count(*) FROM iac_runs WHERE environment_id=$1 AND trigger='schedule'`, production).Scan(&n)
		return n
	}
	due()
	f.app.IaC.Reap(f.ctx)
	if scheduledRuns() != 1 {
		t.Fatal("the schedule did not start a run")
	}
	var sid string
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM iac_runs WHERE environment_id=$1 AND trigger='schedule'`, production).Scan(&sid)
	signedBefore := len(signed)
	if r, raw := wait(sid); r.Kind == "apply" || r.Trigger != "schedule" || r.HostAccess != "none" || len(signed) != signedBefore {
		t.Fatalf("scheduled run without Automatic Checks On Hosts %s", raw)
	}
	// A schedule whose owner lost the right pauses, and runs nothing.
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_environments SET schedule_owner_id=$2 WHERE id=$1`, production, f.ids["inc-viewer"]); err != nil {
		t.Fatal(err)
	}
	due()
	f.app.IaC.Reap(f.ctx)
	var note string
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT schedule_note FROM iac_environments WHERE id=$1`, production).Scan(&note)
	if scheduledRuns() != 1 || !strings.HasPrefix(note, "Paused") {
		t.Fatalf("paused schedule %q, %d runs", note, scheduledRuns())
	}
	// Someone with the right sets it again.
	envInput["version"] = version()
	f.call(f.admin, "PUT", "/api/iac/environments/"+production, envInput, 200)
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT schedule_note FROM iac_environments WHERE id=$1`, production).Scan(&note)
	if note != "" {
		t.Fatalf("renewed schedule %q", note)
	}

	// IC3 review: someone other than the schedule's owner changes the hosts:
	// they take the schedule over when they may (here an administrator).
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_environments SET schedule_owner_id=$2,schedule_owner='inc-viewer' WHERE id=$1`, production, f.ids["inc-viewer"]); err != nil {
		t.Fatal(err)
	}
	envInput["version"] = version()
	envInput["servers"] = []string{db1, web1}
	f.call(f.admin, "PUT", "/api/iac/environments/"+production, envInput, 200)
	if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT schedule_owner,schedule_note FROM iac_environments WHERE id=$1`, production).Scan(&owner, &note); err != nil || owner != "inc-admin" || note != "" {
		t.Fatalf("schedule after a change by another person: %s %q %v", owner, note, err)
	}
	// Automatic Checks On Hosts: an administrator's choice; then a
	// scheduled check connects as the Check Login.
	envInput["version"] = version()
	envInput["autoHostChecks"] = true
	f.call(f.admin, "PUT", "/api/iac/environments/"+production, envInput, 200)
	due()
	f.app.IaC.Reap(f.ctx)
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT id::text FROM iac_runs WHERE environment_id=$1 AND trigger='schedule' ORDER BY created_at DESC LIMIT 1`, production).Scan(&sid)
	if r, raw := wait(sid); r.HostAccess != "check_login" || !strings.HasPrefix(signed[len(signed)-1], "inc-admin/ansible-check/") {
		t.Fatalf("automatic check %s", raw)
	}

	// A Flow's runs are recorded as such.
	if _, err := f.app.Jobs.DB.Exec(f.ctx, `UPDATE iac_runs SET trigger='flow' WHERE id=$1`, sid); err != nil {
		t.Fatalf("a Flow's trigger: %v", err)
	}

	// Without a Check Login a check connects to nothing: it checks the
	// syntax and lists the hosts. A Check On Hosts, approved as a run is,
	// connects with the login.
	stagingInput := map[string]any{"name": "staging", "runnerKind": "server", "runnerId": runner, "network": "none", "approvals": 1, "safe": true, "serverTags": []string{"web"}, "sshLogin": "deploy"}
	staging := id(f.call(f.admin, "POST", "/api/iac/projects/"+project+"/environments", stagingInput, 201))
	signedBefore = len(signed)
	l1, raw := wait(id(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/plan", map[string]any{}, 202)))
	last = engine.Containers()[len(engine.Containers())-1]
	if l1.State != "planned" || l1.HostAccess != "none" || len(signed) != signedBefore || len(last.Copied["work/.wmi-in/ssh/id"]) != 0 || iactest.Env(last.Copied)["WMI_MODE"] != "list" {
		t.Fatalf("check without a Check Login %s", raw)
	}
	f.call(f.operator, "POST", "/api/iac/environments/"+staging+"/check-on-hosts", map[string]any{}, 403)
	f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/check-on-hosts", map[string]any{"commit": feature}, 400)
	h1 := id(f.call(f.admin, "POST", "/api/iac/environments/"+staging+"/check-on-hosts", map[string]any{}, 202))
	hw, _ := read(h1)
	if hw.State != "waiting" || hw.ApprovalID == "" || len(signed) != signedBefore {
		t.Fatalf("check on hosts before its approval %+v", hw)
	}
	f.call(f.admin, "POST", "/api/approvals/"+hw.ApprovalID+"/approve", map[string]any{}, 200)
	if r, raw := wait(h1); r.State != "planned" || r.HostAccess != "login" || len(r.Hosts) != 2 || !strings.HasPrefix(signed[len(signed)-1], "inc-admin/deploy/") {
		t.Fatalf("check on hosts %s", raw)
	}
}
