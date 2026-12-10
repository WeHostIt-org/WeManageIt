package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

const maxBody = 64 << 10

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v); err != nil {
		platform.Error(w, 400, "The request is not valid JSON or is too large")
		return false
	}
	return true
}

// canManage says whether a person may change rules.
func (m *Module) canManage(ctx context.Context, u platform.User) bool {
	if realAdmin(ctx, u) {
		return true
	}
	return m.HasRight != nil && m.HasRight(ctx, u.ID, ManageRight)
}

func (m *Module) requireManage(w http.ResponseWriter, r *http.Request) (platform.User, bool) {
	u := platform.CurrentUser(r)
	if !m.canManage(r.Context(), u) {
		platform.Error(w, 403, "Changing detections needs the Detection Rules right or an administrator")
		return u, false
	}
	return u, true
}

// Overview is the Detections page's summary, in the reader's scope.
type Overview struct {
	Rules          RuleCounts      `json:"rules"`
	Hits24h        int             `json:"hits24h"`
	Open           int             `json:"open"`
	FalsePositives int             `json:"falsePositives7d"`
	BySeverity     []SeverityCount `json:"bySeverity"`
	Hourly         []HourPoint     `json:"hourly"`
	TopRules       []RuleHits      `json:"topRules"`
	Recent         []Detection     `json:"recent"`
	Engine         EngineView      `json:"engine"`
	GeneratedAt    time.Time       `json:"generatedAt"`
	// CanManage says the reader may change rules (Detection Rules right or
	// administrator); CanAudit that they may write rules over the audit
	// trail and change the settings (administrator).
	CanManage bool `json:"canManage"`
	CanAudit  bool `json:"canAudit"`
}

// RuleCounts counts rules by state.
type RuleCounts struct {
	Enabled  int `json:"enabled"`
	Tuned    int `json:"tuned"`
	Draft    int `json:"draft"`
	Disabled int `json:"disabled"`
	Failing  int `json:"failing"`
}

// SeverityCount is hits of a severity in 24 hours.
type SeverityCount struct {
	Severity string `json:"severity"`
	Hits     int    `json:"hits"`
}

// HourPoint is hits in one hour.
type HourPoint struct {
	At   time.Time `json:"at"`
	Hits int       `json:"hits"`
}

// RuleHits is a rule's hits in 24 hours.
type RuleHits struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Severity string `json:"severity"`
	Hits     int    `json:"hits"`
}

// EngineView is the engine's state and settings.
type EngineView struct {
	EngineState
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"intervalSeconds"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read detections")
		return
	}
	s, _ := m.Settings(ctx)
	now := m.now().UTC()
	o := Overview{BySeverity: []SeverityCount{}, Hourly: []HourPoint{}, TopRules: []RuleHits{}, Recent: []Detection{}, GeneratedAt: now,
		CanManage: m.canManage(ctx, u), CanAudit: realAdmin(ctx, u)}
	m.mu.Lock()
	o.Engine = EngineView{EngineState: m.engine, Enabled: s.Enabled, IntervalSeconds: s.IntervalSeconds}
	m.mu.Unlock()
	if o.Engine.Sources == nil {
		for _, src := range Sources {
			a := SourceAvailablity{Name: src, Available: m.available(src)}
			if !a.Available {
				a.Note = errNoLogs.Error()
			}
			o.Engine.Sources = append(o.Engine.Sources, a)
		}
	}
	rules, err := m.readRules(ctx, sc, "")
	if err != nil {
		platform.Error(w, 500, "Could not read detections")
		return
	}
	for _, rl := range rules {
		switch rl.State {
		case "enabled":
			o.Rules.Enabled++
		case "tuned":
			o.Rules.Tuned++
		case "draft":
			o.Rules.Draft++
		case "disabled":
			o.Rules.Disabled++
		}
		if rl.Status == "enabled" && rl.LastError != "" {
			o.Rules.Failing++
		}
	}
	scopeSQL := `(d.environment_id::text = ANY($2) OR ($3 AND d.environment_id IS NULL))`
	since := now.Add(-24 * time.Hour)
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE d.detected_at >= $1),count(*) FILTER (WHERE d.open AND NOT d.false_positive),
 count(*) FILTER (WHERE d.false_positive AND d.detected_at >= $4) FROM sec_detections d WHERE `+scopeSQL, since, sc.Envs, sc.All, now.Add(-7*24*time.Hour)).
		Scan(&o.Hits24h, &o.Open, &o.FalsePositives)
	bySev := map[string]int{}
	if rows, err := m.DB.Query(ctx, `SELECT d.severity,count(*) FROM sec_detections d WHERE d.detected_at >= $1 AND `+scopeSQL+` GROUP BY 1`, since, sc.Envs, sc.All); err == nil {
		for rows.Next() {
			var sev string
			var n int
			if rows.Scan(&sev, &n) == nil {
				bySev[sev] = n
			}
		}
		rows.Close()
	}
	for i := len(Severities) - 1; i >= 0; i-- {
		o.BySeverity = append(o.BySeverity, SeverityCount{Severity: Severities[i], Hits: bySev[Severities[i]]})
	}
	end := now.Truncate(time.Hour)
	start := end.Add(-23 * time.Hour)
	byHour := map[time.Time]int{}
	if rows, err := m.DB.Query(ctx, `SELECT date_trunc('hour',d.detected_at),count(*) FROM sec_detections d WHERE d.detected_at >= $1 AND `+scopeSQL+` GROUP BY 1`, start, sc.Envs, sc.All); err == nil {
		for rows.Next() {
			var at time.Time
			var n int
			if rows.Scan(&at, &n) == nil {
				byHour[at.UTC()] = n
			}
		}
		rows.Close()
	}
	for t := start; !t.After(end); t = t.Add(time.Hour) {
		o.Hourly = append(o.Hourly, HourPoint{At: t, Hits: byHour[t]})
	}
	if rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.name,r.severity,count(*) n FROM sec_detections d JOIN sec_rules r ON r.id=d.rule_id
 WHERE d.detected_at >= $1 AND `+scopeSQL+` GROUP BY 1,2,3 ORDER BY n DESC, r.name LIMIT 10`, since, sc.Envs, sc.All); err == nil {
		for rows.Next() {
			var h RuleHits
			if rows.Scan(&h.ID, &h.Name, &h.Severity, &h.Hits) == nil {
				o.TopRules = append(o.TopRules, h)
			}
		}
		rows.Close()
	}
	o.Recent, err = m.queryHits(ctx, hitFilter{scope: sc, Limit: 20})
	if err != nil {
		platform.Error(w, 500, "Could not read detections")
		return
	}
	platform.JSON(w, 200, o)
}

func (m *Module) listHits(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read detections")
		return
	}
	q := r.URL.Query()
	f := hitFilter{scope: sc, Rule: q.Get("rule"), Severity: q.Get("severity"), Env: q.Get("server"), Status: q.Get("status")}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	if f.Severity != "" && !contains(Severities, f.Severity) {
		platform.Error(w, 400, "Unknown severity")
		return
	}
	if f.Status != "" && f.Status != "open" && f.Status != "closed" && f.Status != "false_positive" {
		platform.Error(w, 400, "status is open, closed or false_positive")
		return
	}
	out, err := m.queryHits(ctx, f)
	if err != nil {
		platform.Error(w, 500, "Could not read detections")
		return
	}
	platform.JSON(w, 200, out)
}

// hitInScope reads one detection the person may see.
func (m *Module) hitInScope(w http.ResponseWriter, r *http.Request) (Detection, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		platform.Error(w, 404, "No such detection")
		return Detection{}, false
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read detections")
		return Detection{}, false
	}
	list, err := m.queryHits(ctx, hitFilter{scope: sc, ID: id, Limit: 1, Samples: true})
	if err != nil {
		platform.Error(w, 500, "Could not read detections")
		return Detection{}, false
	}
	if len(list) == 0 {
		platform.Error(w, 404, "No such detection")
		return Detection{}, false
	}
	return list[0], true
}

func (m *Module) getHit(w http.ResponseWriter, r *http.Request) {
	if d, ok := m.hitInScope(w, r); ok {
		platform.JSON(w, 200, d)
	}
}

// FalsePositiveInput marks or unmarks a hit.
type FalsePositiveInput struct {
	FalsePositive bool   `json:"falsePositive"`
	Note          string `json:"note"`
}

func (m *Module) markHit(w http.ResponseWriter, r *http.Request) {
	u, ok := m.requireManage(w, r)
	if !ok {
		return
	}
	d, ok := m.hitInScope(w, r)
	if !ok {
		return
	}
	var in FalsePositiveInput
	if !decode(w, r, 8<<10, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 500 {
		platform.Error(w, 400, "A note is at most 500 characters")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not mark the detection")
		return
	}
	defer tx.Rollback(ctx)
	var at any
	by := ""
	if in.FalsePositive {
		at, by = m.now(), actor(u)
	}
	if _, err = tx.Exec(ctx, `UPDATE sec_detections SET false_positive=$2,fp_note=$3,fp_by=$4,fp_at=$5 WHERE id=$1`, d.ID, in.FalsePositive, in.Note, by, at); err != nil {
		platform.Error(w, 500, "Could not mark the detection")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "detections.hit.false_positive", strconv.FormatInt(d.ID, 10), "success",
		map[string]any{"falsePositive": d.FalsePositive}, map[string]any{"falsePositive": in.FalsePositive, "note": in.Note, "rule": d.RuleName}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not mark the detection")
		return
	}
	d.FalsePositive, d.FPNote = in.FalsePositive, in.Note
	platform.JSON(w, 200, d)
}

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read rules")
		return
	}
	list, err := m.readRules(ctx, sc, "")
	if err != nil {
		platform.Error(w, 500, "Could not read rules")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) ruleByID(w http.ResponseWriter, r *http.Request) (Rule, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := r.PathValue("id")
	if !uuidLike(id) {
		platform.Error(w, 404, "No such rule")
		return Rule{}, false
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the rule")
		return Rule{}, false
	}
	list, err := m.readRules(ctx, sc, id)
	if err != nil {
		platform.Error(w, 500, "Could not read the rule")
		return Rule{}, false
	}
	if len(list) == 0 {
		platform.Error(w, 404, "No such rule")
		return Rule{}, false
	}
	rule := list[0]
	_ = m.DB.QueryRow(ctx, `SELECT origin_text FROM sec_rules WHERE id::text=$1`, id).Scan(&rule.OriginText)
	return rule, true
}

func uuidLike(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (m *Module) getRule(w http.ResponseWriter, r *http.Request) {
	if rule, ok := m.ruleByID(w, r); ok {
		platform.JSON(w, 200, rule)
	}
}

// checkInput validates a rule and who may write it.
func (m *Module) checkInput(w http.ResponseWriter, r *http.Request, in *RuleInput) bool {
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return false
	}
	if in.Definition.Source == "audit" && !realAdmin(r.Context(), platform.CurrentUser(r)) {
		platform.Error(w, 403, "Rules over the audit trail need an administrator")
		return false
	}
	return true
}

func ruleJSON(in RuleInput) []byte {
	in.OriginText = ""
	b, _ := json.Marshal(in)
	return b
}

func (m *Module) createRule(w http.ResponseWriter, r *http.Request) {
	u, ok := m.requireManage(w, r)
	if !ok {
		return
	}
	var in RuleInput
	if !decode(w, r, maxBody+maxSigmaBytes, &in) {
		return
	}
	if in.Origin == "starter" {
		in.Origin = "native"
	}
	if !m.checkInput(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := platform.ID()
	tags, _ := json.Marshal(in.Tags)
	refs, _ := json.Marshal(in.References)
	def, _ := json.Marshal(in.Definition)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	defer tx.Rollback(ctx)
	now := m.now()
	var enabledAt any
	if in.Status == "enabled" {
		enabledAt = now
	}
	if _, err = tx.Exec(ctx, `INSERT INTO sec_rules(id,name,description,severity,status,tags,refs,definition,alert,origin,sigma_id,author,license,origin_text,created_at,created_by,updated_at,updated_by,enabled_at,case_mode)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$15,$16,$17,$18)`, id, in.Name, in.Description, in.Severity, in.Status, tags, refs, def, in.Alert,
		in.Origin, in.SigmaID, in.Author, in.License, in.OriginText, now, actor(u), enabledAt, in.Case); err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO sec_rule_versions(rule_id,version,rule,saved_at,saved_by) VALUES($1,1,$2,$3,$4)`, id, ruleJSON(in), now, actor(u)); err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "detections.rule.create", id, "success", nil, map[string]any{"name": in.Name, "status": in.Status, "source": in.Definition.Source, "origin": in.Origin}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	r.SetPathValue("id", id)
	if rule, ok := m.ruleByID(w, r); ok {
		platform.JSON(w, 201, rule)
	}
}

func (m *Module) saveRule(w http.ResponseWriter, r *http.Request) {
	u, ok := m.requireManage(w, r)
	if !ok {
		return
	}
	old, ok := m.ruleByID(w, r)
	if !ok {
		return
	}
	var in RuleInput
	if !decode(w, r, maxBody+maxSigmaBytes, &in) {
		return
	}
	// Origin and attribution stay as imported.
	in.Origin, in.SigmaID, in.Author, in.License = old.Origin, old.SigmaID, old.Author, old.License
	if in.OriginText == "" {
		in.OriginText = old.OriginText
	}
	if !m.checkInput(w, r, &in) {
		return
	}
	if old.Definition.Source == "audit" && !realAdmin(r.Context(), u) {
		platform.Error(w, 403, "Rules over the audit trail need an administrator")
		return
	}
	m.write(w, r, old, in)
}

// write saves a new version of a rule, refusing a stale one.
func (m *Module) write(w http.ResponseWriter, r *http.Request, old Rule, in RuleInput) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	tags, _ := json.Marshal(in.Tags)
	refs, _ := json.Marshal(in.References)
	def, _ := json.Marshal(in.Definition)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	defer tx.Rollback(ctx)
	now := m.now()
	var version int
	err = tx.QueryRow(ctx, `UPDATE sec_rules SET name=$3,description=$4,severity=$5,status=$6,tags=$7,refs=$8,definition=$9,alert=$10,origin_text=$11,
 version=version+1,updated_at=$12,updated_by=$13,
 enabled_at=CASE WHEN $6='enabled' AND status<>'enabled' THEN $12 ELSE enabled_at END,
 learned_at=CASE WHEN definition<>$9::jsonb THEN NULL ELSE learned_at END,
 last_error=CASE WHEN $6<>'enabled' THEN '' ELSE last_error END, case_mode=$14
 WHERE id::text=$1 AND version=$2 RETURNING version`, old.ID, in.Version, in.Name, in.Description, in.Severity, in.Status, tags, refs, def, in.Alert, in.OriginText, now, actor(u), in.Case).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The rule changed since you opened it; reload and try again")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO sec_rule_versions(rule_id,version,rule,saved_at,saved_by) VALUES($1,$2,$3,$4,$5)`, old.ID, version, ruleJSON(in), now, actor(u)); err != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	var keys []string
	defChanged := string(mustJSON(old.Definition)) != string(def)
	if in.Status != "enabled" || defChanged {
		// Open hits of the old rule are closed: new ones follow the new
		// definition.
		if keys, err = m.closeRule(ctx, tx, old.ID, ""); err != nil {
			platform.Error(w, 500, "Could not save the rule")
			return
		}
	}
	if defChanged {
		if _, err = tx.Exec(ctx, `DELETE FROM sec_rule_seen WHERE rule_id::text=$1`, old.ID); err != nil {
			platform.Error(w, 500, "Could not save the rule")
			return
		}
	}
	before := map[string]any{"name": old.Name, "status": old.Status, "severity": old.Severity, "version": old.Version}
	after := map[string]any{"name": in.Name, "status": in.Status, "severity": in.Severity, "version": version, "definitionChanged": defChanged}
	if err = platform.AuditTx(ctx, tx, r, "detections.rule.save", old.ID, "success", before, after); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	m.resolveAll(ctx, keys, "The rule changed")
	if rule, ok := m.ruleByID(w, r); ok {
		platform.JSON(w, 200, rule)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// StatusInput enables, disables or drafts a rule.
type StatusInput struct {
	Status  string `json:"status"`
	Version int    `json:"version"`
}

func (m *Module) setStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := m.requireManage(w, r)
	if !ok {
		return
	}
	old, ok := m.ruleByID(w, r)
	if !ok {
		return
	}
	var in StatusInput
	if !decode(w, r, 4<<10, &in) {
		return
	}
	if !contains(Statuses, in.Status) {
		platform.Error(w, 400, "The status is draft, enabled or disabled")
		return
	}
	if old.Definition.Source == "audit" && !realAdmin(r.Context(), u) {
		platform.Error(w, 403, "Rules over the audit trail need an administrator")
		return
	}
	if in.Status == "enabled" {
		if _, err := compile(old.Definition); err != nil {
			platform.Error(w, 400, "The rule does not compile: "+err.Error())
			return
		}
	}
	next := old.RuleInput
	next.Status, next.Version = in.Status, in.Version
	m.write(w, r, old, next)
}

// RuleVersion is a saved version of a rule.
type RuleVersion struct {
	Version int       `json:"version"`
	Rule    RuleInput `json:"rule"`
	SavedAt time.Time `json:"savedAt"`
	SavedBy string    `json:"savedBy"`
}

func (m *Module) ruleVersions(w http.ResponseWriter, r *http.Request) {
	rule, ok := m.ruleByID(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT version,rule,saved_at,saved_by FROM sec_rule_versions WHERE rule_id::text=$1 ORDER BY version DESC LIMIT 100`, rule.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the versions")
		return
	}
	defer rows.Close()
	out := []RuleVersion{}
	for rows.Next() {
		var v RuleVersion
		var raw []byte
		if rows.Scan(&v.Version, &raw, &v.SavedAt, &v.SavedBy) == nil {
			_ = json.Unmarshal(raw, &v.Rule)
			v.Rule.normalize()
			out = append(out, v)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) listSuppressions(w http.ResponseWriter, r *http.Request) {
	rule, ok := m.ruleByID(w, r)
	if !ok {
		return
	}
	list, err := m.suppressions(r.Context(), rule.ID, false)
	if err != nil {
		platform.Error(w, 500, "Could not read suppressions")
		return
	}
	platform.JSON(w, 200, list)
}

// SuppressionInput adds a suppression.
type SuppressionInput struct {
	Condition string `json:"condition"`
	Reason    string `json:"reason"`
	// Hours is how long it lasts: 1-2160 (90 days).
	Hours int `json:"hours"`
}

func (m *Module) addSuppression(w http.ResponseWriter, r *http.Request) {
	u, ok := m.requireManage(w, r)
	if !ok {
		return
	}
	rule, ok := m.ruleByID(w, r)
	if !ok {
		return
	}
	var in SuppressionInput
	if !decode(w, r, 16<<10, &in) {
		return
	}
	in.Condition, in.Reason = strings.TrimSpace(in.Condition), strings.TrimSpace(in.Reason)
	switch {
	case in.Condition == "":
		platform.Error(w, 400, "A suppression needs a condition")
		return
	case in.Reason == "" || len(in.Reason) > 500:
		platform.Error(w, 400, "A suppression needs a reason of up to 500 characters")
		return
	case in.Hours < 1 || in.Hours > 2160:
		platform.Error(w, 400, "A suppression lasts 1 hour to 90 days")
		return
	}
	n, err := Parse(in.Condition)
	if err == nil {
		_, err = Compile(rule.Definition.Source, n)
	}
	if err != nil {
		platform.Error(w, 400, "Condition: "+err.Error())
		return
	}
	in.Condition = n.String()
	if len(in.Condition) > maxQueryBytes {
		platform.Error(w, 400, "The condition is too long")
		return
	}
	ctx := r.Context()
	id := platform.ID()
	now := m.now()
	s := Suppression{ID: id, RuleID: rule.ID, Condition: in.Condition, Reason: in.Reason, ExpiresAt: now.Add(time.Duration(in.Hours) * time.Hour), CreatedAt: now, CreatedBy: actor(u), Active: true}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not add the suppression")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO sec_suppressions(id,rule_id,condition,reason,expires_at,created_at,created_by) VALUES($1,$2::uuid,$3,$4,$5,$6,$7)`,
		s.ID, s.RuleID, s.Condition, s.Reason, s.ExpiresAt, s.CreatedAt, s.CreatedBy); err != nil {
		platform.Error(w, 500, "Could not add the suppression")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "detections.suppression.add", rule.ID, "success", nil, map[string]any{"rule": rule.Name, "condition": s.Condition, "reason": s.Reason, "expiresAt": s.ExpiresAt}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not add the suppression")
		return
	}
	platform.JSON(w, 201, s)
}

func (m *Module) endSuppression(w http.ResponseWriter, r *http.Request) {
	u, ok := m.requireManage(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if !uuidLike(id) {
		platform.Error(w, 404, "No such suppression")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not end the suppression")
		return
	}
	defer tx.Rollback(ctx)
	var rule, source string
	err = tx.QueryRow(ctx, `UPDATE sec_suppressions s SET ended_at=$2,ended_by=$3 FROM sec_rules r WHERE r.id=s.rule_id AND s.id::text=$1 AND s.ended_at IS NULL
 RETURNING s.rule_id::text, r.definition->>'source'`, id, m.now(), actor(u)).Scan(&rule, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "No such suppression, or it has ended")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not end the suppression")
		return
	}
	if source == "audit" && !realAdmin(ctx, u) {
		platform.Error(w, 403, "Rules over the audit trail need an administrator")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "detections.suppression.end", rule, "success", nil, map[string]any{"suppression": id}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not end the suppression")
		return
	}
	w.WriteHeader(204)
}

func (m *Module) testRule(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in TestInput
	if !decode(w, r, maxBody, &in) {
		return
	}
	if in.Hours < 0 || in.Hours > 168 {
		platform.Error(w, 400, "Test over 1-168 hours")
		return
	}
	in.Definition.normalize()
	if in.Definition.Source == "audit" && !realAdmin(ctx, u) {
		platform.Error(w, 403, "Rules over the audit trail need an administrator")
		return
	}
	if !m.available(in.Definition.Source) {
		platform.Error(w, 400, errNoLogs.Error())
		return
	}
	if in.RuleID != "" && !uuidLike(in.RuleID) {
		platform.Error(w, 400, "Unknown rule")
		return
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not test the rule")
		return
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := m.test(c, sc, in)
	if err != nil {
		if c.Err() != nil {
			platform.Error(w, 504, "The test took longer than 20 seconds; test fewer hours or narrow the condition")
			return
		}
		if _, cerr := compile(in.Definition); cerr != nil {
			platform.Error(w, 400, cerr.Error())
			return
		}
		platform.Error(w, 500, "Could not test the rule")
		return
	}
	platform.JSON(w, 200, res)
}

// SigmaInput is a Sigma rule to convert.
type SigmaInput struct {
	YAML string `json:"yaml"`
}

func (m *Module) convertSigma(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.requireManage(w, r); !ok {
		return
	}
	var in SigmaInput
	if !decode(w, r, maxSigmaBytes+4096, &in) {
		return
	}
	res, err := ConvertSigma(in.YAML)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

// SourceFields are a source's fields, for the editor.
type SourceFields struct {
	Source    string  `json:"source"`
	Available bool    `json:"available"`
	Fields    []Field `json:"fields"`
}

func (m *Module) fields(w http.ResponseWriter, r *http.Request) {
	out := []SourceFields{}
	for _, s := range Sources {
		out = append(out, SourceFields{Source: s, Available: m.available(s), Fields: catalogs[s]})
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.forgetSettings()
	s, err := m.Settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the detection settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !decode(w, r, 8<<10, &in) {
		return
	}
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the detection settings")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secanalytics.settings'))`); err != nil {
		platform.Error(w, 500, "Could not save the detection settings")
		return
	}
	before, err := readSettings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the detection settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The detection settings changed since you opened them; reload and try again")
		return
	}
	in.Version++
	if _, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES('secanalytics',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the detection settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "detections.settings", "secanalytics", "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the detection settings")
		return
	}
	m.forgetSettings()
	platform.JSON(w, 200, in)
}
