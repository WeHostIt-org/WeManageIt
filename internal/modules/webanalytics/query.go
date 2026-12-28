package webanalytics

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// columns are the breakdowns that are a column of a visit.
var columns = map[string]string{
	"source": "source", "referrer": "referrer", "medium": "medium", "campaign": "campaign", "country": "country",
	"device": "device", "browser": "browser", "os": "os", "entry": "entry", "exit": "exit",
}

// listed are the breakdowns that count a visit's events, by kind.
var listed = map[string]string{"page": KindView, "event": KindEvent, "outbound": KindOutbound, "download": KindDownload}

// dimensions are every breakdown, in the order the report has them.
var dimensions = []string{"page", "entry", "exit", "source", "referrer", "medium", "campaign", "country", "device", "browser", "os", "event", "outbound", "download"}

// filterKeys are the breakdowns one can filter by.
var filterKeys = []string{"page", "event", "source", "referrer", "medium", "campaign", "country", "device", "browser", "os", "entry", "exit"}

// question is what a report is asked: a site, a time and filters.
type question struct {
	site     Site
	from, to time.Time
	filters  map[string]string
}

func ask(s Site, q url.Values, now time.Time) (question, string) {
	loc := s.location()
	// Up to and including this second.
	x := question{site: s, to: now.Truncate(time.Second).Add(time.Second), filters: map[string]string{}}
	days := 30
	if v := q.Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1830 {
			return x, "days is 1 to 1830"
		}
		days = n
	}
	// Whole days: today so far, and the days before it.
	y, m, d := now.In(loc).Date()
	x.from = time.Date(y, m, d-days+1, 0, 0, 0, 0, loc)
	for _, e := range []struct {
		key string
		at  *time.Time
		add int
	}{{"from", &x.from, 0}, {"to", &x.to, 1}} {
		if v := q.Get(e.key); v != "" {
			t, err := time.ParseInLocation(time.DateOnly, v, loc)
			if err != nil {
				return x, "Give from and to as days, such as 2026-03-01"
			}
			// Through the end of the last day.
			*e.at = time.Date(t.Year(), t.Month(), t.Day()+e.add, 0, 0, 0, 0, loc)
		}
	}
	if !x.from.Before(x.to) || x.to.Sub(x.from) > 1831*24*time.Hour {
		return x, "Choose a time of 1 day to 5 years"
	}
	for _, k := range filterKeys {
		if q.Has(k) {
			v := q.Get(k)
			if len(v) > 500 {
				return x, "A filter is too long"
			}
			x.filters[k] = v
		}
	}
	return x, ""
}

// before is the same length of time directly before.
func (x question) before() question {
	x.from, x.to = x.from.Add(-x.to.Sub(x.from)), x.from
	return x
}

// where is the condition visits v match, with its arguments. Every query
// names the site's tenant beside the site.
func (x question) where() (string, []any) {
	args := []any{x.site.ID, int64(x.site.tenant), x.from, x.to}
	sql := `v.site_id=$1 AND v.tenant_id=$2 AND v.started_at>=$3 AND v.started_at<$4`
	for _, k := range filterKeys {
		f, ok := x.filters[k]
		if !ok {
			continue
		}
		args = append(args, f)
		n := "$" + strconv.Itoa(len(args))
		if c, ok := columns[k]; ok {
			sql += ` AND v.` + c + `=` + n
			continue
		}
		col := "name"
		if k == "page" {
			col = "path"
		}
		sql += ` AND EXISTS(SELECT 1 FROM web_analytics_events f WHERE f.visit_id=v.id AND f.kind='` + listed[k] + `' AND f.` + col + `=` + n + `)`
	}
	return sql, args
}

// Totals are the numbers of a time. Visitors are counted a day at a time:
// someone who comes on two days counts twice, since nothing links them.
type Totals struct {
	Visitors int64 `json:"visitors"`
	Visits   int64 `json:"visits"`
	Views    int64 `json:"views"`
	Events   int64 `json:"events"`
	// Bounce is the share of visits with one page and no event, and
	// Seconds how long a visit lasts on average; nil without visits.
	Bounce  *float64 `json:"bounce"`
	Seconds *float64 `json:"seconds"`
}

const totalsSQL = `count(DISTINCT v.visitor),count(*),COALESCE(sum(v.views),0)::bigint,COALESCE(sum(v.events),0)::bigint,
 avg(CASE WHEN v.views<=1 AND v.events=0 THEN 1.0 ELSE 0.0 END)::float8,avg(extract(epoch FROM v.last_at-v.started_at))::float8`

func (t *Totals) fields() []any {
	return []any{&t.Visitors, &t.Visits, &t.Views, &t.Events, &t.Bounce, &t.Seconds}
}

// Point is an hour, day, week or month of a series.
type Point struct {
	At       time.Time `json:"at"`
	Visitors int64     `json:"visitors"`
	Visits   int64     `json:"visits"`
	Views    int64     `json:"views"`
}

// Row is one value of a breakdown.
type Row struct {
	// Value is empty for what is not known, or for direct visits.
	Value    string `json:"value"`
	Visitors int64  `json:"visitors"`
	Visits   int64  `json:"visits"`
	// Count is page views, or how often the event happened.
	Count int64 `json:"count"`
}

// GoalResult is how many visits reached a goal.
type GoalResult struct {
	Goal
	Visits int64 `json:"visits"`
	// Rate is their share of all visits; nil without visits.
	Rate *float64 `json:"rate"`
}

// StepResult is how many visits came as far as a funnel's step, having gone
// through all before it.
type StepResult struct {
	Goal
	Visits int64 `json:"visits"`
	// Rate is their share of the visits that began the funnel, and Kept of
	// those at the step before; nil without visits.
	Rate *float64 `json:"rate"`
	Kept *float64 `json:"kept"`
}

// FunnelResult is how far visits came through a funnel.
type FunnelResult struct {
	Name  string       `json:"name"`
	Steps []StepResult `json:"steps"`
}

// Report is a site's analytics over a time.
type Report struct {
	Site     string    `json:"site"`
	Timezone string    `json:"timezone"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Totals   Totals    `json:"totals"`
	Previous Totals    `json:"previous"`
	// Unit is what a point covers: hour, day, week or month.
	Unit   string  `json:"unit"`
	Series []Point `json:"series"`
	// Breakdowns are the ten most frequent values of each dimension.
	Breakdowns map[string][]Row `json:"breakdowns"`
	Goals      []GoalResult     `json:"goals"`
	Funnels    []FunnelResult   `json:"funnels"`
	// Imported says that numbers brought from another tool are included.
	Imported bool `json:"imported"`
}

// read runs f in a read-only transaction with a time limit, so a report
// over years cannot hold the database.
func (m *Module) read(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := m.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='20s'`); err != nil {
		return err
	}
	return f(tx)
}

func (m *Module) totals(ctx context.Context, q querier, x question) (Totals, bool, error) {
	var t Totals
	where, args := x.where()
	if err := q.QueryRow(ctx, `SELECT `+totalsSQL+` FROM web_analytics_visits v WHERE `+where, args...).Scan(t.fields()...); err != nil {
		return t, false, err
	}
	if len(x.filters) > 0 {
		return t, false, nil // imported numbers cannot be filtered
	}
	var a, b, c int64
	err := q.QueryRow(ctx, `SELECT COALESCE(sum(visitors),0)::bigint,COALESCE(sum(visits),0)::bigint,COALESCE(sum(views),0)::bigint FROM web_analytics_imported WHERE site_id=$1 AND tenant_id=$2 AND day>=$3::date AND day<$4::date AND dimension='total'`,
		x.importedArgs()...).Scan(&a, &b, &c)
	t.Visitors, t.Visits, t.Views = t.Visitors+a, t.Visits+b, t.Views+c
	return t, a+b+c > 0, err
}

// importedArgs name the days of a question, in the site's time zone. A day
// that has begun counts.
func (x question) importedArgs() []any {
	loc := x.site.location()
	return []any{x.site.ID, int64(x.site.tenant), x.from.In(loc).Format(time.DateOnly), x.to.Add(-time.Nanosecond).In(loc).AddDate(0, 0, 1).Format(time.DateOnly)}
}

func (x question) unit() string {
	switch days := x.to.Sub(x.from).Hours() / 24; {
	case days <= 2:
		return "hour"
	case days <= 92:
		return "day"
	case days <= 366:
		return "week"
	}
	return "month"
}

func (m *Module) series(ctx context.Context, q querier, x question) (string, []Point, error) {
	unit, loc := x.unit(), x.site.location()
	where, args := x.where()
	args = append(args, unit, x.site.Timezone)
	u, z := "$"+strconv.Itoa(len(args)-1), "$"+strconv.Itoa(len(args))
	found := map[string]Point{}
	const wall = "2006-01-02T15"
	keep := func(sql string, args ...any) error {
		rows, err := q.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var at string
			var p Point
			if err := rows.Scan(&at, &p.Visitors, &p.Visits, &p.Views); err != nil {
				return err
			}
			o := found[at]
			found[at] = Point{Visitors: o.Visitors + p.Visitors, Visits: o.Visits + p.Visits, Views: o.Views + p.Views}
		}
		return rows.Err()
	}
	if err := keep(`SELECT to_char(date_trunc(`+u+`::text,v.started_at AT TIME ZONE `+z+`::text),'YYYY-MM-DD"T"HH24'),count(DISTINCT v.visitor),count(*),COALESCE(sum(v.views),0)::bigint FROM web_analytics_visits v WHERE `+where+` GROUP BY 1`, args...); err != nil {
		return unit, nil, err
	}
	if len(x.filters) == 0 && unit != "hour" {
		if err := keep(`SELECT to_char(date_trunc($5::text,day::timestamp),'YYYY-MM-DD"T"HH24'),sum(visitors)::bigint,sum(visits)::bigint,sum(views)::bigint FROM web_analytics_imported WHERE site_id=$1 AND tenant_id=$2 AND day>=$3::date AND day<$4::date AND dimension='total' GROUP BY 1`,
			append(x.importedArgs(), unit)...); err != nil {
			return unit, nil, err
		}
	}
	out := []Point{}
	a := x.from.In(loc)
	y, mo, d := a.Date()
	h := 0
	switch unit {
	case "hour":
		h = a.Hour()
	case "week":
		d -= (int(a.Weekday()) + 6) % 7
	case "month":
		d = 1
	}
	for n := 0; n < 1000; n++ {
		at := time.Date(y, mo, d, h, 0, 0, 0, loc)
		if !at.Before(x.to) {
			break
		}
		key := at.Format(wall)
		p := found[key]
		p.At = at
		// The hour that does not exist when clocks change is left out.
		if len(out) == 0 || at.After(out[len(out)-1].At) {
			out = append(out, p)
		}
		switch unit {
		case "hour":
			h++
		case "day":
			d++
		case "week":
			d += 7
		case "month":
			mo++
		}
	}
	return unit, out, nil
}

func (m *Module) breakdown(ctx context.Context, q querier, x question, dimension string, limit int) ([]Row, error) {
	where, args := x.where()
	var sql string
	if c, ok := columns[dimension]; ok {
		sql = `SELECT v.` + c + ` AS value,count(DISTINCT v.visitor) AS visitors,count(*) AS visits,COALESCE(sum(v.views),0)::bigint AS n FROM web_analytics_visits v WHERE ` + where
		// Only visits that have one: most have no campaign, and that is
		// no finding.
		if slices.Contains([]string{"medium", "campaign", "referrer", "entry", "exit"}, dimension) {
			sql += ` AND v.` + c + `<>''`
		}
		sql += ` GROUP BY 1`
	} else {
		col := "name"
		if dimension == "page" {
			col = "path"
		}
		sql = `SELECT e.` + col + ` AS value,count(DISTINCT v.visitor) AS visitors,count(DISTINCT v.id) AS visits,count(*) AS n FROM web_analytics_visits v JOIN web_analytics_events e ON e.visit_id=v.id AND e.kind='` + listed[dimension] + `' WHERE ` + where + ` GROUP BY 1`
	}
	if len(x.filters) == 0 {
		// Days in the imported part are bound after the visits' arguments.
		n := len(args)
		args = append(args, x.importedArgs()[2:]...)
		args = append(args, dimension)
		p := func(i int) string { return "$" + strconv.Itoa(n+i) }
		sql += ` UNION ALL SELECT value,sum(visitors)::bigint,sum(visits)::bigint,sum(views)::bigint FROM web_analytics_imported WHERE site_id=$1 AND tenant_id=$2 AND day>=` + p(1) + `::date AND day<` + p(2) + `::date AND dimension=` + p(3) + ` GROUP BY 1`
	}
	rows, err := q.Query(ctx, `SELECT value,sum(visitors)::bigint,sum(visits)::bigint,sum(n)::bigint FROM (`+sql+`) x GROUP BY 1 ORDER BY 2 DESC,4 DESC,1 LIMIT `+strconv.Itoa(limit), args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Row])
	return append([]Row{}, list...), err
}

// reached is the condition an event e that reaches g meets, with the value
// it binds as n.
func (g Goal) reached(n string) (sql, value string) {
	kind, col := KindEvent, "name"
	if g.Kind == "page" {
		kind, col = KindView, "path"
	}
	sql = `e.kind='` + kind + `' AND `
	if prefix, ok := strings.CutSuffix(g.Match, "*"); ok {
		return sql + `starts_with(e.` + col + `,` + n + `)`, prefix
	}
	return sql + `e.` + col + `=` + n, g.Match
}

// funnels follows visits through each funnel: a step counts once it comes
// after the step before it, whatever happened in between.
func (m *Module) funnels(ctx context.Context, q querier, x question) ([]FunnelResult, error) {
	out := []FunnelResult{}
	for _, f := range x.site.Funnels {
		where, args := x.where()
		sql, counts := `WITH s0 AS (SELECT v.id AS visit FROM web_analytics_visits v WHERE `+where+`)`, []string{}
		r := FunnelResult{Name: f.Name, Steps: make([]StepResult, len(f.Steps))}
		into := make([]any, len(f.Steps))
		for i, g := range f.Steps {
			match, value := g.reached("$" + strconv.Itoa(len(args)+1))
			args = append(args, value)
			if i > 0 {
				// One event is never two steps.
				match += ` AND e.at>=p.at AND e.id<>p.event`
			}
			sql += `,s` + strconv.Itoa(i+1) + ` AS (SELECT p.visit,n.at,n.event FROM s` + strconv.Itoa(i) + ` p CROSS JOIN LATERAL (SELECT e.at,e.id AS event FROM web_analytics_events e WHERE e.visit_id=p.visit AND ` + match + ` ORDER BY e.at LIMIT 1) n)`
			counts = append(counts, `(SELECT count(*) FROM s`+strconv.Itoa(i+1)+`)`)
			r.Steps[i].Goal, into[i] = g, &r.Steps[i].Visits
		}
		if err := q.QueryRow(ctx, sql+` SELECT `+strings.Join(counts, ","), args...).Scan(into...); err != nil {
			return nil, err
		}
		for i := range r.Steps {
			s := &r.Steps[i]
			s.Rate = share(s.Visits, r.Steps[0].Visits)
			if i > 0 {
				s.Kept = share(s.Visits, r.Steps[i-1].Visits)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func share(n, of int64) *float64 {
	if of == 0 {
		return nil
	}
	v := float64(n) / float64(of)
	return &v
}

func (m *Module) goals(ctx context.Context, q querier, x question, visits int64) ([]GoalResult, error) {
	out := []GoalResult{}
	where, args := x.where()
	n := "$" + strconv.Itoa(len(args)+1)
	for _, g := range x.site.Goals {
		match, value := g.reached(n)
		r := GoalResult{Goal: g}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM web_analytics_visits v WHERE `+where+` AND EXISTS(SELECT 1 FROM web_analytics_events e WHERE e.visit_id=v.id AND `+match+`)`, append(slices.Clone(args), value)...).Scan(&r.Visits); err != nil {
			return nil, err
		}
		r.Rate = share(r.Visits, visits)
		out = append(out, r)
	}
	return out, nil
}

func (m *Module) report(ctx context.Context, x question) (Report, error) {
	out := Report{Site: x.site.Name, Timezone: x.site.Timezone, From: x.from, To: x.to, Breakdowns: map[string][]Row{}}
	err := m.read(ctx, func(tx pgx.Tx) error {
		var err error
		if out.Totals, out.Imported, err = m.totals(ctx, tx, x); err != nil {
			return err
		}
		if out.Previous, _, err = m.totals(ctx, tx, x.before()); err != nil {
			return err
		}
		if out.Unit, out.Series, err = m.series(ctx, tx, x); err != nil {
			return err
		}
		for _, d := range dimensions {
			if out.Breakdowns[d], err = m.breakdown(ctx, tx, x, d, 10); err != nil {
				return err
			}
		}
		if out.Goals, err = m.goals(ctx, tx, x, out.Totals.Visits); err != nil {
			return err
		}
		out.Funnels, err = m.funnels(ctx, tx, x)
		return err
	})
	return out, err
}

// asked reads a request's site and question.
func (m *Module) asked(w http.ResponseWriter, r *http.Request) (question, bool) {
	s, ok := m.site(w, r)
	if !ok {
		return question{}, false
	}
	x, msg := ask(s, r.URL.Query(), m.now())
	if msg != "" {
		platform.Error(w, 400, msg)
		return x, false
	}
	return x, true
}

func failed(w http.ResponseWriter, err error) {
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "57014") {
		platform.Error(w, 503, "This took too long; choose a shorter time")
		return
	}
	platform.Error(w, 500, "Could not load the analytics")
}

func (m *Module) siteReport(w http.ResponseWriter, r *http.Request) {
	x, ok := m.asked(w, r)
	if !ok {
		return
	}
	out, err := m.report(r.Context(), x)
	if err != nil {
		failed(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) siteBreakdown(w http.ResponseWriter, r *http.Request) {
	d := r.URL.Query().Get("dimension")
	if !slices.Contains(dimensions, d) {
		platform.Error(w, 400, "dimension is one of "+strings.Join(dimensions, ", "))
		return
	}
	x, ok := m.asked(w, r)
	if !ok {
		return
	}
	var out []Row
	err := m.read(r.Context(), func(tx pgx.Tx) (err error) {
		out, err = m.breakdown(r.Context(), tx, x, d, 500)
		return err
	})
	if err != nil {
		failed(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// Live is who is on a site now.
type Live struct {
	// Visitors were active in the last five minutes.
	Visitors int64 `json:"visitors"`
	// Minutes are the page views of each of the last 30 minutes, oldest
	// first.
	Minutes []int64 `json:"minutes"`
	Pages   []Row   `json:"pages"`
}

func (m *Module) siteLive(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok {
		return
	}
	ctx, now := r.Context(), m.now().UTC()
	out := Live{Minutes: make([]int64, 30), Pages: []Row{}}
	err := m.read(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT visitor) FROM web_analytics_visits WHERE site_id=$1 AND tenant_id=$2 AND last_at>$3`, s.ID, owner(r), now.Add(-5*time.Minute)).Scan(&out.Visitors); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT floor(extract(epoch FROM $4::timestamptz-at)/60)::int,count(*) FROM web_analytics_events WHERE site_id=$1 AND tenant_id=$2 AND kind='view' AND at>$3 AND at<=$4 GROUP BY 1`, s.ID, owner(r), now.Add(-30*time.Minute), now)
		if err != nil {
			return err
		}
		for rows.Next() {
			var ago int
			var n int64
			if err = rows.Scan(&ago, &n); err != nil {
				rows.Close()
				return err
			}
			if ago >= 0 && ago < 30 {
				out.Minutes[29-ago] = n
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT e.path,count(DISTINCT v.visitor),count(DISTINCT v.id),count(*) FROM web_analytics_events e JOIN web_analytics_visits v ON v.id=e.visit_id WHERE e.site_id=$1 AND e.tenant_id=$2 AND e.kind='view' AND e.at>$3 GROUP BY 1 ORDER BY 2 DESC,4 DESC,1 LIMIT 10`, s.ID, owner(r), now.Add(-5*time.Minute)); err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Row])
		out.Pages = append(out.Pages, list...)
		return err
	})
	if err != nil {
		failed(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// cell keeps a spreadsheet from running a value as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (m *Module) siteExport(w http.ResponseWriter, r *http.Request) {
	x, ok := m.asked(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	dimension := q.Get("dimension")
	if dimension != "" && !slices.Contains(dimensions, dimension) {
		platform.Error(w, 400, "dimension is one of "+strings.Join(dimensions, ", "))
		return
	}
	name := "web-analytics-" + x.from.Format("20060102") + "-" + x.to.Format("20060102")
	if q.Get("format") == "json" {
		out, err := m.report(r.Context(), x)
		if err != nil {
			failed(w, err)
			return
		}
		m.audited(r, "webanalytics.export", x.site.ID, nil, nil)
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
		platform.JSON(w, 200, out)
		return
	}
	var records [][]string
	err := m.read(r.Context(), func(tx pgx.Tx) error {
		num := func(n int64) string { return strconv.FormatInt(n, 10) }
		if dimension != "" {
			list, err := m.breakdown(r.Context(), tx, x, dimension, 100_000)
			records = append(records, []string{dimension, "visitors", "visits", "count"})
			for _, y := range list {
				records = append(records, []string{cell(y.Value), num(y.Visitors), num(y.Visits), num(y.Count)})
			}
			return err
		}
		_, list, err := m.series(r.Context(), tx, x)
		records = append(records, []string{"start", "visitors", "visits", "views"})
		for _, p := range list {
			records = append(records, []string{p.At.Format(time.RFC3339), num(p.Visitors), num(p.Visits), num(p.Views)})
		}
		return err
	})
	if err != nil {
		failed(w, err)
		return
	}
	m.audited(r, "webanalytics.export", x.site.ID, nil, nil)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	_ = csv.NewWriter(w).WriteAll(records)
}
