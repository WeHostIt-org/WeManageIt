package work

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// fakeAccounts records set-up links instead of mailing them.
type fakeAccounts struct{ sent *[]string }

func (fakeAccounts) CreateCustomer(context.Context, string, string, string) (string, error) {
	return platform.ID(), nil
}

func (f fakeAccounts) SendSetup(_ context.Context, userID, _, _ string) error {
	*f.sent = append(*f.sent, userID)
	return nil
}

// draftKnowledge is fakeKnowledge that records drafts.
type draftKnowledge struct {
	fakeKnowledge
	drafts *[]string
}

func (k draftKnowledge) Draft(_ context.Context, _ *http.Request, space, title, _ string) (string, error) {
	*k.drafts = append(*k.drafts, space+"/"+title)
	return "33333333-3333-3333-3333-333333333333", nil
}

// TestServiceDeskReview covers the fixes of WK6's security review.
func TestServiceDeskReview(t *testing.T) {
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
	lead := h.person("lena", "operator", "")
	agent := h.person("otto", "operator", "")
	if _, err := h.m.DB.Exec(ctxP, `UPDATE users SET display_name='Otto Agent' WHERE id=$1`, agent.id); err != nil {
		t.Fatal(err)
	}
	customer := func(name, email string) person {
		p := h.person(name, "viewer", "")
		if _, err := h.m.DB.Exec(ctxP, `UPDATE users SET kind='customer',email=$2 WHERE id=$1`, p.id, email); err != nil {
			t.Fatal(err)
		}
		p.role = "viewer"
		return p
	}
	cara := customer("cara", "cara@example.com")
	cole := customer("cole", "cole@example.com")
	mona := customer("mona", "mona@example.org")
	var drafts, sent []string
	h.m.Knowledge = draftKnowledge{drafts: &drafts}
	h.m.Customers = fakeAccounts{sent: &sent}
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	portalMux := http.NewServeMux()
	h.m.RegisterPortal(portalMux)
	portal := func(p person, method, path string, body any, want int) []byte {
		t.Helper()
		b, raw := body.([]byte)
		if !raw && body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: p.id, Username: p.name, Role: p.role}), tenant.Platform))
		rec := httptest.NewRecorder()
		portalMux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s as %s: %d, want %d: %s", method, path, p.name, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "HELP", Name: "Help Desk", Template: "servicedesk", LeadID: lead.id}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/HELP/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/HELP/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: agent.id, Permissions: []string{"browse", "create", "edit", "comment", "transition"}},
	}}, 200)
	// Limits default safely and are bounded.
	if d := decode[Desk](t, h.call(lead, "GET", "/api/work/projects/HELP/desk", nil, 200)); d.CustomerQuotaMb != defaultCustomerQuotaMb || d.DeskQuotaMb != defaultDeskQuotaMb || d.RequestsPerMinute != defaultRequestsPerMinute {
		t.Fatalf("desk limit defaults: %+v", d)
	}
	h.call(lead, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, RequestsPerMinute: 1000000}, 400)
	h.call(lead, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, KnowledgeSpace: "help", CustomerQuotaMb: 1, RequestsPerMinute: 2}, 200)
	h.call(lead, "PUT", "/api/work/projects/HELP/desk-access", []DeskAccess{{Kind: "user", PrincipalID: cara.id}, {Kind: "user", PrincipalID: cole.id}}, 200)
	rt := decode[RequestType](t, h.call(lead, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Get Help", TypeID: ty["Task"]}, 201))
	create := func(p person, summary, description string, want int) PortalRequest {
		return decode[PortalRequest](t, portal(p, "POST", "/portal-api/desks/HELP/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: summary, Description: description}, want))
	}

	// 3. Mentions: neither a portal request nor a customer's comment names
	// anyone.
	h.mu.Lock()
	h.notice = nil
	h.mu.Unlock()
	req := create(cara, "Printer", "Ask @otto and @lena", 201)
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/comments", CommentInput{Body: "@otto please"}, 201)
	h.mu.Lock()
	for _, n := range h.notice {
		if n.Kind == "mentioned" {
			t.Fatalf("a customer mentioned someone: %+v", n)
		}
	}
	h.mu.Unlock()

	// 3. The desk's own request rate, across its customers.
	create(cole, "Second", "", 201)
	portal(cole, "POST", "/portal-api/desks/HELP/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Third"}, 429)

	// 3. Byte quotas: a customer's uploads stop at their quota (1 MB here).
	half := bytes.Repeat([]byte("a"), 600<<10)
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/attachments?name=a.txt", half, 201)
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/attachments?name=b.txt", half, 413)
	h.call(lead, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, KnowledgeSpace: "help", CustomerQuotaMb: 5, DeskQuotaMb: 1, RequestsPerMinute: 2}, 200)
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/attachments?name=b.txt", half, 413)

	// 6. One path for public replies: a staff reply through the portal
	// stamps the first response and tells the customer.
	h.mu.Lock()
	h.notice = nil
	h.mu.Unlock()
	portal(agent, "POST", "/portal-api/requests/"+req.Key+"/comments", CommentInput{Body: "On it"}, 201)
	var responded bool
	_ = h.m.DB.QueryRow(ctxP, `SELECT first_response_at IS NOT NULL FROM work_issues WHERE key=$1`, req.Key).Scan(&responded)
	told := false
	h.mu.Lock()
	for _, n := range h.notice {
		if n.UserID == cara.id && strings.HasPrefix(n.Title, "New Reply") {
			told = true
		}
	}
	h.mu.Unlock()
	if !responded || !told {
		t.Fatalf("a staff reply through the portal: responded %v, told %v", responded, told)
	}
	// 6. An internal note never becomes public by an edit.
	note := decode[Comment](t, h.call(agent, "POST", "/api/work/issues/"+req.Key+"/comments", CommentInput{Body: "VIP", Visibility: "internal"}, 201))
	h.call(agent, "PUT", "/api/work/comments/"+note.ID, CommentInput{Body: "VIP", Visibility: "public"}, 409)
	h.call(agent, "PUT", "/api/work/comments/"+note.ID, CommentInput{Body: "VIP customer", Visibility: "internal"}, 200)

	// 10. Staff see customers marked; customers see staff by display name,
	// or as Support when the desk hides names; never a username.
	is := decode[Issue](t, h.call(agent, "GET", "/api/work/issues/"+req.Key, nil, 200))
	if !is.ReporterCustomer {
		t.Fatal("the reporter is not marked as a customer")
	}
	for _, c := range decode[[]Comment](t, h.call(agent, "GET", "/api/work/issues/"+req.Key+"/comments", nil, 200)) {
		if c.Customer != (c.AuthorID == cara.id) {
			t.Fatalf("customer mark on %+v", c)
		}
	}
	names := func() []string {
		var out []string
		for _, c := range decode[PortalRequest](t, portal(cara, "GET", "/portal-api/requests/"+req.Key, nil, 200)).Comments {
			if c.Agent {
				out = append(out, c.Author)
			}
		}
		return out
	}
	if n := names(); len(n) != 1 || n[0] != "Otto Agent" {
		t.Fatalf("staff names on the portal: %v", n)
	}
	h.call(lead, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, KnowledgeSpace: "help", HideAgentNames: true}, 200)
	if n := names(); len(n) != 1 || n[0] != "Support" {
		t.Fatalf("hidden staff names on the portal: %v", n)
	}
	if _, err := h.m.DB.Exec(ctxP, `UPDATE users SET display_name='' WHERE id=$1`, agent.id); err != nil {
		t.Fatal(err)
	}
	h.call(lead, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, KnowledgeSpace: "help"}, 200)
	if n := names(); len(n) != 1 || n[0] != "Support" {
		t.Fatalf("a staff username reached the portal: %v", n)
	}

	// 2. Create Article saves a draft through Docs, never a public page.
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET resolved_at=now() WHERE key=$1`, req.Key); err != nil {
		t.Fatal(err)
	}
	h.call(agent, "POST", "/api/work/issues/"+req.Key+"/article", nil, 201)
	if len(drafts) != 1 || drafts[0] != "space-help/Printer" {
		t.Fatalf("article drafts: %v", drafts)
	}

	// 5. A customer's emailed reply is their public reply, with no address.
	h.call(admin, "PUT", "/api/work/projects/HELP/email-in", EmailIn{Enabled: true, Senders: []string{"@example.com"}, AuthServIDs: []string{"mx.example.com"}, TypeID: ty["Task"]}, 200)
	mail := func(m EmailMessage) EmailResult {
		m.Headers = map[string]string{"Authentication-Results": "mx.example.com; dkim=pass header.d=example.com"}
		return decode[EmailResult](t, h.call(admin, "POST", "/api/work/projects/HELP/email", m, 200))
	}
	if r := mail(EmailMessage{From: "Cara <cara@example.com>", Subject: "Re: [" + req.Key + "] Printer", Text: "Fixed, thanks"}); r.Result != "commented" || r.Issue != req.Key {
		t.Fatalf("the customer's mail: %+v", r)
	}
	var vis, author, body string
	_ = h.m.DB.QueryRow(ctxP, `SELECT c.visibility,c.author_id,c.body FROM work_comments c JOIN work_issues i ON i.id=c.issue_id WHERE i.key=$1 ORDER BY c.created_at DESC LIMIT 1`, req.Key).Scan(&vis, &author, &body)
	if vis != "public" || author != cara.id || strings.Contains(body, "@") {
		t.Fatalf("the customer's emailed reply: %s %s %q", vis, author, body)
	}

	// 8. Customers and organisations: a desk administrator sees only those
	// on their desks' access lists; an instance administrator all.
	if list := decode[[]Customer](t, h.call(lead, "GET", "/api/work/customers", nil, 200)); len(list) != 2 {
		t.Fatalf("the lead's customers: %+v", list)
	}
	if list := decode[[]Customer](t, h.call(admin, "GET", "/api/work/customers", nil, 200)); len(list) != 3 {
		t.Fatalf("the administrator's customers: %+v", list)
	}
	org := decode[Org](t, h.call(admin, "POST", "/api/work/orgs", Org{Name: "Other Co"}, 201))
	h.call(admin, "PUT", "/api/work/orgs/"+org.ID+"/members/"+mona.id, nil, 204)
	if list := decode[[]Org](t, h.call(lead, "GET", "/api/work/orgs", nil, 200)); len(list) != 0 {
		t.Fatalf("an organisation off the lead's desks: %+v", list)
	}
	h.call(agent, "GET", "/api/work/orgs", nil, 403)

	// 9. Instance administrators send a set-up link again.
	h.call(lead, "POST", "/api/work/customers/"+cara.id+"/setup", nil, 403)
	h.call(admin, "POST", "/api/work/customers/"+agent.id+"/setup", nil, 404)
	h.call(admin, "POST", "/api/work/customers/"+cara.id+"/setup", nil, 204)
	if len(sent) != 1 || sent[0] != cara.id {
		t.Fatalf("set-up links: %v", sent)
	}
}

// TestSLADueSweep covers the SLA review fixes: the sweep reads due timers
// only (many running ones that are not due never hold back one that is),
// and a goal that starts to apply counts from then, never backdated.
func TestSLADueSweep(t *testing.T) {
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
	cara := h.person("cara", "viewer", "")
	if _, err := h.m.DB.Exec(ctxP, `UPDATE users SET kind='customer' WHERE id=$1`, cara.id); err != nil {
		t.Fatal(err)
	}
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	portalMux := http.NewServeMux()
	h.m.RegisterPortal(portalMux)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "HELP", Name: "Help Desk", Template: "servicedesk", LeadID: admin.id}, 201)
	h.call(admin, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, AllCustomers: true}, 200)
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	rt := decode[RequestType](t, h.call(admin, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Get Help", TypeID: ty["Task"]}, 201))
	start := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	h.m.Now = func() time.Time { return start }
	b, _ := json.Marshal(PortalRequestInput{RequestTypeID: rt.ID, Summary: "Old"})
	req := httptest.NewRequest("POST", "/portal-api/desks/HELP/requests", bytes.NewReader(b))
	req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: cara.id, Username: "cara", Role: "viewer"}), tenant.Platform))
	rec := httptest.NewRecorder()
	portalMux.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Fatalf("the request: %d %s", rec.Code, rec.Body.String())
	}
	key := decode[PortalRequest](t, rec.Body.Bytes()).Key
	// Five hours later an SLA of one hour is made: it starts now.
	later := start.Add(5 * time.Hour)
	h.m.Now = func() time.Time { return later }
	h.call(admin, "POST", "/api/work/projects/HELP/slas", SLA{Name: "Respond", Metric: "first_response", TargetMinutes: 60, WarnPercent: 50}, 201)
	var started time.Time
	var due *time.Time
	if err := h.m.DB.QueryRow(ctxP, `SELECT x.started_at,x.due_at FROM work_sla_timers x JOIN work_issues i ON i.id=x.issue_id WHERE i.key=$1`, key).Scan(&started, &due); err != nil {
		t.Fatal(err)
	}
	if !started.Equal(later) || due == nil || !due.Equal(later.Add(30*time.Minute)) {
		t.Fatalf("a new goal's timer: started %v (want %v), due %v", started, later, due)
	}
	h.m.SweepSLA(ctxP)
	var breached bool
	_ = h.m.DB.QueryRow(ctxP, `SELECT breached_at IS NOT NULL FROM work_sla_timers x JOIN work_issues i ON i.id=x.issue_id WHERE i.key=$1`, key).Scan(&breached)
	if breached {
		t.Fatal("a new goal breached at once (backdated)")
	}
	// 1500 running timers that are not due come first by ID; the due one
	// is still swept.
	var slaID, issueID string
	_ = h.m.DB.QueryRow(ctxP, `SELECT x.sla_id::text,x.issue_id::text FROM work_sla_timers x JOIN work_issues i ON i.id=x.issue_id WHERE i.key=$1`, key).Scan(&slaID, &issueID)
	if _, err := h.m.DB.Exec(ctxP, `DELETE FROM work_sla_timers WHERE issue_id::text=$1`, issueID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_issues(tenant_id,id,project_id,number,key,type_id,summary,status_id,workflow_id,reporter_id,reporter_name,rank,search,request_type_id)
 SELECT tenant_id,gen_random_uuid(),project_id,1000+g,'HELP-'||(1000+g),type_id,'Bulk '||g,status_id,workflow_id,reporter_id,reporter_name,'h'||lpad((1000+g)::text,12,'0'),search,request_type_id
 FROM work_issues, generate_series(1,1500) g WHERE id::text=$1`, issueID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_sla_timers(tenant_id,issue_id,sla_id,started_at,running_since,due_at)
 SELECT tenant_id,id,$1,$2,$2,$3 FROM work_issues WHERE key LIKE 'HELP-1%' AND number>=1000`, slaID, later, later.Add(240*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_sla_timers(tenant_id,issue_id,sla_id,started_at,running_since,due_at) SELECT tenant_id,id,$2,$3,$3,$4 FROM work_issues WHERE id::text=$1`,
		issueID, slaID, later, later.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	h.m.Now = func() time.Time { return later.Add(2 * time.Hour) }
	h.m.SweepSLA(ctxP)
	_ = h.m.DB.QueryRow(ctxP, `SELECT breached_at IS NOT NULL FROM work_sla_timers WHERE issue_id::text=$1`, issueID).Scan(&breached)
	if !breached {
		t.Fatal("a due timer was held back by timers that are not due")
	}
	var swept int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_sla_timers WHERE warned_at IS NOT NULL OR breached_at IS NOT NULL`).Scan(&swept)
	if swept != 1 {
		t.Fatalf("timers that are not due were swept: %d", swept)
	}
}
