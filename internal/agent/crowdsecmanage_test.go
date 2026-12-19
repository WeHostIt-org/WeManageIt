package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
)

// memFiles is CrowdSec's configuration directory in memory.
type memFiles struct {
	mu     sync.Mutex
	files  map[string][]byte
	metas  map[string]csMeta
	writes []string
}

func (f *memFiles) stat(dir, name string) (csMeta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.files[path.Join(dir, name)]; !ok {
		return csMeta{}, errCSMissing
	}
	if m, ok := f.metas[path.Join(dir, name)]; ok {
		return m, nil
	}
	return csMeta{Perm: 0o644}, nil
}

func (f *memFiles) get(p string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.files[p])
}

// memJournal is the journal in memory.
type memJournal struct {
	mu    sync.Mutex
	rec   []byte
	files map[string][]byte
}

func (j *memJournal) load() (*csRecord, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.rec == nil {
		return nil, nil
	}
	var r csRecord
	return &r, json.Unmarshal(j.rec, &r)
}

func (j *memJournal) save(r *csRecord) error {
	b, err := json.Marshal(r)
	j.mu.Lock()
	j.rec = b
	j.mu.Unlock()
	return err
}

func (j *memJournal) clear() error {
	j.mu.Lock()
	j.rec, j.files = nil, nil
	j.mu.Unlock()
	return nil
}

func (j *memJournal) keep(name string, b []byte) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.files == nil {
		j.files = map[string][]byte{}
	}
	j.files[name] = append([]byte(nil), b...)
	return nil
}

func (j *memJournal) kept(name string) ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	b, ok := j.files[name]
	if !ok {
		return nil, errCSMissing
	}
	return b, nil
}

func (f *memFiles) read(dir, name string, max int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.files[path.Join(dir, name)]
	if !ok {
		return nil, errCSMissing
	}
	if int64(len(b)) > max {
		return nil, errIDSLarge
	}
	return append([]byte(nil), b...), nil
}

func (f *memFiles) list(dir string, max int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for p := range f.files {
		if d, n := path.Split(p); strings.TrimSuffix(d, "/") == dir {
			out = append(out, n)
		}
	}
	return out, nil
}

func (f *memFiles) write(dir, name string, b []byte, meta csMeta) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path.Join(dir, name)] = append([]byte(nil), b...)
	if f.metas == nil {
		f.metas = map[string]csMeta{}
	}
	f.metas[path.Join(dir, name)] = meta
	f.writes = append(f.writes, path.Join(dir, name))
	return nil
}

func (f *memFiles) remove(dir, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, path.Join(dir, name))
	return nil
}

// fakeCrowdSec is cscli, crowdsec -t and the service, recording what ran.
type fakeCrowdSec struct {
	mu        sync.Mutex
	installed map[string]bool
	ran       []string
	testFails bool
	unhealthy bool
	reloads   int
	refuse    string
	stopped   bool
	starts    int
	stopFails bool
	// files lets cscli upgrade a hub file and stop flush the database.
	files *memFiles
	// onStop runs when CrowdSec stops; onHub after a hub action.
	onStop func()
	onHub  func(args []string)
}

const hubJSON = `{"collections":[{"name":"crowdsecurity/sshd","status":"%s","version":"0.3","local_version":"%s","description":"ssh"},
{"name":"crowdsecurity/nginx","status":"%s","version":"0.2","local_version":"%s","description":"nginx"},
{"name":"mine","status":"enabled,local","version":"","local_version":"","description":"local"}],
"scenarios":[{"name":"crowdsecurity/ssh-bf","status":"enabled,tainted","version":"0.2","local_version":"0.1","description":"ssh bf"}]}`

func (c *fakeCrowdSec) cscli(_ context.Context, args ...string) (string, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line := strings.Join(args, " ")
	c.ran = append(c.ran, "cscli "+line)
	status := func(name string) (string, string) {
		if c.installed[name] {
			return "enabled", "0.3"
		}
		return "disabled", ""
	}
	switch {
	case line == "hub list -a -o json":
		s1, v1 := status("crowdsecurity/sshd")
		s2, v2 := status("crowdsecurity/nginx")
		return strings.NewReplacer("%s", "").Replace(replaceN(hubJSON, s1, v1, s2, v2)), 0, nil
	case c.refuse != "" && strings.Contains(line, c.refuse):
		return "refused", 1, nil
	case strings.HasPrefix(line, "collections install "):
		c.installed[args[2]] = true
		if c.onHub != nil {
			c.onHub(args)
		}
		return "installed", 0, nil
	case len(args) >= 3 && args[1] == "upgrade":
		// An upgrade replaces the item's hub file.
		if c.files != nil {
			_ = c.files.write(csHubDir+"/"+args[0], args[2]+".yaml", []byte("version: new\n"), csMeta{Perm: 0o644, UID: -1, GID: -1})
		}
		if c.onHub != nil {
			c.onHub(args)
		}
		return "upgraded", 0, nil
	case strings.HasPrefix(line, "collections remove "):
		delete(c.installed, args[2])
		return "removed", 0, nil
	case line == "lapi status":
		if c.unhealthy {
			return "cannot reach", 1, nil
		}
		return "ok", 0, nil
	case strings.HasPrefix(line, "collections inspect"):
		return `{"path":"collections/` + args[2] + `.yaml","local_version":"0.3","parsers":["crowdsecurity/sshd-logs"],"scenarios":["crowdsecurity/ssh-bf"],"collections":[]}`, 0, nil
	case len(args) >= 3 && args[1] == "inspect":
		return `{"path":"` + args[0] + `/` + args[2] + `.yaml","local_version":"0.1"}`, 0, nil
	}
	return "[]", 0, nil
}

func replaceN(s string, vals ...string) string {
	for _, v := range vals {
		s = strings.Replace(s, "%s", v, 1)
	}
	return s
}

func (c *fakeCrowdSec) engine(files *memFiles) *csEngine {
	c.files = files
	return &csEngine{mode: "host", cscli: c.cscli, files: files, sleep: func(time.Duration) {}, journal: &memJournal{},
		reloaded: func(context.Context, time.Time) bool { return true },
		crowdsec: func(context.Context, ...string) (string, int, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.ran = append(c.ran, "crowdsec -t")
			if c.testFails {
				return "FATA failed to load parser", 1, nil
			}
			return "ok", 0, nil
		},
		reload: func(context.Context) error { c.mu.Lock(); c.reloads++; c.mu.Unlock(); return nil },
		stop: func(context.Context) error {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.stopFails {
				return errors.New("stop failed")
			}
			c.stopped = true
			if c.onStop != nil {
				c.onStop()
			}
			return nil
		},
		start: func(context.Context) error {
			c.mu.Lock()
			c.stopped = false
			c.starts++
			c.mu.Unlock()
			return nil
		},
		running: func(context.Context) bool { c.mu.Lock(); defer c.mu.Unlock(); return !c.stopped },
	}
}

func newMem() *memFiles {
	return &memFiles{files: map[string][]byte{
		"/etc/crowdsec/config.yaml":                []byte("db_config:\n  type: sqlite\n  db_path: /var/lib/crowdsec/data/crowdsec.db\n"),
		"/etc/crowdsec/profiles.yaml":              []byte("name: default\ndecisions:\n- type: captcha\n  duration: 4h\n"),
		"/etc/crowdsec/local_api_credentials.yaml": []byte("url: http://127.0.0.1:8080\nlogin: m\npassword: SECRETPASSWORD\n"),
		"/etc/crowdsec/notifications/slack.yaml":   []byte("type: slack\nwebhook: https://hooks.example/T/B/SECRETTOKEN\n"),
		"/etc/crowdsec/acquis.d/appsec.yaml":       []byte("source: appsec\nlisten_addr: 0.0.0.0:7422\nlabels:\n  type: appsec\n"),
		"/var/lib/crowdsec/data/crowdsec.db":       []byte("SQLite format 3\x00old"),
	}}
}

// TestCrowdSecConfigMasked: credentials never leave the agent, viewable
// files are masked, and the state hash covers every managed file.
func TestCrowdSecConfigMasked(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{"crowdsecurity/sshd": true}}
	e := cs.engine(newMem())
	cfg := e.config(context.Background(), agentprotocol.CrowdSecConfigRequest{Inspect: []agentprotocol.CrowdSecHubOp{{Kind: "collections", Name: "crowdsecurity/nginx"}}})
	raw, _ := json.Marshal(cfg)
	for _, leaked := range []string{"SECRETPASSWORD", "SECRETTOKEN", "SQLite", "hooks.example"} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("leaked %s", leaked)
		}
	}
	if cfg.StateHash == "" || cfg.FileHashes["local_api_credentials.yaml"] == "" || len(cfg.Catalog) != 4 {
		t.Fatalf("config %+v", cfg)
	}
	for _, f := range cfg.Files {
		if f.Path == "local_api_credentials.yaml" || f.Path == "config.yaml" {
			t.Fatal("showed a sensitive file")
		}
	}
	if !cfg.Remediation.ProfilesCaptcha || len(cfg.AppSec.Listening) != 1 || len(cfg.Dependencies["collections:crowdsecurity/nginx"]) != 2 {
		t.Fatalf("appsec %+v captcha %v deps %v", cfg.AppSec, cfg.Remediation.ProfilesCaptcha, cfg.Dependencies)
	}
	var local, tainted bool
	for _, x := range cfg.Catalog {
		local = local || (x.Name == "mine" && x.Local)
		tainted = tainted || (x.Name == "crowdsecurity/ssh-bf" && x.Tainted)
	}
	if !local || !tainted {
		t.Fatal("local or tainted not read")
	}
}

// TestCrowdSecApplyBoundToState: a plan made against another state changes
// nothing.
func TestCrowdSecApplyBoundToState(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}}
	e := cs.engine(newMem())
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: "old", Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "crowdsecurity/nginx"}}})
	if res.OK || !res.Stale {
		t.Fatalf("%+v", res)
	}
	for _, r := range cs.ran {
		if strings.Contains(r, "install") {
			t.Fatal("installed against a stale plan")
		}
	}
}

func stateOf(e *csEngine) string {
	_, _, h, _, _ := e.state(context.Background())
	return h
}

// TestCrowdSecApplyInstallTestReload installs, tests before reloading and
// checks health.
func TestCrowdSecApplyInstallTestReload(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}}
	e := cs.engine(newMem())
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "crowdsecurity/nginx"}}})
	if !res.OK || !res.Validated || !res.Reloaded || res.RolledBack || !cs.installed["crowdsecurity/nginx"] {
		t.Fatalf("%+v", res)
	}
	order := strings.Join(cs.ran, "|")
	if strings.Index(order, "crowdsec -t") < strings.Index(order, "collections install") {
		t.Fatal("tested before installing")
	}
	if cs.reloads != 1 {
		t.Fatalf("reloads %d", cs.reloads)
	}
}

// TestCrowdSecValidationBlocksReload: a failed configuration test reloads
// nothing and puts everything back.
func TestCrowdSecValidationBlocksReload(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}, testFails: true}
	files := newMem()
	e := cs.engine(files)
	tpl := []byte("source: file\nfilenames:\n- /var/log/x.log\nlabels:\n  type: syslog\n")
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e),
		Hub:   []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "crowdsecurity/nginx"}},
		Files: []agentprotocol.CrowdSecFileChange{{Path: "acquis.d/wmi-x.yaml", Content: tpl}}})
	if res.OK || res.Validated || res.Reloaded || !res.RolledBack {
		t.Fatalf("%+v", res)
	}
	if cs.reloads != 0 || cs.installed["crowdsecurity/nginx"] {
		t.Fatalf("reloaded or kept the install: %v %+v", cs.ran, res.Steps)
	}
	if _, ok := files.files["/etc/crowdsec/acquis.d/wmi-x.yaml"]; ok {
		t.Fatal("kept the new file")
	}
}

// TestCrowdSecRollbackAfterFailedHealth puts the previous file back and
// reloads again when CrowdSec does not come back.
func TestCrowdSecRollbackAfterFailedHealth(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}, unhealthy: true}
	files := newMem()
	e := cs.engine(files)
	before := string(files.files["/etc/crowdsec/notifications/slack.yaml"])
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e),
		Files: []agentprotocol.CrowdSecFileChange{{Path: "notifications/slack.yaml", Content: []byte("type: slack\nwebhook: https://other\n")}}})
	if res.OK || !res.RolledBack || !res.Validated {
		t.Fatalf("%+v", res)
	}
	if string(files.files["/etc/crowdsec/notifications/slack.yaml"]) != before || cs.reloads != 2 {
		t.Fatalf("not rolled back: reloads %d", cs.reloads)
	}
}

// TestCrowdSecApplyRefusesPathsAndTainted: no path from outside the
// managed set, no invalid YAML, no overwrite of a tainted item unless
// confirmed, no local item.
func TestCrowdSecApplyRefusesPathsAndTainted(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}}
	files := newMem()
	e := cs.engine(files)
	state := stateOf(e)
	for _, in := range []agentprotocol.CrowdSecApply{
		{ExpectState: state, Files: []agentprotocol.CrowdSecFileChange{{Path: "../../root/.ssh/authorized_keys", Content: []byte("a: b")}}},
		{ExpectState: state, Files: []agentprotocol.CrowdSecFileChange{{Path: "acquis.d/../config.yaml", Content: []byte("a: b")}}},
		{ExpectState: state, Files: []agentprotocol.CrowdSecFileChange{{Path: "acquis.d/x.yaml", Content: []byte("a: [")}}},
		{ExpectState: state, Hub: []agentprotocol.CrowdSecHubOp{{Action: "upgrade", Kind: "scenarios", Name: "crowdsecurity/ssh-bf"}}},
		{ExpectState: state, Hub: []agentprotocol.CrowdSecHubOp{{Action: "remove", Kind: "collections", Name: "mine"}}},
		{ExpectState: state, Hub: []agentprotocol.CrowdSecHubOp{{Action: "install", Kind: "collections", Name: "x/y;id"}}},
	} {
		if res := e.apply(context.Background(), in); res.OK {
			t.Fatalf("accepted %+v", in)
		}
	}
	if len(files.writes) != 0 || cs.reloads != 0 {
		t.Fatal("changed something")
	}
}

// TestCrowdSecDryRun changes nothing.
func TestCrowdSecDryRun(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}}
	files := newMem()
	e := cs.engine(files)
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), DryRun: true, Files: []agentprotocol.CrowdSecFileChange{{Path: "profiles.yaml", Content: []byte("name: x\n")}}})
	if !res.OK || len(files.writes) != 0 || cs.reloads != 0 {
		t.Fatalf("%+v", res)
	}
}

// TestCrowdSecBackupAndDatabase backs up files, names and the database,
// and restores the database with CrowdSec stopped.
func TestCrowdSecBackupAndDatabase(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{"crowdsecurity/sshd": true}}
	files := newMem()
	e := cs.engine(files)
	b := e.backup(context.Background(), agentprotocol.CrowdSecBackupRequest{Database: true, Lists: true})
	if !b.OK || string(b.Database) != "SQLite format 3\x00old" || len(b.Files) != 5 || len(b.Hub) != 2 || b.Lists["allowlists"] == nil || b.Engine != "host" {
		t.Fatalf("%+v", b)
	}
	// The copy is taken with CrowdSec stopped, and CrowdSec started again.
	if cs.starts != 1 || cs.stopped || !strings.Contains(b.DatabaseNote, "stopped") {
		t.Fatalf("starts %d stopped %v note %q", cs.starts, cs.stopped, b.DatabaseNote)
	}
	files.files["/var/lib/crowdsec/data/crowdsec.db-wal"] = []byte("stale wal")
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("SQLite format 3\x00restored")})
	if !res.OK || string(files.files["/var/lib/crowdsec/data/crowdsec.db"]) != "SQLite format 3\x00restored" {
		t.Fatalf("%+v", res)
	}
	if _, ok := files.files["/var/lib/crowdsec/data/crowdsec.db-wal"]; ok {
		t.Fatal("kept the old -wal file next to the restored database")
	}
	if res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("not sqlite")}); res.OK {
		t.Fatal("restored something that is not a SQLite database")
	}
	for cfg, ok := range map[string]bool{
		"db_config:\n  db_path: /var/lib/crowdsec/data/crowdsec.db\n": true,
		"db_config:\n  db_path: /etc/shadow.db\n":                     false,
		"db_config:\n  db_path: /var/lib/crowdsec/../../etc/x.db\n":   false,
		"db_config:\n  type: postgresql\n":                            false,
	} {
		if _, _, err := databasePath([]byte(cfg)); (err == nil) != ok {
			t.Fatalf("%q: %v", cfg, err)
		}
	}
}

// TestMachineCredentials keeps only url, login and password.
func TestMachineCredentials(t *testing.T) {
	out := "INFO Machine 'm2' successfully added\nurl: http://127.0.0.1:8080\nlogin: m2\npassword: abcdefghijklmnopqrstuvwxyz012345\n"
	creds, ok := machineCredentials(out)
	if !ok || strings.Contains(creds, "INFO") || !strings.Contains(creds, "login: m2") {
		t.Fatalf("%q %v", creds, ok)
	}
	if _, ok := machineCredentials("error: no"); ok {
		t.Fatal("accepted no credentials")
	}
	args, err := crowdsecArgs(agentprotocol.CrowdSecAction{Op: agentprotocol.CrowdSecMachineAdd, Name: "m2"})
	if err != nil || strings.Join(args[0], " ") != "machines add m2 --auto -f -" {
		t.Fatalf("%v %v", args, err)
	}
	if _, err := crowdsecArgs(agentprotocol.CrowdSecAction{Op: agentprotocol.CrowdSecMachineAdd, Name: "-f"}); err == nil {
		t.Fatal("accepted a flag as a name")
	}
}

// TestCaptchaSupport reads bouncer types.
func TestCaptchaSupport(t *testing.T) {
	for typ, want := range map[string]string{"crowdsec-firewall-bouncer": "no", "crowdsec-nginx-bouncer": "yes", "Crowdsec-Bouncer-Traefik-Plugin": "yes", "mystery": "unknown"} {
		if got, _ := captchaSupport(typ); got != want {
			t.Fatalf("%s: %s", typ, got)
		}
	}
	_ = crowdsecconf.Mask
}
