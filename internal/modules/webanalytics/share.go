package webanalytics

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

// Share is a link that shows a site's report to whoever has it.
type Share struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// ShareInput makes a link.
type ShareInput struct {
	Name string `json:"name"`
	// Days until it stops working, 1 to 365.
	Days int `json:"days"`
}

// NewShare is a new link, whose path is shown once.
type NewShare struct {
	Share
	Path string `json:"path"`
}

func (m *Module) listShares(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok || !m.mustManage(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,expires_at,created_by,created_at FROM web_analytics_shares WHERE site_id=$1 AND tenant_id=$2 ORDER BY created_at DESC`, s.ID, owner(r))
	if err == nil {
		var list []Share
		if list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Share]); err == nil {
			platform.JSON(w, 200, append([]Share{}, list...))
			return
		}
	}
	platform.Error(w, 500, "Could not load the links")
}

func (m *Module) createShare(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	var in ShareInput
	if !ok || !m.mustManage(w, r) || !platform.Decode(w, r, &in) {
		return
	}
	in.Name = clip(in.Name, 81)
	if n := len([]rune(in.Name)); n == 0 || n > 80 || in.Days < 1 || in.Days > 365 {
		platform.Error(w, 400, "Give the link a name of up to 80 characters and 1 to 365 days")
		return
	}
	token, err := randomHex(32)
	now := m.now().UTC()
	out := NewShare{Share{platform.ID(), in.Name, now.AddDate(0, 0, in.Days), platform.CurrentUser(r).Username, now}, "/analytics/" + token}
	if err == nil {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `INSERT INTO web_analytics_shares(id,site_id,name,digest,expires_at,created_by,created_at,tenant_id) SELECT $1,$2,$3,$4,$5,$6,$7,$8 WHERE (SELECT count(*) FROM web_analytics_shares WHERE site_id=$2)<50`,
			out.ID, s.ID, out.Name, digest(token), out.ExpiresAt, out.CreatedBy, now, owner(r))
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "A site has up to 50 links; remove one first")
			return
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not make the link")
		return
	}
	m.audited(r, "webanalytics.share.create", s.ID, nil, out.Share)
	platform.JSON(w, 201, out)
}

func (m *Module) deleteShare(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok || !m.mustManage(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM web_analytics_shares WHERE id::text=$1 AND site_id=$2 AND tenant_id=$3`, r.PathValue("share"), s.ID, owner(r))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Link not found")
		return
	}
	m.audited(r, "webanalytics.share.delete", s.ID, map[string]string{"share": r.PathValue("share")}, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// sharedReport answers whoever holds a link: the site's report and nothing
// about how it is set up. An unknown and an expired link answer alike.
func (m *Module) sharedReport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if !m.rate.Address("r:", platform.ClientIP(r), 60, m.now()) {
		m.tooMany(w)
		return
	}
	ctx := tenant.AsPlatform(r.Context())
	list, err := m.sites(ctx, `s.id=(SELECT site_id FROM web_analytics_shares WHERE digest=$1 AND expires_at>$2)`, digest(r.PathValue("token")), m.now())
	if err != nil {
		platform.Error(w, 503, "Try again shortly")
		return
	}
	if len(list) != 1 || (list[0].tenant != tenant.Platform && (m.TenantOpen == nil || !m.TenantOpen(ctx, list[0].tenant))) {
		platform.Error(w, 404, "This link does not exist or has expired")
		return
	}
	x, msg := ask(list[0], r.URL.Query(), m.now())
	if msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	out, err := m.report(ctx, x)
	if err != nil {
		failed(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// span writes seconds the way people say them.
func span(s *float64) string {
	switch {
	case s == nil:
		return "no data"
	case *s < 60:
		return fmt.Sprintf("%.0f seconds", *s)
	}
	return fmt.Sprintf("%.0f minutes", math.Round(*s/60))
}

func (r Report) text() (title, message string) {
	title = fmt.Sprintf("Web Analytics: %s had %d visitors", intake.Plain(r.Site), r.Totals.Visitors)
	var b strings.Builder
	fmt.Fprintf(&b, "%s to %s\n\n", r.From.Format("2 Jan 2006"), r.To.Add(-time.Nanosecond).Format("2 Jan 2006"))
	fmt.Fprintf(&b, "Visitors: %d, before %d\nVisits: %d, before %d\nPage views: %d, before %d\nVisit duration: %s\n",
		r.Totals.Visitors, r.Previous.Visitors, r.Totals.Visits, r.Previous.Visits, r.Totals.Views, r.Previous.Views, span(r.Totals.Seconds))
	for _, d := range []struct{ key, label string }{{"page", "Top pages"}, {"source", "Top sources"}} {
		rows := r.Breakdowns[d.key]
		if len(rows) == 0 {
			continue
		}
		b.WriteString("\n" + d.label + ":\n")
		for _, x := range rows[:min(5, len(rows))] {
			if x.Value == "" {
				x.Value = "Direct"
			}
			fmt.Fprintf(&b, "- %s: %d visitors\n", intake.Quote(x.Value), x.Visitors)
		}
	}
	return title, b.String()
}

// period is the last whole week (from Monday) or month before now, in the
// site's time zone.
func period(every string, now time.Time, loc *time.Location) (from, to time.Time) {
	n := now.In(loc)
	y, mo, d := n.Date()
	if every == "monthly" {
		return time.Date(y, mo-1, 1, 0, 0, 0, 0, loc), time.Date(y, mo, 1, 0, 0, 0, 0, loc)
	}
	d -= (int(n.Weekday()) + 6) % 7
	return time.Date(y, mo, d-7, 0, 0, 0, 0, loc), time.Date(y, mo, d, 0, 0, 0, 0, loc)
}

// reportHour is when in the day after a period its report goes out.
const reportHour = 8 * time.Hour

// sendReports sends each site's report once a period. The time is kept
// first, so one that fails is skipped rather than sent every minute.
func (m *Module) sendReports(ctx context.Context, now time.Time) error {
	if m.Notify == nil {
		return nil
	}
	list, err := m.sites(ctx, `s.tenant_id=1 AND s.enabled AND s.settings->>'report' IN ('weekly','monthly')`)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range list {
		from, to := period(s.Report, now, s.location())
		if now.Before(to.Add(reportHour)) || s.CreatedAt.After(to) || (s.reportedAt != nil && !s.reportedAt.Before(to)) {
			continue
		}
		if _, err = m.DB.Exec(ctx, `UPDATE web_analytics_sites SET reported_at=$2 WHERE id=$1`, s.ID, now); err != nil {
			errs = append(errs, err)
			continue
		}
		out, err := m.report(ctx, question{site: s, from: from, to: to, filters: map[string]string{}})
		if err == nil {
			title, message := out.text()
			err = m.Notify(ctx, "analytics_report:"+s.ID+":"+to.Format(time.DateOnly), title, message)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

const (
	maxImport     = 10 << 20
	maxImportRows = 200_000
)

// headings are the column names other tools' exports use, by what they
// mean here.
var headings = map[string]string{
	"date": "date", "day": "date",
	"visitors": "visitors", "unique visitors": "visitors", "uniques": "visitors", "users": "visitors", "active users": "visitors", "total users": "visitors",
	"visits": "visits", "sessions": "visits",
	"pageviews": "views", "page views": "views", "views": "views", "hits": "views",
	"page": "page", "path": "page", "page path": "page", "url": "page", "source": "source", "session source": "source", "referrer": "referrer", "medium": "medium", "campaign": "campaign",
	"country": "country", "device": "device", "browser": "browser", "os": "os", "operating system": "os", "event": "event", "event name": "event",
}

// Imported says what an import took.
type Imported struct {
	Rows      int    `json:"rows"`
	Dimension string `json:"dimension"`
	// Skipped are days this site already counts itself, and rows that
	// cannot be read.
	Skipped int `json:"skipped"`
}

// importCSV brings numbers from another tool: one row a day, or a day and
// a value such as a page or a country. Rows for days the site already
// counted itself are skipped, so nothing counts twice.
func (m *Module) importCSV(w http.ResponseWriter, r *http.Request) {
	s, ok := m.site(w, r)
	if !ok || !m.mustManage(w, r) {
		return
	}
	ctx, owned := r.Context(), strconv.FormatInt(owner(r), 10)
	waiting, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	// A file takes much memory to read, so each tenant imports one at a time.
	leave, err := m.files.Wait(waiting, intake.Seat{Key: "", Most: 3}, intake.Seat{Key: owned, Most: 1})
	if err != nil {
		w.Header().Set("Retry-After", "30")
		platform.Error(w, 429, "Another file is being imported; try again in a moment")
		return
	}
	defer leave()
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
	rows, out, msg := readImport(http.MaxBytesReader(w, r.Body, maxImport), s.KeepQuery, m.now())
	if msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	most := m.importRows(ctx, tenant.ID(owner(r)))
	fail := func() { platform.Error(w, 500, "Could not import the file") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	// Two imports at once must not both take what is left.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()||':webanalytics.import:'||$1::text))`, owned); err != nil {
		fail()
		return
	}
	before, err := imported(ctx, tx, owner(r))
	if err != nil {
		fail()
		return
	}
	var first *time.Time
	if err = tx.QueryRow(ctx, `SELECT min(started_at) FROM web_analytics_visits WHERE site_id=$1 AND tenant_id=$2`, s.ID, owner(r)).Scan(&first); err != nil {
		fail()
		return
	}
	own := "9999-12-31"
	if first != nil {
		own = first.In(s.location()).Format(time.DateOnly)
	}
	batch := &pgx.Batch{}
	for _, x := range rows {
		if x.day >= own {
			out.Skipped++
			continue
		}
		out.Rows++
		batch.Queue(`INSERT INTO web_analytics_imported(site_id,day,dimension,value,visitors,visits,views,tenant_id) VALUES($1,$2::date,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(site_id,day,dimension,value) DO UPDATE SET visitors=EXCLUDED.visitors,visits=EXCLUDED.visits,views=EXCLUDED.views`, s.ID, x.day, out.Dimension, x.value, x.visitors, x.visits, x.views, owner(r))
	}
	if batch.Len() > 0 {
		if err = tx.SendBatch(ctx, batch).Close(); err != nil {
			fail()
			return
		}
	}
	after, err := imported(ctx, tx, owner(r))
	if err != nil {
		fail()
		return
	}
	if after > before && after > most {
		platform.Error(w, 409, fmt.Sprintf("Up to %d imported rows are kept, and there are %d already; this file would add %d", most, before, after-before))
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail()
		return
	}
	m.audited(r, "webanalytics.import", s.ID, nil, out)
	platform.JSON(w, 200, out)
}

type importRow struct {
	day, value              string
	visitors, visits, views int64
}

// readImport reads a CSV by its headings. Rows of one day and value are
// added up.
func readImport(in io.Reader, keep []string, now time.Time) ([]importRow, Imported, string) {
	out := Imported{Dimension: "total"}
	c := csv.NewReader(in)
	c.FieldsPerRecord, c.LazyQuotes, c.ReuseRecord = -1, true, true
	head, err := c.Read()
	if err != nil {
		return nil, out, "The file is not a CSV file"
	}
	at := map[string]int{}
	for i, h := range head {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		if means, ok := headings[strings.ReplaceAll(h, "_", " ")]; ok {
			if _, taken := at[means]; !taken {
				at[means] = i
			}
		}
	}
	if _, ok := at["date"]; !ok {
		return nil, out, "The file needs a date column"
	}
	_, a := at["visitors"]
	_, b := at["views"]
	if !a && !b {
		return nil, out, "The file needs a visitors or page views column"
	}
	for _, d := range dimensions {
		if _, ok := at[d]; ok {
			out.Dimension = d
			break
		}
	}
	index := map[[2]string]int{}
	rows := []importRow{}
	for {
		rec, err := c.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return nil, out, "The file is at most 10 MiB"
		}
		if err != nil {
			out.Skipped++
			continue
		}
		get := func(k string) string {
			if i, ok := at[k]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		number := func(k string) int64 {
			n, err := strconv.ParseInt(strings.ReplaceAll(get(k), ",", ""), 10, 64)
			if err != nil || n < 0 || n > 1<<40 {
				return 0
			}
			return n
		}
		x := importRow{value: get(out.Dimension), visitors: number("visitors"), visits: number("visits"), views: number("views")}
		var day time.Time
		for _, layout := range []string{time.DateOnly, "20060102", "2006/01/02", time.RFC3339, "2006-01-02 15:04:05"} {
			if day, err = time.Parse(layout, get("date")); err == nil {
				break
			}
		}
		if err != nil || day.After(now) || day.Year() < 2000 {
			out.Skipped++
			continue
		}
		x.day = day.Format(time.DateOnly)
		if slices.Contains([]string{"page", "entry", "exit"}, out.Dimension) {
			raw := x.value
			if strings.HasPrefix(raw, "/") {
				raw = "https://import.example" + raw
			}
			p, ok := parsePage(raw, keep)
			if !ok {
				out.Skipped++
				continue
			}
			x.value = p.path
		} else {
			x.value = emailText.ReplaceAllString(clip(x.value, 200), ":email")
		}
		k := [2]string{x.day, x.value}
		if i, ok := index[k]; ok {
			rows[i].visitors, rows[i].visits, rows[i].views = rows[i].visitors+x.visitors, rows[i].visits+x.visits, rows[i].views+x.views
			continue
		}
		if len(rows) >= maxImportRows {
			return nil, out, "The file has too many rows; import it in parts"
		}
		index[k] = len(rows)
		rows = append(rows, x)
	}
	return rows, out, ""
}

// readLogs counts visits from the access logs sites name.
func (m *Module) readLogs(ctx context.Context) error {
	if m.ProxyLog == nil {
		return nil
	}
	list, err := m.sites(ctx, `s.tenant_id=1 AND s.enabled AND s.log_server IS NOT NULL`)
	if err != nil {
		return err
	}
	type source struct{ server, path string }
	groups := map[source][]Site{}
	for _, s := range list {
		k := source{s.LogServer, s.LogPath}
		groups[k] = append(groups[k], s)
	}
	var errs []error
	for k, sites := range groups {
		errs = append(errs, m.readLog(ctx, k.server, k.path, sites))
	}
	return errors.Join(errs...)
}
