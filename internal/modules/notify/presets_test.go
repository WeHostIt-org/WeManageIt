package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// recorded reads testdata/<preset>.json: payloads in the sender's
// documented shapes, by name.
func recorded(t *testing.T, preset string) map[string]json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + preset + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

type mappedWant struct {
	drop                        bool
	typ, title, body, link, sev string
	subject, dedup              string
	resolve                     bool
	fields                      map[string]string
}

func checkPreset(t *testing.T, key string, cases map[string]mappedWant) {
	t.Helper()
	p, ok := presetByKey(key)
	if !ok {
		t.Fatalf("no preset %s", key)
	}
	c, err := p.Mapping.compile()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Verification.normalize(); err != nil {
		t.Fatal(err)
	}
	types := map[string]bool{}
	for _, et := range p.EventTypes {
		if !eventTypeKey.MatchString(et.Key) || severityOf(et.DefaultSeverity) != et.DefaultSeverity || et.Label == "" || et.Description == "" {
			t.Errorf("%s: event type %+v", key, et)
		}
		types[et.Key] = true
	}
	payloads := recorded(t, key)
	for name, want := range cases {
		raw, ok := payloads[name]
		if !ok {
			t.Fatalf("%s: no recorded payload %s", key, name)
		}
		e, dropped, err := c.run(templateData(parseBody("application/json", raw), map[string]any{}, map[string]any{}, key, key))
		if err != nil {
			t.Errorf("%s/%s: %v", key, name, err)
			continue
		}
		if dropped != want.drop {
			t.Errorf("%s/%s: dropped %v, want %v", key, name, dropped, want.drop)
			continue
		}
		if dropped {
			continue
		}
		subject := e.Subject.Kind + ":" + e.Subject.ID
		got := mappedWant{typ: e.Type, title: e.Title, body: e.Body, link: e.Link, sev: e.Severity, subject: subject, dedup: e.DedupKey, resolve: e.Resolve}
		exp := want
		exp.fields = nil
		if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", exp) {
			t.Errorf("%s/%s:\n got %+v\nwant %+v", key, name, got, exp)
		}
		for k, v := range want.fields {
			if e.Fields[k] != v {
				t.Errorf("%s/%s: field %s = %q, want %q", key, name, k, e.Fields[k], v)
			}
		}
		if !types[e.Type] && key != "authentik" {
			t.Errorf("%s/%s: type %s is not among the preset's event types", key, name, e.Type)
		}
	}
	for name := range payloads {
		if _, ok := cases[name]; !ok {
			t.Errorf("%s: recorded payload %s has no case", key, name)
		}
	}
}

func TestGitLabPreset(t *testing.T) {
	gl := "https://gitlab.example.com/"
	checkPreset(t, "gitlab", map[string]mappedWant{
		"push": {typ: "gitlab.push", title: "John Smith pushed 2 commits to main in mike/diaspora",
			link: gl + "mike/diaspora/-/commits/main", subject: "project:mike/diaspora",
			fields: map[string]string{"project": "mike/diaspora", "ref": "main", "user": "John Smith"}},
		"branch-deleted": {drop: true},
		"merge-request-merged": {typ: "gitlab.merge_request.merged", title: "Merge request !1 merged: MS-Viewport", body: "ms-viewport → main",
			link: gl + "gitlabhq/gitlab-test/-/merge_requests/1", subject: "project:gitlabhq/gitlab-test",
			fields: map[string]string{"status": "merge", "user": "Administrator", "ref": "ms-viewport"}},
		"merge-request-updated": {drop: true},
		"pipeline-failed": {typ: "gitlab.pipeline.failed", title: "Pipeline failed on main in gitlab-org/gitlab-test", body: "test",
			link: gl + "gitlab-org/gitlab-test/-/pipelines/31", subject: "project:gitlab-org/gitlab-test",
			dedup: "gitlab:pipeline:gitlab-org/gitlab-test:main", fields: map[string]string{"status": "failed", "ref": "main"}},
		"pipeline-success": {typ: "gitlab.pipeline.succeeded", title: "Pipeline succeeded on main in gitlab-org/gitlab-test", body: "fix the test",
			link: gl + "gitlab-org/gitlab-test/-/pipelines/1032", subject: "project:gitlab-org/gitlab-test",
			dedup: "gitlab:pipeline:gitlab-org/gitlab-test:main", resolve: true},
		"pipeline-running": {drop: true},
		"deployment-failed": {typ: "gitlab.deployment.failed", title: "Deployment to staging failed in gitlab-org/gitlab-test", body: "Add new file",
			link: gl + "gitlab-org/gitlab-test/-/jobs/796", subject: "project:gitlab-org/gitlab-test",
			dedup: "gitlab:deploy:gitlab-org/gitlab-test:staging", fields: map[string]string{"ref": "1.0.0", "status": "failed"}},
		"issue-opened": {typ: "gitlab.issue.opened", title: "Issue #23 opened: New API: create/update/delete file",
			body: "Create new API for manipulations with repository", link: gl + "gitlabhq/gitlab-test/-/issues/23", subject: "project:gitlabhq/gitlab-test"},
		"note-merge-request": {typ: "gitlab.note", title: "Administrator commented on merge request !1: Tempora et eos debitis quae laborum et.",
			body: "This MR needs work.", link: gl + "gitlabhq/gitlab-test/-/merge_requests/1#note_1244", subject: "project:gitlabhq/gitlab-test"},
		"release": {typ: "gitlab.release", title: "Release v1.1 published in gitlab-org/release-webhook-example", body: "v1.1 has been released",
			link: "https://example.com/gitlab-org/release-webhook-example/-/releases/v1.1", subject: "project:gitlab-org/release-webhook-example",
			fields: map[string]string{"ref": "v1.1"}},
		"member-added": {typ: "gitlab.member", title: "Test User added to webhook-test", body: "Access: Guest", subject: "group:webhook-test"},
		"job":          {drop: true},
	})
}

func TestAuthentikPreset(t *testing.T) {
	checkPreset(t, "authentik", map[string]mappedWant{
		"login-failed": {typ: "authentik.login.failed", title: "Failed sign-in for akadmin", body: "Notification from event 'login_failed'",
			sev: "warning", subject: "user:AnonymousUser",
			fields: map[string]string{"action": "login_failed", "client_ip": "203.0.113.9", "username": "akadmin", "stage": "", "password": ""}},
		"model-created": {typ: "authentik.model.created", title: "group New Group created by akadmin", body: "Notification from event 'model_created'",
			sev: "info", subject: "user:akadmin", fields: map[string]string{"user": "akadmin"}},
		"update-available": {typ: "authentik.update.available", title: "Authentik 2025.10.1 is available", body: "New version 2025.10.1 available!",
			sev: "critical", subject: ":", fields: map[string]string{"new_version": "2025.10.1"}},
		"secret-view": {typ: "authentik.secret_view", title: "Authentik: secret view by akadmin", body: "Notification from event 'secret_view'",
			sev: "info", subject: "user:akadmin"},
		"default-body": {typ: "authentik.notification", title: "Test Notification from transport WeManageIt",
			body: "Test Notification from transport WeManageIt", sev: "info", subject: ":"},
	})
}

// TestPresetSource creates a GitLab source: its event types join the
// catalog, the token proves requests, a repeated delivery is answered
// once, and a passing pipeline resolves the failed one.
func TestPresetSource(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	var created SourceSecret
	h.api("POST", "/api/notify/sources", SourceInput{Name: "GitLab", Preset: "gitlab"}, 201, &created)
	if created.Source.Verification.Method != "token" || created.Source.Verification.Header != "X-Gitlab-Token" || created.Source.Verification.DeliveryHeader != "X-Gitlab-Event-UUID" {
		t.Fatalf("verification %+v", created.Source.Verification)
	}
	var n int
	if err := h.nm.DB.QueryRow(ctx, `SELECT count(*) FROM notify_event_types WHERE origin='source' AND confirmed AND source_id=$1 AND key LIKE 'gitlab.%'`, created.Source.ID).Scan(&n); err != nil || n != 15 {
		t.Fatalf("event types %d %v", n, err)
	}
	var sev string
	if err := h.nm.DB.QueryRow(ctx, `SELECT default_severity FROM notify_event_types WHERE key='gitlab.pipeline.failed'`).Scan(&sev); err != nil || sev != "warning" {
		t.Fatalf("severity %q %v", sev, err)
	}
	// A second GitLab source leaves the types with the first.
	var second SourceSecret
	h.api("POST", "/api/notify/sources", SourceInput{Name: "GitLab Group", Preset: "gitlab"}, 201, &second)
	if err := h.nm.DB.QueryRow(ctx, `SELECT count(*) FROM notify_event_types WHERE source_id=$1`, second.Source.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("second source took %d types %v", n, err)
	}

	payloads := recorded(t, "gitlab")
	path := "/hooks/notify/" + created.Source.Slug
	send := func(name, token, uuid string) HookResult {
		t.Helper()
		w := h.post(path, payloads[name], map[string]string{"X-Gitlab-Token": token, "X-Gitlab-Event-UUID": uuid, "X-Gitlab-Event": "Pipeline Hook"})
		var res HookResult
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		if w.Code >= 300 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		return res
	}
	if w := h.post(path, payloads["pipeline-failed"], map[string]string{"X-Gitlab-Token": "wrong-token-value"}); w.Code != 401 {
		t.Fatalf("wrong token: %d", w.Code)
	}
	if res := send("pipeline-failed", created.Secret, "3c5ac5a0-0001-4000-8000-000000000001"); res.Status != "accepted" {
		t.Fatalf("failed pipeline: %+v", res)
	}
	if res := send("pipeline-failed", created.Secret, "3c5ac5a0-0001-4000-8000-000000000001"); res.Status != "duplicate" {
		t.Fatalf("repeat: %+v", res)
	}
	if res := send("pipeline-running", created.Secret, "3c5ac5a0-0001-4000-8000-000000000002"); res.Status != "dropped" {
		t.Fatalf("running pipeline: %+v", res)
	}
	if res := send("pipeline-success", created.Secret, "3c5ac5a0-0001-4000-8000-000000000003"); res.Status != "accepted" {
		t.Fatalf("passing pipeline: %+v", res)
	}
	rows, err := h.nm.DB.Query(ctx, `SELECT type,action,severity FROM notify_events WHERE source_id=$1 ORDER BY id`, created.Source.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var typ, action, sev string
		if err := rows.Scan(&typ, &action, &sev); err != nil {
			t.Fatal(err)
		}
		got = append(got, typ+" "+action+" "+sev)
	}
	want := []string{"gitlab.pipeline.failed open warning", "gitlab.pipeline.succeeded resolve info"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("events %v, want %v", got, want)
	}
}
