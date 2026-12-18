package work

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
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

// grantExtensions grants a plugin every Work extension kind (API 16).
func (h *harness) grantExtensions(admin person, plugin string) {
	h.t.Helper()
	s := decode[Settings](h.t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	in := SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel,
		AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, PanelPlugins: s.PanelPlugins, Version: s.Version,
		PluginGrants: &PluginGrants{FieldTypes: []string{plugin}, CardBadges: []string{plugin}, Gadgets: []string{plugin}, RequestForms: []string{plugin}}}
	h.call(admin, "PUT", "/api/work/settings", in, 200)
}

// TestPluginExtensions covers the Work extension points of plugin API 16
// (WMI-1891): field types, card badges, gadgets and request forms, each
// used only when granted and shown in the project, with only the data its
// kind names.
func TestPluginExtensions(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	outsider := h.person("olga", "viewer", "")
	var mu sync.Mutex
	var calls []map[string]any
	h.m.PluginCall = func(_ context.Context, _ *http.Request, plugin, kind, id string, args map[string]any) (json.RawMessage, error) {
		mu.Lock()
		calls = append(calls, map[string]any{"plugin": plugin, "kind": kind, "id": id, "args": args})
		mu.Unlock()
		switch kind {
		case "fieldType":
			ok := strings.HasPrefix(args["value"].(string), "SN-")
			return json.Marshal(map[string]any{"valid": ok, "message": "Serials start with SN-"})
		case "cardBadges":
			return json.RawMessage(`{"badges":{"EXT-1":{"text":"  Deployed to production today ","tone":"success"},"EXT-2":{"text":"Risky","tone":"<b>"},"OTHER-9":{"text":"Leak","tone":"info"}}}`), nil
		case "requestForm":
			values := args["values"].(map[string]any)
			return json.Marshal(map[string]any{"valid": values["team"] != "nobody", "message": "Choose a real team"})
		}
		return nil, nil
	}
	h.m.PluginView = func(w http.ResponseWriter, _ *http.Request, plugin, kind, id string, args map[string]any) {
		platform.JSON(w, 200, map[string]any{"result": map[string]any{"plugin": plugin, "gadget": id, "project": args["projectKey"]}})
	}
	h.m.PluginForm = func(_ context.Context, plugin, id string) (string, json.RawMessage, error) {
		return "Access", json.RawMessage(`[{"id":"team","label":"Team","type":"text","required":true}]`), nil
	}
	ty := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	task := ""
	for _, x := range ty {
		if x.Name == "Task" {
			task = x.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "EXT", Name: "Extensions", Template: "software"}, 201)
	h.call(admin, "PUT", "/api/work/projects/EXT/plugin-panels", PluginPanelsSetting{Mode: "on"}, 200)

	// Field types: the definition names the plugin's type; no default.
	h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Serial", Type: "plugin"}, 400)
	h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Serial", Type: "plugin", PluginType: "demo/serial", Default: json.RawMessage(`"SN-1"`)}, 400)
	serial := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Serial", Type: "plugin", PluginType: "demo/serial"}, 201))["id"]
	create := func(value string, want int) []byte {
		return h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "EXT", TypeID: task, Summary: "Card " + value,
			Fields: map[string]json.RawMessage{serial: json.RawMessage(`"` + value + `"`)}}, want)
	}
	// Not granted yet: refused, and the plugin is not asked.
	create("SN-1", 409)
	if len(calls) != 0 {
		t.Fatal("a plugin not granted was asked")
	}
	h.grantExtensions(admin, "demo")
	create("SN-1", 201)
	if resp := create("bad", 400); !bytes.Contains(resp, []byte("Serials start with SN-")) {
		t.Fatalf("the plugin's message: %s", resp)
	}
	h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "EXT", TypeID: task, Summary: "Plain"}, 201)

	// Card badges: only cards asked about, short text, known tones.
	got := decode[CardBadges](t, h.call(admin, "POST", "/api/work/projects/EXT/card-badges", CardBadgesInput{Keys: []string{"EXT-1", "EXT-2", "OTHER-9"}}, 200))
	if b := got.Badges["EXT-1"]; len(b) != 1 || b[0].Text != "Deployed to producti" || b[0].Tone != "success" {
		t.Fatalf("badge: %+v", got.Badges)
	}
	if b := got.Badges["EXT-2"]; len(b) != 1 || b[0].Tone != "neutral" {
		t.Fatalf("a tone that is not one of ours: %+v", got.Badges)
	}
	if _, ok := got.Badges["OTHER-9"]; ok {
		t.Fatal("a badge for a card that was not asked about")
	}
	for _, c := range calls {
		if c["kind"] != "cardBadges" {
			continue
		}
		cards, _ := c["args"].(map[string]any)["cards"].([]map[string]any)
		for _, card := range cards {
			if _, ok := card["description"]; ok || len(card) != 5 {
				t.Fatalf("a card carried more than its kind names: %v", card)
			}
		}
	}
	h.call(outsider, "POST", "/api/work/projects/EXT/card-badges", CardBadgesInput{Keys: []string{"EXT-1"}}, 404)
	h.call(admin, "POST", "/api/work/projects/EXT/card-badges", CardBadgesInput{Keys: make([]string, 201)}, 400)

	// Gadgets: drawn for people who see the dashboard and browse the project.
	h.call(admin, "POST", "/api/work/dashboards", DashboardInput{Name: "Bad", Gadgets: []Gadget{{Kind: "plugin", Plugin: "demo", Project: "EXT"}}}, 400)
	d := decode[Dashboard](t, h.call(admin, "POST", "/api/work/dashboards", DashboardInput{Name: "Ops", Shares: []Share{{Kind: "everyone"}},
		Gadgets: []Gadget{{Kind: "plugin", Title: "Deploys", Plugin: "demo/deploys", Project: "ext"}}}, 201))
	g := d.Gadgets[0]
	if g.Project != "EXT" {
		t.Fatalf("project key: %+v", g)
	}
	out := decode[map[string]map[string]any](t, h.call(admin, "POST", "/api/work/dashboards/"+d.ID+"/gadgets/"+g.ID+"/plugin", nil, 200))
	if out["result"]["project"] != "EXT" || out["result"]["gadget"] != "deploys" {
		t.Fatalf("gadget: %v", out)
	}
	h.call(outsider, "POST", "/api/work/dashboards/"+d.ID+"/gadgets/"+g.ID+"/plugin", nil, 404)

	// Switched off in the project, nothing runs.
	h.call(admin, "PUT", "/api/work/projects/EXT/plugin-panels", PluginPanelsSetting{Mode: "off"}, 200)
	h.call(admin, "POST", "/api/work/dashboards/"+d.ID+"/gadgets/"+g.ID+"/plugin", nil, 409)
	create("SN-2", 409)
	if got := decode[CardBadges](t, h.call(admin, "POST", "/api/work/projects/EXT/card-badges", CardBadgesInput{Keys: []string{"EXT-1"}}, 200)); len(got.Badges) != 0 {
		t.Fatal("badges in a project that does not show extensions")
	}
	h.call(admin, "PUT", "/api/work/projects/EXT/plugin-panels", PluginPanelsSetting{Mode: "on"}, 200)

	// Request forms: on the portal, checked by the plugin, kept as text.
	h.call(admin, "PUT", "/api/work/projects/EXT/desk", Desk{Enabled: true}, 200)
	h.call(admin, "POST", "/api/work/projects/EXT/request-types", RequestType{Name: "Bad", TypeID: task, PluginForm: "not a ref"}, 400)
	rt := decode[RequestType](t, h.call(admin, "POST", "/api/work/projects/EXT/request-types", RequestType{Name: "Access", TypeID: task, PluginForm: "demo/access"}, 201))
	portalMux := http.NewServeMux()
	h.m.RegisterPortal(portalMux)
	portal := func(p person, method, path string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: p.id, Username: p.name, Role: p.role}), tenant.Platform))
		rec := httptest.NewRecorder()
		portalMux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	desk := decode[PortalDesk](t, portal(admin, "GET", "/portal-api/desks/EXT", nil, 200))
	if len(desk.RequestTypes) != 1 || desk.RequestTypes[0].PluginForm == nil || desk.RequestTypes[0].PluginForm.Label != "Access" {
		t.Fatalf("portal form: %+v", desk.RequestTypes)
	}
	portal(admin, "POST", "/portal-api/desks/EXT/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Need access", PluginValues: map[string]any{"team": "nobody"}}, 400)
	portal(admin, "POST", "/portal-api/desks/EXT/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Need access"}, 400)
	req := decode[PortalRequest](t, portal(admin, "POST", "/portal-api/desks/EXT/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Need access",
		PluginValues: map[string]any{"team": "Platform", "extra": "ignored"}}, 201))
	if !strings.Contains(req.Description, "Team: Platform") || strings.Contains(req.Description, "ignored") {
		t.Fatalf("description: %q", req.Description)
	}
	// Request forms are no longer granted: the request type is not offered.
	s := decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	h.call(admin, "PUT", "/api/work/settings", SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel,
		AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, Version: s.Version, PluginGrants: &PluginGrants{FieldTypes: []string{"demo"}}}, 200)
	if desk := decode[PortalDesk](t, portal(admin, "GET", "/portal-api/desks/EXT", nil, 200)); len(desk.RequestTypes) != 0 {
		t.Fatal("a request type with a form no longer granted is offered")
	}
	h.call(admin, "PUT", "/api/work/settings", SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel,
		AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, Version: s.Version + 1, PluginGrants: &PluginGrants{FieldTypes: []string{"Not Valid"}}}, 400)
}

// TestDeskOnCallBrandingChat covers desk on-call assignment, portal
// branding and the chat connector (WK10).
func TestDeskOnCallBrandingChat(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	lead := h.person("lena", "operator", "")
	oncall := h.person("otto", "operator", "")
	ty := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	task := ""
	for _, x := range ty {
		if x.Name == "Task" {
			task = x.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SUP", Name: "Support", Template: "servicedesk", LeadID: lead.id}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/SUP/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/SUP/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: append(rules.Rules,
		Rule{PrincipalKind: "user", PrincipalID: oncall.id, Permissions: []string{"browse", "edit"}})}, 200)
	schedule := "11111111-1111-1111-1111-111111111111"
	who := oncall.id
	h.m.OnCallExists = func(_ context.Context, id string) bool { return id == schedule }
	// A schedule that does not exist is refused.
	h.call(lead, "PUT", "/api/work/projects/SUP/desk", Desk{Enabled: true, OnCallSchedule: "22222222-2222-2222-2222-222222222222"}, 400)
	h.m.OnCall = func(_ context.Context, id string) ([]string, error) {
		if id != schedule {
			return []string{}, nil
		}
		return []string{who}, nil
	}
	// Branding is checked: tones from the theme, plain text.
	h.call(lead, "PUT", "/api/work/projects/SUP/desk", Desk{Enabled: true, Accent: "#ff0000"}, 400)
	h.call(lead, "PUT", "/api/work/projects/SUP/desk", Desk{Enabled: true, OnCallSchedule: "nope"}, 400)
	d := decode[Desk](t, h.call(lead, "PUT", "/api/work/projects/SUP/desk", Desk{Enabled: true, Accent: "calm", Footer: "Open 9 to 5", OnCallSchedule: schedule}, 200))
	if d.Accent != "calm" || d.Logo {
		t.Fatalf("desk: %+v", d)
	}
	if got := decode[Desk](t, h.call(lead, "GET", "/api/work/projects/SUP/desk", nil, 200)); got.OnCallNow != "otto" {
		t.Fatalf("on call now: %+v", got)
	}
	// Who is on call is for the desk's administrators only.
	if got := decode[Desk](t, h.call(oncall, "GET", "/api/work/projects/SUP/desk", nil, 200)); got.OnCallNow != "" {
		t.Fatalf("a non-administrator saw who is on call: %+v", got)
	}
	rt := decode[RequestType](t, h.call(lead, "POST", "/api/work/projects/SUP/request-types", RequestType{Name: "Help", TypeID: task}, 201))
	portalMux := http.NewServeMux()
	h.m.RegisterPortal(portalMux)
	portal := func(p person, method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: p.id, Username: p.name, Role: p.role}), tenant.Platform))
		rec := httptest.NewRecorder()
		portalMux.ServeHTTP(rec, req)
		return rec
	}
	rec := portal(lead, "POST", "/portal-api/desks/SUP/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Printer"})
	if rec.Code != 201 {
		t.Fatalf("request: %d %s", rec.Code, rec.Body.String())
	}
	key := decode[PortalRequest](t, rec.Body.Bytes()).Key
	if is := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+key, nil, 200)); is.AssigneeID != oncall.id {
		t.Fatalf("not assigned to the on-call person: %+v", is.AssigneeID)
	}
	// Someone on call who may not be assigned here: the request waits.
	who = h.person("nora", "viewer", "").id
	rec = portal(lead, "POST", "/portal-api/desks/SUP/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Scanner"})
	key = decode[PortalRequest](t, rec.Body.Bytes()).Key
	if is := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+key, nil, 200)); is.AssigneeID != "" {
		t.Fatal("assigned to someone who may not browse the project")
	}

	// Logos: images only, small, served as images to desk users.
	var img bytes.Buffer
	_ = png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 64, 32)))
	logo := DeskLogo{Data: base64.StdEncoding.EncodeToString(img.Bytes())}
	h.call(lead, "PUT", "/api/work/projects/SUP/desk/logo", DeskLogo{Data: base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>"))}, 400)
	h.call(lead, "PUT", "/api/work/projects/SUP/desk/logo", DeskLogo{Data: base64.StdEncoding.EncodeToString(make([]byte, portalLogoBytes+1))}, 413)
	h.call(lead, "PUT", "/api/work/projects/SUP/desk/logo", DeskLogo{Data: base64.StdEncoding.EncodeToString(append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...))}, 400)
	h.call(oncall, "PUT", "/api/work/projects/SUP/desk/logo", logo, 403)
	if d := decode[Desk](t, h.call(lead, "PUT", "/api/work/projects/SUP/desk/logo", logo, 200)); !d.Logo {
		t.Fatal("the logo was not kept")
	}
	rec = portal(lead, "GET", "/portal-api/desks/SUP/logo", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("logo: %d %v", rec.Code, rec.Header())
	}
	stranger := h.person("sam", "viewer", "")
	if rec := portal(stranger, "GET", "/portal-api/desks/SUP/logo", nil); rec.Code != 404 {
		t.Fatalf("a stranger read the logo: %d", rec.Code)
	}
	if pd := decode[PortalDesk](t, portal(lead, "GET", "/portal-api/desks/SUP", nil).Body.Bytes()); pd.Accent != "calm" || pd.Footer != "Open 9 to 5" || !pd.Logo {
		t.Fatalf("portal branding: %+v", pd)
	}
	h.call(lead, "POST", "/api/work/projects/SUP/desk/logo/clear", nil, 200)

	// Chat: administrators choose an Alerter; posts carry no description.
	var mu sync.Mutex
	var posts []ChatPost
	h.m.ChatName = func(_ context.Context, id string) string {
		if id == "chat-1" {
			return "Ops Chat"
		}
		return ""
	}
	h.m.Chat = func(_ context.Context, id string, p ChatPost) error {
		mu.Lock()
		defer mu.Unlock()
		posts = append(posts, p)
		return nil
	}
	h.call(lead, "PUT", "/api/work/projects/SUP/chat", ChatSettings{AlerterID: "chat-1", Events: []string{"created"}}, 403)
	h.call(admin, "PUT", "/api/work/projects/SUP/chat", ChatSettings{AlerterID: "nope", Events: []string{"created"}}, 400)
	h.call(admin, "PUT", "/api/work/projects/SUP/chat", ChatSettings{AlerterID: "chat-1", Events: []string{"shouted"}}, 400)
	if s := decode[ChatSettings](t, h.call(admin, "PUT", "/api/work/projects/SUP/chat", ChatSettings{AlerterID: "chat-1", Events: []string{"created"}}, 200)); s.Alerter != "Ops Chat" {
		t.Fatalf("chat: %+v", s)
	}
	h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "SUP", TypeID: task, Summary: "Disk <!channel> @here full", Description: "Secret details"}, 201)
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(posts) > 0 })
	mu.Lock()
	p := posts[0]
	mu.Unlock()
	all := p.Title + p.Text
	if strings.Contains(all, "Secret details") || strings.Contains(all, "<!channel>") || strings.Contains(all, "@here") || !strings.Contains(p.Title, "Disk") {
		t.Fatalf("chat post: %+v", p)
	}
}

// TestImportRelations covers worklogs, watchers and links between items
// of an import (WK10).
func TestImportRelations(t *testing.T) {
	d := &ImportData{}
	csv := "Summary,Issue key,Issue Type,Status,Watchers,Watchers,Log Work,Outward issue link (Blocks),Inward issue link (Relates)\n" +
		"First,OLD-1,Task,Open,ann,bob,Looked into it;2026-01-05 10:00;ann;5400,OLD-2,OLD-3\n" +
		"Second,OLD-2,Task,Open,,,,,\n"
	if err := readJiraCSV(d, []byte(csv)); err != nil {
		t.Fatal(err)
	}
	x := d.Issues[0]
	if len(x.Watchers) != 2 || len(x.Worklogs) != 1 || x.Worklogs[0].Minutes != 90 || x.Worklogs[0].Comment != "Looked into it" {
		t.Fatalf("parsed: %+v", x)
	}
	if len(x.Relations) != 2 || x.Relations[0] != (ImportRelation{Kind: "Blocks", Target: "OLD-2"}) || x.Relations[1] != (ImportRelation{Kind: "<Relates", Target: "OLD-3"}) {
		t.Fatalf("relations: %+v", x.Relations)
	}
	js := `{"issues":[{"key":"J-1","fields":{"summary":"One","worklog":{"worklogs":[{"author":{"accountId":"a1","displayName":"Ann"},"started":"2026-01-05T10:00:00.000+0000","timeSpentSeconds":3600}]},
 "watches":{"watchers":[{"accountId":"a1"}]},"issuelinks":[{"type":{"name":"Blocks"},"outwardIssue":{"key":"J-2"}},{"type":{"name":"Blocks"},"inwardIssue":{"key":"J-3"}}]}}]}`
	d = &ImportData{}
	if err := readJiraJSON(d, []byte(js)); err != nil {
		t.Fatal(err)
	}
	if x := d.Issues[0]; len(x.Worklogs) != 1 || x.Worklogs[0].Minutes != 60 || len(x.Watchers) != 1 || len(x.Relations) != 1 || x.Relations[0].Target != "J-2" {
		t.Fatalf("json: %+v", x)
	}
	// Bounded: one item cannot carry unlimited worklogs or links.
	big := ImportIssue{Ref: "B-1", Summary: "Big"}
	for range importMaxWorklogs + 50 {
		big.Worklogs = append(big.Worklogs, ImportWorklog{Minutes: 1})
		big.Relations = append(big.Relations, ImportRelation{Kind: "Blocks", Target: "X"})
	}
	d = &ImportData{}
	d.addIssue(big)
	if len(d.Issues[0].Worklogs) != importMaxWorklogs || len(d.Issues[0].Relations) != 100 {
		t.Fatal("not bounded")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		<-time.After(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// TestImportRelationsRun runs a whole import with work logs, watchers and
// links: their people are offered for mapping, and only mapped people who
// may browse the project become watchers.
func TestImportRelationsRun(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	ann := h.person("ann", "operator", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "REL", Name: "Relations", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/REL/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/REL/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: append(rules.Rules,
		Rule{PrincipalKind: "user", PrincipalID: ann.id, Permissions: []string{"browse"}})}, 200)
	now := time.Now()
	d := ImportData{Issues: []ImportIssue{
		{Ref: "R-1", Type: "Task", Summary: "First", Created: now,
			Worklogs:  []ImportWorklog{{Author: ImportUser{Ref: "wl.src", Name: "Wendy Log"}, Minutes: 30, Started: now, Comment: "Looked"}},
			Watchers:  []ImportUser{{Ref: "watch.src", Name: "Walt Watcher"}},
			Relations: []ImportRelation{{Kind: "Blocks", Target: "R-2"}, {Kind: "Nope", Target: "R-2"}, {Kind: "Blocks", Target: "R-404"}}},
		{Ref: "R-2", Type: "Task", Summary: "Second", Created: now},
	}}
	job := h.readyImport(admin, "REL", "jira_json", d)
	job = decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/"+job.ID+"/check", ImportMapping{}, 200))
	offered := map[string]bool{}
	for _, u := range job.Report.Users {
		offered[u.Ref] = true
	}
	if !offered["wl.src"] || !offered["watch.src"] {
		t.Fatalf("work-log authors and watchers are not offered for mapping: %+v", job.Report.Users)
	}
	job = h.ranImport(admin, job, ImportMapping{Users: map[string]string{"wl.src": ann.id, "watch.src": ann.id}})
	if job.State != "done" {
		t.Fatalf("run: %+v", job)
	}
	var minutes, watchers, links int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT COALESCE(sum(w.minutes),0) FROM work_worklogs w JOIN work_issues i ON i.id=w.issue_id WHERE i.summary='First'`).Scan(&minutes)
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_watchers w JOIN work_issues i ON i.id=w.issue_id WHERE i.summary='First' AND w.user_id::text=$1`, ann.id).Scan(&watchers)
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_links l JOIN work_issues i ON i.id=l.source_id WHERE i.summary='First'`).Scan(&links)
	if minutes != 30 || watchers != 1 || links != 1 {
		t.Fatalf("worklog minutes %d, watchers %d, links %d", minutes, watchers, links)
	}
	all := strings.Join(job.Report.Problems, "\n")
	if !strings.Contains(all, "Nope") || !strings.Contains(all, "R-404") {
		t.Fatalf("problems: %s", all)
	}
}

// TestWK10Review covers the WK10 review: settings keep plugin lists left
// out, badge plugins are asked at once under one deadline, chat text is
// plain, and each customer has a form budget.
func TestWK10Review(t *testing.T) {
	// 3. Masked links, emphasis and code reach chat as plain text.
	got := chatText("[click](https://evil.example.com/x) <https://evil.example.com|now> *b* _i_ `c` @here & www.evil.example.com")
	for _, bad := range []string{"evil.example.com", "[", "]", "<", ">", "*", "`", "@", "&", "_i_"} {
		if strings.Contains(got, bad) {
			t.Fatalf("chat text keeps %q: %s", bad, got)
		}
	}

	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	h.grantExtensions(admin, "fast")
	// 11. Saving settings without the plugin lists keeps them.
	s := decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	h.call(admin, "PUT", "/api/work/settings", SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes,
		MaxLevel: s.MaxLevel, AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, Version: s.Version}, 200)
	if s = decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200)); !slices.Contains(s.PluginGrants.CardBadges, "fast") {
		t.Fatalf("grants lost: %+v", s.PluginGrants)
	}
	h.call(admin, "PUT", "/api/work/settings", SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes,
		MaxLevel: s.MaxLevel, AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, Version: s.Version,
		PluginGrants: &PluginGrants{CardBadges: []string{"fast", "slow"}}}, 200)

	// 8. A slow plugin does not hold up the others past the deadline.
	old := badgeDeadline
	badgeDeadline = 300 * time.Millisecond
	defer func() { badgeDeadline = old }()
	h.m.PluginCall = func(ctx context.Context, _ *http.Request, plugin, kind, id string, args map[string]any) (json.RawMessage, error) {
		if plugin == "slow" {
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return json.RawMessage(`{"badges":{"RV-1":{"text":"Fast","tone":"info"}}}`), nil
	}
	ty := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	task := ""
	for _, x := range ty {
		if x.Name == "Task" {
			task = x.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "RV", Name: "Review", Template: "software"}, 201)
	h.call(admin, "PUT", "/api/work/projects/RV/plugin-panels", PluginPanelsSetting{Mode: "on"}, 200)
	h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "RV", TypeID: task, Summary: "One"}, 201)
	start := time.Now()
	b := decode[CardBadges](t, h.call(admin, "POST", "/api/work/projects/RV/card-badges", CardBadgesInput{Keys: []string{"RV-1"}}, 200))
	if time.Since(start) > 3*time.Second || len(b.Badges["RV-1"]) != 1 || !slices.Contains(b.Problems, "slow") {
		t.Fatalf("badges after %s: %+v", time.Since(start), b)
	}

	// 5. Each customer has a form budget besides the desk's.
	h.m.PluginForm = func(_ context.Context, plugin, id string) (string, json.RawMessage, error) {
		return "Access", json.RawMessage(`[{"id":"team","label":"Team","type":"text"}]`), nil
	}
	h.call(admin, "PUT", "/api/work/settings", SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes,
		MaxLevel: s.MaxLevel, AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, Version: s.Version + 1,
		PluginGrants: &PluginGrants{RequestForms: []string{"fast"}}}, 200)
	h.call(admin, "PUT", "/api/work/projects/RV/desk", Desk{Enabled: true}, 200)
	rt := decode[RequestType](t, h.call(admin, "POST", "/api/work/projects/RV/request-types", RequestType{Name: "Access", TypeID: task, PluginForm: "fast/access"}, 201))
	for range portalFormsPerMinute {
		_ = h.m.allow(h.ctx, admin.id, "portal-plugin-form", portalFormsPerMinute)
	}
	portalMux := http.NewServeMux()
	h.m.RegisterPortal(portalMux)
	body, _ := json.Marshal(PortalRequestInput{RequestTypeID: rt.ID, Summary: "Access", PluginValues: map[string]any{"team": "Ops"}})
	req := httptest.NewRequest("POST", "/portal-api/desks/RV/requests", bytes.NewReader(body))
	req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: admin.id, Username: admin.name, Role: admin.role}), tenant.Platform))
	rec := httptest.NewRecorder()
	portalMux.ServeHTTP(rec, req)
	if rec.Code != 429 {
		t.Fatalf("a customer past their form budget: %d %s", rec.Code, rec.Body.String())
	}
}
