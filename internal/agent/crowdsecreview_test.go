package agent

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wemanageit/internal/tenancy/workload"

	"wemanageit/internal/agentprotocol"
)

// Regression tests for the CS4 security review.

// Item 1: a plan with a database of more than 10 MiB reaches the agent as
// the task's artifact, checked against its digest.
func TestCrowdSecApplyArtifactLarge(t *testing.T) {
	db := append([]byte("SQLite format 3\x00"), bytes.Repeat([]byte("x"), 11<<20)...)
	plan, _ := json.Marshal(agentprotocol.CrowdSecApply{ExpectState: "s", Database: db})
	core := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agent/v1/artifact" {
			w.WriteHeader(404)
			return
		}
		w.Write(plan)
	}))
	defer core.Close()
	dir := t.TempDir()
	c, err := New(Config{Core: core.URL, StateFile: savedIdentity(t, core.URL, "", false), Socket: filepath.Join(dir, "docker.sock")})
	if err != nil {
		t.Fatal(err)
	}
	c.systemRoots = func() (*x509.CertPool, error) {
		pool := x509.NewCertPool()
		pool.AddCert(core.Certificate())
		return pool, nil
	}
	c.http = core.Client()
	task := agentprotocol.Task{ID: "task-" + fmt.Sprint(time.Now().UnixNano()), Kind: agentprotocol.CrowdSecApplyTask, Body: []byte("{}"), Artifact: true, ArtifactSHA256: sha(plan)}
	c.artifacts[task.ID] = task.ArtifactSHA256
	in, err := c.readApply(context.Background(), task)
	if err != nil || !bytes.Equal(in.Database, db) || in.ExpectState != "s" {
		t.Fatalf("large plan %v %d", err, len(in.Database))
	}
	// A digest that does not match is refused.
	task.ID = task.ID + "-2"
	c.artifacts[task.ID] = sha([]byte("other"))
	if _, err := c.readApply(context.Background(), task); err == nil {
		t.Fatal("accepted an artifact with another digest")
	}
}

// Item 2: when CrowdSec cannot be stopped the live database is never
// touched; the copy kept is read after the stop.
func TestCrowdSecDatabaseRollbackOnlyAfterWrite(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}, stopFails: true}
	files := newMem()
	e := cs.engine(files)
	const live = "/var/lib/crowdsec/data/crowdsec.db"
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("SQLite format 3\x00new")})
	if res.OK || files.get(live) != "SQLite format 3\x00old" {
		t.Fatalf("stop failed but database changed: %+v %q", res, files.get(live))
	}
	for _, w := range files.writes {
		if strings.HasSuffix(w, "crowdsec.db") {
			t.Fatalf("wrote the database: %v", files.writes)
		}
	}
	// Stopping flushes the database: putting back restores the flushed
	// copy, not one read while CrowdSec ran.
	cs = &fakeCrowdSec{installed: map[string]bool{}, unhealthy: true}
	files = newMem()
	e = cs.engine(files)
	cs.onStop = func() { files.files[live] = []byte("SQLite format 3\x00flushed") }
	res = e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("SQLite format 3\x00new")})
	if res.OK || !res.RolledBack || files.get(live) != "SQLite format 3\x00flushed" || cs.stopped {
		t.Fatalf("rollback %+v %q stopped %v", res, files.get(live), cs.stopped)
	}
}

// Item 3: a cancelled change is put back and CrowdSec left running; an
// interrupted one is put back from the journal by the next task.
func TestCrowdSecCancelAndJournal(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}}
	files := newMem()
	e := cs.engine(files)
	ctx, cancel := context.WithCancel(context.Background())
	cs.onHub = func([]string) { cancel() }
	res := e.apply(ctx, agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Hub: []agentprotocol.CrowdSecHubOp{
		{Action: "install", Kind: "collections", Name: "crowdsecurity/nginx"},
		{Action: "install", Kind: "collections", Name: "crowdsecurity/sshd"}}})
	if res.OK || !res.RolledBack || !strings.Contains(res.Message, "cancelled") || cs.installed["crowdsecurity/nginx"] || cs.stopped {
		t.Fatalf("cancelled %+v installed %v", res, cs.installed)
	}
	if rec, _ := e.journal.load(); rec != nil {
		t.Fatal("journal left behind")
	}
	// A change interrupted midway (the agent stopped) is put back by the
	// next task.
	cs.onHub = nil
	before := files.get("/etc/crowdsec/profiles.yaml")
	rec := &csRecord{Started: time.Now().UTC(), Engine: "host", Before: []string{}, Changed: true, Snaps: []csSnap{},
		Files: []csFileRec{{Rel: "profiles.yaml", Old: []byte(before), Existed: true, Written: true, Meta: csMeta{Perm: 0o644, UID: -1, GID: -1}}}}
	_ = e.journal.save(rec)
	files.files["/etc/crowdsec/profiles.yaml"] = []byte("name: half\n")
	msg := e.recoverJournal(context.Background())
	if msg == "" || files.get("/etc/crowdsec/profiles.yaml") != before {
		t.Fatalf("not recovered %q", msg)
	}
	if rec, _ := e.journal.load(); rec != nil {
		t.Fatal("journal kept after recovery")
	}
}

// Item 10: a failed upgrade puts back the item's previous files from the
// copy kept, instead of removing it.
func TestCrowdSecUpgradeRollbackRestoresSnapshot(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{"crowdsecurity/sshd": true}, unhealthy: true}
	files := newMem()
	hub := csHubDir + "/collections/crowdsecurity/sshd.yaml"
	files.files[hub] = []byte("version: old\n")
	e := cs.engine(files)
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Hub: []agentprotocol.CrowdSecHubOp{{Action: "upgrade", Kind: "collections", Name: "crowdsecurity/sshd"}}})
	if res.OK || !res.RolledBack || files.get(hub) != "version: old\n" || !cs.installed["crowdsecurity/sshd"] {
		t.Fatalf("upgrade rollback %+v %q", res, files.get(hub))
	}
	var said bool
	for _, s := range res.Steps {
		said = said || strings.Contains(s.Name, "Put back crowdsecurity/sshd")
	}
	if !said {
		t.Fatalf("steps do not say what was put back: %+v", res.Steps)
	}
}

// Item 10: the health check waits for CrowdSec's log to confirm the
// reload.
func TestCrowdSecReloadLogged(t *testing.T) {
	log := []byte("time=\"2026-12-18T10:00:00Z\" level=info msg=\"starting\"\ntime=\"2026-12-18T10:00:05Z\" level=info msg=\"Reload is finished\"\n")
	since := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	if !reloadLogged(log, since) || reloadLogged(log, since.Add(10*time.Second)) {
		t.Fatal("reload not read from the log")
	}
	cs := &fakeCrowdSec{installed: map[string]bool{}}
	e := cs.engine(newMem())
	e.reloaded = func(context.Context, time.Time) bool { return false }
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Files: []agentprotocol.CrowdSecFileChange{{Path: "profiles.yaml", Content: []byte("name: x\n")}}})
	var flagged bool
	for _, s := range res.Steps {
		flagged = flagged || (!s.OK && strings.Contains(s.Name, "Confirm the reload"))
	}
	if !flagged {
		t.Fatalf("unconfirmed reload not reported %+v", res.Steps)
	}
}

// Item 11: a restored or written file keeps its mode and owner; a new
// notification file is private.
func TestCrowdSecKeepsModeAndOwner(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{}}
	files := newMem()
	files.metas = map[string]csMeta{"/etc/crowdsec/profiles.yaml": {Perm: 0o640, UID: 0, GID: 107}}
	e := cs.engine(files)
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Files: []agentprotocol.CrowdSecFileChange{
		{Path: "profiles.yaml", Content: []byte("name: x\n")},
		{Path: "notifications/new.yaml", Content: []byte("type: http\n")}}})
	if !res.OK {
		t.Fatalf("%+v", res)
	}
	if m := files.metas["/etc/crowdsec/profiles.yaml"]; m.Perm != 0o640 || m.GID != 107 {
		t.Fatalf("mode or owner changed %+v", m)
	}
	if m := files.metas["/etc/crowdsec/notifications/new.yaml"]; m.Perm != 0o600 {
		t.Fatalf("notification file mode %o", m.Perm)
	}
}

// Items 7, 14, 12: the plan is bound to where CrowdSec runs; --force goes
// only to the items the reviewer acknowledged; registrations come back
// only after a database restore, by checked names.
func TestCrowdSecEngineForceAndDeletes(t *testing.T) {
	cs := &fakeCrowdSec{installed: map[string]bool{"crowdsecurity/sshd": true}}
	files := newMem()
	e := cs.engine(files)
	if res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), ExpectEngine: "container:" + strings.Repeat("a", 64)}); res.OK || !res.Stale {
		t.Fatalf("other engine %+v", res)
	}
	res := e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), ForceItems: []string{"scenarios:crowdsecurity/ssh-bf"}, Hub: []agentprotocol.CrowdSecHubOp{
		{Action: "upgrade", Kind: "scenarios", Name: "crowdsecurity/ssh-bf"},
		{Action: "upgrade", Kind: "collections", Name: "crowdsecurity/sshd"}}})
	if !res.OK {
		t.Fatalf("%+v", res)
	}
	for _, r := range cs.ran {
		if strings.Contains(r, "upgrade crowdsecurity/sshd") && strings.Contains(r, "--force") {
			t.Fatalf("forced an item not acknowledged: %s", r)
		}
	}
	if !strings.Contains(strings.Join(cs.ran, "|"), "scenarios upgrade crowdsecurity/ssh-bf --force") {
		t.Fatalf("acknowledged item not forced: %v", cs.ran)
	}
	for _, bad := range []agentprotocol.CrowdSecApply{
		{ExpectState: stateOf(e), DeleteBouncers: []string{"fw"}},
		{ExpectState: stateOf(e), Database: []byte("SQLite format 3\x00x"), DeleteBouncers: []string{"-o"}},
	} {
		if res := e.apply(context.Background(), bad); res.OK {
			t.Fatalf("accepted %+v", bad.DeleteBouncers)
		}
	}
	cs.ran = nil
	res = e.apply(context.Background(), agentprotocol.CrowdSecApply{ExpectState: stateOf(e), Database: []byte("SQLite format 3\x00x"), DeleteBouncers: []string{"fw"}, DeleteMachines: []string{"m2"}})
	order := strings.Join(cs.ran, "|")
	if !res.OK || !strings.Contains(order, "cscli bouncers delete fw") || !strings.Contains(order, "cscli machines delete m2") {
		t.Fatalf("not removed again %+v %v", res, cs.ran)
	}
}

// Item 7: only CrowdSec's own image, or the label, marks its container.
func TestCrowdSecImage(t *testing.T) {
	for image, want := range map[string]bool{
		"crowdsecurity/crowdsec:v1.6.4":                      true,
		"docker.io/crowdsecurity/crowdsec@sha256:abcd":       true,
		"ghcr.io/crowdsecurity/crowdsec:latest":              true,
		"crowdsec":                                           true,
		"crowdsecurity/cs-firewall-bouncer":                  false,
		"fbonalair/traefik-crowdsec-bouncer:latest":          false,
		"crowdsecurity/crowdsec-blocklist-mirror":            false,
		"example/crowdsec-nginx-bouncer":                     false,
		"registry.example:5000/crowdsecurity/crowdsec:1.6.4": true,
	} {
		if got := crowdsecImage(image, nil, "crowdsec"); got != want {
			t.Fatalf("%s: %v", image, got)
		}
	}
	if !crowdsecImage("example/custom", map[string]string{"wemanageit.crowdsec": "true"}, "crowdsec") {
		t.Fatal("label not honoured")
	}
	// A tenant's container is never CrowdSec, whatever its image or labels.
	if crowdsecImage("crowdsecurity/crowdsec", nil, "t12-shop-1") || crowdsecImage("example/custom", map[string]string{"wemanageit.crowdsec": "true", workload.Label: "12"}, "crowdsec") {
		t.Fatal("a tenant container was taken for CrowdSec")
	}
}

// Item 9: a hub update with held items upgrades the others one by one,
// leaving out the held items and the collections that include one.
func TestCrowdSecUpgradeExcept(t *testing.T) {
	var ran []string
	run := func(_ context.Context, args ...string) (string, int, error) {
		line := strings.Join(args, " ")
		ran = append(ran, line)
		switch line {
		case "hub list -a -o json":
			return `{"collections":[{"name":"crowdsecurity/linux","status":"enabled,update-available","version":"0.2","local_version":"0.1"},
{"name":"crowdsecurity/nginx","status":"enabled,update-available","version":"0.2","local_version":"0.1"}],
"scenarios":[{"name":"crowdsecurity/ssh-bf","status":"enabled,update-available","version":"0.2","local_version":"0.1"}]}`, 0, nil
		case "collections inspect crowdsecurity/linux -o json":
			return `{"scenarios":["crowdsecurity/ssh-bf"]}`, 0, nil
		case "collections inspect crowdsecurity/nginx -o json":
			return `{"parsers":["crowdsecurity/nginx-logs"]}`, 0, nil
		}
		return "", 0, nil
	}
	res := runCrowdSecAction(context.Background(), run, agentprotocol.CrowdSecAction{Op: agentprotocol.CrowdSecHubUpgrade, Except: []string{"scenarios:crowdsecurity/ssh-bf"}})
	all := strings.Join(ran, "|")
	if !res.OK || !strings.Contains(all, "collections upgrade crowdsecurity/nginx") || strings.Contains(all, "upgrade crowdsecurity/linux") || strings.Contains(all, "upgrade crowdsecurity/ssh-bf") || strings.Contains(all, "hub upgrade") {
		t.Fatalf("%+v %v", res, ran)
	}
	if res := runCrowdSecAction(context.Background(), run, agentprotocol.CrowdSecAction{Op: agentprotocol.CrowdSecHubUpgrade, Except: []string{"scenarios:x;reboot"}}); res.OK {
		t.Fatal("accepted an invalid held item")
	}
}
