package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A plan's documentation links are Docs pages or https pages, without
// secrets, and the quarterly report lists those of the plans it covers.
func TestPlanDocumentationLinks(t *testing.T) {
	for link, ok := range map[string]bool{
		"#docs/ops/recovery/shop.md":                               true,
		"https://wiki.example.com/shop":                            true,
		"http://wiki.example.com/shop":                             false,
		"javascript:alert(1)":                                      false,
		"#docs/ops":                                                false,
		"https://example.com/x?token=" + strings.Repeat("Ab3", 12): false,
	} {
		d := twoStages()
		d.Docs = []DocLink{{Title: "Runbook", Link: link}}
		if err := normalize(&d); (err == nil) != ok {
			t.Errorf("%s: %v", link, err)
		}
	}
	d := twoStages()
	for i := 0; i <= maxDocs; i++ {
		d.Docs = append(d.Docs, DocLink{Title: "Page", Link: "#docs/ops/p.md"})
	}
	if err := normalize(&d); err == nil {
		t.Fatal("too many documentation links")
	}

	r := newRunFixture(t)
	d = twoStages()
	d.Docs = []DocLink{{Title: "Shop runbook", Link: "#docs/ops/recovery/shop.md"}}
	plan := r.publish("Shop", d)
	run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
	if code >= 300 {
		t.Fatalf("start: %d %s", code, msg)
	}
	if w := r.as("admin", "admin", "POST", "/api/recovery/runs/"+run.ID+"/cancel", RunAction{Reason: "rehearsal over"}, tenant.Platform); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	rep := decode[QuarterReport](t, r.as("admin", "admin", "GET", "/api/recovery/reports/quarter", nil, tenant.Platform))
	if len(rep.Links) != 1 || rep.Links[0].Kind != "Docs" || rep.Links[0].Link != "#docs/ops/recovery/shop.md" || rep.Summary.LiveRuns != 1 {
		t.Fatalf("links %+v summary %+v", rep.Links, rep.Summary)
	}
}

// A quarter's report is recorded as a Compliance control's evidence with
// Compliance's rules, from the platform tenant, never by AI clients.
func TestReportRecordedAsComplianceEvidence(t *testing.T) {
	r := newRunFixture(t)
	type saved struct{ framework, control, period, evidence, link string }
	var got []saved
	r.m.Base = func(_ context.Context) string { return "https://core.example.com" }
	r.m.RecordEvidence = func(req *http.Request, framework, control, period, evidence, link string) error {
		if control == "missing" {
			return errors.New("Control not found")
		}
		got = append(got, saved{framework, control, period, evidence, link})
		return nil
	}
	in := EvidenceInput{Quarter: "2026-Q4", Framework: "iso27001", Control: "A.5.30"}
	if w := r.as("admin", "admin", "POST", "/api/recovery/reports/quarter/evidence", in, tenant.Platform); w.Code != 200 {
		t.Fatalf("record: %d %s", w.Code, w.Body.String())
	}
	if len(got) != 1 || got[0].period != "2026-Q4" || !strings.HasPrefix(got[0].evidence, EvidencePrefix+"2026-Q4") ||
		got[0].link != "https://core.example.com/#Recovery%20reports?quarter=2026-Q4" {
		t.Fatalf("saved %+v", got)
	}
	if w := r.as("admin", "admin", "POST", "/api/recovery/reports/quarter/evidence", EvidenceInput{Quarter: "2026-Q4", Framework: "iso27001", Control: "missing"}, tenant.Platform); w.Code != 404 {
		t.Fatalf("a missing control: %d", w.Code)
	}
	if w := r.as("admin", "admin", "POST", "/api/recovery/reports/quarter/evidence", in, tenant.ID(2)); w.Code != 403 {
		t.Fatalf("from another tenant: %d", w.Code)
	}
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(in)
	req := httptest.NewRequest("POST", "/api/recovery/reports/quarter/evidence", &buf)
	ctx := platform.WithUser(tenant.With(req.Context(), tenant.Platform), platform.User{ID: "admin", Username: "admin", Role: "admin"})
	ctx = platform.WithAIPrincipal(ctx, platform.AIPrincipal{Kind: "key", ID: "k1", UserID: "admin", Tier: "act"})
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req.WithContext(ctx))
	if w.Code != 403 || len(got) != 1 {
		t.Fatalf("an AI client recorded evidence: %d", w.Code)
	}
	r.m.RecordEvidence = nil
	if w := r.as("admin", "admin", "POST", "/api/recovery/reports/quarter/evidence", in, tenant.Platform); w.Code != 409 {
		t.Fatalf("without Compliance: %d", w.Code)
	}
}
