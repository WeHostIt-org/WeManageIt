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

// TestWK5Review covers the WK5 security review: each numbered part is one
// finding, so a regression names the finding it reopens.
func TestWK5Review(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	lead := h.person("lena", "operator", "")
	op := h.person("otto", "operator", "")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	h.m.Vault = vault
	readable := map[string]bool{}
	var readMu sync.Mutex
	h.m.CanReadAlert = func(_ context.Context, userID string, a AlertRef) bool {
		readMu.Lock()
		defer readMu.Unlock()
		return readable[userID+":"+a.ID]
	}
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software", LeadID: lead.id}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "comment"}},
	}}, 200)
	count := func(sql string, args ...any) int {
		var n int
		if err := h.m.DB.QueryRow(ctxP, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// 1. Intake: instance administrators only; only alerts the acting
	// person may read; only projects of the tenant the alert came from.
	in := AlertIntake{Enabled: true, Sources: []string{"alert", "recovery"}, MinLevel: "info", TypeID: ty["Task"], ActorID: lead.id}
	h.call(lead, "PUT", "/api/work/projects/OPS/alert-intake", in, 403)
	h.call(admin, "PUT", "/api/work/projects/OPS/alert-intake", in, 200)
	alert := func(id, key, event string) Signal {
		return Signal{Source: "alert", Key: "alert:" + key, Event: event, Level: "critical", Type: "server_usage", Title: "Disk " + key, AlertID: id}
	}
	h.m.Intake(ctxP, alert("1", "secret-server", "open"))
	if n := count(`SELECT count(*) FROM work_alert_links`); n != 0 {
		t.Fatalf("an alert the acting person may not read opened %d issues", n)
	}
	readable[lead.id+":2"] = true
	h.m.Intake(tenant.With(context.Background(), 2), alert("2", "web-2", "open"))
	if n := count(`SELECT count(*) FROM work_alert_links`); n != 0 {
		t.Fatal("an alert raised in another tenant reached this tenant's project")
	}
	// A recovery run is taken only if the person may read it.
	h.m.Intake(ctxP, Signal{Source: "recovery", Key: "recovery:" + platform.ID(), Event: "open", Level: "critical", Title: "Run", RunID: platform.ID()})
	if n := count(`SELECT count(*) FROM work_alert_links`); n != 0 {
		t.Fatal("a recovery run nobody may read opened an issue")
	}

	// 7. Two Cores at once open one issue; a trashed issue lets a new one
	// open; past the cap a minute, the person gets one note.
	var pid string
	_ = h.m.DB.QueryRow(ctxP, `SELECT id::text FROM work_projects WHERE key='OPS'`).Scan(&pid)
	cfg := h.m.intakeOf(ctxP, h.m.DB, pid)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Several Cores at once: no shared intake lock.
			_ = h.m.intakeOne(ctxP, pid, cfg, alert("2", "web-2", "open"))
		}()
	}
	wg.Wait()
	if n := count(`SELECT count(*) FROM work_issues WHERE summary LIKE 'Alert: Disk web-2%'`); n != 1 {
		t.Fatalf("one alert opened %d issues", n)
	}
	var first string
	_ = h.m.DB.QueryRow(ctxP, `SELECT i.key FROM work_alert_links l JOIN work_issues i ON i.id=l.issue_id WHERE l.fingerprint='alert:web-2'`).Scan(&first)
	// 2. The intake's changes name it in audit and history.
	if n := count(`SELECT count(*) FROM audit WHERE action='work.issue.create' AND resource=$1 AND actor LIKE '%via work.intake:%'`, first); n != 1 {
		t.Fatal("the intake's issue is not marked as automation in audit")
	}
	if n := count(`SELECT count(*) FROM work_issues WHERE key=$1 AND reporter_name LIKE '%via work.intake:%'`, first); n != 1 {
		t.Fatal("the intake's issue is not marked as automation in history")
	}
	h.call(lead, "DELETE", "/api/work/issues/"+first, nil, 200)
	h.m.Intake(ctxP, alert("2", "web-2", "escalate"))
	if n := count(`SELECT count(*) FROM work_issues WHERE summary LIKE 'Alert: Disk web-2%' AND deleted_at IS NULL`); n != 1 {
		t.Fatal("a trashed issue kept a new one from opening")
	}
	h.mu.Lock()
	h.notice = nil
	h.mu.Unlock()
	// The cap counts by the clock's minute: do not let one turn mid-burst.
	if left := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); left < 15*time.Second {
		time.Sleep(left + time.Second)
	}
	for i := range intakePerMinute + 3 {
		id := strconv.Itoa(100 + i)
		readable[lead.id+":"+id] = true
		h.m.Intake(ctxP, alert(id, "burst-"+id, "open"))
	}
	if n := count(`SELECT count(*) FROM work_issues WHERE summary LIKE 'Alert: Disk burst-%'`); n > intakePerMinute {
		t.Fatalf("the cap let %d issues open in a minute", n)
	}
	h.mu.Lock()
	notes := 0
	for _, n := range h.notice {
		if n.Kind == "intake" {
			notes++
		}
	}
	h.mu.Unlock()
	if notes != 1 {
		t.Fatalf("%d cap notes, want one", notes)
	}

	// 2. Act As is the caller unless an instance administrator chooses.
	h.call(lead, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "x", Kind: "generic", ActorID: op.id}, 403)
	gen := decode[Hook](t, h.call(lead, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "Lead's", Kind: "generic", Enabled: true}, 201))
	if gen.ActorID != lead.id {
		t.Fatal("a hook did not default to its creator")
	}
	// 8. GitLab hooks need a person who may edit issues.
	h.call(admin, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "gl", Kind: "gitlab", ActorID: op.id}, 400)
	gl := decode[Hook](t, h.call(admin, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "gl", Kind: "gitlab", ActorID: lead.id, Enabled: true}, 201))

	pub := http.NewServeMux()
	h.m.RegisterPublic(pub)
	deliver := func(ctx context.Context, id string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/work/hooks/"+id, strings.NewReader(string(body)))
		r = r.WithContext(ctx)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		pub.ServeHTTP(w, r)
		return w
	}
	body, _ := json.Marshal(GenericDelivery{Action: "create", Summary: "From the monitor", TypeID: ty["Task"]})

	// 4. Old deliveries and replays are refused.
	old := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	if w := deliver(ctxP, gen.ID, body, map[string]string{"X-WMI-Signature": sign(gen.Secret, old, body), "X-WMI-Timestamp": old}); w.Code != 404 {
		t.Fatalf("an old delivery: %d", w.Code)
	}
	if w := deliver(ctxP, gen.ID, body, map[string]string{"X-WMI-Signature": sign(gen.Secret, "", body)}); w.Code != 404 {
		t.Fatalf("an unsigned timestamp: %d", w.Code)
	}
	headers := signed(gen.Secret, body)
	// 6. The tenant comes from the hook's row, not the address.
	if w := deliver(tenant.With(context.Background(), 2), gen.ID, body, headers); w.Code != 201 {
		t.Fatalf("a delivery from another tenant's address: %d %s", w.Code, w.Body.String())
	}
	if w := deliver(ctxP, gen.ID, body, headers); w.Code != 409 {
		t.Fatalf("a replayed delivery: %d", w.Code)
	}
	if n := count(`SELECT count(*) FROM audit WHERE action='work.issue.create' AND actor LIKE '%via work.hook:` + gen.ID + `'`); n != 1 {
		t.Fatal("the hook's issue is not marked as automation in audit")
	}
	// 6. A secret sealed before secrets were bound still opens, and is
	// sealed again bound to its hook.
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_hooks SET secret=$2 WHERE id::text=$1`, gen.ID, vault.Seal(gen.Secret)); err != nil {
		t.Fatal(err)
	}
	if w := deliver(ctxP, gen.ID, body, signed(gen.Secret, body)); w.Code != 201 {
		t.Fatalf("a legacy sealed secret: %d", w.Code)
	}
	var sealed string
	_ = h.m.DB.QueryRow(ctxP, `SELECT secret FROM work_hooks WHERE id::text=$1`, gen.ID).Scan(&sealed)
	if _, legacy, err := vault.OpenFor(hookSealPurpose, gen.ID, sealed); err != nil || legacy {
		t.Fatal("the secret was not sealed again bound to its hook")
	}

	// 8. A GitLab delivery links at most 20 issues.
	var keys []string
	for range 25 {
		x := decode[Issue](t, h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: "k"}, 201))
		keys = append(keys, x.Key)
	}
	push, _ := json.Marshal(map[string]any{"object_kind": "push", "ref": "refs/heads/main", "project": map[string]any{"web_url": "https://gitlab.example.com/a"},
		"commits": []map[string]any{{"id": "c1", "message": strings.Join(keys, " ")}, {"id": "c2", "message": strings.Join(keys[10:], " ")}}})
	w := deliver(ctxP, gl.ID, push, map[string]string{"X-Gitlab-Token": gl.Secret, "X-Gitlab-Event-UUID": platform.ID()})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "linked 20") {
		t.Fatalf("a GitLab delivery naming 25 issues: %d %s", w.Code, w.Body.String())
	}

	// 9. Outbound deliveries wait in the queue and retry with back-off.
	out := decode[Hook](t, h.call(lead, "POST", "/api/work/projects/OPS/hooks", HookInput{Name: "out", Kind: "outbound", URL: "https://127.0.0.1:1/hook", Events: []string{"created"}, Enabled: true}, 201))
	h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: "posted"}, 201)
	if n := count(`SELECT count(*) FROM work_actions WHERE kind='hook' AND state='queued'`); n != 1 {
		t.Fatalf("%d queued outbound deliveries", n)
	}
	h.m.RunActions(ctxP)
	var state string
	var attempts int
	var next time.Time
	_ = h.m.DB.QueryRow(ctxP, `SELECT state,attempts,next_at FROM work_actions WHERE kind='hook'`).Scan(&state, &attempts, &next)
	if state != "queued" || attempts != 1 || !next.After(time.Now()) {
		t.Fatalf("a failed delivery: %s, %d attempts, next %v", state, attempts, next)
	}
	_ = out

	// 3. Email in: trusted Authentication-Results only; administrators
	// hand mail in; replies join only their own thread; a project limit.
	h.call(op, "POST", "/api/work/projects/OPS/email", EmailMessage{From: "ann@example.com"}, 403)
	h.call(lead, "PUT", "/api/work/projects/OPS/email-in", EmailIn{Enabled: true, Senders: []string{"@example.com"}, AllowUnauthenticated: true, TypeID: ty["Task"]}, 403)
	h.call(lead, "PUT", "/api/work/projects/OPS/email-in", EmailIn{Enabled: true, Senders: []string{"@example.com"}, AuthServIDs: []string{"mx.example.com"}, TypeID: ty["Task"]}, 200)
	mail := func(from, subject, auth string, extra map[string]string) EmailResult {
		hd := map[string]string{"Authentication-Results": auth}
		for k, v := range extra {
			hd[k] = v
		}
		return decode[EmailResult](t, h.call(lead, "POST", "/api/work/projects/OPS/email", EmailMessage{From: from, Subject: subject, Text: "Hello", MessageID: "<" + platform.ID() + "@example.com>", Headers: hd}, 200))
	}
	if r := mail("ann@example.com", "Forged", "evil.example.net; dkim=pass header.d=example.com", nil); r.Result != "skipped" {
		t.Fatalf("an untrusted Authentication-Results: %+v", r)
	}
	if r := mail("ann@example.com", "Unsigned", "mx.example.com; dkim=fail header.d=example.com", nil); r.Result != "skipped" {
		t.Fatalf("failed DKIM: %+v", r)
	}
	if r := mail("ann@example.com", "Signed by another", "mx.example.com; dkim=pass header.d=other.example.org", nil); r.Result != "skipped" {
		t.Fatalf("an unaligned DKIM pass: %+v", r)
	}
	ok := "mx.example.com; dkim=fail; dmarc=pass header.from=example.com"
	ann := mail("ann@example.com", "Printer", ok, map[string]string{})
	if ann.Result != "created" {
		t.Fatalf("a DMARC pass: %+v", ann)
	}
	if r := mail("bob@example.com", "Re: ["+ann.Issue+"]", ok, nil); r.Result != "created" || r.Issue == ann.Issue {
		t.Fatalf("someone else's reply joined the thread: %+v", r)
	}
	if r := mail("ann@example.com", "Re: ["+ann.Issue+"]", ok, nil); r.Result != "commented" || r.Issue != ann.Issue {
		t.Fatalf("the sender's own reply: %+v", r)
	}
	// Enough that one of two calendar minutes passes the limit when the loop
	// runs over the end of one.
	limited := false
	for i := range 2*projectEmailsPerMinute + 2 {
		hd := map[string]string{"Authentication-Results": ok}
		rec := h.resp(lead, "POST", "/api/work/projects/OPS/email", EmailMessage{From: "u" + strconv.Itoa(i) + "@example.com", Subject: "x", Text: "x", Headers: hd})
		if rec.Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("no limit a minute per project")
	}

	// 5. Sprint events name the project for the browse check.
	var kinds []string
	h.m.Event = func(_ context.Context, typ, kind, id string, _ map[string]any) {
		if strings.HasPrefix(typ, "work.sprint.") {
			kinds = append(kinds, kind+":"+id)
		}
	}
	var projectID, boardID string
	_ = h.m.DB.QueryRow(ctxP, `SELECT id::text FROM work_projects WHERE key='OPS'`).Scan(&projectID)
	_ = h.m.DB.QueryRow(ctxP, `SELECT id::text FROM work_boards WHERE project_id::text=$1 LIMIT 1`, projectID).Scan(&boardID)
	sprintID := platform.ID()
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_sprints(id,board_id,name) VALUES($1,$2,'Sprint 1')`, sprintID, boardID); err == nil {
		h.m.emitSprint(ctxP, sprintID, "started")
		if len(kinds) != 1 || kinds[0] != "work_project:"+projectID {
			t.Fatalf("sprint event: %v", kinds)
		}
	} else {
		h.m.emitSprint(ctxP, platform.ID(), "started")
	}
	if !h.m.CanBrowseProject(ctxP, op.id, projectID) || h.m.CanBrowseProject(ctxP, h.person("sam", "operator", "").id, projectID) {
		t.Fatal("CanBrowseProject")
	}
}

// TestAuthPassed covers which Authentication-Results are trusted.
func TestAuthPassed(t *testing.T) {
	trusted := []string{"mx.example.com"}
	for _, c := range []struct {
		header, from string
		want         bool
	}{
		{"mx.example.com; dkim=pass header.d=example.com", "a@example.com", true},
		{"mx.example.com 1; dkim=pass header.i=@example.com", "a@example.com", true},
		{"mx.example.com; dkim=pass header.d=example.com", "a@mail.example.com", true},
		{"mx.example.com; dkim=pass header.d=mail.example.com", "a@example.com", false},
		{"mx.example.com; dmarc=pass header.from=example.com", "a@example.com", true},
		{"other.example.net; dkim=pass header.d=example.com", "a@example.com", false},
		{"other.example.net; dkim=pass header.d=example.com\nmx.example.com; dkim=fail header.d=example.com", "a@example.com", false},
		{"mx.example.com; dkim=fail header.d=example.com\nmx.example.com; dmarc=pass header.from=example.com", "a@example.com", true},
		{"", "a@example.com", false},
	} {
		if got := authPassed(map[string]string{"Authentication-Results": c.header}, c.from, trusted); got != c.want {
			t.Errorf("%q from %s: %v, want %v", c.header, c.from, got, c.want)
		}
	}
}
