package secanalytics

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Security reports (phase SA5): the security digest over the last 7 or 30
// days, built from what the other pages keep (detection hits and rules,
// Cases, the firewall's exposure findings, Vulnerabilities' findings,
// secret findings, file changes and assessment scores), downloaded as
// JSON, Markdown or CSV, or sent to the Alerters, by hand or every week.

// VulnBurnDay is open vulnerability findings at the end of a day.
type VulnBurnDay struct {
	Day  string `json:"day"`
	Open int    `json:"open"`
}

// VulnBurnDown is how open vulnerability findings went over a period, for
// the Servers a person may see in Vulnerabilities.
type VulnBurnDown struct {
	Days        []VulnBurnDay `json:"days"`
	Opened      int           `json:"opened"`
	Fixed       int           `json:"fixed"`
	OpenAtStart int           `json:"openAtStart"`
	OpenNow     int           `json:"openNow"`
}

// DigestHits are detection hits in the period.
type DigestHits struct {
	Total          int             `json:"total"`
	Previous       int             `json:"previous"`
	BySeverity     []SeverityCount `json:"bySeverity"`
	FalsePositives int             `json:"falsePositives"`
	OpenNow        int             `json:"openNow"`
}

// DigestRule is a rule's hits in the period.
type DigestRule struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Severity       string `json:"severity"`
	Hits           int    `json:"hits"`
	FalsePositives int    `json:"falsePositives"`
}

// DigestCases are security Cases in the period. Acknowledging a Case is
// moving it out of New (the response target).
type DigestCases struct {
	Opened       int `json:"opened"`
	Closed       int `json:"closed"`
	OpenNow      int `json:"openNow"`
	Overdue      int `json:"overdue"`
	Acknowledged int `json:"acknowledged"`
	// MeanAcknowledgeMinutes is the mean time from opening to leaving New,
	// of Cases acknowledged in the period; nil with none.
	MeanAcknowledgeMinutes *float64 `json:"meanAcknowledgeMinutes"`
	// MeanResolveHours is the mean time from opening to closing, of Cases
	// closed in the period; nil with none.
	MeanResolveHours *float64 `json:"meanResolveHours"`
}

// DigestExposure is how the firewall's exposure findings moved.
type DigestExposure struct {
	Opened      int `json:"opened"`
	Resolved    int `json:"resolved"`
	OpenAtStart int `json:"openAtStart"`
	OpenNow     int `json:"openNow"`
	Delta       int `json:"delta"`
}

// DigestOther are the other pages' counts.
type DigestOther struct {
	SecretsNew        int      `json:"secretsNew"`
	SecretsOpen       int      `json:"secretsOpen"`
	FileChanges       int      `json:"fileChanges"`
	FileChangesManual int      `json:"fileChangesOutsideUpdates"`
	AssessedServers   int      `json:"assessedServers"`
	ScoreNow          *float64 `json:"scoreNow"`
	ScoreAtStart      *float64 `json:"scoreAtStart"`
}

// SecurityDigest is the security report.
type SecurityDigest struct {
	Title       string         `json:"title"`
	From        time.Time      `json:"from"`
	To          time.Time      `json:"to"`
	Days        int            `json:"days"`
	Scope       string         `json:"scope"`
	GeneratedAt time.Time      `json:"generatedAt"`
	Hits        DigestHits     `json:"hits"`
	TopRules    []DigestRule   `json:"topRules"`
	Cases       DigestCases    `json:"cases"`
	Exposure    DigestExposure `json:"exposure"`
	// Vulnerabilities is nil where the reader may see none or the edition
	// keeps no vulnerability findings.
	Vulnerabilities *VulnBurnDown `json:"vulnerabilities"`
	Other           DigestOther   `json:"other"`
}

// digest builds the security digest over the last days for a reader.
func (m *Module) digest(ctx context.Context, u platform.User, sc scope, days int) (SecurityDigest, error) {
	to := m.now().UTC()
	from := to.Add(-time.Duration(days) * 24 * time.Hour)
	d := SecurityDigest{Title: fmt.Sprintf("Security Digest, Last %d Days", days), From: from, To: to, Days: days, GeneratedAt: to,
		Scope: "The Servers you can read", TopRules: []DigestRule{}, Hits: DigestHits{BySeverity: []SeverityCount{}}}
	if sc.All {
		d.Scope = "Every Server"
	}
	hitScope := `(d.environment_id::text = ANY($1) OR ($2 AND d.environment_id IS NULL))`
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE d.detected_at >= $3),count(*) FILTER (WHERE d.detected_at >= $4 AND d.detected_at < $3),
 count(*) FILTER (WHERE d.detected_at >= $3 AND d.false_positive),count(*) FILTER (WHERE d.open AND NOT d.false_positive)
 FROM sec_detections d WHERE `+hitScope, sc.Envs, sc.All, from, from.Add(-time.Duration(days)*24*time.Hour)).
		Scan(&d.Hits.Total, &d.Hits.Previous, &d.Hits.FalsePositives, &d.Hits.OpenNow); err != nil {
		return d, err
	}
	bySev := map[string]int{}
	rows, err := m.DB.Query(ctx, `SELECT d.severity,count(*) FROM sec_detections d WHERE d.detected_at >= $3 AND `+hitScope+` GROUP BY 1`, sc.Envs, sc.All, from)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var s string
		var n int
		if rows.Scan(&s, &n) == nil {
			bySev[s] = n
		}
	}
	rows.Close()
	for i := len(Severities) - 1; i >= 0; i-- {
		d.Hits.BySeverity = append(d.Hits.BySeverity, SeverityCount{Severity: Severities[i], Hits: bySev[Severities[i]]})
	}
	rows, err = m.DB.Query(ctx, `SELECT r.id::text,r.name,r.severity,count(*) n,count(*) FILTER (WHERE d.false_positive) FROM sec_detections d JOIN sec_rules r ON r.id=d.rule_id
 WHERE d.detected_at >= $3 AND `+hitScope+` GROUP BY 1,2,3 ORDER BY n DESC, r.name LIMIT 10`, sc.Envs, sc.All, from)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var x DigestRule
		if rows.Scan(&x.ID, &x.Name, &x.Severity, &x.Hits, &x.FalsePositives) == nil {
			d.TopRules = append(d.TopRules, x)
		}
	}
	rows.Close()
	// Cases the reader may see (administrators: all).
	var ack, resolve *float64
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE c.created_at >= $4),count(*) FILTER (WHERE c.closed_at >= $4),
 count(*) FILTER (WHERE c.status<>'closed'),count(*) FILTER (WHERE c.status<>'closed' AND c.overdue<>''),
 count(*) FILTER (WHERE c.responded_at >= $4),
 avg(EXTRACT(EPOCH FROM c.responded_at-c.created_at)/60) FILTER (WHERE c.responded_at >= $4),
 avg(EXTRACT(EPOCH FROM c.closed_at-c.created_at)/3600) FILTER (WHERE c.closed_at >= $4)
 FROM sec_cases c WHERE c.merged_into IS NULL AND `+caseVisible, sc.All, u.ID, sc.Envs, from).
		Scan(&d.Cases.Opened, &d.Cases.Closed, &d.Cases.OpenNow, &d.Cases.Overdue, &d.Cases.Acknowledged, &ack, &resolve); err != nil {
		return d, err
	}
	d.Cases.MeanAcknowledgeMinutes, d.Cases.MeanResolveHours = round1(ack), round1(resolve)
	// Exposure findings of the reader's Servers.
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE f.first_seen >= $2),count(*) FILTER (WHERE f.resolved_at >= $2),
 count(*) FILTER (WHERE f.first_seen < $2 AND (f.resolved_at IS NULL OR f.resolved_at >= $2) AND f.status<>'suppressed'),
 count(*) FILTER (WHERE f.status IN ('open','acknowledged'))
 FROM sec_exposure_findings f WHERE f.environment_id::text = ANY($1)`, sc.Envs, from).
		Scan(&d.Exposure.Opened, &d.Exposure.Resolved, &d.Exposure.OpenAtStart, &d.Exposure.OpenNow); err != nil && !missingTable(err) {
		return d, err
	}
	d.Exposure.Delta = d.Exposure.OpenNow - d.Exposure.OpenAtStart
	if m.BurnDown != nil {
		b, ok, err := m.BurnDown(ctx, u, sc.Envs, from, to)
		if err != nil {
			return d, err
		}
		if ok {
			d.Vulnerabilities = &b
		}
	}
	envScope := `(s.environment_id::text = ANY($1) OR ($2 AND s.environment_id IS NULL))`
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE s.first_at >= $3),count(*) FILTER (WHERE s.status='open') FROM sec_secret_findings s WHERE `+envScope,
		sc.Envs, sc.All, from).Scan(&d.Other.SecretsNew, &d.Other.SecretsOpen); err != nil {
		return d, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE NOT c.during_update) FROM fim_changes c WHERE c.detected_at >= $2 AND c.environment_id::text = ANY($1)`,
		sc.Envs, from).Scan(&d.Other.FileChanges, &d.Other.FileChangesManual); err != nil {
		return d, err
	}
	var now, start *float64
	if err = m.DB.QueryRow(ctx, `SELECT count(*),avg(h.score) FROM sec_assess_hosts h WHERE h.enabled AND h.score IS NOT NULL AND h.environment_id::text = ANY($1)`, sc.Envs).
		Scan(&d.Other.AssessedServers, &now); err != nil {
		return d, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT avg(x.score) FROM (SELECT DISTINCT ON (environment_id) score FROM sec_assess_history
 WHERE environment_id::text = ANY($1) AND day <= $2::date AND score IS NOT NULL ORDER BY environment_id, day DESC) x`, sc.Envs, from.Format("2006-01-02")).Scan(&start); err != nil {
		return d, err
	}
	d.Other.ScoreNow, d.Other.ScoreAtStart = round1(now), round1(start)
	return d, nil
}

// missingTable says a table another module creates is not there (an
// edition without it).
func missingTable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "SQLSTATE 42P01")
}

func round1(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := float64(int64(*v*10+0.5)) / 10
	return &r
}

func numText(v *float64, unit string) string {
	if v == nil {
		return "none"
	}
	return strconv.FormatFloat(*v, 'f', -1, 64) + unit
}

// mdCell writes a name as plain Markdown text: every character Markdown
// reads as markup (links, images, emphasis, code, tables, HTML) is
// escaped, and "://" is broken so no renderer turns an address into a
// link.
func mdCell(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '&':
			b.WriteString("&amp;")
		case strings.ContainsRune("\\`*_{}[]()#+-.!|~:/", r):
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Markdown writes the digest for people and notification channels.
func (d SecurityDigest) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s to %s UTC · %s\n\n", d.Title, d.From.Format("2006-01-02 15:04"), d.To.Format("2006-01-02 15:04"), d.Scope)
	b.WriteString("## Detections\n\n")
	fmt.Fprintf(&b, "- Hits: %d (the %d days before: %d)\n", d.Hits.Total, d.Days, d.Hits.Previous)
	var sev []string
	for _, s := range d.Hits.BySeverity {
		sev = append(sev, fmt.Sprintf("%s %d", severityName(s.Severity), s.Hits))
	}
	fmt.Fprintf(&b, "- By severity: %s\n- Marked false positives: %d · open now: %d\n", strings.Join(sev, " · "), d.Hits.FalsePositives, d.Hits.OpenNow)
	if len(d.TopRules) > 0 {
		b.WriteString("\n### Top Rules\n\n| Rule | Severity | Hits | False positives |\n|---|---|---|---|\n")
		for _, r := range d.TopRules {
			fmt.Fprintf(&b, "| %s | %s | %d | %d |\n", mdCell(r.Name), severityName(r.Severity), r.Hits, r.FalsePositives)
		}
	}
	b.WriteString("\n## Cases\n\n")
	fmt.Fprintf(&b, "- Opened %d · closed %d · open now %d · overdue %d\n", d.Cases.Opened, d.Cases.Closed, d.Cases.OpenNow, d.Cases.Overdue)
	fmt.Fprintf(&b, "- Mean time to acknowledge: %s (%d Cases) · mean time to resolve: %s\n", numText(d.Cases.MeanAcknowledgeMinutes, " minutes"), d.Cases.Acknowledged, numText(d.Cases.MeanResolveHours, " hours"))
	b.WriteString("\n## Exposure\n\n")
	fmt.Fprintf(&b, "- Open findings: %d at the start, %d now (%+d) · opened %d · resolved %d\n", d.Exposure.OpenAtStart, d.Exposure.OpenNow, d.Exposure.Delta, d.Exposure.Opened, d.Exposure.Resolved)
	b.WriteString("\n## Vulnerabilities\n\n")
	if d.Vulnerabilities == nil {
		b.WriteString("- Not included: no vulnerability findings you may see\n")
	} else {
		v := d.Vulnerabilities
		fmt.Fprintf(&b, "- Open findings: %d at the start, %d now · new %d · fixed %d\n", v.OpenAtStart, v.OpenNow, v.Opened, v.Fixed)
		var pts []string
		for _, p := range v.Days {
			pts = append(pts, fmt.Sprintf("%s %d", p.Day[5:], p.Open))
		}
		fmt.Fprintf(&b, "- Burn-down: %s\n", strings.Join(pts, " · "))
	}
	b.WriteString("\n## Secrets, Files and Configuration\n\n")
	fmt.Fprintf(&b, "- Secrets seen in logs: %d new, %d open\n", d.Other.SecretsNew, d.Other.SecretsOpen)
	fmt.Fprintf(&b, "- File changes: %d (%d outside package updates)\n", d.Other.FileChanges, d.Other.FileChangesManual)
	fmt.Fprintf(&b, "- Assessment score: %s at the start, %s now (%d Servers)\n", numText(d.Other.ScoreAtStart, ""), numText(d.Other.ScoreNow, ""), d.Other.AssessedServers)
	return b.String()
}

// CSV writes the digest as rows of section, metric and value, then the top
// rules.
func (d SecurityDigest) CSV() []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	row := func(section, metric string, v any) {
		s := fmt.Sprint(v)
		if p, ok := v.(*float64); ok {
			s = numText(p, "")
		}
		_ = w.Write([]string{section, metric, csvCell(s)})
	}
	_ = w.Write([]string{"section", "metric", "value"})
	row("period", "from", d.From.Format(time.RFC3339))
	row("period", "to", d.To.Format(time.RFC3339))
	row("detections", "hits", d.Hits.Total)
	row("detections", "hits before", d.Hits.Previous)
	for _, s := range d.Hits.BySeverity {
		row("detections", "hits "+s.Severity, s.Hits)
	}
	row("detections", "false positives", d.Hits.FalsePositives)
	row("detections", "open now", d.Hits.OpenNow)
	row("cases", "opened", d.Cases.Opened)
	row("cases", "closed", d.Cases.Closed)
	row("cases", "open now", d.Cases.OpenNow)
	row("cases", "overdue", d.Cases.Overdue)
	row("cases", "mean minutes to acknowledge", d.Cases.MeanAcknowledgeMinutes)
	row("cases", "mean hours to resolve", d.Cases.MeanResolveHours)
	row("exposure", "open at start", d.Exposure.OpenAtStart)
	row("exposure", "open now", d.Exposure.OpenNow)
	row("exposure", "opened", d.Exposure.Opened)
	row("exposure", "resolved", d.Exposure.Resolved)
	if v := d.Vulnerabilities; v != nil {
		row("vulnerabilities", "open at start", v.OpenAtStart)
		row("vulnerabilities", "open now", v.OpenNow)
		row("vulnerabilities", "new", v.Opened)
		row("vulnerabilities", "fixed", v.Fixed)
		for _, p := range v.Days {
			row("vulnerabilities", "open on "+p.Day, p.Open)
		}
	}
	row("secrets", "new", d.Other.SecretsNew)
	row("secrets", "open", d.Other.SecretsOpen)
	row("files", "changes", d.Other.FileChanges)
	row("files", "outside package updates", d.Other.FileChangesManual)
	row("assessments", "servers", d.Other.AssessedServers)
	row("assessments", "score at start", d.Other.ScoreAtStart)
	row("assessments", "score now", d.Other.ScoreNow)
	for _, r := range d.TopRules {
		row("top rules", csvCell(r.Name), r.Hits)
	}
	w.Flush()
	return buf.Bytes()
}

// ReportSettings schedule the weekly digest to the Alerters (off by
// default).
type ReportSettings struct {
	Weekly bool `json:"weekly"`
	// Day is the weekday it is sent (0 Sunday to 6 Saturday, 1 by default)
	// and Hour the hour (0-23, 8 by default), in Timezone.
	Day      int    `json:"day"`
	Hour     int    `json:"hour"`
	Timezone string `json:"timezone"`
	Version  int    `json:"version"`
}

const reportSettingsKey = "secanalytics.reports"

func (m *Module) reportSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (ReportSettings, error) {
	s := ReportSettings{Day: 1, Hour: 8, Timezone: "UTC"}
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, reportSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	_ = json.Unmarshal(raw, &s)
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	return s, nil
}

// ReportDelivery is a report sent to the Alerters.
type ReportDelivery struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Days    int       `json:"days"`
	Actor   string    `json:"actor"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
}

func (m *Module) registerReports(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/security-reports/digest", m.digestReport)
	mux.HandleFunc("POST /api/security-reports/send", m.sendDigest)
	mux.HandleFunc("GET /api/security-reports/deliveries", m.reportDeliveries)
	mux.HandleFunc("GET /api/security-reports/settings", m.getReportSettings)
	mux.HandleFunc("PUT /api/security-reports/settings", m.saveReportSettings)
}

func digestDays(s string) (int, bool) {
	switch s {
	case "", "7":
		return 7, true
	case "30":
		return 30, true
	}
	return 0, false
}

func (m *Module) digestReport(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	days, ok := digestDays(r.URL.Query().Get("days"))
	if !ok {
		platform.Error(w, 400, "days is 7 or 30")
		return
	}
	format := r.URL.Query().Get("format")
	if format != "" && format != "json" && format != "md" && format != "csv" {
		platform.Error(w, 400, "format is json, md or csv")
		return
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not build the report")
		return
	}
	d, err := m.digest(ctx, u, sc, days)
	if err != nil {
		platform.Error(w, 500, "Could not build the report")
		return
	}
	name := fmt.Sprintf("security-digest-%dd-%s", days, d.GeneratedAt.Format("20060102"))
	switch format {
	case "", "json":
		platform.JSON(w, 200, d)
		return
	case "md":
		platform.Audit(m.DB, r, "security.report.download", "digest md", "success")
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.md"`)
		_, _ = w.Write([]byte(d.Markdown()))
	case "csv":
		platform.Audit(m.DB, r, "security.report.download", "digest csv", "success")
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		_, _ = w.Write(d.CSV())
	}
}

// maxDigestText is the most of the digest's text a channel gets.
const maxDigestText = 30000

// SendInput sends the digest now.
type SendInput struct {
	Days int `json:"days"`
}

// sendDigest builds the digest over every Server and sends it to the
// Alerters, recording the delivery.
func (m *Module) sendDigestNow(ctx context.Context, days int, by string) (SecurityDigest, error) {
	if m.Notify == nil {
		return SecurityDigest{}, errors.New("Alerters are not available here")
	}
	d, err := m.digest(ctx, platform.User{ID: "system", Role: "admin"}, scope{Envs: m.allEnvs(ctx), All: true}, days)
	if err != nil {
		return d, err
	}
	text := d.Markdown()
	if len(text) > maxDigestText {
		text = clipBytes(text, maxDigestText) + "\n\n… (download the full report from Security Reports)"
	}
	title := fmt.Sprintf("%s: %d hits, %d Cases open, %d secrets open", d.Title, d.Hits.Total, d.Cases.OpenNow, d.Other.SecretsOpen)
	if err = m.Notify(ctx, "security_report:digest:"+d.GeneratedAt.Format(time.RFC3339), title, text); err != nil {
		return d, err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO sec_reports(id,kind,days,channel,actor,summary,at) VALUES($1,'digest',$2,'alerters',$3,$4,$5)`, platform.ID(), days, by, title, m.now())
	return d, err
}

func (m *Module) sendDigest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SendInput
	if !decode(w, r, 4<<10, &in) {
		return
	}
	if in.Days == 0 {
		in.Days = 7
	}
	if in.Days != 7 && in.Days != 30 {
		platform.Error(w, 400, "days is 7 or 30")
		return
	}
	// One send a minute, so a double click cannot flood channels.
	var recent int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM sec_reports WHERE at >= $1`, m.now().Add(-time.Minute)).Scan(&recent); err == nil && recent > 0 {
		platform.Error(w, 429, "A report was sent less than a minute ago; wait a moment")
		return
	}
	d, err := m.sendDigestNow(r.Context(), in.Days, actor(platform.CurrentUser(r)))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "security.report.send", fmt.Sprintf("digest %dd", in.Days), "success")
	platform.JSON(w, 200, map[string]string{"sent": d.Title})
}

func (m *Module) reportDeliveries(w http.ResponseWriter, r *http.Request) {
	// Sent digests count every Server, so their summaries are for
	// administrators.
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,kind,days,actor,at,summary FROM sec_reports ORDER BY at DESC LIMIT 100`)
	if err != nil {
		platform.Error(w, 500, "Could not read the deliveries")
		return
	}
	defer rows.Close()
	out := []ReportDelivery{}
	for rows.Next() {
		var d ReportDelivery
		if err := rows.Scan(&d.ID, &d.Kind, &d.Days, &d.Actor, &d.At, &d.Summary); err != nil {
			platform.Error(w, 500, "Could not read the deliveries")
			return
		}
		out = append(out, d)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getReportSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.reportSettings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the report settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveReportSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ReportSettings
	if !decode(w, r, 4<<10, &in) {
		return
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil || len(in.Timezone) > 64 {
		platform.Error(w, 400, "Unknown time zone")
		return
	}
	if in.Day < 0 || in.Day > 6 || in.Hour < 0 || in.Hour > 23 {
		platform.Error(w, 400, "The day is 0 (Sunday) to 6 and the hour 0-23")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the report settings")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secanalytics.reports'))`); err != nil {
		platform.Error(w, 500, "Could not save the report settings")
		return
	}
	before, err := m.reportSettings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the report settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The report settings changed since you opened them; reload and try again")
		return
	}
	in.Version++
	if _, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, reportSettingsKey, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the report settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "security.report.settings", reportSettingsKey, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the report settings")
		return
	}
	platform.JSON(w, 200, in)
}

// weeklyDue says whether the weekly digest is due at now, given when it
// was last sent on schedule.
func weeklyDue(s ReportSettings, now time.Time, last *time.Time) bool {
	if !s.Weekly {
		return false
	}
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

// reportDue sends the weekly digest when it is due (the leader's loop).
func (m *Module) reportDue(ctx context.Context) {
	if m.Notify == nil {
		return
	}
	s, err := m.reportSettings(ctx, m.DB)
	if err != nil || !s.Weekly {
		return
	}
	var last *time.Time
	if err = m.DB.QueryRow(ctx, `SELECT max(at) FROM sec_reports WHERE actor='schedule'`).Scan(&last); err != nil {
		return
	}
	if !weeklyDue(s, m.now(), last) {
		return
	}
	if _, err := m.sendDigestNow(ctx, 7, "schedule"); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "Security reports: sending the weekly digest failed", "error", err)
	}
}
