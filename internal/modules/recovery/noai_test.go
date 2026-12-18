package recovery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// AI clients and the assistant never start, approve or decide recovery runs
// or drills, whatever rights their person holds: every route that does is
// refused before it reads anything, and so is answering a run's Approval.
func TestAIClientsCannotStartApproveOrDecideRunsOrDrills(t *testing.T) {
	m := &Module{}
	mux := http.NewServeMux()
	m.Register(mux)
	admin := platform.WithUser(context.Background(), platform.User{ID: "u1", Username: "admin", Role: "admin"})
	ai := platform.WithAIPrincipal(admin, platform.AIPrincipal{Kind: "key", ID: "k1", UserID: "u1", Tier: "act"})
	for _, route := range []string{
		"POST /api/recovery/plans/p1/runs",
		"POST /api/recovery/plans/p1/drills",
		"POST /api/recovery/runs/r1/pause",
		"POST /api/recovery/runs/r1/resume",
		"POST /api/recovery/runs/r1/cancel",
		"POST /api/recovery/runs/r1/rollback",
		"POST /api/recovery/runs/r1/steps/s1/complete",
		"POST /api/recovery/runs/r1/steps/s1/skip",
		"POST /api/recovery/runs/r1/steps/s1/retry",
		"POST /api/recovery/runs/r1/steps/s1/decide",
		"POST /api/recovery/drill-schedules",
		"PUT /api/recovery/drill-schedules/d1",
		"POST /api/recovery/drill-targets",
		"POST /api/recovery/runs/r1/steps/s1/revert",
		"POST /api/recovery/plans/p1/failback",
		"PUT /api/recovery/drill-targets/t1",
		"PUT /api/recovery/settings",
	} {
		method, path, _ := strings.Cut(route, " ")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{}`)).WithContext(ai))
		if w.Code != 403 || !strings.Contains(w.Body.String(), NoAI) {
			t.Errorf("%s by an AI client: %d %s", route, w.Code, w.Body.String())
		}
	}
	if ok, why := m.PermitRunApproval(ai, "r1", platform.User{ID: "u2", Role: "admin"}); ok || why != NoAI {
		t.Fatalf("an AI client answered a run's Approval: %v %q", ok, why)
	}
}
