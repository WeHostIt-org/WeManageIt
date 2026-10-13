package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// scim calls the SCIM API with a connector token.
func (f authFixture) scim(t *testing.T, token, method, path string, body any, status int) map[string]any {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Content-Type", "application/scim+json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func entraUser(name, external string, active bool) map[string]any {
	return map[string]any{
		"schemas":    []string{scimUserSchema, "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"},
		"externalId": external, "userName": name, "active": active, "displayName": strings.ToUpper(name[:1]) + name[1:],
		"name":   map[string]string{"givenName": "Ana", "familyName": "Lopez", "formatted": "Ana Lopez"},
		"emails": []map[string]any{{"primary": true, "type": "work", "value": name + "@example.org"}},
		"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User": map[string]string{"department": "Platform"},
	}
}

func TestSCIMProvisioning(t *testing.T) {
	f := fixture(t)
	idp := newIdP(t, f)
	p := idp.provider(t, "Entra", ProviderPolicy{}, "")
	conn := decode[Connector](t, f.call(t, "POST", "/api/iam/scim", map[string]any{"name": "Entra provisioning", "providerId": p.ID, "identityClaim": "oid", "deprovision": "suspend", "enabled": true}, f.admin, 200))
	if !strings.HasPrefix(conn.Token, "wmis_") {
		t.Fatalf("%+v", conn)
	}
	token := conn.Token
	if e := f.scim(t, "", "GET", "/scim/v2/Users", nil, 401); e["schemas"].([]any)[0] != scimErrorSchema {
		t.Fatal(e)
	}
	f.scim(t, "wmis_wrong", "GET", "/scim/v2/Users", nil, 401)
	if cfg := f.scim(t, token, "GET", "/scim/v2/ServiceProviderConfig", nil, 200); cfg["patch"].(map[string]any)["supported"] != true {
		t.Fatal(cfg)
	}
	f.scim(t, token, "GET", "/scim/v2/Schemas", nil, 200)
	f.scim(t, token, "GET", "/scim/v2/ResourceTypes", nil, 200)

	// Create, then conflicts on the same externalId or an existing name.
	ana := f.scim(t, token, "POST", "/scim/v2/Users", entraUser("ana", "oid-ana", true), 201)
	anaID := ana["id"].(string)
	if ana["userName"] != "ana" || ana["active"] != true || ana["externalId"] != "oid-ana" || ana["emails"].([]any)[0].(map[string]any)["value"] != "ana@example.org" {
		t.Fatal(ana)
	}
	f.scim(t, token, "POST", "/scim/v2/Users", entraUser("ana2", "oid-ana", true), 409)
	f.scim(t, token, "POST", "/scim/v2/Users", entraUser("administrator", "oid-admin", true), 409)
	f.scim(t, token, "POST", "/scim/v2/Users", map[string]any{"userName": "x"}, 400)
	f.scim(t, token, "POST", "/scim/v2/Users", entraUser("ben", "oid-ben", true), 201)
	// Filters and paging.
	list := f.scim(t, token, "GET", `/scim/v2/Users?filter=userName%20eq%20%22ana%22`, nil, 200)
	if list["totalResults"] != float64(1) {
		t.Fatal(list)
	}
	list = f.scim(t, token, "GET", `/scim/v2/Users?filter=externalId%20eq%20%22oid-ben%22`, nil, 200)
	if list["totalResults"] != float64(1) || list["Resources"].([]any)[0].(map[string]any)["userName"] != "ben" {
		t.Fatal(list)
	}
	page := f.scim(t, token, "GET", "/scim/v2/Users?startIndex=2&count=1", nil, 200)
	if page["totalResults"] != float64(2) || page["itemsPerPage"] != float64(1) || page["startIndex"] != float64(2) {
		t.Fatal(page)
	}
	f.scim(t, token, "GET", `/scim/v2/Users?filter=title%20sw%20%22x%22`, nil, 400)
	// Another connector sees none of them, and the administrator account
	// is never visible to SCIM.
	other := decode[Connector](t, f.call(t, "POST", "/api/iam/scim", map[string]any{"name": "Okta", "deprovision": "offboard", "enabled": true}, f.admin, 200))
	if l := f.scim(t, other.Token, "GET", "/scim/v2/Users", nil, 200); l["totalResults"] != float64(0) {
		t.Fatal(l)
	}
	f.scim(t, other.Token, "GET", "/scim/v2/Users/"+anaID, nil, 404)
	f.scim(t, token, "GET", "/scim/v2/Users/"+f.id, nil, 404)

	// Entra's PATCH: string booleans, case-insensitive ops, extension
	// attributes ignored; a bad operation applies nothing.
	f.scim(t, token, "PATCH", "/scim/v2/Users/"+anaID, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{
		{"op": "Replace", "path": "displayName", "value": "Ana L."}, {"op": "Replace", "path": "password", "value": "x"}}}, 400)
	if u := f.scim(t, token, "GET", "/scim/v2/Users/"+anaID, nil, 200); u["displayName"] != "Ana" {
		t.Fatalf("partial patch applied: %v", u)
	}
	f.scim(t, token, "PATCH", "/scim/v2/Users/"+anaID, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{
		{"op": "Replace", "path": "displayName", "value": "Ana L."}, {"op": "Add", "path": "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department", "value": "Ops"}}}, 200)
	// Signing in through the provider links the provisioned account by the
	// configured claim, never by name or email.
	_, cookie := idp.signIn(t, p.ID, map[string]any{"sub": "pairwise-1", "oid": "oid-ana", "email": "ben@example.org"})
	if me := f.me(t, cookie); me["username"] != "ana" {
		t.Fatalf("signed in as %v", me)
	}
	// Deactivation suspends and ends sessions; reactivation lifts it.
	f.scim(t, token, "PATCH", "/scim/v2/Users/"+anaID, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{{"op": "Replace", "path": "active", "value": "False"}}}, 200)
	f.call(t, "GET", "/api/me", nil, cookie, 401)
	var status string
	_ = f.m.DB.QueryRow(context.Background(), `SELECT status FROM users WHERE id::text=$1`, anaID).Scan(&status)
	if status != "suspended" {
		t.Fatal(status)
	}
	f.scim(t, token, "PATCH", "/scim/v2/Users/"+anaID, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{{"op": "replace", "value": map[string]any{"active": true}}}}, 200)
	_ = f.m.DB.QueryRow(context.Background(), `SELECT status FROM users WHERE id::text=$1`, anaID).Scan(&status)
	if status != "active" {
		t.Fatal(status)
	}
	// An administrator's own suspension is not lifted by SCIM.
	f.call(t, "PUT", "/api/authentication/users/"+anaID, map[string]string{"status": "suspended", "reason": "Security review"}, f.admin, 200)
	f.scim(t, token, "PATCH", "/scim/v2/Users/"+anaID, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{{"op": "Replace", "path": "active", "value": false}}}, 200)
	f.scim(t, token, "PATCH", "/scim/v2/Users/"+anaID, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{{"op": "Replace", "path": "active", "value": true}}}, 200)
	_ = f.m.DB.QueryRow(context.Background(), `SELECT status FROM users WHERE id::text=$1`, anaID).Scan(&status)
	if status != "suspended" {
		t.Fatalf("SCIM lifted an administrator's suspension: %s", status)
	}
	report := decode[ScimReport](t, f.call(t, "GET", "/api/iam/scim/"+conn.ID+"/report", nil, f.admin, 200))
	if len(report.Drift) != 1 || !strings.Contains(report.Drift[0], "ana is suspended here") {
		t.Fatalf("%+v", report)
	}
	f.call(t, "PUT", "/api/authentication/users/"+anaID, map[string]string{"status": "active"}, f.admin, 200)

	// Groups: members it provisioned, memberships it owns, and roles from
	// the group.
	benID := f.scim(t, token, "GET", `/scim/v2/Users?filter=userName%20eq%20%22ben%22`, nil, 200)["Resources"].([]any)[0].(map[string]any)["id"].(string)
	g := f.scim(t, token, "POST", "/scim/v2/Groups", map[string]any{"schemas": []string{scimGroupSchema}, "displayName": "Platform Ops", "externalId": "grp-1", "members": []map[string]string{{"value": anaID}}}, 201)
	gid := g["id"].(string)
	f.scim(t, token, "POST", "/scim/v2/Groups", map[string]any{"displayName": "Other", "members": []map[string]string{{"value": f.id}}}, 400)
	f.scim(t, token, "POST", "/scim/v2/Groups", map[string]any{"displayName": "platform ops"}, 409)
	group := decode[[]Group](t, f.call(t, "GET", "/api/iam/groups", nil, f.admin, 200))
	var sg Group
	for _, x := range group {
		if x.ID == gid {
			sg = x
		}
	}
	if sg.Source != "scim:"+conn.ID || sg.ExternalID != "grp-1" {
		t.Fatalf("%+v", sg)
	}
	// An administrator gives the group a role; members get it.
	f.call(t, "PUT", "/api/iam/groups/"+gid, map[string]any{"name": "Platform Ops", "role": "operator", "version": sg.Version}, f.admin, 200)
	_, anaCookie := idp.signIn(t, p.ID, map[string]any{"sub": "pairwise-1", "oid": "oid-ana"})
	if me := f.me(t, anaCookie); me["role"] != "operator" {
		t.Fatal(me)
	}
	// A manual member stays through SCIM replacing the members.
	f.call(t, "PUT", "/api/iam/groups/"+gid+"/members/"+f.id, nil, f.admin, 200)
	f.scim(t, token, "PATCH", "/scim/v2/Groups/"+gid, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{{"op": "Add", "path": "members", "value": []map[string]string{{"value": benID}}}}}, 200)
	f.scim(t, token, "PATCH", "/scim/v2/Groups/"+gid, map[string]any{"schemas": []string{scimPatchSchema}, "Operations": []map[string]any{{"op": "Remove", "path": `members[value eq "` + anaID + `"]`}}}, 200)
	got := f.scim(t, token, "GET", "/scim/v2/Groups/"+gid, nil, 200)
	if ms := got["members"].([]any); len(ms) != 1 || ms[0].(map[string]any)["value"] != benID {
		t.Fatal(got)
	}
	members := decode[[]Member](t, f.call(t, "GET", "/api/iam/groups/"+gid+"/members", nil, f.admin, 200))
	if len(members) != 2 {
		t.Fatalf("%+v", members)
	}
	var role string
	_ = f.m.DB.QueryRow(context.Background(), `SELECT role FROM users WHERE id::text=$1`, anaID).Scan(&role)
	if role != "viewer" {
		t.Fatalf("role after leaving the group: %s", role)
	}
	f.scim(t, token, "PUT", "/scim/v2/Groups/"+gid, map[string]any{"displayName": "Platform Operations", "members": []map[string]string{}}, 200)
	members = decode[[]Member](t, f.call(t, "GET", "/api/iam/groups/"+gid+"/members", nil, f.admin, 200))
	if len(members) != 1 || members[0].Source != "manual" {
		t.Fatalf("%+v", members)
	}
	f.call(t, "DELETE", "/api/iam/groups/"+gid, nil, f.admin, 409)
	f.scim(t, token, "DELETE", "/scim/v2/Groups/"+gid, nil, 204)
	f.scim(t, token, "GET", "/scim/v2/Groups/"+gid, nil, 404)

	// An offboarding connector: deleting offboards, and SCIM never brings
	// the account back.
	carl := f.scim(t, other.Token, "POST", "/scim/v2/Users", entraUser("carl", "okta-carl", true), 201)["id"].(string)
	f.scim(t, other.Token, "PATCH", "/scim/v2/Users/"+carl, map[string]any{"Operations": []map[string]any{{"op": "replace", "path": "active", "value": false}}}, 200)
	var offboarded bool
	_ = f.m.DB.QueryRow(context.Background(), `SELECT offboarded_at IS NOT NULL FROM users WHERE id::text=$1`, carl).Scan(&offboarded)
	if !offboarded {
		t.Fatal("not offboarded")
	}
	if e := f.scim(t, other.Token, "PATCH", "/scim/v2/Users/"+carl, map[string]any{"Operations": []map[string]any{{"op": "replace", "path": "active", "value": true}}}, 400); e["scimType"] != "mutability" {
		t.Fatal(e)
	}
	f.scim(t, other.Token, "DELETE", "/scim/v2/Users/"+carl, nil, 204)
	f.scim(t, other.Token, "GET", "/scim/v2/Users/"+carl, nil, 404)
	// Rotating the token ends the old one.
	rotated := decode[map[string]string](t, f.call(t, "POST", "/api/iam/scim/"+conn.ID+"/token", nil, f.admin, 200))
	f.scim(t, token, "GET", "/scim/v2/Users", nil, 401)
	f.scim(t, rotated["token"], "GET", "/scim/v2/Users", nil, 200)
	var audits int
	_ = f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE actor='scim:Entra provisioning'`).Scan(&audits)
	if audits < 8 {
		t.Fatalf("%d SCIM audit entries", audits)
	}
}
