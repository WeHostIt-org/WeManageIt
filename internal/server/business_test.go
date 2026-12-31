package server

import (
	"testing"

	"wemanageit/internal/modules/business"
)

// Business arrives hidden, its rights reach it through the whole of Core,
// and a customers' organisation made in Work is a company at once.
func TestBusiness(t *testing.T) {
	f := newInfraFixture(t, "business", nil)
	ben := f.user("ben", "viewer")
	var v struct {
		Locks map[string]struct{ Mode string }
	}
	f.decode(f.call(ben, "GET", "/api/me/sections", nil, 200), &v)
	if v.Locks["business"].Mode != "hidden" {
		t.Fatalf("a new workspace is not hidden: %+v", v.Locks)
	}
	f.call(ben, "GET", "/api/business", nil, 200)
	f.call(ben, "GET", "/api/business/companies", nil, 403)
	f.call(ben, "GET", "/api/business/people", nil, 403)

	var org struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/work/orgs", map[string]string{"name": "Tallpine"}, 201), &org)
	var list business.CompanyList
	f.decode(f.call(f.admin, "GET", "/api/business/companies", nil, 200), &list)
	if len(list.Companies) != 1 || list.Companies[0].OrgID != org.ID {
		t.Fatalf("companies %+v", list)
	}
	var free []business.Account
	f.decode(f.call(f.admin, "GET", "/api/business/people/accounts", nil, 200), &free)
	if len(free) < 2 {
		t.Fatalf("accounts of people who work here: %+v", free)
	}

	var me, role struct{ ID string }
	f.decode(f.call(ben, "GET", "/api/me", nil, 200), &me)
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "Success", "rights": []string{business.CustomersManage}}, 200), &role)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + me.ID}, 200)
	f.call(ben, "POST", "/api/business/companies", map[string]string{"name": "Harbour Dental"}, 200)
	f.call(ben, "POST", "/api/business/companies/import", map[string]any{"csv": "Name\nNorthgate", "apply": true}, 200)
	f.call(ben, "GET", "/api/business/people", nil, 403)
}
