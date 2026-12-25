package work

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestNotificationsAutomationIntegrations covers WK5: project notification
// rules, Flow events, alert intake, webhooks, email in and release notes,
// each acting with a real person's rights and never leaking issues.
func TestNotificationsAutomationIntegrations(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	pat := h.person("pat", "operator", "")
	stranger := h.person("sam", "operator", "")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	api := http.NewServeMux()
	h.m.Register(api)
	// The Server env-1 is inventory asset asset-9, for whoever asks.
	api.HandleFunc("GET /api/inventory/lookup", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "environment:env-1" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"id":"asset-9","name":"web-1"}`))
	})
	// Only the first security case is visible to the acting person.
	api.HandleFunc("GET /api/cases/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "11111111-1111-4111-8111-111111111111" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"id":"11111111-1111-4111-8111-111111111111"}`))
	})
	api.HandleFunc("GET /api/inventory/assets/asset-9", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":"asset-9","name":"web-1"}`))
	})
	h.m.API = api
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	h.m.Vault = vault
	h.m.CanReadAlert = func(_ context.Context, _ string, a AlertRef) bool { return a.ID != "" }
	var evMu sync.Mutex
	var events []string
	h.m.Event = func(_ context.Context, typ, kind, id string, data map[string]any) {
		evMu.Lock()
		defer evMu.Unlock()
		events = append(events, typ+" "+str(data["key"]))
	}
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "comment", "transition", "assign"}},
		{PrincipalKind: "user", PrincipalID: pat.id, Permissions: []string{"browse", "comment"}},
	}}, 200)
	notices := func() []Notice {
		h.mu.Lock()
		defer h.mu.Unlock()
		out := append([]Notice{}, h.notice...)
		h.notice = nil
		return out
	}

	// Notification rules: defaults, then a comment reaches the reporter and
	// watchers but never the person who commented.
	pn := decode[ProjectNotifications](t, h.call(op, "GET", "/api/work/projects/OPS/notifications", nil, 200))
	if pn.CanEdit || len(pn.Rules["commented"]) != 3 {
		t.Fatalf("defaults: %+v", pn)
	}
	h.call(op, "PUT", "/api/work/projects/OPS/notifications", map[string]any{"rules": NotifyRules{}}, 403)
	h.call(admin, "PUT", "/api/work/projects/OPS/notifications", map[string]any{"rules": NotifyRules{"created": {"lead", "nobody"}}}, 400)
	h.call(admin, "PUT", "/api/work/projects/OPS/notifications", map[string]any{"rules": NotifyRules{"created": {"watchers"}}}, 200)
	stranger.tenant = ""
	h.call(stranger, "GET", "/api/work/projects/OPS/notifications", nil, 404)
	issue := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: "Rotate the backup keys"}, 201))
	h.call(pat, "POST", "/api/work/issues/"+issue.Key+"/watchers", nil, 200)
	h.call(stranger, "POST", "/api/work/issues/"+issue.Key+"/watchers", nil, 404)
	notices()
	h.call(pat, "POST", "/api/work/issues/"+issue.Key+"/comments", CommentInput{Body: "Done on staging"}, 201)
	got := notices()
	if len(got) != 1 || got[0].UserID != op.id || got[0].Kind != "commented" || strings.Contains(got[0].Body, "staging") {
		t.Fatalf("comment notices: %+v", got)
	}
	// A muted project is quiet, but a mention still arrives.
	h.call(op, "PUT", "/api/work/projects/OPS/mute", map[string]any{"muted": true}, 200)
	h.call(pat, "POST", "/api/work/issues/"+issue.Key+"/comments", CommentInput{Body: "More news"}, 201)
	if got := notices(); len(got) != 0 {
		t.Fatalf("a muted project notified: %+v", got)
	}
	h.call(pat, "POST", "/api/work/issues/"+issue.Key+"/comments", CommentInput{Body: "Look @otto"}, 201)
	if got := notices(); len(got) != 1 || got[0].Kind != "mentioned" {
		t.Fatalf("a mention in a muted project: %+v", got)
	}
	h.call(op, "PUT", "/api/work/projects/OPS/mute", map[string]any{"muted": false}, 200)

	// Flow events: created and commented, with no comment text.
	evMu.Lock()
	joined := strings.Join(events, "|")
	evMu.Unlock()
	if !strings.Contains(joined, "work.issue.created "+issue.Key) || !strings.Contains(joined, "work.issue.commented "+issue.Key) {
		t.Fatalf("events: %s", joined)
	}
	if !h.m.CanBrowse(ctxP, pat.id, issue.ID) || h.m.CanBrowse(ctxP, stranger.id, issue.ID) {
		t.Fatal("CanBrowse")
	}
	// Overdue issues fire once.
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET due_date=current_date-2 WHERE id::text=$1`, issue.ID); err != nil {
		t.Fatal(err)
	}
	h.m.SweepDue(context.Background())
	h.m.SweepDue(context.Background())
	evMu.Lock()
	n := strings.Count(strings.Join(events, "|"), "work.issue.sla_breached")
	evMu.Unlock()
	if n != 1 {
		t.Fatalf("%d overdue events", n)
	}

	// Alert intake: one issue per alert key, comments on repeats, resolved.
	in := AlertIntake{Enabled: true, Sources: []string{"alert"}, MinLevel: "warning", TypeID: ty["Task"], ActorID: pat.id}
	h.call(admin, "PUT", "/api/work/projects/OPS/alert-intake", in, 400) // pat may not create
	in.ActorID = op.id
	h.call(op, "PUT", "/api/work/projects/OPS/alert-intake", in, 403)
	h.call(admin, "PUT", "/api/work/projects/OPS/alert-intake", in, 200)
	sig := Signal{Source: "alert", Key: "disk:web-1", Event: "open", Level: "critical", Type: "server_usage", Title: "Disk full on web-1", Body: "<script>x</script> 98%", AlertID: "41", EnvironmentID: "env-1"}
	h.m.Intake(ctxP, sig)
	sig.Event = "escalate"
	h.m.Intake(ctxP, sig)
	h.m.Intake(ctxP, Signal{Source: "alert", Key: "cpu:web-1", Event: "open", Level: "info", Title: "Busy"})
	var opened []string
	rows, _ := h.m.DB.Query(ctxP, `SELECT i.key FROM work_alert_links l JOIN work_issues i ON i.id=l.issue_id`)
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		opened = append(opened, k)
	}
	rows.Close()
	if len(opened) != 1 {
		t.Fatalf("alert intake opened %v", opened)
	}
	alertIssue := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+opened[0], nil, 200))
	if alertIssue.Priority != "highest" || alertIssue.ReporterID != op.id || !strings.Contains(alertIssue.Description, "```") {
		t.Fatalf("alert issue: %+v", alertIssue)
	}
	// The alert's Server is linked as its inventory asset.
	var assets int
	if err := h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_refs WHERE issue_id::text=$1 AND kind='asset' AND ref='asset-9'`, alertIssue.ID).Scan(&assets); err != nil || assets != 1 {
		t.Fatalf("asset linked %d %v", assets, err)
	}
	sig.Event = "resolve"
	h.m.Intake(ctxP, sig)
	var resolved int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_alert_links WHERE resolved_at IS NOT NULL`).Scan(&resolved)
	if resolved != 1 {
		t.Fatal("the link did not resolve")
	}
	var comments int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_comments WHERE issue_id::text=$1`, alertIssue.ID).Scan(&comments)
	if comments != 2 {
		t.Fatalf("%d comments on the alert issue", comments)
	}

	// Security cases: one issue per case, only for cases the acting person
	// may open, with status changes and closing posted back.
	in.Sources = []string{"alert", "case"}
	h.call(admin, "PUT", "/api/work/projects/OPS/alert-intake", in, 200)
	seen, hidden := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	caseSig := func(id, event, status string) Signal {
		return Signal{Source: "case", Key: "case:" + id, Event: event, Level: "critical", Title: "CASE-7 Odd sign-ins", Body: "<b>x</b>", CaseID: id, Status: status, Link: "#Cases?case=7"}
	}
	h.m.Intake(ctxP, caseSig(hidden, "open", "new"))
	h.m.Intake(ctxP, Signal{Source: "case", Key: "case:" + seen, Event: "open", Level: "info", Title: "Low", CaseID: seen})
	var caseIssues int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_alert_links WHERE fingerprint LIKE 'case:%'`).Scan(&caseIssues)
	if caseIssues != 0 {
		t.Fatalf("intake opened %d issues for a hidden or low case", caseIssues)
	}
	// A raised severity with no open issue opens none.
	h.m.Intake(ctxP, Signal{Source: "case", Key: "case:" + seen, Event: "severity", Level: "critical", Title: "Raised", CaseID: seen})
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_alert_links WHERE fingerprint LIKE 'case:%'`).Scan(&caseIssues)
	if caseIssues != 0 {
		t.Fatal("a severity change opened an issue")
	}
	h.m.Intake(ctxP, caseSig(seen, "open", "new"))
	h.m.Intake(ctxP, caseSig(seen, "status", "investigating"))
	h.m.Intake(ctxP, caseSig(seen, "severity", "investigating"))
	h.m.Intake(ctxP, caseSig(seen, "resolve", "closed"))
	var caseIssue string
	var caseResolved bool
	if err := h.m.DB.QueryRow(ctxP, `SELECT issue_id::text,resolved_at IS NOT NULL FROM work_alert_links WHERE fingerprint=$1`, "case:"+seen).Scan(&caseIssue, &caseResolved); err != nil || !caseResolved {
		t.Fatalf("case link %v %v", caseResolved, err)
	}
	var said []string
	crows, _ := h.m.DB.Query(ctxP, `SELECT body FROM work_comments WHERE issue_id::text=$1 ORDER BY created_at`, caseIssue)
	for crows.Next() {
		var b string
		_ = crows.Scan(&b)
		said = append(said, b)
	}
	crows.Close()
	if len(said) != 3 || !strings.Contains(said[0], "now Investigating") || !strings.Contains(said[1], "severity changed (critical)") || !strings.Contains(said[2], "security case was closed") {
		t.Fatalf("case comments %q", said)
	}

	// Webhooks: only administrators; secrets shown once.
	h.call(op, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "x", Kind: "generic", ActorID: op.id}, 403)
	h.call(admin, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "bad", Kind: "outbound", URL: "http://example.com", Events: []string{"created"}}, 400)
	gen := decode[Hook](t, h.call(admin, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "Monitor", Kind: "generic", ActorID: op.id, Enabled: true}, 201))
	gl := decode[Hook](t, h.call(admin, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "GitLab", Kind: "gitlab", ActorID: op.id, Enabled: true}, 201))
	if gen.Endpoint != "/hooks/work/"+gen.ID {
		t.Fatalf("address %q", gen.Endpoint)
	}
	if gen.Secret == "" || gl.Secret == "" {
		t.Fatal("no secret")
	}
	if own := decode[Hook](t, h.call(admin, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "Mine", Kind: "gitlab"}, 201)); own.ActorID != admin.id {
		t.Fatalf("a hook with nobody chosen acts as %q", own.ActorID)
	}
	if list := decode[[]Hook](t, h.call(admin, "GET", "/api/work/projects/OPS/hooks", nil, 200)); len(list) != 3 || list[0].Secret != "" {
		t.Fatalf("hook list: %+v", list)
	}
	pub := http.NewServeMux()
	h.m.RegisterPublic(pub)
	deliver := func(id string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/hooks/work/"+id, strings.NewReader(string(body)))
		r = r.WithContext(tenant.With(r.Context(), tenant.Platform))
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		pub.ServeHTTP(w, r)
		return w
	}
	body, _ := json.Marshal(GenericDelivery{Action: "create", Summary: "From the monitor", TypeID: ty["Task"]})
	if w := deliver(gen.ID, body, map[string]string{"X-WMI-Signature": "sha256=00"}); w.Code != 404 {
		t.Fatalf("bad signature: %d", w.Code)
	}
	if w := deliver(platform.ID(), body, signed(gen.Secret, body)); w.Code != 404 {
		t.Fatalf("unknown hook: %d", w.Code)
	}
	w := deliver(gen.ID, body, signed(gen.Secret, body))
	if w.Code != 201 || !strings.Contains(w.Body.String(), "created OPS-") {
		t.Fatalf("generic delivery: %d %s", w.Code, w.Body.String())
	}
	big := make([]byte, maxHookBody+10)
	if w := deliver(gen.ID, big, nil); w.Code != 413 {
		t.Fatalf("a big delivery: %d", w.Code)
	}
	push, _ := json.Marshal(map[string]any{"object_kind": "push", "ref": "refs/heads/feature/" + issue.Key + "-keys",
		"project": map[string]any{"web_url": "https://gitlab.example.com/ops/app"},
		"commits": []map[string]any{{"id": "abc123def", "message": "Fix " + strings.ToLower(issue.Key) + " and SEC-1", "url": "https://gitlab.example.com/ops/app/-/commit/abc123def"}}})
	if w := deliver(gl.ID, push, map[string]string{"X-Gitlab-Token": "wrong"}); w.Code != 404 {
		t.Fatalf("a wrong GitLab token: %d", w.Code)
	}
	if w := deliver(gl.ID, push, map[string]string{"X-Gitlab-Token": gl.Secret, "X-Gitlab-Event": "Push Hook"}); w.Code != 200 || !strings.Contains(w.Body.String(), "linked 1") {
		t.Fatalf("GitLab push: %d %s", w.Code, w.Body.String())
	}
	var refs int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_refs WHERE issue_id::text=$1 AND kind IN ('branch','commit')`, issue.ID).Scan(&refs)
	if refs != 2 {
		t.Fatalf("%d GitLab links", refs)
	}
	// Turned off, a hook answers like an unknown one.
	h.call(admin, "PUT", "/api/work/projects/OPS/hooks/"+gen.ID, HookInput{Name: "Monitor", ActorID: op.id, Enabled: false}, 200)
	if w := deliver(gen.ID, body, signed(gen.Secret, body)); w.Code != 404 {
		t.Fatalf("a disabled hook: %d", w.Code)
	}

	// Email in: allowed senders only, no automatic mail, threading, quotes.
	h.call(admin, "POST", "/api/work/projects/OPS/email", EmailMessage{From: "ann@example.com", Subject: "x"}, 409)
	h.call(admin, "PUT", "/api/work/projects/OPS/email-in", EmailIn{Enabled: true, TypeID: ty["Task"]}, 400)
	h.call(admin, "PUT", "/api/work/projects/OPS/email-in", EmailIn{Enabled: true, Senders: []string{"@example.com"}, TypeID: ty["Task"]}, 400) // no trusted server
	h.call(admin, "PUT", "/api/work/projects/OPS/email-in", EmailIn{Enabled: true, Senders: []string{"@example.com"}, AuthServIDs: []string{"mx.example.com"}, TypeID: ty["Task"]}, 200)
	mail := func(m EmailMessage) EmailResult {
		if m.Headers == nil {
			m.Headers = map[string]string{}
		}
		m.Headers["Authentication-Results"] = "mx.example.com; dkim=pass header.d=example.com"
		return decode[EmailResult](t, h.call(admin, "POST", "/api/work/projects/OPS/email", m, 200))
	}
	if r := mail(EmailMessage{From: "Eve <eve@evil.example.net>", Subject: "Hi", Text: "x"}); r.Result != "skipped" {
		t.Fatalf("a stranger's mail: %+v", r)
	}
	if r := mail(EmailMessage{From: "ann@example.com", Subject: "Out of office", Text: "x", Headers: map[string]string{"Auto-Submitted": "auto-replied"}}); r.Result != "skipped" {
		t.Fatalf("an auto reply: %+v", r)
	}
	created := mail(EmailMessage{From: "Ann <ann@example.com>", Subject: "Printer broken", Text: "It jams.\n\n-- \nAnn", MessageID: "<m1@example.com>"})
	if created.Result != "created" {
		t.Fatalf("mail: %+v", created)
	}
	reply := mail(EmailMessage{From: "ann@example.com", Subject: "Re: Printer broken", Text: "Still jams.\n\nOn Monday Bob wrote:\n> old", Headers: map[string]string{"In-Reply-To": "<m1@example.com>"}})
	if reply.Result != "commented" || reply.Issue != created.Issue {
		t.Fatalf("reply: %+v", reply)
	}
	var last string
	_ = h.m.DB.QueryRow(ctxP, `SELECT c.body FROM work_comments c JOIN work_issues i ON i.id=c.issue_id WHERE i.key=$1 ORDER BY c.created_at DESC LIMIT 1`, created.Issue).Scan(&last)
	if !strings.HasPrefix(last, "Still jams.") || strings.Contains(last, "old") || !strings.Contains(last, "not verified") {
		t.Fatalf("the reply's comment: %q", last)
	}
	// Ann did not write, report or watch that issue: her mail opens its own.
	if r := mail(EmailMessage{From: "ann@example.com", Subject: "About [" + issue.Key + "]", Text: "News"}); r.Result != "created" || r.Issue == issue.Key {
		t.Fatalf("a key in the subject of someone else's issue: %+v", r)
	}

	// Release notes list resolved issues one may browse, as escaped text.
	v := decode[Version](t, h.call(admin, "POST", "/api/work/projects/OPS/versions", VersionInput{Name: "1.0", ReleaseDate: ptr(time.Now().AddDate(0, 0, 3).Format("2006-01-02"))}, 201))
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues i SET fix_version_ids=ARRAY[$1::uuid], summary='Fix *bold* <b>' , status_id=(SELECT s.id FROM work_statuses s WHERE s.tenant_id=i.tenant_id AND s.category='done' LIMIT 1) WHERE i.id::text=$2`, v.ID, issue.ID); err != nil {
		t.Fatal(err)
	}
	notes := decode[ReleaseNotes](t, h.call(pat, "GET", "/api/work/versions/"+v.ID+"/notes", nil, 200))
	if notes.Issues != 1 || !strings.Contains(notes.Markdown, `\*bold\* \<b\>`) {
		t.Fatalf("notes: %+v", notes)
	}
	h.call(stranger, "GET", "/api/work/versions/"+v.ID+"/notes", nil, 404)
	rel, err := h.m.PlannedReleases(ctxP, time.Now(), time.Now().AddDate(0, 0, 7))
	if err != nil || len(rel) != 1 || rel[0].Name != "1.0" {
		t.Fatalf("planned releases: %+v %v", rel, err)
	}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func ptr[T any](v T) *T { return &v }

// signed are the headers of a fresh signed generic delivery.
func signed(secret string, body []byte) map[string]string {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	return map[string]string{"X-WMI-Signature": sign(secret, ts, body), "X-WMI-Timestamp": ts, "X-WMI-Delivery": platform.ID()}
}
