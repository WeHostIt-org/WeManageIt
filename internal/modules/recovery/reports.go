package recovery

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-pdf/fpdf"
	"wemanageit/internal/pdflogo"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// QuarterReport is what an auditor reads about one quarter of recovery
// (docs/RECOVERY.md#quarterly-report): the drills and runs, what they
// measured against each service's objectives, the gaps, and the trend over
// the last four quarters. It holds only what the person may see.
type QuarterReport struct {
	Quarter     string            `json:"quarter"`
	From        time.Time         `json:"from"`
	To          time.Time         `json:"to"`
	GeneratedAt time.Time         `json:"generatedAt"`
	GeneratedBy string            `json:"generatedBy"`
	Summary     ReportSummary     `json:"summary"`
	Services    []ReportService   `json:"services"`
	Gaps        []ReportGap       `json:"gaps"`
	Trend       []ReportTrend     `json:"trend"`
	Runs        []ReportRun       `json:"runs"`
	Links       []ReportReference `json:"links"`
	// Truncated says the quarter held more runs or drill results than one
	// report reads: the newest are listed, and the counts cover those.
	Truncated bool `json:"truncated"`
	// DrillsOnly says the reader holds only the drill right: live runs are
	// left out of every part of the report.
	DrillsOnly bool `json:"drillsOnly"`
}

// ReportSummary counts the quarter.
type ReportSummary struct {
	Drills          int `json:"drills"`
	DrillsSucceeded int `json:"drillsSucceeded"`
	DrillsFailed    int `json:"drillsFailed"`
	LiveRuns        int `json:"liveRuns"`
	Results         int `json:"results"`
	WithinRTO       int `json:"withinRto"`
	OverRTO         int `json:"overRto"`
	WithinRPO       int `json:"withinRpo"`
	OverRPO         int `json:"overRpo"`
	ServicesDrilled int `json:"servicesDrilled"`
	// ServicesWithObjectives are the services with an RTO or RPO set.
	ServicesWithObjectives int `json:"servicesWithObjectives"`
	RecordProblems         int `json:"recordProblems"`
}

// ReportService is one service's measured times in the quarter: the worst
// and the median of its counted drill results.
type ReportService struct {
	Service        string     `json:"service"`
	Name           string     `json:"name"`
	RTOMinutes     int        `json:"rtoMinutes"`
	RPOMinutes     int        `json:"rpoMinutes"`
	Drills         int        `json:"drills"`
	MedianRTO      *int64     `json:"medianRtoSeconds"`
	WorstRTO       *int64     `json:"worstRtoSeconds"`
	MedianRPO      *int64     `json:"medianRpoSeconds"`
	WorstRPO       *int64     `json:"worstRpoSeconds"`
	WithinRTO      *bool      `json:"withinRto"`
	WithinRPO      *bool      `json:"withinRpo"`
	LastDrilledAt  *time.Time `json:"lastDrilledAt"`
	NotCountedWhy  string     `json:"notCountedWhy,omitempty"`
	notCountedSeen bool
}

// ReportGap is something the quarter did not show: a service with
// objectives and no counted drill, a time over its objective, a drill
// that failed, a run whose record was changed.
type ReportGap struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
	RunID   string `json:"runId,omitempty"`
}

// ReportTrend is one quarter of the trend.
type ReportTrend struct {
	Quarter   string `json:"quarter"`
	Drills    int    `json:"drills"`
	Results   int    `json:"results"`
	WithinRTO int    `json:"withinRto"`
	WithinRPO int    `json:"withinRpo"`
	// Judged are the results with an objective to judge against.
	JudgedRTO int    `json:"judgedRto"`
	JudgedRPO int    `json:"judgedRpo"`
	MedianRTO *int64 `json:"medianRtoSeconds"`
	MedianRPO *int64 `json:"medianRpoSeconds"`
}

// ReportRun is one run or drill that ended in the quarter.
type ReportRun struct {
	ID            string     `json:"id"`
	PlanName      string     `json:"planName"`
	Kind          string     `json:"kind"`
	State         string     `json:"state"`
	StartedAt     *time.Time `json:"startedAt"`
	FinishedAt    *time.Time `json:"finishedAt"`
	StartedBy     string     `json:"startedBy"`
	RecordProblem string     `json:"recordProblem,omitempty"`
}

// ReportReference points from the report to where its evidence lives in
// other parts of WeManageIt.
type ReportReference struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Link  string `json:"link"`
}

// Gap kinds.
const (
	GapNotDrilled = "not-drilled"
	GapOverRTO    = "over-rto"
	GapOverRPO    = "over-rpo"
	GapFailed     = "drill-failed"
	GapNotCounted = "not-counted"
	GapRecord     = "record-changed"
	GapNoGoal     = "no-objective"
)

var quarterPattern = regexp.MustCompile(`^(\d{4})-Q([1-4])$`)

// quarterOf reads "2026-Q4", or gives the quarter t falls in.
func quarterOf(s string, t time.Time) (string, time.Time, time.Time, error) {
	year, q := t.UTC().Year(), (int(t.UTC().Month())-1)/3+1
	if s != "" {
		m := quarterPattern.FindStringSubmatch(s)
		if m == nil {
			return "", time.Time{}, time.Time{}, fmt.Errorf("A quarter looks like 2026-Q4")
		}
		year, _ = strconv.Atoi(m[1])
		q, _ = strconv.Atoi(m[2])
		if year < 2000 || year > 2200 {
			return "", time.Time{}, time.Time{}, fmt.Errorf("A quarter looks like 2026-Q4")
		}
	}
	from := time.Date(year, time.Month((q-1)*3+1), 1, 0, 0, 0, 0, time.UTC)
	if from.After(t) {
		return "", time.Time{}, time.Time{}, fmt.Errorf("That quarter has not started")
	}
	return fmt.Sprintf("%d-Q%d", year, q), from, from.AddDate(0, 3, 0), nil
}

// maxReportRuns caps the runs a report lists and checks, and
// maxReportResults the drill results it reads; past them the report is
// marked truncated.
const (
	maxReportRuns    = 500
	maxReportResults = 20000
)

func median(v []int64) *int64 {
	if len(v) == 0 {
		return nil
	}
	s := slices.Clone(v)
	slices.Sort(s)
	m := s[len(s)/2]
	if len(s)%2 == 0 {
		m = (s[len(s)/2-1] + s[len(s)/2]) / 2
	}
	return &m
}

func worst(v []int64) *int64 {
	if len(v) == 0 {
		return nil
	}
	m := slices.Max(v)
	return &m
}

// quarterReport builds the report of one quarter for what the person may
// see.
func (m *Module) quarterReport(ctx context.Context, r *http.Request, quarter string) (QuarterReport, error) {
	name, from, to, err := quarterOf(quarter, m.now())
	if err != nil {
		return QuarterReport{}, err
	}
	pc, err := m.planContext(r)
	if err != nil {
		return QuarterReport{}, err
	}
	hidden, err := m.hiddenRefs(ctx, pc)
	if err != nil {
		return QuarterReport{}, err
	}
	// Holders of only the drill right see drills, never live runs, as in the
	// run list.
	drillsOnly := !m.may(r, RightView, RightManage, RightRun)
	rep := QuarterReport{Quarter: name, From: from, To: to, GeneratedAt: m.now().UTC(), GeneratedBy: pc.u.Username, DrillsOnly: drillsOnly,
		Services: []ReportService{}, Gaps: []ReportGap{}, Trend: []ReportTrend{}, Runs: []ReportRun{}, Links: []ReportReference{}}
	objs, err := m.objectives(ctx, pc.t)
	if err != nil {
		return QuarterReport{}, err
	}
	names := map[string]string{}
	visible := map[string]bool{}
	for _, s := range pc.facts.Services {
		if pc.see.Service(s) {
			names[s.Key], visible[s.Key] = s.Name, true
		}
	}

	// Runs and drills that ended in the quarter.
	rows, err := m.DB.Query(ctx, `SELECT id::text,plan_name,kind,state,started_at,finished_at,started_by,definition FROM recovery_runs
 WHERE tenant_id=$1 AND finished_at>=$2 AND finished_at<$3 AND NOT (refs && $4::text[]) AND (NOT $6 OR kind='drill')
 ORDER BY finished_at DESC,id DESC LIMIT $5`, pc.t, from, to, hidden, maxReportRuns+1, drillsOnly)
	if err != nil {
		return QuarterReport{}, err
	}
	seenDoc := map[string]bool{}
	for rows.Next() {
		var x ReportRun
		var raw []byte
		if err := rows.Scan(&x.ID, &x.PlanName, &x.Kind, &x.State, &x.StartedAt, &x.FinishedAt, &x.StartedBy, &raw); err != nil {
			rows.Close()
			return QuarterReport{}, err
		}
		if len(rep.Runs) == maxReportRuns {
			rep.Truncated = true
			continue
		}
		rep.Runs = append(rep.Runs, x)
		// The documentation of the plans run, as each run's version had it.
		var d struct{ Docs []DocLink }
		if json.Unmarshal(raw, &d) == nil {
			for _, l := range d.Docs {
				if !seenDoc[l.Link] && len(seenDoc) < 50 {
					seenDoc[l.Link] = true
					rep.Links = append(rep.Links, ReportReference{Kind: "Docs", Title: x.PlanName + ": " + l.Title, Link: l.Link})
				}
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return QuarterReport{}, err
	}
	for i, x := range rep.Runs {
		if p := m.verifyEvents(ctx, pc.t, x.ID); p != "" {
			rep.Runs[i].RecordProblem = p
			rep.Summary.RecordProblems++
			rep.Gaps = append(rep.Gaps, ReportGap{Kind: GapRecord, Subject: x.PlanName, Text: p, RunID: x.ID})
		}
		switch {
		case x.Kind == kindDrill:
			rep.Summary.Drills++
			if x.State == runSucceeded {
				rep.Summary.DrillsSucceeded++
			} else {
				rep.Summary.DrillsFailed++
				rep.Gaps = append(rep.Gaps, ReportGap{Kind: GapFailed, Subject: x.PlanName, Text: "The drill ended " + runStateWords(x.State), RunID: x.ID})
			}
		default:
			rep.Summary.LiveRuns++
		}
	}

	// Drill results of the last four quarters, for the quarter and its trend.
	trendFrom := from.AddDate(0, -9, 0)
	results, truncated, err := m.reportResults(ctx, pc.t, hidden, trendFrom, to)
	if err != nil {
		return QuarterReport{}, err
	}
	rep.Truncated = rep.Truncated || truncated
	for q := 0; q < 4; q++ {
		qFrom := trendFrom.AddDate(0, 3*q, 0)
		qName, _, _, _ := quarterOf("", qFrom)
		tr := ReportTrend{Quarter: qName}
		var rto, rpo []int64
		drills := map[string]bool{}
		for _, d := range results {
			if d.At.Before(qFrom) || !d.At.Before(qFrom.AddDate(0, 3, 0)) || !d.Counted || !visible[d.Service] {
				continue
			}
			drills[d.RunID] = true
			tr.Results++
			if d.RTOSeconds != nil {
				rto = append(rto, *d.RTOSeconds)
			}
			if d.RPOSeconds != nil {
				rpo = append(rpo, *d.RPOSeconds)
			}
			if d.RTOWithin != nil {
				tr.JudgedRTO++
				if *d.RTOWithin {
					tr.WithinRTO++
				}
			}
			if d.RPOWithin != nil {
				tr.JudgedRPO++
				if *d.RPOWithin {
					tr.WithinRPO++
				}
			}
		}
		tr.Drills, tr.MedianRTO, tr.MedianRPO = len(drills), median(rto), median(rpo)
		rep.Trend = append(rep.Trend, tr)
	}

	// Each service's measured times in the quarter.
	by := map[string]*ReportService{}
	rtos, rpos := map[string][]int64{}, map[string][]int64{}
	for _, d := range results {
		if d.At.Before(from) || !visible[d.Service] {
			continue
		}
		s := by[d.Service]
		if s == nil {
			o := objs[d.Service]
			s = &ReportService{Service: d.Service, Name: names[d.Service], RTOMinutes: o.RTOMinutes, RPOMinutes: o.RPOMinutes}
			by[d.Service] = s
		}
		if !d.Counted {
			if !s.notCountedSeen {
				s.NotCountedWhy, s.notCountedSeen = d.Why, true
				rep.Gaps = append(rep.Gaps, ReportGap{Kind: GapNotCounted, Subject: s.Name, Text: "A drill's result did not count: " + d.Why, RunID: d.RunID})
			}
			continue
		}
		rep.Summary.Results++
		s.Drills++
		at := d.At
		if s.LastDrilledAt == nil || at.After(*s.LastDrilledAt) {
			s.LastDrilledAt = &at
		}
		if d.RTOSeconds != nil {
			rtos[d.Service] = append(rtos[d.Service], *d.RTOSeconds)
		}
		if d.RPOSeconds != nil {
			rpos[d.Service] = append(rpos[d.Service], *d.RPOSeconds)
		}
		if d.RTOWithin != nil {
			if *d.RTOWithin {
				rep.Summary.WithinRTO++
			} else {
				rep.Summary.OverRTO++
			}
		}
		if d.RPOWithin != nil {
			if *d.RPOWithin {
				rep.Summary.WithinRPO++
			} else {
				rep.Summary.OverRPO++
			}
		}
	}
	for key, s := range by {
		s.MedianRTO, s.WorstRTO = median(rtos[key]), worst(rtos[key])
		s.MedianRPO, s.WorstRPO = median(rpos[key]), worst(rpos[key])
		if s.WorstRTO != nil && s.RTOMinutes > 0 {
			v := *s.WorstRTO <= int64(s.RTOMinutes)*60
			s.WithinRTO = &v
			if !v {
				rep.Gaps = append(rep.Gaps, ReportGap{Kind: GapOverRTO, Subject: s.Name,
					Text: fmt.Sprintf("Took up to %s to recover, over its RTO of %s", durationWords(*s.WorstRTO), durationWords(int64(s.RTOMinutes)*60))})
			}
		}
		if s.WorstRPO != nil && s.RPOMinutes > 0 {
			v := *s.WorstRPO <= int64(s.RPOMinutes)*60
			s.WithinRPO = &v
			if !v {
				rep.Gaps = append(rep.Gaps, ReportGap{Kind: GapOverRPO, Subject: s.Name,
					Text: fmt.Sprintf("Lost up to %s of data, over its RPO of %s", durationWords(*s.WorstRPO), durationWords(int64(s.RPOMinutes)*60))})
			}
		}
		if s.Drills > 0 {
			rep.Summary.ServicesDrilled++
			if s.RTOMinutes == 0 && s.RPOMinutes == 0 {
				rep.Gaps = append(rep.Gaps, ReportGap{Kind: GapNoGoal, Subject: s.Name, Text: "Drilled, but it has no RTO or RPO to judge the times against"})
			}
		}
		rep.Services = append(rep.Services, *s)
	}
	// Services with objectives that no counted drill measured.
	for key, o := range objs {
		if !visible[key] || o.Excluded || o.RTOMinutes == 0 && o.RPOMinutes == 0 {
			continue
		}
		rep.Summary.ServicesWithObjectives++
		if s := by[key]; s == nil || s.Drills == 0 {
			rep.Gaps = append(rep.Gaps, ReportGap{Kind: GapNotDrilled, Subject: names[key], Text: "Has objectives, but no drill measured it this quarter"})
		}
	}
	sort.Slice(rep.Services, func(a, b int) bool {
		return strings.ToLower(rep.Services[a].Name) < strings.ToLower(rep.Services[b].Name)
	})
	gapOrder := []string{GapRecord, GapOverRTO, GapOverRPO, GapFailed, GapNotDrilled, GapNotCounted, GapNoGoal}
	sort.SliceStable(rep.Gaps, func(a, b int) bool {
		ia, ib := slices.Index(gapOrder, rep.Gaps[a].Kind), slices.Index(gapOrder, rep.Gaps[b].Kind)
		if ia != ib {
			return ia < ib
		}
		return strings.ToLower(rep.Gaps[a].Subject) < strings.ToLower(rep.Gaps[b].Subject)
	})
	if m.ReportLinks != nil {
		rep.Links = append(rep.Links, m.ReportLinks(ctx, pc.u, name)...)
	}
	return rep, nil
}

// reportResults reads the drill results between two times, newest first;
// truncated says there were more than one report reads.
func (m *Module) reportResults(ctx context.Context, t int64, hidden []string, from, to time.Time) ([]DrillResult, bool, error) {
	rows, err := m.DB.Query(ctx, `SELECT d.run_id::text,d.service,d.name,d.counted,d.why,d.rto_minutes,d.rto_seconds,d.rpo_minutes,d.rpo_seconds,d.method,d.at
 FROM recovery_drill_results d JOIN recovery_runs r ON r.tenant_id=d.tenant_id AND r.id=d.run_id
 WHERE d.tenant_id=$1 AND d.at>=$2 AND d.at<$3 AND NOT (r.refs && $4::text[]) AND r.kind='drill'
 ORDER BY d.at DESC,d.run_id DESC,d.service LIMIT $5`, t, from, to, hidden, maxReportResults+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []DrillResult{}
	for rows.Next() {
		var d DrillResult
		if err := rows.Scan(&d.RunID, &d.Service, &d.Name, &d.Counted, &d.Why, &d.RTOMinutes, &d.RTOSeconds, &d.RPOMinutes, &d.RPOSeconds, &d.Method, &d.At); err != nil {
			return nil, false, err
		}
		if len(out) == maxReportResults {
			return out, true, rows.Err()
		}
		d.judge()
		out = append(out, d)
	}
	return out, false, rows.Err()
}

// durationWords writes seconds as "1 h 5 min", "12 min" or "40 s".
func durationWords(s int64) string {
	switch {
	case s >= 3600:
		if s%3600/60 == 0 {
			return fmt.Sprintf("%d h", s/3600)
		}
		return fmt.Sprintf("%d h %d min", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%d min", s/60)
	}
	return fmt.Sprintf("%d s", s)
}

func optDuration(v *int64) string {
	if v == nil {
		return "-"
	}
	return durationWords(*v)
}

func objectiveWords(min int) string {
	if min == 0 {
		return "not set"
	}
	return durationWords(int64(min) * 60)
}

func withinWords(v *bool) string {
	switch {
	case v == nil:
		return "-"
	case *v:
		return "Within"
	}
	return "Over"
}

func pct(n, of int) string {
	if of == 0 {
		return "-"
	}
	return fmt.Sprintf("%d%%", n*100/of)
}

// CSV writes the report's service lines, gaps and trend as one table each,
// one after the other, with a blank line between.
func (rep QuarterReport) CSV() []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Recovery report", rep.Quarter})
	if rep.Truncated {
		_ = w.Write([]string{"Truncated", truncatedWords})
	}
	if rep.DrillsOnly {
		_ = w.Write([]string{"Scope", drillsOnlyWords})
	}
	_ = w.Write(nil)
	_ = w.Write([]string{"Service", "RTO", "RPO", "Drills", "Median recovery", "Longest recovery", "RTO met", "Median data loss", "Largest data loss", "RPO met", "Last drilled"})
	for _, s := range rep.Services {
		last := ""
		if s.LastDrilledAt != nil {
			last = s.LastDrilledAt.UTC().Format(time.RFC3339)
		}
		_ = w.Write([]string{csvSafe(s.Name), objectiveWords(s.RTOMinutes), objectiveWords(s.RPOMinutes), strconv.Itoa(s.Drills), optDuration(s.MedianRTO), optDuration(s.WorstRTO),
			withinWords(s.WithinRTO), optDuration(s.MedianRPO), optDuration(s.WorstRPO), withinWords(s.WithinRPO), last})
	}
	_ = w.Write(nil)
	_ = w.Write([]string{"Gap", "Subject", "Detail", "Run"})
	for _, g := range rep.Gaps {
		_ = w.Write([]string{g.Kind, csvSafe(g.Subject), csvSafe(g.Text), g.RunID})
	}
	_ = w.Write(nil)
	_ = w.Write([]string{"Quarter", "Drills", "Results", "RTO met", "RPO met", "Median recovery", "Median data loss"})
	for _, t := range rep.Trend {
		_ = w.Write([]string{t.Quarter, strconv.Itoa(t.Drills), strconv.Itoa(t.Results), pct(t.WithinRTO, t.JudgedRTO), pct(t.WithinRPO, t.JudgedRPO), optDuration(t.MedianRTO), optDuration(t.MedianRPO)})
	}
	w.Flush()
	return buf.Bytes()
}

// csvSafe keeps a spreadsheet from reading text as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// PDF renders the report for auditors: the summary, the trend, each
// service's times against its objectives, the gaps and the runs; each
// page's footer names the quarter, who generated it and when.
func (rep QuarterReport) PDF() ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetCreationDate(rep.GeneratedAt)
	pdf.SetModificationDate(rep.GeneratedAt)
	title := "Recovery report " + rep.Quarter
	pdf.SetTitle(title, true)
	pdf.SetCreator("WeManageIt", true)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	generated := rep.GeneratedAt.UTC().Format("2006-01-02 15:04 UTC")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-12)
		pdf.SetFont("Helvetica", "", 7)
		pdf.SetTextColor(110, 110, 110)
		pdf.CellFormat(0, 6, tr(fmt.Sprintf("%s - generated %s by %s - page %d", title, generated, rep.GeneratedBy, pdf.PageNo())), "", 0, "L", false, 0, "")
	})
	pdf.AddPage()
	pdflogo.Draw(pdf)
	pdf.SetFont("Helvetica", "B", 20)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(0, 14, tr(title), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 11)
	period := rep.From.Format("2 January 2006") + " to " + rep.To.AddDate(0, 0, -1).Format("2 January 2006") + " (UTC)"
	for _, line := range []string{"Period: " + period, "Generated: " + generated + " by " + rep.GeneratedBy} {
		pdf.CellFormat(0, 7, tr(line), "", 1, "L", false, 0, "")
	}
	pdf.Ln(2)
	pdf.SetFont("Helvetica", "I", 9)
	pdf.MultiCell(0, 5, tr("Times are measured by drills of the recovery plans: recovery time from the drill's start to the service answering its checks, data loss from the restored backup's age. "+
		"A result counts only when the drill restored and checked the service. The report holds what its reader may see."), "", "L", false)
	for _, note := range []struct {
		on   bool
		text string
	}{{rep.Truncated, truncatedWords}, {rep.DrillsOnly, drillsOnlyWords}} {
		if note.on {
			pdf.SetFont("Helvetica", "B", 9)
			pdf.MultiCell(0, 5, tr(note.text), "", "L", false)
		}
	}
	pdf.Ln(3)
	s := rep.Summary
	table := func(name string, cols []string, widths []float64, rows [][]string) {
		pdf.SetFont("Helvetica", "B", 12)
		if pdf.GetY() > 165 {
			pdf.AddPage()
		}
		pdf.CellFormat(0, 9, tr(name), "", 1, "L", false, 0, "")
		header := func() {
			pdf.SetFont("Helvetica", "B", 8)
			pdf.SetFillColor(235, 235, 235)
			for i, c := range cols {
				pdf.CellFormat(widths[i], 6, tr(c), "1", 0, "L", true, 0, "")
			}
			pdf.Ln(-1)
			pdf.SetFont("Helvetica", "", 8)
		}
		header()
		if len(rows) == 0 {
			total := 0.0
			for _, w := range widths {
				total += w
			}
			pdf.CellFormat(total, 6, "None.", "1", 1, "L", false, 0, "")
		}
		for _, row := range rows {
			if pdf.GetY() > 185 {
				pdf.AddPage()
				header()
			}
			for i, c := range row {
				pdf.CellFormat(widths[i], 5.5, tr(clipRunes(c, int(widths[i]*0.55))), "1", 0, "L", false, 0, "")
			}
			pdf.Ln(-1)
		}
		pdf.Ln(4)
	}
	table("Summary", []string{"Measure", "Value"}, []float64{90, 60}, [][]string{
		{"Drills ended", strconv.Itoa(s.Drills)},
		{"Drills that succeeded", strconv.Itoa(s.DrillsSucceeded)},
		{"Drills that failed or were cancelled", strconv.Itoa(s.DrillsFailed)},
		{"Live runs ended", strconv.Itoa(s.LiveRuns)},
		{"Counted drill results", strconv.Itoa(s.Results)},
		{"Recovery within RTO", fmt.Sprintf("%d of %d", s.WithinRTO, s.WithinRTO+s.OverRTO)},
		{"Data loss within RPO", fmt.Sprintf("%d of %d", s.WithinRPO, s.WithinRPO+s.OverRPO)},
		{"Services drilled", strconv.Itoa(s.ServicesDrilled)},
		{"Services with objectives", strconv.Itoa(s.ServicesWithObjectives)},
		{"Runs whose record was changed", strconv.Itoa(s.RecordProblems)},
	})
	trend := [][]string{}
	for _, t := range rep.Trend {
		trend = append(trend, []string{t.Quarter, strconv.Itoa(t.Drills), strconv.Itoa(t.Results), pct(t.WithinRTO, t.JudgedRTO), pct(t.WithinRPO, t.JudgedRPO), optDuration(t.MedianRTO), optDuration(t.MedianRPO)})
	}
	table("Trend", []string{"Quarter", "Drills", "Results", "RTO met", "RPO met", "Median recovery", "Median data loss"}, []float64{35, 25, 25, 30, 30, 45, 45}, trend)
	services := [][]string{}
	for _, x := range rep.Services {
		services = append(services, []string{x.Name, objectiveWords(x.RTOMinutes), optDuration(x.WorstRTO), withinWords(x.WithinRTO), objectiveWords(x.RPOMinutes), optDuration(x.WorstRPO), withinWords(x.WithinRPO), strconv.Itoa(x.Drills)})
	}
	table("Services", []string{"Service", "RTO", "Longest recovery", "RTO met", "RPO", "Largest data loss", "RPO met", "Drills"}, []float64{70, 25, 35, 22, 25, 35, 22, 20}, services)
	gaps := [][]string{}
	for _, g := range rep.Gaps {
		gaps = append(gaps, []string{gapWords[g.Kind], g.Subject, g.Text})
	}
	table("Gaps", []string{"Gap", "Subject", "Detail"}, []float64{45, 60, 172}, gaps)
	runs := [][]string{}
	for _, x := range rep.Runs {
		ended := ""
		if x.FinishedAt != nil {
			ended = x.FinishedAt.UTC().Format("2006-01-02 15:04")
		}
		record := "Intact"
		if x.RecordProblem != "" {
			record = x.RecordProblem
		}
		runs = append(runs, []string{x.PlanName, x.Kind, x.State, ended, x.StartedBy, record})
	}
	table("Runs and drills", []string{"Plan", "Kind", "End", "Ended at", "Started by", "Record"}, []float64{60, 20, 25, 35, 35, 102}, runs)
	if len(rep.Links) > 0 {
		links := [][]string{}
		for _, l := range rep.Links {
			links = append(links, []string{l.Kind, l.Title, l.Link})
		}
		table("Related evidence", []string{"Where", "Title", "Link"}, []float64{40, 100, 137}, links)
	}
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var gapWords = map[string]string{GapNotDrilled: "Not drilled", GapOverRTO: "Over RTO", GapOverRPO: "Over RPO", GapFailed: "Drill failed",
	GapNotCounted: "Result not counted", GapRecord: "Record changed", GapNoGoal: "No objective"}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if n < 4 {
		n = 4
	}
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "..."
}

// report answers GET /api/recovery/reports/quarter: the quarter's report
// as JSON, CSV or PDF.
func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery reports need the Recovery view right")
		return
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" && format != "pdf" {
		platform.Error(w, 400, "format is json, csv or pdf")
		return
	}
	quarter, _, _, err := quarterOf(q.Get("quarter"), m.now())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if format != "json" {
		ok, err := m.exportAllowed(r.Context(), r)
		if err != nil {
			platform.Error(w, 500, "Could not build the report")
			return
		}
		if !ok {
			w.Header().Set("Retry-After", "3600")
			platform.Error(w, 429, fmt.Sprintf("Up to %d report downloads an hour each: try again later", maxExportsPerHour))
			return
		}
	}
	rep, err := m.cachedReport(r.Context(), r, quarter)
	if err != nil {
		platform.Error(w, 500, "Could not build the report")
		return
	}
	if format != "json" {
		_ = platform.AuditTx(r.Context(), m.DB, r, "recovery.report.export", "recovery-report:"+rep.Quarter, "success", nil, map[string]any{"format": format})
	}
	name := "recovery-report-" + rep.Quarter
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		_, _ = w.Write(rep.CSV())
	case "pdf":
		b, err := rep.PDF()
		if err != nil {
			platform.Error(w, 500, "Could not render the report")
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.pdf"`)
		_, _ = w.Write(b)
	default:
		platform.JSON(w, 200, rep)
	}
}

// EvidenceInput records a quarter's report as the evidence of one
// Compliance control.
type EvidenceInput struct {
	Quarter   string `json:"quarter"`
	Framework string `json:"framework"`
	Control   string `json:"control"`
}

// EvidencePrefix begins every piece of evidence Recovery records.
const EvidencePrefix = "Recovery report "

// EvidenceSource marks the evidence Recovery records in Compliance, so the
// report finds the controls it was recorded for by the mark, not the text.
const EvidenceSource = "recovery"

// truncatedWords and drillsOnlyWords say, wherever the report goes, that
// it holds less than the whole quarter.
const (
	truncatedWords  = "Truncated: the quarter held more runs or drill results than one report reads; the newest are counted and listed."
	drillsOnlyWords = "Drills only: the reader holds only the drill right, so live runs are left out."
)

// evidenceText is a report in the few lines a control's evidence holds:
// counts only, never a service or plan name, since everyone who reads
// Compliance reads the evidence; the link leads to the report itself.
func (rep QuarterReport) evidenceText() string {
	s := rep.Summary
	gaps := map[string]int{}
	for _, g := range rep.Gaps {
		gaps[g.Kind]++
	}
	lines := []string{
		fmt.Sprintf("%s%s (%s to %s), generated %s.", EvidencePrefix, rep.Quarter, rep.From.Format("2006-01-02"), rep.To.AddDate(0, 0, -1).Format("2006-01-02"),
			rep.GeneratedAt.Format("2006-01-02 15:04 UTC")),
		fmt.Sprintf("Drills: %d ended, %d succeeded. Live runs: %d. Counted results: %d.", s.Drills, s.DrillsSucceeded, s.LiveRuns, s.Results),
		fmt.Sprintf("Recovery within RTO: %d of %d. Data loss within RPO: %d of %d. Services drilled: %d of %d with objectives.",
			s.WithinRTO, s.WithinRTO+s.OverRTO, s.WithinRPO, s.WithinRPO+s.OverRPO, s.ServicesDrilled, s.ServicesWithObjectives),
		fmt.Sprintf("Gaps: %d (over RTO %d, over RPO %d, failed drills %d, not drilled %d, results not counted %d, without objectives %d). Runs whose record was changed: %d.",
			len(rep.Gaps), gaps[GapOverRTO], gaps[GapOverRPO], gaps[GapFailed], gaps[GapNotDrilled], gaps[GapNotCounted], gaps[GapNoGoal], s.RecordProblems),
	}
	if rep.Truncated {
		lines = append(lines, truncatedWords)
	}
	if rep.DrillsOnly {
		lines = append(lines, drillsOnlyWords)
	}
	return clip(strings.Join(lines, "\n"), 4000)
}

// recordEvidence records the quarter's report as the evidence of one
// Compliance control for that quarter, with Compliance's own rules.
func (m *Module) recordEvidence(w http.ResponseWriter, r *http.Request) {
	if !m.may(r, RightView, RightManage, RightRun, RightDrill) {
		platform.Error(w, 403, "Recovery reports need the Recovery view right")
		return
	}
	if m.RecordEvidence == nil {
		platform.Error(w, 409, "This edition has no Compliance to record evidence in")
		return
	}
	// Compliance's evidence is the whole instance's, not one tenant's.
	if tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, 403, "Compliance evidence is recorded from the platform tenant")
		return
	}
	var in EvidenceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Framework, in.Control = strings.TrimSpace(in.Framework), strings.TrimSpace(in.Control)
	if in.Framework == "" || in.Control == "" || len(in.Framework) > 200 || len(in.Control) > 200 {
		platform.Error(w, 400, "Choose a framework and a control")
		return
	}
	if in.Quarter == "" {
		platform.Error(w, 400, "A quarter looks like 2026-Q4")
		return
	}
	if _, _, _, err := quarterOf(in.Quarter, m.now()); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if ok, err := m.exportAllowed(r.Context(), r); err != nil || !ok {
		if err != nil {
			platform.Error(w, 500, "Could not build the report")
			return
		}
		w.Header().Set("Retry-After", "3600")
		platform.Error(w, 429, fmt.Sprintf("Up to %d report downloads an hour each: try again later", maxExportsPerHour))
		return
	}
	rep, err := m.quarterReport(r.Context(), r, in.Quarter)
	if err != nil {
		platform.Error(w, 500, "Could not build the report")
		return
	}
	link := ""
	if m.Base != nil {
		if base := m.Base(r.Context()); strings.HasPrefix(base, "https://") {
			link = base + "/#Recovery%20reports?quarter=" + rep.Quarter
		}
	}
	if err := m.RecordEvidence(r, in.Framework, in.Control, rep.Quarter, rep.evidenceText(), link); err != nil {
		switch err.Error() {
		case "Control not found":
			platform.Error(w, 404, err.Error())
		case "Recording compliance evidence needs an operator or an administrator":
			platform.Error(w, 403, err.Error())
		default:
			platform.Error(w, 400, err.Error())
		}
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "recovery.report.evidence", "recovery-report:"+rep.Quarter, "success", nil, map[string]any{"framework": in.Framework, "control": in.Control})
	platform.JSON(w, 200, map[string]string{"quarter": rep.Quarter, "framework": in.Framework, "control": in.Control})
}

// reportCacheFor is how long one person's report of a quarter is reused:
// the page reloads it on every change it hears of.
const reportCacheFor = 30 * time.Second

// reportCache keeps reports briefly, per tenant, person, what they may see
// and quarter.
type reportCache struct {
	mu sync.Mutex
	at map[string]cachedReport
}

type cachedReport struct {
	rep   QuarterReport
	until time.Time
}

// cachedReport is the quarter's report for the person of the request,
// reused for reportCacheFor.
func (m *Module) cachedReport(ctx context.Context, r *http.Request, quarter string) (QuarterReport, error) {
	u := realUser(r)
	key := fmt.Sprintf("%d|%s|%s|%t|%t|%t|%s", int64(tenant.Of(ctx)), u.ID, u.Role, isAdmin(r), m.may(r, RightView, RightManage, RightRun), isAI(ctx), quarter)
	now := m.now()
	m.reports.mu.Lock()
	c, ok := m.reports.at[key]
	m.reports.mu.Unlock()
	if ok && now.Before(c.until) {
		return c.rep, nil
	}
	rep, err := m.quarterReport(ctx, r, quarter)
	if err != nil {
		return rep, err
	}
	m.reports.mu.Lock()
	defer m.reports.mu.Unlock()
	if m.reports.at == nil || len(m.reports.at) >= 500 {
		m.reports.at = map[string]cachedReport{}
	}
	m.reports.at[key] = cachedReport{rep: rep, until: now.Add(reportCacheFor)}
	return rep, nil
}

// maxExportsPerHour bounds each person's report downloads and evidence
// records, counted in the database so every Core shares the count.
const maxExportsPerHour = 30

// exportAllowed counts one export for the person of the request, or says
// they reached the limit of the last hour.
func (m *Module) exportAllowed(ctx context.Context, r *http.Request) (bool, error) {
	t, who, now := int64(tenant.Of(ctx)), realUser(r).ID, m.now()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, fmt.Sprintf("wmi.recovery.export:%d:%s", t, who)); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM recovery_report_exports WHERE tenant_id=$1 AND actor_id=$2 AND at<$3`, t, who, now.Add(-24*time.Hour)); err != nil {
		return false, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM recovery_report_exports WHERE tenant_id=$1 AND actor_id=$2 AND at>$3`, t, who, now.Add(-time.Hour)).Scan(&n); err != nil {
		return false, err
	}
	if n >= maxExportsPerHour {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO recovery_report_exports(tenant_id,actor_id,at) VALUES($1,$2,$3)`, t, who, now); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
