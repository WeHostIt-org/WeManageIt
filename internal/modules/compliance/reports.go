package compliance

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"

	"wemanageit/internal/datetime"
	"wemanageit/internal/pdflogo"
	"wemanageit/internal/platform"
)

// Disclaimer is printed on every framework view and report (design §4.2).
const Disclaimer = "Automated checks support these controls; they do not establish compliance. Control owners and auditors decide."

// Report is a generated report's content.
type Report struct {
	Kind        string            `json:"kind"`
	Title       string            `json:"title"`
	Scope       string            `json:"scope"`
	From        string            `json:"from"`
	To          string            `json:"to"`
	GeneratedAt time.Time         `json:"generatedAt"`
	Instance    string            `json:"instance"`
	Summary     map[string]string `json:"summary"`
	Tables      []Table           `json:"tables"`
	Disclaimer  string            `json:"disclaimer"`
	// Dates is how the PDF writes times: the reader's date and time
	// preferences (internal/datetime). JSON and CSV keep RFC 3339.
	Dates datetime.Prefs `json:"-"`
}

// Table is one table of a report.
type Table struct {
	Name    string     `json:"name"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

// ReportRecord is a generated report's record, for auditors to match a
// file to it by its hash.
type ReportRecord struct {
	ID     string          `json:"id"`
	Kind   string          `json:"kind"`
	Format string          `json:"format"`
	Params json.RawMessage `json:"params"`
	SHA256 string          `json:"sha256"`
	Size   int             `json:"size"`
	Actor  string          `json:"actor"`
	At     time.Time       `json:"at"`
}

var reportKinds = []string{"framework", "asset", "waivers", "drift", "admissions", "executive"}

// csvCell prevents formula injection in spreadsheets.
func csvCell(s string) string {
	if s != "" && strings.ContainsAny(s[:1], "=+-@\t\r") {
		return "'" + s
	}
	return s
}

func pctString(v *float64) string {
	if v == nil {
		return "—"
	}
	return strconv.FormatFloat(*v, 'f', 1, 64) + "%"
}

type reportParams struct {
	kind, framework, asset, scope string
	from, to                      time.Time
	user                          string
	reach                         platform.Reach
}

// buildReport assembles a report as the caller (their reach).
func (m *Module) buildReport(ctx context.Context, p reportParams) (Report, error) {
	rep := Report{Kind: p.kind, From: p.from.Format("2006-01-02"), To: p.to.Format("2006-01-02"), GeneratedAt: m.now().UTC(), Summary: map[string]string{},
		Tables: []Table{}, Disclaimer: Disclaimer, Scope: "assets visible to " + p.user, Instance: "WeManageIt"}
	if m.InstanceName != nil {
		rep.Instance = firstNonEmpty(m.InstanceName(ctx), rep.Instance)
	}
	rows, err := m.latestRows(ctx)
	if err != nil {
		return rep, err
	}
	maps, err := m.mappings(ctx)
	if err != nil {
		return rep, err
	}
	visibleRows := m.filterRows(ctx, rows, scopeFilter{framework: p.framework, asset: p.asset}, maps, p.reach)
	score := aggregate(visibleRows)
	rep.Summary["Effective score"] = pctString(score.Effective)
	rep.Summary["Raw score"] = pctString(score.Raw)
	rep.Summary["Assets"] = strconv.Itoa(score.Assets)
	rep.Summary["Checks passed"] = strconv.Itoa(score.Passed)
	rep.Summary["Checks failed"] = strconv.Itoa(score.Failed)
	rep.Summary["Waived"] = strconv.Itoa(score.Waived)
	switch p.kind {
	case "framework":
		if p.framework == "" {
			return rep, errors.New("Choose a framework")
		}
		list, err := m.frameworkList(ctx)
		if err != nil {
			return rep, err
		}
		i := slices.IndexFunc(list, func(f Framework) bool { return f.ID == p.framework })
		if i < 0 {
			return rep, errors.New("Unknown framework")
		}
		fw := list[i]
		rep.Title = fw.Name + " " + fw.Version
		states := controlStates(fw, visibleRows, maps)
		controls := Table{Name: "controls", Columns: []string{"Control", "Title", "State", "Checks", "Passed", "Failed", "Waived", "Manual evidence"}}
		manual := map[string]string{}
		mrows, err := m.DB.Query(ctx, `SELECT control,string_agg(period||': '||evidence||CASE WHEN link<>'' THEN ' ('||link||')' ELSE '' END,'; ' ORDER BY period) FROM compliance_manual WHERE framework_id=$1 GROUP BY control`, fw.ID)
		if err == nil {
			for mrows.Next() {
				var c, e string
				if mrows.Scan(&c, &e) == nil {
					manual[c] = e
				}
			}
			mrows.Close()
		}
		for _, c := range fw.Controls {
			checks := []string{}
			passed, failed, waived := 0, 0, 0
			for check, refs := range maps {
				for _, ref := range refs {
					if ref.Framework == fw.ID && ref.Control == c.Control {
						checks = append(checks, check)
					}
				}
			}
			sort.Strings(checks)
			for _, r := range visibleRows {
				if !slices.Contains(checks, r.check) {
					continue
				}
				switch {
				case r.status == "pass":
					passed++
				case (r.status == "fail" || r.status == "warn") && r.waived:
					waived++
				case r.status == "fail" || r.status == "warn":
					failed++
				}
			}
			controls.Rows = append(controls.Rows, []string{c.Control, c.Title, states[c.Control], strconv.Itoa(len(checks)), strconv.Itoa(passed), strconv.Itoa(failed), strconv.Itoa(waived), manual[c.Control]})
		}
		rep.Tables = append(rep.Tables, controls)
		rep.Tables = append(rep.Tables, m.findingsTable(ctx, findingFilter{State: "all", Framework: fw.ID, Limit: 10000}, p))
		rep.Tables = append(rep.Tables, m.waiversTable(ctx, p))
	case "asset":
		rep.Title = "Compliance of assets"
		if p.asset != "" {
			rep.Title = "Compliance of " + m.describe(ctx, p.asset).Name
		}
		results := Table{Name: "results", Columns: []string{"Asset", "Check", "Status", "Severity", "Waived"}}
		for _, r := range visibleRows {
			results.Rows = append(results.Rows, []string{r.asset, r.check, r.status, r.severity, strconv.FormatBool(r.waived)})
		}
		rep.Tables = append(rep.Tables, results, m.findingsTable(ctx, findingFilter{State: "open", Asset: p.asset, Limit: 10000}, p))
	case "waivers":
		rep.Title = "Accepted risk: waivers and exceptions"
		rep.Tables = append(rep.Tables, m.waiversTable(ctx, p))
	case "drift":
		rep.Title = "Configuration drift"
		t := Table{Name: "drift", Columns: []string{"Detector", "Asset", "Item", "Kind", "Desired", "Actual", "First seen", "Resolved"}}
		list, err := m.loadDrift(ctx, driftFilter{state: "all"}, p.reach)
		if err != nil {
			return rep, err
		}
		for _, d := range list {
			if d.LastSeen.Before(p.from) || d.FirstSeen.After(p.to) {
				continue
			}
			resolved := ""
			if d.ResolvedAt != nil {
				resolved = d.ResolvedAt.UTC().Format(time.RFC3339)
			}
			t.Rows = append(t.Rows, []string{d.Detector, d.Asset, d.Key, d.Kind, d.Desired, d.Actual, d.FirstSeen.UTC().Format(time.RFC3339), resolved})
		}
		rep.Tables = append(rep.Tables, t)
	case "admissions":
		rep.Title = "Change management: admission decisions"
		t := Table{Name: "admissions", Columns: []string{"At", "Hook", "Server", "Subject", "Outcome", "Actor", "Breaches", "Approval"}}
		arows, err := m.DB.Query(ctx, `SELECT `+admissionColumns+` FROM compliance_admissions WHERE at BETWEEN $1 AND $2 AND outcome<>'passed' ORDER BY at`, p.from, p.to)
		if err != nil {
			return rep, err
		}
		for arows.Next() {
			a, err := scanAdmission(arows)
			if err != nil || (a.Environment != "" && !platform.Everything(p.reach) && !p.reach("server", a.Environment)) {
				continue
			}
			names := []string{}
			for _, b := range a.Breaches {
				names = append(names, b.Name)
			}
			t.Rows = append(t.Rows, []string{a.At.UTC().Format(time.RFC3339), a.Hook, a.Environment, a.Subject, a.Outcome, a.Actor, strings.Join(names, "; "), a.Approval})
		}
		arows.Close()
		rep.Tables = append(rep.Tables, t)
	case "executive":
		rep.Title = "Compliance summary"
		t := Table{Name: "frameworks", Columns: []string{"Framework", "Effective", "Raw", "Passing controls", "Failing controls"}}
		list, err := m.frameworkList(ctx)
		if err != nil {
			return rep, err
		}
		for _, fw := range list {
			sub := m.filterRows(ctx, rows, scopeFilter{framework: fw.ID}, maps, p.reach)
			s := aggregate(sub)
			pass, fail := 0, 0
			for _, st := range controlStates(fw, sub, maps) {
				if st == "passing" {
					pass++
				}
				if st == "failing" {
					fail++
				}
			}
			t.Rows = append(t.Rows, []string{fw.Name, pctString(s.Effective), pctString(s.Raw), strconv.Itoa(pass), strconv.Itoa(fail)})
		}
		rep.Tables = append(rep.Tables, t)
		if platform.Everything(p.reach) {
			trend := Table{Name: "trend", Columns: []string{"Day", "Effective", "Raw"}}
			srows, err := m.DB.Query(ctx, `SELECT day::text,weighted_score,raw_score FROM compliance_scores WHERE scope='global' AND framework_id='' AND day BETWEEN $1 AND $2 ORDER BY day`, p.from, p.to)
			if err == nil {
				for srows.Next() {
					var day string
					var e, r float64
					if srows.Scan(&day, &e, &r) == nil {
						ev, rv := &e, &r
						if e < 0 {
							ev = nil
						}
						if r < 0 {
							rv = nil
						}
						trend.Rows = append(trend.Rows, []string{day, pctString(ev), pctString(rv)})
					}
				}
				srows.Close()
			}
			rep.Tables = append(rep.Tables, trend)
		}
	default:
		return rep, errors.New("Unknown report")
	}
	return rep, nil
}

func (m *Module) findingsTable(ctx context.Context, f findingFilter, p reportParams) Table {
	t := Table{Name: "findings", Columns: []string{"Severity", "State", "Check", "Title", "Asset", "Key", "First seen", "Last seen", "Resolved", "Waiver"}}
	page, err := m.queryFindings(ctx, f, p.reach)
	if err != nil {
		return t
	}
	for _, fd := range page.Items {
		if fd.LastSeen.Before(p.from) || fd.FirstSeen.After(p.to) {
			continue
		}
		resolved := ""
		if fd.ResolvedAt != nil {
			resolved = fd.ResolvedAt.UTC().Format(time.RFC3339)
		}
		t.Rows = append(t.Rows, []string{fd.Severity, fd.State, fd.Check, fd.Title, fd.Asset, fd.Key, fd.FirstSeen.UTC().Format(time.RFC3339), fd.LastSeen.UTC().Format(time.RFC3339), resolved, fd.Waiver})
	}
	return t
}

func (m *Module) waiversTable(ctx context.Context, p reportParams) Table {
	t := Table{Name: "waivers", Columns: []string{"Source", "Kind", "Severity", "Status", "Owner", "Reason", "Expires", "Created by", "Decided by", "Covered"}}
	rows, err := m.DB.Query(ctx, `SELECT `+waiverColumns+` FROM compliance_waivers w LEFT JOIN users u ON u.id=w.owner_id WHERE w.created_at<=$2 AND (w.expires_at>=$1) ORDER BY w.expires_at`, p.from, p.to)
	if err == nil {
		for rows.Next() {
			w, err := scanWaiver(rows)
			if err != nil || !waiverVisible(p.reach, w) {
				continue
			}
			t.Rows = append(t.Rows, []string{"compliance", w.Kind, w.Severity, w.Status, w.OwnerName, w.Reason, w.ExpiresAt.UTC().Format("2006-01-02"), w.CreatedBy, w.DecidedBy, strconv.Itoa(w.Covered)})
		}
		rows.Close()
	}
	vrows, err := m.DB.Query(ctx, `SELECT kind,status,requester,justification,expires_at,decided_by FROM vuln_exceptions WHERE requested_at<=$2 AND expires_at>=$1 ORDER BY expires_at`, p.from, p.to)
	if err == nil {
		for vrows.Next() {
			var kind, status, requester, reason, decided string
			var expires time.Time
			if vrows.Scan(&kind, &status, &requester, &reason, &expires, &decided) == nil {
				t.Rows = append(t.Rows, []string{"vulnerabilities", kind, "", status, requester, reason, expires.UTC().Format("2006-01-02"), requester, decided, ""})
			}
		}
		vrows.Close()
	}
	return t
}

// CSV renders a report: one CSV, or a ZIP of one CSV per table.
func (r Report) CSV() ([]byte, string, error) {
	render := func(t Table) []byte {
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		_ = w.Write(t.Columns)
		for _, row := range t.Rows {
			out := make([]string, len(row))
			for i, c := range row {
				out[i] = csvCell(c)
			}
			_ = w.Write(out)
		}
		w.Flush()
		return b.Bytes()
	}
	if len(r.Tables) == 1 {
		return render(r.Tables[0]), "text/csv; charset=utf-8", nil
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, t := range r.Tables {
		f, err := z.CreateHeader(&zip.FileHeader{Name: t.Name + ".csv", Method: zip.Deflate, Modified: r.GeneratedAt})
		if err != nil {
			return nil, "", err
		}
		_, _ = f.Write(render(t))
	}
	summary, _ := z.CreateHeader(&zip.FileHeader{Name: "summary.csv", Method: zip.Deflate, Modified: r.GeneratedAt})
	w := csv.NewWriter(summary)
	_ = w.Write([]string{"Field", "Value"})
	keys := make([]string, 0, len(r.Summary))
	for k := range r.Summary {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range append([]string{"Title", "Scope", "Period", "Generated", "Disclaimer"}, keys...) {
		v := r.Summary[k]
		switch k {
		case "Title":
			v = r.Title
		case "Scope":
			v = r.Scope
		case "Period":
			v = r.From + " – " + r.To
		case "Generated":
			v = r.GeneratedAt.Format(time.RFC3339)
		case "Disclaimer":
			v = r.Disclaimer
		}
		_ = w.Write([]string{k, csvCell(v)})
	}
	w.Flush()
	if err := z.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "application/zip", nil
}

// PDF renders a report with fpdf: a cover with the scope and period, the
// summary, then each table; every page's footer names the instance and the
// generation time. The output is the same for the same report.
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
		pdf.SetTextColor(110, 110, 110)
		pdf.CellFormat(0, 6, tr(fmt.Sprintf("%s · %s · generated %s · page %d", r.Instance, r.Title, r.Dates.Format(r.GeneratedAt), pdf.PageNo())), "", 0, "L", false, 0, "")
	})
	pdf.AddPage()
	pdflogo.Draw(pdf)
	pdf.SetFont("Helvetica", "B", 20)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(0, 14, tr(r.Title), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 11)
	for _, line := range []string{"Scope: " + r.Scope, "Period: " + r.From + " to " + r.To, "Generated: " + r.Dates.Format(r.GeneratedAt)} {
		pdf.CellFormat(0, 7, tr(line), "", 1, "L", false, 0, "")
	}
	pdf.Ln(3)
	pdf.SetFont("Helvetica", "I", 9)
	pdf.MultiCell(0, 5, tr(r.Disclaimer), "", "L", false)
	pdf.Ln(4)
	pdf.SetFont("Helvetica", "B", 12)
	pdf.CellFormat(0, 8, "Summary", "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 10)
	keys := make([]string, 0, len(r.Summary))
	for k := range r.Summary {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		pdf.CellFormat(60, 6, tr(k), "", 0, "L", false, 0, "")
		pdf.CellFormat(0, 6, tr(r.Summary[k]), "", 1, "L", false, 0, "")
	}
	pageW, _ := pdf.GetPageSize()
	left, _, right, _ := pdf.GetMargins()
	usable := pageW - left - right
	for _, t := range r.Tables {
		pdf.AddPage()
		pdf.SetFont("Helvetica", "B", 13)
		pdf.CellFormat(0, 9, tr(strings.ToUpper(t.Name[:1])+t.Name[1:]), "", 1, "L", false, 0, "")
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
				pdf.CellFormat(width, 5, tr(truncateRunes(c, int(width*0.9))), "1", 0, "L", false, 0, "")
			}
			pdf.Ln(-1)
		}
	}
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if n < 4 {
		n = 4
	}
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	kind := r.PathValue("kind")
	if !slices.Contains(reportKinds, kind) {
		platform.Error(w, 400, "The report is framework, asset, waivers, drift, admissions or executive")
		return
	}
	format := q.Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" && format != "pdf" {
		platform.Error(w, 400, "format is pdf, csv or json")
		return
	}
	from, to := m.now().AddDate(0, -1, 0), m.now()
	if v, err := time.Parse("2006-01-02", q.Get("from")); err == nil {
		from = v
	}
	if v, err := time.Parse("2006-01-02", q.Get("to")); err == nil {
		to = v.Add(24*time.Hour - time.Second)
	}
	if to.Before(from) || to.Sub(from) > 2*366*24*time.Hour {
		platform.Error(w, 400, "Choose a period of at most two years")
		return
	}
	reach := reachOf(r)
	asset := q.Get("asset")
	if asset != "" && (!validKey(asset) || !visible(reach, asset, "")) {
		platform.Error(w, 404, "Asset not found")
		return
	}
	u := platform.CurrentUser(r)
	rep, err := m.buildReport(ctx, reportParams{kind: kind, framework: q.Get("framework"), asset: asset, from: from, to: to, user: u.Username, reach: reach})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	rep.Dates = datetime.ForUser(ctx, m.DB, u.ID)
	var body []byte
	contentType, ext := "application/json", "json"
	switch format {
	case "json":
		body, err = json.MarshalIndent(rep, "", "  ")
	case "csv":
		body, contentType, err = rep.CSV()
		ext = "csv"
		if contentType == "application/zip" {
			ext = "zip"
		}
	case "pdf":
		body, err = rep.PDF()
		contentType, ext = "application/pdf", "pdf"
	}
	if err != nil {
		platform.Error(w, 500, "Could not render the report")
		return
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	params := map[string]any{"framework": q.Get("framework"), "asset": asset, "from": rep.From, "to": rep.To}
	id := platform.ID()
	_, _ = m.DB.Exec(ctx, `INSERT INTO compliance_reports(id,kind,format,params,sha256,size,actor) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, kind, format, jsonb(params), hash, len(body), u.Username)
	platform.Audit(m.DB, r, "compliance.report.download", kind+" "+format+" "+hash[:12], "success")
	name := "wemanageit-compliance-" + kind + "-" + rep.GeneratedAt.Format("20060102") + "." + ext
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-WMI-Report-SHA256", hash)
	if format != "json" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	}
	_, _ = w.Write(body)
}

func (m *Module) reportList(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,kind,format,params,sha256,size,actor,at FROM compliance_reports WHERE ($1 OR actor=$2) ORDER BY at DESC LIMIT 500`, u.Role == "admin", u.Username)
	if err != nil {
		platform.Error(w, 500, "Could not load reports")
		return
	}
	defer rows.Close()
	out := []ReportRecord{}
	for rows.Next() {
		var rec ReportRecord
		if rows.Scan(&rec.ID, &rec.Kind, &rec.Format, &rec.Params, &rec.SHA256, &rec.Size, &rec.Actor, &rec.At) == nil {
			out = append(out, rec)
		}
	}
	platform.JSON(w, 200, out)
}
