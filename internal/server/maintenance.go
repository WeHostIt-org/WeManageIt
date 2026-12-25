package server

import (
	"net/http"

	"wemanageit/internal/edition"
	"wemanageit/internal/pgmaint"
	"wemanageit/internal/platform"
	"wemanageit/internal/version"
)

// Maintenance serves Core while it works on its database before starting
// (pgmaint): the web app, which shows the progress page; GET
// /api/maintenance, public and naming nothing but steps and counts; and
// 503 with X-WMI-Maintenance for every other API. /readyz answers 200
// "migrating": a 503 would have Docker call Core unhealthy, and the in-app
// upgrade roll it back mid-rebuild, and Kubernetes stop sending visitors to
// the page.
func Maintenance(st *pgmaint.State, webDir string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/maintenance", func(w http.ResponseWriter, r *http.Request) {
		platform.JSON(w, 200, st.Snapshot())
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-WMI-Maintenance", "1")
		w.Header().Set("Retry-After", "5")
		platform.JSON(w, 503, map[string]any{"error": "WeManageIt is updating its database and answers again when it finishes", "maintenance": true})
	})
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) {
		platform.JSON(w, 200, map[string]string{"status": "alive", "version": version.Version})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		platform.JSON(w, 200, map[string]string{"status": "maintenance"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		out := Readiness{Status: "migrating", Version: version.Version, Checks: map[string]Check{"database": {OK: true, Detail: "updating the database before starting"}}}
		code := 200
		if st.Snapshot().Outcome == pgmaint.OutcomeFailed {
			out.Status, code = "not ready", 503
			out.Checks["database"] = Check{Detail: "the database update failed", Action: "Read Core's log; Core tries again when it restarts"}
		}
		w.Header().Set("Cache-Control", "no-store")
		platform.JSON(w, code, out)
	})
	// An invalid edition stops Core after this; the page needs only its icon.
	ed, _ := edition.FromEnv()
	mux.HandleFunc("/", webFiles(webDir, ed.Normalize()))
	return Requests(NoIndex(Security(mux), nil), nil)
}
