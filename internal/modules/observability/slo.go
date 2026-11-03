package observability

// SLOs (§2.8): a ratio (good/total) or threshold SLI over metrics, a
// target and a window. Saving one generates recording rules
// (slo:sli_error:ratio_rate<window>) and multiwindow, multi-burn-rate
// alert rules (fast: 1 h and 5 m above 14.4× the budget; slow: 6 h and
// 30 m above 6×) in the group "SLO <name>".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

// SLI is how an SLO measures good events.
type SLI struct {
	Type string `json:"type"` // ratio, threshold
	// Good and Total are counters (selectors, wrapped in rate()) or PromQL
	// using $__window for the window.
	Good  string `json:"good,omitempty"`
	Total string `json:"total,omitempty"`
	// Query is a gauge; a sample is good when "query op threshold".
	Query     string  `json:"query,omitempty"`
	Op        string  `json:"op,omitempty"` // lt, le, gt, ge
	Threshold float64 `json:"threshold,omitempty"`
}

// SLOAlerting chooses the generated burn-rate alerts.
type SLOAlerting struct {
	FastBurn    bool              `json:"fastBurn"`
	SlowBurn    bool              `json:"slowBurn"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
}

// SLOInput creates or replaces an SLO.
type SLOInput struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	FolderID    string            `json:"folderId"`
	SLI         SLI               `json:"sli"`
	Target      float64           `json:"target"`
	WindowDays  int               `json:"windowDays"`
	Alerting    SLOAlerting       `json:"alerting"`
	Labels      map[string]string `json:"labels"`
	Version     int               `json:"version,omitempty"`
}

// SLO is an SLO as the API shows it.
type SLO struct {
	ID string `json:"id"`
	SLOInput
	CreatedBy string    `json:"createdBy"`
	UpdatedAt time.Time `json:"updatedAt"`
	Rules     []string  `json:"rules"`
}

// sloRecordWindows are the recorded error-ratio windows.
var sloRecordWindows = []string{"5m", "30m", "1h", "6h", "3d"}

var sloOps = map[string]string{"lt": "<", "le": "<=", "gt": ">", "ge": ">="}

func checkSLO(in *SLOInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 150 {
		return errors.New("name: 1 to 150 characters")
	}
	if len(in.Description) > 2000 {
		return errors.New("description: at most 2000 characters")
	}
	if in.FolderID != "" {
		if _, err := uuid.Parse(in.FolderID); err != nil {
			return errors.New("folderId is not a folder ID")
		}
	}
	if !(in.Target > 0 && in.Target < 1) {
		return errors.New("target must be between 0 and 1, such as 0.995")
	}
	if in.WindowDays == 0 {
		in.WindowDays = 28
	}
	if in.WindowDays != 7 && in.WindowDays != 28 && in.WindowDays != 30 {
		return errors.New("windowDays must be 7, 28 or 30")
	}
	switch in.SLI.Type {
	case "ratio":
		if strings.TrimSpace(in.SLI.Good) == "" || strings.TrimSpace(in.SLI.Total) == "" {
			return errors.New("A ratio SLI needs good and total queries")
		}
	case "threshold":
		if strings.TrimSpace(in.SLI.Query) == "" {
			return errors.New("A threshold SLI needs a query")
		}
		if sloOps[in.SLI.Op] == "" {
			return errors.New("op must be lt, le, gt or ge")
		}
	default:
		return errors.New("sli.type must be ratio or threshold")
	}
	for _, w := range append([]string{"1d", strconv.Itoa(in.WindowDays) + "d"}, sloRecordWindows...) {
		expr, err := sloErrorExpr(in.SLI, w)
		if err != nil {
			return err
		}
		if _, err := promql.Parse(expr); err != nil {
			return fmt.Errorf("the SLI does not make a valid query: %v", err)
		}
	}
	if in.Labels == nil {
		in.Labels = map[string]string{}
	}
	for k := range in.Labels {
		if !labelNameRe.MatchString(k) || sloReservedLabel(k) {
			return fmt.Errorf("label %q is not a valid label name", k)
		}
	}
	return nil
}

// windowed puts the window into a counter query: $__window (and the
// interval macros) become the window; a bare selector becomes
// sum(rate(selector[window])).
func windowed(expr, w string) (string, error) {
	if macroRe.MatchString(expr) {
		return macroRe.ReplaceAllString(expr, w), nil
	}
	e, err := promql.Parse(expr)
	if err != nil {
		return "", err
	}
	if _, ok := e.(*promql.VectorSelector); ok {
		return "sum(rate(" + strings.TrimSpace(expr) + "[" + w + "]))", nil
	}
	return "", errors.New("use a counter selector, such as http_requests_total{code!~\"5..\"}, or put $__window where the window goes")
}

// sloErrorExpr is the error ratio over a window.
func sloErrorExpr(s SLI, w string) (string, error) {
	switch s.Type {
	case "ratio":
		good, err := windowed(s.Good, w)
		if err != nil {
			return "", fmt.Errorf("good: %w", err)
		}
		total, err := windowed(s.Total, w)
		if err != nil {
			return "", fmt.Errorf("total: %w", err)
		}
		return "1 - ((" + good + ") / (" + total + "))", nil
	case "threshold":
		d, _ := promql.ParseDuration(w)
		step := "1m"
		if d > 6*time.Hour {
			step = "5m"
		}
		q := macroRe.ReplaceAllString(s.Query, "5m")
		return "1 - avg(avg_over_time(((" + q + ") " + sloOps[s.Op] + " bool " + formatValue(s.Threshold) + ")[" + w + ":" + step + "]))", nil
	}
	return "", errors.New("unknown SLI type")
}

func sloReservedLabel(k string) bool {
	return strings.HasPrefix(k, "wmi_") || strings.HasPrefix(k, "__") || k == "slo"
}

// sloRules generates an SLO's rules.
func sloRules(id string, in SLOInput) ([]RuleInput, error) {
	group := RuleGroupRef{Name: "SLO " + in.Name, FolderID: in.FolderID, IntervalSeconds: 60}
	q := func(expr string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"refId": "A", "datasource": map[string]any{"uid": query.UIDMetrics},
			"relativeTimeRange": map[string]any{"from": 600, "to": 0}, "expr": expr, "instant": true})
		return b
	}
	base := map[string]string{}
	for k, v := range in.Labels {
		base[k] = v
	}
	base["slo"] = id
	var out []RuleInput
	exprs := map[string]string{}
	for _, w := range sloRecordWindows {
		e, err := sloErrorExpr(in.SLI, w)
		if err != nil {
			return nil, err
		}
		exprs[w] = e
		out = append(out, RuleInput{Title: fmt.Sprintf("SLO %s error ratio %s", in.Name, w), Kind: "record", Group: group,
			Queries: []json.RawMessage{q(e)}, Condition: "A", Record: &RecordSpec{Metric: "slo:sli_error:ratio_rate" + w, From: "A"},
			Labels: copyLabels(base), NoDataState: "OK", ExecErrState: "Error"})
	}
	budget := 1 - in.Target
	burn := func(title, severity string, factor float64, long, short string, forS int) RuleInput {
		th := strconv.FormatFloat(factor*budget, 'g', 10, 64)
		expr := "(" + exprs[long] + ") > " + th + " and (" + exprs[short] + ") > " + th
		labels := copyLabels(base)
		labels["severity"] = severity
		for k, v := range in.Alerting.Labels {
			labels[k] = v
		}
		ann := map[string]string{
			"summary":     fmt.Sprintf("%s is burning its error budget %s× too fast (%s and %s windows)", in.Name, formatValue(factor), long, short),
			"description": fmt.Sprintf("Target %s over %d days.", formatValue(in.Target*100)+"%", in.WindowDays),
		}
		for k, v := range in.Alerting.Annotations {
			ann[k] = v
		}
		return RuleInput{Title: title, Kind: "alert", Group: group, Queries: []json.RawMessage{q(expr)}, Condition: "A", ConditionMode: "presence",
			For: Duration(forS), Labels: labels, Annotations: ann, NoDataState: "OK", ExecErrState: "Error"}
	}
	if in.Alerting.FastBurn {
		out = append(out, burn("SLO "+in.Name+": fast burn", "critical", 14.4, "1h", "5m", 120))
	}
	if in.Alerting.SlowBurn {
		out = append(out, burn("SLO "+in.Name+": slow burn", "warning", 6, "6h", "30m", 900))
	}
	return out, nil
}

func (m *Module) loadSLOs(ctx context.Context, where string, args ...any) ([]SLO, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text, s.name, s.description, coalesce(s.folder_id::text,''), s.sli, s.target, s.window_days, s.alerting, s.labels,
		s.created_by, s.updated_at, s.version, coalesce((SELECT array_agg(uid ORDER BY title) FROM obs_rules r WHERE r.slo_id=s.id), '{}')
		FROM obs_slos s `+where+` ORDER BY s.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SLO{}
	for rows.Next() {
		var s SLO
		var sli, alerting, labels []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &s.FolderID, &sli, &s.Target, &s.WindowDays, &alerting, &labels, &s.CreatedBy, &s.UpdatedAt,
			&s.Version, &s.Rules); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(sli, &s.SLI)
		_ = json.Unmarshal(alerting, &s.Alerting)
		_ = json.Unmarshal(labels, &s.Labels)
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) listSLOs(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	list, err := m.loadSLOs(r.Context(), `WHERE ($1='' OR s.folder_id::text=$1)`, r.URL.Query().Get("folderId"))
	if err != nil {
		platform.Error(w, 500, "SLOs could not be read")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getSLO(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	list, err := m.loadSLOs(r.Context(), `WHERE s.id::text=$1`, r.PathValue("id"))
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "SLO not found")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) createSLO(w http.ResponseWriter, r *http.Request) { m.saveSLO(w, r, "") }

func (m *Module) updateSLO(w http.ResponseWriter, r *http.Request) {
	m.saveSLO(w, r, r.PathValue("id"))
}

// resolveSLORaised resolves alerts raised by an SLO's rules.
func (m *Module) resolveSLORaised(ctx context.Context, sloID string) {
	rows, err := m.DB.Query(ctx, `SELECT id::text, title FROM obs_rules WHERE slo_id::text=$1`, sloID)
	if err != nil {
		return
	}
	type rr struct{ id, title string }
	var list []rr
	for rows.Next() {
		var x rr
		if rows.Scan(&x.id, &x.title) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		m.resolveRaised(ctx, x.id, x.title)
	}
}

func (m *Module) saveSLO(w http.ResponseWriter, r *http.Request, id string) {
	if !canWriteRules(w, r) {
		return
	}
	var in SLOInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkSLO(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	creating := id == ""
	if creating {
		id = uuid.NewString()
	}
	rules, err := sloRules(id, in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	sli, _ := json.Marshal(in.SLI)
	alerting, _ := json.Marshal(in.Alerting)
	labels, _ := json.Marshal(in.Labels)
	by := user(r).Username
	if by == "" {
		by = user(r).ID
	}
	if !creating {
		m.resolveSLORaised(ctx, id)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "The SLO could not be saved")
		return
	}
	defer tx.Rollback(ctx)
	if creating {
		_, err = tx.Exec(ctx, `INSERT INTO obs_slos(id, name, description, folder_id, sli, target, window_days, alerting, labels, created_by)
			VALUES($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9,$10)`, id, in.Name, in.Description, nullable(in.FolderID), sli, in.Target, in.WindowDays, alerting, labels, by)
	} else {
		var version int
		if err := tx.QueryRow(ctx, `SELECT version FROM obs_slos WHERE id::text=$1 FOR UPDATE`, id).Scan(&version); err != nil {
			platform.Error(w, 404, "SLO not found")
			return
		}
		if in.Version != 0 && in.Version != version {
			platform.Error(w, 409, "The SLO was changed by someone else; reload it")
			return
		}
		_, err = tx.Exec(ctx, `UPDATE obs_slos SET name=$2, description=$3, folder_id=$4::uuid, sli=$5, target=$6, window_days=$7, alerting=$8, labels=$9,
			updated_at=now(), version=version+1 WHERE id::text=$1`, id, in.Name, in.Description, nullable(in.FolderID), sli, in.Target, in.WindowDays, alerting, labels)
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM obs_rules WHERE slo_id::text=$1`, id)
		}
	}
	if err != nil {
		platform.Error(w, 500, "The SLO could not be saved")
		return
	}
	for _, rule := range rules {
		if _, err := m.saveRule(r, "", rule, saveOpts{sloID: id, tx: tx, allowSLO: true}); err != nil {
			writeRuleErr(w, err)
			return
		}
	}
	// An SLO's burn rules show on Alert rules too.
	if err := dropEmptyGroups(ctx, tx); err != nil || publish(ctx, tx, "/observe/rules") != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "The SLO could not be saved")
		return
	}
	action := "observability.slo.update"
	status := 200
	if creating {
		action, status = "observability.slo.create", 201
	}
	m.audit(r, action, "slo:"+id, "success", map[string]any{"name": in.Name, "target": in.Target, "windowDays": in.WindowDays, "rules": len(rules)})
	list, err := m.loadSLOs(ctx, `WHERE s.id::text=$1`, id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "The SLO could not be read back")
		return
	}
	platform.JSON(w, status, list[0])
}

func (m *Module) deleteSLO(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	m.resolveSLORaised(ctx, id)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "The SLO could not be deleted")
		return
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM obs_rules WHERE slo_id::text=$1`, id); err != nil {
		platform.Error(w, 500, "The SLO could not be deleted")
		return
	}
	ct, err := tx.Exec(ctx, `DELETE FROM obs_slos WHERE id::text=$1`, id)
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "SLO not found")
		return
	}
	// An SLO's burn rules show on Alert rules too.
	if err := dropEmptyGroups(ctx, tx); err != nil || publish(ctx, tx, "/observe/rules") != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "The SLO could not be deleted")
		return
	}
	m.audit(r, "observability.slo.delete", "slo:"+id, "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// SLOReport is an SLO's standing over its window, read with the caller's
// reach.
type SLOReport struct {
	SLI             SLI                 `json:"sli"`
	Target          float64             `json:"target"`
	Window          string              `json:"window"`
	Achieved        *float64            `json:"achieved"`
	BudgetRemaining *float64            `json:"budgetRemaining"`
	BurnRates       map[string]*float64 `json:"burnRates"`
	Errors          []string            `json:"errors,omitempty"`
}

// sloReportFrom computes the report from error ratios by window.
func sloReportFrom(s SLO, errs map[string]float64) SLOReport {
	window := strconv.Itoa(s.WindowDays) + "d"
	budget := 1 - s.Target
	rep := SLOReport{SLI: s.SLI, Target: s.Target, Window: window, BurnRates: map[string]*float64{}}
	if e, ok := errs[window]; ok && !math.IsNaN(e) {
		rep.Achieved = finite(1 - e)
		rep.BudgetRemaining = finite(1 - e/budget)
	}
	for _, w := range []string{"1h", "6h", "1d", "3d"} {
		if e, ok := errs[w]; ok && !math.IsNaN(e) {
			rep.BurnRates[w] = finite(e / budget)
		} else {
			rep.BurnRates[w] = nil
		}
	}
	return rep
}

func (m *Module) sloReport(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	list, err := m.loadSLOs(r.Context(), `WHERE s.id::text=$1`, r.PathValue("id"))
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "SLO not found")
		return
	}
	s := list[0]
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		platform.Error(w, 500, "Scope could not be determined")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	now := time.Now()
	errs := map[string]float64{}
	var problems []string
	for _, win := range []string{strconv.Itoa(s.WindowDays) + "d", "1h", "6h", "1d", "3d"} {
		expr, err := sloErrorExpr(s.SLI, win)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		frames, err := m.Engine.Metrics(ctx, "A", query.MetricQuery{Expr: expr, Instant: true, Start: now, End: now, Scope: scope})
		if err != nil {
			problems = append(problems, win+": "+err.Error())
			continue
		}
		v := framesToValue(frames, now)
		errs[win] = math.NaN()
		if v.Scalar != nil {
			errs[win] = *v.Scalar
		} else if len(v.Series) > 0 && len(v.Series[0].V) > 0 {
			errs[win] = v.Series[0].V[len(v.Series[0].V)-1]
		}
	}
	rep := sloReportFrom(s, errs)
	rep.Errors = problems
	platform.JSON(w, 200, rep)
}
