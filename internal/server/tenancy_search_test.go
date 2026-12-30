package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/tenancy"
)

func (f tenancyFixture) search(c *http.Client, q string) (out tenancy.TenantSearchResults) {
	f.t.Helper()
	f.decode(f.expect(c, "GET", "/api/tenant/search?q="+q, nil, nil, 200, ""), &out)
	return out
}

// tenantSearch tries the search and Quick Access routes on what alpha,
// bravo and the platform each have under one name.
func (f tenancyFixture) tenantSearch(cover func(...string), clean func(string, string, []byte), ann, vera, ben *http.Client) {
	t := f.t
	cover("GET /api/tenant/search", "GET /api/tenant/quick-access", "PUT /api/tenant/quick-access")
	for who, c := range map[string]*http.Client{"ann": ann, "vera": vera} {
		for _, q := range []string{"secret", "bravo", "platform", "%25%25", "10.", "web"} {
			clean(who, "search "+q, f.expect(c, "GET", "/api/tenant/search?q="+q, nil, nil, 200, ""))
		}
	}
	f.expect(ann, "GET", "/api/tenant/search?q=a", nil, nil, 400, "Search for 2 to 100 characters")
	f.expect(ann, "GET", "/api/tenant/search?q="+strings.Repeat("a", 101), nil, nil, 400, "Search for 2 to 100 characters")

	const quick = "/api/tenant/quick-access"
	pages := func(c *http.Client) []string {
		t.Helper()
		var out tenancy.TenantQuickAccess
		f.decode(f.expect(c, "GET", quick, nil, nil, 200, ""), &out)
		return out.Pages
	}
	f.expect(ann, "PUT", quick, map[string]any{"pages": []string{"logs", "docs", "metrics", "docs", "activity"}}, nil, 200, "")
	f.expect(vera, "PUT", quick, map[string]any{"pages": []string{"docs", "activity"}}, nil, 200, "")
	f.expect(ann, "PUT", quick, map[string]any{"pages": []string{"../secret"}}, nil, 400, "Unknown page")
	if got := pages(ann); !slices.Equal(got, []string{"logs", "docs", "metrics", "activity"}) {
		t.Errorf("ann's Quick Access is %v", got)
	}
	// Activity is for Owners and Admins, whatever a Viewer saves.
	if got := pages(vera); !slices.Equal(got, []string{"docs"}) {
		t.Errorf("vera's Quick Access is %v", got)
	}
	if got := pages(ben); len(got) != 0 {
		t.Errorf("ben's Quick Access is %v", got)
	}
}

// TestTenantSearch has alpha and bravo own the same names, and each finds
// only its own, only what the person may open, and nothing of a page that
// is hidden or withheld.
func TestTenantSearch(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantsearch")
	vera := f.join(ann, "viewer", "vera")
	f.tenantSearch(func(...string) {}, func(who, what string, body []byte) {}, ann, vera, ben)
	ids := map[*http.Client][]string{}
	for i, c := range []*http.Client{ann, ben} {
		words := []string{"alphaonly", "bravoonly"}[i]
		_, open := f.docsSpace(c, "ops", "internal", "needle "+words)
		_, private := f.docsSpace(c, "sec", "restricted", "needle hidden "+words)
		var book struct{ ID string }
		f.decode(f.expect(c, "POST", "/api/runbooks", map[string]any{"name": "needle " + words, "draft": map[string]any{"steps": []map[string]any{{"id": "look", "kind": "instruction", "title": "Look"}}}}, nil, 201, ""), &book)
		var inc struct{ ID string }
		f.decode(f.expect(c, "POST", "/api/incidents", map[string]any{"title": "needle " + words, "severity": 3}, nil, 201, ""), &inc)
		var sec struct{ ID string }
		f.decode(f.expect(c, "POST", "/api/tenant/secrets", map[string]any{"name": "NEEDLE_KEY", "value": "needle-value-" + words, "purpose": words}, nil, 201, ""), &sec)
		ids[c] = []string{open.ID, private.ID, book.ID, inc.ID, sec.ID}
	}
	found := func(c *http.Client) (out []string, labels []string) {
		t.Helper()
		r := f.search(c, "needle")
		if len(r.Unanswered) != 0 {
			t.Errorf("not answered: %v", r.Unanswered)
		}
		for _, g := range r.Groups {
			labels = append(labels, g.Label)
			for _, h := range g.Hits {
				if h.Link == "" || h.Name == "" || strings.Contains(fmt.Sprint(h), "needle-value") {
					t.Errorf("hit %+v", h)
				}
				out = append(out, h.ID)
			}
		}
		slices.Sort(out)
		return out, labels
	}
	for name, c := range map[string]*http.Client{"ann": ann, "ben": ben} {
		want := slices.Sorted(slices.Values(ids[c]))
		if got, _ := found(c); !slices.Equal(got, want) {
			t.Errorf("%s found %v, want %v", name, got, want)
		}
	}
	// A Viewer finds what a Viewer opens: not Ann's private space.
	got, _ := found(vera)
	if slices.Contains(got, ids[ann][1]) || !slices.Contains(got, ids[ann][0]) {
		t.Errorf("vera found %v of %v", got, ids[ann])
	}
	// What Ann hides from Viewers and what the platform withholds go.
	f.expect(ann, "PUT", "/api/tenant/sections", map[string]any{"roles": map[string][]string{"operator": {}, "billing": {}, "viewer": {"tenant/docs"}}}, nil, 200, "")
	if _, labels := found(vera); slices.Contains(labels, "Docs") || !slices.Contains(labels, "Runbooks") {
		t.Errorf("vera's kinds are %v", labels)
	}
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alpha), map[string]any{"withheld": []string{"tenant/runbooks"}}, nil, 200, "")
	if _, labels := found(ann); slices.Contains(labels, "Runbooks") || !slices.Contains(labels, "Docs") {
		t.Errorf("ann's kinds are %v", labels)
	}
	// A search is one request of the tenant's minute, and passes a policy
	// that names the address it comes from.
	f.expect(ben, "PUT", "/api/tenant/policy", map[string]any{"mfaRequired": false, "sessionHours": 0, "ipAllow": []string{"127.0.0.1/32", "::1/128"}, "version": 0}, nil, 200, "")
	if got, _ := found(ben); len(got) != len(ids[ben]) {
		t.Errorf("under an address policy ben found %v", got)
	}
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/quota", bravo), map[string]any{"overrides": map[string]any{"api_requests": map[string]any{"hard": 60}}, "version": 0}, nil, 200, "")
	for range 8 {
		found(ben)
	}
}
