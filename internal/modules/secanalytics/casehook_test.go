package secanalytics

import (
	"context"
	"sync"
	"testing"
)

// TestCaseChangeHook: OnCase hears a Case open, change status and close,
// after commit, and not for edits that keep the status.
func TestCaseChangeHook(t *testing.T) {
	c := newCaseFixture(t)
	var mu sync.Mutex
	var got []CaseChange
	c.m.OnCase = func(_ context.Context, ch CaseChange) {
		mu.Lock()
		got = append(got, ch)
		mu.Unlock()
	}
	cs := c.open(c.admin, CaseInput{Title: "Odd sign-ins", Severity: "high"})
	steps := []CaseUpdate{
		{Title: ptr("Odd sign-ins on web-1")},
		{Severity: ptr("critical")},
		{Status: ptr("investigating")},
		{Status: ptr("closed"), Closure: ptr("resolved")},
	}
	version := cs.Version
	for _, u := range steps {
		u.Version = version
		code, b := c.do(c.admin, "PATCH", "/api/cases/"+cs.ID, u)
		if code != 200 {
			t.Fatalf("patch %d %s", code, b)
		}
		version++
	}
	want := []string{"open:new", "severity:new", "status:investigating", "resolve:closed"}
	if len(got) != len(want) {
		t.Fatalf("events %+v", got)
	}
	for i, w := range want {
		if got[i].Event+":"+got[i].Status != w || got[i].ID != cs.ID || got[i].Number != cs.Number || got[i].Severity != map[bool]string{true: "high", false: "critical"}[i == 0] {
			t.Fatalf("event %d: %+v, want %s", i, got[i], w)
		}
	}
	if statusEvent("closed", "new") != "open" || statusEvent("new", "new") != "" {
		t.Fatal("statusEvent")
	}
}
