package recovery

import (
	"bytes"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const monitorID = "00000000-0000-0000-0000-0000000000d1"

// TestCheckPictures runs a plan whose check step names an uptime monitor:
// the picture its check took is kept sealed with the run, shown to whoever
// may see the run, and a journey's only to who may change the monitor.
func TestCheckPictures(t *testing.T) {
	r := newRunFixture(t)
	r.m.Vault, _ = platform.NewVault(bytes.Repeat([]byte{7}, 32))
	r.items["uptime-monitor:"+monitorID] = "Storefront"
	jpeg := append([]byte{0xff, 0xd8, 0xff, 0xe0}, []byte("the shop's front page")...)
	r.ex.set("web", stSucceeded, "Storefront is up")
	picture := func(e Evidence) {
		r.ex.mu.Lock()
		defer r.ex.mu.Unlock()
		r.ex.results["web"] = Outcome{State: stSucceeded, Message: "Storefront is up", Evidence: []Evidence{e}}
	}
	plan := r.publish("Shop", Definition{Stages: []Stage{{ID: "s1", Name: "One", Steps: []Step{{ID: "web", Type: StepCheck, Title: "Storefront answers", Monitor: monitorID}}}}})
	once := func(e Evidence) (Run, Evidence) {
		t.Helper()
		picture(e)
		run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
		if code >= 300 {
			t.Fatalf("start: %d %s", code, msg)
		}
		for range 3 {
			r.tick()
		}
		run = r.run("admin", "admin", run.ID)
		s := r.step(run, "web")
		if s.State != stSucceeded || len(s.Evidence) != 1 {
			t.Fatalf("step: %+v", s)
		}
		return run, s.Evidence[0]
	}
	get := func(who, role, run, id string) (int, string) {
		t.Helper()
		w := r.as(who, role, "GET", "/api/recovery/runs/"+run+"/pictures/"+id, nil, tenant.Platform)
		return w.Code, w.Body.String()
	}
	run, e := once(Evidence{Kind: "monitor", Text: "Storefront is up", Image: jpeg, Monitor: monitorID, Private: true})
	if e.Picture == "" {
		t.Fatalf("no picture: %+v", e)
	}
	if code, body := get("admin", "admin", run.ID, e.Picture); code != 200 || body != string(jpeg) {
		t.Fatalf("picture: %d %q", code, body)
	}
	var stored string
	if err := r.m.DB.QueryRow(r.ctx, `SELECT image FROM recovery_run_pictures WHERE id::text=$1`, e.Picture).Scan(&stored); err != nil || strings.Contains(stored, "front page") {
		t.Fatalf("stored: %q %v", stored, err)
	}
	if code, _ := get("admin", "admin", run.ID, platform.ID()); code != 404 {
		t.Fatalf("another picture: %d", code)
	}
	if code, _ := get("admin", "admin", platform.ID(), e.Picture); code != 404 {
		t.Fatalf("another run: %d", code)
	}

	// Who may only read the monitor sees the run, not a journey's picture;
	// who may not read it sees no run.
	it := func(level int) map[string]int { return map[string]int{"uptime-monitor:" + monitorID: level} }
	r.rights["viewer"] = map[string]bool{RightView: true}
	r.levels["viewer"] = it(1)
	if code, body := get("viewer", "viewer", run.ID, e.Picture); code != 403 || !strings.Contains(body, "write permission") {
		t.Fatalf("a reader: %d %s", code, body)
	}
	r.levels["viewer"] = it(2)
	if code, _ := get("viewer", "viewer", run.ID, e.Picture); code != 200 {
		t.Fatalf("a writer: %d", code)
	}
	r.levels["viewer"] = it(0)
	if code, _ := get("viewer", "viewer", run.ID, e.Picture); code != 404 {
		t.Fatalf("no reader: %d", code)
	}
	r.levels["viewer"] = it(1)
	open, e := once(Evidence{Kind: "monitor", Text: "Storefront is up", Image: jpeg, Monitor: monitorID})
	if code, _ := get("viewer", "viewer", open.ID, e.Picture); code != 200 {
		t.Fatalf("a page's picture: %d", code)
	}

	// What is no JPEG, or too large, is not kept; the step still counts.
	for want, image := range map[string][]byte{"not a JPEG": []byte("<svg onload=alert(1)>"), "over 2 MB": append(jpeg, make([]byte, maxPicture)...)} {
		if _, e := once(Evidence{Kind: "monitor", Text: "Storefront is up", Image: image, Monitor: monitorID}); e.Picture != "" || !strings.Contains(e.Text, want) {
			t.Fatalf("kept: %+v", e)
		}
	}
}

func TestCheckMonitorStep(t *testing.T) {
	ok := Step{ID: "web", Type: StepCheck, Title: "Web", Monitor: monitorID}
	if err := normalizeStep(&ok); err != nil {
		t.Fatal(err)
	}
	if refs := refsOf(ok); len(refs) != 1 || refs[0].Kind != "uptime-monitor" {
		t.Fatalf("refs: %+v", refs)
	}
	for _, s := range []Step{{ID: "a", Type: StepCheck, Title: "None"}, {ID: "a", Type: StepCheck, Title: "Odd", Monitor: "../x"},
		{ID: "a", Type: StepWait, Title: "Wait", Minutes: 1, Monitor: monitorID}} {
		if normalizeStep(&s) == nil {
			t.Errorf("accepted: %+v", s)
		}
	}
	other := ok
	other.Monitor = ""
	if f := stepFields(ok, other); len(f) != 1 || f[0] != "monitor" {
		t.Fatalf("fields: %v", f)
	}
}
