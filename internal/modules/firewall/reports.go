package firewall

// FW8: firewall reports. Four kinds (attacks, exposure, bans and a saved
// hunt) over a period, as JSON, CSV, PDF or HTML, built with the
// requester's access. Schedules build them daily, weekly or monthly as
// their owner (skipped while the owner is inactive), keep each run in a
// bounded form and record a notification event with counts only; the
// notification routes decide where it goes. Addresses in kept runs are
// cut to their networks after the full-address days, as everywhere else.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/pdflogo"
	"wemanageit/internal/platform"
)

// ReportKinds are the report kinds.
var ReportKinds = []string{"attacks", "exposure", "bans", "hunt"}

// reportDays are the periods a report may cover.
var reportDays = []int{1, 7, 30, 90, 365}

// Limits of reports.
const (
	reportRows = 200
	// reportMaxBytes caps a kept run.
	reportMaxBytes = 1 << 20
	// schedulesPerPerson caps a person's schedules.
	schedulesPerPerson = 20
	// reportRunDays is how long kept runs stay.
	reportRunDays = 90
)

// ReportField is one line of a report's summary.
type ReportField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// ReportTable is one table of a report.
type ReportTable struct {
	Name    string     `json:"name"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	// More is true when rows were left out (reportRows a table).
	More bool `json:"more"`
}

// Report is a firewall report.
type Report struct {
	Kind        string        `json:"kind"`
	Title       string        `json:"title"`
	Scope       string        `json:"scope"`
	From        time.Time     `json:"from"`
	To          time.Time     `json:"to"`
	GeneratedAt time.Time     `json:"generatedAt"`
	Summary     []ReportField `json:"summary"`
	Tables      []ReportTable `json:"tables"`
	Notes       []string      `json:"notes"`
}

// ReportNotice is what a finished scheduled report tells the
// notification routes: counts and a link, never addresses.
type ReportNotice struct {
	RunID      string
	ScheduleID string
	Schedule   string
	Kind       string
	Title      string
	OwnerID    string
	Summary    map[string]string
	Link       string
}

// reportParams says what to build.
type reportParams struct {
	kind string
	days int
	hunt string
}

func (p reportParams) check() error {
	if !slices.Contains(ReportKinds, p.kind) {
		return errors.New("Reports are attacks, exposure, bans or hunt")
	}
	if !slices.Contains(reportDays, p.days) {
		return errors.New("Reports cover 1, 7, 30, 90 or 365 days")
	}
	if p.kind == "hunt" && !uuidLike(p.hunt) {
		return errors.New("Choose a saved hunt")
	}
	return nil
}

func table(name string, cols ...string) ReportTable {
	return ReportTable{Name: name, Columns: cols, Rows: [][]string{}}
}

func (t *ReportTable) add(row ...string) {
	if len(t.Rows) >= reportRows {
		t.More = true
		return
	}
	t.Rows = append(t.Rows, row)
}

func n64(n int64) string { return strconv.FormatInt(n, 10) }

// buildReport builds a report as u.
func (m *Module) buildReport(ctx context.Context, u platform.User, p reportParams) (Report, error) {
	if err := p.check(); err != nil {
		return Report{}, err
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return Report{}, err
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return Report{}, err
	}
	now := m.now().UTC()
	rep := Report{Kind: p.kind, From: now.Add(-time.Duration(p.days) * 24 * time.Hour), To: now, GeneratedAt: now,
		Scope: "Servers " + u.Username + " may read", Summary: []ReportField{}, Tables: []ReportTable{}, Notes: []string{}}
	if sc.all {
		rep.Scope = "All Servers and Cloudflare"
	}
	from := rep.From
	if p.days > s.EventDays {
		rep.Notes = append(rep.Notes, fmt.Sprintf("Events are kept %d days; older periods come from hourly summaries, which hold no addresses.", s.EventDays))
	}
	rep.Notes = append(rep.Notes, fmt.Sprintf("Addresses older than %d days are shown as their network (/24 or /48).", s.FullIPDays))
	envArgs := []any{sc.envs, sc.all, from}
	hourWhere := `(environment_id::text = ANY($1) OR ($2 AND environment_id IS NULL)) AND hour >= $3`
	switch p.kind {
	case "attacks":
		rep.Title = fmt.Sprintf("Attacks, last %d days", p.days)
		var total, blocked int64
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(events),0),COALESCE(sum(events) FILTER (WHERE action IN ('block','ban','denied','rate_limited','challenge')),0) FROM sec_event_hours WHERE `+hourWhere, envArgs...).Scan(&total, &blocked)
		rep.Summary = append(rep.Summary, ReportField{"Events", n64(total)}, ReportField{"Blocked or Banned", n64(blocked)})
		bySource := table("By Source", "Source", "Action", "Events")
		if rows, err := m.DB.Query(ctx, `SELECT source,action,sum(events) FROM sec_event_hours WHERE `+hourWhere+` GROUP BY 1,2 ORDER BY 3 DESC`, envArgs...); err == nil {
			for rows.Next() {
				var src, act string
				var n int64
				if rows.Scan(&src, &act, &n) == nil {
					bySource.add(src, act, n64(n))
				}
			}
			rows.Close()
		}
		byDay := table("By Day", "Day", "Events", "Blocked or Banned")
		if rows, err := m.DB.Query(ctx, `SELECT to_char(date_trunc('day',hour AT TIME ZONE 'UTC'),'YYYY-MM-DD'),sum(events),COALESCE(sum(events) FILTER (WHERE action IN ('block','ban','denied','rate_limited','challenge')),0)
 FROM sec_event_hours WHERE `+hourWhere+` GROUP BY 1 ORDER BY 1`, envArgs...); err == nil {
			for rows.Next() {
				var d string
				var a, b int64
				if rows.Scan(&d, &a, &b) == nil {
					byDay.add(d, n64(a), n64(b))
				}
			}
			rows.Close()
		}
		hours := p.days * 24
		if hours > s.EventDays*24 {
			hours = s.EventDays * 24
		}
		top := table("Top Attackers", "Address", "Events", "Servers", "Sources", "Country", "ASN", "Last Seen")
		if list, err := m.topAttackers(ctx, sc, hours, 50); err == nil {
			for _, a := range list {
				top.add(a.Address, n64(a.Events), strconv.Itoa(a.Servers), strings.Join(a.Sources, ", "), a.Geo, a.ASOrg, a.LastSeen.UTC().Format(time.RFC3339))
			}
		}
		ports := table("Top Ports", "Port", "Events")
		rules := table("Top Rules", "Rule", "Events")
		for _, x := range []struct {
			col string
			t   *ReportTable
		}{{"COALESCE(port::text,'')", &ports}, {"rule", &rules}} {
			rows, err := m.DB.Query(ctx, `SELECT `+x.col+`,sum(weight) FROM sec_events WHERE (environment_id = ANY($1::uuid[]) OR ($2 AND environment_id IS NULL)) AND at >= $3
 AND action IN ('block','ban','denied','rate_limited','challenge') GROUP BY 1 HAVING `+x.col+`<>'' ORDER BY 2 DESC LIMIT 25`, envArgs...)
			if err != nil {
				continue
			}
			for rows.Next() {
				var k string
				var n int64
				if rows.Scan(&k, &n) == nil {
					x.t.add(k, n64(n))
				}
			}
			rows.Close()
		}
		rep.Tables = append(rep.Tables, byDay, bySource, top, ports, rules)
	case "exposure":
		rep.Title = fmt.Sprintf("Exposure, last %d days", p.days)
		var opened, resolved, open int64
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE first_seen >= $2),count(*) FILTER (WHERE resolved_at >= $2),count(*) FILTER (WHERE status IN ('open','acknowledged'))
 FROM sec_exposure_findings WHERE environment_id::text = ANY($1)`, sc.envs, from).Scan(&opened, &resolved, &open)
		rep.Summary = append(rep.Summary, ReportField{"Found in Period", n64(opened)}, ReportField{"Resolved in Period", n64(resolved)}, ReportField{"Open Now", n64(open)})
		list := table("Findings", "Server", "Kind", "Severity", "Title", "Status", "First Seen", "Last Seen")
		if rows, err := m.DB.Query(ctx, `SELECT e.name,f.kind,f.severity,f.title,f.status,f.first_seen,f.last_seen FROM sec_exposure_findings f JOIN environments e ON e.id=f.environment_id
 WHERE f.environment_id::text = ANY($1) AND (f.status IN ('open','acknowledged') OR f.last_seen >= $2)
 ORDER BY CASE f.severity WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END,f.last_seen DESC LIMIT 1000`, sc.envs, from); err == nil {
			for rows.Next() {
				var srv, kind, sev, title, status string
				var first, last time.Time
				if rows.Scan(&srv, &kind, &sev, &title, &status, &first, &last) == nil {
					list.add(srv, kind, sev, title, status, first.UTC().Format(time.RFC3339), last.UTC().Format(time.RFC3339))
				}
			}
			rows.Close()
		}
		rep.Tables = append(rep.Tables, list)
	case "bans":
		rep.Title = fmt.Sprintf("Bans, last %d days", p.days)
		byDay := table("Bans by Day", "Day", "Source", "Bans")
		var bans int64
		if rows, err := m.DB.Query(ctx, `SELECT to_char(date_trunc('day',hour AT TIME ZONE 'UTC'),'YYYY-MM-DD'),source,sum(events) FROM sec_event_hours WHERE `+hourWhere+` AND action='ban' GROUP BY 1,2 ORDER BY 1,2`, envArgs...); err == nil {
			for rows.Next() {
				var d, src string
				var n int64
				if rows.Scan(&d, &src, &n) == nil {
					byDay.add(d, src, n64(n))
					bans += n
				}
			}
			rows.Close()
		}
		responses := table("Active Response", "Rule", "State", "Responses")
		var made int64
		if rows, err := m.DB.Query(ctx, `SELECT rule_name,state,count(*) FROM fw_active_responses WHERE created_at >= $1 AND ($2 OR (cardinality(environment_ids)>0 AND environment_ids <@ $3::uuid[]))
 GROUP BY 1,2 ORDER BY 3 DESC`, from, u.Role == "admin", sc.envs); err == nil {
			for rows.Next() {
				var rule, state string
				var n int64
				if rows.Scan(&rule, &state, &n) == nil {
					responses.add(rule, state, n64(n))
					made += n
				}
			}
			rows.Close()
		}
		rep.Summary = append(rep.Summary, ReportField{"Bans", n64(bans)}, ReportField{"Active Responses", n64(made)})
		rep.Tables = append(rep.Tables, byDay, responses)
		if u.Role == "admin" {
			cf := table("Cloudflare Rules", "Zone", "Mode", "Value", "State", "Source", "Created")
			if rows, err := m.DB.Query(ctx, `SELECT zone_name,mode,value,state,source,created_at FROM fw_cloudflare_rules WHERE kind='access_rule' AND created_at >= $1 ORDER BY created_at DESC LIMIT 1000`, from); err == nil {
				for rows.Next() {
					var zone, mode, value, state, src string
					var at time.Time
					if rows.Scan(&zone, &mode, &value, &state, &src, &at) == nil {
						cf.add(zone, mode, value, state, src, at.UTC().Format(time.RFC3339))
					}
				}
				rows.Close()
			}
			rep.Tables = append(rep.Tables, cf)
		}
	case "hunt":
		h, err := scanHunt(m.DB.QueryRow(ctx, `SELECT `+huntColumns+` FROM fw_hunts WHERE id=$1 AND archived_at IS NULL AND (owner_id=$2 OR shared)`, p.hunt, u.ID), u)
		if err != nil {
			return rep, errNoHunt
		}
		q := h.Query
		q.Hours = min(p.days*24, 720)
		rep.Title = "Hunt: " + h.Name
		rep.From = now.Add(-time.Duration(q.Hours) * time.Hour)
		res, err := m.runHunt(ctx, u, q, 0, 1000, true)
		if err != nil {
			return rep, err
		}
		rep.Summary = append(rep.Summary, ReportField{"Events", n64(res.Total)})
		ev := table("Events", "Time", "Source", "Action", "Address", "Port", "Rule", "Server", "Host", "Path", "Status")
		for _, e := range res.Events {
			ev.add(e.At.UTC().Format(time.RFC3339), e.Source, e.Action, e.SrcIP, itoa0(e.Port), e.Rule, e.Server, e.Host, e.Path, itoa0(e.Status))
		}
		bySource := table("By Source", "Source", "Events")
		for _, c := range res.Facets.Sources {
			bySource.add(c.Name, n64(c.Count))
		}
		rep.Tables = append(rep.Tables, bySource, ev)
	}
	return rep, nil
}

var errNoHunt = errors.New("Saved hunt not found")

// CSV renders a report: one CSV per table in a single file, each table
// after a line naming it, cells guarded against formulas.
func (r Report) CSV() []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write([]string{csvSafe(r.Title), r.From.Format(time.RFC3339), r.To.Format(time.RFC3339), csvSafe(r.Scope)})
	for _, f := range r.Summary {
		_ = w.Write([]string{csvSafe(f.Label), csvSafe(f.Value)})
	}
	for _, t := range r.Tables {
		_ = w.Write([]string{})
		_ = w.Write([]string{csvSafe(t.Name)})
		_ = w.Write(t.Columns)
		for _, row := range t.Rows {
			out := make([]string, len(row))
			for i, c := range row {
				out[i] = csvSafe(c)
			}
			_ = w.Write(out)
		}
	}
	w.Flush()
	return b.Bytes()
}

// PDF renders a report; the same report gives the same bytes.
func (r Report) PDF() ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetCatalogSort(true)
	pdf.SetCreationDate(r.GeneratedAt)
	pdf.SetModificationDate(r.GeneratedAt)
	pdf.SetTitle(r.Title, true)
	pdf.SetCreator("WeManageIt", true)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-12)
		pdf.SetFont("Helvetica", "", 7)
		pdf.CellFormat(0, 6, tr(fmt.Sprintf("WeManageIt · %s · generated %s · page %d", r.Title, r.GeneratedAt.Format(time.RFC3339), pdf.PageNo())), "", 0, "L", false, 0, "")
	})
	pdf.AddPage()
	pdflogo.Draw(pdf)
	pdf.SetFont("Helvetica", "B", 18)
	pdf.CellFormat(0, 12, tr(r.Title), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 10)
	for _, line := range []string{"Scope: " + r.Scope, "Period: " + r.From.Format(time.RFC3339) + " to " + r.To.Format(time.RFC3339)} {
		pdf.CellFormat(0, 6, tr(line), "", 1, "L", false, 0, "")
	}
	for _, n := range r.Notes {
		pdf.SetFont("Helvetica", "I", 8)
		pdf.MultiCell(0, 5, tr(n), "", "L", false)
	}
	pdf.Ln(3)
	pdf.SetFont("Helvetica", "", 10)
	for _, f := range r.Summary {
		pdf.CellFormat(60, 6, tr(f.Label), "", 0, "L", false, 0, "")
		pdf.CellFormat(0, 6, tr(f.Value), "", 1, "L", false, 0, "")
	}
	pageW, _ := pdf.GetPageSize()
	left, _, right, _ := pdf.GetMargins()
	usable := pageW - left - right
	for _, t := range r.Tables {
		pdf.Ln(4)
		pdf.SetFont("Helvetica", "B", 12)
		pdf.CellFormat(0, 8, tr(t.Name), "", 1, "L", false, 0, "")
		if len(t.Columns) == 0 {
			continue
		}
		width := usable / float64(len(t.Columns))
		header := func() {
			pdf.SetFont("Helvetica", "B", 8)
			pdf.SetFillColor(235, 235, 235)
			for _, c := range t.Columns {
				pdf.CellFormat(width, 6, tr(c), "1", 0, "L", true, 0, "")
			}
			pdf.Ln(-1)
			pdf.SetFont("Helvetica", "", 7)
		}
		header()
		if len(t.Rows) == 0 {
			pdf.CellFormat(usable, 6, "None.", "1", 1, "L", false, 0, "")
		}
		for _, row := range t.Rows {
			if pdf.GetY() > 185 {
				pdf.AddPage()
				header()
			}
			for _, c := range row {
				if r := []rune(c); len(r) > 60 {
					c = string(r[:57]) + "..."
				}
				pdf.CellFormat(width, 5, tr(c), "1", 0, "L", false, 0, "")
			}
			pdf.Ln(-1)
		}
	}
	var b bytes.Buffer
	if err := pdf.Output(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

var reportHTML = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>{{.Title}}</title>
<style>body{font:14px/1.5 system-ui,sans-serif;margin:2rem;color:#111}table{border-collapse:collapse;margin:0 0 1.5rem}th,td{border:1px solid #bbb;padding:.25rem .5rem;text-align:left}th{background:#eee}</style></head>
<body><h1>{{.Title}}</h1><p>Scope: {{.Scope}}<br>Period: {{.From.Format "2006-01-02 15:04 MST"}} to {{.To.Format "2006-01-02 15:04 MST"}}</p>
{{range .Notes}}<p><em>{{.}}</em></p>{{end}}
<dl>{{range .Summary}}<dt>{{.Label}}</dt><dd>{{.Value}}</dd>{{end}}</dl>
{{range .Tables}}<h2>{{.Name}}</h2><table><thead><tr>{{range .Columns}}<th scope="col">{{.}}</th>{{end}}</tr></thead><tbody>
{{range .Rows}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>{{else}}<tr><td colspan="{{len .Columns}}">None.</td></tr>{{end}}</tbody></table>{{if .More}}<p>More rows were left out.</p>{{end}}{{end}}
</body></html>`))

// HTML renders a report as a page with every value escaped.
func (r Report) HTML() ([]byte, error) {
	var b bytes.Buffer
	err := reportHTML.Execute(&b, r)
	return b.Bytes(), err
}

// writeReport answers a report in a format.
func writeReport(w http.ResponseWriter, rep Report, format, name string) error {
	var body []byte
	var ctype, ext string
	var err error
	switch format {
	case "", "json":
		body, err = json.Marshal(rep)
		ctype, ext = "application/json", "json"
	case "csv":
		body, ctype, ext = rep.CSV(), "text/csv; charset=utf-8", "csv"
	case "pdf":
		body, err = rep.PDF()
		ctype, ext = "application/pdf", "pdf"
	case "html":
		body, err = rep.HTML()
		ctype, ext = "text/html; charset=utf-8", "html"
	default:
		return errors.New("format is json, csv, pdf or html")
	}
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-WMI-Report-SHA256", hex.EncodeToString(sum[:]))
	if format != "" && format != "json" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+safeFileName(name)+`.`+ext+`"`)
	}
	// Whatever the format, a report opened in a browser runs no script and
	// loads nothing: the HTML one is a sandboxed page with inline styles.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	_, _ = w.Write(body)
	return nil
}

// safeFileName keeps letters, digits, hyphens and underscores of a
// download's name, so nothing a person or a source chose can break out of
// the Content-Disposition header.
func safeFileName(s string) string {
	b := []byte{}
	for i := 0; i < len(s) && len(b) < 100; i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			b = append(b, c)
		}
	}
	if len(b) == 0 {
		return "firewall-report"
	}
	return string(b)
}

func validFormat(f string) bool {
	return f == "" || f == "json" || f == "csv" || f == "pdf" || f == "html"
}

func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := r.URL.Query()
	p := reportParams{kind: r.PathValue("kind"), hunt: q.Get("hunt"), days: 7}
	if d := q.Get("days"); d != "" {
		p.days, _ = strconv.Atoi(d)
	}
	format := q.Get("format")
	if !validFormat(format) {
		platform.Error(w, 400, "format is json, csv, pdf or html")
		return
	}
	if err := p.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	rep, err := m.buildReport(ctx, u, p)
	if errors.Is(err, errNoHunt) {
		platform.Error(w, 404, err.Error())
		return
	}
	if errors.Is(err, errNotReadable) {
		platform.Error(w, 403, err.Error())
		return
	}
	if errors.Is(err, errHuntBusy) {
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 429, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Building the report failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.report", p.kind, "success", map[string]any{"days": p.days, "format": firstNonEmpty(format, "json"), "hunt": p.hunt}))
	if err := writeReport(w, rep, format, "firewall-"+p.kind+"-"+rep.GeneratedAt.Format("20060102")); err != nil {
		platform.Error(w, 500, "Rendering the report failed")
	}
}

// Schedule is a report schedule.
type Schedule struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	HuntID      string     `json:"huntId,omitempty"`
	Cadence     string     `json:"cadence"`
	Enabled     bool       `json:"enabled"`
	OwnerID     string     `json:"ownerId"`
	Owner       string     `json:"owner"`
	Version     int        `json:"version"`
	NextAt      time.Time  `json:"nextAt"`
	LastAt      *time.Time `json:"lastAt"`
	LastState   string     `json:"lastState"`
	LastMessage string     `json:"lastMessage"`
}

// ScheduleInput is a schedule to save.
type ScheduleInput struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	HuntID  string `json:"huntId"`
	Cadence string `json:"cadence"`
	Enabled bool   `json:"enabled"`
	Version int    `json:"version"`
}

// ReportRun is a kept run of a schedule.
type ReportRun struct {
	ID         string    `json:"id"`
	ScheduleID string    `json:"scheduleId"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	SHA256     string    `json:"sha256"`
	Size       int       `json:"size"`
	Redacted   bool      `json:"redacted"`
	CreatedAt  time.Time `json:"createdAt"`
}

// ReportsView is the Reports tab.
type ReportsView struct {
	Kinds     []string    `json:"kinds"`
	Schedules []Schedule  `json:"schedules"`
	Runs      []ReportRun `json:"runs"`
	// CanSchedule is whether the caller may schedule reports.
	CanSchedule bool `json:"canSchedule"`
}

var cadenceDays = map[string]int{"daily": 1, "weekly": 7, "monthly": 30}

func (in *ScheduleInput) check() error {
	in.Name = printable(strings.TrimSpace(in.Name), 120)
	if in.Name == "" {
		return errors.New("Name the schedule")
	}
	if _, ok := cadenceDays[in.Cadence]; !ok {
		return errors.New("Schedules run daily, weekly or monthly")
	}
	if in.Kind != "hunt" {
		in.HuntID = ""
	}
	return reportParams{kind: in.Kind, days: cadenceDays[in.Cadence], hunt: in.HuntID}.check()
}

const scheduleColumns = `id::text,name,kind,COALESCE(hunt_id::text,''),cadence,enabled,owner_id,owner_name,version,next_at,last_at,last_state,last_message`

func scanSchedule(row pgx.Row) (Schedule, error) {
	var s Schedule
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.HuntID, &s.Cadence, &s.Enabled, &s.OwnerID, &s.Owner, &s.Version, &s.NextAt, &s.LastAt, &s.LastState, &s.LastMessage)
	return s, err
}

func (m *Module) listReports(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	admin := u.Role == "admin"
	v := ReportsView{Kinds: ReportKinds, Schedules: []Schedule{}, Runs: []ReportRun{}, CanSchedule: m.mayInvestigate(ctx, u)}
	rows, err := m.DB.Query(ctx, `SELECT `+scheduleColumns+` FROM fw_report_schedules WHERE archived_at IS NULL AND ($1 OR owner_id=$2) ORDER BY lower(name)`, admin, u.ID)
	if err != nil {
		platform.Error(w, 500, "Reading the reports failed")
		return
	}
	for rows.Next() {
		if s, err := scanSchedule(rows); err == nil {
			v.Schedules = append(v.Schedules, s)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT id::text,COALESCE(schedule_id::text,''),kind,title,period_from,period_to,sha256,size,redacted,created_at FROM fw_report_runs
 WHERE ($1 OR owner_id=$2) ORDER BY created_at DESC LIMIT 50`, admin, u.ID)
	if err != nil {
		platform.Error(w, 500, "Reading the reports failed")
		return
	}
	for rows.Next() {
		var x ReportRun
		if rows.Scan(&x.ID, &x.ScheduleID, &x.Kind, &x.Title, &x.From, &x.To, &x.SHA256, &x.Size, &x.Redacted, &x.CreatedAt) == nil {
			v.Runs = append(v.Runs, x)
		}
	}
	rows.Close()
	platform.JSON(w, 200, v)
}

// nextRun is the first run time of a cadence after now: 06:00 UTC on the
// next day, Monday or first of the month.
func nextRun(cadence string, now time.Time) time.Time {
	now = now.UTC()
	t := time.Date(now.Year(), now.Month(), now.Day(), 6, 0, 0, 0, time.UTC)
	switch cadence {
	case "weekly":
		for !t.After(now) || t.Weekday() != time.Monday {
			t = t.AddDate(0, 0, 1)
		}
	case "monthly":
		t = time.Date(now.Year(), now.Month(), 1, 6, 0, 0, 0, time.UTC)
		for !t.After(now) {
			t = t.AddDate(0, 1, 0)
		}
	default:
		for !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
	}
	return t
}

func (m *Module) createSchedule(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Scheduling reports needs the Firewall Investigations right")
		return
	}
	var in ScheduleInput
	if err := decodeLimited(w, r, &in, 8<<10); err != nil {
		platform.Error(w, 400, "Invalid schedule")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.HuntID != "" && !m.huntUsable(ctx, u, in.HuntID) {
		platform.Error(w, 404, "Saved hunt not found")
		return
	}
	var n int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM fw_report_schedules WHERE owner_id=$1 AND archived_at IS NULL`, u.ID).Scan(&n)
	if n >= schedulesPerPerson {
		platform.Error(w, 409, "Archive a schedule first: each person keeps at most 20")
		return
	}
	now := m.now().UTC()
	id := platform.ID()
	s, err := scanSchedule(m.DB.QueryRow(ctx, `INSERT INTO fw_report_schedules(id,name,kind,hunt_id,cadence,enabled,owner_id,owner_name,next_at,created_at,updated_at)
 VALUES($1,$2,$3,NULLIF($4,'')::uuid,$5,$6,$7,$8,$9,$10,$10) RETURNING `+scheduleColumns, id, in.Name, in.Kind, in.HuntID, in.Cadence, in.Enabled, u.ID, u.Username, nextRun(in.Cadence, now), now))
	if err != nil {
		platform.Error(w, 500, "Saving the schedule failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.report.schedule.create", id, "success", map[string]any{"name": in.Name, "kind": in.Kind, "cadence": in.Cadence}))
	live.Publish(ctx, m.DB, "/firewall/reports")
	platform.JSON(w, 201, s)
}

// huntUsable: a saved hunt the person owns or that is shared.
func (m *Module) huntUsable(ctx context.Context, u platform.User, id string) bool {
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT true FROM fw_hunts WHERE id=$1 AND archived_at IS NULL AND (owner_id=$2 OR shared)`, id, u.ID).Scan(&ok)
	return ok
}

// ownSchedule reads a schedule its owner or an administrator may change;
// both still need the right.
func (m *Module) ownSchedule(w http.ResponseWriter, r *http.Request) (Schedule, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := r.PathValue("id")
	if !uuidLike(id) {
		platform.Error(w, 404, "Schedule not found")
		return Schedule{}, false
	}
	s, err := scanSchedule(m.DB.QueryRow(ctx, `SELECT `+scheduleColumns+` FROM fw_report_schedules WHERE id=$1 AND archived_at IS NULL`, id))
	if err != nil || (s.OwnerID != u.ID && u.Role != "admin") {
		platform.Error(w, 404, "Schedule not found")
		return Schedule{}, false
	}
	if !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Scheduling reports needs the Firewall Investigations right")
		return Schedule{}, false
	}
	return s, true
}

func (m *Module) saveSchedule(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	old, ok := m.ownSchedule(w, r)
	if !ok {
		return
	}
	var in ScheduleInput
	if err := decodeLimited(w, r, &in, 8<<10); err != nil {
		platform.Error(w, 400, "Invalid schedule")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.HuntID != "" && in.HuntID != old.HuntID && !m.huntUsable(ctx, u, in.HuntID) {
		platform.Error(w, 404, "Saved hunt not found")
		return
	}
	next := old.NextAt
	if in.Cadence != old.Cadence {
		next = nextRun(in.Cadence, m.now())
	}
	s, err := scanSchedule(m.DB.QueryRow(ctx, `UPDATE fw_report_schedules SET name=$2,kind=$3,hunt_id=NULLIF($4,'')::uuid,cadence=$5,enabled=$6,next_at=$7,version=version+1,updated_at=$8
 WHERE id=$1 AND version=$9 AND archived_at IS NULL RETURNING `+scheduleColumns, old.ID, in.Name, in.Kind, in.HuntID, in.Cadence, in.Enabled, next, m.now().UTC(), in.Version))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The schedule changed; reload it")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Saving the schedule failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.report.schedule.update", old.ID, "success", map[string]any{"name": in.Name, "kind": in.Kind, "cadence": in.Cadence, "enabled": in.Enabled}))
	live.Publish(ctx, m.DB, "/firewall/reports")
	platform.JSON(w, 200, s)
}

func (m *Module) archiveSchedule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, ok := m.ownSchedule(w, r)
	if !ok {
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE fw_report_schedules SET archived_at=$2,enabled=false WHERE id=$1`, s.ID, m.now().UTC()); err != nil {
		platform.Error(w, 500, "Archiving the schedule failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.report.schedule.archive", s.ID, "success", map[string]any{"name": s.Name}))
	live.Publish(ctx, m.DB, "/firewall/reports")
	w.WriteHeader(204)
}

func (m *Module) runScheduleNow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, ok := m.ownSchedule(w, r)
	if !ok {
		return
	}
	run, err := m.runSchedule(ctx, s, false)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.report.schedule.run", s.ID, "success", map[string]any{"run": run.ID}))
	live.Publish(ctx, m.DB, "/firewall/reports")
	platform.JSON(w, 200, run)
}

// runSchedule builds a schedule's report as its owner and keeps it.
// scheduled says the loop ran it (it then moves next_at on).
func (m *Module) runSchedule(ctx context.Context, s Schedule, scheduled bool) (ReportRun, error) {
	now := m.now().UTC()
	finish := func(state, msg string) {
		next := s.NextAt
		if scheduled {
			next = nextRun(s.Cadence, now)
		}
		_, _ = m.DB.Exec(ctx, `UPDATE fw_report_schedules SET last_at=$2,last_state=$3,last_message=$4,next_at=$5 WHERE id=$1`, s.ID, now, state, msg, next)
	}
	if m.ActiveUser == nil {
		finish("skipped", "Owners cannot be checked")
		return ReportRun{}, errors.New("Owners cannot be checked")
	}
	owner, ok := m.ActiveUser(ctx, s.OwnerID)
	if !ok {
		finish("skipped", "The owner is no longer active")
		return ReportRun{}, errors.New("The schedule's owner is no longer active")
	}
	// The owner's access now, not when they scheduled it: the right, their
	// role and the Servers they may read.
	if !m.mayInvestigate(ctx, owner) {
		finish("skipped", "The owner no longer holds the Firewall Investigations right")
		return ReportRun{}, errors.New("The schedule's owner no longer holds the Firewall Investigations right")
	}
	sc, err := m.scopeOf(ctx, owner)
	if err != nil {
		finish("failed", "Reading the owner's access failed")
		return ReportRun{}, err
	}
	rep, err := m.buildReport(ctx, owner, reportParams{kind: s.Kind, days: cadenceDays[s.Cadence], hunt: s.HuntID})
	if err != nil {
		finish("failed", printable(err.Error(), 200))
		return ReportRun{}, err
	}
	body, _ := json.Marshal(rep)
	for len(body) > reportMaxBytes {
		// Halve the largest table until the run fits.
		big := 0
		for i, t := range rep.Tables {
			if len(t.Rows) > len(rep.Tables[big].Rows) {
				big = i
			}
		}
		t := &rep.Tables[big]
		if len(t.Rows) == 0 {
			break
		}
		t.Rows, t.More = t.Rows[:len(t.Rows)/2], true
		body, _ = json.Marshal(rep)
	}
	sum := sha256.Sum256(body)
	run := ReportRun{ID: platform.ID(), ScheduleID: s.ID, Kind: s.Kind, Title: rep.Title, From: rep.From, To: rep.To, SHA256: hex.EncodeToString(sum[:]), Size: len(body), CreatedAt: now}
	if _, err := m.DB.Exec(ctx, `INSERT INTO fw_report_runs(id,schedule_id,kind,title,owner_id,period_from,period_to,report,sha256,size,created_at,environment_ids,all_servers)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		run.ID, s.ID, s.Kind, rep.Title, s.OwnerID, rep.From, rep.To, body, run.SHA256, run.Size, now, sc.envs, sc.all); err != nil {
		finish("failed", "Keeping the report failed")
		return ReportRun{}, err
	}
	finish("done", "")
	if m.Notify != nil {
		summary := map[string]string{}
		for _, f := range rep.Summary {
			summary[f.Label] = f.Value
		}
		// Names are people's text and may hold an address; the notice
		// carries counts only.
		m.Notify(ctx, ReportNotice{RunID: run.ID, ScheduleID: s.ID, Schedule: withoutAddresses(s.Name), Kind: s.Kind, Title: withoutAddresses(rep.Title), OwnerID: s.OwnerID, Summary: summary,
			Link: "#Firewall?tab=reports&run=" + run.ID})
	}
	return run, nil
}

// runDueSchedules runs schedules whose time came, a few at a time.
func (m *Module) runDueSchedules(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT `+scheduleColumns+` FROM fw_report_schedules WHERE enabled AND archived_at IS NULL AND next_at <= $1 ORDER BY next_at LIMIT 10`, m.now())
	if err != nil {
		return
	}
	var due []Schedule
	for rows.Next() {
		if s, err := scanSchedule(rows); err == nil {
			due = append(due, s)
		}
	}
	rows.Close()
	for _, s := range due {
		if _, err := m.runSchedule(ctx, s, true); err != nil && ctx.Err() == nil {
			slog.InfoContext(ctx, "Firewall: a scheduled report did not run", "schedule", s.ID, "error", err)
		}
	}
	if len(due) > 0 {
		live.Publish(ctx, m.DB, "/firewall/reports")
	}
}

func (m *Module) reportRun(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := r.PathValue("id")
	format := r.URL.Query().Get("format")
	if !uuidLike(id) {
		platform.Error(w, 404, "Report not found")
		return
	}
	if !validFormat(format) {
		platform.Error(w, 400, "format is json, csv, pdf or html")
		return
	}
	var owner string
	var body []byte
	var envs []string
	var all bool
	if err := m.DB.QueryRow(ctx, `SELECT owner_id,report,environment_ids,all_servers FROM fw_report_runs WHERE id=$1`, id).Scan(&owner, &body, &envs, &all); err != nil || (owner != u.ID && u.Role != "admin") {
		platform.Error(w, 404, "Report not found")
		return
	}
	if ok, err := m.runReadable(ctx, u, envs, all); err != nil {
		platform.Error(w, 500, "Reading the report failed")
		return
	} else if !ok {
		platform.Error(w, 403, "This report covers Servers you may no longer read")
		return
	}
	var rep Report
	if err := json.Unmarshal(body, &rep); err != nil {
		platform.Error(w, 500, "Reading the report failed")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.report.read", id, "success", map[string]any{"format": firstNonEmpty(format, "json")}))
	if err := writeReport(w, rep, format, "firewall-"+rep.Kind+"-"+rep.GeneratedAt.Format("20060102")); err != nil {
		platform.Error(w, 500, "Rendering the report failed")
	}
}

// withoutAddresses replaces each address or range written in a text with
// "an address".
func withoutAddresses(s string) string {
	var b strings.Builder
	last := 0
	for _, loc := range ipLiteral.FindAllStringIndex(s, -1) {
		if _, err := netip.ParseAddr(s[loc[0]:loc[1]]); err != nil {
			continue
		}
		end := loc[1]
		if end < len(s) && s[end] == '/' {
			for end++; end < len(s) && end-loc[1] <= 3 && s[end] >= '0' && s[end] <= '9'; end++ {
			}
		}
		b.WriteString(s[last:loc[0]])
		b.WriteString("an address")
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// runReadable decides who may read a kept run: administrators, and its
// owner while their access now still covers what the run covered (every
// Server it was built from that still exists, and Cloudflare when it held
// Cloudflare). Nobody else, whatever the run's ID.
func (m *Module) runReadable(ctx context.Context, u platform.User, envs []string, all bool) (bool, error) {
	if u.Role == "admin" {
		return true, nil
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return false, err
	}
	if all && !sc.all {
		return false, nil
	}
	var missing int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id::text = ANY($1) AND NOT (id::text = ANY($2))`, envs, sc.envs).Scan(&missing); err != nil {
		return false, err
	}
	return missing == 0, nil
}

// truncateReportRuns cuts addresses in kept runs older than FullIPDays to
// their networks, and removes runs older than reportRunDays.
func (m *Module) truncateReportRuns(ctx context.Context, s Settings) error {
	cut := m.now().Add(-time.Duration(s.FullIPDays) * 24 * time.Hour)
	rows, err := m.DB.Query(ctx, `SELECT id::text,report::text FROM fw_report_runs WHERE NOT redacted AND created_at < $1 LIMIT 500`, cut)
	if err != nil {
		return err
	}
	type run struct{ id, body string }
	var list []run
	for rows.Next() {
		var x run
		if rows.Scan(&x.id, &x.body) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		if _, err := m.DB.Exec(ctx, `UPDATE fw_report_runs SET report=$2::jsonb,redacted=true WHERE id=$1`, x.id, redactAddresses(x.body)); err != nil {
			return err
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM fw_report_runs WHERE created_at < $1`, m.now().Add(-reportRunDays*24*time.Hour))
	return err
}
