package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"wemanageit/internal/platform"
)

// TestInProcessCallsPassTheTenantGate: a call Core makes in process for
// someone (Docs, MCP, Flow nodes) goes through the tenant gate before
// authorize, as a request from outside does; and authorize holds a run's
// caps on it.
func TestInProcessCallsPassTheTenantGate(t *testing.T) {
	m := &Module{}
	gated := 0
	m.SetTenantGate(func(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
		gated++
		platform.Error(w, 403, "Not in this tenant")
		return r, false
	})
	served := false
	h := m.InProcess(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
	r := httptest.NewRequest("GET", "/api/inventory/assets", nil).WithContext(platform.WithUser(context.Background(), platform.User{ID: "u", Role: "admin"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if gated != 1 || served || rec.Code != 403 {
		t.Fatalf("gate %d, served %v, %d", gated, served, rec.Code)
	}
}
