package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// A body that names a server twice in different letter cases is refused,
// and a key in any case is the server checked: handlers decode keys
// case-insensitively, so authorize must read them the same way.
func TestCaseVariantServerKeys(t *testing.T) {
	p := newPermFixture(t)
	id, viewer := p.addUser(t, "cass", "viewer")
	prod, dev := p.servers["prod-1"], p.servers["dev-1"]
	stack := p.stacks["app-prod-1"]
	p.grant(t, "user:"+id, "server", prod, "write")
	p.grant(t, "user:"+id, "stack", stack, "write")
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	// Step 3: a raised request on one resource.
	p.call(t, "PUT", "/api/stacks/"+stack, raw(`{"environmentId":"`+prod+`","EnvironmentId":"`+dev+`"}`), viewer, 400)
	p.call(t, "PUT", "/api/stacks/"+stack, raw(`{"EnvironmentId":"`+dev+`"}`), viewer, 403)
	p.call(t, "PUT", "/api/stacks/"+stack, raw(`{"ENVIRONMENTID":"`+prod+`"}`), viewer, 200)
	// Creating on a server.
	p.call(t, "POST", "/api/stacks", raw(`{"environmentId":"`+prod+`","environmentID":"`+dev+`"}`), viewer, 400)
	p.call(t, "POST", "/api/stacks", raw(`{"environmentid":"`+dev+`"}`), viewer, 403)
	p.call(t, "POST", "/api/stacks", raw(`{"Environmentid":"`+prod+`"}`), viewer, 200)
	// Unicode folding as encoding/json does it: ſ (U+017F) matches s.
	p.call(t, "POST", "/api/stacks", raw(`{"environmentId":"`+prod+`","ſerverId":"`+dev+`"}`), viewer, 403)
	// Any field named twice is refused, such as the workspace a create names.
	p.call(t, "POST", "/api/stacks", raw(`{"environmentId":"`+prod+`","workspaceId":"a","WorkspaceId":"b"}`), viewer, 400)
}

// Permissions and rights never raise a change to a server's endpoint,
// credentials or security restrictions.
func TestServerSettingsNeedARealAdministrator(t *testing.T) {
	p := newPermFixture(t)
	id, viewer := p.addUser(t, "wes", "viewer")
	prod := p.servers["prod-1"]
	p.grant(t, "user:"+id, "server", "*", "write")
	for _, path := range []string{"/api/environments/" + prod, "/api/environments/" + prod + "/security"} {
		w := p.call(t, "PUT", path, map[string]string{"endpoint": "unix:///var/run/docker.sock"}, viewer, 403)
		if !strings.Contains(w.Body.String(), "needs an administrator") {
			t.Fatal(w.Body.String())
		}
		p.call(t, "PUT", path, map[string]string{}, p.admin, 200)
	}
	// Nor does Infrastructure administration.
	opsID, _ := p.addUser(t, "ivy", "operator")
	infra := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Infra", "rights": []string{"infrastructure.admin"}}, p.admin, 200))
	p.call(t, "POST", "/api/iam/roles/"+infra.ID+"/assignments", map[string]string{"principal": "user:" + opsID}, p.admin, 200)
	ops := findCookie(t, p.login(t, "ivy", 200), "wmi_session")
	p.call(t, "PUT", "/api/environments/"+prod+"/security", map[string]string{}, ops, 403)
	// Adding a server is still delegated.
	p.call(t, "POST", "/api/environments", nil, ops, 200)
}

// Infrastructure administration reaches Proxmox, but no right raises
// anyone on provisioning (it runs steps as root and holds secrets) or on a
// Proxmox Backup Server, reads included, whatever the path's case.
func TestProxmoxProvisioningIsNeverRaised(t *testing.T) {
	p := newPermFixture(t)
	opsID, _ := p.addUser(t, "pia", "operator")
	infra := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Infra", "rights": []string{"infrastructure.admin"}}, p.admin, 200))
	p.call(t, "POST", "/api/iam/roles/"+infra.ID+"/assignments", map[string]string{"principal": "user:" + opsID}, p.admin, 200)
	ops := findCookie(t, p.login(t, "pia", 200), "wmi_session")
	p.call(t, "GET", "/api/proxmox", nil, ops, 200)
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/proxmox-provisioning/profiles/p1/dry-run"},
		{"DELETE", "/api/proxmox-provisioning/profiles/p1"},
		{"GET", "/api/proxmox-provisioning/steps"},
		{"GET", "/api/proxmox/c1/guests/101/onboarding"},
		{"POST", "/api/proxmox/c1/guests/101/adopt"},
		{"GET", "/api/proxmox-pbs"},
	} {
		p.call(t, c.method, c.path, map[string]string{}, ops, 403)
		p.call(t, c.method, c.path, map[string]string{}, p.admin, 200)
	}
	// Nor does a permission on every server.
	vID, viewer := p.addUser(t, "vic", "viewer")
	p.grant(t, "user:"+vID, "server", "*", "write")
	p.call(t, "POST", "/api/proxmox-provisioning/profiles/p1/dry-run", map[string]string{}, viewer, 403)
	// Consoles, deletions, approvals and reboots are never raised either.
	for _, p := range []string{"/api/proxmox/c1/guests/1/console", "/api/proxmox/c1/guests/1/decommission", "/api/proxmox/c1/operations/o1/decision",
		"/api/proxmox/c1/nodes/pve1/reboot", "/api/proxmox/c1/orphans/cleanup", "/api/proxmox-guests/settings",
		"/api/proxmox/c1/snapshots/cleanup", "/api/proxmox/c1/snapshots/review", "/api/proxmox/c1/guests/1/convert", "/api/proxmox/c1/guests/1/disks/move",
		"/api/proxmox/c1/guests/1/clone", "/api/proxmox/c1/tasks/log",
		"/api/proxmox/c1/nodes/pve1/network/apply", "/api/proxmox/c1/sdn/apply", "/api/proxmox/c1/firewall/change", "/api/proxmox/c1/firewall",
		"/api/proxmox/c1/storage-definitions/nfs1", "/api/proxmox/c1/nodes/pve1/storage/local/upload"} {
		if !neverRaised(p) {
			t.Errorf("%s can be raised", p)
		}
	}
	if !raisedNeverCreate.MatchString("/api/proxmox/c1/guests") || raisedNeverCreate.MatchString("/api/proxmox/c1/guests/100") {
		t.Error("creating a guest can be raised")
	}
	// Node network changes and storage content deletion are never raised
	// (PX4 review); reading the storage list stays raisable.
	for _, p := range []string{"/api/proxmox/c1/nodes/pve1/network", "/api/proxmox/c1/nodes/pve1/network/vmbr0", "/api/proxmox/c1/nodes/pve1/network/revert",
		"/api/proxmox/c1/nodes/pve1/storage/local/content", "/api/proxmox/c1/nodes/{node}/storage/{storage}/content"} {
		if !raisedNeverChange.MatchString(p) {
			t.Errorf("changing %s can be raised", p)
		}
	}
	if raisedNeverChange.MatchString("/api/proxmox/c1/nodes/pve1/storage") {
		t.Error("the storage list is never raised")
	}
	// The cluster's administration (PX5) is never raised, reads included.
	for _, p := range []string{"/api/proxmox/c1/access", "/api/proxmox/c1/access/users/root@pam/tokens/x", "/api/proxmox/c1/rotate-token", "/api/proxmox/c1/backup-jobs/backup-1/run",
		"/api/proxmox/c1/cluster-admin/ha-group", "/api/proxmox/c1/host-backups/x/reveal", "/api/proxmox/c1/notifications", "/api/proxmox/c1/admin-settings",
		"/api/proxmox/c1/nodes/pve1/apt/upgrade", "/api/proxmox/c1/nodes/pve1/power", "/api/proxmox/c1/nodes/pve1/certificates/custom", "/api/proxmox/c1/nodes/{node}/services/{service}/{action}"} {
		if !neverRaised(p) {
			t.Errorf("%s can be raised", p)
		}
	}
	// Monitoring settings, the node checks and costs (PX6 review) too;
	// capacity and fit stay raisable.
	for _, p := range []string{"/api/proxmox/c1/monitor-settings", "/api/proxmox/c1/node-facts", "/api/proxmox/c1/costs"} {
		if !neverRaised(p) {
			t.Errorf("%s can be raised", p)
		}
	}
	if neverRaised("/api/proxmox/c1/capacity") || neverRaised("/api/proxmox/c1/fit") {
		t.Error("capacity and fit are raisable reads")
	}
	if neverRaised("/api/proxmox/c1/nodes/pve1/storage") || neverRaised("/api/proxmox/c1/guests") {
		t.Error("reads outside administration are never raised")
	}
	if !raisedNeverDelete.MatchString("/api/proxmox/c1/guests/100") || raisedNeverDelete.MatchString("/api/proxmox/c1/guests/100/config") {
		t.Error("guest deletion pattern")
	}
	if !neverRaised("/API/Proxmox-Provisioning/steps") || !neverRaised("/api/proxmox/c1/guests/1/adopt/") || neverRaised("/api/proxmox/c1/guests/1") {
		t.Fatal("neverRaised")
	}
}

// A right raises a request only for servers the person may run things on,
// and backup command hooks need Terminal on the policy's server.
func TestRightsCheckTheServersTheyName(t *testing.T) {
	p := newPermFixture(t)
	id, viewer := p.addUser(t, "bob", "viewer")
	dev := p.servers["dev-1"]
	backup := decode[RoleTemplate](t, p.call(t, "POST", "/api/iam/roles", map[string]any{"name": "Backups", "rights": []string{"backup.operate"}}, p.admin, 200))
	p.call(t, "POST", "/api/iam/roles/"+backup.ID+"/assignments", map[string]string{"principal": "user:" + id}, p.admin, 200)
	viewer = findCookie(t, p.login(t, "bob", 200), "wmi_session")
	hooks := []map[string]any{{"name": "dump", "phase": "pre", "command": "/bin/sh"}}
	p.call(t, "POST", "/api/backup-policies", map[string]any{"environmentId": dev}, viewer, 403)
	p.grant(t, "user:"+id, "server", dev, "execute")
	got := decode[map[string]string](t, p.call(t, "POST", "/api/backup-policies", map[string]any{"environmentId": dev}, viewer, 200))
	if got["grant"] != "right:backup.operate" {
		t.Fatal(got)
	}
	p.call(t, "POST", "/api/backup-policies", map[string]any{"environmentId": dev, "hooks": hooks}, viewer, 403)
	p.call(t, "POST", "/api/backup-policies", map[string]any{"hooks": hooks}, viewer, 403)
	p.grant(t, "user:"+id, "server", dev, "execute", "terminal")
	p.call(t, "POST", "/api/backup-policies", map[string]any{"environmentId": dev, "hooks": hooks}, viewer, 200)
	// Write on a server without a right: hooks still need Terminal.
	wID, writer := p.addUser(t, "wanda", "viewer")
	prod := p.servers["prod-1"]
	p.grant(t, "user:"+wID, "server", prod, "write")
	p.call(t, "POST", "/api/backup-policies", map[string]any{"environmentId": prod}, writer, 200)
	p.call(t, "POST", "/api/backup-policies", map[string]any{"environmentId": prod, "hooks": hooks}, writer, 403)
}

// CanWrite is the Server check handlers make for routes a right reaches:
// roles mode by role, resource mode by a write (not execute) permission.
func TestCanWrite(t *testing.T) {
	p := newPermFixture(t)
	ctx := context.Background()
	vID, _ := p.addUser(t, "wyn", "viewer")
	oID, _ := p.addUser(t, "oli", "operator")
	prod, dev := p.servers["prod-1"], p.servers["dev-1"]
	if p.m.CanWrite(ctx, vID, prod) || !p.m.CanWrite(ctx, oID, prod) {
		t.Fatal("roles mode: operators write, viewers do not")
	}
	p.settings(t, func(s *AccessSettings) { s.Mode = "resources" })
	if p.m.CanWrite(ctx, oID, prod) {
		t.Fatal("resource mode: an operator without a permission writes")
	}
	p.grant(t, "user:"+vID, "server", dev, "execute")
	p.grant(t, "user:"+vID, "server", prod, "write")
	if !p.m.CanWrite(ctx, vID, prod) || p.m.CanWrite(ctx, vID, dev) {
		t.Fatal("resource mode: write on prod only")
	}
	if p.m.CanWrite(ctx, platform.ID(), prod) {
		t.Fatal("an unknown person writes")
	}
}

func TestJSONBodyFoldsKeys(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"EnvironmentIDs":["b","a"],"TargetEnvironmentId":"c"}`))
	if got := serverReferences(r); strings.Join(got, ",") != "a,b,c" {
		t.Fatal(got)
	}
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"environmentId":"a","EnvironmentId":"b"}`))
	if !duplicateBodyKeys(r) || serverReferences(r) != nil {
		t.Fatal("duplicate keys")
	}
	// The body is left for the handler, which refuses a duplicate too.
	if platform.Decode(httptest.NewRecorder(), r, &map[string]string{}) {
		t.Fatal("handler accepted a duplicate key")
	}
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"environmentId":"a"}`))
	_ = serverReferences(r)
	var v map[string]string
	if !platform.Decode(httptest.NewRecorder(), r, &v) || v["environmentId"] != "a" {
		t.Fatal("body not left for the handler")
	}
}
