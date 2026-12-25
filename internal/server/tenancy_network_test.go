package server

import (
	"net/http"
	"net/url"
	"strings"
)

// tenantNetwork checks that a tenant's network plan is its own: both tenants
// use the same addresses, neither reaches the other's or the platform's, and
// what discovery and DNS know stays closed.
func (f tenancyFixture) tenantNetwork(cover func(...string), clean func(who, what string, body []byte), ann, otto, vera, ben *http.Client) {
	t := f.t
	t.Helper()
	cover("GET /api/ipam/kinds", "GET /api/ipam/objects/{kind}", "POST /api/ipam/objects/{kind}", "GET /api/ipam/objects/{kind}/{id}",
		"PUT /api/ipam/objects/{kind}/{id}", "DELETE /api/ipam/objects/{kind}/{id}", "GET /api/ipam/objects/{kind}/{id}/dependants",
		"GET /api/ipam/tree", "GET /api/ipam/search", "GET /api/ipam/racks/{id}/elevation", "GET /api/ipam/topology",
		"POST /api/ipam/reservations", "DELETE /api/ipam/reservations", "GET /api/ipam/export", "POST /api/ipam/import")
	type object struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Version  int    `json:"version"`
		CanWrite bool   `json:"canWrite"`
	}
	add := func(c *http.Client, kind, description string, values map[string]any) object {
		t.Helper()
		var o object
		f.decode(f.expect(c, "POST", "/api/ipam/objects/"+kind, map[string]any{"values": values, "description": description}, nil, 201, ""), &o)
		return o
	}
	// answers is expect with what a success's body must have in it.
	answers := func(c *http.Client, method, path string, body any, want string) []byte {
		t.Helper()
		b := f.expect(c, method, path, body, nil, 200, "")
		if !strings.Contains(string(b), want) {
			t.Fatalf("%s %s answered %.300s, without %s", method, path, b, want)
		}
		return b
	}
	// The same network in the platform and both tenants.
	add(f.admin, "prefixes", "platform-secret network", map[string]any{"prefix": "10.77.0.0/24"})
	add(f.admin, "sites", "", map[string]any{"name": "platform-secret site"})
	theirs := map[string]object{}
	theirs["prefixes"] = add(ben, "prefixes", "bravo network", map[string]any{"prefix": "10.77.0.0/24"})
	theirs["sites"] = add(ben, "sites", "", map[string]any{"name": "bravo site"})
	theirs["racks"] = add(ben, "racks", "", map[string]any{"name": "bravo rack", "site": theirs["sites"].ID})
	theirs["devices"] = add(ben, "devices", "", map[string]any{"name": "bravo switch", "rack": theirs["racks"].ID, "unit": 3})
	theirs["interfaces"] = add(ben, "interfaces", "", map[string]any{"name": "bravo port", "device": theirs["devices"].ID, "mac": "00:00:5e:00:53:77"})
	theirs["routing-domains"] = add(ben, "routing-domains", "", map[string]any{"name": "bravo domain"})
	theirs["addresses"] = add(ben, "addresses", "bravo address", map[string]any{"address": "10.77.0.9", "interface": theirs["interfaces"].ID})
	answers(ben, "POST", "/api/ipam/reservations", map[string]any{"prefixId": theirs["prefixes"].ID, "key": "same-key"}, "10.77.0.1")

	own := add(otto, "prefixes", "ours", map[string]any{"prefix": "10.77.0.0/24"})
	site := add(ann, "sites", "", map[string]any{"name": "Office"})
	rack := add(ann, "racks", "", map[string]any{"name": "R1", "site": site.ID})
	// The other tenant's reservation, key and addresses do not count here.
	answers(otto, "POST", "/api/ipam/reservations", map[string]any{"prefixId": own.ID, "key": "same-key"}, "10.77.0.1")

	for _, path := range []string{"/api/ipam/kinds", "/api/ipam/tree", "/api/ipam/search?q=10.77.0.9", "/api/ipam/search?q=00:00:5e:00:53:77", "/api/ipam/search?q=site",
		"/api/ipam/topology", "/api/ipam/topology?site=" + theirs["sites"].ID, "/api/ipam/racks/" + rack.ID + "/elevation", "/api/ipam/export?format=json", "/api/ipam/export?format=csv&kind=addresses",
		"/api/ipam/objects/prefixes/" + own.ID, "/api/ipam/objects/prefixes/" + own.ID + "/dependants"} {
		for who, c := range map[string]*http.Client{"ann": ann, "vera": vera} {
			clean(who, "GET "+path, f.expect(c, "GET", path, nil, nil, 200, ""))
		}
	}
	change := map[string]map[string]any{"prefixes": {"prefix": "10.78.0.0/24"}, "addresses": {"address": "10.78.0.1"}, "interfaces": {"name": "x", "device": theirs["devices"].ID},
		"racks": {"name": "x", "site": site.ID}, "sites": {"name": "x"}, "devices": {"name": "x"}, "routing-domains": {"name": "x"}}
	for kind, o := range theirs {
		clean("ann", "the list of "+kind, f.expect(ann, "GET", "/api/ipam/objects/"+kind, nil, nil, 200, ""))
		path := "/api/ipam/objects/" + kind + "/" + o.ID
		clean("ann", "GET "+path, f.expect(ann, "GET", path, nil, nil, 404, ""))
		clean("ann", "GET "+path+"/dependants", f.expect(ann, "GET", path+"/dependants", nil, nil, 404, ""))
		clean("ann", "PUT "+path, f.expect(ann, "PUT", path, map[string]any{"values": change[kind], "version": o.Version}, nil, 404, ""))
		clean("ann", "DELETE "+path, f.expect(ann, "DELETE", path+"?confirm="+url.QueryEscape(o.Name), nil, nil, 404, ""))
	}
	f.expect(ann, "GET", "/api/ipam/racks/"+theirs["racks"].ID+"/elevation", nil, nil, 404, "")
	f.expect(ann, "POST", "/api/ipam/reservations", map[string]any{"prefixId": theirs["prefixes"].ID, "key": "guess"}, nil, 404, "")
	// Naming the other tenant's objects says no more than that they are not
	// there.
	for _, in := range []struct {
		kind   string
		values map[string]any
	}{
		{"racks", map[string]any{"name": "R2", "site": theirs["sites"].ID}},
		{"devices", map[string]any{"name": "d", "rack": theirs["racks"].ID}},
		{"interfaces", map[string]any{"name": "e0", "device": theirs["devices"].ID}},
		{"addresses", map[string]any{"address": "10.77.0.20", "interface": theirs["interfaces"].ID}},
		{"prefixes", map[string]any{"prefix": "10.79.0.0/24", "routingDomain": theirs["routing-domains"].ID}},
	} {
		b := f.expect(ann, "POST", "/api/ipam/objects/"+in.kind, map[string]any{"values": in.values}, nil, 400, "")
		clean("ann", "naming another tenant's object", b)
		if !strings.Contains(string(b), "was not found") {
			t.Errorf("another tenant's object in %s: %s", in.kind, b)
		}
	}
	// Viewers read.
	f.expect(vera, "POST", "/api/ipam/objects/sites", map[string]any{"values": map[string]any{"name": "V"}}, nil, 403, "")
	f.expect(vera, "PUT", "/api/ipam/objects/sites/"+site.ID, map[string]any{"values": map[string]any{"name": "V"}, "version": site.Version}, nil, 403, "")
	f.expect(vera, "DELETE", "/api/ipam/objects/sites/"+site.ID, nil, nil, 403, "")
	f.expect(vera, "POST", "/api/ipam/reservations", map[string]any{"prefixId": own.ID, "key": "v"}, nil, 403, "")
	f.expect(vera, "DELETE", "/api/ipam/reservations?key=same-key", nil, nil, 403, "")
	f.expect(vera, "POST", "/api/ipam/import", map[string]any{"format": "csv", "kind": "sites", "content": "name\nX"}, nil, 403, "")
	// An import lands in the caller's tenant; a release takes only its own.
	clean("otto", "POST /api/ipam/import", answers(otto, "POST", "/api/ipam/import", map[string]any{"format": "csv", "kind": "sites", "content": "name\nImported\n"}, `"created":1`))
	answers(otto, "DELETE", "/api/ipam/reservations?key=same-key", nil, `"released":1`)
	if body := string(f.expect(ben, "GET", "/api/ipam/export?format=json", nil, nil, 200, "")); !strings.Contains(body, "10.77.0.1") || !strings.Contains(body, "bravo address") || strings.Contains(body, "Imported") || strings.Contains(body, "platform-secret") {
		t.Errorf("bravo's plan changed or shows more than its own: %.600s", body)
	}
	if body := string(f.expect(f.admin, "GET", "/api/ipam/export?format=json", nil, nil, 200, "")); strings.Contains(body, "bravo") || strings.Contains(body, "Imported") {
		t.Errorf("the platform's plan shows a tenant's: %.600s", body)
	}
	f.expect(otto, "PUT", "/api/ipam/objects/sites/"+site.ID, map[string]any{"values": map[string]any{"name": "Head Office"}, "version": site.Version}, nil, 200, "")
	f.expect(otto, "DELETE", "/api/ipam/objects/racks/"+rack.ID, nil, nil, 200, "")
	// The tenant's Activity has its changes and nobody else's.
	activity := answers(ann, "GET", "/api/tenant/activity", nil, "ipam.sites.update")
	clean("ann", "network activity", activity)
	// What the platform learns from agents, clouds and plugins is not served.
	for _, r := range [][2]string{{"GET", "/api/ipam/discovery"}, {"PUT", "/api/ipam/settings"}, {"PUT", "/api/ipam/sources"}, {"POST", "/api/ipam/discovery/run"},
		{"POST", "/api/ipam/findings/" + site.ID}, {"GET", "/api/ipam/dns"}, {"GET", "/api/ipam/dns/providers"}, {"GET", "/api/ipam/dns/drift"}, {"PUT", "/api/ipam/dns/zones"},
		{"DELETE", "/api/ipam/dns/zones/" + site.ID}, {"POST", "/api/ipam/dns/changes"}} {
		f.expect(ann, r[0], r[1], map[string]any{}, nil, 404, "")
	}
}
