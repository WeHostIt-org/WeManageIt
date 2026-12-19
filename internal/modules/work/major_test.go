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

// TestMajorIncident covers WMI-1877: an incident declared major gets a
// commander, a timeline, a status page incident kept as the person, chat
// posts and a postmortem page; only incidents qualify, only people who
// may edit act, never AI clients, and other tenants see nothing.
func TestMajorIncident(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	viewer := h.person("val", "operator", "")
	other := h.person("oz", "admin", "2")

	var mu sync.Mutex
	var calls []string
	var bodies []map[string]any
	statusRole := "operator"
	h.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		raw, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(raw, &in)
		calls = append(calls, r.Method+" "+r.URL.Path+" as "+platform.CurrentUser(r).Username)
		bodies = append(bodies, in)
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/uptime/incidents") && platform.CurrentUser(r).Role != statusRole && platform.CurrentUser(r).Role != "admin":
			w.WriteHeader(403)
			w.Write([]byte(`{"error":"Forbidden"}`))
		case r.Method == "POST" && r.URL.Path == "/api/uptime/incidents":
			w.WriteHeader(201)
			w.Write([]byte(`{"id":"inc-1","version":1,"state":"investigating"}`))
		case r.Method == "PUT" && r.URL.Path == "/api/uptime/incidents/inc-1":
			v, _ := in["version"].(float64)
			w.Write([]byte(`{"id":"inc-1","version":` + itoa(int(v)+1) + `,"state":"` + in["state"].(string) + `"}`))
		case r.Method == "POST" && r.URL.Path == "/api/docs/pages":
			w.WriteHeader(201)
			w.Write([]byte(`{"id":"page-1","title":"` + in["title"].(string) + `","spaceKey":"ops","slug":"postmortem-inc-1"}`))
		default:
			w.WriteHeader(404)
		}
	})
	h.m.ChatName = func(_ context.Context, id string) string {
		if id == "chat-1" {
			return "Ops Chat"
		}
		return ""
	}
	ctxP := tenant.With(context.Background(), tenant.Platform)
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
	inc := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "INC", TypeID: ty["Incident"], Summary: "Checkout <b>down</b>"}, 201))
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

	// A person who may not post status incidents cannot declare with one;
	// nothing is saved.
	statusRole = "admin"
	if b := h.call(op, "POST", path, MajorDeclareInput{StatusPageIDs: []string{"p1"}}, 403); !strings.Contains(string(b), "status page") {
		t.Fatalf("declared without status rights: %s", b)
	}
	if v := decode[MajorView](t, h.call(op, "GET", path, nil, 200)); v.Major != nil {
		t.Fatal("a refused declaration was saved")
	}
	statusRole = "operator"
	v := decode[MajorView](t, h.call(op, "POST", path, MajorDeclareInput{Commander: "Ada", StatusPageIDs: []string{"p1"}, StatusMessage: "Checkout fails"}, 200))
	mi := v.Major
	if mi == nil || !mi.Active || mi.Commander != "Ada" || mi.DeclaredBy != "otto" || mi.Status == nil || mi.Status.IncidentID != "inc-1" || mi.Status.Title != "Checkout <b>down</b>" || len(mi.Timeline) != 2 {
		t.Fatalf("declared %+v", mi)
	}
	h.call(op, "POST", path, MajorDeclareInput{}, 409)
	h.call(op, "POST", path+"/notes", MajorNoteInput{Text: "Rolled back the deploy"}, 200)
	h.call(op, "POST", path+"/notes", MajorNoteInput{}, 400)
	h.call(op, "POST", path+"/notes", MajorNoteInput{Commander: "Otto"}, 200)
	h.call(op, "POST", path+"/status", MajorStatusInput{State: "resolved", Message: "x"}, 400)
	h.call(op, "POST", path+"/status", MajorStatusInput{State: "identified"}, 400)
	h.call(op, "POST", path+"/status", MajorStatusInput{State: "identified", Message: "A bad deploy"}, 200)
	h.call(viewer, "POST", path+"/end", MajorEndInput{}, 403)
	v = decode[MajorView](t, h.call(op, "POST", path+"/end", MajorEndInput{Message: "Fixed", PostmortemSpaceID: "space-1"}, 200))
	mi = v.Major
	if mi.Active || mi.EndedBy != "otto" || mi.Status.State != "resolved" || mi.Postmortem == nil || mi.Postmortem.Link != "#docs/ops/postmortem-inc-1" || mi.Commander != "Otto" {
		t.Fatalf("ended %+v", mi)
	}
	h.call(op, "POST", path+"/end", MajorEndInput{}, 409)

	mu.Lock()
	want := []string{"POST /api/uptime/incidents as otto", "POST /api/uptime/incidents as otto", "PUT /api/uptime/incidents/inc-1 as otto", "PUT /api/uptime/incidents/inc-1 as otto", "POST /api/docs/pages as otto"}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls %q", calls)
	}
	if bodies[3]["version"].(float64) != 2 || bodies[3]["state"] != "resolved" || bodies[3]["pinned"] != false {
		t.Fatalf("resolve %+v", bodies[3])
	}
	page := bodies[4]["body"].(string)
	if !strings.Contains(page, "Rolled back the deploy") || strings.Contains(page, "<b>") || !strings.Contains(page, "## Timeline") {
		t.Fatalf("postmortem %q", page)
	}
	mu.Unlock()

	// Chat hears the declaration, the handover, the update and the end,
	// not plain notes.
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(posts)
		mu.Unlock()
		if n >= 4 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if len(posts) != 4 || posts[0].Level != "critical" || strings.Contains(posts[0].Text+posts[0].Title, "<b>") {
		t.Fatalf("chat %+v", posts)
	}
	mu.Unlock()

	var history, audits int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_history h JOIN work_issues i ON i.id=h.issue_id WHERE i.key=$1 AND h.field='major'`, inc.Key).Scan(&history)
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM audit WHERE action='work.issue.major'`).Scan(&audits)
	if history != 2 || audits != 5 {
		t.Fatalf("history %d audits %d", history, audits)
	}
	full := decode[MajorView](t, h.call(viewer, "GET", path, nil, 200))
	if len(full.Major.Timeline) != 8 {
		t.Fatalf("timeline %+v", full.Major.Timeline)
	}
}
