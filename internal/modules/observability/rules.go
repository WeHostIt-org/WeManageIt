package observability

// Alert and recording rules (§2.6, §6.6): model, validation, storage and
// the rules API. Silences, SLOs, annotations and correlations have files
// of their own; registerRules mounts all of their routes.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/grafana"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
	"wemanageit/internal/telemetry/sources"
)

func (m *Module) registerRules(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/observe/rules", m.listRules)
	mux.HandleFunc("POST /api/observe/rules", m.createRule)
	mux.HandleFunc("POST /api/observe/rules/preview", m.previewRule)
	mux.HandleFunc("POST /api/observe/rules/import", m.importRules)
	mux.HandleFunc("POST /api/observe/rules/from-threshold", m.ruleFromThresholdHTTP)
	mux.HandleFunc("GET /api/observe/rules/{uid}", m.getRule)
	mux.HandleFunc("PUT /api/observe/rules/{uid}", m.updateRule)
	mux.HandleFunc("DELETE /api/observe/rules/{uid}", m.deleteRule)
	mux.HandleFunc("POST /api/observe/rules/{uid}/pause", m.pauseRule(true))
	mux.HandleFunc("POST /api/observe/rules/{uid}/resume", m.pauseRule(false))
	mux.HandleFunc("GET /api/observe/rules/{uid}/state", m.ruleState)
	mux.HandleFunc("GET /api/observe/rules/{uid}/history", m.ruleHistory)

	mux.HandleFunc("GET /api/observe/silences", m.listSilences)
	mux.HandleFunc("POST /api/observe/silences", m.createSilence)
	mux.HandleFunc("PUT /api/observe/silences/{id}", m.updateSilence)
	mux.HandleFunc("DELETE /api/observe/silences/{id}", m.expireSilence)

	mux.HandleFunc("GET /api/observe/slos", m.listSLOs)
	mux.HandleFunc("POST /api/observe/slos", m.createSLO)
	mux.HandleFunc("GET /api/observe/slos/{id}", m.getSLO)
	mux.HandleFunc("PUT /api/observe/slos/{id}", m.updateSLO)
	mux.HandleFunc("DELETE /api/observe/slos/{id}", m.deleteSLO)
	mux.HandleFunc("GET /api/observe/slos/{id}/report", m.sloReport)
	mux.HandleFunc("GET /api/observe/slos/{id}/exclusions", m.listSLOExclusions)
	mux.HandleFunc("POST /api/observe/slos/{id}/exclusions", m.addSLOExclusion)
	mux.HandleFunc("DELETE /api/observe/slos/{id}/exclusions/{exclusion}", m.removeSLOExclusion)
	mux.HandleFunc("GET /api/observe/slo-breaches", m.listSLOBreaches)
	mux.HandleFunc("GET /api/observe/slo-reports", m.serviceLevelReport)

	mux.HandleFunc("GET /api/observe/annotations", m.listAnnotations)
	mux.HandleFunc("POST /api/observe/annotations", m.createAnnotation)
	mux.HandleFunc("PUT /api/observe/annotations/{id}", m.updateAnnotation)
	mux.HandleFunc("DELETE /api/observe/annotations/{id}", m.deleteAnnotation)

	mux.HandleFunc("GET /api/observe/correlations", m.listCorrelations)
	mux.HandleFunc("POST /api/observe/correlations", m.createCorrelation)
	mux.HandleFunc("PUT /api/observe/correlations/{id}", m.updateCorrelation)
	mux.HandleFunc("DELETE /api/observe/correlations/{id}", m.deleteCorrelation)
}

// signedIn requires a signed-in caller (read routes).
func signedIn(w http.ResponseWriter, r *http.Request) bool {
	if user(r).ID == "" {
		platform.Error(w, 401, "Sign in first")
		return false
	}
	return true
}

// canWriteRules requires observability.write (operator and above).
func canWriteRules(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin", "operator")
}

// ---- model ----

// Duration reads "5m", "1h30m" or a number of seconds, and writes "5m".
type Duration int

func (d *Duration) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == `""` {
		*d = 0
		return nil
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		*d = Duration(n)
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		return err
	}
	if str == "0" {
		*d = 0
		return nil
	}
	v, err := promql.ParseDuration(str)
	if err != nil {
		if v2, err2 := time.ParseDuration(str); err2 == nil {
			v = v2
		} else {
			return fmt.Errorf("%q is not a duration", str)
		}
	}
	*d = Duration(v / time.Second)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(formatSeconds(int(d))) }

func formatSeconds(s int) string {
	if s <= 0 {
		return "0s"
	}
	var b strings.Builder
	for _, u := range []struct {
		n int
		s string
	}{{86400, "d"}, {3600, "h"}, {60, "m"}, {1, "s"}} {
		if s >= u.n {
			fmt.Fprintf(&b, "%d%s", s/u.n, u.s)
			s %= u.n
		}
	}
	return b.String()
}

// RuleGroupRef is a rule's group: the folder and evaluation interval.
type RuleGroupRef struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	FolderID        string `json:"folderId"`
	IntervalSeconds int    `json:"intervalSeconds"`
}

// RecordSpec is a recording rule's output.
type RecordSpec struct {
	Metric string `json:"metric"`
	From   string `json:"from"`
}

// RuleInput creates or replaces a rule.
type RuleInput struct {
	Title         string            `json:"title"`
	Kind          string            `json:"kind"`
	Group         RuleGroupRef      `json:"group"`
	Queries       []json.RawMessage `json:"queries"`
	Condition     string            `json:"condition"`
	ConditionMode string            `json:"conditionMode,omitempty"` // "" or presence
	For           Duration          `json:"for"`
	KeepFiringFor Duration          `json:"keepFiringFor"`
	NoDataState   string            `json:"noDataState"`
	ExecErrState  string            `json:"execErrState"`
	Labels        map[string]string `json:"labels"`
	Annotations   map[string]string `json:"annotations"`
	Record        *RecordSpec       `json:"record,omitempty"`
	Paused        bool              `json:"paused"`
	MuteWindows   []string          `json:"muteWindows"`
	DashboardUID  string            `json:"dashboardUid"`
	PanelID       string            `json:"panelId"`
	Version       int               `json:"version,omitempty"`
}

// Rule is a rule as the API shows it.
type Rule struct {
	UID string `json:"uid"`
	RuleInput
	SLOID          string         `json:"sloId,omitempty"`
	Provisioned    string         `json:"provisionedFrom,omitempty"`
	State          map[string]int `json:"state"`
	Health         string         `json:"health"`
	LastEval       *time.Time     `json:"lastEval"`
	LastError      string         `json:"lastError"`
	LastDurationMs int            `json:"lastDurationMs"`
	UpdatedBy      string         `json:"updatedBy"`
	UpdatedAt      time.Time      `json:"updatedAt"`
	// Covers is the reach the rule evaluates with: the last editor's.
	Covers RuleCoverage `json:"covers"`
}

// RuleCoverage tells the editor which environments a rule reads.
type RuleCoverage struct {
	All          bool     `json:"all"`
	Environments []string `json:"environments"`
	Instance     bool     `json:"instance"`
	Sources      []string `json:"sources"`
}

// ruleScope is the editor's reach at save time (§6.6), stored in
// obs_rules.scope; the evaluator reads with it.
type ruleScope struct {
	Metrics    promql.Scope `json:"metrics"`
	Logs       promql.Scope `json:"logs"`
	Sources    []string     `json:"sources"`
	EditorID   string       `json:"editorId"`
	EditorRole string       `json:"editorRole"`
	// ConditionMode is the rule's condition mode (no column of its own).
	ConditionMode string `json:"conditionMode,omitempty"`
}

// ruleQuery is one parsed query or expression.
type ruleQuery struct {
	RefID    string
	UID      string
	From, To int64 // seconds before now
	Raw      json.RawMessage
	Expr     *exprSpec
}

// storedRule is a rule with what the evaluator needs.
type storedRule struct {
	Rule
	id      string
	groupID string
	scope   ruleScope
	queries []ruleQuery
}

var (
	refIDRe      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,19}$`)
	labelNameRe  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	metricNameRe = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
)

// errRule is a validation or state error with its HTTP status.
type errRule struct {
	status int
	msg    string
}

func (e *errRule) Error() string { return e.msg }

func badRule(format string, a ...any) error { return &errRule{400, fmt.Sprintf(format, a...)} }

func writeRuleErr(w http.ResponseWriter, err error) {
	var re *errRule
	switch {
	case errors.As(err, &re):
		platform.Error(w, re.status, re.msg)
	case notFound(err):
		platform.Error(w, 404, "Not found")
	default:
		platform.Error(w, 500, "The rule could not be saved")
	}
}

// normalizeQuery turns Grafana's provisioning shape ({refId,
// datasourceUid, relativeTimeRange, model}) into the flat target shape
// ({refId, datasource:{uid}, relativeTimeRange, ...model}).
func normalizeQuery(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, errors.New("a query cannot be read")
	}
	if model, ok := m["model"].(map[string]any); ok {
		flat := map[string]any{}
		for k, v := range model {
			flat[k] = v
		}
		for _, k := range []string{"refId", "relativeTimeRange", "queryType"} {
			if v, ok := m[k]; ok {
				flat[k] = v
			}
		}
		if uid, ok := m["datasourceUid"].(string); ok {
			flat["datasource"] = map[string]any{"uid": uid}
		}
		m = flat
	}
	if uid, ok := m["datasourceUid"].(string); ok {
		if _, has := m["datasource"]; !has {
			m["datasource"] = map[string]any{"uid": uid}
		}
		delete(m, "datasourceUid")
	}
	if ds, ok := m["datasource"].(map[string]any); ok {
		if uid, _ := ds["uid"].(string); uid == "-100" || uid == "__expr__" || ds["type"] == "__expr__" {
			m["datasource"] = map[string]any{"uid": exprDatasource, "type": exprDatasource}
		}
	}
	return json.Marshal(m)
}

// parseQueries parses and checks a rule's queries (no data source access).
func parseQueries(raw []json.RawMessage) ([]ruleQuery, error) {
	if len(raw) == 0 {
		return nil, badRule("Add at least one query")
	}
	if len(raw) > 26 {
		return nil, badRule("At most 26 queries and expressions per rule")
	}
	var out []ruleQuery
	seen := map[string]bool{}
	for i, q := range raw {
		norm, err := normalizeQuery(q)
		if err != nil {
			return nil, badRule("query %d: %v", i+1, err)
		}
		var t struct {
			RefID      string `json:"refId"`
			Datasource struct {
				UID string `json:"uid"`
			} `json:"datasource"`
			RelativeTimeRange struct {
				From int64 `json:"from"`
				To   int64 `json:"to"`
			} `json:"relativeTimeRange"`
		}
		_ = json.Unmarshal(norm, &t)
		if !refIDRe.MatchString(t.RefID) {
			return nil, badRule("query %d: refId %q must start with a letter (letters, digits, _)", i+1, t.RefID)
		}
		if seen[t.RefID] {
			return nil, badRule("refId %s is used twice", t.RefID)
		}
		seen[t.RefID] = true
		rq := ruleQuery{RefID: t.RefID, UID: t.Datasource.UID, From: t.RelativeTimeRange.From, To: t.RelativeTimeRange.To, Raw: norm}
		if rq.UID == "" || rq.UID == "default" {
			rq.UID = query.UIDMetrics
		}
		if rq.UID == exprDatasource {
			e, err := parseExpr(norm)
			if err != nil {
				return nil, badRule("%s: %v", t.RefID, err)
			}
			rq.Expr = e
		} else {
			if rq.From == 0 && rq.To == 0 {
				rq.From = 600
			}
			if rq.From < rq.To || rq.To < 0 {
				return nil, badRule("%s: the time range must start before it ends", t.RefID)
			}
			if rq.From > 31*86400 {
				return nil, badRule("%s: the time range may reach back at most 31 days", t.RefID)
			}
			if err := checkQueryText(rq); err != nil {
				return nil, badRule("%s: %v", t.RefID, err)
			}
		}
		out = append(out, rq)
	}
	refs := map[string][]string{}
	data := map[string]bool{}
	for _, q := range out {
		if q.Expr == nil {
			data[q.RefID] = true
		} else {
			refs[q.RefID] = q.Expr.refs()
		}
	}
	if _, err := orderExpressions(refs, data); err != nil {
		return nil, badRule("%v", err)
	}
	return out, nil
}

// checkQueryText parses WeManageIt queries with their own parsers.
func checkQueryText(q ruleQuery) error {
	var t struct {
		Expr  string `json:"expr"`
		Query string `json:"query"`
	}
	_ = json.Unmarshal(q.Raw, &t)
	switch q.UID {
	case query.UIDMetrics:
		if strings.TrimSpace(t.Expr) == "" {
			return errors.New("enter a PromQL expression")
		}
		if _, err := promql.Parse(stripMacros(t.Expr)); err != nil {
			return err
		}
	case query.UIDLogs:
		text := t.Expr
		if text == "" {
			text = t.Query
		}
		parsed, err := logql.Parse(stripMacros(text))
		if err != nil {
			return err
		}
		if !parsed.IsMetric() {
			return errors.New("alerting on logs needs a metric query such as count_over_time({app=\"web\"} |= \"error\" [5m])")
		}
	case query.UIDInventory, query.UIDAnnotations:
		return errors.New("this data source cannot be used in rules")
	}
	return nil
}

var macroRe = regexp.MustCompile(`\$\{?__(rate_interval|interval|range|window)\}?`)

// stripMacros replaces interval macros so the text parses.
func stripMacros(s string) string { return macroRe.ReplaceAllString(s, "5m") }

var validNoData = map[string]bool{"NoData": true, "Alerting": true, "OK": true, "KeepLast": true}
var validExecErr = map[string]bool{"Error": true, "Alerting": true, "OK": true, "KeepLast": true}

// checkRule validates the parts of a rule that need no database.
func checkRule(in *RuleInput) ([]ruleQuery, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || len(in.Title) > 190 {
		return nil, badRule("title: 1 to 190 characters")
	}
	if in.Kind == "" {
		in.Kind = "alert"
	}
	if in.Kind != "alert" && in.Kind != "record" {
		return nil, badRule("kind must be alert or record")
	}
	in.Group.Name = strings.TrimSpace(in.Group.Name)
	if in.Group.Name == "" || len(in.Group.Name) > 190 {
		return nil, badRule("group: 1 to 190 characters")
	}
	if in.Group.IntervalSeconds == 0 {
		in.Group.IntervalSeconds = 60
	}
	if in.Group.IntervalSeconds < 10 || in.Group.IntervalSeconds > 86400 {
		return nil, badRule("The evaluation interval must be between 10 s and 24 h")
	}
	if in.Group.FolderID != "" {
		if _, err := uuid.Parse(in.Group.FolderID); err != nil {
			return nil, badRule("folderId is not a folder ID")
		}
	}
	qs, err := parseQueries(in.Queries)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, q := range qs {
		known[q.RefID] = true
	}
	if in.Condition == "" && len(qs) > 0 {
		in.Condition = qs[len(qs)-1].RefID
	}
	if !known[in.Condition] {
		return nil, badRule("condition %q is not one of the rule's queries", in.Condition)
	}
	switch in.ConditionMode {
	case "", "presence":
	default:
		return nil, badRule("conditionMode must be empty or presence")
	}
	if in.NoDataState == "" {
		in.NoDataState = "NoData"
	}
	if in.ExecErrState == "" {
		in.ExecErrState = "Error"
	}
	if !validNoData[in.NoDataState] {
		return nil, badRule("noDataState must be NoData, Alerting, OK or KeepLast")
	}
	if !validExecErr[in.ExecErrState] {
		return nil, badRule("execErrState must be Error, Alerting, OK or KeepLast")
	}
	if in.For < 0 || in.For > 86400*7 || in.KeepFiringFor < 0 || in.KeepFiringFor > 86400*7 {
		return nil, badRule("for and keepFiringFor: at most 7 days")
	}
	if in.Kind == "record" {
		if in.Record == nil || !metricNameRe.MatchString(in.Record.Metric) {
			return nil, badRule("record.metric must be a metric name")
		}
		if in.Record.From == "" {
			in.Record.From = in.Condition
		}
		if !known[in.Record.From] {
			return nil, badRule("record.from %q is not one of the rule's queries", in.Record.From)
		}
	} else {
		in.Record = nil
	}
	if in.Labels == nil {
		in.Labels = map[string]string{}
	}
	if in.Annotations == nil {
		in.Annotations = map[string]string{}
	}
	if len(in.Labels) > 64 || len(in.Annotations) > 64 {
		return nil, badRule("At most 64 labels and 64 annotations")
	}
	for k, v := range in.Labels {
		if !labelNameRe.MatchString(k) || strings.HasPrefix(k, "__") {
			return nil, badRule("label %q is not a valid label name", k)
		}
		if model.Reserved(k) {
			return nil, badRule("label %s is reserved", k)
		}
		if len(v) > 1024 {
			return nil, badRule("label %s: at most 1024 characters", k)
		}
	}
	if in.Kind == "alert" {
		if s := in.Labels["severity"]; s != "" && s != "critical" && s != "warning" && s != "info" {
			return nil, badRule("the severity label must be critical, warning or info")
		}
	}
	for k, v := range in.Annotations {
		if !labelNameRe.MatchString(k) || len(v) > 8192 {
			return nil, badRule("annotation %q: a name and at most 8192 characters", k)
		}
	}
	for _, id := range in.MuteWindows {
		if _, err := uuid.Parse(id); err != nil {
			return nil, badRule("muteWindows holds %q, which is not a maintenance window ID", id)
		}
	}
	if in.MuteWindows == nil {
		in.MuteWindows = []string{}
	}
	return qs, nil
}

// scopeForSave builds the editor's reach and checks the external sources
// the rule reads.
func (m *Module) scopeForSave(r *http.Request, in RuleInput, qs []ruleQuery) (ruleScope, error) {
	sc := ruleScope{EditorID: user(r).ID, EditorRole: user(r).Role, ConditionMode: in.ConditionMode, Sources: []string{}}
	var err error
	if sc.Metrics, err = query.ScopeFor(r, m.DB, false); err != nil {
		return sc, err
	}
	if sc.Logs, err = query.ScopeFor(r, m.DB, true); err != nil {
		return sc, err
	}
	for _, q := range qs {
		if q.Expr != nil || strings.HasPrefix(q.UID, "wmi-") {
			continue
		}
		s, err := m.source(r.Context(), q.UID)
		if err != nil {
			if notFound(err) {
				return sc, badRule("%s: data source %q not found", q.RefID, q.UID)
			}
			return sc, err
		}
		if !m.canQuery(r.Context(), user(r), s) {
			return sc, &errRule{403, fmt.Sprintf("%s: the data source %s is not available to you", q.RefID, s.Name)}
		}
		if k, ok := m.kindOf(r.Context(), q.UID); ok && !k.Caps.Alerting && !k.Caps.Metrics {
			return sc, badRule("%s: %s cannot be used for alerting", q.RefID, k.Name)
		}
		if !contains(sc.Sources, s.UID) {
			sc.Sources = append(sc.Sources, s.UID)
		}
	}
	return sc, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func newRuleUID() string { return strings.ReplaceAll(uuid.NewString(), "-", "")[:14] }

// ensureGroup finds or creates a rule group and sets its interval.
func ensureGroup(ctx context.Context, tx pgx.Tx, g RuleGroupRef) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM obs_rule_groups WHERE name=$1 AND folder_id IS NOT DISTINCT FROM $2::uuid`, g.Name, nullable(g.FolderID)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id = uuid.NewString()
		_, err = tx.Exec(ctx, `INSERT INTO obs_rule_groups(id, folder_id, name, interval_s) VALUES($1,$2::uuid,$3,$4)`, id, nullable(g.FolderID), g.Name, g.IntervalSeconds)
		return id, err
	}
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `UPDATE obs_rule_groups SET interval_s=$2 WHERE id=$1`, id, g.IntervalSeconds)
	return id, err
}

func dropEmptyGroups(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `DELETE FROM obs_rule_groups g WHERE NOT EXISTS (SELECT 1 FROM obs_rules r WHERE r.group_id=g.id)`)
	return err
}

// saveOpts are set by SLO generation and imports.
type saveOpts struct {
	sloID       string
	provisioned string
	tx          pgx.Tx // run inside this transaction
	allowSLO    bool   // may replace an SLO-managed rule
	// metrics replaces the editor's reach for a rule that reads only what
	// WeManageIt recorded about the SLO it belongs to.
	metrics *promql.Scope
}

// saveRule validates and stores a rule; uid "" creates one.
func (m *Module) saveRule(r *http.Request, uid string, in RuleInput, o saveOpts) (*Rule, error) {
	ctx := r.Context()
	qs, err := checkRule(&in)
	if err != nil {
		return nil, err
	}
	sc, err := m.scopeForSave(r, in, qs)
	if err != nil {
		return nil, err
	}
	if o.metrics != nil {
		sc.Metrics = *o.metrics
	}
	norm := make([]json.RawMessage, len(qs))
	for i, q := range qs {
		norm[i] = q.Raw
	}
	queriesJSON, _ := json.Marshal(norm)
	scopeJSON, _ := json.Marshal(sc)
	labelsJSON, _ := json.Marshal(in.Labels)
	annJSON, _ := json.Marshal(in.Annotations)
	var recordJSON []byte
	if in.Record != nil {
		recordJSON, _ = json.Marshal(in.Record)
	}
	tx := o.tx
	if tx == nil {
		if tx, err = m.DB.Begin(ctx); err != nil {
			return nil, err
		}
		defer tx.Rollback(ctx)
	}
	groupID, err := ensureGroup(ctx, tx, in.Group)
	if err != nil {
		return nil, err
	}
	by := user(r).Username
	if by == "" {
		by = user(r).ID
	}
	action := "observability.rule.create"
	if uid == "" {
		uid = newRuleUID()
		_, err = tx.Exec(ctx, `INSERT INTO obs_rules(id, uid, group_id, title, kind, queries, condition, for_s, keep_firing_s, no_data, exec_err, labels, annotations,
			record, paused, mute_windows, scope, dashboard_uid, panel_id, slo_id, provisioned_from, updated_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::uuid[],$17,$18,$19,$20::uuid,$21,$22)`,
			uuid.NewString(), uid, groupID, in.Title, in.Kind, queriesJSON, in.Condition, int(in.For), int(in.KeepFiringFor), in.NoDataState, in.ExecErrState,
			labelsJSON, annJSON, recordJSON, in.Paused, in.MuteWindows, scopeJSON, in.DashboardUID, in.PanelID, nullable(o.sloID), o.provisioned, by)
	} else {
		action = "observability.rule.update"
		var version int
		var slo *string
		var prov string
		if err := tx.QueryRow(ctx, `SELECT version, slo_id::text, provisioned_from FROM obs_rules WHERE uid=$1 FOR UPDATE`, uid).Scan(&version, &slo, &prov); err != nil {
			return nil, err
		}
		if prov != o.provisioned {
			return nil, &errRule{409, "This rule is provisioned from " + prov + "; change it there"}
		}
		if slo != nil && !o.allowSLO {
			return nil, &errRule{409, "This rule belongs to an SLO; change the SLO instead"}
		}
		if in.Version != 0 && in.Version != version {
			return nil, &errRule{409, "The rule was changed by someone else; reload it"}
		}
		_, err = tx.Exec(ctx, `UPDATE obs_rules SET group_id=$2, title=$3, kind=$4, queries=$5, condition=$6, for_s=$7, keep_firing_s=$8, no_data=$9, exec_err=$10,
			labels=$11, annotations=$12, record=$13, paused=$14, mute_windows=$15::uuid[], scope=$16, dashboard_uid=$17, panel_id=$18, updated_by=$19,
			provisioned_from=$20, updated_at=now(), version=version+1 WHERE uid=$1`,
			uid, groupID, in.Title, in.Kind, queriesJSON, in.Condition, int(in.For), int(in.KeepFiringFor), in.NoDataState, in.ExecErrState,
			labelsJSON, annJSON, recordJSON, in.Paused, in.MuteWindows, scopeJSON, in.DashboardUID, in.PanelID, by, o.provisioned)
	}
	if err != nil {
		var pe interface{ SQLState() string }
		if errors.As(err, &pe) && pe.SQLState() == "23505" {
			return nil, &errRule{409, "A rule with this ID already exists"}
		}
		return nil, err
	}
	if err := dropEmptyGroups(ctx, tx); err != nil {
		return nil, err
	}
	if o.tx == nil {
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
	}
	m.audit(r, action, "rule:"+uid, "success", map[string]any{"title": in.Title, "kind": in.Kind, "group": in.Group.Name, "folderId": in.Group.FolderID,
		"queries": len(qs), "sources": sc.Sources})
	if o.tx != nil {
		return &Rule{UID: uid, RuleInput: in}, nil
	}
	return m.loadRule(ctx, uid)
}

const ruleColumns = `r.id::text, r.uid, r.title, r.kind, r.queries, r.condition, r.for_s, r.keep_firing_s, r.no_data, r.exec_err, r.labels, r.annotations,
	r.record, r.paused, r.mute_windows::text[], r.scope, r.dashboard_uid, r.panel_id, coalesce(r.slo_id::text,''), r.provisioned_from, r.updated_by, r.updated_at,
	r.version, r.last_eval, r.last_error, r.last_duration_ms, g.id::text, g.name, coalesce(g.folder_id::text,''), g.interval_s,
	coalesce((SELECT jsonb_object_agg(state, n) FROM (SELECT state, count(*) n FROM obs_rule_state s WHERE s.rule_id=r.id GROUP BY state) x), '{}')`

func (m *Module) loadRules(ctx context.Context, where string, args ...any) ([]storedRule, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+ruleColumns+` FROM obs_rules r JOIN obs_rule_groups g ON g.id=r.group_id `+where+` ORDER BY g.name, r.title`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedRule
	for rows.Next() {
		var s storedRule
		var queries, labels, ann, record, scope, state []byte
		var forS, keepS int
		if err := rows.Scan(&s.id, &s.UID, &s.Title, &s.Kind, &queries, &s.Condition, &forS, &keepS, &s.NoDataState, &s.ExecErrState, &labels, &ann,
			&record, &s.Paused, &s.MuteWindows, &scope, &s.DashboardUID, &s.PanelID, &s.SLOID, &s.Provisioned, &s.UpdatedBy, &s.UpdatedAt,
			&s.Version, &s.LastEval, &s.LastError, &s.LastDurationMs, &s.groupID, &s.Group.Name, &s.Group.FolderID, &s.Group.IntervalSeconds, &state); err != nil {
			return nil, err
		}
		s.Group.ID = s.groupID
		s.For, s.KeepFiringFor = Duration(forS), Duration(keepS)
		_ = json.Unmarshal(queries, &s.Queries)
		_ = json.Unmarshal(labels, &s.Labels)
		_ = json.Unmarshal(ann, &s.Annotations)
		if len(record) > 0 && string(record) != "null" {
			s.Record = &RecordSpec{}
			_ = json.Unmarshal(record, s.Record)
		}
		_ = json.Unmarshal(scope, &s.scope)
		_ = json.Unmarshal(state, &s.State)
		s.ConditionMode = s.scope.ConditionMode
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		if s.Annotations == nil {
			s.Annotations = map[string]string{}
		}
		if s.MuteWindows == nil {
			s.MuteWindows = []string{}
		}
		s.queries, _ = parseQueries(s.Queries)
		s.Covers = RuleCoverage{All: s.scope.Metrics.All, Environments: s.scope.Metrics.Environments, Instance: s.scope.Metrics.Instance || s.scope.Metrics.All,
			Sources: s.scope.Sources}
		if s.Covers.Environments == nil {
			s.Covers.Environments = []string{}
		}
		if s.Covers.Sources == nil {
			s.Covers.Sources = []string{}
		}
		switch {
		case s.Paused:
			s.Health = "paused"
		case s.LastError != "":
			s.Health = "error"
		case s.LastEval == nil:
			s.Health = "unknown"
		case s.State["nodata"] > 0:
			s.Health = "nodata"
		default:
			s.Health = "ok"
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) loadRule(ctx context.Context, uid string) (*Rule, error) {
	list, err := m.loadRules(ctx, `WHERE r.uid=$1`, uid)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errNotFound
	}
	return &list[0].Rule, nil
}

// ---- handlers ----

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	q := r.URL.Query()
	where := `WHERE ($1='' OR g.folder_id::text=$1) AND ($2='' OR r.kind=$2) AND ($3='' OR r.title ILIKE '%'||$3||'%' OR g.name ILIKE '%'||$3||'%')
		AND ($4='' OR r.slo_id::text=$4)`
	list, err := m.loadRules(r.Context(), where, q.Get("folderId"), q.Get("kind"), q.Get("q"), q.Get("sloId"))
	if err != nil {
		platform.Error(w, 500, "Rules could not be read")
		return
	}
	// Folders are dashboard folders; until folder permissions exist the
	// folder is informational and every signed-in user may read rules.
	unseen, err := m.unseenSLOs(r, list)
	if err != nil {
		platform.Error(w, 500, "Rules could not be read")
		return
	}
	out := make([]Rule, 0, len(list))
	for _, s := range list {
		if !unseen[s.SLOID] {
			out = append(out, s.Rule)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getRule(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	rule, err := m.loadRule(r.Context(), r.PathValue("uid"))
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	if unseen, err := m.unseenSLOs(r, []storedRule{{Rule: *rule}}); err != nil || unseen[rule.SLOID] {
		platform.Error(w, 404, "Rule not found")
		return
	}
	platform.JSON(w, 200, rule)
}

// unseenSLOs are the SLOs behind the rules that the caller may not see,
// whose rules would name them.
func (m *Module) unseenSLOs(r *http.Request, rules []storedRule) (map[string]bool, error) {
	ids, unseen := []string{}, map[string]bool{}
	for _, s := range rules {
		if s.SLOID != "" && !unseen[s.SLOID] {
			ids, unseen[s.SLOID] = append(ids, s.SLOID), true
		}
	}
	if len(ids) == 0 {
		return unseen, nil
	}
	list, err := m.loadSLOs(r.Context(), `WHERE s.id::text=ANY($1)`, ids)
	if err == nil {
		list, err = m.forReader(r, list)
	}
	for _, s := range list {
		delete(unseen, s.ID)
	}
	return unseen, err
}

func (m *Module) createRule(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in RuleInput
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	rule, err := m.saveRule(r, "", in, saveOpts{})
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	platform.JSON(w, 201, rule)
}

func (m *Module) updateRule(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in RuleInput
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	rule, err := m.saveRule(r, r.PathValue("uid"), in, saveOpts{})
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	platform.JSON(w, 200, rule)
}

// resolveRaised resolves the alerts a rule's instances raised.
func (m *Module) resolveRaised(ctx context.Context, ruleID, title string) {
	rows, err := m.DB.Query(ctx, `SELECT fingerprint FROM obs_rule_state WHERE rule_id::text=$1 AND raised`, ruleID)
	if err != nil {
		return
	}
	var fps []string
	for rows.Next() {
		var fp string
		if rows.Scan(&fp) == nil {
			fps = append(fps, fp)
		}
	}
	rows.Close()
	for _, fp := range fps {
		if m.Resolve != nil {
			_ = m.Resolve(ctx, "obs:"+fp, "Resolved: "+title)
		}
	}
}

func (m *Module) deleteRule(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	ctx := r.Context()
	uid := r.PathValue("uid")
	var id, title, prov string
	var slo *string
	if err := m.DB.QueryRow(ctx, `SELECT id::text, title, slo_id::text, provisioned_from FROM obs_rules WHERE uid=$1`, uid).Scan(&id, &title, &slo, &prov); err != nil {
		writeRuleErr(w, err)
		return
	}
	if prov != "" {
		platform.Error(w, 409, "This rule is provisioned from "+prov+"; remove it there")
		return
	}
	if slo != nil {
		platform.Error(w, 409, "This rule belongs to an SLO; delete or change the SLO instead")
		return
	}
	m.resolveRaised(ctx, id, title)
	if _, err := m.DB.Exec(ctx, `DELETE FROM obs_rules WHERE id::text=$1`, id); err != nil {
		platform.Error(w, 500, "The rule could not be deleted")
		return
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM obs_rule_groups g WHERE NOT EXISTS (SELECT 1 FROM obs_rules r WHERE r.group_id=g.id)`)
	m.audit(r, "observability.rule.delete", "rule:"+uid, "success", map[string]any{"title": title})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) pauseRule(paused bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !canWriteRules(w, r) {
			return
		}
		ctx := r.Context()
		uid := r.PathValue("uid")
		var id, title string
		if err := m.DB.QueryRow(ctx, `UPDATE obs_rules SET paused=$2, version=version+1, updated_at=now() WHERE uid=$1 RETURNING id::text, title`, uid, paused).Scan(&id, &title); err != nil {
			writeRuleErr(w, err)
			return
		}
		action := "observability.rule.resume"
		if paused {
			action = "observability.rule.pause"
			// A paused rule raises nothing: resolve what it raised.
			m.resolveRaised(ctx, id, title)
			_, _ = m.DB.Exec(ctx, `DELETE FROM obs_rule_state WHERE rule_id::text=$1`, id)
		}
		m.audit(r, action, "rule:"+uid, "success", map[string]any{"title": title})
		rule, err := m.loadRule(ctx, uid)
		if err != nil {
			writeRuleErr(w, err)
			return
		}
		platform.JSON(w, 200, rule)
	}
}

// InstanceState is one alert instance.
type InstanceState struct {
	Fingerprint string            `json:"fingerprint"`
	Labels      map[string]string `json:"labels"`
	State       string            `json:"state"`
	Value       *float64          `json:"value"`
	StartedAt   time.Time         `json:"startedAt"`
	FiringAt    *time.Time        `json:"firingAt,omitempty"`
	LastEval    time.Time         `json:"lastEval"`
	Silenced    bool              `json:"silenced"`
	Raised      bool              `json:"raised"`
}

func (m *Module) ruleState(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT s.fingerprint, s.labels, s.state, s.value, s.started_at, s.firing_at, s.last_eval, s.silenced, s.raised
		FROM obs_rule_state s JOIN obs_rules r ON r.id=s.rule_id WHERE r.uid=$1 ORDER BY s.state, s.started_at`, r.PathValue("uid"))
	if err != nil {
		platform.Error(w, 500, "State could not be read")
		return
	}
	defer rows.Close()
	out := []InstanceState{}
	for rows.Next() {
		var s InstanceState
		var labels []byte
		if err := rows.Scan(&s.Fingerprint, &labels, &s.State, &s.Value, &s.StartedAt, &s.FiringAt, &s.LastEval, &s.Silenced, &s.Raised); err != nil {
			platform.Error(w, 500, "State could not be read")
			return
		}
		_ = json.Unmarshal(labels, &s.Labels)
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

// HistoryItem is one state transition.
type HistoryItem struct {
	Fingerprint string            `json:"fingerprint"`
	Labels      map[string]string `json:"labels"`
	From        string            `json:"from"`
	To          string            `json:"to"`
	Value       *float64          `json:"value"`
	At          time.Time         `json:"at"`
}

func (m *Module) ruleHistory(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT h.fingerprint, h.labels, h.from_state, h.to_state, h.value, h.at FROM obs_rule_history h
		JOIN obs_rules r ON r.id=h.rule_id WHERE r.uid=$1 AND ($2='' OR h.fingerprint=$2) ORDER BY h.at DESC, h.id DESC LIMIT 1000`,
		r.PathValue("uid"), r.URL.Query().Get("fingerprint"))
	if err != nil {
		platform.Error(w, 500, "History could not be read")
		return
	}
	defer rows.Close()
	out := []HistoryItem{}
	for rows.Next() {
		var h HistoryItem
		var labels []byte
		if err := rows.Scan(&h.Fingerprint, &labels, &h.From, &h.To, &h.Value, &h.At); err != nil {
			platform.Error(w, 500, "History could not be read")
			return
		}
		_ = json.Unmarshal(labels, &h.Labels)
		out = append(out, h)
	}
	platform.JSON(w, 200, out)
}

// previewRule evaluates an unsaved rule with the caller's reach.
func (m *Module) previewRule(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in struct {
		Rule RuleInput `json:"rule"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	rule := in.Rule
	if rule.Title == "" {
		rule.Title = "Preview"
	}
	if rule.Group.Name == "" {
		rule.Group.Name = "Preview"
	}
	qs, err := checkRule(&rule)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	sc, err := m.scopeForSave(r, rule, qs)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	release, err := m.limiter.acquire(user(r).ID)
	if err != nil {
		platform.Error(w, 429, err.Error())
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	now := time.Now()
	vals, frames, err := m.execRule(ctx, qs, sc, now, nil)
	type inst struct {
		Labels map[string]string `json:"labels"`
		State  string            `json:"state"`
		Value  *float64          `json:"value"`
	}
	out := struct {
		Instances []inst                   `json:"instances"`
		Frames    map[string][]model.Frame `json:"frames"`
		Error     string                   `json:"error,omitempty"`
	}{Instances: []inst{}, Frames: frames}
	if err != nil {
		out.Error = sources.Error(err).Error()
		platform.JSON(w, 200, out)
		return
	}
	for ref, v := range vals {
		if _, ok := out.Frames[ref]; !ok {
			out.Frames[ref] = valueFrames(ref, v)
		}
	}
	key := rule.Condition
	if rule.Kind == "record" {
		key = rule.Record.From
	}
	shown := displayValues(qs, key, vals)
	for _, ci := range conditionInstances(vals[key], rule.ConditionMode == "presence") {
		if v, ok := shown[labelKey(ci.Labels)]; ok {
			ci.Value = v
		}
		st := "normal"
		if ci.Firing {
			st = "firing"
		}
		if rule.Kind == "record" {
			st = "recorded"
		}
		labels := instanceLabels(ci.Labels, rule.Labels, rule.Title)
		out.Instances = append(out.Instances, inst{Labels: labels, State: st, Value: finite(ci.Value)})
	}
	sort.Slice(out.Instances, func(i, j int) bool { return labelKey(out.Instances[i].Labels) < labelKey(out.Instances[j].Labels) })
	platform.JSON(w, 200, out)
}

func finite(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

// valueFrames renders an expression result as frames.
func valueFrames(ref string, v evValue) []model.Frame {
	if v.Scalar != nil {
		return []model.Frame{{RefID: ref, Meta: model.FrameMeta{Type: "numeric"}, Fields: []model.Field{{Name: ref, Type: model.FieldNumber, Values: []any{model.Num(*v.Scalar)}}}}}
	}
	out := []model.Frame{}
	for _, s := range v.Series {
		ts := make([]any, len(s.T))
		vs := make([]any, len(s.V))
		for i := range s.T {
			ts[i] = s.T[i]
			vs[i] = model.Num(s.V[i])
		}
		out = append(out, model.Frame{RefID: ref, Meta: model.FrameMeta{Type: "timeseries-multi"}, Fields: []model.Field{
			{Name: "Time", Type: model.FieldTime, Values: ts}, {Name: ref, Type: model.FieldNumber, Labels: s.Labels, Values: vs}}})
	}
	return out
}

// ---- import ----

// ImportInput is a Prometheus rule file or a Grafana alerting
// provisioning file.
type ImportInput struct {
	Format   string `json:"format"` // prometheus, grafana
	Content  string `json:"content"`
	FolderID string `json:"folderId"`
	DryRun   bool   `json:"dryRun"`
	// Datasources maps Grafana data source UIDs to local ones.
	Datasources map[string]string `json:"datasources"`
}

// ImportedRule is one rule of an import, with what went wrong.
type ImportedRule struct {
	Rule  RuleInput `json:"rule"`
	UID   string    `json:"uid,omitempty"`
	Error string    `json:"error,omitempty"`
}

// convertPrometheus turns Prometheus rule groups into rules over
// wmi-metrics: one instant query A; alerts fire for every returned series
// (conditionMode presence).
func convertPrometheus(groups []grafana.RuleGroup, folderID string) []RuleInput {
	var out []RuleInput
	for _, g := range groups {
		interval := 60
		if g.Interval != "" {
			if d, err := promql.ParseDuration(g.Interval); err == nil {
				interval = int(d / time.Second)
			}
		}
		for _, pr := range g.Rules {
			q, _ := json.Marshal(map[string]any{"refId": "A", "datasource": map[string]any{"uid": query.UIDMetrics},
				"relativeTimeRange": map[string]any{"from": 600, "to": 0}, "expr": pr.Expr, "instant": true})
			labels := map[string]string{}
			for k, v := range g.Labels {
				labels[k] = v
			}
			for k, v := range pr.Labels {
				labels[k] = v
			}
			in := RuleInput{Group: RuleGroupRef{Name: g.Name, FolderID: folderID, IntervalSeconds: interval}, Queries: []json.RawMessage{q},
				Condition: "A", Labels: labels, Annotations: pr.Annotations, NoDataState: "OK", ExecErrState: "Error"}
			if pr.Record != "" {
				in.Kind, in.Title, in.Record = "record", pr.Record, &RecordSpec{Metric: pr.Record, From: "A"}
			} else {
				in.Kind, in.Title, in.ConditionMode = "alert", pr.Alert, "presence"
				in.For = durSeconds(pr.For)
				in.KeepFiringFor = durSeconds(pr.KeepFiringFor)
			}
			out = append(out, in)
		}
	}
	return out
}

func durSeconds(s string) Duration {
	if s == "" || s == "0" {
		return 0
	}
	d, err := promql.ParseDuration(s)
	if err != nil {
		return 0
	}
	return Duration(d / time.Second)
}

// convertGrafana turns Grafana provisioned rule groups into rules.
func convertGrafana(p *grafana.AlertProvisioning, folderID string, dsMap map[string]string) []RuleInput {
	var out []RuleInput
	for _, g := range p.Groups {
		interval := 60
		if d, err := promql.ParseDuration(g.Interval); err == nil {
			interval = int(d / time.Second)
		}
		for _, gr := range g.Rules {
			var qs []json.RawMessage
			for _, q := range gr.Data {
				uid := q.DatasourceUID
				if mapped, ok := dsMap[uid]; ok {
					uid = mapped
				}
				body := map[string]any{}
				if len(q.Model) > 0 {
					_ = json.Unmarshal(q.Model, &body)
				}
				body["refId"] = q.RefID
				if q.QueryType != "" {
					body["queryType"] = q.QueryType
				}
				body["relativeTimeRange"] = map[string]any{"from": q.RelativeTimeRange.From, "to": q.RelativeTimeRange.To}
				body["datasource"] = map[string]any{"uid": uid}
				b, _ := json.Marshal(body)
				qs = append(qs, b)
			}
			out = append(out, RuleInput{Title: gr.Title, Kind: "alert", Group: RuleGroupRef{Name: g.Name, FolderID: folderID, IntervalSeconds: interval},
				Queries: qs, Condition: gr.Condition, For: durSeconds(gr.For), KeepFiringFor: durSeconds(gr.KeepFiringFor), NoDataState: gr.NoDataState,
				ExecErrState: gr.ExecErrState, Labels: gr.Labels, Annotations: gr.Annotations, Paused: gr.IsPaused, DashboardUID: gr.DashboardUID,
				PanelID: panelIDString(gr.PanelID)})
		}
	}
	return out
}

func panelIDString(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

func (m *Module) importRules(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in ImportInput
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if !platform.Decode(w, r, &in) {
		return
	}
	var rules []RuleInput
	switch in.Format {
	case "", "prometheus":
		groups, err := grafana.ParseRuleFile([]byte(in.Content))
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		rules = convertPrometheus(groups, in.FolderID)
	case "grafana":
		p, err := grafana.ParseGrafanaAlertProvisioning([]byte(in.Content))
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		rules = convertGrafana(p, in.FolderID, in.Datasources)
	default:
		platform.Error(w, 400, "format must be prometheus or grafana")
		return
	}
	if len(rules) > 1000 {
		platform.Error(w, 400, "At most 1000 rules per import")
		return
	}
	out := struct {
		Rules   []ImportedRule `json:"rules"`
		Errors  []string       `json:"errors"`
		Created int            `json:"created"`
		DryRun  bool           `json:"dryRun"`
	}{Rules: []ImportedRule{}, Errors: []string{}, DryRun: in.DryRun}
	for _, rule := range rules {
		item := ImportedRule{Rule: rule}
		cp := rule
		qs, err := checkRule(&cp)
		if err == nil {
			_, err = m.scopeForSave(r, cp, qs)
		}
		if err == nil && !in.DryRun {
			var saved *Rule
			saved, err = m.saveRule(r, "", rule, saveOpts{provisioned: ""})
			if err == nil {
				item.UID = saved.UID
				out.Created++
			}
		}
		if err != nil {
			item.Error = err.Error()
			out.Errors = append(out.Errors, fmt.Sprintf("%s / %s: %s", rule.Group.Name, rule.Title, err.Error()))
		} else {
			item.Rule = cp
		}
		out.Rules = append(out.Rules, item)
	}
	if !in.DryRun {
		m.audit(r, "observability.rule.import", "rules", "success", map[string]any{"format": in.Format, "created": out.Created, "errors": len(out.Errors)})
	}
	platform.JSON(w, 200, out)
}

// ---- rules from a threshold (Zabbix migration) ----

// ThresholdRule is a simple "reduce, then compare" alert: a query, a
// reducer and a threshold.
type ThresholdRule struct {
	Title           string            `json:"title"`
	DatasourceUID   string            `json:"datasourceUid"`
	Query           json.RawMessage   `json:"query"`
	Reducer         string            `json:"reducer"` // last, mean (avg), min, max, sum, count
	Op              string            `json:"op"`      // gt, lt, ge, le, eq, ne
	Threshold       float64           `json:"threshold"`
	For             Duration          `json:"for"`
	Labels          map[string]string `json:"labels"`
	Annotations     map[string]string `json:"annotations"`
	FolderID        string            `json:"folderId"`
	Group           string            `json:"group,omitempty"`
	IntervalSeconds int               `json:"intervalSeconds,omitempty"`
}

// thresholdInput builds the rule: A (the query), B = reduce(A), C =
// threshold(B).
func thresholdInput(in ThresholdRule) (RuleInput, error) {
	red := strings.ToLower(in.Reducer)
	switch red {
	case "", "last":
		red = "last"
	case "avg", "mean":
		red = "mean"
	case "min", "max", "sum", "count":
	default:
		return RuleInput{}, badRule("reducer must be last, avg, min, max, sum or count")
	}
	switch in.Op {
	case "gt", "lt", "ge", "le", "eq", "ne":
	default:
		return RuleInput{}, badRule("op must be gt, lt, ge, le, eq or ne")
	}
	var a map[string]any
	if err := json.Unmarshal(in.Query, &a); err != nil || a == nil {
		return RuleInput{}, badRule("query must be a query object")
	}
	a["refId"] = "A"
	uid := in.DatasourceUID
	if uid == "" {
		uid = query.UIDMetrics
	}
	a["datasource"] = map[string]any{"uid": uid}
	if _, ok := a["relativeTimeRange"]; !ok {
		a["relativeTimeRange"] = map[string]any{"from": 600, "to": 0}
	}
	qa, _ := json.Marshal(a)
	ds := map[string]any{"uid": exprDatasource, "type": exprDatasource}
	qb, _ := json.Marshal(map[string]any{"refId": "B", "datasource": ds, "type": "reduce", "expression": "A", "reducer": red,
		"settings": map[string]any{"mode": "dropNN"}})
	qc, _ := json.Marshal(map[string]any{"refId": "C", "datasource": ds, "type": "threshold", "expression": "B",
		"conditions": []any{map[string]any{"evaluator": map[string]any{"type": in.Op, "params": []float64{in.Threshold}}}}})
	group := in.Group
	if group == "" {
		group = "Migrated thresholds"
	}
	return RuleInput{Title: in.Title, Kind: "alert", Group: RuleGroupRef{Name: group, FolderID: in.FolderID, IntervalSeconds: in.IntervalSeconds},
		Queries: []json.RawMessage{qa, qb, qc}, Condition: "C", For: in.For, Labels: in.Labels, Annotations: in.Annotations,
		NoDataState: "NoData", ExecErrState: "Error"}, nil
}

// RuleFromThreshold creates a query, reduce and threshold rule as the
// user (and reach) ctx carries.
func (m *Module) RuleFromThreshold(ctx context.Context, in ThresholdRule) (string, error) {
	rin, err := thresholdInput(in)
	if err != nil {
		return "", err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/observe/rules/from-threshold", nil)
	if err != nil {
		return "", err
	}
	rule, err := m.saveRule(r, "", rin, saveOpts{})
	if err != nil {
		return "", err
	}
	return rule.UID, nil
}

func (m *Module) ruleFromThresholdHTTP(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in ThresholdRule
	if !platform.Decode(w, r, &in) {
		return
	}
	rin, err := thresholdInput(in)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	rule, err := m.saveRule(r, "", rin, saveOpts{})
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	platform.JSON(w, 201, rule)
}
