package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

func (m *Module) registerFIM(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fim", m.fimOverview)
	mux.HandleFunc("GET /api/fim/changes", m.fimChanges)
	mux.HandleFunc("GET /api/fim/settings", m.getFIMSettings)
	mux.HandleFunc("PUT /api/fim/settings", m.saveFIMSettings)
	mux.HandleFunc("GET /api/environments/{id}/fim", m.getFIM)
	mux.HandleFunc("PUT /api/environments/{id}/fim", m.saveFIM)
	mux.HandleFunc("POST /api/environments/{id}/fim/scan", m.scanNow)
	mux.HandleFunc("GET /api/environments/{id}/fim/baseline", m.fimBaseline)
	mux.HandleFunc("DELETE /api/environments/{id}/fim", m.followFIMGroup)
	mux.HandleFunc("GET /api/fim/changes/{id}/diff", m.fimChangeDiff)
	mux.HandleFunc("GET /api/fim/text-paths", m.fimTextPaths)
	mux.HandleFunc("GET /api/fim/groups", m.listFIMGroups)
	mux.HandleFunc("PUT /api/fim/groups/{id}", m.changeFIMGroup)
	mux.HandleFunc("DELETE /api/fim/groups/{id}", m.changeFIMGroup)
}

// mayFIM says whether a person may choose what is watched on a Server and
// start a scan: administrators and holders of FIMRight. The routes also
// need write access to the Server.
func (m *Module) mayFIM(ctx context.Context, u platform.User) bool {
	return realAdmin(ctx, u) || (m.HasRight != nil && m.HasRight(ctx, u.ID, FIMRight))
}

// mayChangeServer says whether a person may change a Server: an
// administrator, or someone with write access to it. A right that matches
// a route raises the request at the gateway without its resource check, so
// the routes that hold one check the Server here.
func (m *Module) mayChangeServer(ctx context.Context, u platform.User, env string) bool {
	return realAdmin(ctx, u) || (m.CanWrite != nil && m.CanWrite(ctx, u.ID, env))
}

// FIMServer is a Server's file integrity state.
type FIMServer struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Eligible      bool   `json:"eligible"`
	Enabled       bool   `json:"enabled"`
	Sensors       bool   `json:"sensors"`
	Diffs         bool   `json:"diffs"`
	// Group names the group whose choice the Server follows.
	Group        string                     `json:"group,omitempty"`
	EveryMinutes int                        `json:"everyMinutes"`
	State        string                     `json:"state"`
	Message      string                     `json:"message"`
	CheckedAt    *time.Time                 `json:"checkedAt"`
	BaselineAt   *time.Time                 `json:"baselineAt"`
	TookMs       int                        `json:"tookMs"`
	Files        int                        `json:"files"`
	HashedBytes  int64                      `json:"hashedBytes"`
	Complete     bool                       `json:"complete"`
	Stopped      string                     `json:"stopped"`
	Dropped      int                        `json:"dropped"`
	Refused      []agentprotocol.FIMRefused `json:"refused"`
	Changes24h   int                        `json:"changes24h"`
	Scanning     bool                       `json:"scanning"`
}

// FIMOverview is the File Integrity page's summary, in the reader's scope.
type FIMOverview struct {
	Servers    []FIMServer `json:"servers"`
	Changes24h int         `json:"changes24h"`
	Stopped    bool        `json:"stopped"`
	// CanCollect says the reader may change what is watched (on Servers they
	// may change); CanSettings that they may use the kill switch.
	CanCollect  bool `json:"canCollect"`
	CanSettings bool `json:"canSettings"`
	// Diffs says that Servers may keep copies of listed files.
	Diffs bool `json:"diffs"`
}

func (m *Module) fimOverview(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read file integrity")
		return
	}
	s, err := readFIMSettings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read file integrity")
		return
	}
	since := m.now().Add(-24 * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,(e.endpoint LIKE 'agent://%' AND COALESCE(hm.enabled,false)),
 COALESCE(h.enabled,false),COALESCE(h.sensors,true),COALESCE(h.every_minutes,60),COALESCE(h.state,''),COALESCE(h.message,''),h.checked_at,h.baseline_at,
 COALESCE(h.took_ms,0),COALESCE(h.files,0),COALESCE(h.hashed_bytes,0),COALESCE(h.complete,false),COALESCE(h.stopped,''),COALESCE(h.dropped,0),COALESCE(h.refused,'[]'),COALESCE(h.diffs,false),COALESCE(h.group_id::text,''),
 (SELECT count(*) FROM fim_changes c WHERE c.environment_id=e.id AND c.detected_at >= $2)
 FROM environments e LEFT JOIN host_management hm ON hm.environment_id=e.id LEFT JOIN fim_hosts h ON h.environment_id=e.id
 WHERE e.id::text = ANY($1) ORDER BY lower(e.name)`, sc.Envs, since)
	if err != nil {
		platform.Error(w, 500, "Could not read file integrity")
		return
	}
	defer rows.Close()
	out := FIMOverview{Servers: []FIMServer{}, Stopped: s.Stopped, CanCollect: m.mayFIM(ctx, u), CanSettings: realAdmin(ctx, u), Diffs: s.Diffs}
	followed := false
	for rows.Next() {
		var f FIMServer
		var refused []byte
		if err := rows.Scan(&f.EnvironmentID, &f.Name, &f.Eligible, &f.Enabled, &f.Sensors, &f.EveryMinutes, &f.State, &f.Message, &f.CheckedAt, &f.BaselineAt,
			&f.TookMs, &f.Files, &f.HashedBytes, &f.Complete, &f.Stopped, &f.Dropped, &refused, &f.Diffs, &f.Group, &f.Changes24h); err != nil {
			platform.Error(w, 500, "Could not read file integrity")
			return
		}
		f.Refused = []agentprotocol.FIMRefused{}
		_ = json.Unmarshal(refused, &f.Refused)
		_, f.Scanning = m.scanning.Load(f.EnvironmentID)
		out.Changes24h += f.Changes24h
		followed = followed || f.Group != ""
		out.Servers = append(out.Servers, f)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read file integrity")
		return
	}
	if followed {
		names := map[string]string{}
		if m.HostGroups != nil {
			groups, err := m.HostGroups(ctx)
			if err != nil {
				platform.Error(w, 500, "Could not read file integrity")
				return
			}
			for _, g := range groups {
				names[g.ID] = g.Name
			}
		}
		for i := range out.Servers {
			if f := &out.Servers[i]; f.Group != "" {
				if f.Group = names[f.Group]; f.Group == "" {
					f.Group = "a group"
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}

// FIMChange is one change file integrity monitoring found.
type FIMChange struct {
	ID            int64     `json:"id"`
	EnvironmentID string    `json:"environmentId"`
	Server        string    `json:"server"`
	Path          string    `json:"path"`
	Kind          string    `json:"kind"`
	Change        string    `json:"change"`
	Category      string    `json:"category"`
	DuringUpdate  bool      `json:"duringUpdate"`
	Before        *FIMState `json:"before"`
	After         *FIMState `json:"after"`
	// Diff says that a difference was kept (GET /api/fim/changes/{id}/diff).
	Diff       bool      `json:"diff"`
	DetectedAt time.Time `json:"detectedAt"`
}

var fimChanges = []string{"added", "modified", "metadata", "removed"}

// fimChanges lists changes in the reader's scope, newest first, with
// filters; before pages back by ID.
func (m *Module) fimChanges(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := r.URL.Query()
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read file changes")
		return
	}
	envs := sc.Envs
	if s := q.Get("server"); s != "" {
		if !slices.Contains(envs, s) {
			platform.JSON(w, 200, []FIMChange{})
			return
		}
		envs = []string{s}
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	change := q.Get("change")
	if change != "" && !slices.Contains(fimChanges, change) {
		platform.Error(w, 400, "change is added, modified, metadata or removed")
		return
	}
	category := q.Get("category")
	if category != "" && !slices.Contains(fimCategories, category) {
		platform.Error(w, 400, "Unknown category")
		return
	}
	hideUpdates := q.Get("updates") == "hide"
	rows, err := m.DB.Query(ctx, `SELECT c.id,c.environment_id::text,e.name,c.path,c.kind,c.change,c.category,c.during_update,COALESCE(c.before,'null'),COALESCE(c.after,'null'),c.diff IS NOT NULL,c.detected_at
 FROM fim_changes c JOIN environments e ON e.id=c.environment_id
 WHERE c.environment_id::text = ANY($1) AND ($2=0 OR c.id < $2) AND ($3='' OR c.change=$3) AND ($4='' OR c.category=$4) AND (NOT $5 OR NOT c.during_update)
 ORDER BY c.id DESC LIMIT $6`, envs, before, change, category, hideUpdates, limit)
	if err != nil {
		platform.Error(w, 500, "Could not read file changes")
		return
	}
	defer rows.Close()
	out := []FIMChange{}
	for rows.Next() {
		var c FIMChange
		var b, a []byte
		if err := rows.Scan(&c.ID, &c.EnvironmentID, &c.Server, &c.Path, &c.Kind, &c.Change, &c.Category, &c.DuringUpdate, &b, &a, &c.Diff, &c.DetectedAt); err != nil {
			platform.Error(w, 500, "Could not read file changes")
			return
		}
		_ = json.Unmarshal(b, &c.Before)
		_ = json.Unmarshal(a, &c.After)
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getFIM(w http.ResponseWriter, r *http.Request) {
	c, err := readFIM(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read what is watched on this Server")
		return
	}
	platform.JSON(w, 200, c)
}

// saveFIM changes what is watched on a Server: audited, refused when
// someone else changed it since it was read. Changing the paths or the
// exclusions starts a new baseline, so files no longer watched are not
// reported as removed.
func (m *Module) saveFIM(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayFIM(ctx, u) {
		platform.Error(w, 403, "Choosing what is watched on a Server needs the File Integrity Collection right or an administrator")
		return
	}
	if !m.mayChangeServer(ctx, u, env) {
		platform.Error(w, 403, "Choosing what is watched on a Server needs write access to it")
		return
	}
	var in FIMConfig
	if !decode(w, r, 32<<10, &in) {
		return
	}
	// What a person chooses for a Server is its own, not its group's.
	in.EnvironmentID, in.GroupID = env, ""
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var eligible bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM (`+fimEligible+`) t(id,name,agent) WHERE id=$1)`, env).Scan(&eligible); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if !eligible {
		platform.Error(w, 409, "Turn on host management for this Server, through its agent, to watch its files")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fim.scan:' || $1))`, env); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	before, err := readFIM(ctx, tx, env)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "What is watched on this Server changed since you opened it; reload and try again")
		return
	}
	in.Version++
	in.UpdatedBy = u.Username
	now := m.now().UTC()
	in.UpdatedAt = &now
	if err = writeFIM(ctx, tx, before, in); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "fim.collect", env, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	platform.JSON(w, 200, in)
}

// scanNow starts a scan of a Server at once. It runs in the background;
// the overview shows it.
func (m *Module) scanNow(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayFIM(ctx, u) {
		platform.Error(w, 403, "Scanning a Server's files needs the File Integrity Collection right or an administrator")
		return
	}
	if !m.mayChangeServer(ctx, u, env) {
		platform.Error(w, 403, "Scanning a Server's files needs write access to it")
		return
	}
	if m.FIMScan == nil {
		platform.Error(w, 409, "File integrity monitoring is not available here")
		return
	}
	s, err := readFIMSettings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	if s.Stopped {
		platform.Error(w, 409, "File integrity scans are stopped for the whole installation; an administrator can start them again in the settings")
		return
	}
	cfg, err := readFIM(ctx, m.DB, env)
	if err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	var agent string
	err = m.DB.QueryRow(ctx, `SELECT agent FROM (`+fimEligible+`) t(id,name,agent) WHERE id=$1`, env).Scan(&agent)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 409, "Turn on host management for this Server, through its agent, to watch its files")
		return
	case err != nil:
		platform.Error(w, 500, "Could not start the scan")
		return
	case !cfg.Enabled:
		platform.Error(w, 409, "Turn on file integrity monitoring for this Server first")
		return
	}
	if _, busy := m.scanning.Load(env); busy {
		platform.Error(w, 409, "A scan of this Server is under way")
		return
	}
	platform.Audit(m.DB, r, "fim.scan", env, "success")
	go func() {
		_, _ = m.scanOne(context.WithoutCancel(ctx), env, agent)
	}()
	platform.JSON(w, 202, map[string]bool{"started": true})
}

// FIMBaselineEntry is one entry of a Server's baseline.
type FIMBaselineEntry struct {
	Path     string    `json:"path"`
	Kind     string    `json:"kind"`
	Category string    `json:"category"`
	State    *FIMState `json:"state"`
}

// fimBaseline lists a Server's baseline by path, after a path, at most
// 500 at a time, optionally below a prefix.
func (m *Module) fimBaseline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	prefix, after := q.Get("prefix"), q.Get("after")
	if len(prefix) > 256 || len(after) > 4096 {
		platform.Error(w, 400, "The prefix is at most 256 characters")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := m.DB.Query(r.Context(), `SELECT path,kind,size,mode,uid,gid,mtime,ctime,sha256,target,skipped,detail FROM fim_baselines
 WHERE environment_id::text=$1 AND ($2='' OR starts_with(path,$2)) AND path > $3 ORDER BY path LIMIT $4`, r.PathValue("id"), prefix, after, limit)
	if err != nil {
		platform.Error(w, 500, "Could not read the baseline")
		return
	}
	defer rows.Close()
	out := []FIMBaselineEntry{}
	for rows.Next() {
		var e FIMBaselineEntry
		var x fimRow
		if err := rows.Scan(&e.Path, &x.Kind, &x.Size, &x.Mode, &x.UID, &x.GID, &x.MTime, &x.CTime, &x.SHA, &x.Target, &x.Skipped, &x.Detail); err != nil {
			platform.Error(w, 500, "Could not read the baseline")
			return
		}
		e.Kind, e.Category, e.State = x.Kind, fimCategory(e.Path, x.Kind), x.state()
		out = append(out, e)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getFIMSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := readFIMSettings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the file integrity settings")
		return
	}
	platform.JSON(w, 200, s)
}

// saveFIMSettings changes the kill switch and how many Servers are scanned
// at once: administrators only, audited.
func (m *Module) saveFIMSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in FIMSettings
	if !decode(w, r, 4<<10, &in) {
		return
	}
	if in.Concurrency < 1 || in.Concurrency > 8 {
		platform.Error(w, 400, "Scan 1 to 8 Servers at once")
		return
	}
	c := r.Context()
	tx, err := m.DB.Begin(c)
	if err != nil {
		platform.Error(w, 500, "Could not save the file integrity settings")
		return
	}
	defer tx.Rollback(c)
	if _, err = tx.Exec(c, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fim.settings'))`); err != nil {
		platform.Error(w, 500, "Could not save the file integrity settings")
		return
	}
	before, err := readFIMSettings(c, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the file integrity settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The file integrity settings changed since you opened them; reload and try again")
		return
	}
	if in.Stopped != before.Stopped && m.KillRecorded != nil {
		if err = m.KillRecorded(c, tx, platform.CurrentUser(r), "fim", in.Stopped, ""); err != nil {
			platform.Error(w, 500, "Could not save the file integrity settings")
			return
		}
	}
	in.Version++
	if _, err = tx.Exec(c, `INSERT INTO settings(key,value) VALUES('fim',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the file integrity settings")
		return
	}
	if !in.Diffs {
		if _, err = tx.Exec(c, `DELETE FROM fim_texts`); err != nil {
			platform.Error(w, 500, "Could not save the file integrity settings")
			return
		}
	}
	if err = platform.AuditTx(c, tx, r, "fim.settings", "fim", "success", before, in); err != nil || tx.Commit(c) != nil {
		platform.Error(w, 500, "Could not save the file integrity settings")
		return
	}
	platform.JSON(w, 200, in)
}

// fimCategories are the categories changes are filed under.
var fimCategories = strings.Fields("ssh_keys ssh cron systemd sudo account docker binary boot kernel_module container application config other")
