package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"wemanageit/internal/appbuild"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// buildPayload is an app.build execution: one build of an app's files.
type buildPayload struct {
	AppID       string   `json:"appId"`
	BuildID     string   `json:"buildId"`
	WorkspaceID string   `json:"workspaceId"`
	Name        string   `json:"name"`
	Version     int      `json:"version"`
	Preview     bool     `json:"preview"`
	Files       Files    `json:"files"`
	Settings    Settings `json:"settings"`
	Tables      []string `json:"tables"`
	Publisher   string   `json:"publisher"`
}

// keepBuilds is how many builds an app keeps, besides its deployed one.
const keepBuilds = 10

// errDelegatedPackages refuses a build that installs packages for someone
// who is not an instance administrator.
var errDelegatedPackages = errors.New("This app installs npm packages, whose code runs on Core while it builds; only an instance administrator can deploy or preview it")

// queue records a build and queues its execution. Package code runs during
// the build, so only instance administrators, not people with delegated
// administration, build apps with packages.
func (m *Module) queue(w http.ResponseWriter, r *http.Request, a App, files Files, preview bool) {
	if _, delegated := platform.DelegationFrom(r.Context()); delegated && appbuild.Packages(files) {
		platform.Error(w, 403, errDelegatedPackages.Error())
		return
	}
	u := platform.CurrentUser(r)
	b := buildPayload{AppID: a.ID, BuildID: platform.ID(), WorkspaceID: a.WorkspaceID, Name: a.Name, Version: a.Version, Preview: preview,
		Files: files, Settings: a.Settings, Tables: tableNames(a.Tables), Publisher: u.ID}
	label := "App " + a.Name + ": deploy version " + fmt.Sprint(a.Version)
	if preview {
		label = "App " + a.Name + ": preview"
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "App storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	j, err := m.Jobs.EnqueueTx(r.Context(), tx, u, "app.build", "app:"+a.ID, label, b)
	if err != nil {
		jobs.Accepted(w, j, err)
		return
	}
	// The build keeps who may use the app and its tables; serving follows
	// the deployed build's (see published).
	settings, _ := json.Marshal(a.Settings)
	tables, _ := json.Marshal(a.Tables)
	if _, err = tx.Exec(r.Context(), `INSERT INTO app_builds(id,app_id,version,preview,job_id,created_by,access,settings,tables) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		b.BuildID, a.ID, a.Version, preview, j.ID, u.Username, a.Access, settings, tables); err != nil {
		platform.Error(w, 500, "Could not record the build")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not queue the build")
		return
	}
	platform.Audit(m.DB, r, "app.build", a.ID, "queued")
	w.Header().Set("X-WMI-Build", b.BuildID)
	jobs.Accepted(w, j, nil)
}

// deploy builds the saved version; once it succeeds it is what /apps/<path>
// serves, and its backends run as whoever deployed it.
func (m *Module) deploy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	a, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "App not found")
		return
	}
	if in.Version != a.Version {
		platform.Error(w, 409, fmt.Sprintf("This app changed; version %d is current", a.Version))
		return
	}
	if a.Draft {
		platform.Error(w, 409, "Save the app before you deploy it")
		return
	}
	m.queue(w, r, a, a.Files, false)
}

// preview builds the editor's files, unsaved, for administrators to try.
func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Files Files `json:"files"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, appbuild.MaxSource*2)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return
	}
	a, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "App not found")
		return
	}
	files := a.Files
	if in.Files != nil {
		if err := validFiles(a.Framework, in.Files); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		files = in.Files
	}
	m.queue(w, r, a, files, true)
}

// build runs one build: bundle the frontend, snapshot each backend, store
// the files, and deploy it unless it is a preview.
func (m *Module) build(ctx context.Context, raw json.RawMessage, out io.Writer) (result error) {
	var b buildPayload
	if err := json.Unmarshal(raw, &b); err != nil {
		return errors.New("Invalid build payload")
	}
	fail := func(err error) error {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(cleanup, `UPDATE app_builds SET state='failed',error=$2,finished_at=now() WHERE id=$1`, b.BuildID, short(err.Error(), 4000))
		fmt.Fprintln(out, err.Error())
		return errors.New("The build failed")
	}
	// Sources saved before these checks existed are checked again, and the
	// actor is checked again when they run (a delegation may have ended).
	if err := appbuild.Validate(b.Files); err != nil {
		return fail(err)
	}
	if appbuild.Packages(b.Files) && m.delegatedBuild(ctx) {
		return fail(errDelegatedPackages)
	}
	queries, err := m.checkTargets(ctx, b.WorkspaceID, b.Files)
	if err != nil {
		return fail(err)
	}
	dir, err := os.MkdirTemp(m.Dir, "build-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	if err = appbuild.Write(dir, b.Files); err != nil {
		return fail(err)
	}
	fmt.Fprintf(out, "Building %s version %d.\n", b.Name, b.Version)
	list := appbuild.Backends(b.Files)
	names := make([]string, len(list))
	for i, be := range list {
		names[i] = be.Name
	}
	built, err := appbuild.Build(ctx, appbuild.Options{Dir: dir, Name: b.Name, Client: appbuild.Client(names), Deno: m.Actions.Deno, DenoDir: m.Actions.DenoDir, Isolated: true, Log: out})
	if err != nil {
		return fail(err)
	}
	// Backends are snapshotted with their dependencies now, so the build
	// runs what was built.
	snapshots := map[string]actions.Snapshot{}
	for _, be := range list {
		settings := actions.Settings{}
		if be.Runtime != "deno" {
			settings.EnvironmentID = b.Settings.EnvironmentID
		}
		s, err := m.Actions.SnapshotScript(ctx, b.WorkspaceID, b.AppID, "app "+b.Name+": "+be.Name, be.Runtime, settings, be.Script)
		if err != nil {
			return fail(fmt.Errorf("backend %s: %w", be.Name, err))
		}
		snapshots[be.Name] = s
		fmt.Fprintf(out, "Backend %s (%s) ready.\n", be.Name, be.Runtime)
	}
	sealed, _ := json.Marshal(snapshots)
	if queries == nil {
		queries = []appbuild.VisualQuery{}
	}
	named, _ := json.Marshal(queries)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback(ctx)
	for p, data := range built.Files {
		if _, err = tx.Exec(ctx, `INSERT INTO app_build_files(build_id,path,content_type,data) VALUES($1,$2,$3,$4)`, b.BuildID, p, contentType(p), data); err != nil {
			return fail(err)
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE app_builds SET state='succeeded',backends=$2,backend_names=$3,types=$4,queries=$5,finished_at=now() WHERE id=$1`,
		b.BuildID, m.Vault.Seal(string(sealed)), names, types(b.Files, b.Tables), named); err != nil {
		return fail(err)
	}
	if !b.Preview {
		if _, err = tx.Exec(ctx, `UPDATE apps SET deployed_build=$2,publisher_id=$3 WHERE id::text=$1`, b.AppID, b.BuildID, b.Publisher); err != nil {
			return fail(err)
		}
	}
	// Old builds go, except the deployed one.
	if _, err = tx.Exec(ctx, `DELETE FROM app_builds WHERE app_id::text=$1 AND id NOT IN (SELECT id FROM app_builds WHERE app_id::text=$1 ORDER BY created_at DESC LIMIT $2)
 AND id IS DISTINCT FROM (SELECT deployed_build FROM apps WHERE id::text=$1)`, b.AppID, keepBuilds); err != nil {
		return fail(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return fail(err)
	}
	if b.Preview {
		fmt.Fprintln(out, "Preview ready.")
	} else {
		fmt.Fprintln(out, "Deployed.")
	}
	return nil
}

// delegatedBuild reports whether the running build's actor is not an
// instance administrator, or cannot be read.
func (m *Module) delegatedBuild(ctx context.Context) bool {
	var delegated bool
	err := m.DB.QueryRow(ctx, `SELECT j.delegation<>'' OR u.role IS DISTINCT FROM 'admin' FROM jobs j LEFT JOIN users u ON u.id=j.actor_id WHERE j.id::text=$1`, jobs.Current(ctx)).Scan(&delegated)
	return err != nil || delegated
}

func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func contentType(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".html":
		return "text/html; charset=utf-8"
	case ".json", ".map":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	}
	if t := mime.TypeByExtension(filepath.Ext(p)); t != "" {
		return t
	}
	return "application/octet-stream"
}
