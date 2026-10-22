package uptime

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

// scopedRequest is a request whose person reaches, at each level, the
// resources listed for it (as resource mode gives a non-administrator).
func scopedRequest(allowed map[string][]string) *http.Request {
	r := httptest.NewRequest("POST", "/api/uptime/monitors/bulk", nil)
	return r.WithContext(platform.WithReacher(r.Context(), func(_ *http.Request, level string) platform.Reach {
		return func(kind, id string) bool {
			for _, ok := range allowed[level] {
				if ok == kind+":"+id {
					return true
				}
			}
			return false
		}
	}))
}

func TestBulkMaintenanceAndIncidentsNeedEachMonitor(t *testing.T) {
	r := scopedRequest(map[string][]string{
		"read":    {"uptime-monitor:mine", "uptime-monitor:seen"},
		"execute": {"uptime-monitor:mine"},
		"write":   {"status-page:page"},
	})
	for _, c := range []struct {
		monitors, pages []string
		refused         bool
	}{
		{[]string{"mine"}, nil, false},
		// Pausing or silencing someone else's monitor is refused, even
		// alongside one's own, and even one that can be read.
		{[]string{"mine", "theirs"}, nil, true},
		{[]string{"seen"}, nil, true},
		{nil, []string{"page"}, false},
		{[]string{"mine"}, []string{"page", "other"}, true},
	} {
		w := httptest.NewRecorder()
		if got := unreached(w, r, c.monitors, c.pages); got != c.refused || (got && w.Code != 403) {
			t.Fatalf("%v %v: refused %v (%d)", c.monitors, c.pages, got, w.Code)
		}
	}
	// Outside resource mode (no narrowing) nothing is refused.
	w := httptest.NewRecorder()
	if unreached(w, httptest.NewRequest("POST", "/", nil), []string{"theirs"}, []string{"other"}) {
		t.Fatal("refused without a scope")
	}
	// Windows show only reachable monitors, and those with none go.
	list := []WindowStatus{
		{Window: Window{ID: "a", MonitorIDs: []string{"mine", "theirs"}}},
		{Window: Window{ID: "b", MonitorIDs: []string{"theirs"}}},
		{Window: Window{ID: "c", MonitorIDs: []string{}}},
	}
	got := scopedWindows(list, platform.Reaching(r, "read"))
	if len(got) != 1 || got[0].ID != "a" || len(got[0].MonitorIDs) != 1 || got[0].MonitorIDs[0] != "mine" {
		t.Fatalf("%+v", got)
	}
}
