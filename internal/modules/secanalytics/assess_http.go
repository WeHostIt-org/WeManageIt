package secanalytics

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/platform"
)

func (m *Module) registerAssess(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/assessments", m.assessOverview)
	mux.HandleFunc("GET /api/assessments/risk", m.assessRisk)
	mux.HandleFunc("GET /api/assessments/settings", m.getAssessSettings)
	mux.HandleFunc("PUT /api/assessments/settings", m.saveAssessSettings)
	mux.HandleFunc("POST /api/assessments/exceptions", m.assessException)
	mux.HandleFunc("GET /api/environments/{id}/assessment", m.getAssess)
	mux.HandleFunc("PUT /api/environments/{id}/assessment", m.saveAssess)
	mux.HandleFunc("POST /api/environments/{id}/assessment/run", m.assessNow)
	mux.HandleFunc("GET /api/environments/{id}/assessment/results", m.assessResults)
}

// mayAssess says whether a person may choose a Server's packs and run an
// assessment: administrators and holders of AssessRight. The routes also
// need write access to the Server.
func (m *Module) mayAssess(ctx context.Context, u platform.User) bool {
	return realAdmin(ctx, u) || (m.HasRight != nil && m.HasRight(ctx, u.ID, AssessRight))
}

// AssessServer is a Server's configuration assessment state.
type AssessServer struct {
	EnvironmentID string     `json:"environmentId"`
	Name          string     `json:"name"`
	Eligible      bool       `json:"eligible"`
	Enabled       bool       `json:"enabled"`
	Packs         []string   `json:"packs"`
	EveryHours    int        `json:"everyHours"`
	State         string     `json:"state"`
	Message       string     `json:"message"`
	CheckedAt     *time.Time `json:"checkedAt"`
	TookMs        int        `json:"tookMs"`
	Tally
	Running bool `json:"running"`
}

// AssessOverview is the Assessments page's summary, in the reader's scope.
type AssessOverview struct {
	Servers []AssessServer        `json:"servers"`
	Packs   []compliance.PackInfo `json:"packs"`
	Stopped bool                  `json:"stopped"`
	// Available is false where configuration assessment cannot run.
	Available bool `json:"available"`
	// CanRun says the reader may turn assessment on and run it (on Servers
	// they may change); CanException that they may ask for exceptions;
	// CanSettings that they may use the kill switch.
	CanRun       bool `json:"canRun"`
	CanException bool `json:"canException"`
	CanSettings  bool `json:"canSettings"`
}

// mayException says whether a person may ask for an exception:
// administrators, operators and holders of the Security analysis right,
// as for any Compliance waiver.
func (m *Module) mayException(ctx context.Context, u platform.User) bool {
	role := u.Role
	if d, ok := platform.DelegationFrom(ctx); ok {
		role = d.Role
	}
	return role == "admin" || role == "operator" || (m.HasRight != nil && m.HasRight(ctx, u.ID, "security.analyze"))
}

// assessServers lists the Servers in envs with their state.
func (m *Module) assessServers(ctx context.Context, envs []string) ([]AssessServer, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,(e.endpoint LIKE 'agent://%' AND COALESCE(hm.enabled,false)),
 COALESCE(h.enabled,false),COALESCE(h.packs,'[]'),COALESCE(h.every_hours,24),COALESCE(h.state,''),COALESCE(h.message,''),h.checked_at,COALESCE(h.took_ms,0),
 h.score,COALESCE(h.passed,0),COALESCE(h.failed,0),COALESCE(h.waived,0),COALESCE(h.errors,0),COALESCE(h.failed_critical,0),COALESCE(h.failed_high,0)
 FROM environments e LEFT JOIN host_management hm ON hm.environment_id=e.id LEFT JOIN sec_assess_hosts h ON h.environment_id=e.id
 WHERE e.id::text = ANY($1) ORDER BY lower(e.name)`, envs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssessServer{}
	for rows.Next() {
		var s AssessServer
		var packs []byte
		var score *float32
		if err := rows.Scan(&s.EnvironmentID, &s.Name, &s.Eligible, &s.Enabled, &packs, &s.EveryHours, &s.State, &s.Message, &s.CheckedAt, &s.TookMs,
			&score, &s.Passed, &s.Failed, &s.Waived, &s.Errors, &s.FailedCritical, &s.FailedHigh); err != nil {
			return nil, err
		}
		s.Packs = []string{}
		_ = json.Unmarshal(packs, &s.Packs)
		if score != nil {
			v := float64(*score)
			s.Score = &v
		}
		_, s.Running = m.assessing.Load(s.EnvironmentID)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) assessOverview(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read assessments")
		return
	}
	s, err := readAssessSettings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read assessments")
		return
	}
	servers, err := m.assessServers(ctx, sc.Envs)
	if err != nil {
		platform.Error(w, 500, "Could not read assessments")
		return
	}
	platform.JSON(w, 200, AssessOverview{Servers: servers, Packs: compliance.Packs(), Stopped: s.Stopped, Available: m.Assess != nil,
		CanRun: m.mayAssess(ctx, u), CanException: m.mayException(ctx, u), CanSettings: realAdmin(ctx, u)})
}

func (m *Module) getAssess(w http.ResponseWriter, r *http.Request) {
	c, err := readAssess(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read this Server's assessment")
		return
	}
	platform.JSON(w, 200, c)
}

// saveAssess changes a Server's configuration assessment: audited, refused
// when someone else changed it since it was read.
func (m *Module) saveAssess(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayAssess(ctx, u) {
		platform.Error(w, 403, "Choosing a Server's assessment needs the Configuration Assessment right or an administrator")
		return
	}
	if !m.mayChangeServer(ctx, u, env) {
		platform.Error(w, 403, "Choosing a Server's assessment needs write access to it")
		return
	}
	var in AssessConfig
	if !decode(w, r, 8<<10, &in) {
		return
	}
	in.EnvironmentID = env
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var eligible bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM (`+assessEligible+`) t(id,name,agent) WHERE id=$1)`, env).Scan(&eligible); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if !eligible && in.Enabled {
		platform.Error(w, 409, "Turn on host management for this Server, through its agent, to assess its configuration")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.assess:' || $1))`, env); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	before, err := readAssess(ctx, tx, env)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "This Server's assessment changed since you opened it; reload and try again")
		return
	}
	in.Version++
	in.UpdatedBy = u.Username
	now := m.now().UTC()
	in.UpdatedAt = &now
	packs, _ := json.Marshal(in.Packs)
	if _, err = tx.Exec(ctx, `INSERT INTO sec_assess_hosts(environment_id,enabled,packs,every_hours,version,updated_at,updated_by) VALUES($1::uuid,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(environment_id) DO UPDATE SET enabled=EXCLUDED.enabled,packs=EXCLUDED.packs,every_hours=EXCLUDED.every_hours,version=EXCLUDED.version,
 updated_at=EXCLUDED.updated_at,updated_by=EXCLUDED.updated_by`, env, in.Enabled, packs, in.EveryHours, in.Version, now, in.UpdatedBy); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	// A changed choice of packs is assessed again at the next turn.
	if !slices.Equal(before.Packs, in.Packs) {
		if _, err = tx.Exec(ctx, `UPDATE sec_assess_hosts SET checked_at=NULL WHERE environment_id::text=$1`, env); err != nil {
			platform.Error(w, 500, "Could not save")
			return
		}
	}
	if err = platform.AuditTx(ctx, tx, r, "assessment.configure", env, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	platform.JSON(w, 200, in)
}

// assessNow starts an assessment of a Server at once, in the background.
func (m *Module) assessNow(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayAssess(ctx, u) {
		platform.Error(w, 403, "Assessing a Server needs the Configuration Assessment right or an administrator")
		return
	}
	if !m.mayChangeServer(ctx, u, env) {
		platform.Error(w, 403, "Assessing a Server needs write access to it")
		return
	}
	if m.Assess == nil {
		platform.Error(w, 409, "Configuration assessment is not available here")
		return
	}
	s, err := readAssessSettings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not start the assessment")
		return
	}
	if s.Stopped {
		platform.Error(w, 409, "Configuration assessment is stopped for the whole installation; an administrator can start it again in the settings")
		return
	}
	cfg, err := readAssess(ctx, m.DB, env)
	if err != nil {
		platform.Error(w, 500, "Could not start the assessment")
		return
	}
	var eligible bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM (`+assessEligible+`) t(id,name,agent) WHERE id=$1)`, env).Scan(&eligible); err != nil {
		platform.Error(w, 500, "Could not start the assessment")
		return
	}
	switch {
	case !eligible:
		platform.Error(w, 409, "Turn on host management for this Server, through its agent, to assess its configuration")
		return
	case !cfg.Enabled:
		platform.Error(w, 409, "Turn on configuration assessment for this Server first")
		return
	}
	if _, busy := m.assessing.Load(env); busy {
		platform.Error(w, 409, "An assessment of this Server is under way")
		return
	}
	platform.Audit(m.DB, r, "assessment.run", env, "success")
	go func() {
		_, _ = m.assessOne(context.WithoutCancel(ctx), env)
	}()
	platform.JSON(w, 202, map[string]bool{"started": true})
}

// AssessResults is a Server's latest pack results and its daily scores.
type AssessResults struct {
	Packs   []compliance.PackResult `json:"packs"`
	History []AssessDay             `json:"history"`
}

// AssessDay is one day's score of a Server.
type AssessDay struct {
	Day    string   `json:"day"`
	Score  *float64 `json:"score"`
	Passed int      `json:"passed"`
	Failed int      `json:"failed"`
	Waived int      `json:"waived"`
}

// assessResults reads a Server's latest results (read access to the
// Server; the route needs it) and its last 90 days of scores.
func (m *Module) assessResults(w http.ResponseWriter, r *http.Request) {
	ctx, env := r.Context(), r.PathValue("id")
	out := AssessResults{Packs: []compliance.PackResult{}, History: []AssessDay{}}
	cfg, err := readAssess(ctx, m.DB, env)
	if err != nil {
		platform.Error(w, 500, "Could not read the results")
		return
	}
	if m.Assess != nil {
		packs, err := m.Assess.PackResults(ctx, env, cfg.packsOf())
		if err != nil {
			platform.Error(w, 500, "Could not read the results")
			return
		}
		out.Packs = packs
	}
	rows, err := m.DB.Query(ctx, `SELECT day::text,score,passed,failed,waived FROM sec_assess_history WHERE environment_id::text=$1 AND day >= $2::date ORDER BY day`,
		env, m.now().UTC().AddDate(0, 0, -90).Format("2006-01-02"))
	if err != nil {
		platform.Error(w, 500, "Could not read the results")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d AssessDay
		var score *float32
		if err := rows.Scan(&d.Day, &score, &d.Passed, &d.Failed, &d.Waived); err != nil {
			platform.Error(w, 500, "Could not read the results")
			return
		}
		if score != nil {
			v := float64(*score)
			d.Score = &v
		}
		out.History = append(out.History, d)
	}
	platform.JSON(w, 200, out)
}

// assessException asks for an exception: a Compliance waiver of checks on
// one Server, with a reason, an owner and an expiry; Compliance's rules
// apply (high and critical ones wait for an approval).
func (m *Module) assessException(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayException(ctx, u) {
		platform.Error(w, 403, "Asking for an exception needs an operator, the Security Analysis right or an administrator")
		return
	}
	if m.Assess == nil {
		platform.Error(w, 409, "Configuration assessment is not available here")
		return
	}
	var in compliance.AssessmentWaiverInput
	if !decode(w, r, 16<<10, &in) {
		return
	}
	if m.CanRead != nil && !realAdmin(ctx, u) && !m.CanRead(ctx, u.ID, "server", in.EnvironmentID) {
		platform.Error(w, 404, "Server not found")
		return
	}
	wv, err := m.Assess.RequestAssessmentWaiver(r, in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "assessment.exception", wv.ID, "success")
	platform.JSON(w, 201, wv)
}

func (m *Module) getAssessSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := readAssessSettings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the assessment settings")
		return
	}
	platform.JSON(w, 200, s)
}

// saveAssessSettings changes the kill switch and how many Servers are
// assessed at once: administrators only, audited.
func (m *Module) saveAssessSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AssessSettings
	if !decode(w, r, 4<<10, &in) {
		return
	}
	if in.Concurrency < 1 || in.Concurrency > 8 {
		platform.Error(w, 400, "Assess 1 to 8 Servers at once")
		return
	}
	c := r.Context()
	tx, err := m.DB.Begin(c)
	if err != nil {
		platform.Error(w, 500, "Could not save the assessment settings")
		return
	}
	defer tx.Rollback(c)
	if _, err = tx.Exec(c, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.assess.settings'))`); err != nil {
		platform.Error(w, 500, "Could not save the assessment settings")
		return
	}
	before, err := readAssessSettings(c, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the assessment settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The assessment settings changed since you opened them; reload and try again")
		return
	}
	if in.Stopped != before.Stopped && m.KillRecorded != nil {
		if err = m.KillRecorded(c, tx, platform.CurrentUser(r), "assessments", in.Stopped, ""); err != nil {
			platform.Error(w, 500, "Could not save the assessment settings")
			return
		}
	}
	in.Version++
	if _, err = tx.Exec(c, `INSERT INTO settings(key,value) VALUES('assessments',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the assessment settings")
		return
	}
	if err = platform.AuditTx(c, tx, r, "assessment.settings", "assessments", "success", before, in); err != nil || tx.Commit(c) != nil {
		platform.Error(w, 500, "Could not save the assessment settings")
		return
	}
	platform.JSON(w, 200, in)
}
