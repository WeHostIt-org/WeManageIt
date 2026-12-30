package server

import (
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/work"
	"wemanageit/internal/platform/tenant"
)

// TestDeskPagesPolicy raises a request on a service desk whose escalation
// policy is paged for it: one incident, joined while it is open, and no more
// than the limit for one desk.
func TestDeskPagesPolicy(t *testing.T) {
	f := newIncidentFixture(t)
	var policy struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Support", "steps": []map[string]any{
		{"delayMinutes": 5, "targets": []map[string]any{{"kind": "user", "id": f.ids["inc-viewer"]}}}}}, 201), &policy)
	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "SUP", "name": "Support", "template": "servicedesk"}, 201)
	base := "/api/work/projects/SUP"
	var types []work.IssueType
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	i := slices.IndexFunc(types, func(x work.IssueType) bool { return x.Name == "Task" })
	var rt work.RequestType
	f.decode(f.call(f.admin, "POST", base+"/request-types", work.RequestType{Name: "Outage", TypeID: types[i].ID}, 201), &rt)
	var desk work.Desk
	f.decode(f.call(f.admin, "GET", base+"/desk", nil, 200), &desk)
	desk.Enabled, desk.EscalationPolicy, desk.PageTypes = true, "11111111-1111-1111-1111-111111111111", []string{rt.ID}
	f.call(f.admin, "PUT", base+"/desk", desk, 400)
	desk.EscalationPolicy = policy.ID
	f.call(f.admin, "PUT", base+"/desk", desk, 200)
	var made struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/portal-api/desks/SUP/requests", work.PortalRequestInput{RequestTypeID: rt.ID, Summary: "private words"}, 201), &made)

	list := f.incidents(f.admin, "")
	if len(list) != 1 || list[0].Title != "New request "+made.Key+": Outage" || list[0].Severity != 2 || strings.Contains(list[0].Summary, "private") {
		t.Fatalf("incidents: %+v", list)
	}
	var one incidents.Incident
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+list[0].ID, nil, 200), &one)
	if one.EscalationPolicyID != policy.ID {
		t.Fatalf("the incident pages %q", one.EscalationPolicyID)
	}

	ctx := tenant.With(f.ctx, tenant.Platform)
	m := f.app.Incidents
	if err := m.PagePolicy(ctx, policy.ID, "desk:a", "SUP-9", "Again", ""); err != nil {
		t.Fatal(err)
	}
	if err := m.PagePolicy(ctx, policy.ID, "desk:a", "SUP-9", "Again", ""); err != nil {
		t.Fatal(err)
	}
	if n := len(f.incidents(f.admin, "")); n != 2 {
		t.Fatalf("%d incidents, want the open one joined", n)
	}
	var err error
	made20 := 1
	for k := 10; k < 40 && err == nil; k++ {
		if err = m.PagePolicy(ctx, policy.ID, "desk:a", "SUP-"+string(rune('A'+k)), "Flood", ""); err == nil {
			made20++
		}
	}
	if err == nil || made20 != 20 {
		t.Fatalf("one desk opened %d pages: %v", made20, err)
	}
	if err = m.PagePolicy(ctx, "11111111-1111-1111-1111-111111111111", "desk:b", "X-1", "Gone", ""); err == nil {
		t.Fatal("paged a policy that does not exist")
	}
}
