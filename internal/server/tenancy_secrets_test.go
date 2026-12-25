package server

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// tenantSecrets is the part of TestTenancyOpenModules for a tenant's own
// secrets: who may do what, that a value reaches a Stack's deployment and
// nothing else, and that neither the other tenant's nor the platform's can
// be named, read or seen.
func (f tenancyFixture) tenantSecrets(cover func(...string), clean func(string, string, []byte), agent *fakeAgent, server string, alphaID int64, ann, otto, vera, ben *http.Client, annKey string, svc func(string) string) {
	t, db := f.t, f.app.Auth.DB
	cover("GET /api/tenant/secrets", "POST /api/tenant/secrets", "PUT /api/tenant/secrets/{id}", "DELETE /api/tenant/secrets/{id}", "POST /api/tenant/secrets/{id}/reveal",
		"PUT /api/tenant/secret-settings", "POST /api/tenant/secret-requests/{id}/{action}")
	const (
		path   = "/api/tenant/secrets"
		value  = "alpha$Value-Kq7vTz4mRk9w"
		second = "alphaSecond-Xc2pLh6sVq7d"
		bravos = "bravo-secret-Zr6tYb9cQf4m"
		core   = "platform-secret-Nw3eHs8kPw"
	)
	key := map[string]string{"Authorization": "Bearer " + annKey}
	hidden := func(what string, body []byte) {
		t.Helper()
		clean("alpha", what, body)
		for _, v := range []string{value, strings.ReplaceAll(value, "$", "$$"), second, bravos, core} {
			if strings.Contains(string(body), v) {
				t.Errorf("%s holds a secret's value", what)
			}
		}
	}
	type list struct {
		Items []struct {
			ID, Name string
			Version  int
			Stacks   []string
			UsedAt   *string
		}
		SecondApprover bool
		Requests       []struct {
			ID, Kind, State string
			Mine            bool
		}
	}
	read := func(c *http.Client) (out list) {
		t.Helper()
		body := f.expect(c, "GET", path, nil, nil, 200, "")
		hidden("GET "+path, body)
		f.decode(body, &out)
		return out
	}

	// The platform and bravo each have a secret with the same name.
	f.expect(f.admin, "PUT", "/api/shared-values/DB_PASSWORD", map[string]any{"value": core, "secret": true, "version": 0}, nil, 200, "")
	f.expect(f.admin, "PUT", "/api/shared-values/CORE_ONLY", map[string]any{"value": core, "secret": true, "version": 0}, nil, 200, "")
	var made, bravo struct{ ID string }
	f.decode(f.expect(ben, "POST", path, map[string]any{"name": "DB_PASSWORD", "value": bravos}, nil, 201, ""), &bravo)
	f.expect(ben, "POST", path, map[string]any{"name": "BRAVO_ONLY", "value": bravos}, nil, 201, "")

	// Only Owners and Admins make one, in a browser.
	in := map[string]any{"name": "DB_PASSWORD", "value": value, "purpose": "The shop's database"}
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "POST", path, in, nil, 403, "Your role in this tenant does not allow this")
	}
	f.expect(anonymous(), "POST", path, in, key, 403, "Your role in this tenant does not allow this")
	for _, bad := range []map[string]any{{"name": "1x", "value": "v"}, {"name": "A B", "value": "v"}, {"name": "EMPTY"}, {"name": "NUL", "value": "a\x00b"}, {"name": "BIG", "value": strings.Repeat("x", 33<<10)}} {
		f.expect(ann, "POST", path, bad, nil, 400, "")
	}
	body := f.expect(ann, "POST", path, in, nil, 201, "")
	hidden("a create", body)
	f.decode(body, &made)
	f.expect(ann, "POST", path, in, nil, 409, "A secret with this name exists")
	if got := read(vera); len(got.Items) != 1 || got.Items[0].Name != "DB_PASSWORD" || got.Items[0].UsedAt != nil || len(got.Requests) != 0 {
		t.Fatalf("a viewer's list %+v", got)
	}

	// A Stack names it. The agent gets the value; the saved file, the
	// answer and the lists do not.
	file := svc("    environment:\n      PASSWORD: ${secret:DB_PASSWORD}\n")
	for _, name := range []string{"BRAVO_ONLY", "CORE_ONLY"} {
		f.expect(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": server, "name": "secretive", "definition": strings.ReplaceAll(file, "DB_PASSWORD", name)}, nil, 400, "There is no secret named "+name)
	}
	before := agent.recorded()
	var stack struct {
		ID       string
		Deployed bool
		Output   string
	}
	body = f.expect(ann, "POST", "/api/tenant/stacks", map[string]any{"serverId": server, "name": "secretive", "definition": file}, nil, 201, "")
	hidden("a deployment", body)
	f.decode(body, &stack)
	sent := ""
	for _, task := range agent.since(before) {
		if task.Kind == "compose" {
			sent += task.Definition
		}
	}
	if !stack.Deployed || !strings.Contains(stack.Output, "[REDACTED]") || !strings.Contains(sent, strings.ReplaceAll(value, "$", "$$")) || strings.Contains(sent, "${secret:") {
		t.Fatalf("the Stack did not get its secret: %+v", stack)
	}
	var one struct {
		Definition string
		Version    int
	}
	body = f.expect(vera, "GET", "/api/tenant/stacks/"+stack.ID, nil, nil, 200, "")
	hidden("a Stack", body)
	if f.decode(body, &one); one.Definition != file {
		t.Fatalf("the saved file %q", one.Definition)
	}
	if got := read(ann).Items[0]; len(got.Stacks) != 1 || got.Stacks[0] != "secretive" || got.UsedAt == nil {
		t.Fatalf("the use is not known: %+v", got)
	}
	f.expect(ann, "DELETE", path+"/"+made.ID, map[string]any{"confirm": "DB_PASSWORD"}, nil, 409, "Still used by the Stack secretive. Remove it there first.")

	// bravo reaches none of it by its ID.
	for _, id := range []string{made.ID, "00000000-0000-4000-8000-000000000000", "not-an-id"} {
		f.expect(ben, "PUT", path+"/"+id, map[string]any{"value": "x", "version": 1}, nil, 404, "Secret not found")
		f.expect(ben, "DELETE", path+"/"+id, map[string]any{"confirm": "DB_PASSWORD"}, nil, 404, "Secret not found")
		f.expect(ben, "POST", path+"/"+id+"/reveal", map[string]any{"reason": "Looking around"}, nil, 404, "Secret not found")
		f.expect(ben, "POST", "/api/tenant/secret-requests/"+id+"/approve", nil, nil, 404, "Request not found")
	}

	// A reveal: an Owner or Admin, a reason, a recent sign-in.
	reveal := path + "/" + made.ID + "/reveal"
	why := map[string]any{"reason": "Checking a sign-in"}
	var shown struct{ State, Value string }
	f.expect(otto, "POST", reveal, why, nil, 403, "")
	f.expect(anonymous(), "POST", reveal, why, key, 403, "")
	f.expect(ann, "POST", reveal, map[string]any{"reason": "no"}, nil, 400, "")
	age := func(interval string) {
		t.Helper()
		if _, err := db.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now()-$1::interval`, interval); err != nil {
			t.Fatal(err)
		}
	}
	age("1 hour")
	body = f.expect(ann, "POST", reveal, why, nil, 403, "")
	hidden("a refused reveal", body)
	age("0")
	if f.decode(f.expect(ann, "POST", reveal, why, nil, 200, ""), &shown); shown.State != "revealed" || shown.Value != value {
		t.Fatal("the reveal did not answer with the value")
	}

	// With the second approver on, another Admin answers and the person who
	// asked opens it, once.
	f.expect(otto, "PUT", "/api/tenant/secret-settings", map[string]any{"secondApprover": true}, nil, 403, "")
	f.expect(ann, "PUT", "/api/tenant/secret-settings", map[string]any{"secondApprover": true}, nil, 200, "")
	body = f.expect(ann, "POST", reveal, why, nil, 202, "")
	hidden("a waiting reveal", body)
	asked := read(ann)
	if !asked.SecondApprover || len(asked.Requests) != 1 || !asked.Requests[0].Mine || asked.Requests[0].State != "waiting" {
		t.Fatalf("the request: %+v", asked.Requests)
	}
	request := "/api/tenant/secret-requests/" + asked.Requests[0].ID
	f.expect(ann, "POST", request+"/approve", nil, nil, 403, "")
	f.expect(ann, "POST", request+"/open", nil, nil, 409, "")
	f.expect(otto, "POST", request+"/approve", nil, nil, 403, "Your role in this tenant does not allow this")
	role := func(name string) {
		t.Helper()
		if _, err := db.Exec(f.ctx, `UPDATE tenant_members m SET role=$1 FROM users u WHERE u.id=m.user_id AND u.username='otto' AND m.tenant_id=$2`, name, alphaID); err != nil {
			t.Fatal(err)
		}
	}
	role("admin")
	f.expect(otto, "POST", request+"/open", nil, nil, 403, "")
	f.expect(otto, "POST", request+"/grant", nil, nil, 404, "")
	f.expect(otto, "POST", request+"/approve", nil, nil, 200, "")
	f.expect(otto, "POST", request+"/reject", nil, nil, 409, "")
	shown.Value = ""
	if f.decode(f.expect(ann, "POST", request+"/open", nil, nil, 200, ""), &shown); shown.Value != value {
		t.Fatal("the approved reveal did not answer with the value")
	}
	f.expect(ann, "POST", request+"/open", nil, nil, 409, "")
	// The Admin it constrains cannot turn it off alone.
	const settings = "/api/tenant/secret-settings"
	off := map[string]any{"secondApprover": false, "reason": "The team is one person now"}
	notices := func() (n int) {
		t.Helper()
		if err := db.QueryRow(tenant.AsPlatform(f.ctx), `SELECT count(*) FROM user_notifications WHERE context='Secrets' AND tenant_id=$1`, alphaID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	f.expect(ann, "PUT", settings, map[string]any{"secondApprover": false}, nil, 400, "")
	f.expect(ann, "PUT", settings, off, nil, 202, "")
	f.expect(ann, "PUT", settings, off, nil, 409, "")
	ask := func() string {
		t.Helper()
		got := read(ann)
		if !got.SecondApprover || got.Requests[0].Kind != "settings" || got.Requests[0].State != "waiting" {
			t.Fatalf("turned off alone: %+v", got)
		}
		return "/api/tenant/secret-requests/" + got.Requests[0].ID
	}
	request = ask()
	f.expect(ann, "POST", request+"/approve", nil, nil, 403, "")
	f.expect(ann, "POST", request+"/open", nil, nil, 409, "")
	f.expect(ben, "POST", request+"/approve", nil, nil, 404, "Request not found")
	f.expect(otto, "POST", request+"/reject", nil, nil, 200, "")
	if !read(ann).SecondApprover || notices() != 0 {
		t.Fatal("a rejected request turned the second approver off")
	}
	f.expect(ann, "PUT", settings, off, nil, 202, "")
	f.expect(otto, "POST", ask()+"/approve", nil, nil, 200, "")
	if read(ann).SecondApprover || notices() == 0 {
		t.Fatal("an approved request did not turn the second approver off, or told nobody")
	}
	// The only Owner or Admin can, with a reason, and everybody is told.
	told := notices()
	f.expect(ann, "PUT", settings, map[string]any{"secondApprover": true}, nil, 200, "")
	var roles []byte
	if err := db.QueryRow(tenant.AsPlatform(f.ctx), `SELECT jsonb_object_agg(user_id::text,role) FROM tenant_members WHERE tenant_id=$1 AND removed_at IS NULL`, alphaID).Scan(&roles); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(tenant.AsPlatform(f.ctx), `UPDATE tenant_members m SET role='viewer' FROM users u WHERE u.id=m.user_id AND u.username<>'ann' AND m.role IN ('owner','admin') AND m.tenant_id=$1`, alphaID); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "PUT", settings, map[string]any{"secondApprover": false}, nil, 400, "")
	f.expect(ann, "PUT", settings, off, nil, 200, "")
	if read(ann).SecondApprover || notices() != told+1 {
		t.Fatal("the only Admin could not turn the second approver off, or it was not told")
	}
	if _, err := db.Exec(tenant.AsPlatform(f.ctx), `UPDATE tenant_members SET role=$2::jsonb->>(user_id::text) WHERE tenant_id=$1 AND removed_at IS NULL`, alphaID, roles); err != nil {
		t.Fatal(err)
	}
	role("operator")

	// A new value reaches the Stack at its next deployment.
	f.expect(ann, "PUT", path+"/"+made.ID, map[string]any{"value": second, "version": 9}, nil, 409, "")
	f.expect(ann, "PUT", path+"/"+made.ID, map[string]any{"value": second, "version": 1}, nil, 200, "")
	before = agent.recorded()
	hidden("a second deployment", f.expect(otto, "POST", "/api/tenant/stacks/"+stack.ID+"/deploy", nil, nil, 200, ""))
	sent = ""
	for _, task := range agent.since(before) {
		sent += task.Definition
	}
	if !strings.Contains(sent, second) {
		t.Fatal("the Stack did not get the new value")
	}
	before = agent.recorded()
	f.expect(ann, "DELETE", "/api/tenant/stacks/"+stack.ID, map[string]any{"confirm": "secretive"}, nil, 200, "")
	for _, task := range agent.since(before) {
		if strings.Contains(task.Definition, second) {
			t.Fatal("removing a Stack sent a secret")
		}
	}
	f.expect(ann, "DELETE", path+"/"+made.ID, map[string]any{"confirm": "db"}, nil, 400, "")
	f.expect(ann, "DELETE", path+"/"+made.ID, map[string]any{"confirm": "DB_PASSWORD"}, nil, 200, "")
	if got := read(ann); len(got.Items) != 0 {
		t.Fatalf("after the delete: %+v", got)
	}

	// A value sealed for no row, as an older table would have it, is
	// refused: the platform's own values cannot be planted here.
	platformVault, _ := platform.NewVault(bytes.Repeat([]byte{2}, 32))
	var kept string
	if err := db.QueryRow(tenant.AsPlatform(f.ctx), `SELECT value FROM tenant_secrets WHERE id::text=$1`, bravo.ID).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	plant := func(sealed string) {
		t.Helper()
		if _, err := db.Exec(tenant.AsPlatform(f.ctx), `UPDATE tenant_secrets SET value=$2 WHERE id::text=$1`, bravo.ID, sealed); err != nil {
			t.Fatal(err)
		}
	}
	plant(platformVault.Seal(core))
	hidden("an unbound value", f.expect(ben, "POST", path+"/"+bravo.ID+"/reveal", why, nil, 500, "Could not read the secret"))
	plant(kept)

	// bravo's is untouched, and values are nowhere in the clear: the rows,
	// both trails, the platform's inventory.
	f.decode(f.expect(ben, "POST", path+"/"+bravo.ID+"/reveal", why, nil, 200, ""), &shown)
	if shown.Value != bravos {
		t.Fatal("bravo's secret changed")
	}
	hidden("alpha's activity", f.expect(ann, "GET", "/api/tenant/activity", nil, nil, 200, ""))
	for _, table := range []string{"tenant_secrets", "tenant_secret_requests", "audit", "secret_inventory", "secret_usages", "stacks"} {
		var leaks int
		if err := db.QueryRow(tenant.AsPlatform(f.ctx), fmt.Sprintf(`SELECT count(*) FROM %s x WHERE position($1 in to_jsonb(x)::text)>0 OR position($2 in to_jsonb(x)::text)>0 OR position($3 in to_jsonb(x)::text)>0`, table), value, second, bravos).Scan(&leaks); err != nil {
			t.Fatal(err)
		}
		if leaks != 0 {
			t.Errorf("%d rows of %s hold a tenant's secret", leaks, table)
		}
	}
	if inventory := string(f.expect(f.admin, "POST", "/api/secrets/scan", nil, nil, 200, "")); strings.Contains(inventory, "BRAVO_ONLY") || strings.Contains(inventory, bravos) {
		t.Fatal("the platform's inventory lists a tenant's secret")
	}
	var reveals int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='tenancy.secret.reveal' AND tenant_id=$1`, alphaID).Scan(&reveals); err != nil || reveals != 2 {
		t.Fatalf("%d reveals in alpha's trail, %v", reveals, err)
	}
}
