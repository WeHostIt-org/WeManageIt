package vulnerabilities

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/datetime"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// ReportKinds are the reports available.
var ReportKinds = []string{"summary", "vulnerabilities", "sboms", "backups", "remediation"}

// Report is a vulnerability, SBOM, backup coverage or remediation report,
// with how fresh its evidence is, the unresolved risk and how ready each
// server is to be recovered.
type Report struct {
	Kind        string      `json:"kind"`
	Title       string      `json:"title"`
	GeneratedAt time.Time   `json:"generatedAt"`
	Scope       string      `json:"scope"`
	Freshness   Freshness   `json:"freshness"`
	Risk        Risk        `json:"risk"`
	Readiness   []Readiness `json:"readiness"`
	Columns     []string    `json:"columns"`
	Rows        [][]string  `json:"rows"`
	// noBackups leaves recovery readiness out, where the edition has no
	// backup policies.
	noBackups bool
	// dates is how the Markdown report writes times: the reader's date and
	// time preferences, or the instance default when sent to the Alerters.
	// JSON and CSV keep their UTC values.
	dates datetime.Prefs
}

// Freshness is when the evidence was gathered.
type Freshness struct {
	AdvisoryUpdated *time.Time   `json:"advisoryUpdated"`
	AdvisoryStale   bool         `json:"advisoryStale"`
	KEVReleased     *time.Time   `json:"kevReleased"`
	EPSSScored      *time.Time   `json:"epssScored"`
	Scans           []ServerTime `json:"scans"`
	NeverScanned    []string     `json:"neverScanned"`
}

// ServerTime is a server with a time.
type ServerTime struct {
	Server string     `json:"server"`
	At     *time.Time `json:"at"`
}

// Risk is what is still unresolved.
type Risk struct {
	Open         map[string]int `json:"open"`
	Exploited    int            `json:"exploited"`
	Overdue      int            `json:"overdue"`
	Uncertain    int            `json:"uncertain"`
	Accepted     int            `json:"accepted"`
	Mitigated    int            `json:"mitigated"`
	Suppressed   int            `json:"suppressed"`
	ResidualRisk map[string]int `json:"residualRisk"`
	ExpiringSoon int            `json:"expiringSoon"`
}

// Readiness is whether a server can be recovered from a recent backup.
// Status is ok, stale, failing, never (no successful backup) or none (no
// backup policy).
type Readiness struct {
	Server       string     `json:"server"`
	Policies     int        `json:"policies"`
	Repositories int        `json:"repositories"`
	LastSuccess  *time.Time `json:"lastSuccess"`
	AgeHours     int        `json:"ageHours"`
	Status       string     `json:"status"`
}

func when(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

// at writes a time for the Markdown report with its date and time
// preferences.
func (r Report) at(t *time.Time) string {
	if t == nil {
		return ""
	}
	return r.dates.Format(*t)
}

func (m *Module) hasTable(ctx context.Context, name string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&ok)
	return ok
}

// buildReport gathers a report for a user's scope.
func (m *Module) buildReport(ctx context.Context, kind string, sc scope) (Report, error) {
	r := Report{Kind: kind, GeneratedAt: m.now().UTC(), Scope: "Every server", Readiness: []Readiness{}, Rows: [][]string{}}
	if !sc.all {
		r.Scope = "Servers in your scope"
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return r, err
	}
	g, err := m.governance(ctx)
	if err != nil {
		return r, err
	}
	// Freshness.
	if m.Scanner != nil {
		if _, db, err := m.Scanner.Version(ctx); err == nil && db != nil {
			r.Freshness.AdvisoryUpdated = db.UpdatedAt
		}
	}
	r.Freshness.AdvisoryStale = m.stale(&vulnscan.DB{UpdatedAt: r.Freshness.AdvisoryUpdated}, settings)
	meta := m.intelMeta(ctx)
	r.Freshness.KEVReleased, r.Freshness.EPSSScored = meta.kevCatalog, meta.epssDate
	r.Freshness.Scans, r.Freshness.NeverScanned = []ServerTime{}, []string{}
	coverage, err := m.coverage(ctx, settings)
	if err != nil {
		return r, err
	}
	for _, c := range coverage {
		if !sc.environment(c.EnvironmentID) {
			continue
		}
		r.Freshness.Scans = append(r.Freshness.Scans, ServerTime{c.Environment, c.ScannedAt})
		if c.ScannedAt == nil {
			r.Freshness.NeverScanned = append(r.Freshness.NeverScanned, c.Environment)
		}
	}
	// Risk.
	r.Risk = Risk{Open: map[string]int{}, ResidualRisk: map[string]int{}}
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	rows, err := m.DB.Query(ctx, `SELECT f.bucket,f.uncertain<>'',f.disputed,f.kev,COALESCE(f.due_at<now(),false) AND f.workflow NOT IN ('mitigated','verified'),COALESCE(x.kind,''),COALESCE(x.residual_risk,''),
 COALESCE(x.expires_at<now()+interval '14 days',false) FROM vuln_findings f LEFT JOIN vuln_exceptions x ON x.id=f.exception_id WHERE f.resolved_at IS NULL AND `+sc.artifactClause("f.artifact_id", arg), args...)
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var bucket, kind, residual string
		var uncertain, disputed, kev, overdue, expiring bool
		if err = rows.Scan(&bucket, &uncertain, &disputed, &kev, &overdue, &kind, &residual, &expiring); err != nil {
			rows.Close()
			return r, err
		}
		if expiring {
			r.Risk.ExpiringSoon++
		}
		switch {
		case disputed:
		case kind == "accept":
			r.Risk.Accepted++
		case kind == "suppress":
			r.Risk.Suppressed++
		case kind == "mitigate":
			r.Risk.Mitigated++
			r.Risk.ResidualRisk[residual]++
		case kind == "":
			r.Risk.Open[bucket]++
			if uncertain {
				r.Risk.Uncertain++
			}
			if kev {
				r.Risk.Exploited++
			}
			if overdue {
				r.Risk.Overdue++
			}
		}
	}
	rows.Close()
	// Recovery readiness.
	// Only where the edition runs backup policies (not in WeSecureIt).
	r.noBackups = !m.backupsIncluded()
	if !r.noBackups && m.hasTable(ctx, "backup_policies") {
		maxAge := time.Duration(max(g.Remediation.BackupMaxAgeHours, 48)) * time.Hour
		rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.name,count(DISTINCT p.id),count(DISTINCT l.repository_id),
 (SELECT max(r.finished_at) FROM backup_runs r JOIN backup_policies q ON q.id=r.policy_id WHERE q.environment_id=e.id AND r.status='succeeded'),
 (SELECT r.status FROM backup_runs r JOIN backup_policies q ON q.id=r.policy_id WHERE q.environment_id=e.id AND r.finished_at IS NOT NULL ORDER BY r.finished_at DESC LIMIT 1)
 FROM environments e LEFT JOIN backup_policies p ON p.environment_id=e.id LEFT JOIN backup_policy_repositories l ON l.policy_id=p.id
 WHERE e.kind='docker' GROUP BY e.id,e.name ORDER BY e.name`)
		if err != nil {
			return r, err
		}
		for rows.Next() {
			var id string
			var x Readiness
			var last *string
			if err = rows.Scan(&id, &x.Server, &x.Policies, &x.Repositories, &x.LastSuccess, &last); err != nil {
				rows.Close()
				return r, err
			}
			if !sc.environment(id) {
				continue
			}
			switch {
			case x.Policies == 0:
				x.Status = "none"
			case x.LastSuccess == nil:
				x.Status = "never"
			case last != nil && *last != "succeeded":
				x.Status = "failing"
			case m.now().Sub(*x.LastSuccess) > maxAge:
				x.Status = "stale"
			default:
				x.Status = "ok"
			}
			if x.LastSuccess != nil {
				x.AgeHours = int(m.now().Sub(*x.LastSuccess).Hours())
			}
			r.Readiness = append(r.Readiness, x)
		}
		rows.Close()
	}
	// The report's table.
	switch kind {
	case "summary", "vulnerabilities":
		r.Title = "Vulnerabilities"
		if kind == "summary" {
			r.Title = "Weekly summary"
		}
		r.Columns = []string{"Priority", "Score", "Advisory", "Package", "Installed", "Fixed", "Severity", "Exploited", "EPSS", "SBOM", "Servers", "Ingress", "Workflow", "Owner", "Due", "First seen"}
		limit := 100000
		if kind == "summary" {
			limit = 25
		}
		// The full list keeps mitigated findings: they are not fixed.
		filter := openFilter
		if kind == "vulnerabilities" {
			filter = "f.resolved_at IS NULL AND NOT f.disputed AND (f.exception_id IS NULL OR f.workflow='mitigated')"
		}
		args = []any{}
		rows, err := m.DB.Query(ctx, `SELECT f.bucket,f.priority,f.advisory,f.package,f.installed,f.fixed,f.severity,f.kev,COALESCE(f.epss,-1),a.name,
 COALESCE((SELECT string_agg(DISTINCT e.name,', ') FROM vuln_links l JOIN environments e ON e.id=l.environment_id WHERE l.artifact_id=a.id),''),f.ingress,
 f.workflow,COALESCE(o.username,''),f.due_at,f.first_seen
 FROM vuln_findings f JOIN vuln_artifacts a ON a.id=f.artifact_id LEFT JOIN users o ON o.id=f.owner_id
 WHERE `+filter+` AND `+sc.artifactClause("a.id", arg)+` ORDER BY f.priority DESC,f.advisory LIMIT `+fmt.Sprint(limit), args...)
		if err != nil {
			return r, err
		}
		for rows.Next() {
			var bucket, advisory, pkg, installed, fixed, severity, name, servers, ingress, workflow, owner string
			var priority int
			var kev bool
			var epss float32
			var due *time.Time
			var first time.Time
			if err = rows.Scan(&bucket, &priority, &advisory, &pkg, &installed, &fixed, &severity, &kev, &epss, &name, &servers, &ingress, &workflow, &owner, &due, &first); err != nil {
				rows.Close()
				return r, err
			}
			e := ""
			if epss >= 0 {
				e = fmt.Sprintf("%.3f", epss)
			}
			r.Rows = append(r.Rows, []string{bucket, fmt.Sprint(priority), advisory, pkg, installed, fixed, severity, fmt.Sprint(kev), e, redact(name), servers, ingress, workflow, owner, when(due), when(&first)})
		}
		rows.Close()
	case "sboms":
		r.Title = "SBOM inventory"
		r.Columns = []string{"Kind", "Name", "Identity", "Platform", "Operating system", "Coverage", "Components", "Format", "Last scan", "Scanned", "Open findings", "Servers"}
		artifacts, err := m.artifacts(ctx, "", sc)
		if err != nil {
			return r, err
		}
		for _, a := range artifacts {
			status, at := "", ""
			if a.LastScan != nil {
				status, at = a.LastScan.Status, when(&a.LastScan.At)
			}
			open := 0
			for _, n := range a.Open {
				open += n
			}
			servers := []string{}
			for _, res := range a.Resources {
				if !slices.Contains(servers, res.Environment) {
					servers = append(servers, res.Environment)
				}
			}
			r.Rows = append(r.Rows, []string{a.Kind, redact(a.Name), a.Identity, a.Platform, a.OS, a.Coverage, fmt.Sprint(a.Components), a.Format, status, at, fmt.Sprint(open), strings.Join(servers, ", ")})
		}
	case "backups":
		if r.noBackups {
			return r, errors.New("Backup coverage reports are not included in " + product() + ", which has no backup policies")
		}
		r.Title = "Backup coverage and recovery readiness"
		r.Columns = []string{"Server", "Readiness", "Policies", "Repositories", "Last successful backup", "Age (hours)"}
		for _, x := range r.Readiness {
			r.Rows = append(r.Rows, []string{x.Server, x.Status, fmt.Sprint(x.Policies), fmt.Sprint(x.Repositories), when(x.LastSuccess), fmt.Sprint(x.AgeHours)})
		}
	case "remediation":
		r.Title = "Remediation"
		r.Columns = []string{"Plan", "Plan status", "Run", "Run status", "Requested by", "Started", "Finished", "Steps succeeded", "Steps failed", "Findings verified"}
		rows, err := m.DB.Query(ctx, `SELECT p.name,p.status,COALESCE(r.id::text,''),COALESCE(r.status,''),COALESCE(r.requested_by,''),r.started_at,r.finished_at,COALESCE(r.steps,'[]')
 FROM vuln_plans p LEFT JOIN vuln_runs r ON r.plan_id=p.id WHERE $1 OR p.filter->>'environment'=ANY($2) ORDER BY p.created_at DESC,r.created_at DESC LIMIT 500`, sc.all, sc.envs)
		if err != nil {
			return r, err
		}
		for rows.Next() {
			var plan, status, run, runStatus, by string
			var started, finished *time.Time
			var raw []byte
			if err = rows.Scan(&plan, &status, &run, &runStatus, &by, &started, &finished, &raw); err != nil {
				rows.Close()
				return r, err
			}
			var steps []StepResult
			_ = json.Unmarshal(raw, &steps)
			ok, failed, verified := 0, 0, 0
			for _, s := range steps {
				switch s.Status {
				case "succeeded":
					ok++
					verified += len(s.Resolved)
				case "failed", "rolled-back", "rollback-failed":
					failed++
				}
			}
			if len(run) > 8 {
				run = run[:8]
			}
			r.Rows = append(r.Rows, []string{plan, status, run, runStatus, by, when(started), when(finished), fmt.Sprint(ok), fmt.Sprint(failed), fmt.Sprint(verified)})
		}
		rows.Close()
	default:
		return r, errors.New("Reports are summary, vulnerabilities, sboms, backups or remediation")
	}
	return r, nil
}

// CSV renders the report's table.
func (r Report) CSV() []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(r.Columns)
	for _, row := range r.Rows {
		w.Write(row)
	}
	w.Flush()
	return b.Bytes()
}

func cell(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ") }

// Markdown renders the report for people and notification channels.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\nGenerated %s · %s\n\n", r.Title, r.at(&r.GeneratedAt), r.Scope)
	b.WriteString("## Evidence freshness\n\n")
	advisory := "not downloaded"
	if r.Freshness.AdvisoryUpdated != nil {
		advisory = r.at(r.Freshness.AdvisoryUpdated)
		if r.Freshness.AdvisoryStale {
			advisory += " (stale)"
		}
	}
	fmt.Fprintf(&b, "- Advisory database: %s\n", advisory)
	kev, epss := "not loaded", "not loaded"
	if r.Freshness.KEVReleased != nil {
		kev = r.at(r.Freshness.KEVReleased)
	}
	if r.Freshness.EPSSScored != nil {
		epss = r.at(r.Freshness.EPSSScored)
	}
	fmt.Fprintf(&b, "- CISA KEV catalog: %s\n- EPSS scores: %s\n", kev, epss)
	for _, s := range r.Freshness.Scans {
		at := "never scanned"
		if s.At != nil {
			at = "scanned " + r.at(s.At)
		}
		fmt.Fprintf(&b, "- %s: %s\n", s.Server, at)
	}
	b.WriteString("\n## Unresolved risk\n\n")
	fmt.Fprintf(&b, "- Open: P1 %d · P2 %d · P3 %d · P4 %d\n", r.Risk.Open["P1"], r.Risk.Open["P2"], r.Risk.Open["P3"], r.Risk.Open["P4"])
	fmt.Fprintf(&b, "- Known exploited: %d · overdue: %d · uncertain: %d\n", r.Risk.Exploited, r.Risk.Overdue, r.Risk.Uncertain)
	fmt.Fprintf(&b, "- Risk accepted: %d · mitigated, not fixed: %d (residual risk high %d, medium %d, low %d) · suppressed: %d\n", r.Risk.Accepted, r.Risk.Mitigated,
		r.Risk.ResidualRisk["high"], r.Risk.ResidualRisk["medium"], r.Risk.ResidualRisk["low"], r.Risk.Suppressed)
	fmt.Fprintf(&b, "- Exceptions expiring within 14 days: %d\n", r.Risk.ExpiringSoon)
	if !r.noBackups {
		b.WriteString("\n## Recovery readiness\n\n")
	}
	if len(r.Readiness) == 0 && !r.noBackups {
		b.WriteString("- No backup information\n")
	}
	for _, x := range r.Readiness {
		last := "never"
		if x.LastSuccess != nil {
			last = r.at(x.LastSuccess)
		}
		fmt.Fprintf(&b, "- %s: %s (last successful backup %s, %d policies)\n", x.Server, x.Status, last, x.Policies)
	}
	if len(r.Columns) > 0 && r.Kind != "summary" || len(r.Rows) > 0 {
		fmt.Fprintf(&b, "\n## %s (%d)\n\n| %s |\n|%s\n", r.Title, len(r.Rows), strings.Join(r.Columns, " | "), strings.Repeat("---|", len(r.Columns)))
		for _, row := range r.Rows {
			cells := make([]string, len(row))
			for i, c := range row {
				cells[i] = cell(c)
			}
			fmt.Fprintf(&b, "| %s |\n", strings.Join(cells, " | "))
		}
	}
	return b.String()
}

func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	kind := r.PathValue("kind")
	if kind == "backups" && platform.CurrentUser(r).Role == "viewer" {
		platform.Error(w, 403, "Backup coverage reports are for operators and administrators")
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	report, err := m.buildReport(r.Context(), kind, sc)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	report.dates = datetime.ForUser(r.Context(), m.DB, platform.CurrentUser(r).ID)
	format := r.URL.Query().Get("format")
	name := strings.ToLower(product()) + "-" + kind + "-" + report.GeneratedAt.Format("20060102")
	platform.Audit(m.DB, r, "vulnerability.report.download", kind, "success")
	switch format {
	case "", "json":
		platform.JSON(w, 200, report)
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		w.Write(report.CSV())
	case "md":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.md"`)
		w.Write([]byte(report.Markdown()))
	default:
		platform.Error(w, 400, "format is json, csv or md")
	}
}

// sendReport delivers a report to the Alerters and records it.
func (m *Module) sendReport(ctx context.Context, kind, actor string) (Report, error) {
	if m.Notify == nil {
		return Report{}, errors.New("Alerters are unavailable")
	}
	report, err := m.buildReport(ctx, kind, scope{all: true})
	if err != nil {
		return report, err
	}
	report.dates = datetime.LoadInstance(ctx, m.DB)
	text := report.Markdown()
	if len(text) > 30000 {
		text = text[:30000] + "\n\n… (download the full report from Vulnerabilities)"
	}
	title := fmt.Sprintf("%s: P1 %d, P2 %d open, %d known exploited, %d overdue", report.Title, report.Risk.Open["P1"], report.Risk.Open["P2"], report.Risk.Exploited, report.Risk.Overdue)
	if err = m.Notify(ctx, "vulnerability-report:"+kind+":"+report.GeneratedAt.Format(time.RFC3339), title, text); err != nil {
		return report, err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO vuln_reports(id,kind,format,channel,actor,summary) VALUES($1,$2,'md','alerters',$3,$4)`, platform.ID(), kind, actor, title)
	return report, err
}

func (m *Module) sendReportHandler(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	report, err := m.sendReport(r.Context(), r.PathValue("kind"), platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "vulnerability.report.send", r.PathValue("kind"), "success")
	platform.JSON(w, 200, map[string]string{"sent": report.Title})
}

// ReportDelivery is a report sent to the Alerters.
type ReportDelivery struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Channel string    `json:"channel"`
	Actor   string    `json:"actor"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
}

func (m *Module) reportDeliveries(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,kind,channel,actor,at,summary FROM vuln_reports ORDER BY at DESC LIMIT 100`)
	if err != nil {
		platform.Error(w, 500, "Could not load reports")
		return
	}
	defer rows.Close()
	out := []ReportDelivery{}
	for rows.Next() {
		var d ReportDelivery
		if err = rows.Scan(&d.ID, &d.Kind, &d.Channel, &d.Actor, &d.At, &d.Summary); err != nil {
			platform.Error(w, 500, "Could not load reports")
			return
		}
		out = append(out, d)
	}
	platform.JSON(w, 200, out)
}

// weeklyDue reports whether the weekly report is due now.
func weeklyDue(s ReportSchedule, now time.Time, last *time.Time) bool {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return false
	}
	local := now.In(loc)
	if int(local.Weekday()) != s.Day || local.Hour() < s.Hour {
		return false
	}
	return last == nil || now.Sub(*last) > 6*24*time.Hour
}
