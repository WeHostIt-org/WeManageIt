package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

// TestClientErrorReportsAreNotRecorded runs without a database: an error
// report from the web app or WeManageIt Desktop reaches its handler without
// an audit entry being started (the Module has no database, so starting
// one would panic), while other changes are still classified as requests.
func TestClientErrorReportsAreNotRecorded(t *testing.T) {
	m := &Module{}
	post := func(path string) *http.Request {
		return httptest.NewRequest("POST", path, nil)
	}
	if got := m.classify(post("/api/client-errors")); got != "" {
		t.Errorf("client error report classified as %q", got)
	}
	if got := m.classify(post("/api/things/7")); got != "request" {
		t.Errorf("other change classified as %q", got)
	}

	ran := false
	handler := m.Inner(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran = true
		w.WriteHeader(http.StatusNoContent)
	}))
	s := &state{}
	req := post("/api/client-errors")
	ctx := platform.WithUser(context.WithValue(req.Context(), stateKey{}, s), platform.User{ID: "user-1", Username: "ada"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req.WithContext(ctx))
	if !ran || rec.Code != http.StatusNoContent || s.id != 0 {
		t.Fatalf("ran=%v code=%d entry=%d", ran, rec.Code, s.id)
	}
}
