package business

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Period is a run of days, both ends included, as 2027-01-31.
type Period struct {
	Since string `json:"since"`
	Until string `json:"until"`
}

// Metric is one number about the whole time. Value is empty when there is
// nothing to say.
type Metric struct {
	Metric string `json:"metric"`
	Value  string `json:"value"`
	// Of is what it is a part of, or empty.
	Of string `json:"of"`
}

// Report is one number over time, and a few about all of it.
type Report struct {
	// Report is sales (monthly income of the deals that were agreed),
	// customers and people (how many there were at the end of each period)
	// or support (requests raised).
	Report string `json:"report"`
	// Values belong to the periods, in their order. Money is exact.
	Values  []string `json:"values"`
	Metrics []Metric `json:"metrics"`
}

// Reports are the reports the caller may read.
type Reports struct {
	Period
	// Step is day, week or month: how long each period is.
	Step     string   `json:"step"`
	Periods  []Period `json:"periods"`
	Currency string   `json:"currency"`
	Reports  []Report `json:"reports"`
}

// SupportNumbers is what Work measured about requests.
type SupportNumbers struct {
	// Raised belongs to the periods, in their order; the rest is about all
	// of them.
	Raised                                       []int
	ReplyMet, ReplyMissed, SolveMet, SolveMissed int
	Ratings                                      int
	Rating                                       float64
}

type reportAsk struct {
	since, until      time.Time
	owner, list       string
	account           string
	customers, people bool
}

const mostReportDays = 366 * 5

// periods cuts the time into days (a month at most), weeks (a quarter) or
// months. The first and the last can be shorter.
func (a reportAsk) periods() (string, []Period) {
	days := int(a.until.Sub(a.since).Hours()/24) + 1
	step, next := "month", func(t time.Time) time.Time { return time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC) }
	if days <= 31 {
		step, next = "day", func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }
	} else if days <= 92 {
		step, next = "week", func(t time.Time) time.Time { return t.AddDate(0, 0, 7-(int(t.Weekday())+6)%7) }
	}
	out := []Period{}
	for t := a.since; !t.After(a.until); {
		n := next(t)
		end := n.AddDate(0, 0, -1)
		if end.After(a.until) {
			end = a.until
		}
		out = append(out, Period{t.Format(time.DateOnly), end.Format(time.DateOnly)})
		t = n
	}
	return step, out
}

func (m *Module) askReports(r *http.Request) (reportAsk, error) {
	q := r.URL.Query()
	today, _ := time.Parse(time.DateOnly, m.today())
	a := reportAsk{until: today, since: time.Date(today.Year(), today.Month()-11, 1, 0, 0, 0, 0, time.UTC), owner: q.Get("owner"), list: q.Get("list"),
		account: platform.CurrentUser(r).ID, customers: m.may(r, CustomersRead), people: m.may(r, PeopleRead)}
	if !a.customers && !a.people {
		return a, &refusal{403, "Reports need the right to read customers or people"}
	}
	for name, to := range map[string]*time.Time{"since": &a.since, "until": &a.until} {
		if s := q.Get(name); s != "" {
			if err := checkDay(name, s); err != nil {
				return a, err
			}
			*to, _ = time.Parse(time.DateOnly, s)
		}
	}
	if a.until.Before(a.since) || a.until.Sub(a.since) > mostReportDays*24*time.Hour {
		return a, bad("The last day is after the first, by at most five years")
	}
	return a, nil
}

func (m *Module) readReports(_ http.ResponseWriter, r *http.Request) (any, error) {
	a, err := m.askReports(r)
	if err != nil {
		return nil, err
	}
	return m.reports(r.Context(), a)
}

func (m *Module) reports(ctx context.Context, a reportAsk) (Reports, error) {
	out := Reports{Period: Period{a.since.Format(time.DateOnly), a.until.Format(time.DateOnly)}, Reports: []Report{}}
	out.Step, out.Periods = a.periods()
	set, err := settings(ctx, m.DB)
	if err != nil {
		return out, err
	}
	out.Currency = set.Currency
	if a.customers {
		// Companies the saved list and the owner leave; nil is everyone.
		var listed, all []string
		if a.list != "" {
			l, err := lists(ctx, m.DB, a.account, a.list)
			if err != nil {
				return out, err
			}
			if len(l) != 1 {
				return out, &refusal{404, "List not found"}
			}
			v, _ := url.ParseQuery(l[0].Query)
			q, err := companyQuestion(ctx, m.DB, v)
			if err != nil {
				return out, err
			}
			found, err := q.read(ctx, m.DB, 0, 0)
			if err != nil {
				return out, err
			}
			listed = []string{}
			for _, c := range found {
				listed = append(listed, c.ID)
			}
		}
		if all = listed; a.owner != "" {
			rows, err := m.DB.Query(ctx, `SELECT id::text FROM business_companies WHERE tenant_id=$1 AND owner_id::text=$2 AND ($3::text[] IS NULL OR id::text=ANY($3))`, owner(ctx), a.owner, listed)
			if err != nil {
				return out, err
			}
			if all, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
				return out, err
			}
			if all == nil {
				all = []string{}
			}
		}
		sales, err := m.salesReport(ctx, out, a.owner, listed)
		if err != nil {
			return out, err
		}
		customers, err := m.customerReport(ctx, out, all)
		if err != nil {
			return out, err
		}
		out.Reports = append(out.Reports, sales, customers)
		if m.Support != nil {
			n, err := m.Support(ctx, all, out.Periods)
			if err != nil {
				return out, err
			}
			out.Reports = append(out.Reports, supportReport(n))
		}
	}
	if a.people {
		people, err := m.peopleReport(ctx, out)
		if err != nil {
			return out, err
		}
		out.Reports = append(out.Reports, people)
	}
	return out, nil
}

// ends are the first and the last days of the periods, for unnest.
func (r Reports) ends() (since, until []string) {
	for _, p := range r.Periods {
		since, until = append(since, p.Since), append(until, p.Until)
	}
	return
}

const eachPeriod = ` FROM unnest($2::text[]::date[],$3::text[]::date[]) WITH ORDINALITY AS t(since,until,n)`

func (m *Module) series(ctx context.Context, value string, args ...any) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT (`+value+`)::text`+eachPeriod+` ORDER BY n`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// rounded is a number for people: no digits that say nothing.
func rounded(v *float64, digits int) string {
	if v == nil {
		return ""
	}
	p := math.Pow(10, float64(digits))
	return strconv.FormatFloat(math.Round(*v*p)/p, 'f', -1, 64)
}

func share(part, of int) Metric {
	if of == 0 {
		return Metric{}
	}
	return Metric{Value: strconv.Itoa((200*part + of) / (2 * of))}
}

func (m *Module) salesReport(ctx context.Context, r Reports, by string, listed []string) (Report, error) {
	since, until := r.ends()
	const from = ` FROM business_deals d WHERE d.tenant_id=$1 AND ($4='' OR d.owner_id::text=$4) AND ($5::text[] IS NULL OR d.company_id::text=ANY($5))`
	const day = `(d.closed_at AT TIME ZONE 'UTC')::date`
	out := Report{Report: "sales"}
	var err error
	if out.Values, err = m.series(ctx, `SELECT round(COALESCE(sum(CASE d.per WHEN 'month' THEN d.value WHEN 'year' THEN d.value/12 END),0),2)`+from+` AND d.stage='agreed' AND `+day+` BETWEEN t.since AND t.until`, owner(ctx), since, until, by, listed); err != nil {
		return out, err
	}
	var won, closed int
	var days *float64
	var once string
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER(WHERE d.stage='agreed'),count(*),avg(extract(epoch FROM d.closed_at-d.created_at)/86400) FILTER(WHERE d.stage='agreed')::float8,
 round(COALESCE(sum(d.value) FILTER(WHERE d.stage='agreed' AND d.per='once'),0),2)::text`+from+` AND d.stage IN ('agreed','lost') AND `+day+` BETWEEN $2::text::date AND $3::text::date`, owner(ctx), r.Since, r.Until, by, listed).Scan(&won, &closed, &days, &once); err != nil {
		return out, err
	}
	rate := share(won, closed)
	out.Metrics = []Metric{{Metric: "agreed", Value: strconv.Itoa(won), Of: strconv.Itoa(closed)}, {Metric: "won", Value: rate.Value}, {Metric: "days", Value: rounded(days, 0)}, {Metric: "once", Value: once}}
	return out, nil
}

func (m *Module) customerReport(ctx context.Context, r Reports, all []string) (Report, error) {
	since, until := r.ends()
	const joined = `COALESCE(c.since,(c.created_at AT TIME ZONE 'UTC')::date)`
	const left = `(c.archived_at AT TIME ZONE 'UTC')::date`
	const from = ` FROM business_companies c WHERE c.tenant_id=$1 AND c.kind='customer' AND ($4::text[] IS NULL OR c.id::text=ANY($4))`
	out := Report{Report: "customers"}
	var err error
	if out.Values, err = m.series(ctx, `SELECT count(*)`+from+` AND `+joined+`<=t.until AND (c.archived_at IS NULL OR `+left+`>t.until)`, owner(ctx), since, until, all); err != nil {
		return out, err
	}
	var came, went int
	var health *float64
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER(WHERE `+joined+` BETWEEN $2::text::date AND $3::text::date),count(*) FILTER(WHERE `+left+` BETWEEN $2::text::date AND $3::text::date),
 avg((SELECT h.score FROM business_health h WHERE h.company_id=c.id AND h.day BETWEEN $3::text::date-30 AND $3::text::date ORDER BY h.day DESC LIMIT 1)) FILTER(WHERE c.archived_at IS NULL OR `+left+`>$3::text::date)::float8`+from, owner(ctx), r.Since, r.Until, all).Scan(&came, &went, &health); err != nil {
		return out, err
	}
	out.Metrics = []Metric{{Metric: "joined", Value: strconv.Itoa(came)}, {Metric: "left", Value: strconv.Itoa(went)}, {Metric: "health", Value: rounded(health, 0)}}
	return out, nil
}

func supportReport(n SupportNumbers) Report {
	out := Report{Report: "support", Values: []string{}}
	for _, x := range n.Raised {
		out.Values = append(out.Values, strconv.Itoa(x))
	}
	reply, solve, rating := share(n.ReplyMet, n.ReplyMet+n.ReplyMissed), share(n.SolveMet, n.SolveMet+n.SolveMissed), Metric{Metric: "rating"}
	reply.Metric, solve.Metric = "reply", "solve"
	if n.Ratings > 0 {
		rating.Value, rating.Of = rounded(&n.Rating, 1), "5"
	}
	out.Metrics = []Metric{reply, solve, rating}
	return out
}

func (m *Module) peopleReport(ctx context.Context, r Reports) (Report, error) {
	since, until := r.ends()
	const from = ` FROM business_people p WHERE p.tenant_id=$1`
	const began = `COALESCE(p.started_on,(p.created_at AT TIME ZONE 'UTC')::date)`
	out := Report{Report: "people"}
	var err error
	if out.Values, err = m.series(ctx, `SELECT count(*)`+from+` AND `+began+`<=t.until AND (p.left_on IS NULL OR p.left_on>=t.until)`, owner(ctx), since, until); err != nil {
		return out, err
	}
	var came, went int
	var stay *float64
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER(WHERE `+began+` BETWEEN $2::text::date AND $3::text::date),count(*) FILTER(WHERE p.left_on>=$2::text::date AND p.left_on<$3::text::date),
 avg(($3::text::date-p.started_on)/365.25) FILTER(WHERE p.started_on<=$3::text::date AND (p.left_on IS NULL OR p.left_on>=$3::text::date))::float8`+from, owner(ctx), r.Since, r.Until).Scan(&came, &went, &stay); err != nil {
		return out, err
	}
	out.Metrics = []Metric{{Metric: "joined", Value: strconv.Itoa(came)}, {Metric: "left", Value: strconv.Itoa(went)}, {Metric: "stay", Value: rounded(stay, 1)}}
	return out, nil
}

// Titles for files and emails.
var reportTitles = map[string][2]string{
	"sales": {"Sales", "New monthly income from agreed deals"}, "customers": {"Customers", "Customers at the end"},
	"support": {"Support", "Requests raised"}, "people": {"People", "People at the end"},
}

func metricTitle(metric string) string {
	return map[string]string{"agreed": "Deals agreed", "won": "Won, percent", "days": "Days to agree", "once": "One-time sales", "joined": "Joined", "left": "Left", "health": "Average health",
		"reply": "First reply in time, percent", "solve": "Solved in time, percent", "rating": "Rating", "stay": "Average stay, years"}[metric]
}

func (r Reports) csv() []byte {
	rows := [][]string{{"Report", "Measure", "Since", "Until", "Value", "Of", "Currency"}}
	for _, x := range r.Reports {
		money := ""
		if x.Report == "sales" {
			money = r.Currency
		}
		for i, v := range x.Values {
			rows = append(rows, []string{reportTitles[x.Report][0], reportTitles[x.Report][1], r.Periods[i].Since, r.Periods[i].Until, v, "", money})
		}
		for _, t := range x.Metrics {
			unit := ""
			if t.Metric == "once" {
				unit = r.Currency
			}
			rows = append(rows, []string{reportTitles[x.Report][0], metricTitle(t.Metric), r.Since, r.Until, t.Value, t.Of, unit})
		}
	}
	return csvFile(rows)
}

// csvFile writes rows so that a spreadsheet reads them as text and as
// UTF-8, and runs none of them.
func csvFile(rows [][]string) []byte {
	b := bytes.NewBufferString("\ufeff")
	w := csv.NewWriter(b)
	for _, row := range rows {
		for i, s := range row {
			if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) && !numberText.MatchString(s) {
				row[i] = "'" + s
			}
		}
		_ = w.Write(row)
	}
	w.Flush()
	return b.Bytes()
}

func sendFile(w http.ResponseWriter, name, kind string, b []byte) (any, error) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
	return answered{}, nil
}

func (m *Module) csvReports(w http.ResponseWriter, r *http.Request) (any, error) {
	a, err := m.askReports(r)
	if err != nil {
		return nil, err
	}
	out, err := m.reports(r.Context(), a)
	if err != nil {
		return nil, err
	}
	return sendFile(w, "business-reports-"+out.Until+".csv", "text/csv; charset=utf-8", out.csv())
}

// ReportMail is when the caller gets the reports by email.
type ReportMail struct {
	// Active says they come. Saving with false ends it.
	Active bool `json:"active"`
	// Every is week (on Mondays) or month (on the first day).
	Every string `json:"every"`
	// At is a time such as 08:00, in Zone, such as America/Toronto.
	At   string `json:"at"`
	Zone string `json:"zone"`
	// Everyone sends them to everyone who manages customers too.
	Everyone bool `json:"everyone"`
	// NextAt is when they come next, and CanMail says that WeManageIt can
	// send email. Both are only read.
	NextAt  *time.Time `json:"nextAt"`
	CanMail bool       `json:"canMail"`
}

func (m *Module) readReportMail(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if !m.may(r, CustomersRead) && !m.may(r, PeopleRead) {
		return nil, &refusal{403, "Reports need the right to read customers or people"}
	}
	out := ReportMail{Every: "month", At: "08:00", Zone: "UTC", CanMail: m.Mail != nil && m.HasMail != nil && m.HasMail(ctx)}
	err := m.DB.QueryRow(ctx, `SELECT every,at,zone,everyone,next_at FROM business_report_mail WHERE tenant_id=$1 AND account=$2`, owner(ctx), platform.CurrentUser(r).ID).Scan(&out.Every, &out.At, &out.Zone, &out.Everyone, &out.NextAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	out.Active = true
	return out, err
}

var clockText = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// nextMail is the next Monday or first of a month at that time there.
func nextMail(every, at, zone string, after time.Time) (time.Time, error) {
	z, err := time.LoadLocation(zone)
	if err != nil || zone == "Local" {
		return time.Time{}, bad("%s is not a time zone", zone)
	}
	hour, _ := strconv.Atoi(at[:2])
	minute, _ := strconv.Atoi(at[3:])
	t := after.In(z)
	for i := 0; ; i++ {
		d := time.Date(t.Year(), t.Month(), t.Day()+i, hour, minute, 0, 0, z)
		if d.After(after) && (every == "week" && d.Weekday() == time.Monday || every == "month" && d.Day() == 1) {
			return d.UTC(), nil
		}
	}
}

func (m *Module) saveReportMail(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ReportMail](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx, me := r.Context(), platform.CurrentUser(r).ID
	if !m.may(r, CustomersRead) && !m.may(r, PeopleRead) {
		return nil, &refusal{403, "Reports need the right to read customers or people"}
	}
	if in.Active {
		if in.Every != "week" && in.Every != "month" || !clockText.MatchString(in.At) {
			return nil, bad("Choose when the reports come: every is week or month, and at a time such as 08:00")
		}
		if in.Everyone && !m.may(r, CustomersManage) {
			return nil, &refusal{403, "Sending reports to others needs the " + labels[CustomersManage] + " right"}
		}
		if m.Mail == nil || m.HasMail == nil || !m.HasMail(ctx) {
			return nil, conflict("WeManageIt cannot send email yet. An administrator sets that up in Settings")
		}
	}
	if err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if !in.Active {
			tag, err := tx.Exec(ctx, `DELETE FROM business_report_mail WHERE tenant_id=$1 AND account=$2`, owner(ctx), me)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			return audit(ctx, tx, r, "business.report_mail.stop", "Reports", nil, nil)
		}
		next, err := nextMail(in.Every, in.At, in.Zone, m.now())
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_report_mail(tenant_id,account,every,at,zone,everyone,next_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(tenant_id,account) DO UPDATE SET every=excluded.every,at=excluded.at,zone=excluded.zone,everyone=excluded.everyone,next_at=excluded.next_at,updated_at=now()`, owner(ctx), me, in.Every, in.At, in.Zone, in.Everyone, next, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.report_mail.save", "Reports", nil, map[string]any{"every": in.Every, "at": in.At, "zone": in.Zone, "everyone": in.Everyone})
	}); err != nil {
		return nil, err
	}
	return m.readReportMail(w, r)
}

// mailReports sends the reports that are due: each person gets those they
// may read now, and none once they may read nothing.
func (m *Module) mailReports(ctx context.Context) error {
	if m.Mail == nil || m.Can == nil || m.HasMail == nil || !m.HasMail(ctx) {
		return nil
	}
	type due struct {
		ID, Account, Every, At, Zone string
		Everyone                     bool
		NextAt                       time.Time
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,account,every,at,zone,everyone,next_at FROM business_report_mail WHERE tenant_id=$1 AND next_at<=$2`, owner(ctx), m.now())
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil || len(list) == 0 {
		return err
	}
	staff, err := m.staff(ctx)
	if err != nil {
		return err
	}
	may := func(account, read, manage string) bool {
		return m.Can(ctx, account, read) || m.Can(ctx, account, manage)
	}
	sent := map[string]bool{}
	for _, d := range list {
		next, err := nextMail(d.Every, d.At, d.Zone, m.now())
		if err != nil {
			next = m.now().AddDate(0, 1, 0)
		}
		// Taken before it is sent: a stop in between loses one email, and
		// never sends one twice.
		tag, err := m.DB.Exec(ctx, `UPDATE business_report_mail SET next_at=$3 WHERE tenant_id=$1 AND id=$2 AND next_at=$4`, owner(ctx), d.ID, next, d.NextAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		to := slices.DeleteFunc(slices.Clone(staff), func(a Account) bool {
			return a.Email == "" || sent[a.ID] || a.ID != d.Account && !(d.Everyone && m.Can(ctx, d.Account, CustomersManage) && m.Can(ctx, a.ID, CustomersManage))
		})
		today, _ := time.Parse(time.DateOnly, m.today())
		for _, a := range to {
			ask := reportAsk{until: today.AddDate(0, 0, -1), account: a.ID, customers: may(a.ID, CustomersRead, CustomersManage), people: may(a.ID, PeopleRead, PeopleManage)}
			ask.since = time.Date(ask.until.Year(), ask.until.Month()-11, 1, 0, 0, 0, 0, time.UTC)
			if !ask.customers && !ask.people {
				continue
			}
			sent[a.ID] = true
			out, err := m.reports(ctx, ask)
			if err != nil {
				return err
			}
			link := ""
			if m.Base != nil {
				if base := strings.TrimRight(m.Base(ctx), "/"); base != "" {
					link = base + "/#Business%20reports"
				}
			}
			if err = m.Mail(ctx, a.Email, "Business Reports, "+ask.until.Format("January 2006"), out.text(link), "business-reports-"+out.Until+".csv", out.csv()); err != nil {
				slog.WarnContext(ctx, "Business: a report was not sent", "error", err)
			}
		}
	}
	return nil
}

// text is the reports as an email.
func (r Reports) text(link string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s to %s\n", r.Since, r.Until)
	for _, x := range r.Reports {
		fmt.Fprintf(&b, "\n%s\n", strings.ToUpper(reportTitles[x.Report][0]))
		unit := ""
		if x.Report == "sales" {
			unit = " " + r.Currency
		}
		fmt.Fprintf(&b, "%s:\n", reportTitles[x.Report][1])
		for i, v := range x.Values {
			day, _ := time.Parse(time.DateOnly, r.Periods[i].Since)
			fmt.Fprintf(&b, "  %s: %s%s\n", day.Format("Jan 2006"), v, unit)
		}
		for _, t := range x.Metrics {
			if t.Value == "" {
				continue
			}
			fmt.Fprintf(&b, "%s: %s", metricTitle(t.Metric), t.Value)
			if t.Of != "" {
				fmt.Fprintf(&b, " of %s", t.Of)
			}
			if t.Metric == "once" {
				b.WriteString(unit)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\nThe attached file has every number.\n")
	if link != "" {
		b.WriteString("Open the reports: " + link + "\n")
	}
	return b.String()
}
