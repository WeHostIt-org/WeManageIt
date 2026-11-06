package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/pgmaint"
)

// While Core updates its database it serves the web app, the progress
// (public, naming nothing), a ready probe that keeps it in service, and 503
// for every other API.
func TestMaintenance(t *testing.T) {
	web := t.TempDir()
	if err := os.WriteFile(filepath.Join(web, "index.html"), []byte("<!doctype html><title>WeManageIt</title>"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := pgmaint.NewState("pgvector", "1.0", pgmaint.Step{Key: pgmaint.StepRebuild, Label: "Rebuild Text Indexes"})
	st.Set(pgmaint.StepRebuild, pgmaint.Running, "")
	st.Report(pgmaint.StepRebuild, pgmaint.Progress{Done: 3, Total: 10, BytesDone: 30, BytesTotal: 100})
	h := Maintenance(st, web)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/api/maintenance")
	var snap pgmaint.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &snap); w.Code != 200 || err != nil || !snap.Active || snap.Steps[0].Progress.Done != 3 {
		t.Fatalf("progress: %d %s", w.Code, w.Body)
	}
	if w = get("/api/me"); w.Code != 503 || w.Header().Get("X-WMI-Maintenance") != "1" || !strings.Contains(w.Body.String(), `"maintenance":true`) {
		t.Errorf("other APIs: %d %v %s", w.Code, w.Header(), w.Body)
	}
	post := httptest.NewRecorder()
	h.ServeHTTP(post, httptest.NewRequest("POST", "/api/auth/login", strings.NewReader("{}")))
	if post.Code != 403 && post.Code != 503 {
		t.Errorf("a write answered %d", post.Code)
	}
	if w = get("/readyz"); w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"migrating"`) {
		t.Errorf("readyz: %d %s", w.Code, w.Body)
	}
	if w = get("/#/flows"); w.Code != 200 || !strings.Contains(w.Body.String(), "WeManageIt") || w.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("web app: %d %s", w.Code, w.Body)
	}
	st.Finish(pgmaint.OutcomeFailed, "no")
	if w = get("/readyz"); w.Code != 503 {
		t.Errorf("readyz after a failure: %d", w.Code)
	}
	var _ http.Handler = h
}
