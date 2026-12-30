package dashboards

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/edition"
)

// TestObserveWidgets: WeObserveIt offers no widget that reads a module it
// does not serve, refuses to add one, and keeps those a dashboard already
// has; the full edition offers every widget.
func TestObserveWidgets(t *testing.T) {
	defer edition.SetRunning(edition.Edition{})
	observe := edition.MustGet(edition.Observe)
	edition.SetRunning(observe)
	m := &Module{Serves: observe.Has}
	left := map[string]bool{}
	for _, s := range Catalog("admin") {
		left[s.Type] = true
	}
	for _, s := range m.catalog("admin") {
		delete(left, s.Type)
	}
	for _, want := range []string{"monitors", "verdict", "approvals", "servers", "delivery", "readiness", "ai-usage", "costs", "incidents", "work", "flow-runs", "backups", "estate-health"} {
		if !left[want] {
			t.Errorf("WeObserveIt offers %s", want)
		}
	}
	if len(left) != 13 {
		t.Errorf("WeObserveIt leaves out %v", left)
	}
	if got, all := len((&Module{}).catalog("admin")), len(Catalog("admin")); got != all {
		t.Errorf("full edition offers %d of %d widgets", got, all)
	}

	monitors := Widget{ID: "m1", Type: "monitors"}
	if err := m.servedFor([]Widget{monitors}, nil); err == nil || !strings.Contains(err.Error(), "not included in WeObserveIt") {
		t.Fatalf("new monitor list: %v", err)
	}
	if err := m.servedFor([]Widget{monitors}, []Widget{monitors}); err != nil {
		t.Fatalf("kept monitor list: %v", err)
	}
	group := Widget{ID: "g1", Type: "group", Config: json.RawMessage(`{"children":[{"id":"a1","type":"approvals"}]}`)}
	if err := m.servedFor([]Widget{group}, nil); err == nil {
		t.Fatal("approvals inside a group allowed")
	}
	if err := m.servedFor([]Widget{{ID: "c1", Type: "clock"}, {ID: "o1", Type: "obs.timeseries"}}, nil); err != nil {
		t.Fatalf("clock and time series: %v", err)
	}
	if err := (&Module{}).servedFor([]Widget{monitors, group}, nil); err != nil {
		t.Fatalf("full edition: %v", err)
	}

	// A preview of a left-out widget is refused before any read.
	m.API = http.NotFoundHandler()
	w := httptest.NewRecorder()
	m.data(w, httptest.NewRequest("GET", "/api/dashboards/data?type=monitors", nil))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "not included") {
		t.Fatalf("preview answered %d %s", w.Code, w.Body.String())
	}
}
