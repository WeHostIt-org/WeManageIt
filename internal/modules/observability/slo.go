package observability

// SLOs (§2.8): good events out of valid events against a target over a
// window. The events come from metrics (a ratio or a threshold) or are
// counted from an uptime monitor, a Flow, an Action or a backup policy
// (slocollect.go). Saving one generates multiwindow, multi-burn-rate alert
// rules in the group "SLO <name>" (by default fast: 1 h and 5 m above
// 14.4× the budget; slow: 6 h and 30 m above 6×), and for metrics
// recording rules (slo:sli_error:ratio_rate<window>); counted sources
// record the same series themselves.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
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
	// Type is ratio or threshold over metrics; uptime (checks that
	// passed) or latency (checks answered within Threshold ms) of a
	// monitor; or the runs of a flow, an action or a backup policy.
	Type string `json:"type"`
	// Ref is the monitor, Flow, Action or backup policy, and Name what it
	// is called, for people who may read it.
	Ref  string `json:"ref,omitempty"`
	Name string `json:"name,omitempty"`
	// Good and Total are counters (selectors, wrapped in rate()) or PromQL
	// using $__window for the window.
	Good  string `json:"good,omitempty"`
	Total string `json:"total,omitempty"`
	// Query is a gauge; a sample is good when "query op threshold".
	Query     string  `json:"query,omitempty"`
	Op        string  `json:"op,omitempty"` // lt, le, gt, ge
	Threshold float64 `json:"threshold,omitempty"`
}

// metric reports whether the SLI is measured from metrics.
func (s SLI) metric() bool { return s.Type == "ratio" || s.Type == "threshold" }

// unit is what the SLI counts.
func (s SLI) unit() string {
	if s.Type == "threshold" {
		return "minutes"
	}
	return "events"
}

// sloSources are the reads that show whether a person may read what a
// counted SLI is about.
var sloSources = map[string]struct{ module, path, what string }{
	"uptime":  {"uptime", "/api/uptime/monitors/", "monitor"},
	"latency": {"uptime", "/api/uptime/monitors/", "monitor"},
	"flow":    {"flows", "/api/flows/", "Flow"},
	"action":  {"actions", "/api/actions/", "Action"},
	"backup":  {"backuppolicies", "/api/backup-policies/", "backup policy"},
}

// SLOBurn tunes a burn-rate alert: it fires while the budget burns Factor
// times too fast over both windows.
type SLOBurn struct {
	Long       string  `json:"long"`
	Short      string  `json:"short"`
	Factor     float64 `json:"factor"`
	ForMinutes int     `json:"forMinutes"`
	Severity   string  `json:"severity"`
}

var (
	defaultFastBurn = SLOBurn{Long: "1h", Short: "5m", Factor: 14.4, ForMinutes: 2, Severity: "critical"}
	defaultSlowBurn = SLOBurn{Long: "6h", Short: "30m", Factor: 6, ForMinutes: 15, Severity: "warning"}
)

func (b *SLOBurn) check(which string) error {
	if b == nil {
		return nil
	}
	long, short := sloWindowLength[b.Long], sloWindowLength[b.Short]
	if long == 0 || short == 0 {
		return fmt.Errorf("%s burn: windows are %s", which, strings.Join(sloBurnWindows, ", "))
	}
	if short >= long {
		return fmt.Errorf("%s burn: the short window must be shorter than the long one", which)
	}
	if !(b.Factor >= 0.1 && b.Factor <= 1000) {
		return fmt.Errorf("%s burn: the factor is 0.1 to 1000", which)
	}
	if b.ForMinutes < 0 || b.ForMinutes > 1440 {
		return fmt.Errorf("%s burn: wait 0 to 1440 minutes", which)
	}
	if b.Severity != "critical" && b.Severity != "warning" && b.Severity != "info" {
		return fmt.Errorf("%s burn: severity is critical, warning or info", which)
	}
	return nil
}

// SLOAlerting chooses the generated burn-rate alerts.
type SLOAlerting struct {
	FastBurn bool `json:"fastBurn"`
	SlowBurn bool `json:"slowBurn"`
	// Fast and Slow replace the default windows, factors, waits and
	// severities.
	Fast        *SLOBurn          `json:"fast,omitempty"`
	Slow        *SLOBurn          `json:"slow,omitempty"`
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
	SLOSpec
}

const (
	windowRolling = "rolling"
	windowMonth   = "calendar-month"
)

// SLOSpec is what an SLO is about, besides its measurement.
type SLOSpec struct {
	// Window is rolling (WindowDays) or calendar-month, counted in
	// TimeZone.
	Window   string `json:"window"`
	TimeZone string `json:"timeZone,omitempty"`
	// ServiceID is the inventory service it is about: its incidents go to
	// that service's on-call.
	ServiceID   string `json:"serviceId,omitempty"`
	ServiceName string `json:"serviceName,omitempty"`
	Owner       string `json:"owner,omitempty"`
	// Tier ranks it from 1 (most important) to 4; 0 is none.
	Tier       int           `json:"tier,omitempty"`
	RunbookURL string        `json:"runbookUrl,omitempty"`
	Exclusions SLOExclusions `json:"exclusions"`
	// Public lets status pages that choose it show its name, target and
	// result.
	Public bool `json:"public,omitempty"`
}

// SLOExclusions are what is never held against an SLO; incidents and
// other times are excluded one by one (sloexclusions.go).
type SLOExclusions struct {
	// Maintenance are planned maintenance windows, by ID.
	Maintenance []string `json:"maintenance"`
}

// SLO is an SLO as the API shows it.
type SLO struct {
	ID string `json:"id"`
	SLOInput
	CreatedBy string    `json:"createdBy"`
	UpdatedAt time.Time `json:"updatedAt"`
	Rules     []string  `json:"rules"`
	// Standing is where it stands, nil before its first count and for
	// people who may not read everything it measures (Hidden).
	Standing     *Standing `json:"standing"`
	Hidden       bool      `json:"hidden,omitempty"`
	CollectError string    `json:"collectError,omitempty"`

	scope       *promql.Scope
	collectedTo *time.Time
}

// sloRecordMetric is the recorded error ratio, followed by its window.
const sloRecordMetric = "slo:sli_error:ratio_rate"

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
	if err := in.SLOSpec.check(); err != nil {
		return err
	}
	if in.WindowDays == 0 {
		in.WindowDays = 28
	}
	if in.Window == windowMonth {
		in.WindowDays = 30
	}
	if in.WindowDays != 7 && in.WindowDays != 28 && in.WindowDays != 30 && in.WindowDays != 90 {
		return errors.New("windowDays must be 7, 28, 30 or 90")
	}
	if err := errors.Join(in.Alerting.Fast.check("fast"), in.Alerting.Slow.check("slow")); err != nil {
		return err
	}
	if in.Labels == nil {
		in.Labels = map[string]string{}
	}
	for k := range in.Labels {
		if !labelNameRe.MatchString(k) || sloReservedLabel(k) {
			return fmt.Errorf("label %q is not a valid label name", k)
		}
	}
	in.SLI.Name = ""
	if src, ok := sloSources[in.SLI.Type]; ok {
		if _, err := uuid.Parse(in.SLI.Ref); err != nil {
			return fmt.Errorf("sli.ref is the ID of the %s to measure", src.what)
		}
		if in.SLI.Type == "latency" && !(in.SLI.Threshold >= 1 && in.SLI.Threshold <= 600000) {
			return errors.New("A latency SLI needs a threshold of 1 to 600000 milliseconds")
		}
		in.SLI = SLI{Type: in.SLI.Type, Ref: strings.ToLower(in.SLI.Ref), Threshold: in.SLI.Threshold}
		if in.SLI.Type != "latency" {
			in.SLI.Threshold = 0
		}
		return nil
	}
	in.SLI.Ref = ""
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
		return errors.New("sli.type must be ratio, threshold, uptime, latency, flow, action or backup")
	}
	for _, w := range append([]string{strconv.Itoa(in.WindowDays) + "d"}, append(sloBurnWindows, sloRecordWindows...)...) {
		expr, err := sloErrorExpr(in.SLI, w)
		if err != nil {
			return err
		}
		if _, err := promql.Parse(expr); err != nil {
			return fmt.Errorf("the SLI does not make a valid query: %v", err)
		}
	}
	return nil
}

func (s *SLOSpec) check() error {
	if s.Window == "" {
		s.Window = windowRolling
	}
	switch s.Window {
	case windowRolling:
		s.TimeZone = ""
	case windowMonth:
		if s.TimeZone == "" {
			s.TimeZone = "UTC"
		}
		if _, err := time.LoadLocation(s.TimeZone); err != nil || s.TimeZone == "Local" {
			return errors.New("timeZone must be a time zone such as Europe/Berlin")
		}
	default:
		return errors.New("window must be rolling or calendar-month")
	}
	if s.ServiceID != "" {
		if _, err := uuid.Parse(s.ServiceID); err != nil {
			return errors.New("serviceId is not an inventory service")
		}
	}
	s.ServiceName = ""
	if s.Owner = strings.TrimSpace(s.Owner); len(s.Owner) > 150 {
		return errors.New("owner: at most 150 characters")
	}
	if s.Tier < 0 || s.Tier > 4 {
		return errors.New("tier must be 1 to 4, or 0 for none")
	}
	if s.RunbookURL = strings.TrimSpace(s.RunbookURL); s.RunbookURL != "" {
		u, err := url.Parse(s.RunbookURL)
		inApp := strings.HasPrefix(s.RunbookURL, "#")
		if err != nil || len(s.RunbookURL) > 2000 || !inApp && (u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil) {
			return errors.New("runbookUrl must be a web address without a password, or a page of WeManageIt such as #docs/runbooks")
		}
	}
	if s.Exclusions.Maintenance == nil {
		s.Exclusions.Maintenance = []string{}
	}
	if len(s.Exclusions.Maintenance) > 50 {
		return errors.New("exclude at most 50 maintenance windows")
	}
	for _, id := range s.Exclusions.Maintenance {
		if _, err := uuid.Parse(id); err != nil {
			return errors.New("exclusions.maintenance lists maintenance window IDs")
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
	for _, w := range sloBurnWindows {
		if !in.SLI.metric() {
			exprs[w] = sloRecordMetric + w + `{slo="` + id + `"}`
			continue
		}
		e, err := sloErrorExpr(in.SLI, w)
		if err != nil {
			return nil, err
		}
		exprs[w] = e
	}
	if in.SLI.metric() {
		for _, w := range sloRecordWindows {
			out = append(out, RuleInput{Title: fmt.Sprintf("SLO %s error ratio %s", in.Name, w), Kind: "record", Group: group,
				Queries: []json.RawMessage{q(exprs[w])}, Condition: "A", Record: &RecordSpec{Metric: sloRecordMetric + w, From: "A"},
				Labels: copyLabels(base), NoDataState: "OK", ExecErrState: "Error"})
		}
	}
	budget := 1 - in.Target
	over := fmt.Sprintf("%d days", in.WindowDays)
	if in.Window == windowMonth {
		over = "a calendar month"
	}
	burn := func(title string, b SLOBurn) RuleInput {
		factor, long, short := b.Factor, b.Long, b.Short
		// More than everything failing cannot happen: a lenient target
		// still alerts when nearly all of it does.
		th := strconv.FormatFloat(math.Min(factor*budget, 0.99), 'g', 10, 64)
		expr := "(" + exprs[long] + ") > " + th + " and (" + exprs[short] + ") > " + th
		labels := copyLabels(base)
		labels["severity"] = b.Severity
		for k, v := range in.Alerting.Labels {
			labels[k] = v
		}
		ann := map[string]string{
			"summary":     fmt.Sprintf("%s is burning its error budget %s× too fast (%s and %s windows)", in.Name, formatValue(factor), long, short),
			"description": fmt.Sprintf("Target %s over %s.", formatValue(in.Target*100)+"%", over),
		}
		if in.RunbookURL != "" {
			ann["runbook_url"] = in.RunbookURL
		}
		for k, v := range in.Alerting.Annotations {
			ann[k] = v
		}
		return RuleInput{Title: title, Kind: "alert", Group: group, Queries: []json.RawMessage{q(expr)}, Condition: "A", ConditionMode: "presence",
			For: Duration(b.ForMinutes * 60), Labels: labels, Annotations: ann, NoDataState: "OK", ExecErrState: "Error",
			// Nobody is alerted during maintenance that does not count.
			MuteWindows: append([]string{}, in.Exclusions.Maintenance...)}
	}
	if in.Alerting.FastBurn {
		b := defaultFastBurn
		if in.Alerting.Fast != nil {
			b = *in.Alerting.Fast
		}
		out = append(out, burn("SLO "+in.Name+": fast burn", b))
	}
	if in.Alerting.SlowBurn {
		b := defaultSlowBurn
		if in.Alerting.Slow != nil {
			b = *in.Alerting.Slow
		}
		out = append(out, burn("SLO "+in.Name+": slow burn", b))
	}
	return out, nil
}

// sloEvent names an SLO's service on the alert its burn raises, so that
// the incident goes to the service's on-call.
func (m *Module) sloEvent(ctx context.Context, id string, ev *Event) {
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT spec FROM obs_slos WHERE id::text=$1`, id).Scan(&raw) != nil {
		return
	}
	var s SLOSpec
	if json.Unmarshal(raw, &s) == nil {
		ev.ServiceID, ev.Service = s.ServiceID, s.ServiceName
	}
	ev.Details["slo_url"] = "#observe/slos?slo=" + id
}

func (m *Module) loadSLOs(ctx context.Context, where string, args ...any) ([]SLO, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text, s.name, s.description, coalesce(s.folder_id::text,''), s.sli, s.target, s.window_days, s.alerting, s.labels,
		s.created_by, s.updated_at, s.version, coalesce((SELECT array_agg(uid ORDER BY title) FROM obs_rules r WHERE r.slo_id=s.id), '{}'),
		s.spec, s.scope, s.collected_to, s.standing, s.collect_error
		FROM obs_slos s `+where+` ORDER BY s.name, s.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SLO{}
	for rows.Next() {
		var s SLO
		var sli, alerting, labels, spec, scope, standing []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &s.FolderID, &sli, &s.Target, &s.WindowDays, &alerting, &labels, &s.CreatedBy, &s.UpdatedAt,
			&s.Version, &s.Rules, &spec, &scope, &s.collectedTo, &standing, &s.CollectError); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(spec, &s.SLOSpec)
		if s.Window == "" {
			s.Window = windowRolling
		}
		if s.Exclusions.Maintenance == nil {
			s.Exclusions.Maintenance = []string{}
		}
		if len(scope) > 0 {
			_ = json.Unmarshal(scope, &s.scope)
		}
		if len(standing) > 0 {
			_ = json.Unmarshal(standing, &s.Standing)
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
	q := r.URL.Query()
	list, err := m.loadSLOs(r.Context(), `WHERE ($1='' OR s.folder_id::text=$1) AND ($2='' OR s.spec->>'serviceId'=$2)`, q.Get("folderId"), q.Get("serviceId"))
	if err != nil {
		platform.Error(w, 500, "SLOs could not be read")
		return
	}
	if list, err = m.forReader(r, list); err != nil {
		platform.Error(w, 500, "SLOs could not be read")
		return
	}
	if state := q.Get("state"); state != "" {
		list = slices.DeleteFunc(list, func(s SLO) bool {
			return s.Hidden || (s.Standing == nil && state != "unknown") || (s.Standing != nil && s.Standing.State != state)
		})
	}
	platform.JSON(w, 200, list)
}

// readSLO loads one SLO as the caller may see it; it answers 404 itself.
func (m *Module) readSLO(w http.ResponseWriter, r *http.Request) (SLO, bool) {
	list, err := m.loadSLOs(r.Context(), `WHERE s.id::text=$1`, r.PathValue("id"))
	if err == nil {
		list, err = m.forReader(r, list)
	}
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "SLO not found")
		return SLO{}, false
	}
	return list[0], true
}

// forReader keeps the SLOs the caller may see. One counted from a
// monitor, Flow, Action or backup policy they cannot read is left out;
// one over metrics keeps its definition, but its results only for people
// whose reach covers what it was measured with.
func (m *Module) forReader(r *http.Request, list []SLO) ([]SLO, error) {
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		return nil, err
	}
	read := m.nameReader(r)
	out := []SLO{}
	for _, s := range list {
		if src, ok := sloSources[s.SLI.Type]; ok {
			name, ok := read(src.path, s.SLI.Ref)
			if !ok {
				continue
			}
			s.SLI.Name = name
		} else if s.scope != nil && !covers(scope, *s.scope) {
			s.Standing, s.Hidden, s.CollectError = nil, true, ""
		}
		if s.ServiceID != "" {
			// The service's name is shown to people who may read it.
			s.ServiceName, _ = read("/api/inventory/assets/", s.ServiceID)
		}
		out = append(out, s)
	}
	return out, nil
}

// covers reports whether scope a reaches everything b does.
func covers(a, b promql.Scope) bool {
	if a.Owner != b.Owner {
		return false
	}
	if a.All {
		return true
	}
	if b.All || b.Instance && !a.Instance {
		return false
	}
	return !slices.ContainsFunc(b.Environments, func(e string) bool { return !slices.Contains(a.Environments, e) }) && (a.Tenants == nil || b.Tenants != nil &&
		!slices.ContainsFunc(b.Tenants, func(t string) bool { return !slices.Contains(a.Tenants, t) }))
}

// nameReader reads objects by ID as the caller, through the same
// authorization as the API, and gives their names; it remembers answers
// for the request.
func (m *Module) nameReader(r *http.Request) func(path, id string) (string, bool) {
	type answer struct {
		name string
		ok   bool
	}
	seen := map[string]answer{}
	return func(path, id string) (string, bool) {
		if a, ok := seen[path+id]; ok {
			return a.name, a.ok
		}
		var a answer
		if v, err := (inventorySource{m, r}).get(r.Context(), path+id); err == nil {
			if o, ok := v.(map[string]any); ok {
				a.ok = true
				a.name, _ = o["name"].(string)
			}
		}
		seen[path+id] = a
		return a.name, a.ok
	}
}

func (m *Module) getSLO(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	if s, ok := m.readSLO(w, r); ok {
		platform.JSON(w, 200, s)
	}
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
	var before SLO
	if creating {
		id = uuid.NewString()
	} else {
		// Nobody changes what they cannot see.
		var ok bool
		if before, ok = m.readSLO(w, r); !ok {
			return
		}
	}
	// An SLO is built only on what its editor may read.
	read := m.nameReader(r)
	var opts saveOpts
	if src, ok := sloSources[in.SLI.Type]; ok {
		if m.Serves != nil && !m.Serves(src.module) {
			platform.Error(w, 400, "This installation has no "+src.what+" to measure")
			return
		}
		name, ok := read(src.path, in.SLI.Ref)
		if !ok {
			platform.Error(w, 400, "The "+src.what+" was not found, or you may not read it")
			return
		}
		in.SLI.Name = name
		opts.metrics = &promql.Scope{All: true, Instance: true}
	}
	if in.ServiceID != "" {
		name, ok := read("/api/inventory/assets/", in.ServiceID)
		if !ok {
			platform.Error(w, 400, "The service was not found, or you may not read it")
			return
		}
		in.ServiceName = name
	}
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		platform.Error(w, 500, "Scope could not be determined")
		return
	}
	scopeJSON, _ := json.Marshal(scope)
	spec, _ := json.Marshal(in.SLOSpec)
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
		_, err = tx.Exec(ctx, `INSERT INTO obs_slos(id, name, description, folder_id, sli, target, window_days, alerting, labels, created_by, spec, scope)
			VALUES($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12)`, id, in.Name, in.Description, nullable(in.FolderID), sli, in.Target, in.WindowDays, alerting, labels, by, spec, scopeJSON)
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
			updated_at=now(), version=version+1, spec=$10, scope=$11, standing=NULL WHERE id::text=$1`, id, in.Name, in.Description, nullable(in.FolderID), sli, in.Target,
			in.WindowDays, alerting, labels, spec, scopeJSON)
		if err == nil && (!sameSLI(before.SLI, in.SLI) || !slices.Equal(before.Exclusions.Maintenance, in.Exclusions.Maintenance) || in.SLI.metric() && !sameScope(before.scope, scope)) {
			// Something else is counted now: count again from the start.
			if _, err = tx.Exec(ctx, `DELETE FROM obs_slo_buckets WHERE slo_id::text=$1`, id); err == nil {
				_, err = tx.Exec(ctx, `UPDATE obs_slos SET collected_to=NULL, collect_error='' WHERE id::text=$1`, id)
			}
		}
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM obs_rules WHERE slo_id::text=$1`, id)
		}
	}
	if err != nil {
		platform.Error(w, 500, "The SLO could not be saved")
		return
	}
	for _, rule := range rules {
		if _, err := m.saveRule(r, "", rule, saveOpts{sloID: id, tx: tx, allowSLO: true, metrics: opts.metrics}); err != nil {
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
	m.audit(r, action, "slo:"+id, "success", map[string]any{"name": in.Name, "target": in.Target, "window": in.Window, "windowDays": in.WindowDays, "source": in.SLI.Type,
		"rules": len(rules), "maintenanceExcluded": len(in.Exclusions.Maintenance), "public": in.Public})
	list, err := m.loadSLOs(ctx, `WHERE s.id::text=$1`, id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "The SLO could not be read back")
		return
	}
	list[0].SLI.Name, list[0].ServiceName = in.SLI.Name, in.ServiceName
	platform.JSON(w, status, list[0])
}

func sameSLI(a, b SLI) bool {
	a.Name, b.Name = "", ""
	return a == b
}

func sameScope(a *promql.Scope, b promql.Scope) bool {
	return a != nil && covers(*a, b) && covers(b, *a)
}

func (m *Module) deleteSLO(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	before, ok := m.readSLO(w, r)
	if !ok {
		return
	}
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
	m.audit(r, "observability.slo.delete", "slo:"+id, "success", map[string]any{"name": before.Name})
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
	// Standing is the counted budget this report comes from, nil while an
	// SLO over metrics is still being read directly.
	Standing *Standing `json:"standing"`
}

// windowName is an SLO's window in words: 28d or calendar-month.
func (in SLOInput) windowName() string {
	if in.Window == windowMonth {
		return windowMonth
	}
	return strconv.Itoa(in.WindowDays) + "d"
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
	s, ok := m.readSLO(w, r)
	if !ok {
		return
	}
	if st := s.Standing; st != nil || !s.SLI.metric() {
		rep := SLOReport{SLI: s.SLI, Target: s.Target, Window: s.windowName(), BurnRates: map[string]*float64{}, Standing: st}
		if st != nil {
			rep.Achieved, rep.BudgetRemaining, rep.BurnRates = st.Achieved, st.BudgetRemaining, st.BurnRates
		}
		if s.CollectError != "" {
			rep.Errors = []string{s.CollectError}
		}
		platform.JSON(w, 200, rep)
		return
	}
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
