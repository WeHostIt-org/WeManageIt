package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestCustomerContext (WMI-1873): a plugin granted customer context tells
// agents about a request's customer and names the assets a new request is
// about, which are linked. It gets the customer and the summary only, and
// never an address nobody but the customer vouches for.
func TestCustomerContext(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	agent := h.person("gwen", "operator", "")
	reader := h.person("rita", "viewer", "")
	cara := h.person("cara", "viewer", "")
	if _, err := h.m.DB.Exec(h.ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person',ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS email_self text NOT NULL DEFAULT ''`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE users SET kind='customer',email='cara@example.com' WHERE id::text=$1`, cara.id); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var asked []string
	h.m.PluginCall = func(_ context.Context, r *http.Request, plugin, kind, _ string, args map[string]any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		mu.Lock()
		asked = append(asked, string(raw))
		mu.Unlock()
		if kind != "customer" {
			return nil, errors.New("not that kind")
		}
		if plugin == "broken" {
			return nil, errors.New("The billing platform did not answer")
		}
		return json.RawMessage(`{"blocks":[{"type":"text","text":"2 services"}],"assets":["x-panel:one","not an identifier","x-panel:gone","x-panel:one"]}`), nil
	}
	h.m.FindAssets = func(_ context.Context, ids []string) []string {
		if !slices.Equal(ids, []string{"x-panel:one", "x-panel:gone"}) {
			t.Errorf("identifiers %v", ids)
		}
		return []string{"asset-1"}
	}
	calls := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(asked)
	}
	task := ""
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == "Task" {
			task = x.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "HELP", Name: "Help Desk", Template: "servicedesk"}, 201)
	h.call(admin, "PUT", "/api/work/projects/HELP/plugin-panels", PluginPanelsSetting{Mode: "on"}, 200)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/HELP/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/HELP/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: agent.id, Permissions: []string{"browse", "create", "edit"}},
		{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}},
	}}, 200)
	rt := decode[RequestType](t, h.call(admin, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Get Help", TypeID: task}, 201))
	h.call(admin, "PUT", "/api/work/projects/HELP/desk-access", []DeskAccess{{Kind: "user", PrincipalID: cara.id}}, 200)
	portal := http.NewServeMux()
	h.m.RegisterPortal(portal)
	raise := func(summary string) string {
		body, _ := json.Marshal(PortalRequestInput{RequestTypeID: rt.ID, Summary: summary, Description: "a private description"})
		req := httptest.NewRequest("POST", "/portal-api/desks/HELP/requests", bytes.NewReader(body))
		req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: cara.id, Username: cara.name, Role: cara.role}), tenant.Platform))
		rec := httptest.NewRecorder()
		portal.ServeHTTP(rec, req)
		if rec.Code != 201 {
			t.Fatalf("raise: %d %s", rec.Code, rec.Body.String())
		}
		return decode[PortalRequest](t, rec.Body.Bytes()).Key
	}
	linked := func(key string) int {
		var n int
		_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_refs f JOIN work_issues i ON i.id=f.issue_id WHERE i.key=$1 AND f.kind='asset' AND f.ref='asset-1' AND f.title=''`, key).Scan(&n)
		return n
	}

	// Nothing is asked before an administrator grants it.
	first := raise("Before")
	h.call(agent, "POST", "/api/work/issues/"+first+"/customer/billing", nil, 409)
	if c := decode[CustomerContext](t, h.call(agent, "GET", "/api/work/issues/"+first+"/customer", nil, 200)); len(c.Plugins) != 0 || calls() != 0 {
		t.Fatalf("a plugin not granted: %+v, %d calls", c.Plugins, calls())
	}
	s := decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	h.call(admin, "PUT", "/api/work/settings", SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel,
		AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, Version: s.Version, PluginGrants: &PluginGrants{CustomerContext: []string{"broken", "billing"}}}, 200)

	// A new request gets its asset, though another plugin fails.
	key := raise("Server one is down")
	for end := time.Now().Add(10 * time.Second); linked(key) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the asset was not linked")
		}
	}
	mu.Lock()
	for _, a := range asked {
		if strings.Contains(a, "private description") || !strings.Contains(a, `"email":"cara@example.com"`) || !strings.Contains(a, "Server one is down") {
			t.Errorf("the plugin was given %s", a)
		}
	}
	mu.Unlock()

	// Agents who may edit see it; readers and outsiders do not.
	if c := decode[CustomerContext](t, h.call(agent, "GET", "/api/work/issues/"+key+"/customer", nil, 200)); !slices.Equal(c.Plugins, []string{"broken", "billing"}) {
		t.Fatalf("plugins %v", c.Plugins)
	}
	if out := h.call(agent, "POST", "/api/work/issues/"+key+"/customer/billing", nil, 200); !bytes.Contains(out, []byte("2 services")) || bytes.Contains(out, []byte("x-panel")) {
		t.Fatalf("the panel: %s", out)
	}
	h.call(agent, "POST", "/api/work/issues/"+key+"/customer/broken", nil, 409)
	h.call(reader, "POST", "/api/work/issues/"+key+"/customer/billing", nil, 403)
	if c := decode[CustomerContext](t, h.call(reader, "GET", "/api/work/issues/"+key+"/customer", nil, 200)); len(c.Plugins) != 0 {
		t.Fatalf("a reader is offered %v", c.Plugins)
	}
	h.call(cara, "POST", "/api/work/issues/"+key+"/customer/billing", nil, 404)

	// An address the customer typed themselves is never looked up.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE users SET email='Victim@example.com',email_self='victim@example.com' WHERE id::text=$1`, cara.id); err != nil {
		t.Fatal(err)
	}
	before := calls()
	if out := h.call(agent, "POST", "/api/work/issues/"+key+"/customer/billing", nil, 409); !bytes.Contains(out, []byte("set this address themselves")) {
		t.Fatalf("an address nobody confirmed: %s", out)
	}
	raise("Mine too")
	time.Sleep(200 * time.Millisecond)
	if calls() != before {
		t.Fatal("a plugin was asked about an address nobody confirmed")
	}
}
