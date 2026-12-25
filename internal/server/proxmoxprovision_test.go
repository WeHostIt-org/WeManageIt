package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestProxmoxProvisioning builds a profile from the Step Library, renders
// it with secrets masked, exports and imports it, gives addresses from the
// registry, plans and creates a virtual machine against a simulated
// Proxmox VE, and fetches a bootstrap script once and records its reports
// on the guest's onboarding checklist.
func TestProxmoxProvisioning(t *testing.T) {
	incidentFixtureFor = 12 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	admin := f.admin
	// Executions run here, as a worker would.
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() { stopWorker(); <-workerDone })
	f.app.Proxmox.Poll = 20 * time.Millisecond

	var mu sync.Mutex
	calls := []string{}
	tasks, refuseConfig := 0, false
	data := func(w http.ResponseWriter, v any) { fmt.Fprintf(w, `{"data":%s}`, v) }
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(w http.ResponseWriter, r *http.Request) bool {
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "GET" {
			r.ParseForm()
			calls = append(calls, r.Method+" "+p+" "+r.PostForm.Encode())
		}
		switch {
		case p == "/cluster/nextid":
			data(w, `"120"`)
		case p == "/cluster/backup/backup-nightly" && r.Method == "GET":
			data(w, `{"id":"backup-nightly","vmid":"100,101","storage":"pbs","schedule":"02:00","digest":"0123456789abcdef0123456789abcdef01234567"}`)
		case p == "/cluster/backup/backup-all" && r.Method == "GET":
			data(w, `{"id":"backup-all","all":1,"storage":"pbs"}`)
		case p == "/cluster/backup/backup-nightly" && r.Method == "PUT":
			data(w, `null`)
		case r.Method == "GET" && p == "/nodes/pve1/qemu/120/config":
			data(w, `{"name":"web-console","ciuser":"ops"}`)
		case r.Method == "POST" && p == "/nodes/pve1/lxc" && r.PostForm.Get("hostname") == "refused":
			http.Error(w, `{"data":null,"message":"no space left"}`, 500)
		case r.Method == "POST" && (strings.HasSuffix(p, "/clone") || strings.HasSuffix(p, "/status/start") || p == "/nodes/pve1/lxc"):
			tasks++
			data(w, fmt.Sprintf(`"UPID:pve1:task%d:"`, tasks))
		case r.Method == "POST" && strings.HasSuffix(p, "/config") && refuseConfig:
			http.Error(w, `{"data":null,"message":"cannot set the network"}`, 500)
		case r.Method == "POST" && strings.HasSuffix(p, "/config"):
			data(w, `null`)
		case r.Method == "PUT" && strings.HasSuffix(p, "/resize"):
			data(w, `null`)
		case strings.Contains(p, "/tasks/") && strings.HasSuffix(p, "/status"):
			data(w, `{"status":"stopped","exitstatus":"OK"}`)
		case strings.Contains(p, "/tasks/") && strings.HasSuffix(p, "/log"):
			data(w, `[{"n":1,"t":"TASK OK"}]`)
		default:
			return false
		}
		return true
	})
	sum := sha256.Sum256(pve.Certificate().Raw)
	cluster := idFrom(f.call(admin, "POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "pve-secret",
		"fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)

	// Only administrators provision.
	f.call(f.operator, "GET", "/api/proxmox-provisioning/steps", nil, 403)
	f.call(f.operator, "POST", "/api/proxmox/"+cluster+"/provision", map[string]any{"kind": "qemu", "dryRun": true}, 403)

	// Settings: where guests report, and the naming pattern.
	var settings struct{ Version int }
	f.decode(f.call(admin, "GET", "/api/proxmox-provisioning/settings", nil, 200), &settings)
	f.call(admin, "PUT", "/api/proxmox-provisioning/settings", map[string]any{"namingPattern": "{{role}}-{{node}}", "coreUrl": "https://wmi.example.org", "version": settings.Version}, 200)

	// A step with a secret parameter, and a profile using it.
	step := idFrom(f.call(admin, "POST", "/api/proxmox-provisioning/steps", map[string]any{"name": "motd", "kind": "typed", "runsOn": "guest",
		"apply": "echo {{greeting|q}} {{token}} > /etc/motd", "check": "grep -q {{greeting|q}} /etc/motd",
		"params": []map[string]any{{"name": "token", "label": "Token", "type": "secret"}}}, 200))
	f.call(admin, "POST", "/api/proxmox-provisioning/steps", map[string]any{"name": "bad", "kind": "nope", "runsOn": "guest", "apply": "true"}, 400)
	profile := idFrom(f.call(admin, "POST", "/api/proxmox-provisioning/profiles", map[string]any{"name": "baseline",
		"variables": []map[string]any{{"name": "greeting", "value": "hello"}},
		"steps":     []map[string]any{{"step": step, "values": []map[string]any{{"name": "token", "value": "tok-s3cret", "secret": true}}}}}, 200))
	listed := string(f.call(admin, "GET", "/api/proxmox-provisioning/profiles", nil, 200))
	if strings.Contains(listed, "tok-s3cret") || !strings.Contains(listed, `"set":true`) {
		t.Fatalf("profiles %s", listed)
	}
	var dry struct {
		Script  string
		Missing []string
	}
	f.decode(f.call(admin, "POST", "/api/proxmox-provisioning/profiles/"+profile+"/dry-run", map[string]any{"guest": map[string]any{"name": "web-1", "vmid": 120, "node": "pve1", "role": "qemu"}}, 200), &dry)
	if !strings.Contains(dry.Script, "echo 'hello' ******** > /etc/motd") || strings.Contains(dry.Script, "tok-s3cret") {
		t.Fatalf("dry run %s", dry.Script)
	}
	// An override never unmasks a secret: the value stays secret whatever
	// replaces it, and built-in names cannot be overridden.
	dryWith := func(overrides []map[string]any, want int) string {
		var out struct{ Script string }
		body := f.call(admin, "POST", "/api/proxmox-provisioning/profiles/"+profile+"/dry-run", map[string]any{"guest": map[string]any{"name": "web-1", "vmid": 120, "node": "pve1", "role": "qemu"}, "overrides": overrides}, want)
		if want == 200 {
			f.decode(body, &out)
		}
		return out.Script
	}
	if s := dryWith([]map[string]any{{"name": "token", "value": "plain-text"}, {"name": "greeting", "value": "hi"}}, 200); strings.Contains(s, "plain-text") || strings.Contains(s, "tok-s3cret") || !strings.Contains(s, "echo 'hi' ******** > /etc/motd") {
		t.Fatalf("override unmasked a secret: %s", s)
	}
	dryWith([]map[string]any{{"name": "guest.name", "value": "x"}}, 400)
	dryWith([]map[string]any{{"name": "a b", "value": "x"}}, 400)
	var versions []struct{ Version int }
	f.decode(f.call(admin, "GET", "/api/proxmox-provisioning/profiles/"+profile+"/versions", nil, 200), &versions)
	if len(versions) != 1 {
		t.Fatalf("versions %+v", versions)
	}

	// The export leaves secrets out, and imports again under a new name.
	exported := string(f.call(admin, "GET", "/api/proxmox-provisioning/profiles/"+profile+"/export", nil, 200))
	if strings.Contains(exported, "tok-s3cret") || !strings.Contains(exported, "step: motd") {
		t.Fatalf("export %s", exported)
	}
	f.call(admin, "POST", "/api/proxmox-provisioning/import", map[string]any{"yaml": strings.Replace(exported, "name: baseline", "name: baseline-copy", 1)}, 200)
	f.call(admin, "POST", "/api/proxmox-provisioning/import", map[string]any{"yaml": "not: a profile"}, 400)
	// Replacing a step needs the reviewed version; the change is audited
	// with its diff.
	changed := strings.Replace(strings.Replace(exported, "name: baseline", "name: baseline-copy", 1), "/etc/motd", "/etc/issue", -1)
	var preview struct {
		Changes []struct {
			Step    string
			Version int
		}
	}
	f.decode(f.call(admin, "POST", "/api/proxmox-provisioning/import", map[string]any{"yaml": changed, "replace": true, "preview": true}, 200), &preview)
	if len(preview.Changes) != 1 || preview.Changes[0].Step != "motd" {
		t.Fatalf("preview %+v", preview)
	}
	f.call(admin, "POST", "/api/proxmox-provisioning/import", map[string]any{"yaml": changed, "replace": true}, 409)
	f.call(admin, "POST", "/api/proxmox-provisioning/import", map[string]any{"yaml": changed, "replace": true, "versions": map[string]int{"motd": preview.Changes[0].Version}}, 200)
	var diffs int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='proxmox.provisioning.step.save' AND details::text LIKE '%/etc/issue%'`).Scan(&diffs)
	if diffs != 1 {
		t.Fatalf("step change audited %d times with its diff", diffs)
	}
	// Put the step back for the rest of the test.
	var back struct {
		Changes []struct{ Version int }
	}
	f.decode(f.call(admin, "POST", "/api/proxmox-provisioning/import", map[string]any{"yaml": exported, "replace": true, "preview": true}, 200), &back)
	f.call(admin, "POST", "/api/proxmox-provisioning/import", map[string]any{"yaml": exported, "replace": true, "versions": map[string]int{"motd": back.Changes[0].Version}}, 200)

	// The address registry gives the next free pool address and refuses a
	// network that overlaps.
	network := idFrom(f.call(admin, "POST", "/api/proxmox-provisioning/networks", map[string]any{"name": "lab", "cidr": "10.0.0.0/24", "gateway": "10.0.0.1",
		"dns": []string{"10.0.0.2"}, "reserved": []string{"10.0.0.1-10.0.0.9"}, "pools": []string{"10.0.0.100-10.0.0.101"}, "bridge": "vmbr1"}, 200))
	f.call(admin, "POST", "/api/proxmox-provisioning/networks", map[string]any{"name": "overlap", "cidr": "10.0.0.128/25"}, 409)
	f.call(admin, "POST", "/api/proxmox-provisioning/networks/"+network+"/addresses", map[string]any{"address": "10.0.0.1", "note": "gateway"}, 409)

	// Plan, then create, a virtual machine from the template.
	create := map[string]any{"kind": "qemu", "template": 9000, "node": "pve1", "storage": "local-lvm", "cores": 2, "memoryMiB": 2048, "diskGiB": 20,
		"ipMode": "pool", "network": network, "tags": []string{"web"}, "sshKeys": []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5 admin@example.org"}, "start": true}
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", map[string]any{"kind": "qemu", "template": 100, "node": "pve1", "storage": "local-lvm", "cores": 2, "memoryMiB": 2048, "dryRun": true}, 400)
	var plan struct {
		Name, Address string
		Actions       []string
	}
	dryCreate := map[string]any{"dryRun": true}
	for k, v := range create {
		dryCreate[k] = v
	}
	f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", dryCreate, 200), &plan)
	// A backup job that lists guests gets the new one; one for every guest
	// covers it already; an unknown one is refused before anything is made.
	for job, want := range map[string]string{"backup-nightly": "Add the guest to backup job backup-nightly", "backup-all": "backs up every guest"} {
		withJob := map[string]any{"backupJob": job}
		for k, v := range dryCreate {
			withJob[k] = v
		}
		var jp struct{ Actions []string }
		f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", withJob, 200), &jp)
		if !strings.Contains(strings.Join(jp.Actions, "\n"), want) {
			t.Fatalf("%s: %v", job, jp.Actions)
		}
		if job == "backup-all" {
			withJob["backupJob"] = "backup-gone"
			f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", withJob, 400)
		}
	}
	// The gateway must be inside the network.
	badGateway := map[string]any{"gateway": "10.0.1.1"}
	for k, v := range dryCreate {
		if k != "gateway" {
			badGateway[k] = v
		}
	}
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", badGateway, 400)
	if plan.Name != "qemu-pve1" || plan.Address != "10.0.0.100/24" || len(plan.Actions) < 3 {
		t.Fatalf("plan %+v", plan)
	}
	mu.Lock()
	if len(calls) != 0 {
		t.Fatalf("a dry run changed Proxmox: %v", calls)
	}
	mu.Unlock()
	// Stage 8: the plan route answers the same plan, creates nothing and is
	// for administrators.
	var plan2 struct {
		Name, Address, Fingerprint string
		Summary                    []string
	}
	f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision/plan", create, 200), &plan2)
	if plan2.Name != plan.Name || plan2.Address != plan.Address || len(plan2.Fingerprint) != 64 || !strings.Contains(strings.Join(plan2.Summary, "\n"), "Address: 10.0.0.100/24") {
		t.Fatalf("plan route %+v, dry run %+v", plan2, plan)
	}
	f.call(f.operator, "POST", "/api/proxmox/"+cluster+"/provision/plan", create, 403)
	// A Flow's call is the in-process API with the person in its context: no
	// session, so no recent sign-in. Without the Approval mark it is refused
	// for that; with it, a non-internal Expose is still refused.
	flowCall := func(ctx context.Context, body map[string]any) (int, string) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/api/proxmox/"+cluster+"/provision", bytes.NewReader(b)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.app.Flows.WMI.API.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	var adminID string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&adminID)
	asAdmin := platform.WithFlowRun(platform.WithUser(f.ctx, platform.User{ID: adminID, Username: "inc-admin", Role: "admin"}), "flow-1")
	withConfirm := map[string]any{"confirm": "qemu-pve1"}
	for k, v := range create {
		withConfirm[k] = v
	}
	if code, _ := flowCall(asAdmin, withConfirm); code != 403 {
		t.Fatalf("a Flow without an Approval created a guest: %d", code)
	}
	exposed := map[string]any{"expose": map[string]any{"mode": "public", "plugin": "example.proxy", "hostname": "x.example.com", "port": 80, "note": "A public test site"}}
	for k, v := range withConfirm {
		exposed[k] = v
	}
	// Stage 8 review M1: the approver must be another active administrator.
	var second struct{ ID string }
	f.decode(f.call(admin, "POST", "/api/users", map[string]string{"username": "inc-admin2", "password": "inc-admin2-password", "role": "admin"}, 201), &second)
	var operatorID string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='inc-operator'`).Scan(&operatorID)
	stepBy := func(id, fp string) context.Context {
		return platform.WithApprovedStep(asAdmin, platform.ApprovedStepInfo{By: "approver", ByID: id, Fingerprint: fp})
	}
	if code, body := flowCall(stepBy(second.ID, plan2.Fingerprint), exposed); code != 403 || !strings.Contains(body, "internal only") {
		t.Fatalf("a Flow published a guest: %d %s", code, body)
	}
	for who, id := range map[string]string{"the run's own person": adminID, "an operator": operatorID, "nobody": "0b7c6f1e-2a4d-4e8f-9c1a-3d5e7f9a1b2c"} {
		if code, body := flowCall(stepBy(id, plan2.Fingerprint), withConfirm); code != 403 || !strings.Contains(body, "approved") {
			t.Fatalf("approved by %s: %d %s", who, code, body)
		}
	}
	// M2: the Approval covers the plan it showed; any other plan refuses.
	bigger := map[string]any{"cores": 4}
	for k, v := range withConfirm {
		if k != "cores" {
			bigger[k] = v
		}
	}
	if code, body := flowCall(stepBy(second.ID, plan2.Fingerprint), bigger); code != 409 || !strings.Contains(body, "changed since it was approved") {
		t.Fatalf("a changed plan ran: %d %s", code, body)
	}
	if code, _ := flowCall(stepBy(second.ID, strings.Repeat("0", 64)), withConfirm); code != 409 {
		t.Fatalf("another fingerprint ran: %d", code)
	}
	mu.Lock()
	if len(calls) != 0 {
		t.Fatalf("planning changed Proxmox: %v", calls)
	}
	mu.Unlock()
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", create, 400)
	create["confirm"] = "qemu-pve1"
	create["backupJob"] = "backup-nightly"
	var job struct{ ID string }
	f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", create, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("create %+v", j)
	}
	mu.Lock()
	joined := strings.Join(calls, "\n")
	mu.Unlock()
	for _, want := range []string{"POST /nodes/pve1/qemu/9000/clone ", "newid=120", "POST /nodes/pve1/qemu/120/config ", "ipconfig0=ip%3D10.0.0.100%2F24%2Cgw%3D10.0.0.1",
		"net0=virtio%2Cbridge%3Dvmbr1", "nameserver=10.0.0.2", "PUT /nodes/pve1/qemu/120/resize ", "POST /nodes/pve1/qemu/120/status/start ",
		"PUT /cluster/backup/backup-nightly digest=0123456789abcdef0123456789abcdef01234567&vmid=100%2C101%2C120"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Proxmox was not asked %q:\n%s", want, joined)
		}
	}
	// Stage 8 review L2: the backup job change is audited with before and
	// after, as its own form's.
	var jobAudit string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='proxmox.backupjob.save' ORDER BY id DESC LIMIT 1`).Scan(&jobAudit)
	if !strings.Contains(jobAudit, `"before"`) || !strings.Contains(jobAudit, "120") {
		t.Fatalf("backup job audit %q", jobAudit)
	}
	var addresses struct {
		Addresses []struct {
			Address string
			VMID    int
		}
		NextFree string
	}
	f.decode(f.call(admin, "GET", "/api/proxmox-provisioning/networks/"+network+"/addresses", nil, 200), &addresses)
	if len(addresses.Addresses) != 1 || addresses.Addresses[0].VMID != 120 || addresses.NextFree != "10.0.0.101" {
		t.Fatalf("addresses %+v", addresses)
	}
	var made []struct {
		Status    string
		Bootstrap struct{ State string }
	}
	f.decode(f.call(admin, "GET", "/api/proxmox/"+cluster+"/provisions", nil, 200), &made)
	if len(made) != 1 || made[0].Status != "succeeded" || made[0].Bootstrap.State != "" {
		t.Fatalf("provisions %+v", made)
	}
	// A network with addresses cannot be removed.
	f.call(admin, "DELETE", "/api/proxmox-provisioning/networks/"+network, nil, 409)

	// A bootstrap command for a guest: its script is fetched once, holds the
	// secret, and its reports fill the guest's checklist.
	// A hand-made token names a cluster and a guest it has.
	f.call(admin, "POST", "/api/proxmox-provisioning/bootstrap", map[string]any{"profile": profile, "guest": map[string]any{"name": "web", "vmid": 100}}, 400)
	f.call(admin, "POST", "/api/proxmox-provisioning/bootstrap", map[string]any{"profile": profile, "integration": cluster, "guest": map[string]any{"name": "web", "vmid": 999}}, 400)
	var b struct{ ID, URL, Command string }
	f.decode(f.call(admin, "POST", "/api/proxmox-provisioning/bootstrap", map[string]any{"profile": profile, "integration": cluster,
		"guest": map[string]any{"name": "web", "vmid": 100, "node": "pve9", "role": "lxc"}}, 200), &b)
	if !strings.HasPrefix(b.URL, "https://wmi.example.org/hooks/proxmox-bootstrap/") || !strings.Contains(b.Command, b.URL) {
		t.Fatalf("bootstrap %+v", b)
	}
	// As if that guest had been made with this script and never asked for it:
	// after a while its page and the list of creations say so.
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_provisions SET token_id=$1`, b.ID)
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_bootstrap_tokens SET provision_id=(SELECT id FROM proxmox_provisions LIMIT 1) WHERE id::text=$1`, b.ID)
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_guest_profiles(id,integration_id,vmid,profile_id,profile_version,token_id) VALUES($1::uuid,$2,100,$3,1,$1::uuid)`, b.ID, cluster, profile)
	var onboard struct{ Bootstrap struct{ State string } }
	for _, want := range []string{"waiting", "notFetched"} {
		f.decode(f.call(admin, "GET", "/api/proxmox/"+cluster+"/guests/100/onboarding", nil, 200), &onboard)
		f.decode(f.call(admin, "GET", "/api/proxmox/"+cluster+"/provisions", nil, 200), &made)
		if onboard.Bootstrap.State != want || made[0].Bootstrap.State != want {
			t.Fatalf("want %s: %+v %+v", want, onboard, made)
		}
		f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_provisions SET finished_at=now()-interval '20 minutes'`)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_bootstrap_tokens SET provision_id=NULL WHERE id::text=$1`, b.ID)
	f.app.Proxmox.DB.Exec(f.ctx, `DELETE FROM proxmox_guest_profiles`)
	// The test server stands in for Core's public address.
	hookURL := f.srv.URL + strings.TrimPrefix(b.URL, "https://wmi.example.org")
	get := func(want int) string {
		res, err := http.Get(hookURL)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("fetch %d %s", res.StatusCode, body)
		}
		return string(body)
	}
	// A script that could not be made was not given out: the reason is kept,
	// and the same address works once it is fixed.
	var snapshot string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT snapshot::text FROM proxmox_bootstrap_tokens WHERE id::text=$1`, b.ID).Scan(&snapshot)
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_bootstrap_tokens SET snapshot=jsonb_set(snapshot,'{steps}','{}') WHERE id::text=$1`, b.ID)
	get(409)
	var fetchError string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT fetch_error FROM proxmox_bootstrap_tokens WHERE id::text=$1`, b.ID).Scan(&fetchError)
	if !strings.Contains(fetchError, "step that is gone") {
		t.Fatalf("fetch error %q", fetchError)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_bootstrap_tokens SET snapshot=$2::jsonb WHERE id::text=$1`, b.ID, snapshot)
	script := get(200)
	if !strings.Contains(script, "tok-s3cret") || !strings.Contains(script, "wmi_step 1 'motd' yes") {
		t.Fatalf("script %s", script)
	}
	get(410)
	// The node and kind came from the cluster, not the request.
	var node, role string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT guest->>'node',guest->>'role' FROM proxmox_bootstrap_tokens WHERE id::text=$1`, b.ID).Scan(&node, &role)
	if node != "pve1" || role != "qemu" {
		t.Fatalf("guest values from the request: %s %s", node, role)
	}
	// Reports carry the token in a header, never in the address.
	if strings.Contains(script, "proxmox-bootstrap/"+path.Base(b.URL)+"/report") || !strings.Contains(script, "X-WMI-Bootstrap") {
		t.Fatalf("report token on the command line: %s", script)
	}
	report := func(token string, form url.Values) int {
		req, _ := http.NewRequest("POST", f.srv.URL+"/hooks/proxmox-bootstrap/report", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-WMI-Bootstrap", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	token := path.Base(b.URL)
	if code := report(token, url.Values{"step": {"1"}, "name": {"forged"}, "status": {"failed"}, "output": {"grep: /etc/motd"}}); code != 200 {
		t.Fatalf("report %d", code)
	}
	if code := report(token, url.Values{"step": {"1"}, "status": {"rm -rf"}}); code != 400 {
		t.Fatalf("bad report %d", code)
	}
	if code := report(token, url.Values{"step": {"7"}, "status": {"pass"}}); code != 400 {
		t.Fatalf("report of a step that was not rendered %d", code)
	}
	if code := report("not-a-token", url.Values{"step": {"1"}, "status": {"pass"}}); code != 404 {
		t.Fatalf("report without the token %d", code)
	}
	var state struct {
		Checks []struct{ Name, Status string }
	}
	f.decode(f.call(admin, "GET", "/api/proxmox-provisioning/bootstrap/"+b.ID, nil, 200), &state)
	if len(state.Checks) != 1 || state.Checks[0].Status != "failed" || state.Checks[0].Name != "motd" {
		t.Fatalf("state %+v", state)
	}
	// The last report spends the token: later ones are refused.
	if code := report(token, url.Values{"step": {"0"}, "status": {"failed"}}); code != 200 {
		t.Fatalf("final report %d", code)
	}
	if code := report(token, url.Values{"step": {"1"}, "status": {"pass"}}); code != 409 {
		t.Fatalf("report after the end %d", code)
	}

	// Adopting: checks alone mark nothing managed; one operation at a time.
	serverID := "6f1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11"
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO inventory_assets(id,key,kind,source,source_ref,name,fingerprint) VALUES
 ('7a1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11','server:web','server','servers',$1,'web','\x00'),
 ('8a1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11','proxmox-guest:'||$2||'/100','proxmox-guest','proxmox','100','web','\x00')
 ON CONFLICT (key) DO UPDATE SET source_ref=EXCLUDED.source_ref`, serverID, cluster); err != nil {
		t.Fatal(err)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE inventory_assets SET merged_into='7a1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11' WHERE key='proxmox-guest:'||$1||'/100'`, cluster)
	ran := 0
	f.app.Proxmox.HostRun = func(ctx context.Context, server, script string, timeout int) (int, string, error) {
		ran++
		if server != serverID {
			t.Errorf("ran on %s", server)
		}
		return 0, "ok", nil
	}
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/guests/100/adopt", map[string]any{"profile": profile}, 200)
	var bound int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM proxmox_guest_profiles WHERE vmid=100`).Scan(&bound)
	if ran != 1 || bound != 0 {
		t.Fatalf("checks only: ran %d, bound %d", ran, bound)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,status,requested_by,created_at) VALUES('9a1f0c1e-3c55-4a8e-9a4e-2f7f1d1c0a11',$1,'pve1',100,'qemu','web','shutdown','running','x',now())`, cluster)
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/guests/100/adopt", map[string]any{"profile": profile}, 409)
	if ran != 1 {
		t.Fatalf("adopt ran beside another operation")
	}

	// The audit names what was done, never the secret.
	var leaked int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'proxmox.provisioning.%' AND (details::text LIKE '%tok-s3cret%' OR resource LIKE '%tok-s3cret%')`).Scan(&leaked)
	var created int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='proxmox.provisioning.create'`).Scan(&created)
	if leaked != 0 || created != 1 {
		t.Fatalf("audit: leaked %d, created %d", leaked, created)
	}

	// Console Login: a random password goes to Proxmox and into the guest's
	// break-glass password, and nowhere else.
	reveal := func(want int) (out struct{ Account, Password string }) {
		body := f.call(admin, "POST", "/api/proxmox/"+cluster+"/guests/120/break-glass", map[string]any{"reason": "The network is down"}, want)
		if want == 200 {
			f.decode(body, &out)
		}
		return out
	}
	reveal(404)
	if strings.Contains(joined, "password") {
		t.Fatalf("a password nobody asked for:\n%s", joined)
	}
	makeGuest := func(body map[string]any, wantState string) string {
		t.Helper()
		for k, v := range map[string]any{"node": "pve1", "storage": "local-lvm", "cores": 1, "memoryMiB": 512, "ipMode": "dhcp", "consoleLogin": true, "confirm": body["name"]} {
			body[k] = v
		}
		var p struct{ Actions, Summary []string }
		f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision/plan", body, 200), &p)
		if !strings.Contains(strings.Join(p.Actions, "\n"), "random password") || !strings.Contains(strings.Join(p.Summary, "\n"), "Console login: yes") {
			t.Fatalf("plan %+v", p)
		}
		mu.Lock()
		before := len(calls)
		mu.Unlock()
		f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/provision", body, 202), &job)
		if j := waitJob(t, f.call, admin, job.ID); j.State != wantState {
			t.Fatalf("create %+v", j)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, c := range calls[before:] {
			form, _ := url.ParseQuery(c[strings.LastIndex(c, " ")+1:])
			if pw := form.Get("cipassword") + form.Get("password"); pw != "" {
				return pw
			}
		}
		return ""
	}
	pw := makeGuest(map[string]any{"kind": "qemu", "template": 9000, "name": "web-console"}, "succeeded")
	if got := reveal(200); len(pw) != 24 || got.Password != pw || got.Account != "ops" {
		t.Fatalf("virtual machine: %d characters, account %q", len(pw), got.Account)
	}
	pw2 := makeGuest(map[string]any{"kind": "lxc", "osTemplate": "local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst", "name": "ct-console"}, "succeeded")
	if got := reveal(200); pw2 == pw || got.Password != pw2 || got.Account != "root" {
		t.Fatalf("container: account %q", got.Account)
	}
	var shownIn int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM audit a WHERE position($1 in a::text)>0)+(SELECT count(*) FROM jobs j WHERE position($1 in j::text)>0)
 +(SELECT count(*) FROM proxmox_provisions p WHERE position($1 in p::text)>0)+(SELECT count(*) FROM proxmox_breakglass b WHERE position($1 in b::text)>0)`, pw2).Scan(&shownIn)
	if shownIn != 0 {
		t.Fatalf("the password is readable in %d records", shownIn)
	}
	// A guest Proxmox refused to make leaves no password behind.
	makeGuest(map[string]any{"kind": "lxc", "osTemplate": "local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst", "name": "refused"}, "failed")
	reveal(404)
	// Neither does one that was made and then refused its configuration.
	mu.Lock()
	refuseConfig = true
	mu.Unlock()
	if pw := makeGuest(map[string]any{"kind": "qemu", "template": 9000, "name": "web-unset"}, "failed"); pw == "" {
		t.Fatal("the configuration was never sent")
	}
	reveal(404)
}
