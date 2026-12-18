package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// captureOutput is what the capture script prints for files.
func captureOutput(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	tw := tar.NewWriter(z)
	man := []string{}
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
		sum := sha256.Sum256([]byte(body))
		// sha256sum names the files as the script lists them: absolute.
		man = append(man, hex.EncodeToString(sum[:])+"  /"+name)
	}
	tw.Close()
	z.Close()
	return "WMI-MANIFEST\n" + strings.Join(man, "\n") + "\nWMI-ARCHIVE\n" + base64.StdEncoding.EncodeToString(buf.Bytes()) + "\nWMI-END\n"
}

// TestProxmoxAdministration covers Phase 5 against a simulated Proxmox VE:
// backup jobs, node power, access and token hygiene with rotation, host
// configuration captures with drift, reveal and drill, the notification
// webhook, and the administration settings.
func TestProxmoxAdministration(t *testing.T) {
	incidentFixtureFor = 10 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	admin := f.admin
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() { stopWorker(); <-workerDone })
	f.app.Proxmox.Poll = 20 * time.Millisecond

	var mu sync.Mutex
	calls := []string{}
	forms := map[string]url.Values{}
	jobs := `[{"id":"backup-daily","schedule":"02:00","storage":"nfs-backups","mode":"snapshot","vmid":"100","enabled":1},{"id":"bad id;","schedule":"x"}]`
	data := func(w http.ResponseWriter, v any) { fmt.Fprintf(w, `{"data":%s}`, v) }
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret|wemanageit@pve!wmi-*", func(w http.ResponseWriter, r *http.Request) bool {
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "GET" {
			r.ParseForm()
			calls = append(calls, r.Method+" "+p)
			forms[r.Method+" "+p] = r.Form
		}
		switch {
		case p == "/cluster/backup" && r.Method == "GET":
			data(w, jobs)
		case p == "/cluster/backup/backup-daily" && r.Method == "GET":
			data(w, `{"id":"backup-daily","schedule":"02:00","storage":"nfs-backups","mode":"snapshot","vmid":"100,101"}`)
		case strings.HasPrefix(p, "/cluster/backup"):
			data(w, `null`)
		case strings.HasSuffix(p, "/vzdump"):
			data(w, `"UPID:pve1:1:2:3:vzdump::root@pam:"`)
		case strings.Contains(p, "/tasks/") && strings.HasSuffix(p, "/status"):
			data(w, `{"status":"stopped","exitstatus":"OK"}`)
		case strings.Contains(p, "/tasks/"):
			data(w, `[]`)
		case p == "/access/users":
			data(w, `[{"userid":"wemanageit@pve","enable":1,"tokens":[{"tokenid":"ops","privsep":1,"expire":0},{"tokenid":"ci","privsep":0,"expire":0}]},
 {"userid":"root@pam","enable":1,"tokens":[{"tokenid":"old","privsep":1,"expire":1}]},{"userid":"bad user","enable":1}]`)
		case p == "/access/acl":
			data(w, `[{"path":"/","type":"token","ugid":"wemanageit@pve!ops","roleid":"PVEAuditor","propagate":1},{"path":"/","type":"user","ugid":"wemanageit@pve","roleid":"Administrator","propagate":1}]`)
		case p == "/access/tfa", p == "/access/groups", p == "/access/roles", p == "/access/domains":
			data(w, `[]`)
		case p == "/access/users/wemanageit@pve/token/ops" && r.Method == "GET":
			data(w, `{"privsep":1,"expire":0}`)
		case strings.HasPrefix(p, "/access/users/wemanageit@pve/token/wmi-") && r.Method == "POST":
			data(w, `{"full-tokenid":"wemanageit@pve!new","value":"new-secret"}`)
		case strings.HasPrefix(p, "/access/users/") && strings.Contains(p, "/token/") && r.Method == "POST":
			data(w, `{"full-tokenid":"wemanageit@pve!ci2","value":"shown-once"}`)
		case strings.HasPrefix(p, "/access/"):
			data(w, `null`)
		case strings.HasPrefix(p, "/cluster/notifications/"):
			data(w, `null`)
		case strings.HasSuffix(p, "/status") && strings.HasPrefix(p, "/nodes/") && r.Method == "POST":
			data(w, `null`)
		case p == "/cluster/ha/resources":
			data(w, `[{"sid":"vm:100"}]`)
		case p == "/nodes/pve1/qemu" && r.Method == "GET":
			data(w, `[{"vmid":100,"status":"running"}]`)
		case p == "/nodes/pve2/lxc" && r.Method == "GET":
			data(w, `[{"vmid":101,"status":"stopped"}]`)
		case (p == "/nodes/pve1/lxc" || p == "/nodes/pve2/qemu") && r.Method == "GET":
			data(w, `[]`)
		default:
			return false
		}
		return true
	})
	sum := sha256.Sum256(pve.Certificate().Raw)
	cluster := idFrom(f.call(admin, "POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "pve-secret",
		"fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)
	base := "/api/proxmox/" + cluster
	joined := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(calls, "\n") }
	form := func(k string) url.Values { mu.Lock(); defer mu.Unlock(); return forms[k] }

	// Backup jobs: a name Proxmox should not send is dropped; a job needs a
	// backup storage and known guests; removal needs the ID typed.
	list := string(f.call(admin, "GET", base+"/backup-jobs", nil, 200))
	if !strings.Contains(list, `"id":"backup-daily"`) || strings.Contains(list, "bad id") {
		t.Fatalf("jobs %s", list)
	}
	f.call(admin, "POST", base+"/backup-jobs", map[string]any{"id": "nightly", "schedule": "03:00", "storage": "local-lvm", "vmids": []int{100}}, 400)
	f.call(admin, "POST", base+"/backup-jobs", map[string]any{"id": "nightly", "schedule": "03:00", "storage": "nfs-backups", "vmids": []int{4242}}, 400)
	f.call(admin, "POST", base+"/backup-jobs", map[string]any{"id": "nightly", "schedule": "03:00", "storage": "nfs-backups", "vmids": []int{100}, "comment": "a\nb"}, 400)
	f.call(admin, "POST", base+"/backup-jobs", map[string]any{"id": "nightly", "schedule": "03:00", "storage": "nfs-backups", "vmids": []int{100}, "retention": "keep-last=3", "enabled": true}, 200)
	if v := form("POST /cluster/backup"); v.Get("id") != "nightly" || v.Get("vmid") != "100" || v.Get("prune-backups") != "keep-last=3" {
		t.Fatalf("job form %v", v)
	}
	f.call(admin, "PUT", base+"/backup-jobs/nightly", map[string]any{"schedule": "04:00", "storage": "nfs-backups", "all": true, "exclude": []int{101}}, 200)
	if v := form("PUT /cluster/backup/nightly"); v.Get("all") != "1" || !strings.Contains(v.Get("delete"), "vmid") {
		t.Fatalf("job change %v", v)
	}
	f.call(admin, "DELETE", base+"/backup-jobs/nightly", map[string]any{"confirm": "wrong"}, 400)
	f.call(admin, "DELETE", base+"/backup-jobs/nightly", map[string]any{"confirm": "nightly"}, 200)
	var job struct{ ID string }
	f.decode(f.call(admin, "POST", base+"/backup-jobs/backup-daily/run", nil, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
		t.Fatalf("run %+v", j)
	}
	// Guest 100 is on pve1 and 101 on pve2: vzdump runs on each.
	if j := joined(); !strings.Contains(j, "POST /nodes/pve1/vzdump") || !strings.Contains(j, "POST /nodes/pve2/vzdump") {
		t.Fatalf("vzdump calls:\n%s", j)
	}

	// Node power: refused while guests run, unless forced with a reason.
	f.call(admin, "POST", base+"/nodes/pve1/power", map[string]any{"action": "reboot", "confirm": "pve1"}, 409)
	f.call(admin, "POST", base+"/nodes/pve1/power", map[string]any{"action": "reboot", "confirm": "pve1", "force": true, "reason": "short"}, 400)
	f.call(admin, "POST", base+"/nodes/pve2/power", map[string]any{"action": "halt", "confirm": "pve2"}, 400)
	f.call(admin, "POST", base+"/nodes/pve2/power", map[string]any{"action": "shutdown", "confirm": "pve2"}, 200)
	// Regression (PX5 review): a forced power change goes through the
	// reboot guards too. pve2 was just shut down, so pve1 waits, and the
	// change was recorded as an operation the guards see.
	f.call(admin, "POST", base+"/nodes/pve1/power", map[string]any{"action": "reboot", "confirm": "pve1", "force": true, "reason": "kernel panic recovery"}, 409)
	var powerOps int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM proxmox_operations WHERE action='node-power' AND target='pve2' AND status='succeeded'`).Scan(&powerOps)
	if powerOps != 1 {
		t.Fatalf("power operations %d", powerOps)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_operations SET finished_at=finished_at-interval '1 hour' WHERE action='node-power'`)
	// Forced, the HA guest on pve1 is flagged in the record.
	f.call(admin, "POST", base+"/nodes/pve1/power", map[string]any{"action": "reboot", "confirm": "pve1", "force": true, "reason": "kernel panic recovery"}, 200)
	var haFlag string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT options->>'ha' FROM proxmox_operations WHERE action='node-power' AND target='pve1'`).Scan(&haFlag)
	if haFlag != "[100]" {
		t.Fatalf("ha flag %q", haFlag)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_operations SET finished_at=finished_at-interval '1 hour' WHERE action='node-power'`)

	// Access: tokens are flagged; WeManageIt's own token cannot be revoked;
	// a new token's secret is answered once and not audited.
	var acc struct {
		Own    string
		Tokens []struct {
			ID    string
			Flags []string
			Own   bool
		}
		Users []struct{ ID string }
	}
	f.decode(f.call(admin, "GET", base+"/access", nil, 200), &acc)
	flags := map[string]string{}
	for _, tk := range acc.Tokens {
		flags[tk.ID] = strings.Join(tk.Flags, ",")
	}
	if acc.Own != "wemanageit@pve!ops" || len(acc.Users) != 2 || flags["wemanageit@pve!ci"] != "no-expiry,full-user-rights,wide-role" ||
		flags["root@pam!old"] != "expired,root" || flags["wemanageit@pve!ops"] != "no-expiry" {
		t.Fatalf("access %+v %v", acc, flags)
	}
	f.call(admin, "DELETE", base+"/access/users/wemanageit@pve/tokens/ops", map[string]any{"confirm": "wemanageit@pve!ops"}, 409)
	f.call(admin, "DELETE", base+"/access/users/wemanageit@pve/tokens/ci", map[string]any{"confirm": "wemanageit@pve!ci"}, 200)
	made := string(f.call(admin, "POST", base+"/access/users/wemanageit@pve/tokens", map[string]any{"name": "ci2", "expireDays": 30, "privsep": true}, 200))
	if !strings.Contains(made, `"secret":"shown-once"`) {
		t.Fatalf("token %s", made)
	}
	var leaked int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE details::text LIKE '%shown-once%' OR details::text LIKE '%new-secret%'`).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("a token secret was audited")
	}
	// Rotation: a new token, its permissions copied, tested, swapped in, the
	// old one removed; WeManageIt then works with the new token.
	f.call(admin, "POST", base+"/rotate-token", map[string]any{"confirm": "lab"}, 400)
	var rot struct {
		Token   string
		Steps   []string
		Warning string
	}
	f.decode(f.call(admin, "POST", base+"/rotate-token", map[string]any{"confirm": "wemanageit@pve!ops", "expireDays": 90}, 200), &rot)
	if !strings.HasPrefix(rot.Token, "wemanageit@pve!wmi-") || len(rot.Steps) != 5 || rot.Warning != "" {
		t.Fatalf("rotate %+v", rot)
	}
	if v := form("PUT /access/acl"); v.Get("roles") != "PVEAuditor" || v.Get("tokens") != rot.Token {
		t.Fatalf("acl copy %v", v)
	}
	if !strings.Contains(joined(), "DELETE /access/users/wemanageit@pve/token/ops") {
		t.Fatalf("old token kept:\n%s", joined())
	}
	f.call(admin, "GET", base+"/backup-jobs", nil, 200)

	// Host configuration: captured through the node's agent, kept sealed,
	// compared for drift, revealed with a reason, drilled.
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `INSERT INTO proxmox_provision_settings(id,node_servers,core_url,tenant_id) VALUES(gen_random_uuid(),jsonb_build_object('pve1',$1::text),'https://core.example.com',1)
 ON CONFLICT (tenant_id) DO UPDATE SET node_servers=excluded.node_servers,core_url=excluded.core_url`, f.env); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"etc/pve/storage.cfg": "dir: local\n", "etc/network/interfaces": "auto lo\n", "etc/hostname": "pve1\n", "etc/pve/priv/token.cfg": "wemanageit@pve!ops secret-value\n"}
	var hostMu sync.Mutex
	// Regression (PX5 review): before any root command the agent must run
	// on the node it is mapped to; the old node-name key was migrated to
	// this cluster.
	f.app.Proxmox.HostRun = func(ctx context.Context, server, script string, timeout int) (int, string, error) {
		if strings.HasPrefix(script, "hostname -s") {
			return 0, "pve2\n0123456789abcdef0123456789abcdef\n", nil
		}
		t.Errorf("ran %q on the wrong host", script)
		return 0, "", nil
	}
	f.decode(f.call(admin, "POST", base+"/host-backups/pve1", nil, 202), &job)
	if j := waitJob(t, f.call, admin, job.ID); j.State != "failed" || !strings.Contains(j.Output, "runs on pve2") {
		t.Fatalf("wrong host %+v", j)
	}
	var migrated string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT node_servers->>($1::text||'/pve1') FROM proxmox_provision_settings`, cluster).Scan(&migrated)
	if migrated != f.env {
		t.Fatalf("node agents not migrated: %q", migrated)
	}
	f.app.Proxmox.HostRun = func(ctx context.Context, server, script string, timeout int) (int, string, error) {
		hostMu.Lock()
		defer hostMu.Unlock()
		if strings.HasPrefix(script, "hostname -s") {
			return 0, "pve1\n0123456789abcdef0123456789abcdef\n", nil
		}
		if strings.Contains(script, "WMI-MANIFEST") {
			return 0, captureOutput(t, files), nil
		}
		return 0, "", nil
	}
	f.call(admin, "POST", base+"/host-backups/pve2", nil, 409)
	capture := func() {
		f.decode(f.call(admin, "POST", base+"/host-backups/pve1", nil, 202), &job)
		if j := waitJob(t, f.call, admin, job.ID); j.State != "succeeded" {
			t.Fatalf("capture %+v", j)
		}
	}
	capture()
	hostMu.Lock()
	files["etc/hostname"] = "pve1-renamed\n"
	hostMu.Unlock()
	capture()
	var hb struct {
		Backups []struct {
			ID    string
			Files int
		}
		NotCovered []string
		Drift      []struct {
			Node    string
			Changed []string
		}
	}
	f.decode(f.call(admin, "GET", base+"/host-backups", nil, 200), &hb)
	if len(hb.Backups) != 2 || hb.Backups[0].Files != 4 || strings.Join(hb.NotCovered, ",") != "pve2" || len(hb.Drift) != 1 || strings.Join(hb.Drift[0].Changed, ",") != "etc/hostname" {
		t.Fatalf("host backups %+v", hb)
	}
	var sealed string
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT archive FROM proxmox_host_backups WHERE id::text=$1`, hb.Backups[0].ID).Scan(&sealed)
	if raw, _ := base64.StdEncoding.DecodeString(sealed); strings.Contains(sealed, "H4sI") || bytes.Contains(raw, []byte("secret-value")) {
		t.Fatal("the capture is not sealed")
	}
	id := hb.Backups[0].ID
	f.call(admin, "POST", base+"/host-backups/"+id+"/reveal", map[string]any{"reason": "short"}, 400)
	revealed := string(f.call(admin, "POST", base+"/host-backups/"+id+"/reveal", map[string]any{"reason": "Rebuilding pve1 after a disk failure", "file": "etc/pve/priv/token.cfg"}, 200))
	if !strings.Contains(revealed, "secret-value") || !strings.Contains(revealed, `"secret":true`) {
		t.Fatalf("reveal %s", revealed)
	}
	var audited int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='proxmox.hostbackup.reveal'`).Scan(&audited)
	if audited < 1 {
		t.Fatalf("reveals audited %d", audited)
	}
	// The manifest names match the archive, so the drill passes (PX5).
	if d := string(f.call(admin, "POST", base+"/host-backups/"+id+"/drill", nil, 200)); !strings.Contains(d, `"ok":true`) {
		t.Fatalf("drill %s", d)
	}
	rb := string(f.call(admin, "GET", base+"/host-backups/"+id+"/runbook", nil, 200))
	// Regression (PX5 review): the runbook links to the capture's files
	// instead of copying them.
	if !strings.Contains(rb, "pve1") || strings.Contains(rb, "secret-value") || strings.Contains(rb, "auto lo") || !strings.Contains(rb, "from capture "+id) {
		t.Fatalf("runbook %s", rb)
	}

	// Notifications: installing needs Core's address; the webhook takes
	// only its own secret; errors raise alerts; unknown types are kept.
	f.call(admin, "POST", base+"/notifications", map[string]any{"kinds": []string{"tape"}}, 400)
	f.call(admin, "POST", base+"/notifications", map[string]any{"kinds": []string{"vzdump", "replication"}}, 200)
	target := form("POST /cluster/notifications/endpoints/webhook")
	if target.Get("url") != "https://core.example.com/hooks/proxmox/"+cluster+"/notifications" || form("POST /cluster/notifications/matchers").Get("match-field") != "exact:type=vzdump,replication" {
		t.Fatalf("webhook %v", target)
	}
	var secret string
	for _, s := range target["secret"] {
		if v, ok := strings.CutPrefix(s, "name=token,value="); ok {
			b, _ := base64.StdEncoding.DecodeString(v)
			secret = string(b)
		}
	}
	if len(secret) < 20 {
		t.Fatalf("secret %q", secret)
	}
	hook := func(body map[string]any, bearer string, want int) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", f.srv.URL+"/hooks/proxmox/"+cluster+"/notifications", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+bearer)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("hook %d, want %d", res.StatusCode, want)
		}
	}
	failed := map[string]any{"title": "vzdump backup status (pve1): backup failed", "message": "Job failed", "severity": "error", "timestamp": time.Now().Unix(),
		"fields": map[string]any{"type": "vzdump", "job-id": "backup-daily"}}
	hook(failed, "wrong", 401)
	hook(failed, secret, 200)
	hook(map[string]any{"title": "Something new", "severity": "info", "fields": map[string]any{"type": "made-up"}}, secret, 200)
	var st struct {
		Installed bool
		Delivered int64
		Rejected  int64
		Unknown   int
		Recent    []struct{ Kind, Severity string }
	}
	f.decode(f.call(admin, "GET", base+"/notifications", nil, 200), &st)
	if !st.Installed || st.Delivered != 2 || st.Rejected != 1 || st.Unknown != 1 || len(st.Recent) != 2 {
		t.Fatalf("notifications %+v", st)
	}
	var open int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE key=$1 AND resolved_at IS NULL`, "proxmox:"+cluster+":notify:vzdump:backup-daily").Scan(&open)
	if open != 1 {
		t.Fatalf("notification alert %d", open)
	}
	// Regression (PX5 review): a success older than the error does not
	// resolve it, nor does one dated outside the window; a newer one does.
	ok := func(at int64) map[string]any {
		return map[string]any{"title": "vzdump backup status (pve1): backup successful", "severity": "info", "timestamp": at, "fields": map[string]any{"type": "vzdump", "job-id": "backup-daily"}}
	}
	hook(ok(time.Now().Add(-time.Hour).Unix()), secret, 200)
	hook(ok(time.Now().Add(-48*time.Hour).Unix()), secret, 200)
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE key=$1 AND resolved_at IS NULL`, "proxmox:"+cluster+":notify:vzdump:backup-daily").Scan(&open)
	if open != 1 {
		t.Fatalf("an old success resolved the alert: %d open", open)
	}
	hook(ok(time.Now().Add(time.Minute).Unix()), secret, 200)
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE key=$1 AND resolved_at IS NULL`, "proxmox:"+cluster+":notify:vzdump:backup-daily").Scan(&open)
	if open != 0 {
		t.Fatalf("a newer success left the alert open: %d", open)
	}
	f.call(admin, "DELETE", base+"/notifications", map[string]any{"confirm": "wrong"}, 400)
	f.call(admin, "DELETE", base+"/notifications", map[string]any{"confirm": "lab"}, 200)
	hook(failed, secret, 404)

	// Settings: versions guard against lost updates; a bad hour range is
	// refused.
	var set struct{ Version int }
	f.decode(f.call(admin, "GET", base+"/admin-settings", nil, 200), &set)
	f.call(admin, "PUT", base+"/admin-settings", map[string]any{"hostBackupHours": 12, "gitPath": "proxmox", "expectedHours": "25-99", "version": set.Version}, 400)
	f.call(admin, "PUT", base+"/admin-settings", map[string]any{"hostBackupHours": 12, "gitPath": "proxmox", "signIns": true, "expectedHours": "08-18", "version": set.Version}, 200)
	f.call(admin, "PUT", base+"/admin-settings", map[string]any{"hostBackupHours": 6, "gitPath": "proxmox", "version": set.Version}, 409)
	// Regression (PX6 review): front proxies are single addresses only.
	f.call(admin, "PUT", base+"/admin-settings", map[string]any{"hostBackupHours": 12, "gitPath": "proxmox", "frontProxies": []string{"10.0.0.0/24"}, "version": set.Version + 1}, 400)
	// Regression (PX5 review): every change is kept in the history and
	// audited with what it was before.
	var history []struct {
		Version   int
		ChangedBy string
		Settings  struct{ HostBackupHours, DrillVMIDStart int }
	}
	f.decode(f.call(admin, "GET", base+"/admin-settings/history", nil, 200), &history)
	if len(history) != 1 || history[0].Settings.HostBackupHours != 12 || history[0].Settings.DrillVMIDStart != 990000 || history[0].ChangedBy == "" {
		t.Fatalf("history %+v", history)
	}
	// Core's own addresses are wired for sign-in events: its interfaces,
	// and the address Provisioning settings give for Core.
	if f.app.Proxmox.CoreAddresses == nil || !slices.Contains(f.app.Proxmox.CoreAddresses(f.ctx), netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("Core's interface addresses are not wired")
	}
	f.app.Proxmox.DB.Exec(f.ctx, `UPDATE proxmox_provision_settings SET core_address='10.0.0.5', core_url='https://10.0.0.6'`)
	if own := f.app.Proxmox.ProvisionedCoreAddresses(f.ctx); !slices.Contains(own, netip.MustParseAddr("10.0.0.5")) || !slices.Contains(own, netip.MustParseAddr("10.0.0.6")) {
		t.Fatalf("provisioned Core addresses %v", own)
	}
	var settingsAudit int
	f.app.Proxmox.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='proxmox.admin.settings' AND details::text LIKE '%before%'`).Scan(&settingsAudit)
	if settingsAudit != 1 {
		t.Fatalf("settings audit %d", settingsAudit)
	}
}
