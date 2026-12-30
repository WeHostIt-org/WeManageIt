package server

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// resellersCovered names the routes TestTenantResellers tries, for
// TestTenancyOpenModules: a tenant that is no reseller has none of them.
func (f tenancyFixture) resellersCovered(cover func(...string), ann, otto, vera *http.Client) {
	routes := []string{"GET /api/tenant/customers", "POST /api/tenant/customers", "GET /api/tenant/customers/{id}", "PUT /api/tenant/customers/{id}", "GET /api/tenant/customers/{id}/members",
		"POST /api/tenant/customers/{id}/invitation", "POST /api/tenant/customers/{id}/suspend", "POST /api/tenant/customers/{id}/resume", "POST /api/tenant/customers/{id}/archive", "POST /api/tenant/customers/{id}/support"}
	cover(routes...)
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		path = strings.Replace(path, "{id}", "3", 1)
		var body any
		if method != "GET" {
			body = map[string]any{}
		}
		f.expect(ann, method, path, body, nil, 404, "")
		f.expect(otto, method, path, body, nil, 403, "")
		f.expect(vera, method, path, body, nil, 403, "")
	}
}

// TestTenantResellers covers a reseller and its customers: only where the
// platform allows it, one level deep, within the reseller's own limits and
// allow-lists, and apart from each other and from the reseller.
func TestTenantResellers(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantresellers")
	db := f.app.Auth.DB
	plan := func(name string, limits map[string]any) int64 {
		var p tenancy.Plan
		f.decode(f.expect(f.admin, "POST", "/api/tenancy/plans", map[string]any{"name": name, "limits": limits}, nil, 201, ""), &p)
		return p.ID
	}
	starter, business, secret := plan("Starter", map[string]any{"members": map[string]any{"hard": 2}}), plan("Business", map[string]any{}), plan("Unlisted", map[string]any{})
	settings := fmt.Sprintf("/api/tenants/%d/reseller", alpha)
	const route = "/api/tenant/customers"

	// Off until the platform turns it on, with plans to give.
	f.expect(ann, "GET", route, nil, nil, 404, "")
	f.expect(ann, "PUT", settings, map[string]any{"enabled": true, "most": 5, "allPlans": true, "version": 0}, nil, 404, "")
	f.expect(f.admin, "PUT", settings, map[string]any{"enabled": true, "most": 2, "version": 0}, nil, 400, "Choose the plans the reseller may give, or all of them")
	f.expect(f.admin, "PUT", settings, map[string]any{"enabled": true, "most": 2, "plans": []int64{99999}, "version": 0}, nil, 400, "One of those plans does not exist")
	f.expect(f.admin, "PUT", settings, map[string]any{"enabled": true, "most": 2, "plans": []int64{starter, business}, "version": 0}, nil, 200, "")
	f.expect(f.admin, "PUT", settings, map[string]any{"enabled": true, "most": 3, "plans": []int64{starter}, "version": 0}, nil, 409, "")
	f.limits(alpha, map[string]any{"pullRegistries": []string{"ghcr.io/alpha/*"}, "egressHosts": []string{"*.alpha.example.com"}})

	var page tenancy.Customers
	f.decode(f.expect(ann, "GET", route, nil, nil, 200, ""), &page)
	if page.Most != 2 || len(page.Plans) != 2 || len(page.Customers) != 0 {
		t.Fatalf("a new reseller's page is %+v", page)
	}
	otto := f.join(ann, "operator", "otto")
	f.expect(otto, "GET", route, nil, nil, 403, "")

	// A customer gets one of those plans and no more reach than the reseller.
	input := func(slug string, change map[string]any) map[string]any {
		in := map[string]any{"slug": slug, "name": strings.ToUpper(slug), "planId": starter}
		for k, v := range change {
			in[k] = v
		}
		return in
	}
	f.expect(ann, "POST", route, input("cust-one", map[string]any{"planId": secret}), nil, 400, "That plan is not one you may give")
	f.expect(ann, "POST", route, input("cust-one", map[string]any{"planId": nil}), nil, 400, "Choose a plan")
	f.expect(ann, "POST", route, input("bravo", nil), nil, 409, "That slug is taken; choose another")
	f.says(ann, "POST", route, input("cust-one", map[string]any{"access": map[string]any{"pullRegistries": []string{"docker.io/library/*"}}}), 400, "You may not pull images from")
	f.says(ann, "POST", route, input("cust-one", map[string]any{"access": map[string]any{"egressHosts": []string{"evil.example.com"}}}), 400, "You may not reach")
	f.says(ann, "POST", route, input("cust-one", map[string]any{"access": map[string]any{"ownServers": true}}), 400, "does not let you connect servers")
	create := func(slug string) tenancy.CreatedCustomer {
		t.Helper()
		var out tenancy.CreatedCustomer
		f.decode(f.expect(ann, "POST", route, input(slug, nil), nil, 201, ""), &out)
		return out
	}
	one, two := create("cust-one"), create("cust-two")
	f.says(ann, "POST", route, input("cust-three", nil), 409, "as many customers as your provider lets you have")
	f.accept(one.Invitation.Token, "cora")
	f.accept(two.Invitation.Token, "theo")
	cora, theo := f.login("cora", "cust-one", 200), f.login("theo", "cust-two", 200)
	oneID, twoID := tenant.ID(one.Customer.ID), tenant.ID(two.Customer.ID)
	onePath := fmt.Sprintf("%s/%d", route, oneID)

	// Apart from the reseller, its siblings and everyone else: the reseller
	// has no way in without support access, and nobody but it sees customers.
	f.expect(ann, "GET", "/api/tenant", nil, map[string]string{"X-WMI-Tenant": "cust-one"}, 403, "")
	f.expect(cora, "GET", route, nil, nil, 404, "")
	f.expect(cora, "GET", fmt.Sprintf("%s/%d", route, twoID), nil, nil, 404, "")
	f.expect(ann, "GET", fmt.Sprintf("%s/%d", route, bravo), nil, nil, 404, "")
	f.expect(ann, "GET", fmt.Sprintf("%s/%d", route, alpha), nil, nil, 404, "")
	f.expect(ben, "GET", onePath, nil, nil, 404, "")
	f.decode(f.expect(ann, "GET", route, nil, nil, 200, ""), &page)
	if len(page.Customers) != 2 || page.Customers[0].Members != 1 || page.Customers[0].PlanName != "Starter" {
		t.Fatalf("customers: %+v", page.Customers)
	}
	f.says(ann, "GET", onePath+"/members", nil, 200, `"cora"`)
	f.expect(ann, "POST", onePath+"/invitation", nil, nil, 409, "This customer has members, who invite others themselves")

	// One level: a customer is no reseller, and a reseller no customer.
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/reseller", oneID), map[string]any{"enabled": true, "most": 5, "allPlans": true, "version": 0}, nil, 409, "A reseller's customer cannot be a reseller itself")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/parent", alpha), map[string]any{"resellerId": bravo}, nil, 409, "A reseller cannot be another's customer")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/parent", bravo), map[string]any{"resellerId": oneID}, nil, 400, "That tenant is not a reseller")
	f.says(f.admin, "PUT", settings, map[string]any{"enabled": false, "most": 2, "allPlans": true, "version": 1}, 409, "Move them out first")
	f.says(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/archive", alpha), map[string]any{"confirm": "alpha"}, 409, "This reseller has customers")

	// What the platform takes from the reseller, its customers lose too.
	f.expect(cora, "GET", "/api/tenant/secrets", nil, nil, 200, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alpha), map[string]any{"withheld": []string{"tenant/secrets"}}, nil, 200, "")
	f.expect(cora, "GET", "/api/tenant/secrets", nil, nil, 404, "")
	f.expect(ben, "GET", "/api/tenant/secrets", nil, nil, 200, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alpha), map[string]any{"withheld": []string{}}, nil, 200, "")
	hosts := func(want ...string) {
		t.Helper()
		got, err := f.app.Tenancy.EgressHosts(f.ctx, oneID)
		if err != nil || strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatalf("a customer may reach %v, not %v (%v)", got, want, err)
		}
	}
	hosts("*.alpha.example.com")
	f.limits(alpha, map[string]any{"egressHosts": []string{"api.alpha.example.com"}})
	hosts("api.alpha.example.com")
	f.limits(alpha, map[string]any{"egressHosts": []string{"other.example.com"}})
	hosts("nothing.invalid")

	// The reseller's limit holds it and its customers together, also when
	// several of them add at once; bravo does not count.
	quota := fmt.Sprintf("/api/tenants/%d/quota", alpha)
	f.expect(f.admin, "PUT", quota, map[string]any{"overrides": map[string]any{"members": map[string]any{"hard": 5}}, "version": 0}, nil, 200, "")
	before := 0
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM tenant_members WHERE tenant_id=ANY($1) AND removed_at IS NULL`, []int64{alpha, int64(oneID), int64(twoID)}).Scan(&before); err != nil || before != 4 {
		t.Fatalf("%d members before (%v)", before, err)
	}
	var links []string
	for _, c := range []*http.Client{cora, theo, ann} {
		links = append(links, f.invite(c, "viewer"))
	}
	var wg sync.WaitGroup
	codes := make([]int, len(links))
	for i, token := range links {
		wg.Go(func() {
			codes[i], _ = f.do(anonymous(), "POST", "/api/tenancy/invitations/accept", map[string]string{"token": token, "username": fmt.Sprintf("late%d", i), "password": "a-late-long-password"}, nil)
		})
	}
	wg.Wait()
	after := 0
	_ = db.QueryRow(f.ctx, `SELECT count(*) FROM tenant_members WHERE tenant_id=ANY($1) AND removed_at IS NULL`, []int64{alpha, int64(oneID), int64(twoID)}).Scan(&after)
	if after != 5 {
		t.Fatalf("a limit of 5 members for a reseller and its customers let in %d (answers %v)", after, codes)
	}
	var q tenancy.Quota
	f.decode(f.expect(f.admin, "GET", quota, nil, nil, 200, ""), &q)
	for _, u := range q.Usage {
		if u.Kind == "members" && (u.Used != 5 || u.Customers < 2 || u.State != "at") {
			t.Fatalf("the reseller's members meter is %+v", u)
		}
	}
	f.join(ben, "viewer", "vic")
	// Kinds their own modules count get what the others leave.
	f.expect(f.admin, "PUT", quota, map[string]any{"overrides": map[string]any{"ai_tokens": map[string]any{"hard": 1000}}, "version": 1}, nil, 200, "")
	if _, err := db.Exec(f.ctx, `INSERT INTO ai_usage(tenant_id,workspace_id,provider,model,month,input_tokens,output_tokens) VALUES($1,gen_random_uuid(),'p','m',date_trunc('month',now() AT TIME ZONE 'UTC')::date,500,200)`, int64(twoID)); err != nil {
		t.Fatal(err)
	}
	if most := tenancy.HardLimit(f.ctx, db, oneID, "ai_tokens"); most == nil || *most != 300 {
		t.Fatalf("a sibling used 700 of 1000 tokens, yet this customer has %v", most)
	}
	if most := tenancy.HardLimit(f.ctx, db, twoID, "ai_tokens"); most == nil || *most != 1000 {
		t.Fatalf("the customer that used them has %v", most)
	}
	if most := tenancy.HardLimit(f.ctx, db, tenant.ID(bravo), "ai_tokens"); most != nil {
		t.Fatalf("bravo has a limit of %d", *most)
	}

	// Support access: a viewer, in every Activity log, ended with the
	// person's place in the reseller.
	f.expect(ann, "POST", onePath+"/support", map[string]any{"reason": "Look at their stack"}, nil, 201, "")
	visit := f.login("ann", "alpha", 200)
	enter := func(slug string, status int) {
		t.Helper()
		f.expect(visit, "POST", "/api/tenancy/switch", map[string]any{"tenant": slug}, nil, status, "")
	}
	enter("cust-two", 403)
	enter("cust-one", 200)
	f.expect(visit, "GET", "/api/tenant/secrets", nil, nil, 200, "")
	f.expect(visit, "POST", "/api/tenant/secrets", map[string]any{"name": "x", "value": "y"}, nil, 403, "")
	f.says(cora, "GET", "/api/tenant/activity", nil, 200, "Look at their stack")
	f.says(ann, "GET", "/api/tenant/activity", nil, 200, "Look at their stack")
	role := func(role string) {
		t.Helper()
		if _, err := db.Exec(f.ctx, `UPDATE tenant_members SET role=$2 WHERE tenant_id=$1 AND user_id=(SELECT id FROM users WHERE username='ann')`, alpha, role); err != nil {
			t.Fatal(err)
		}
	}
	role("operator")
	if me := f.me(visit); me.Current != nil && me.Current.Slug == "cust-one" {
		t.Fatal("someone who no longer manages the reseller still sees its customer")
	}
	role("owner")
	enter("cust-one", 200)

	// Suspending is read-only, and the reseller ends only its own.
	f.expect(ann, "POST", onePath+"/suspend", map[string]any{"reason": "Not paid"}, nil, 200, "")
	f.expect(cora, "GET", "/api/tenant", nil, nil, 200, "")
	f.expect(cora, "POST", "/api/tenant/secrets", map[string]any{"name": "x", "value": "y"}, nil, 403, "")
	f.expect(ann, "POST", onePath+"/resume", nil, nil, 200, "")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/suspend", oneID), map[string]any{"reason": "By the platform"}, nil, 200, "")
	f.says(ann, "POST", onePath+"/resume", nil, 409, "only your provider can resume it")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/resume", oneID), nil, nil, 200, "")

	// Changing one, with its version.
	f.expect(ann, "PUT", onePath, map[string]any{"name": "One Ltd", "planId": business, "version": 99}, nil, 409, "")
	var detail tenancy.CustomerDetail
	f.decode(f.expect(ann, "GET", onePath, nil, nil, 200, ""), &detail)
	f.decode(f.expect(ann, "PUT", onePath, map[string]any{"name": "One Ltd", "planId": business, "version": detail.Customer.Version}, nil, 200, ""), &detail)
	if detail.Customer.Name != "One Ltd" || detail.Customer.PlanName != "Business" {
		t.Fatalf("changed customer: %+v", detail.Customer)
	}

	// Moved out, a customer is out of the reseller's sight at once.
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/parent", oneID), map[string]any{"resellerId": nil}, nil, 200, "")
	f.expect(ann, "GET", onePath, nil, nil, 404, "")
	enter("cust-one", 403)
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/parent", oneID), map[string]any{"resellerId": alpha}, nil, 200, "")
	enter("cust-one", 403)

	// Archiving needs the slug, and frees a place.
	twoPath := fmt.Sprintf("%s/%d", route, twoID)
	f.expect(ann, "POST", twoPath+"/archive", map[string]any{"confirm": "cust-one"}, nil, 400, "Type the tenant's slug to confirm")
	f.expect(ann, "POST", twoPath+"/archive", map[string]any{"confirm": "cust-two"}, nil, 200, "")
	f.expect(theo, "GET", "/api/tenant", nil, nil, 409, "")
	create("cust-three")
}
