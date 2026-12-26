package secrets

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Reports are for an auditor: who can use what, who saw a value and why,
// what is rotated as its policy says, and where a rule was not followed.
// They hold metadata only.

// Report is one table.
type Report struct {
	Kind    string     `json:"kind"`
	Title   string     `json:"title"`
	From    time.Time  `json:"from"`
	To      time.Time  `json:"to"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	// Summary are the counts an auditor asks for first.
	Summary []ReportFact `json:"summary"`
	// Truncated: there were more rows than a report shows.
	Truncated bool `json:"truncated"`
}

// ReportFact is one count of the summary.
type ReportFact struct {
	Label string `json:"label"`
	Value int    `json:"value"`
}

const maxReport = 10000

var reportTitles = map[string]string{"rotation": "Rotation Compliance", "access": "Access Review", "reveals": "Reveals", "exceptions": "Exceptions"}

func (m *Module) registerReports(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-reports/{kind}", m.report)
}

func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	kind, days := r.PathValue("kind"), 90
	if s := r.URL.Query().Get("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 3650 {
			platform.Error(w, 400, "A report covers 1 to 3,650 days")
			return
		}
		days = n
	}
	if reportTitles[kind] == "" {
		platform.Error(w, 404, "Report not found")
		return
	}
	out, err := m.Report(r.Context(), kind, days)
	if err != nil {
		platform.Error(w, 500, "Could not make the report")
		return
	}
	platform.Audit(m.DB, r, "secret.report", kind, "success")
	if r.URL.Query().Get("format") != "csv" {
		platform.JSON(w, 200, out)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="secrets-`+kind+`.csv"`)
	c := csv.NewWriter(w)
	_ = c.Write(out.Columns)
	for _, row := range out.Rows {
		safe := make([]string, len(row))
		for i, s := range row {
			safe[i] = csvCell(s)
		}
		_ = c.Write(safe)
	}
	c.Flush()
}

// csvCell keeps a spreadsheet from reading a name as a formula.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func day(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04")
}

// Report makes one of the reports for the last days.
func (m *Module) Report(ctx context.Context, kind string, days int) (Report, error) {
	to := m.now()
	out := Report{Kind: kind, Title: reportTitles[kind], From: to.AddDate(0, 0, -days), To: to, Rows: [][]string{}, Summary: []ReportFact{}}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return out, err
	}
	switch kind {
	case "rotation":
		err = m.rotationReport(ctx, s, &out)
	case "access":
		err = m.accessReport(ctx, &out)
	case "reveals":
		err = m.revealReport(ctx, &out)
	case "exceptions":
		err = m.exceptionReport(ctx, s, &out)
	default:
		err = errors.New("unknown report")
	}
	if len(out.Rows) > maxReport {
		out.Rows, out.Truncated = out.Rows[:maxReport], true
	}
	return out, err
}

func (m *Module) rotationReport(ctx context.Context, s Settings, out *Report) error {
	out.Columns = []string{"Secret", "Kept In", "Owner", "Production", "Policy", "Every (Days)", "Last Changed", "State", "Last Rotation"}
	all, err := m.Inventory(ctx, false)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT p.secret_id::text,p.rotator,p.every_days,p.enabled,COALESCE((SELECT r.state FROM secret_rotation_runs r WHERE r.secret_id=p.secret_id ORDER BY r.created_at DESC LIMIT 1),'') FROM secret_rotation_policies p`)
	if err != nil {
		return err
	}
	type policy struct {
		ID, Rotator string
		Every       int
		Enabled     bool
		Last        string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[policy])
	if err != nil {
		return err
	}
	policies := map[string]policy{}
	for _, p := range list {
		policies[p.ID] = p
	}
	good, overdue, without := 0, 0, 0
	for _, x := range all.Items {
		if x.Source != SourceShared {
			continue
		}
		p, has := policies[x.ID]
		changed := latest(x.ChangedAt, x.CreatedAt)
		limit, name, every := s.StaleDays, "None", ""
		if has && p.Enabled {
			name = p.Rotator
			if p.Every > 0 {
				limit, every = p.Every, strconv.Itoa(p.Every)
			}
		} else {
			without++
		}
		state := "Compliant"
		if changed == nil || m.now().Sub(*changed) > time.Duration(limit)*24*time.Hour {
			state = "Overdue"
			overdue++
		} else {
			good++
		}
		out.Rows = append(out.Rows, []string{x.Name, x.SourceLabel, x.Owner, yes(x.Production), name, every, day(changed), state, p.Last})
	}
	out.Summary = []ReportFact{{"Compliant", good}, {"Overdue", overdue}, {"Without a Policy", without}}
	return nil
}

func yes(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

func (m *Module) accessReport(ctx context.Context, out *Report) error {
	out.Columns = []string{"Secret", "Held By", "Kind", "Rights", "Applies To", "State", "Given By", "Reason", "Since", "Ends", "Ended"}
	list, err := m.accesses(ctx, `g.secret_id IS NOT NULL AND (g.state IN ('active','waiting') OR g.created_at>$2 OR g.ended_at>$2)`, out.From)
	if err != nil {
		return err
	}
	active, endless, broad := 0, 0, 0
	for _, a := range list {
		if a.State == "active" {
			active++
			if a.ExpiresAt == nil {
				endless++
			}
			if a.AppliesKind == "any" {
				broad++
			}
		}
		place := "Anywhere"
		if a.AppliesKind != "any" {
			place = strings.ReplaceAll(a.AppliesKind, "_", " ") + " " + a.AppliesName
		}
		out.Rows = append(out.Rows, []string{a.SecretName, a.PrincipalName, a.PrincipalKind, strings.Join(a.Rights, " "), place, a.State, or(a.Approver, a.CreatedBy), a.Reason, day(&a.CreatedAt), day(a.ExpiresAt), day(a.EndedAt)})
	}
	out.Summary = []ReportFact{{"Active", active}, {"Without an End", endless}, {"Anywhere", broad}}
	return nil
}

func (m *Module) revealReport(ctx context.Context, out *Report) error {
	out.Columns = []string{"When", "Secret", "By", "How", "State", "Reason", "Approved By"}
	rows, err := m.DB.Query(ctx, `SELECT q.created_at,s.name,q.username,CASE WHEN q.break_glass THEN 'Break-Glass' WHEN q.reason LIKE 'Export: %' THEN 'Export' WHEN q.kind='store' THEN 'Moved to a Backend' ELSE 'Reveal' END,q.state,q.reason,q.approver
 FROM secret_requests q JOIN secret_inventory s ON s.id=q.secret_id WHERE q.kind IN ('reveal','store') AND q.created_at>$1 ORDER BY q.created_at DESC LIMIT $2`, out.From, maxReport+1)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		At                                   time.Time
		Name, By, How, State, Reason, Second string
	}])
	if err != nil {
		return err
	}
	shown, glass, alone := 0, 0, 0
	for _, x := range list {
		if x.State == "done" {
			shown++
			if x.Second == "" {
				alone++
			}
		}
		if x.How == "Break-Glass" {
			glass++
		}
		out.Rows = append(out.Rows, []string{day(&x.At), x.Name, x.By, x.How, x.State, x.Reason, x.Second})
	}
	out.Summary = []ReportFact{{"Values Shown", shown}, {"Without a Second Administrator", alone}, {"Break-Glass", glass}}
	return nil
}

func (m *Module) exceptionReport(ctx context.Context, s Settings, out *Report) error {
	out.Columns = []string{"Subject", "Exception", "Detail", "Level"}
	all, err := m.Inventory(ctx, false)
	if err != nil {
		return err
	}
	add := func(row ...string) { out.Rows = append(out.Rows, row) }
	for _, x := range all.Items {
		for _, f := range x.Findings {
			if slices.Contains([]string{"expired", "weak", "reused", "stale", "broad"}, f.Kind) {
				add(x.Name, f.Kind, f.Text, f.Level)
			}
		}
		if x.Source == SourceShared && x.Owner == "" {
			add(x.Name, "no owner", "Nobody is responsible for it", "info")
		}
	}
	found, err := m.exposures(ctx)
	if err != nil {
		return err
	}
	for _, e := range found.Items {
		if !e.Bound {
			add(e.SecretName, "found outside", strings.TrimSuffix(e.Kind+" "+e.Place+": "+e.Detail, ": "), "warning")
		}
	}
	runs, err := m.DB.Query(ctx, `SELECT s.name,r.state FROM secret_rotation_runs r JOIN secret_inventory s ON s.id=r.secret_id WHERE r.state IN ('stuck','failed') AND r.created_at>$1`, out.From)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(runs, pgx.RowToStructByPos[struct{ Name, State string }])
	if err != nil {
		return err
	}
	for _, x := range list {
		add(x.Name, "rotation "+x.State, "A rotation did not finish", "warning")
	}
	if strictness(s) == 0 {
		add("Settings", "no second administrator", "One administrator alone may reveal every secret", "warning")
	}
	if s.BreakGlass {
		add("Settings", "break-glass on", "One administrator may reveal at once in an emergency", "info")
	}
	if !s.BindNeedsGrant {
		add("Settings", "binding is open", "Operators may bind any secret without a grant", "warning")
	}
	critical, warning := 0, 0
	for _, r := range out.Rows {
		switch r[3] {
		case "critical":
			critical++
		case "warning":
			warning++
		}
	}
	out.Summary = []ReportFact{{"Critical", critical}, {"Warnings", warning}, {"All", len(out.Rows)}}
	return nil
}
