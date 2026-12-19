package work

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// fakeStatus plays the Uptime and Docs APIs for major incidents.
type fakeStatus struct {
	mu        sync.Mutex
	bodies    []map[string]any
	incidents map[string]map[string]any
	role      string
	docsFail  bool
	onDocs    func()
}

func (f *fakeStatus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var in map[string]any
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &in)
	}
	u := platform.CurrentUser(r)
	f.bodies = append(f.bodies, in)
	reply := func(code int, v any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/uptime/") && u.Role != f.role && u.Role != "admin":
		reply(403, map[string]string{"error": "Forbidden"})
	case r.Method == "GET" && r.URL.Path == "/api/uptime/incidents":
		list := []map[string]any{}
		for _, inc := range f.incidents {
			list = append(list, inc)
		}
		reply(200, list)
	case r.Method == "POST" && r.URL.Path == "/api/uptime/incidents":
		inc := map[string]any{"id": "inc-1", "version": 1.0, "state": "investigating", "title": in["title"], "pageIds": in["pageIds"], "monitorIds": []string{}}
		f.incidents["inc-1"] = inc
		reply(201, inc)
	case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/uptime/incidents/"):
		inc := f.incidents[strings.TrimPrefix(r.URL.Path, "/api/uptime/incidents/")]
		switch {
		case inc == nil:
			reply(404, map[string]string{"error": "Incident not found"})
		case in["version"].(float64) != inc["version"].(float64):
			reply(409, map[string]string{"error": "The incident changed"})
		default:
			inc["version"] = inc["version"].(float64) + 1
			inc["state"], inc["pageIds"], inc["title"] = in["state"], in["pageIds"], in["title"]
			reply(200, inc)
		}
	case r.Method == "POST" && r.URL.Path == "/api/docs/pages":
		if f.onDocs != nil {
			f.onDocs()
		}
		if f.docsFail {
			reply(403, map[string]string{"error": "Forbidden"})
			return
		}
		reply(201, map[string]any{"id": "page-1", "title": in["title"], "spaceKey": "ops", "slug": "postmortem"})
	default:
		w.WriteHeader(404)
	}
}

// TestMajorIncident covers WMI-1877 and its review: only incidents
// qualify; people who may edit act, never AI clients; outside calls run
// outside transactions, keep the status incident's own pages and version
// and never leave a public incident for a refused declaration; the
// public title is asked for; the commander is a project member; ending
// always fits, works when the status incident is gone and writes the
// postmortem only after the end is saved.
func TestMajorIncident(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	viewer := h.person("val", "operator", "")
	other := h.person("oz", "admin", "2")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	fake := &fakeStatus{incidents: map[string]map[string]any{}, role: "operator"}
	h.m.API = fake
	h.m.ChatName = func(_ context.Context, id string) string {
		if id == "chat-1" {
			return "Ops Chat"
		}
		return ""
	}
	var mu sync.Mutex
	var posts []ChatPost
	h.m.Chat = func(_ context.Context, _ string, p ChatPost) error {
		mu.Lock()
		defer mu.Unlock()
		posts = append(posts, p)
		return nil
	}

	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "INC", Name: "Incidents", Template: "incident"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/INC/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/INC/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "transition"}},
		{PrincipalKind: "user", PrincipalID: viewer.id, Permissions: []string{"browse"}},
	}}, 200)
	h.call(admin, "PUT", "/api/work/projects/INC/chat", ChatSettings{AlerterID: "chat-1", Events: []string{"major"}}, 200)
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	inc := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Incident"], Summary: "Checkout down for an internal client"}, 201))
	task := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Problem"], Summary: "Slow disks"}, 201))
	path := "/api/work/issues/" + inc.Key + "/major"

	if v := decode[MajorView](t, h.call(viewer, "GET", path, nil, 200)); !v.Eligible || v.Major != nil {
		t.Fatalf("view %+v", v)
	}
	if v := decode[MajorView](t, h.call(op, "GET", "/api/work/issues/"+task.Key+"/major", nil, 200)); v.Eligible {
		t.Fatal("a problem may be declared major")
	}
	h.call(op, "POST", "/api/work/issues/"+task.Key+"/major", MajorDeclareInput{}, 409)
	h.call(other, "GET", path, nil, 404)
	h.call(viewer, "POST", path, MajorDeclareInput{}, 403)
	h.call(op, "POST", path+"/notes", MajorNoteInput{Text: "early"}, 409)

	// The public title and message are asked for; the summary is never
	// used for them.
	h.call(op, "POST", path, MajorDeclareInput{StatusPageIDs: []string{"p1"}, StatusMessage: "Checkout fails"}, 400)
	h.call(op, "POST", path, MajorDeclareInput{StatusPageIDs: []string{"p1"}, StatusTitle: "Checkout problems"}, 400)
	// The commander may browse the project.
	h.call(op, "POST", path, MajorDeclareInput{CommanderID: other.id}, 400)
	// Without the right to post status incidents nothing is saved and no
	// action stays in progress.
	fake.mu.Lock()
	fake.role = "admin"
	fake.mu.Unlock()
	if b := h.call(op, "POST", path, MajorDeclareInput{StatusPageIDs: []string{"p1"}, StatusTitle: "Checkout problems", StatusMessage: "Checkout fails"}, 403); !strings.Contains(string(b), "status page") {
		t.Fatalf("declared without status rights: %s", b)
	}
	if v := decode[MajorView](t, h.call(op, "GET", path, nil, 200)); v.Major != nil || len(fake.incidents) != 0 {
		t.Fatal("a refused declaration left something behind")
	}
	fake.mu.Lock()
	fake.role = "operator"
	fake.mu.Unlock()
	v := decode[MajorView](t, h.call(op, "POST", path, MajorDeclareInput{CommanderID: admin.id, StatusPageIDs: []string{"p1"}, StatusTitle: "Checkout problems", StatusMessage: "Checkout fails"}, 200))
	mi := v.Major
	if mi == nil || !mi.Active || mi.Commander != "ada" || mi.CommanderID != admin.id || mi.DeclaredBy != "otto" || mi.Status == nil || mi.Status.Title != "Checkout problems" || mi.Pending != nil || len(mi.Timeline) != 2 {
		t.Fatalf("declared %+v", mi)
	}
	h.call(op, "POST", path, MajorDeclareInput{}, 409)
	h.call(op, "POST", path+"/notes", MajorNoteInput{Text: "Rolled back the deploy"}, 200)
	h.call(op, "POST", path+"/notes", MajorNoteInput{}, 400)
	h.call(op, "POST", path+"/notes", MajorNoteInput{CommanderID: other.id}, 400)
	h.call(op, "POST", path+"/notes", MajorNoteInput{CommanderID: viewer.id}, 200)

	// Someone changed the status incident on the status page: its pages
	// are kept and its new version read.
	fake.mu.Lock()
	fake.incidents["inc-1"]["pageIds"] = []string{"p1", "p2"}
	fake.incidents["inc-1"]["version"] = 5.0
	fake.mu.Unlock()
	h.call(op, "POST", path+"/status", MajorStatusInput{State: "resolved", Message: "x"}, 400)
	h.call(op, "POST", path+"/status", MajorStatusInput{State: "identified"}, 400)
	v = decode[MajorView](t, h.call(op, "POST", path+"/status", MajorStatusInput{State: "identified", Message: "A bad deploy"}, 200))
	fake.mu.Lock()
	if pages := fake.incidents["inc-1"]["pageIds"].([]any); len(pages) != 2 || v.Major.Status.Version != 6 {
		t.Fatalf("status incident %+v / %+v", fake.incidents["inc-1"], v.Major.Status)
	}
	fake.mu.Unlock()

	// A full timeline refuses notes but never the end.
	var full []MajorEntry
	for range majorTimeline - len(v.Major.Timeline) {
		full = append(full, MajorEntry{At: time.Now(), By: "otto", Kind: "note", Text: "filler"})
	}
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET major=jsonb_set(major,'{timeline}',(major->'timeline')||$2::jsonb) WHERE key=$1`, inc.Key, mustJSON(full)); err != nil {
		t.Fatal(err)
	}
	h.call(op, "POST", path+"/notes", MajorNoteInput{Text: "one more"}, 409)
	// The status incident was removed on the status page: the end still
	// works, with a warning; the postmortem is written after the end was
	// saved, and a refusal there is a warning too.
	fake.mu.Lock()
	delete(fake.incidents, "inc-1")
	fake.docsFail = true
	fake.onDocs = func() {
		var active bool
		_ = h.m.DB.QueryRow(ctxP, `SELECT (major->>'active')::boolean FROM work_issues WHERE key=$1`, inc.Key).Scan(&active)
		if active {
			t.Error("the postmortem was written before the end was saved")
		}
	}
	fake.mu.Unlock()
	h.call(viewer, "POST", path+"/end", MajorEndInput{}, 403)
	v = decode[MajorView](t, h.call(op, "POST", path+"/end", MajorEndInput{Message: "Fixed", PostmortemSpaceID: "space-1"}, 200))
	mi = v.Major
	if mi.Active || mi.EndedBy != "otto" || mi.Postmortem != nil || len(v.Warnings) != 2 || !strings.Contains(v.Warnings[0], "no longer exists") || !strings.Contains(v.Warnings[1], "postmortem") {
		t.Fatalf("ended %+v warnings %q", mi, v.Warnings)
	}
	n := len(mi.Timeline)
	if !strings.Contains(mi.Timeline[n-2].Text, "which val commanded") || mi.Timeline[n-1].Kind != "warning" {
		t.Fatalf("end entries %+v", mi.Timeline[n-3:])
	}
	h.call(op, "POST", path+"/end", MajorEndInput{}, 409)
	var notCommander int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM audit WHERE action='work.issue.major' AND details::text LIKE '%byCommander%false%'`).Scan(&notCommander)
	if notCommander != 1 {
		t.Fatalf("end by someone else audited %d times", notCommander)
	}

	// Declared again (the timeline is kept) and ended with a postmortem.
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET major=jsonb_set(major,'{timeline}','[]'::jsonb) WHERE key=$1`, inc.Key); err != nil {
		t.Fatal(err)
	}
	h.call(op, "POST", path, MajorDeclareInput{}, 200)
	fake.mu.Lock()
	fake.docsFail = false
	fake.mu.Unlock()
	v = decode[MajorView](t, h.call(op, "POST", path+"/end", MajorEndInput{PostmortemSpaceID: "space-1"}, 200))
	if v.Major.Postmortem == nil || v.Major.Postmortem.Link != "#docs/ops/postmortem" || len(v.Warnings) != 0 {
		t.Fatalf("postmortem %+v %q", v.Major.Postmortem, v.Warnings)
	}
	fake.mu.Lock()
	page := fake.bodies[len(fake.bodies)-1]["body"].(string)
	fake.mu.Unlock()
	if !strings.Contains(page, "## Timeline") || !strings.Contains(page, "Declared a major incident") {
		t.Fatalf("postmortem %q", page)
	}

	// Chat hears declarations, the handover, the update and the ends.
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		got := len(posts)
		mu.Unlock()
		if got >= 6 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if len(posts) != 6 || posts[0].Level != "critical" {
		t.Fatalf("chat %+v", posts)
	}
	mu.Unlock()
	var history int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_history h JOIN work_issues i ON i.id=h.issue_id WHERE i.key=$1 AND h.field='major'`, inc.Key).Scan(&history)
	if history != 4 {
		t.Fatalf("history %d", history)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
