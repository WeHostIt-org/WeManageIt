package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

func (f *secretsFixture) id(username string) (id string) {
	f.t.Helper()
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username=$1`, username).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *secretsFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.app.Auth.DB.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *secretsFixture) count(sql string, args ...any) (n int) {
	f.t.Helper()
	if err := f.app.Auth.DB.QueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// TestSecretsAccess is phase SM3: rights over a secret and where they
// apply, for somebody who may deploy to a Server but is no administrator.
func TestSecretsAccess(t *testing.T) {
	f := newSecretsFixture(t, "secretsaccess")
	const value = "Nq4vXr8mTz2pLc6wYh9s"
	x := f.secret("SHOP_TOKEN", value)
	other := f.secret("OTHER_TOKEN", "Wd5kRb7nGf3xQj8tMv2p")
	f.call(f.admin, "PUT", "/api/stack-values/SHOP_REGION", map[string]any{"value": "north", "secret": false}, 200)
	bob := f.user("bob", "operator")
	bobID := f.id("bob")
	path := "/api/secrets/" + x.ID
	refused := func(c *http.Client, method, p string, body any, want int, words string) {
		t.Helper()
		if b := string(f.call(c, method, p, body, want)); !strings.Contains(b, words) {
			t.Fatalf("%s %s answers %s", method, p, b)
		}
	}

	// Without a grant: nothing but one's own, empty list.
	for _, r := range []string{"GET /api/secret-access", "GET /api/secret-access/choices", "GET " + path, "GET " + path + "/access", "POST " + path + "/access", "POST " + path + "/break-glass", "POST " + path + "/reveal", "PUT " + path} {
		method, p, _ := strings.Cut(r, " ")
		f.call(bob, method, p, map[string]any{}, 403)
	}
	mine := func() (v secrets.MyAccess) {
		t.Helper()
		b := f.call(bob, "GET", "/api/secret-access/mine", nil, 200)
		f.clean("mine", b)
		f.decode(b, &v)
		return v
	}
	if v := mine(); len(v.Access) != 0 || v.Reveal || v.MaxHours != 720 {
		t.Fatalf("access before any grant: %+v", v)
	}

	// Write access to the Server lets bob save Stacks there. It does not
	// let him name any secret of the installation.
	f.exec(`INSERT INTO iam_permissions(id,principal,kind,target,level) VALUES($1,$2,'server',$3,'write')`, platform.ID(), "user:"+bobID, f.env)
	stack := func(name string, bindings map[string]string) map[string]any {
		return map[string]any{"environmentId": f.env, "name": name, "definition": "services: {web: {image: nginx, environment: [TOKEN, REGION, MORE]}}", "configuration": map[string]any{"bindings": bindings}}
	}
	f.call(bob, "POST", "/api/stacks", stack("plain", map[string]string{"REGION": "SHOP_REGION"}), 200)
	refused(bob, "POST", "/api/stacks", stack("shop", map[string]string{"TOKEN": "SHOP_TOKEN"}), 403, "may not bind the secret SHOP_TOKEN")
	refused(bob, "POST", "/api/environments/"+f.env+"/containers", map[string]any{"name": "web", "image": "nginx", "restart": "no", "bindings": map[string]string{"TOKEN": "SHOP_TOKEN"}}, 403, "may not bind the secret SHOP_TOKEN")

	grant := func(want int, principal, id string, rights []string, kind, ref string, until *time.Time) secrets.Access {
		t.Helper()
		var a secrets.Access
		f.decode(f.call(f.admin, "POST", path+"/access", secrets.AccessInput{PrincipalKind: principal, PrincipalID: id, Rights: rights, AppliesKind: kind, AppliesRef: ref, ExpiresAt: until}, want), &a)
		return a
	}
	bind := []string{"bind"}
	past := time.Now().Add(-time.Hour)
	grant(400, "user", platform.ID(), bind, "any", "", nil)
	grant(400, "user", bobID, []string{"own"}, "any", "", nil)
	grant(400, "user", bobID, nil, "any", "", nil)
	grant(400, "user", bobID, bind, "server", platform.ID(), nil)
	grant(400, "user", bobID, []string{"reveal"}, "server", f.env, nil)
	grant(400, "group", "00000000-0000-4000-8000-0000000000e0", []string{"reveal"}, "any", "", nil)
	grant(400, "user", bobID, bind, "any", "", &past)

	// Each place a grant can apply to, seen from the check every binding
	// goes through.
	f.call(bob, "POST", "/api/stacks", stack("place", nil), 200)
	var placeID string
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text FROM stacks WHERE name='place'`).Scan(&placeID); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE environments SET tags='{Edge}' WHERE id::text=$1`, f.env)
	f.exec(`INSERT INTO iam_permissions(id,principal,kind,target,level) VALUES($1,$2,'stack',$3,'write')`, platform.ID(), "user:"+bobID, placeID)
	project, asset, group := platform.ID(), platform.ID(), platform.ID()
	f.exec(`INSERT INTO inventory_projects(id,name) VALUES($1,'Shop')`, project)
	f.exec(`INSERT INTO inventory_assets(id,key,kind,source,name,fingerprint,perm_kind,perm_id) VALUES($1,'test:place','stack','test','place','','stack',$2)`, asset, placeID)
	f.exec(`INSERT INTO inventory_attributes(asset_id,project_id) VALUES($1,$2)`, asset, project)
	f.exec(`INSERT INTO iam_groups(id,name,created_by) VALUES($1,'Web Team','test')`, group)
	f.exec(`INSERT INTO iam_group_members(group_id,user_id,source,added_by) VALUES($1,$2,'manual','test')`, group, bobID)
	here := sharedvalues.Place{Server: f.env, Stack: "place", StackID: placeID}
	may := func(right string, at sharedvalues.Place) bool {
		return len(sharedvalues.NotGranted(f.ctx, f.app.Auth.DB, bobID, right, []string{"SHOP_TOKEN"}, at)) == 0
	}
	for _, c := range []struct {
		kind, ref string
		in, out   sharedvalues.Place
	}{
		{"server", f.env, here, sharedvalues.Place{Server: platform.ID(), Stack: "place"}},
		{"stack", f.env + "/place", here, sharedvalues.Place{Server: f.env, Stack: "shop"}},
		{"host_group", "edge", here, sharedvalues.Place{Server: platform.ID()}},
		{"project", project, here, sharedvalues.Place{Server: f.env, Stack: "shop", StackID: platform.ID()}},
		{"workspace", workspaces.DefaultID, sharedvalues.Place{Workspace: workspaces.DefaultID}, here},
	} {
		a := grant(201, "group", group, bind, c.kind, c.ref, nil)
		if !may("bind", c.in) || !may("use", c.in) || may("bind", c.out) {
			t.Errorf("%s: inside %v, outside %v", c.kind, may("bind", c.in), may("bind", c.out))
		}
		f.call(bob, "DELETE", "/api/secret-access/"+a.ID, nil, 404)
		f.call(f.admin, "DELETE", "/api/secret-access/"+a.ID, nil, 200)
		if may("bind", c.in) {
			t.Errorf("%s: a revoked grant still counts", c.kind)
		}
	}
	use := grant(201, "user", bobID, []string{"use"}, "any", "", nil)
	if !may("use", here) || may("bind", here) {
		t.Error("the right to use counts as the right to bind")
	}
	f.call(bob, "DELETE", "/api/secret-access/"+use.ID, nil, 200)

	// Bound in the Stack it was granted for, without ever being seen.
	a := grant(201, "user", bobID, bind, "stack", f.env+"/place", nil)
	refused(bob, "POST", "/api/stacks", stack("shop", map[string]string{"TOKEN": "SHOP_TOKEN"}), 403, "may not bind")
	saved := stack("place", map[string]string{"TOKEN": "SHOP_TOKEN"})
	saved["version"] = 1
	f.clean("a saved Stack", f.call(bob, "PUT", "/api/stacks/"+placeID, saved, 200))
	f.call(bob, "GET", path, nil, 403)
	f.call(bob, "POST", path+"/reveal", map[string]string{"reason": "Curious about it"}, 403)
	if v := mine(); len(v.Access) != 2 || v.Access[0].Rights[0] != "bind" || v.Access[0].State != "active" {
		t.Fatalf("bob's access: %+v", v.Access)
	}
	// What is bound stays when the grant ends; a new name is refused.
	f.call(f.admin, "DELETE", "/api/secret-access/"+a.ID, nil, 200)
	saved["version"] = 2
	f.call(bob, "PUT", "/api/stacks/"+placeID, saved, 200)
	saved = stack("place", map[string]string{"TOKEN": "SHOP_TOKEN", "MORE": "OTHER_TOKEN"})
	saved["version"] = 3
	refused(bob, "PUT", "/api/stacks/"+placeID, saved, 403, "may not bind the secret OTHER_TOKEN")

	// The manage right: the details, not the owner, the mark or a value.
	grant(201, "user", bobID, []string{"manage"}, "any", "", nil)
	var d secrets.Detail
	b := f.call(bob, "GET", path, nil, 200)
	f.clean("managed detail", b)
	f.decode(b, &d)
	in := secrets.UpdateInput{Owner: d.Secret.Owner, Purpose: "Signs the shop's calls", Version: d.Secret.Version}
	owner := in
	owner.Owner = "bob"
	f.call(bob, "PUT", path, owner, 403)
	f.call(bob, "PUT", path, secrets.UpdateInput{Owner: in.Owner, Production: true, Version: in.Version}, 403)
	f.call(bob, "PUT", path, in, 200)
	f.call(bob, "GET", "/api/secrets/"+other.ID, nil, 403)
	f.call(bob, "POST", path+"/rotate", map[string]string{"reason": "Trying it out"}, 403)
	f.call(bob, "POST", path+"/delete", map[string]string{"reason": "Trying it out", "confirm": "SHOP_TOKEN"}, 403)

	// Asking for access: an administrator answers, and it ends by itself.
	ask := secrets.AccessRequest{Name: "OTHER_TOKEN", Rights: bind, AppliesKind: "server", AppliesRef: f.env, Hours: 2, Reason: "Deploying the new shop"}
	long := ask
	long.Hours = 721
	f.call(bob, "POST", "/api/secret-access/requests", long, 400)
	// A name that is none is answered as one that is, everywhere.
	none := ask
	none.Name = "NO_SUCH"
	f.call(f.admin, "POST", "/api/secret-access/requests", none, 404)
	shape := func(in secrets.AccessRequest) string {
		var x secrets.Access
		f.decode(f.call(bob, "POST", "/api/secret-access/requests", in, 202), &x)
		f.call(bob, "POST", "/api/secret-access/requests", in, 409)
		if x.SecretName != in.Name || x.SecretID != "" {
			t.Fatalf("%+v", x)
		}
		for _, y := range mine().Access {
			if y.ID == x.ID {
				x.ID, x.SecretName, x.CreatedAt = "", "", time.Time{}
				y.ID, y.SecretName, y.CreatedAt = "", "", time.Time{}
				if fmt.Sprint(x) != fmt.Sprint(y) {
					t.Fatalf("%+v is listed as %+v", x, y)
				}
				return fmt.Sprint(x)
			}
		}
		t.Fatal("a request is not listed")
		return ""
	}
	if a, b := shape(none), shape(ask); a != b {
		t.Fatalf("%s\n%s", a, b)
	}
	for _, x := range mine().Access {
		if x.SecretName == "NO_SUCH" {
			f.call(bob, "DELETE", "/api/secret-access/"+x.ID, nil, 200)
		}
	}
	var all []secrets.Access
	f.decode(f.call(f.admin, "GET", "/api/secret-access", nil, 200), &all)
	for _, x := range all {
		if x.SecretName == "NO_SUCH" {
			t.Fatal("administrators are shown a request for nothing")
		}
	}
	// Names that are none count like others, up to what one person may have
	// waiting.
	if f.count(`SELECT count(*) FROM approvals WHERE source_name='NO_SUCH' OR title LIKE '%NO_SUCH%'`) != 0 {
		t.Fatal("an approval waits for a name that is none")
	}
	f.exec(`INSERT INTO secret_access_grants(id,secret_id,principal_kind,principal_id,principal_name,rights,applies_kind,applies_ref,applies_name,state,hours,reason,created_by,created_by_name,created_at,asked_name)
 SELECT gen_random_uuid(),NULL,principal_kind,principal_id,principal_name,rights,applies_kind,applies_ref,applies_name,state,hours,reason,created_by,created_by_name,created_at,'NO_SUCH_'||i
 FROM secret_access_grants,generate_series(1,9) i WHERE created_by=$1 AND state='waiting'`, bobID)
	none.Name = "ONE_MORE"
	f.refused(bob, "POST", "/api/secret-access/requests", none, 429, "10 of your requests are waiting")
	real := ask
	real.Name = "SHOP_TOKEN"
	f.refused(bob, "POST", "/api/secret-access/requests", real, 429, "10 of your requests are waiting")
	f.exec(`DELETE FROM secret_access_grants WHERE asked_name LIKE 'NO_SUCH%'`)
	// Service accounts and guests ask for nothing.
	f.exec(`UPDATE users SET kind='service' WHERE id::text=$1`, bobID)
	f.call(bob, "GET", "/api/secret-access/mine", nil, 403)
	f.exec(`UPDATE users SET kind='person' WHERE id::text=$1`, bobID)
	mayOther := func() bool {
		return len(sharedvalues.NotGranted(f.ctx, f.app.Auth.DB, bobID, "bind", []string{"OTHER_TOKEN"}, here)) == 0
	}
	if mayOther() {
		t.Fatal("a request counts before it is approved")
	}
	f.approve(bob, "approve", 404)
	f.approve(f.other, "approve", 200)
	if !mayOther() {
		t.Fatal("an approved request does not count")
	}
	f.call(bob, "PUT", "/api/stacks/"+placeID, saved, 200)
	f.app.Secrets.Now = func() time.Time { return time.Now().Add(3 * time.Hour) }
	if mayOther() {
		t.Fatal("access does not end")
	}
	f.app.Secrets.Now = nil
	f.call(f.admin, "POST", "/api/secret-access/requests", secrets.AccessRequest{Name: "OTHER_TOKEN", Rights: bind, AppliesKind: "any", Hours: 1, Reason: "For myself"}, 202)
	f.approve(f.admin, "approve", 403)

	// Broader than needed: a value a Stack never names, a workspace that
	// may use one and does not, a group that may bind one anywhere.
	f.stack("idle", map[string]string{"NEVER_NAMED": "OTHER_TOKEN"})
	f.exec(`UPDATE workspaces SET shared_values='{OTHER_TOKEN}' WHERE id::text=$1`, workspaces.DefaultID)
	grant(201, "group", group, bind, "any", "", nil)
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	list := f.list(f.admin)
	broad := func(name string) string {
		for _, k := range list["shared/"+name].Findings {
			if k.Kind == "broad" {
				return k.Text
			}
		}
		return ""
	}
	if s := broad("OTHER_TOKEN"); !strings.Contains(s, "idle gets it as NEVER_NAMED") || !strings.Contains(s, "may use it, and nothing there does") {
		t.Errorf("OTHER_TOKEN: %q", s)
	}
	if s := broad("SHOP_TOKEN"); s != "Web Team may bind it anywhere, with no end" {
		t.Errorf("SHOP_TOKEN: %q", s)
	}
	// A deleted secret takes its grants with it.
	f.exec(`DELETE FROM stack_values WHERE name='SHOP_TOKEN'`)
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	if n := f.count(`SELECT count(*) FROM secret_access_grants WHERE secret_id::text=$1 AND state='active'`, x.ID); n != 0 {
		t.Errorf("%d grants outlive the secret", n)
	}
	for action, n := range map[string]int{"secret.access.request": 3, "secret.access.active": 1} {
		if got := f.count(`SELECT count(*) FROM audit WHERE action=$1`, action); got != n {
			t.Errorf("%s is audited %d times", action, got)
		}
	}
	f.sweep()
}

// TestSecretsProduction: a second administrator for production secrets
// only, what the owner hears, break-glass, and reveals somebody else asks
// for.
func TestSecretsProduction(t *testing.T) {
	f := newSecretsFixture(t, "secretsprod")
	const value = "Kt6yHb3qVx9mDs5rJw8n"
	x, y := f.secret("LIVE_TOKEN", value), f.secret("TEST_TOKEN", "Zc7gPf2vLm4kXt9sRb6h")
	bob := f.user("bob", "viewer")
	bobID, group := f.id("bob"), platform.ID()
	f.exec(`INSERT INTO iam_groups(id,name,created_by) VALUES($1,'Shop Team','test')`, group)
	f.exec(`INSERT INTO iam_group_members(group_id,user_id,source,added_by) VALUES($1,$2,'manual','test')`, group, bobID)
	path := "/api/secrets/" + x.ID
	reason := map[string]string{"reason": "Checking the provider's console"}
	notices := func(user, words string) int {
		t.Helper()
		return f.count(`SELECT count(*) FROM user_notifications n JOIN users u ON u.id=n.user_id WHERE n.context='Secrets' AND u.username=$1 AND n.title LIKE '%'||$2||'%'`, user, words)
	}
	reveal := func(c *http.Client, p string, body any, want int) (out secrets.Revealed) {
		t.Helper()
		f.decode(f.call(c, "POST", p, body, want), &out)
		return out
	}

	in := secrets.UpdateInput{OwnerKind: "group", OwnerRef: platform.ID(), Production: true, Version: x.Version}
	f.call(f.admin, "PUT", path, in, 400)
	in.OwnerRef = group
	f.decode(f.call(f.admin, "PUT", path, in, 200), &x)
	if x.Owner != "Shop Team" || !x.Production {
		t.Fatalf("saved %+v", x)
	}
	for kind, sql := range map[string]string{
		"user":       `SELECT id::text FROM users WHERE username='bob'`,
		"project":    `INSERT INTO inventory_projects(id,name,owner_group) SELECT gen_random_uuid(),'Shop',id FROM iam_groups WHERE name='Shop Team' RETURNING id::text`,
		"host_group": `UPDATE environments SET tags='{edge}' RETURNING 'edge'`,
		"tenant":     `INSERT INTO tenants(slug,name) VALUES('acme','Acme') RETURNING id::text`,
	} {
		var ref string
		if err := f.app.Auth.DB.QueryRow(f.ctx, sql).Scan(&ref); err != nil {
			t.Fatal(err)
		}
		f.decode(f.call(f.admin, "PUT", "/api/secrets/"+y.ID, secrets.UpdateInput{OwnerKind: kind, OwnerRef: ref, Version: y.Version}, 200), &y)
		if y.OwnerKind != kind || y.OwnerRef != ref || y.Owner == "" {
			t.Errorf("owner %s: %+v", kind, y)
		}
	}

	var s secrets.SettingsView
	const settings = "/api/secrets/settings"
	f.decode(f.call(f.admin, "GET", settings, nil, 200), &s)
	s.ProductionApprover = true
	f.decode(f.call(f.admin, "PUT", settings, s.Settings, 200), &s)
	if got := reveal(f.admin, "/api/secrets/"+y.ID+"/reveal", reason, 200); got.State != "revealed" {
		t.Fatal("a secret that is not production waits")
	}
	got := reveal(f.admin, path+"/reveal", reason, 202)
	if got.State != "waiting" || got.Value != "" {
		t.Fatal("a production secret does not wait")
	}
	f.approve(f.other, "approve", 200)
	if notices("bob", "LIVE_TOKEN was revealed") != 0 {
		t.Fatal("the owner hears of a reveal before it")
	}
	if got = reveal(f.admin, path+"/reveal/"+got.RequestID+"/open", nil, 200); got.Value != value || notices("bob", "LIVE_TOKEN was revealed") != 1 {
		t.Fatalf("the owner heard of it %d times", notices("bob", "LIVE_TOKEN was revealed"))
	}

	// The approval is for the value there was, not for a later one.
	for _, change := range []string{`UPDATE stack_values SET value=$1,version=version+1 WHERE name='LIVE_TOKEN'`, `WITH gone AS (DELETE FROM stack_values WHERE name='LIVE_TOKEN' RETURNING version) UPDATE secret_inventory SET gone_at=NULL WHERE $1::text<>'' AND name='LIVE_TOKEN'`} {
		got = reveal(f.admin, path+"/reveal", reason, 202)
		f.approve(f.other, "approve", 200)
		f.exec(change, f.vault.Seal("Pw4jXe8sLf2nCv6zTa9q"))
		body := f.call(f.admin, "POST", path+"/reveal/"+got.RequestID+"/open", nil, 409)
		if strings.Contains(string(body), "Pw4jXe8sLf2nCv6zTa9q") {
			t.Fatal("an approval opens a later value")
		}
	}
	f.exec(`INSERT INTO stack_values(name,value,secret) VALUES('LIVE_TOKEN',$1,true)`, f.vault.Seal(value))

	// One administrator cannot take the mark off to get around it.
	in.Version, in.Production, in.Purpose = x.Version, false, "Calls the shop's provider"
	f.call(f.admin, "PUT", path, in, 400)
	in.Reason = "It moved to the test shop"
	f.decode(f.call(f.admin, "PUT", path, in, 202), &x)
	if !x.Production || x.Purpose != in.Purpose {
		t.Fatalf("while it waits: %+v", x)
	}
	in.Version = x.Version
	f.call(f.admin, "PUT", path, in, 409)
	reveal(f.admin, path+"/reveal", reason, 202)
	f.exec(`UPDATE approvals SET created_at=created_at-interval '1 minute' WHERE key='reveal'`)
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	var d secrets.Detail
	if f.decode(f.call(f.admin, "GET", path, nil, 200), &d); d.Secret.Production || d.SecondApprover {
		t.Fatalf("after the approval: %+v", d.Secret)
	}
	in = secrets.UpdateInput{OwnerKind: "group", OwnerRef: group, Production: true, Version: d.Secret.Version}
	f.decode(f.call(f.admin, "PUT", path, in, 200), &x)

	// Break-glass is off, and turning it on loosens the rule.
	f.call(f.admin, "POST", path+"/break-glass", reason, 409)
	loose := secrets.SettingsInput{Settings: s.Settings}
	loose.BreakGlass = true
	f.call(f.admin, "PUT", settings, loose, 400)
	loose.Reason = "For nights with one administrator"
	if f.decode(f.call(f.admin, "PUT", settings, loose, 202), &s); s.BreakGlass || s.Pending == nil || !s.Pending.BreakGlass {
		t.Fatalf("break-glass turned on alone: %+v", s)
	}
	f.exec(`UPDATE approvals SET created_at=created_at-interval '1 minute' WHERE key='reveal'`)
	f.approve(f.other, "approve", 200)
	if f.decode(f.call(f.admin, "GET", settings, nil, 200), &s); !s.BreakGlass || !s.ProductionApprover {
		t.Fatalf("after the approval: %+v", s)
	}
	f.call(f.admin, "POST", path+"/break-glass", map[string]string{"reason": "now"}, 400)
	f.call(f.admin, "POST", "/api/secrets/"+y.ID+"/break-glass", reason, 409)
	f.call(bob, "POST", path+"/break-glass", reason, 403)
	if got = reveal(f.admin, path+"/break-glass", reason, 200); got.Value != value {
		t.Fatal("break-glass does not show the value")
	}
	open := func() int {
		return f.count(`SELECT count(*) FROM alerts WHERE type=$1 AND level='critical' AND resolved_at IS NULL`, alerts.SecretBreakGlass)
	}
	if open() != 1 || f.count(`SELECT count(*) FROM audit WHERE action='secret.break_glass'`) != 1 || notices("second-admin", "Break-glass") != 1 || notices("bob", "Break-glass") != 1 {
		t.Fatalf("break-glass was quiet: %d alerts", open())
	}
	if err := f.app.Secrets.Tick(f.ctx); err != nil || open() != 1 {
		t.Fatal("the alert closed at once", err)
	}
	f.app.Secrets.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if err := f.app.Secrets.Tick(f.ctx); err != nil || open() != 0 {
		t.Fatal("the alert stays open", err)
	}
	f.app.Secrets.Now = nil

	// Somebody who is no administrator: only with the right, only when the
	// settings allow it, and only once an administrator agreed.
	f.call(f.admin, "POST", "/api/secrets/"+y.ID+"/access", secrets.AccessInput{PrincipalKind: "user", PrincipalID: bobID, Rights: []string{"reveal"}, AppliesKind: "any"}, 201)
	f.call(bob, "POST", "/api/secrets/"+y.ID+"/reveal", reason, 403)
	loose = secrets.SettingsInput{Settings: s.Settings}
	loose.GrantedReveals = true
	f.call(f.admin, "PUT", settings, loose, 400)
	loose.Reason = "The shop's team looks after its own"
	if f.decode(f.call(f.admin, "PUT", settings, loose, 202), &s); s.GrantedReveals || s.Pending == nil || !s.Pending.Granted {
		t.Fatalf("one administrator let others ask for values: %+v", s)
	}
	f.call(bob, "POST", "/api/secrets/"+y.ID+"/reveal", reason, 403)
	f.approve(f.other, "approve", 200)
	if f.decode(f.call(f.admin, "GET", settings, nil, 200), &s); !s.GrantedReveals {
		t.Fatalf("after the approval: %+v", s)
	}
	f.call(bob, "POST", path+"/reveal", reason, 403)
	got = reveal(bob, "/api/secrets/"+y.ID+"/reveal", reason, 202)
	if got.State != "waiting" || got.Value != "" {
		t.Fatal("a reveal by somebody else does not wait")
	}
	f.approve(bob, "approve", 404)
	f.approve(f.admin, "approve", 200)
	var mine secrets.MyAccess
	if f.decode(f.call(bob, "GET", "/api/secret-access/mine", nil, 200), &mine); len(mine.Reveals) != 1 || !mine.Reveals[0].Request.CanOpen {
		t.Fatalf("bob's reveals: %+v", mine.Reveals)
	}
	if v := reveal(bob, "/api/secrets/"+y.ID+"/reveal/"+got.RequestID+"/open", nil, 200); !slices.Contains(f.planted, v.Value) {
		t.Fatal("an approved reveal does not open")
	}
	f.call(bob, "POST", "/api/secrets/"+y.ID+"/reveal/"+got.RequestID+"/open", nil, 409)

	// Whoever gave bob the right cannot be the second administrator for a
	// secret that needs one: they could be the same person.
	f.call(f.admin, "POST", path+"/access", secrets.AccessInput{PrincipalKind: "user", PrincipalID: bobID, Rights: []string{"reveal"}, AppliesKind: "any"}, 201)
	got = reveal(bob, path+"/reveal", reason, 202)
	f.approve(f.admin, "approve", 403)
	f.call(bob, "POST", path+"/reveal/"+got.RequestID+"/open", nil, 409)
	f.approve(f.other, "approve", 200)
	if v := reveal(bob, path+"/reveal/"+got.RequestID+"/open", nil, 200); v.Value != value {
		t.Fatal("the other administrator's approval does not count")
	}
	f.exec(`UPDATE users SET status='disabled' WHERE username='second-admin'`)
	f.call(bob, "POST", path+"/reveal", reason, 409)
	f.exec(`UPDATE users SET status='active' WHERE username='second-admin'`)

	// All to production only is a step down too; back to none as well.
	s.SecondApprover = true
	f.decode(f.call(f.admin, "PUT", settings, s.Settings, 200), &s)
	loose = secrets.SettingsInput{Settings: s.Settings, Reason: "Only production matters"}
	loose.SecondApprover = false
	if f.decode(f.call(f.admin, "PUT", settings, loose, 202), &s); !s.SecondApprover || !s.Pending.ProductionOnly {
		t.Fatalf("stepped down alone: %+v", s)
	}
	f.approve(f.other, "approve", 200)
	if f.decode(f.call(f.admin, "GET", settings, nil, 200), &s); s.SecondApprover || !s.ProductionApprover {
		t.Fatalf("after the approval: %+v", s)
	}
	f.sweep()
}
