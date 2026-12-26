package observability

// What is left out of an SLO (incidents and other times, each with a
// reason), the times its budget was spent, and service level reports for
// a period as JSON, CSV or PDF. Reports hold no money: credits are for a
// billing system to work out.

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/google/uuid"

	"wemanageit/internal/datetime"
	"wemanageit/internal/pdflogo"
	"wemanageit/internal/platform"
)

// SLOExclusion is a time that does not count against an SLO.
type SLOExclusion struct {
	ID         string     `json:"id"`
	IncidentID string     `json:"incidentId,omitempty"`
	Title      string     `json:"title"`
	Reason     string     `json:"reason"`
	StartsAt   time.Time  `json:"startsAt"`
	EndsAt     *time.Time `json:"endsAt"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// SLOExclusionInput excludes an incident, or a time.
type SLOExclusionInput struct {
	IncidentID string     `json:"incidentId"`
	StartsAt   *time.Time `json:"startsAt"`
	EndsAt     *time.Time `json:"endsAt"`
	Reason     string     `json:"reason"`
}

const maxSLOExclusions = 500

func (m *Module) loadExclusions(ctx context.Context, slo string, from, to time.Time) ([]SLOExclusion, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,coalesce(incident_id::text,''),title,reason,starts_at,ends_at,created_by,created_at FROM obs_slo_exclusions
		WHERE slo_id::text=$1 AND starts_at<$3 AND (ends_at IS NULL OR ends_at>=$2) ORDER BY starts_at DESC LIMIT 500`, slo, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SLOExclusion{}
	for rows.Next() {
		var x SLOExclusion
		if err := rows.Scan(&x.ID, &x.IncidentID, &x.Title, &x.Reason, &x.StartsAt, &x.EndsAt, &x.CreatedBy, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// nameIncidents keeps an excluded incident's title for people who may
// read the incident.
func nameIncidents(list []SLOExclusion, read func(path, id string) (string, bool)) {
	for i := range list {
		if list[i].IncidentID != "" {
			if _, ok := read("/api/incidents/", list[i].IncidentID); !ok {
				list[i].Title, list[i].IncidentID = "An incident", ""
			}
		}
	}
}

func (m *Module) listSLOExclusions(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	s, ok := m.readSLO(w, r)
	if !ok {
		return
	}
	list, err := m.loadExclusions(r.Context(), s.ID, time.Unix(0, 0), time.Now().AddDate(10, 0, 0))
	if err != nil {
		platform.Error(w, 500, "Exclusions could not be read")
		return
	}
	nameIncidents(list, m.nameReader(r))
	platform.JSON(w, 200, list)
}

func (m *Module) addSLOExclusion(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	s, ok := m.readSLO(w, r)
	if !ok {
		return
	}
	var in SLOExclusionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 500 {
		platform.Error(w, 400, "Say why this does not count, in up to 500 characters")
		return
	}
	now := time.Now()
	x := SLOExclusion{ID: uuid.NewString(), Reason: in.Reason, CreatedBy: user(r).Username, CreatedAt: now}
	if in.IncidentID != "" {
		if _, err := uuid.Parse(in.IncidentID); err != nil {
			platform.Error(w, 400, "incidentId is not an incident")
			return
		}
		v, err := (inventorySource{m, r}).get(r.Context(), "/api/incidents/"+in.IncidentID)
		o, _ := v.(map[string]any)
		var started string
		if err == nil {
			started, _ = o["triggeredAt"].(string)
		}
		at, err := time.Parse(time.RFC3339Nano, started)
		if err != nil {
			platform.Error(w, 400, "The incident was not found, or you may not read it")
			return
		}
		x.IncidentID, x.StartsAt = in.IncidentID, at
		title, _ := o["title"].(string)
		number, _ := o["number"].(float64)
		x.Title = fmt.Sprintf("INC-%d: %s", int64(number), title)
		if resolved, _ := o["resolvedAt"].(string); resolved != "" {
			if end, err := time.Parse(time.RFC3339Nano, resolved); err == nil {
				x.EndsAt = &end
			}
		}
	} else {
		if in.StartsAt == nil || in.EndsAt == nil || !in.EndsAt.After(*in.StartsAt) || in.EndsAt.Sub(*in.StartsAt) > 92*24*time.Hour {
			platform.Error(w, 400, "Name an incident, or a start and a later end up to 92 days apart")
			return
		}
		x.Title, x.StartsAt, x.EndsAt = "Excluded time", *in.StartsAt, in.EndsAt
	}
	if x.StartsAt.Before(now.AddDate(0, 0, -sloFineDays)) || x.StartsAt.After(now.AddDate(1, 0, 0)) {
		platform.Error(w, 400, "Exclusions start within the last 100 days or the next year")
		return
	}
	ctx := r.Context()
	tag, err := m.DB.Exec(ctx, `INSERT INTO obs_slo_exclusions(id,slo_id,incident_id,title,reason,starts_at,ends_at,created_by)
		SELECT $1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8 WHERE (SELECT count(*) FROM obs_slo_exclusions WHERE slo_id=$2::uuid)<$9 ON CONFLICT DO NOTHING`,
		x.ID, s.ID, nullable(x.IncidentID), x.Title, x.Reason, x.StartsAt, x.EndsAt, x.CreatedBy, maxSLOExclusions)
	if err != nil {
		platform.Error(w, 500, "The exclusion could not be saved")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "That incident is already excluded, or the SLO has 500 exclusions")
		return
	}
	m.audit(r, "observability.slo.exclude", "slo:"+s.ID, "success", map[string]any{"name": s.Name, "exclusion": x.ID, "incident": x.IncidentID,
		"from": x.StartsAt, "to": x.EndsAt, "reason": x.Reason})
	m.restand(ctx, s.ID)
	platform.JSON(w, 201, x)
}

func (m *Module) removeSLOExclusion(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	s, ok := m.readSLO(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var starts time.Time
	if err := m.DB.QueryRow(ctx, `DELETE FROM obs_slo_exclusions WHERE slo_id::text=$1 AND id::text=$2 RETURNING starts_at`, s.ID, r.PathValue("exclusion")).Scan(&starts); err != nil {
		platform.Error(w, 404, "Exclusion not found")
		return
	}
	m.audit(r, "observability.slo.include", "slo:"+s.ID, "success", map[string]any{"name": s.Name, "exclusion": r.PathValue("exclusion"), "from": starts})
	m.restand(ctx, s.ID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// restand works out an SLO's standing again, after an exclusion changed.
func (m *Module) restand(ctx context.Context, id string) {
	list, err := m.loadSLOs(ctx, `WHERE s.id::text=$1`, id)
	if err != nil || len(list) == 0 || list[0].collectedTo == nil {
		return
	}
	if st, err := m.standSLO(ctx, list[0], time.Now()); err == nil {
		_ = m.applyStanding(ctx, list[0], st)
	}
}

// SLOBreach is a time an SLO's budget was spent.
type SLOBreach struct {
	SLOID       string     `json:"sloId"`
	SLO         string     `json:"slo"`
	ServiceName string     `json:"serviceName,omitempty"`
	StartedAt   time.Time  `json:"startedAt"`
	EndedAt     *time.Time `json:"endedAt"`
	// Worst is the lowest share of the budget left, below 0 overspent.
	Worst float64 `json:"worst"`
}

func (m *Module) listSLOBreaches(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	ctx, q := r.Context(), r.URL.Query()
	list, err := m.loadSLOs(ctx, `WHERE ($1='' OR s.id::text=$1)`, q.Get("sloId"))
	if err == nil {
		list, err = m.forReader(r, list)
	}
	if err != nil {
		platform.Error(w, 500, "Breaches could not be read")
		return
	}
	byID, ids := map[string]SLO{}, []string{}
	for _, s := range list {
		if !s.Hidden {
			byID[s.ID] = s
			ids = append(ids, s.ID)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT slo_id::text,started_at,ended_at,worst FROM obs_slo_breaches WHERE slo_id::text=ANY($1) AND ($2='' OR ended_at IS NULL) ORDER BY started_at DESC LIMIT 200`,
		ids, q.Get("open"))
	if err != nil {
		platform.Error(w, 500, "Breaches could not be read")
		return
	}
	defer rows.Close()
	out := []SLOBreach{}
	for rows.Next() {
		var b SLOBreach
		if err := rows.Scan(&b.SLOID, &b.StartedAt, &b.EndedAt, &b.Worst); err != nil {
			platform.Error(w, 500, "Breaches could not be read")
			return
		}
		b.SLO, b.ServiceName = byID[b.SLOID].Name, byID[b.SLOID].ServiceName
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

// ServiceLevelReport is how SLOs did over a period.
type ServiceLevelReport struct {
	Period      string             `json:"period"`
	GeneratedAt time.Time          `json:"generatedAt"`
	GeneratedBy string             `json:"generatedBy"`
	Items       []ServiceLevelItem `json:"items"`
}

// ServiceLevelItem is one SLO's result over the period.
type ServiceLevelItem struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	ServiceName string    `json:"serviceName"`
	Owner       string    `json:"owner"`
	Tier        int       `json:"tier"`
	Source      string    `json:"source"`
	Target      float64   `json:"target"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	TimeZone    string    `json:"timeZone"`
	// MeasuredFrom is the first valid event, nil when there is none.
	MeasuredFrom *time.Time `json:"measuredFrom"`
	Good         float64    `json:"good"`
	Total        float64    `json:"total"`
	Unit         string     `json:"unit"`
	Achieved     *float64   `json:"achieved"`
	Met          *bool      `json:"met"`
	// MissedMinutes is the failed share of the period, and AllowedMinutes
	// what the target allows of it.
	MissedMinutes  *float64 `json:"missedMinutes"`
	AllowedMinutes float64  `json:"allowedMinutes"`
	// Excluded events do not count: those in Maintenance windows of the
	// SLO, and in Exclusions.
	Excluded    float64        `json:"excluded"`
	Maintenance int            `json:"maintenanceWindows"`
	Exclusions  []SLOExclusion `json:"exclusions"`
}

// reportPeriod is a report's period in a zone: a month, or two dates of
// which the last is included.
func reportPeriod(month, from, to string, loc *time.Location) (time.Time, time.Time, error) {
	if from != "" || to != "" {
		a, err1 := time.ParseInLocation("2006-01-02", from, loc)
		b, err2 := time.ParseInLocation("2006-01-02", to, loc)
		if err1 != nil || err2 != nil || b.Before(a) || b.Sub(a) > 370*24*time.Hour {
			return a, b, errors.New("from and to are dates such as 2026-11-01, at most a year apart")
		}
		return a, b.AddDate(0, 0, 1), nil
	}
	t, err := time.ParseInLocation("2006-01", month, loc)
	if err != nil {
		return t, t, errors.New("month is a month such as 2026-11")
	}
	a, b := monthOf(t, loc)
	return a, b, nil
}

func (m *Module) serviceLevelReport(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	ctx, q := r.Context(), r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "csv" && format != "pdf" {
		platform.Error(w, 400, "format is json, csv or pdf")
		return
	}
	now := time.Now()
	prefs := datetime.LoadInstance(ctx, m.DB)
	month, from, to := q.Get("month"), q.Get("from"), q.Get("to")
	if month == "" && from == "" && to == "" {
		month = now.In(prefs.Location()).Format("2006-01")
	}
	if a, _, err := reportPeriod(month, from, to, prefs.Location()); err != nil {
		platform.Error(w, 400, err.Error())
		return
	} else if a.After(now) || a.Before(now.AddDate(0, 0, -sloKeepDays)) {
		platform.Error(w, 400, "Service levels are kept for 400 days, and this period starts outside them")
		return
	}
	list, err := m.loadSLOs(ctx, `WHERE ($1='' OR s.spec->>'serviceId'=$1) AND (cardinality($2::text[])=0 OR s.id::text=ANY($2))`, q.Get("serviceId"), append([]string{}, q["id"]...))
	if err == nil {
		list, err = m.forReader(r, list)
	}
	if err != nil {
		platform.Error(w, 500, "SLOs could not be read")
		return
	}
	list = slices.DeleteFunc(list, func(s SLO) bool { return s.Hidden })
	if len(list) > 200 {
		platform.Error(w, 400, "Choose a service or SLOs: a report holds up to 200 SLOs")
		return
	}
	rep := ServiceLevelReport{Period: month, GeneratedAt: now.UTC().Truncate(time.Second), GeneratedBy: user(r).Username, Items: []ServiceLevelItem{}}
	if month == "" {
		rep.Period = from + " to " + to
	}
	read := m.nameReader(r)
	for _, s := range list {
		// Months are counted in the SLO's own zone.
		loc := prefs.Location()
		if s.Window == windowMonth {
			loc = sloZone(s.TimeZone)
		}
		a, b, _ := reportPeriod(month, from, to, loc)
		item, err := m.levelItem(ctx, s, a, b, now)
		if err != nil {
			platform.Error(w, 500, "The report could not be made")
			return
		}
		nameIncidents(item.Exclusions, read)
		rep.Items = append(rep.Items, item)
	}
	m.audit(r, "observability.slo.report", "slo-report", "success", map[string]any{"period": rep.Period, "format": format, "slos": len(rep.Items)})
	name := "service-levels-" + strings.ReplaceAll(rep.Period, " ", "-")
	switch format {
	case "csv":
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		_, _ = w.Write(rep.CSV())
	case "pdf":
		body, err := rep.PDF(prefs)
		if err != nil {
			platform.Error(w, 500, "The PDF could not be made")
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.pdf"`)
		_, _ = w.Write(body)
	default:
		platform.JSON(w, 200, rep)
	}
}

func (m *Module) levelItem(ctx context.Context, s SLO, from, to, now time.Time) (ServiceLevelItem, error) {
	if to.After(now) {
		to = now
	}
	it := ServiceLevelItem{ID: s.ID, Name: s.Name, ServiceName: s.ServiceName, Owner: s.Owner, Tier: s.Tier, Source: s.SLI.Type, Target: s.Target,
		From: from, To: to, TimeZone: from.Location().String(), Unit: s.SLI.unit(), AllowedMinutes: (1 - s.Target) * to.Sub(from).Minutes(),
		Maintenance: len(s.Exclusions.Maintenance)}
	buckets, err := m.sloBuckets(ctx, s.ID, from, to)
	if err != nil {
		return it, err
	}
	for _, b := range buckets {
		it.Good, it.Total, it.Excluded = it.Good+b.Good, it.Total+b.Total, it.Excluded+b.XTotal
		if it.MeasuredFrom == nil && b.Total > 0 {
			at := b.At
			if at.Before(from) {
				at = from
			}
			it.MeasuredFrom = &at
		}
	}
	if it.Total > 0 {
		it.Achieved = finite(it.Good / it.Total)
		met := it.Good/it.Total >= s.Target
		it.Met = &met
		it.MissedMinutes = finite((1 - it.Good/it.Total) * to.Sub(from).Minutes())
	}
	it.Exclusions, err = m.loadExclusions(ctx, s.ID, from, to)
	return it, err
}

// sheetCell keeps a spreadsheet from running a cell as a formula.
func sheetCell(s string) string {
	if s != "" && strings.ContainsAny(s[:1], "=+-@\t\r") {
		return "'" + s
	}
	return s
}

func shareWords(v *float64) string {
	if v == nil {
		return "Not measured"
	}
	return strconv.FormatFloat(*v*100, 'f', 3, 64) + "%"
}

func (it ServiceLevelItem) metWords() string {
	if it.Met == nil {
		return "Not measured"
	}
	if *it.Met {
		return "Met"
	}
	return "Missed"
}

// leftOut explains what the result does not count.
func (it ServiceLevelItem) leftOut(when func(time.Time) string) string {
	parts := []string{}
	if it.Excluded > 0 {
		parts = append(parts, strconv.FormatFloat(it.Excluded, 'f', 0, 64)+" "+it.Unit+" left out")
	}
	if it.Maintenance > 0 {
		parts = append(parts, fmt.Sprintf("planned maintenance windows: %d", it.Maintenance))
	}
	for _, x := range it.Exclusions {
		end := "ongoing"
		if x.EndsAt != nil {
			end = when(*x.EndsAt)
		}
		parts = append(parts, fmt.Sprintf("%s (%s to %s): %s", x.Title, when(x.StartsAt), end, x.Reason))
	}
	return strings.Join(parts, "; ")
}

// CSV writes one line per SLO.
func (rep ServiceLevelReport) CSV() []byte {
	var b bytes.Buffer
	c := csv.NewWriter(&b)
	_ = c.Write([]string{"name", "service", "owner", "tier", "source", "from", "to", "time_zone", "measured_from", "target_percent", "achieved_percent", "result",
		"good", "total", "unit", "missed_minutes", "allowed_minutes", "excluded", "left_out"})
	num := func(v float64, d int) string { return strconv.FormatFloat(v, 'f', d, 64) }
	rfc := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	for _, it := range rep.Items {
		achieved, missed, first := "", "", ""
		if it.Achieved != nil {
			achieved, missed = num(*it.Achieved*100, 4), num(*it.MissedMinutes, 1)
		}
		if it.MeasuredFrom != nil {
			first = rfc(*it.MeasuredFrom)
		}
		line := []string{it.Name, it.ServiceName, it.Owner, strconv.Itoa(it.Tier), it.Source, rfc(it.From), rfc(it.To), it.TimeZone, first, num(it.Target*100, 4), achieved, it.metWords(),
			num(it.Good, 0), num(it.Total, 0), it.Unit, missed, num(it.AllowedMinutes, 1), num(it.Excluded, 0), it.leftOut(rfc)}
		for i := range line {
			line[i] = sheetCell(line[i])
		}
		_ = c.Write(line)
	}
	c.Flush()
	return b.Bytes()
}

// PDF lays the report out for customers: a table of results, then what
// each leaves out and why.
func (rep ServiceLevelReport) PDF(prefs datetime.Prefs) ([]byte, error) {
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetCreationDate(rep.GeneratedAt)
	pdf.SetModificationDate(rep.GeneratedAt)
	title := "Service Level Report " + rep.Period
	pdf.SetTitle(title, true)
	pdf.SetCreator("WeManageIt", true)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-12)
		pdf.SetFont("Helvetica", "", 7)
		pdf.SetTextColor(110, 110, 110)
		pdf.CellFormat(0, 6, tr(fmt.Sprintf("%s - generated %s - page %d", title, prefs.Format(rep.GeneratedAt), pdf.PageNo())), "", 0, "L", false, 0, "")
	})
	pdf.AddPage()
	pdflogo.Draw(pdf)
	pdf.SetTextColor(20, 20, 20)
	pdf.SetFont("Helvetica", "B", 20)
	pdf.CellFormat(0, 14, tr(title), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "I", 9)
	pdf.MultiCell(0, 5, tr("Achieved is the share of good events among valid events in the period. Planned maintenance and the exclusions listed below do not count, for or against. Missed is that share of the period's minutes."), "", "L", false)
	pdf.Ln(3)
	cols := []struct {
		name  string
		width float64
	}{{"Service Level", 74}, {"Service", 50}, {"Target", 22}, {"Achieved", 26}, {"Result", 25}, {"Missed (min)", 26}, {"Allowed (min)", 26}, {"Excluded", 28}}
	head := func() {
		pdf.SetFont("Helvetica", "B", 8)
		pdf.SetFillColor(235, 235, 235)
		for _, c := range cols {
			pdf.CellFormat(c.width, 6, c.name, "1", 0, "L", true, 0, "")
		}
		pdf.Ln(-1)
		pdf.SetFont("Helvetica", "", 8)
	}
	head()
	for _, it := range rep.Items {
		if pdf.GetY() > 185 {
			pdf.AddPage()
			head()
		}
		missed := ""
		if it.MissedMinutes != nil {
			missed = strconv.FormatFloat(*it.MissedMinutes, 'f', 1, 64)
		}
		for i, v := range []string{it.Name, it.ServiceName, strconv.FormatFloat(it.Target*100, 'g', 6, 64) + "%", shareWords(it.Achieved), it.metWords(), missed,
			strconv.FormatFloat(it.AllowedMinutes, 'f', 1, 64), strconv.FormatFloat(it.Excluded, 'f', 0, 64) + " " + it.Unit} {
			if n := int(cols[i].width * 0.62); len([]rune(v)) > n {
				v = string([]rune(v)[:n-1]) + "…"
			}
			pdf.CellFormat(cols[i].width, 6, tr(v), "1", 0, "L", false, 0, "")
		}
		pdf.Ln(-1)
	}
	if len(rep.Items) == 0 {
		pdf.CellFormat(277, 6, "No service levels.", "1", 1, "L", false, 0, "")
	}
	pdf.Ln(4)
	pdf.SetFont("Helvetica", "B", 12)
	pdf.CellFormat(0, 8, "Exclusions and Coverage", "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9)
	for _, it := range rep.Items {
		text := it.leftOut(prefs.Format)
		if text == "" {
			text = "nothing excluded"
		}
		if it.MeasuredFrom != nil && it.MeasuredFrom.Sub(it.From) > 24*time.Hour {
			text += "; measured from " + prefs.Format(*it.MeasuredFrom)
		}
		pdf.MultiCell(0, 5, tr(fmt.Sprintf("%s (%s to %s): %s.", it.Name, prefs.Format(it.From), prefs.Format(it.To), text)), "", "L", false)
	}
	var out bytes.Buffer
	err := pdf.Output(&out)
	return out.Bytes(), err
}

// PublicSLO is an SLO on a public status page: its name, target and
// result, and nothing else.
type PublicSLO struct {
	Name      string
	Window    string
	Target    float64
	Achieved  *float64
	Remaining *float64
	State     string
}

// PublicSLOs are the given SLOs that may be shown in public, in order.
func (m *Module) PublicSLOs(ctx context.Context, ids []string) (map[string]PublicSLO, error) {
	list, err := m.loadSLOs(ctx, `WHERE s.id::text=ANY($1) AND s.spec->>'public'='true'`, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]PublicSLO{}
	for _, s := range list {
		p := PublicSLO{Name: s.Name, Target: s.Target, Window: fmt.Sprintf("Last %d Days", s.WindowDays), State: "unknown"}
		if s.Window == windowMonth {
			p.Window = "This Month"
		}
		if s.Standing != nil {
			p.Achieved, p.Remaining, p.State = s.Standing.Achieved, s.Standing.BudgetRemaining, s.Standing.State
		}
		out[s.ID] = p
	}
	return out, nil
}
