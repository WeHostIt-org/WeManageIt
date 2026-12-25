package work

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestDevelopment: simulated GitLab and GitHub events link issues, move them
// by the project's rules as the webhook's person, and make the delivery
// report.
func TestDevelopment(t *testing.T) {
	h := newHarness(t)
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	h.m.Vault = vault
	admin := h.person("ada", "admin", "")
	worker := h.person("wes", "operator", "")
	reader := h.person("rita", "viewer", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "software"}, 201))
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}},
		{PrincipalKind: "user", PrincipalID: worker.id, Permissions: []string{"browse", "create", "edit", "transition", "comment"}}}}, 200)
	typeID := ""
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == "Task" {
			typeID = x.ID
		}
	}
	add := func(summary string) Issue {
		t.Helper()
		return decode[Issue](t, h.call(worker, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": typeID, "summary": summary}, 201))
	}
	a, b := add("First"), add("Second")
	// The statuses this project's workflow leads to from the first one.
	var doing, done string
	for _, tr := range decode[Transitions](t, h.call(worker, "GET", "/api/work/issues/"+a.Key+"/transitions", nil, 200)).Transitions {
		if tr.ToCategory == "in_progress" && doing == "" {
			doing = tr.ToID
		}
	}
	if doing == "" {
		t.Fatal("no transition to work in progress")
	}
	h.call(worker, "POST", "/api/work/issues/"+b.Key+"/transition", TransitionInput{StatusID: doing}, 200)
	for _, tr := range decode[Transitions](t, h.call(worker, "GET", "/api/work/issues/"+b.Key+"/transitions", nil, 200)).Transitions {
		if tr.ToCategory == "done" && !tr.Approval && len(tr.Missing) == 0 {
			done = tr.ToID
		}
	}

	path := "/api/work/projects/ONE/dev-rules"
	set := []DevRule{{Event: "branch_created", StatusID: doing, Environment: "ignored"}, {Event: "deployment_succeeded", StatusID: done, Environment: "production"}}
	h.call(worker, "PUT", path, set, 403)
	h.call(reader, "GET", path, nil, 403)
	h.call(stranger, "GET", path, nil, 404)
	h.call(other, "PUT", path, set, 404)
	h.call(admin, "PUT", path, []DevRule{{Event: "weather", StatusID: doing}}, 400)
	h.call(admin, "PUT", path, []DevRule{{Event: "branch_created", StatusID: platform.ID()}}, 400)
	if got := decode[[]DevRule](t, h.call(admin, "PUT", path, set, 200)); len(got) != 2 || got[0].Environment != "" || got[1].Environment != "production" {
		t.Fatalf("rules %+v", got)
	}

	gl := decode[Hook](t, h.call(admin, "POST", "/api/work/projects/ONE/hooks", HookInput{Name: "gl", Kind: "gitlab", ActorID: worker.id, Enabled: true}, 201))
	gh := decode[Hook](t, h.call(admin, "POST", "/api/work/projects/ONE/hooks", HookInput{Name: "gh", Kind: "github", ActorID: worker.id, Enabled: true}, 201))
	pub := http.NewServeMux()
	h.m.RegisterPublic(pub)
	deliver := func(id string, body any, headers map[string]string, want int, says string) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/api/work/hooks/"+id, strings.NewReader(string(data)))
		r = r.WithContext(tenant.With(r.Context(), tenant.Platform))
		if id == gh.ID && headers["X-Hub-Signature-256"] == "" {
			mac := hmac.New(sha256.New, []byte(gh.Secret))
			mac.Write(data)
			r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		pub.ServeHTTP(w, r)
		if w.Code != want || !strings.Contains(w.Body.String(), says) {
			t.Fatalf("delivery: %d %s", w.Code, w.Body.String())
		}
	}
	status := func(key string) string {
		t.Helper()
		return decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+key, nil, 200)).StatusID
	}

	// A new branch moves its issue; a push to an old one does not move.
	repo := map[string]any{"html_url": "https://git.example.com/ops/app"}
	push := map[string]any{"ref": "refs/heads/" + a.Key + "-first", "before": noCommit, "repository": repo,
		"commits": []map[string]any{{"id": "c0ffee00", "message": "Start " + a.Key, "url": "https://git.example.com/ops/app/commit/c0ffee00"}}}
	event := func(name, id string) map[string]string {
		return map[string]string{"X-GitHub-Event": name, "X-GitHub-Delivery": id}
	}
	deliver(gh.ID, push, map[string]string{"X-GitHub-Event": "push", "X-GitHub-Delivery": "0", "X-Hub-Signature-256": "sha256=00"}, 404, "")
	deliver(gh.ID, push, event("push", "1"), 200, "linked 1 issues, moved 1")
	deliver(gh.ID, push, event("push", "1"), 409, "")
	if status(a.Key) != doing {
		t.Fatal("the new branch did not move the issue")
	}
	deliver(gh.ID, map[string]any{"zen": "x"}, event("ping", "2"), 200, "linked 0")
	pull := map[string]any{"action": "closed", "pull_request": map[string]any{"number": 7, "title": a.Key + " first", "merged": true, "html_url": "https://git.example.com/ops/app/pull/7", "head": map[string]any{"ref": "x"}}}
	deliver(gh.ID, pull, event("pull_request", "3"), 200, "linked 1")
	if status(a.Key) != doing {
		t.Fatal("an event without a rule moved the issue")
	}

	// Deployments: another environment does not move; one that names no
	// issue finds them through its commit; a failure is counted.
	deploy := func(id int, state, env string) map[string]any {
		return map[string]any{"deployment": map[string]any{"id": id, "ref": "main", "sha": "c0ffee00", "environment": env}, "deployment_status": map[string]any{"state": state}}
	}
	deliver(gh.ID, deploy(1, "success", "staging"), event("deployment_status", "4"), 200, "linked 1")
	deliver(gh.ID, deploy(2, "failure", "production"), event("deployment_status", "5"), 200, "linked 1")
	if status(a.Key) != doing {
		t.Fatal("a deployment moved the issue too early")
	}
	if done != "" {
		deliver(gh.ID, deploy(3, "success", "production"), event("deployment_status", "6"), 200, "moved 1")
		if status(a.Key) != done {
			t.Fatal("the deployment did not finish the issue")
		}
		// A finished issue stays finished.
		push["ref"] = "refs/heads/" + a.Key + "-again"
		deliver(gh.ID, push, event("push", "7"), 200, "linked 1 issues")
		if status(a.Key) != done {
			t.Fatal("a finished issue moved")
		}
	}
	token := map[string]string{"X-Gitlab-Token": gl.Secret}
	deliver(gl.ID, map[string]any{"object_kind": "deployment", "deployment_id": 9, "status": "success", "environment": "Production", "ref": "main", "commit_title": "Ship " + b.Key,
		"commit_url": "https://gitlab.example.com/ops/app/-/commit/c0ffee00", "deployable_url": "https://gitlab.example.com/ops/app/-/jobs/1"}, token, 200, "linked 1")
	if done != "" && status(b.Key) != done {
		t.Fatal("the environment's letter case decided")
	}

	report := decode[DeliveryReport](t, h.call(reader, "GET", "/api/work/projects/ONE/delivery?days=30", nil, 200))
	want := 3
	if done != "" {
		want = 4
	}
	if report.Deployments != want || report.Failed != 1 || report.LeadHours == nil || len(report.Environments) != 3 || len(report.Weeks) < 5 {
		t.Fatalf("report %+v", report)
	}
	if done != "" && report.RestoreHours == nil {
		t.Fatal("no time to restore")
	}
	if r := decode[DeliveryReport](t, h.call(reader, "GET", "/api/work/projects/ONE/delivery?environment=staging", nil, 200)); r.Deployments != 1 || r.Failed != 0 {
		t.Fatalf("staging %+v", r)
	}
	h.call(stranger, "GET", "/api/work/projects/ONE/delivery", nil, 404)
	h.call(other, "GET", "/api/work/projects/ONE/delivery", nil, 404)
}

// TestTime: changing work logs, the working day and the time report, which
// leaves out what the reader may not see.
func TestTime(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	worker := h.person("wes", "operator", "")
	reader := h.person("rita", "viewer", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	typeID := ""
	issues := map[string]Issue{}
	for _, key := range []string{"ONE", "TWO"} {
		p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: key, Name: key, Template: "software"}, 201))
		if typeID == "" {
			for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
				if x.Name == "Task" {
					typeID = x.ID
				}
			}
		}
		issues[key] = decode[Issue](t, h.call(admin, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": typeID, "summary": "=Work on " + key, "originalEstimate": 60}, 201))
	}
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}},
		{PrincipalKind: "user", PrincipalID: worker.id, Permissions: []string{"browse", "edit"}}}}, 200)

	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	log := decode[Worklog](t, h.call(worker, "POST", "/api/work/issues/"+issues["ONE"].Key+"/worklogs", WorklogInput{Minutes: 30, StartedAt: &day}, 201))
	h.call(admin, "POST", "/api/work/issues/"+issues["TWO"].Key+"/worklogs", WorklogInput{Minutes: 45, StartedAt: &day}, 201)

	path := "/api/work/worklogs/" + log.ID
	h.call(reader, "PUT", path, WorklogInput{Minutes: 5}, 403)
	h.call(stranger, "PUT", path, WorklogInput{Minutes: 5}, 404)
	h.call(other, "PUT", path, WorklogInput{Minutes: 5}, 404)
	h.call(worker, "PUT", path, WorklogInput{Minutes: 0}, 400)
	next := day.AddDate(0, 0, 1)
	if got := decode[Worklog](t, h.call(worker, "PUT", path, WorklogInput{Minutes: 90, StartedAt: &next, Note: "Longer"}, 200)); got.Minutes != 90 || got.Note != "Longer" {
		t.Fatalf("changed log %+v", got)
	}
	if is := decode[Issue](t, h.call(worker, "GET", "/api/work/issues/"+issues["ONE"].Key, nil, 200)); is.TimeSpent != 90 {
		t.Fatalf("logged %d minutes", is.TimeSpent)
	}
	h.call(admin, "PUT", path, WorklogInput{Minutes: 80}, 200)

	report := func(who person, query string) TimeReport {
		t.Helper()
		return decode[TimeReport](t, h.call(who, "GET", "/api/work/time?from=2026-12-01&to=2026-12-31"+query, nil, 200))
	}
	if r := report(admin, ""); r.Minutes != 125 || len(r.People) != 2 || r.People[0].Name != "wes" || r.People[0].Days["2026-12-02"] != 80 || len(r.Projects) != 2 || *r.Issues[0].Estimate != 60 || r.Issues[0].Spent != 80 {
		t.Fatalf("the administrator's report %+v", r)
	}
	if r := report(admin, "&project=TWO"); r.Minutes != 45 {
		t.Fatalf("one project %+v", r)
	}
	if r := report(admin, "&person=me"); r.Minutes != 45 {
		t.Fatalf("one person %+v", r)
	}
	if r := report(reader, ""); r.Minutes != 80 || len(r.Projects) != 1 {
		t.Fatalf("the reader's report %+v", r)
	}
	if report(stranger, "").Minutes != 0 || report(other, "").Minutes != 0 {
		t.Fatal("an outsider sees logged time")
	}
	h.call(reader, "GET", "/api/work/time?project=TWO", nil, 404)
	h.call(reader, "GET", "/api/work/time?from=2026-12-01&to=2025-12-01", nil, 400)
	if out := string(h.call(admin, "GET", "/api/work/time?from=2026-12-01&to=2026-12-31&format=csv", nil, 200)); !strings.Contains(out, "2026-12-02,wes,ONE") || !strings.Contains(out, "'=Work") {
		t.Fatalf("csv %s", out)
	}

	// The working day.
	s := decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	if s.HoursPerDay != 8 || s.DaysPerWeek != 5 {
		t.Fatalf("a working day of %d hours", s.HoursPerDay)
	}
	in := SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel, Version: s.Version, HoursPerDay: 25}
	h.call(admin, "PUT", "/api/work/settings", in, 400)
	in.HoursPerDay = 6
	h.call(admin, "PUT", "/api/work/settings", in, 200)
	if p := decode[WorkPreferences](t, h.call(reader, "GET", "/api/work/preferences", nil, 200)); p.Workday != (Workday{Hours: 6, Days: 5}) {
		t.Fatalf("workday %+v", p.Workday)
	}
	if p := decode[WorkPreferences](t, h.call(other, "GET", "/api/work/preferences", nil, 200)); p.Workday.Hours != 8 {
		t.Fatal("the working day reached another tenant")
	}
}
