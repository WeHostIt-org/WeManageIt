package advertising

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
)

// Column is one of a report. Kind is text, count, money, percent, times,
// seconds or time.
type Column struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

// reportColumns are Ad Studio's 38, with those of the other networks and of
// results from your own systems.
var reportColumns = []Column{
	{"state", "State", "Delivery", "text"}, {"day", "Day", "Delivery", "text"}, {"spend", "Spend", "Delivery", "money"}, {"impressions", "Impressions", "Delivery", "count"},
	{"reach", "Daily Reach", "Delivery", "count"}, {"frequency", "Seen per Person, 7 Days", "Delivery", "times"}, {"cpm", "Cost per 1,000", "Delivery", "money"}, {"readAt", "Last Read", "Delivery", "time"},
	{"results", "Results", "Results", "count"}, {"costPerResult", "Cost per Result", "Results", "money"}, {"resultRate", "Results per Click", "Results", "percent"},
	{"leads", "Leads", "Results", "count"}, {"costPerLead", "Cost per Lead", "Results", "money"}, {"purchases", "Purchases", "Results", "count"}, {"costPerPurchase", "Cost per Purchase", "Results", "money"},
	{"value", "Purchase Value", "Results", "money"}, {"return", "Return on Spend", "Results", "times"}, {"customers", "Customers", "Results", "count"}, {"costPerCustomer", "Cost per Customer", "Results", "money"},
	{"clicks", "Clicks", "Clicks", "count"}, {"clickRate", "Click Rate", "Clicks", "percent"}, {"costPerClick", "Cost per Click", "Clicks", "money"}, {"linkClicks", "Link Clicks", "Clicks", "count"},
	{"outbound", "Outbound Clicks", "Clicks", "count"}, {"outboundRate", "Outbound Click Rate", "Clicks", "percent"}, {"costPerOutbound", "Cost per Outbound Click", "Clicks", "money"}, {"landings", "Landing Page Views", "Clicks", "count"},
	{"plays3", "3-Second Plays", "Video", "count"}, {"hookRate", "Hook Rate", "Video", "percent"}, {"whole", "Whole Plays", "Video", "count"}, {"holdRate", "Hold Rate", "Video", "percent"}, {"costPerWhole", "Cost per Whole Play", "Video", "money"},
	{"p25", "Watched to 25%", "Video", "count"}, {"p50", "Watched to 50%", "Video", "count"}, {"p75", "Watched to 75%", "Video", "count"}, {"p95", "Watched to 95%", "Video", "count"}, {"p100", "Watched to 100%", "Video", "count"},
	{"watch", "Average Watch Time", "Video", "seconds"},
	{"engagement", "Post Engagements", "Engagement", "count"}, {"engagementRate", "Engagement Rate", "Engagement", "percent"}, {"quality", "Quality Rank", "Engagement", "text"},
	{"engagementRank", "Engagement Rank", "Engagement", "text"}, {"conversionRank", "Conversion Rank", "Engagement", "text"},
	{"style", "Style", "Creative", "text"}, {"angle", "Angle", "Creative", "text"}, {"talent", "People", "Creative", "text"}, {"lighting", "Lighting", "Creative", "text"}, {"maker", "Made By", "Creative", "text"},
}

// unknown are the figures a network does not give, so that a report leaves
// them out instead of showing zero.
var unknown = map[string][]string{
	Google: {"reach", "leads", "purchases", "landings", "plays3", "whole", "p25", "p50", "p75", "p95", "p100", "watch", "engagement"},
	TikTok: {"leads", "purchases", "value", "p95"},
}

// View is a report someone saved. Schedule sends it by itself.
type View struct {
	Kept
	Name    string   `json:"name"`
	About   string   `json:"about"`
	Columns []string `json:"columns"`
	// By is ad, set, campaign or day; Days is 7 to 90.
	By   string `json:"by"`
	Days int    `json:"days"`
	Sort string `json:"sort"`
	// Dir is asc or desc.
	Dir   string `json:"dir"`
	State string `json:"state"`
	// Event is what counts as a result: results (the campaign's own),
	// leads or purchases.
	Event   string `json:"event"`
	Network string `json:"network"`
	// Schedule is empty, daily, weekly or monthly.
	Schedule string `json:"schedule"`
	// Ready marks the views that come with the workspace.
	Ready bool `json:"ready"`
}

var readyViews = []View{
	{Kept: Kept{ID: "performance"}, Name: "Performance", About: "What it cost and what came of it", By: "ad", Sort: "spend", Columns: []string{"state", "results", "costPerResult", "spend", "impressions", "cpm", "clicks", "clickRate", "costPerClick"}},
	{Kept: Kept{ID: "clicks"}, Name: "Performance and Clicks", About: "All clicks beside those that left the network", By: "ad", Sort: "spend", Columns: []string{"state", "results", "costPerResult", "spend", "impressions", "cpm", "clicks", "clickRate", "costPerClick", "outbound", "outboundRate", "costPerOutbound"}},
	{Kept: Kept{ID: "video"}, Name: "Video", About: "How long people watch", By: "ad", Sort: "plays3", Columns: []string{"state", "impressions", "plays3", "hookRate", "whole", "holdRate", "costPerWhole", "p25", "p50", "p75", "p95", "p100", "watch", "spend"}},
	{Kept: Kept{ID: "engagement"}, Name: "Engagement", About: "Reactions, and how Meta ranks each ad", By: "ad", Sort: "engagement", Columns: []string{"state", "impressions", "engagement", "engagementRate", "quality", "engagementRank", "conversionRank", "clicks", "spend"}},
	{Kept: Kept{ID: "funnel"}, Name: "Creative Funnel", About: "From the first look to the sale, with what the ad shows", By: "ad", Sort: "spend", Columns: []string{"state", "spend", "impressions", "cpm", "hookRate", "holdRate", "outboundRate", "results", "resultRate", "costPerResult", "return", "quality", "style", "angle"}},
	{Kept: Kept{ID: "daily"}, Name: "Delivery by Day", About: "Each ad on each day of its account", By: "day", Sort: "day", Columns: []string{"day", "state", "impressions", "clicks", "outboundRate", "spend", "cpm", "readAt"}},
}

var reportDays = []int{7, 14, 28, 30, 90}

func (v *View) title() string { return v.Name }

func (v *View) check(_ context.Context, m *Module, r *http.Request) error {
	v.Name, v.About, v.Ready = line(v.Name, 80), line(v.About, 200), false
	v.usual()
	if v.Schedule != "" && !slices.Contains([]string{"daily", "weekly", "monthly"}, v.Schedule) {
		return bad("Send it daily, weekly, monthly or never")
	}
	if v.Schedule != "" && !m.manages(r) {
		return denied("A scheduled report covers every account, so it needs the Manage advertising right")
	}
	return v.valid()
}

func (v *View) usual() {
	v.By, v.Sort, v.Dir, v.State, v.Event = firstOf(v.By, "ad"), firstOf(v.Sort, "spend"), firstOf(v.Dir, "desc"), firstOf(v.State, "all"), firstOf(v.Event, "results")
	if v.Days == 0 {
		v.Days = 7
	}
	seen := []string{}
	for _, c := range v.Columns {
		if !slices.Contains(seen, c) {
			seen = append(seen, c)
		}
	}
	v.Columns = seen
}

func hasColumn(id string) bool {
	return slices.ContainsFunc(reportColumns, func(c Column) bool { return c.ID == id })
}

func (v *View) valid() error {
	switch {
	case len(v.Columns) == 0:
		return bad("Choose at least one column")
	case slices.ContainsFunc(v.Columns, func(c string) bool { return !hasColumn(c) }):
		return bad("There is no such column")
	case v.Sort != "name" && !hasColumn(v.Sort):
		return bad("Sort by the name or a column")
	case !slices.Contains([]string{"ad", "set", "campaign", "day"}, v.By):
		return bad("by is ad, set, campaign or day")
	case v.Dir != "asc" && v.Dir != "desc":
		return bad("dir is asc or desc")
	case v.State != "all" && !slices.Contains(campaignStates, v.State):
		return bad("state is all, %s", strings.Join(campaignStates, ", "))
	case !slices.Contains([]string{"results", "leads", "purchases"}, v.Event):
		return bad("event is results, leads or purchases")
	case v.Network != "" && !slices.Contains(networkOrder, v.Network):
		return bad("network is meta, google or tiktok")
	case !slices.Contains(reportDays, v.Days):
		return bad("days is 7, 14, 28, 30 or 90")
	}
	return nil
}

// Report is a table of ads, ad sets or campaigns.
type Report struct {
	Since   string      `json:"since"`
	Until   string      `json:"until"`
	Columns []Column    `json:"columns"`
	Rows    []ReportRow `json:"rows"`
	Total   int         `json:"total"`
	// Totals is one for each currency.
	Totals []ReportTotal `json:"totals"`
}

// ReportRow is one of a report. A value a network does not give is null.
type ReportRow struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	AccountID string         `json:"accountId"`
	Account   string         `json:"account"`
	Network   string         `json:"network"`
	Currency  string         `json:"currency"`
	Campaign  string         `json:"campaign"`
	AssetID   string         `json:"assetId"`
	WornOut   bool           `json:"wornOut"`
	Values    map[string]any `json:"values"`

	f         Figures
	customers float64
}

// ReportTotal adds up the rows of one currency.
type ReportTotal struct {
	Currency string         `json:"currency"`
	Count    int            `json:"count"`
	Values   map[string]any `json:"values"`
}

const mostRows = 20000

func ratio(a, b float64) any {
	if b <= 0 || a < 0 {
		return nil
	}
	return a / b
}

func cost(spend int64, n float64) any {
	if n <= 0 {
		return nil
	}
	return int64(math.Round(float64(spend) / n))
}

// values works out every column from what was counted.
func (f Figures) values(event, network string, customers float64) map[string]any {
	n := func(v int64) float64 { return float64(v) }
	results := f.Results
	switch event {
	case "leads":
		results = f.Leads
	case "purchases":
		results = f.Purchases
	}
	from := n(f.Outbound)
	if from == 0 {
		from = n(f.Clicks)
	}
	v := map[string]any{"spend": f.Spend, "impressions": f.Impressions, "reach": f.Reach, "cpm": cost(f.Spend, n(f.Impressions)/1000), "results": results, "costPerResult": cost(f.Spend, results), "resultRate": ratio(results, from),
		"leads": f.Leads, "costPerLead": cost(f.Spend, f.Leads), "purchases": f.Purchases, "costPerPurchase": cost(f.Spend, f.Purchases), "value": f.Value, "return": ratio(n(f.Value), n(f.Spend)), "customers": customers, "costPerCustomer": cost(f.Spend, customers),
		"clicks": f.Clicks, "clickRate": ratio(n(f.Clicks), n(f.Impressions)), "costPerClick": cost(f.Spend, n(f.Clicks)), "linkClicks": f.LinkClicks, "outbound": f.Outbound, "outboundRate": ratio(n(f.Outbound), n(f.Impressions)), "costPerOutbound": cost(f.Spend, n(f.Outbound)),
		"landings": f.Landings, "plays3": f.Plays3, "hookRate": ratio(n(f.Plays3), n(f.Impressions)), "whole": f.Thru, "holdRate": ratio(n(f.Thru), n(f.Plays3)), "costPerWhole": cost(f.Spend, n(f.Thru)),
		"p25": f.P25, "p50": f.P50, "p75": f.P75, "p95": f.P95, "p100": f.P100, "watch": ratio(n(f.WatchMS)/1000, n(f.Plays3)), "engagement": f.Engagement, "engagementRate": ratio(n(f.Engagement), n(f.Impressions))}
	if f.Plays3 == 0 {
		v["hookRate"], v["holdRate"], v["watch"] = nil, nil, nil
	}
	follow := map[string][]string{"leads": {"costPerLead"}, "purchases": {"costPerPurchase"}, "value": {"return"}, "plays3": {"hookRate", "holdRate"}, "whole": {"holdRate", "costPerWhole"}, "engagement": {"engagementRate"}}
	for _, k := range unknown[network] {
		v[k] = nil
		for _, x := range follow[k] {
			v[x] = nil
		}
		if k == event {
			v["results"], v["costPerResult"], v["resultRate"] = nil, nil, nil
		}
	}
	return v
}

// question is what a report is asked for.
type question struct {
	View
	since, until time.Time
	accounts     []Account
	term         string
	limit, skip  int
}

func (m *Module) report(ctx context.Context, q question) (Report, error) {
	out := Report{Since: day(q.since), Until: day(q.until), Columns: []Column{}, Rows: []ReportRow{}, Totals: []ReportTotal{}}
	for _, id := range q.Columns {
		out.Columns = append(out.Columns, reportColumns[slices.IndexFunc(reportColumns, func(c Column) bool { return c.ID == id })])
	}
	ids := []string{}
	for _, a := range q.accounts {
		if q.Network == "" || a.Network == q.Network {
			ids = append(ids, a.ID)
		}
	}
	wear, err := m.wearing(ctx, ids)
	if err != nil {
		return out, err
	}
	// One row for each ad, and day when asked. Ad sets and campaigns are
	// added up here, so that their parts always agree with them.
	key, name, state, extra := "x.external_id", "x.name", "x.state", "x.asset_id"
	switch q.By {
	case "set":
		key, name, state, extra = "x.adset", "COALESCE(max(s.name),'')", "COALESCE(max(s.state),'removed')", "''"
	case "campaign":
		key, name, state, extra = "x.campaign", "COALESCE(max(c.name),'')", "COALESCE(max(c.state),'removed')", "''"
	}
	date, group := "''", "x.account_id,x.external_id"
	switch q.By {
	case "day":
		date, group = "n.day::text", group+",n.day"
	case "set", "campaign":
		group = "x.account_id," + key
	}
	details := "''::text,''::text,''::text,''::text,''::text,''::text,''::text,''::text,NULL::double precision"
	if q.By == "ad" || q.By == "day" {
		details = "x.quality,x.engagement_rank,x.conversion_rank,COALESCE(l.details->>'style',''),COALESCE(l.details->>'angle',''),COALESCE(l.details->>'talent',''),COALESCE(l.details->>'lighting',''),COALESCE(l.made_by,''),x.frequency"
		group += ",l.id"
	}
	rows, err := m.DB.Query(ctx, `SELECT x.account_id::text,`+key+`,`+name+`,`+state+`,`+extra+`,COALESCE(max(c.name),''),`+date+`,`+details+`,`+figureSums+`
 FROM advertising_ad_days n JOIN advertising_ads x ON x.account_id=n.account_id AND x.external_id=n.ad
 LEFT JOIN advertising_campaigns c ON c.account_id=x.account_id AND c.external_id=x.campaign LEFT JOIN advertising_sets s ON s.account_id=x.account_id AND s.external_id=x.adset
 LEFT JOIN advertising_assets l ON l.id::text=x.asset_id
 WHERE n.account_id::text=ANY($1) AND n.day BETWEEN $2::date AND $3::date GROUP BY `+group+` LIMIT `+strconv.Itoa(mostRows+1), ids, day(q.since), day(q.until))
	if err != nil {
		return out, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReportRow, error) {
		var x ReportRow
		var state, date string
		text := make([]string, 8)
		var frequency *float64
		to := []any{&x.AccountID, &x.ID, &x.Name, &state, &x.AssetID, &x.Campaign, &date}
		for i := range text {
			to = append(to, &text[i])
		}
		if err := row.Scan(append(append(to, &frequency), x.f.into()...)...); err != nil {
			return x, err
		}
		x.Name = firstOf(x.Name, x.ID, "Unknown")
		x.Values = map[string]any{"state": state, "day": date}
		if frequency != nil && *frequency > 0 {
			x.Values["frequency"] = *frequency
		}
		for i, k := range []string{"quality", "engagementRank", "conversionRank", "style", "angle", "talent", "lighting", "maker"} {
			if t := strings.ToLower(strings.ReplaceAll(text[i], "_", " ")); t != "" && t != "unknown" {
				if k == "maker" || k == "style" || k == "angle" || k == "lighting" {
					t = text[i]
				}
				x.Values[k] = t
			}
		}
		return x, nil
	})
	if err != nil {
		return out, err
	}
	if len(list) > mostRows {
		return out, bad("This is more than %d rows. Choose an account or fewer days", mostRows)
	}
	bought, err := m.customers(ctx, ids, q)
	if err != nil {
		return out, err
	}
	type sum struct {
		f         Figures
		customers float64
		n         int
		networks  map[string]bool
	}
	sums := map[string]*sum{}
	order := []string{}
	for _, x := range list {
		a := q.accounts[slices.IndexFunc(q.accounts, func(a Account) bool { return a.ID == x.AccountID })]
		x.Account, x.Network, x.Currency = a.Name, a.Network, a.Currency
		if q.State != "all" && x.Values["state"] != q.State {
			continue
		}
		if q.term != "" && !strings.Contains(strings.ToLower(strings.Join([]string{x.Name, x.ID, x.Account, x.Campaign, fmt.Sprint(x.Values["maker"]), fmt.Sprint(x.Values["style"]), fmt.Sprint(x.Values["angle"])}, "\n")), q.term) {
			continue
		}
		date, _ := x.Values["day"].(string)
		x.customers = bought[x.AccountID+"|"+x.ID+"|"+date]
		for k, v := range x.f.values(q.Event, x.Network, x.customers) {
			x.Values[k] = v
		}
		if a.ReadAt != nil {
			x.Values["readAt"] = a.ReadAt
		}
		x.WornOut = (q.By == "ad" || q.By == "day") && slices.ContainsFunc(wear, func(w Worn) bool { return w.AccountID == x.AccountID && w.ID == x.ID })
		s := sums[x.Currency]
		if s == nil {
			s = &sum{networks: map[string]bool{}}
			sums[x.Currency] = s
			order = append(order, x.Currency)
		}
		s.f.add(x.f)
		s.customers += x.customers
		s.n++
		s.networks[x.Network] = true
		out.Rows = append(out.Rows, x)
	}
	out.Total = len(out.Rows)
	slices.SortStableFunc(out.Rows, func(a, b ReportRow) int {
		c := 0
		if q.Sort == "name" {
			c = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		} else {
			c = compare(a.Values[q.Sort], b.Values[q.Sort], q.Dir == "desc")
			if c == 0 {
				return strings.Compare(a.Name+a.ID, b.Name+b.ID)
			}
			return c
		}
		if q.Dir == "desc" {
			c = -c
		}
		return c
	})
	slices.Sort(order)
	for _, c := range order {
		s := sums[c]
		network := ""
		if len(s.networks) == 1 {
			for n := range s.networks {
				network = n
			}
		}
		out.Totals = append(out.Totals, ReportTotal{Currency: c, Count: s.n, Values: s.f.values(q.Event, network, s.customers)})
	}
	out.Rows = out.Rows[min(q.skip, len(out.Rows)):]
	if q.limit > 0 && len(out.Rows) > q.limit {
		out.Rows = out.Rows[:q.limit]
	}
	return out, nil
}

// compare orders values with the unknown last, whichever way.
func compare(a, b any, down bool) int {
	if a == nil || b == nil {
		switch {
		case a == nil && b == nil:
			return 0
		case a == nil:
			return 1
		}
		return -1
	}
	c := 0
	x, xok := asNumber(a)
	y, yok := asNumber(b)
	if xok && yok {
		switch {
		case x < y:
			c = -1
		case x > y:
			c = 1
		}
	} else {
		c = strings.Compare(strings.ToLower(fmt.Sprint(a)), strings.ToLower(fmt.Sprint(b)))
	}
	if down {
		return -c
	}
	return c
}

func asNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// asked reads a report's question from its address.
func (m *Module) asked(r *http.Request) (question, error) {
	p := r.URL.Query()
	var q question
	var err error
	q.View = readyViews[0]
	q.Days = 0
	if id := p.Get("view"); id != "" {
		if i := slices.IndexFunc(readyViews, func(v View) bool { return v.ID == id }); i >= 0 {
			q.View = readyViews[i]
		} else if q.View, err = oneKept[View](r.Context(), m, "view", id); err != nil {
			return q, err
		}
	}
	for k, to := range map[string]*string{"by": &q.By, "sort": &q.Sort, "dir": &q.Dir, "state": &q.State, "event": &q.Event, "network": &q.Network} {
		if p.Has(k) {
			*to = p.Get(k)
		}
	}
	if c := p.Get("columns"); c != "" {
		q.Columns = strings.Split(c, ",")
	}
	if p.Get("days") != "" {
		if q.Days, err = numberOf(r, "days", 7, 1, 90); err != nil {
			return q, err
		}
	}
	q.usual()
	if err = q.valid(); err != nil {
		return q, err
	}
	q.until = m.now().UTC().Truncate(24 * time.Hour)
	q.since = q.until.AddDate(0, 0, 1-q.Days)
	if from, to := p.Get("from"), p.Get("to"); from != "" || to != "" {
		a, err1 := time.Parse(time.DateOnly, from)
		b, err2 := time.Parse(time.DateOnly, to)
		if err1 != nil || err2 != nil || b.Before(a) || b.Sub(a) > 366*24*time.Hour {
			return q, bad("Give the first and last day, at most a year apart")
		}
		q.since, q.until = a, b
	}
	q.term = strings.ToLower(line(p.Get("q"), 200))
	if q.accounts, err = m.readable(r); err != nil {
		return q, err
	}
	if id := p.Get("account"); id != "" {
		q.accounts = slices.DeleteFunc(q.accounts, func(a Account) bool { return a.ID != id })
	}
	if q.limit, err = numberOf(r, "limit", 100, 1, 1000); err == nil {
		q.skip, err = numberOf(r, "offset", 0, 0, mostRows)
	}
	return q, err
}

func (m *Module) readReport(_ http.ResponseWriter, r *http.Request) (any, error) {
	q, err := m.asked(r)
	if err != nil {
		return nil, err
	}
	return m.report(r.Context(), q)
}

func (m *Module) exportReport(w http.ResponseWriter, r *http.Request) (any, error) {
	q, err := m.asked(r)
	if err != nil {
		return nil, err
	}
	q.limit, q.skip = 0, 0
	out, err := m.report(r.Context(), q)
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="advertising-`+q.By+"-"+out.Since+"-"+out.Until+`.csv"`)
	c := csv.NewWriter(w)
	head := []string{"ID", "Name", "Ad Account", "Network", "Currency", "Campaign"}
	for _, x := range out.Columns {
		head = append(head, x.Name)
	}
	_ = c.Write(head)
	for _, x := range out.Rows {
		row := []string{x.ID, safeCell(x.Name), safeCell(x.Account), networkLabels[x.Network], x.Currency, safeCell(x.Campaign)}
		for _, k := range out.Columns {
			row = append(row, cell(x.Values[k.ID], k.Kind))
		}
		_ = c.Write(row)
	}
	c.Flush()
	return raw{}, c.Error()
}

// safeCell keeps a spreadsheet from running a name as a formula.
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func cell(v any, kind string) string {
	switch n := v.(type) {
	case nil:
		return ""
	case int64:
		if kind == "money" {
			return strconv.FormatFloat(float64(n)/1e6, 'f', 2, 64)
		}
		return strconv.FormatInt(n, 10)
	case float64:
		if kind == "percent" {
			return strconv.FormatFloat(n*100, 'f', 2, 64)
		}
		return strconv.FormatFloat(math.Round(n*100)/100, 'f', -1, 64)
	case *time.Time:
		return n.UTC().Format(time.RFC3339)
	case string:
		return safeCell(n)
	}
	return fmt.Sprint(v)
}

// ViewList is every view and column there is.
type ViewList struct {
	Views   []View   `json:"views"`
	Columns []Column `json:"columns"`
	// Schedule says that the person may send a view by itself.
	Schedule bool `json:"schedule"`
}

func (m *Module) listViews(_ http.ResponseWriter, r *http.Request) (any, error) {
	mine, err := readKept[View](r.Context(), m, "view", "")
	if err != nil {
		return nil, err
	}
	out := ViewList{Columns: reportColumns, Schedule: m.manages(r)}
	for _, v := range readyViews {
		v.Ready = true
		v.usual()
		out.Views = append(out.Views, v)
	}
	out.Views = append(out.Views, mine...)
	return out, nil
}

// sendReports sends every scheduled view once its period is over: each day,
// on Mondays, or on the first of the month, from 8:00 UTC.
func (m *Module) sendReports(ctx context.Context) error {
	if m.Notify == nil {
		return nil
	}
	views, err := readKept[View](ctx, m, "view", "")
	if err != nil {
		return err
	}
	now := m.now().UTC()
	today := now.Truncate(24 * time.Hour)
	for _, v := range views {
		if v.Schedule == "" || now.Hour() < 8 {
			continue
		}
		until := today.AddDate(0, 0, -1)
		since := until
		switch v.Schedule {
		case "weekly":
			until = today.AddDate(0, 0, -((int(today.Weekday())+6)%7)-1)
			since = until.AddDate(0, 0, -6)
		case "monthly":
			until = today.AddDate(0, 0, -today.Day())
			since = until.AddDate(0, 0, 1-until.Day())
		}
		if v.UpdatedAt.After(until.AddDate(0, 0, 1).Add(8 * time.Hour)) {
			// Made after this period: the next one is its first.
			continue
		}
		new, err := m.once(ctx, "report-"+v.ID+"-"+day(until))
		if err != nil {
			return err
		}
		if !new {
			continue
		}
		q := question{View: v, since: since, until: until, limit: 10}
		if q.accounts, err = m.accountsWhere(ctx, `WHERE a.used AND a.tenant_id=$1`, owner(ctx)); err != nil {
			return err
		}
		out, err := m.report(ctx, q)
		if err != nil {
			return err
		}
		if err = m.Notify(ctx, alerts.Event{Key: "advertising-report-" + v.ID + "-" + day(until), Type: alerts.AdvertisingReport, Level: "info", Title: "Advertising Report: " + v.Name, Message: out.text(v)}); err != nil {
			return err
		}
	}
	return nil
}

// text is a report for a message: its totals and its first rows.
func (r Report) text(v View) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s to %s\n", r.Since, r.Until)
	if len(r.Rows) == 0 {
		b.WriteString("\nNothing ran in this time.")
		return b.String()
	}
	show := func(values map[string]any, currency string) string {
		l := []string{}
		for _, c := range r.Columns {
			x := values[c.ID]
			if x == nil || x == "" || c.Kind == "time" {
				continue
			}
			s := cell(x, c.Kind)
			switch c.Kind {
			case "money":
				n, _ := x.(int64)
				s = inMoney(n, currency)
			case "percent":
				s += "%"
			case "seconds":
				s += " s"
			}
			if l = append(l, c.Name+": "+s); len(l) == 6 {
				break
			}
		}
		return strings.Join(l, ", ")
	}
	for _, t := range r.Totals {
		fmt.Fprintf(&b, "\nTotal in %s, %d rows. %s", firstOf(t.Currency, "no currency"), t.Count, show(t.Values, t.Currency))
	}
	b.WriteString("\n")
	for _, x := range r.Rows {
		fmt.Fprintf(&b, "\n%s: %s", clip(x.Name, 80), show(x.Values, x.Currency))
	}
	if r.Total > len(r.Rows) {
		fmt.Fprintf(&b, "\n\nand %d more", r.Total-len(r.Rows))
	}
	return b.String()
}

// Worn is a running ad that people have seen too often, or click less.
type Worn struct {
	AccountID string   `json:"accountId"`
	Account   string   `json:"account"`
	Network   string   `json:"network"`
	Currency  string   `json:"currency"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	AssetID   string   `json:"assetId"`
	Frequency *float64 `json:"frequency"`
	// Rate is the click rate of the last 7 days, and Before of the 14
	// before them.
	Rate   float64 `json:"rate"`
	Before float64 `json:"before"`
	Spend  int64   `json:"spend"`
	Why    string  `json:"why"`
}

func (m *Module) wearing(ctx context.Context, accounts []string) ([]Worn, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	today := day(m.now().UTC())
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.name,a.network,a.currency,x.external_id,x.name,x.asset_id,x.frequency,n.spend,n.now_clicks,n.now_seen,n.was_clicks,n.was_seen
 FROM advertising_ads x JOIN advertising_accounts a ON a.id=x.account_id JOIN LATERAL(SELECT COALESCE(sum(spend) FILTER(WHERE day>$2::date-7),0)::bigint spend,
  COALESCE(sum(clicks) FILTER(WHERE day>$2::date-7),0)::float8 now_clicks,COALESCE(sum(impressions) FILTER(WHERE day>$2::date-7),0)::float8 now_seen,
  COALESCE(sum(clicks) FILTER(WHERE day<=$2::date-7),0)::float8 was_clicks,COALESCE(sum(impressions) FILTER(WHERE day<=$2::date-7),0)::float8 was_seen
  FROM advertising_ad_days d WHERE d.account_id=x.account_id AND d.ad=x.external_id AND d.day>$2::date-21 AND d.day<=$2::date) n ON true
 WHERE a.id::text=ANY($1) AND x.state='running' AND n.spend>0 ORDER BY n.spend DESC`, accounts, today)
	list, err := collect(rows, err, func(r pgx.CollectableRow, x *Worn) error {
		var nowClicks, nowSeen, wasClicks, wasSeen float64
		if err := r.Scan(&x.AccountID, &x.Account, &x.Network, &x.Currency, &x.ID, &x.Name, &x.AssetID, &x.Frequency, &x.Spend, &nowClicks, &nowSeen, &wasClicks, &wasSeen); err != nil {
			return err
		}
		if nowSeen > 0 {
			x.Rate = nowClicks / nowSeen
		}
		if wasSeen > 0 {
			x.Before = wasClicks / wasSeen
		}
		if x.Frequency != nil && *x.Frequency >= float64(s.Wear.Frequency) {
			x.Why = fmt.Sprintf("Each person saw it %.1f times in 7 days", *x.Frequency)
		} else if nowSeen >= 2000 && wasSeen >= 2000 && x.Rate < x.Before*(1-float64(s.Wear.Drop)/100) {
			x.Why = fmt.Sprintf("The click rate fell from %.2f%% to %.2f%%", x.Before*100, x.Rate*100)
		}
		return nil
	})
	return slices.DeleteFunc(list, func(x Worn) bool { return x.Why == "" }), err
}

func (m *Module) listWorn(_ http.ResponseWriter, r *http.Request) (any, error) {
	mine, err := m.readable(r)
	if err != nil {
		return nil, err
	}
	return m.wearing(r.Context(), idsOf(mine))
}

// watchWear tells once a fortnight that an ad is wearing out.
func (m *Module) watchWear(ctx context.Context) error {
	accounts, err := m.accountsWhere(ctx, `WHERE a.used AND a.tenant_id=$1`, owner(ctx))
	if err != nil {
		return err
	}
	list, err := m.wearing(ctx, idsOf(accounts))
	if err != nil {
		return err
	}
	for _, x := range list {
		new, err := m.once(ctx, fmt.Sprintf("worn-%s-%s-%d", x.AccountID, x.ID, m.now().Unix()/(14*86400)))
		if err != nil {
			return err
		}
		if new {
			m.tell(ctx, "advertising-worn-"+x.AccountID+"-"+x.ID, "info", x.Name+" Is Wearing Out", x.Why+". Make new versions of it under Insights.", map[string]string{"Account": x.Account})
		}
	}
	return nil
}
