package work

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestForms: administrators make forms, people who may create issues fill
// them in, and a public link works for strangers only while it is on.
func TestForms(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	maker := h.person("mia", "operator", "")
	reader := h.person("rita", "operator", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "kanban"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: maker.id, Permissions: []string{"browse", "create"}},
		{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}}}}, 200)
	task := typeNamed(t, h, admin, "Task")
	comp := decode[Component](t, h.call(admin, "POST", "/api/work/projects/ONE/components", ComponentInput{Name: "Website"}, 201))
	made := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Browser", Type: "select", Options: []Option{{Value: "Firefox"}, {Value: "Chrome"}}}, 201))["id"]
	var field Field
	for _, f := range decode[[]Field](t, h.call(admin, "GET", "/api/work/fields", nil, 200)) {
		if f.ID == made {
			field = f
		}
	}
	const forms = "/api/work/projects/ONE/forms"
	in := FormInput{Name: "Report a Problem", Description: "Tell us.", TypeID: task, SummaryLabel: "What is wrong?", Thanks: "Thank you!", Open: true, Contact: "required",
		Fields: []RequestField{
			{FieldID: "description", Label: "What happened?", Required: true},
			{FieldID: field.ID},
			{FieldID: "components", ShowWhen: &ShowWhen{FieldID: field.ID, Equals: field.Options[0].ID}},
			{FieldID: "priority", Hidden: true, Default: json.RawMessage(`"high"`)},
		}}
	h.call(maker, "POST", forms, in, 403)
	bad := in
	bad.Fields = []RequestField{{FieldID: "status"}}
	h.call(admin, "POST", forms, bad, 400)
	f := decode[Form](t, h.call(admin, "POST", forms, in, 201))
	if len(f.Asks) != 3 || f.Asks[0].Label != "What happened?" || f.Asks[2].Options[0].Value != "Website" || f.Public {
		t.Fatalf("form: %+v", f)
	}

	// In WeManageIt: as the person who fills it in.
	answers := forms + "/" + f.ID + "/answers"
	h.call(reader, "POST", answers, FormAnswer{Summary: "x"}, 403)
	if b := h.call(maker, "POST", answers, FormAnswer{Summary: "No text"}, 400); !strings.Contains(string(b), "What happened? is required") {
		t.Errorf("missing answer: %s", b)
	}
	sent := decode[FormSent](t, h.call(maker, "POST", answers, FormAnswer{Summary: "Broken page", Fields: map[string]json.RawMessage{
		"description": json.RawMessage(`"It is blank"`), field.ID: json.RawMessage(`"` + field.Options[0].ID + `"`), "components": json.RawMessage(`["` + comp.ID + `"]`),
		"priority": json.RawMessage(`"low"`)}}, 201))
	is := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+sent.Key, nil, 200))
	if is.Summary != "Broken page" || is.Description != "It is blank" || is.Priority != "high" || is.ReporterID != maker.id || len(is.ComponentIDs) != 1 || string(is.Fields[field.ID]) == "" {
		t.Errorf("issue: %+v", is)
	}
	if got := decode[[]Form](t, h.call(maker, "GET", forms, nil, 200)); len(got) != 1 || got[0].Answers != 1 {
		t.Errorf("maker's forms: %+v", got)
	}
	if got := decode[[]Form](t, h.call(reader, "GET", forms, nil, 200)); len(got) != 0 {
		t.Errorf("reader's forms: %+v", got)
	}
	if b := h.call(admin, "GET", "/api/work/search?wql="+"form+%3D+%22report+a+problem%22", nil, 200); !strings.Contains(string(b), sent.Key) {
		t.Errorf("search by form: %.300s", b)
	}

	// The public link.
	pub := http.NewServeMux()
	h.m.RegisterPublic(pub)
	now := time.Now()
	h.m.Now = func() time.Time { return now }
	visit := func(method, link string, body any, want int, headers ...string) []byte {
		t.Helper()
		now = now.Add(time.Minute)
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/public/api"+strings.TrimPrefix(link, "/public"), bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		pub.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, link, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	h.call(maker, "PUT", forms+"/"+f.ID+"/link", FormLinkInput{On: true}, 403)
	f = decode[Form](t, h.call(admin, "PUT", forms+"/"+f.ID+"/link", FormLinkInput{On: true}, 200))
	link := f.PublicLink
	if link == "" || !f.Public || f.PublicBy != "ada" {
		t.Fatalf("link: %+v", f)
	}
	if got := decode[[]Form](t, h.call(maker, "GET", forms, nil, 200)); got[0].PublicLink != "" || !got[0].Public {
		t.Errorf("the link is for administrators: %+v", got[0])
	}
	seen := string(visit("GET", link, nil, 200))
	for _, private := range []string{"ada", "ONE", f.ID, task, "high"} {
		if strings.Contains(seen, `"`+private+`"`) {
			t.Errorf("the public form tells %q: %s", private, seen)
		}
	}
	good := FormAnswer{Summary: "From outside", Name: "Kim", Email: "kim@example.com", Fields: map[string]json.RawMessage{"description": json.RawMessage(`"Hi @mia"`)}}
	visit("POST", link, good, 403, "X-WMI-Request", "0")
	visit("POST", link, good, 403, "Origin", "https://elsewhere.example")
	visit("POST", link, FormAnswer{Summary: "Nobody", Fields: good.Fields}, 400)
	noted := len(h.notice)
	if b := string(visit("POST", link, good, 201)); strings.Contains(b, "ONE-") || !strings.Contains(b, "Thank you!") {
		t.Errorf("answer: %s", b)
	}
	if len(h.notice) != noted {
		t.Errorf("a stranger's text notified someone: %+v", h.notice[noted:])
	}
	robot := good
	robot.Website, robot.Summary = "https://spam.example", "Spam"
	visit("POST", link, robot, 201)
	is = decode[Issue](t, h.call(admin, "GET", "/api/work/issues/ONE-2", nil, 200))
	if is.Summary != "From outside" || is.ReporterID != "" || is.ReporterName != "Kim (Public Form)" || !strings.Contains(is.Description, "kim\\@example.com") {
		t.Errorf("public issue: %+v", is)
	}
	h.call(admin, "GET", "/api/work/issues/ONE-3", nil, 404)

	// One address sends at most five a minute; the last answer was the first.
	for i := range 5 {
		now = now.Add(-time.Minute)
		visit("POST", link, robot, map[bool]int{true: 201, false: 429}[i < 4])
	}

	// A new address ends the old one; off, closed and removed all end it.
	f = decode[Form](t, h.call(admin, "PUT", forms+"/"+f.ID+"/link", FormLinkInput{On: true}, 200))
	visit("GET", link, nil, 404)
	link = f.PublicLink
	visit("GET", link, nil, 200)
	in.Version = 1
	h.call(admin, "PUT", forms+"/"+f.ID, in, 409)
	in.Version, in.Open = f.Version, false
	f = decode[Form](t, h.call(admin, "PUT", forms+"/"+f.ID, in, 200))
	visit("GET", link, nil, 404)
	h.call(maker, "POST", answers, FormAnswer{Summary: "Late", Fields: good.Fields}, 409)
	in.Version, in.Open = f.Version, true
	h.call(admin, "PUT", forms+"/"+f.ID, in, 200)
	visit("GET", link, nil, 200)
	// So does the end of its publisher's account.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE users SET status='disabled' WHERE id=$1`, admin.id); err != nil {
		t.Fatal(err)
	}
	visit("GET", link, nil, 404)
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE users SET status='active' WHERE id=$1`, admin.id); err != nil {
		t.Fatal(err)
	}
	if f = decode[Form](t, h.call(admin, "PUT", forms+"/"+f.ID+"/link", FormLinkInput{}, 200)); f.Public {
		t.Error("the link stayed on")
	}
	visit("POST", link, good, 404)
	h.call(admin, "DELETE", forms+"/"+f.ID, nil, 204)
	h.call(admin, "GET", "/api/work/issues/ONE-2", nil, 200)
}
