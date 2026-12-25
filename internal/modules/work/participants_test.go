package work

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestParticipants: people added to a request see it, reply and hear of
// replies; nobody else does, and adding tells nothing about accounts.
func TestParticipants(t *testing.T) {
	h := newHarness(t)
	ctxP := tenant.With(context.Background(), tenant.Platform)
	for _, sql := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person'`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT ''`,
	} {
		if _, err := h.m.DB.Exec(ctxP, sql); err != nil {
			t.Fatal(err)
		}
	}
	admin := h.person("ada", "admin", "")
	agent := h.person("otto", "operator", "")
	reader := h.person("rita", "viewer", "")
	outsider := h.person("sam", "operator", "")
	other := h.person("tina", "admin", "2")
	customer := func(name string) person {
		p := h.person(name, "viewer", "")
		if _, err := h.m.DB.Exec(ctxP, `UPDATE users SET kind='customer',email=$2 WHERE id=$1`, p.id, name+"@example.com"); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cara, cole, mona, dora := customer("cara"), customer("cole"), customer("mona"), customer("dora")
	org := decode[Org](t, h.call(admin, "POST", "/api/work/orgs", Org{Name: "Example Org"}, 201))
	for _, p := range []person{cara, cole, mona} {
		h.call(admin, "PUT", "/api/work/orgs/"+org.ID+"/members/"+p.id, nil, 204)
	}
	mux := http.NewServeMux()
	h.m.RegisterPortal(mux)
	portal := func(p person, method, path string, body any, want int) []byte {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, "/portal-api"+path, bytes.NewReader(b))
		req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: p.id, Username: p.name, Role: p.role}), tenant.Platform))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s as %s: %d, want %d: %s", method, path, p.name, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	told := func(id string) (n int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, x := range h.notice {
			if x.UserID == id {
				n++
			}
		}
		h.notice = nil
		return
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "HELP", Name: "Help Desk", Template: "servicedesk"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/HELP/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/HELP/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: agent.id, Permissions: []string{"browse", "create", "edit", "comment", "transition"}},
		{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}}}}, 200)
	h.call(admin, "PUT", "/api/work/projects/HELP/desk-access", []DeskAccess{{Kind: "user", PrincipalID: cara.id}, {Kind: "user", PrincipalID: cole.id}, {Kind: "user", PrincipalID: dora.id}}, 200)
	task := ""
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == "Task" {
			task = x.ID
		}
	}
	rt := decode[RequestType](t, h.call(admin, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Get Help", TypeID: task}, 201))
	req := decode[PortalRequest](t, portal(cara, "POST", "/desks/HELP/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Printer"}, 201))
	path := "/requests/" + req.Key

	portal(cole, "GET", path, nil, 404)
	portal(cole, "POST", path+"/participants", ParticipantInput{Person: "cole"}, 404)
	// Somebody unknown and somebody who may not use the desk get one answer.
	a := string(portal(cara, "POST", path+"/participants", ParticipantInput{Person: "nobody@example.com"}, 400))
	if b := string(portal(cara, "POST", path+"/participants", ParticipantInput{Person: "mona@example.com"}, 400)); a != b {
		t.Fatalf("the refusals differ: %s %s", a, b)
	}
	// So do people of the desk outside the reporter's organisations: other
	// customers and staff.
	for _, name := range []string{"dora", "otto"} {
		if b := string(portal(cara, "POST", path+"/participants", ParticipantInput{Person: name}, 400)); a != b {
			t.Fatalf("the refusals differ: %s %s", a, b)
		}
	}
	portal(cara, "POST", path+"/participants", ParticipantInput{Person: "cara"}, 409)
	told(cole.id)
	if got := decode[PortalRequest](t, portal(cara, "POST", path+"/participants", ParticipantInput{Person: "Cole@Example.com"}, 200)); len(got.Participants) != 1 || got.Participants[0].Name != "Customer" {
		t.Fatalf("participants %+v", got.Participants)
	}
	if told(cole.id) != 1 {
		t.Fatal("the participant was not told")
	}
	if got := decode[PortalRequest](t, portal(cole, "GET", path, nil, 200)); got.Mine || got.CanRate {
		t.Fatalf("the participant's view %+v", got)
	}
	if list := decode[[]PortalBrief](t, portal(cole, "GET", "/requests?scope=participant", nil, 200)); len(list) != 1 {
		t.Fatalf("the participant's list %+v", list)
	}
	if list := decode[[]PortalBrief](t, portal(cole, "GET", "/requests?scope=mine", nil, 200)); len(list) != 0 {
		t.Fatalf("raised by the participant %+v", list)
	}
	portal(cole, "POST", path+"/participants", ParticipantInput{Person: "otto"}, 403)
	portal(cole, "POST", path+"/comments", CommentInput{Body: "Me too"}, 201)
	h.call(agent, "POST", "/api/work/issues/"+req.Key+"/comments", CommentInput{Body: "Looking", Visibility: "public"}, 201)
	if told(cole.id) != 1 {
		t.Fatal("the participant did not hear of the reply")
	}

	// Staff: edit to change, browse to read, nobody else.
	staff := "/api/work/issues/" + req.Key + "/participants"
	if list := decode[[]Participant](t, h.call(reader, "GET", staff, nil, 200)); len(list) != 1 || list[0].Name != "cole" {
		t.Fatalf("staff read %+v", list)
	}
	h.call(reader, "POST", staff, ParticipantInput{Person: "cole"}, 403)
	h.call(reader, "DELETE", staff+"/"+cole.id, nil, 403)
	h.call(outsider, "GET", staff, nil, 404)
	h.call(other, "GET", staff, nil, 404)
	h.call(cole, "GET", staff, nil, 404)
	h.call(agent, "POST", staff, ParticipantInput{Person: "mona"}, 400)
	if list := decode[[]Participant](t, h.call(agent, "DELETE", staff+"/"+cole.id, nil, 200)); len(list) != 0 {
		t.Fatalf("after removing %+v", list)
	}
	portal(cole, "GET", path, nil, 404)

	// A participant leaves; losing the desk also takes the request away.
	h.call(agent, "POST", staff, ParticipantInput{Person: "cole"}, 200)
	portal(cole, "DELETE", path+"/participants/"+cole.id, nil, 204)
	portal(cole, "GET", path, nil, 404)
	h.call(agent, "POST", staff, ParticipantInput{Person: "cole"}, 200)
	h.call(admin, "PUT", "/api/work/projects/HELP/desk-access", []DeskAccess{{Kind: "user", PrincipalID: cara.id}}, 200)
	portal(cole, "GET", path, nil, 404)
	told(cole.id)
	h.call(agent, "POST", "/api/work/issues/"+req.Key+"/comments", CommentInput{Body: "Done", Visibility: "public"}, 201)
	if told(cole.id) != 0 {
		t.Fatal("someone without the desk heard of a reply")
	}
	portal(mona, "GET", path, nil, 404)
	// Only requests have participants.
	plain := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", map[string]any{"projectId": "HELP", "typeId": task, "summary": "Internal"}, 201))
	h.call(agent, "POST", "/api/work/issues/"+plain.Key+"/participants", ParticipantInput{Person: "cara"}, 409)
}
