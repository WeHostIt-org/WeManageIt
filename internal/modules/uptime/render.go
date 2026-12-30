package uptime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"log/slog"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/edition"
)

//go:embed statuspage/base.css statuspage/page.html
var statusFiles embed.FS

var (
	baseCSS      = mustRead("statuspage/base.css")
	pageTemplate = template.Must(template.New("status").Funcs(template.FuncMap{
		"iso":  func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		"when": when,
		// product names the app on public status pages.
		"product": edition.Product,
	}).ParseFS(statusFiles, "statuspage/page.html"))
)

func mustRead(name string) string {
	b, err := statusFiles.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// when formats a time for visitors, in UTC since pages run no script.
func when(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 UTC") }

// Beat bar and day strip geometry.
const (
	beatSlots = 60
	beatW     = 6.0
	beatGap   = 3.0
	daySlots  = 90
	dayW      = 4.0
	dayGap    = 2.0
)

// statusView is everything a status page shows.
type statusView struct {
	Slug        string
	Title       string
	Theme       string
	Description template.HTML
	Footer      template.HTML
	LogoURL     string
	// IconURL is the browser tab's picture.
	IconURL string
	Overall verdict
	Groups  []groupView
	// Open incidents first; Past are resolved within IncidentDays.
	Open         []incidentView
	Past         []incidentView
	IncidentDays int
	Windows      []windowView
	SLOs         []sloView
	// Updated is when the page was made; LastCheck is when its services
	// were last checked, nil before the first (Watched is false when none
	// of them is active). Stale is set once that is too long ago.
	Updated   time.Time
	LastCheck *time.Time
	Watched   bool
	Stale     bool
	PoweredBy bool
	FeedRSS   string
	FeedAtom  string
	Refresh   int
	NoIndex   bool
	// Styles and Analytics are the <style> and <script> elements, whose
	// hashes the policy lists.
	Styles    template.HTML
	Analytics template.HTML
	// Body is the page's own template with its slots expanded, when
	// Custom; otherwise the built-in layout is used.
	Body   template.HTML
	Custom bool
}

type verdict struct {
	// State is operational, partial, major, maintenance, unchecked or
	// empty.
	State string
	Icon  string
	Words string
}

type groupView struct {
	Name     string
	State    string
	Summary  string
	Monitors []monitorView
}

// HasDays reports whether a monitor of the group draws the daily strip,
// which then needs its key.
func (g groupView) HasDays() bool {
	for _, m := range g.Monitors {
		if len(m.Days) > 0 {
			return true
		}
	}
	return false
}

type monitorView struct {
	ID         string
	Name       string
	State      string
	Words      string
	URL        string
	Tags       []tagView
	Beats      []markView
	BeatsWidth string
	BeatsLabel string
	Days       []markView
	DaysWidth  string
	DaysLabel  string
	DaysSpan   int
	Uptime24   string
	Uptime90   string
	// UptimeRange (24h, 7d, 30d, 90d or 1y), its words and value are the
	// uptime the monitor line shows.
	UptimeRange string
	UptimeLabel string
	Uptime      string
	Response    string
	Cert        string
	CertState   string
}

type tagView struct{ Name, Value, Color string }

// markView is one beat or day: its state, title and SVG geometry.
type markView struct {
	State                 string
	Title                 string
	X, W, Mid, Inset, InW string
	Cross                 string
}

type incidentView struct {
	ID, Title, Style, State, StateWords, Affects string
	Started                                      time.Time
	Resolved                                     *time.Time
	Pinned                                       bool
	Updates                                      []updateView
}

// certDays is how many whole days a certificate has left.
func certDays(notAfter, now time.Time) int {
	return int(math.Floor(notAfter.Sub(now).Hours() / 24))
}

type updateView struct {
	State, StateWords string
	At                time.Time
	Body              template.HTML
}

type windowView struct {
	Title       string
	Description template.HTML
	Active      bool
	From, To    *time.Time
}

// Words for states, said the same way everywhere on a page.
var stateWords = map[string]string{
	"up": "Operational", "down": "Down", "pending": "Degraded", "maintenance": "Under maintenance",
	"paused": "Not monitored", "unknown": "Not checked yet",
}

var incidentWords = map[string]string{
	"investigating": "Investigating", "identified": "Identified", "monitoring": "Monitoring", "resolved": "Resolved",
}

func num(f float64) string { return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64) }

// beatMarks draws the latest beats, oldest first, padded with empty slots
// on the left, with generic words for failures.
func beatMarks(beats []Beat) []markView { return beatMarksN(beats, beatSlots, publicWords) }

// publicWords is the message of a beat without check details: a generic
// word for its failure, never the probe's text.
func publicWords(b Beat) string {
	if b.Status == Up || b.Message == "" {
		return ""
	}
	return genericMessage(b.Message, b.Status)
}

// Generic failure words, matched in a probe's message. The first match
// wins.
var genericWords = []struct {
	match *regexp.Regexp
	words string
}{
	{regexp.MustCompile(`^keyword `), "unexpected content"},
	{regexp.MustCompile(`(?i)timed? ?out|deadline exceeded|timeout`), "timed out"},
	{regexp.MustCompile(`(?i)connection refused|actively refused|ECONNREFUSED`), "connection refused"},
	{regexp.MustCompile(`(?i)connection reset|broken pipe|EOF\b`), "connection reset"},
	{regexp.MustCompile(`(?i)certificate|x509|tls alert|handshake`), "certificate error"},
	{regexp.MustCompile(`(?i)no such host|not found.*host|host .* not found|DNS|NXDOMAIN|cannot resolve|lookup`), "name not found"},
	{regexp.MustCompile(`(?i)unreachable|no route to host`), "unreachable"},
}

// statusCode finds an HTTP status in a probe's message ("HTTP 503 Service
// Unavailable", "503 Service Unavailable").
var statusCode = regexp.MustCompile(`^(?:HTTP |upside down: )?([1-5][0-9][0-9])\b`)

// genericMessage turns a probe's message into words that are safe to
// publish: "timed out", "connection refused", "unexpected status 503" and
// the like. Raw driver and probe text can carry internal addresses, user
// names, agent names and response fragments.
func genericMessage(msg string, status int) string {
	if status == Maintenance {
		return "under maintenance"
	}
	if m := statusCode.FindStringSubmatch(msg); m != nil {
		return "unexpected status " + m[1]
	}
	for _, g := range genericWords {
		if g.match.MatchString(msg) {
			return g.words
		}
	}
	if status == Pending {
		return "check failing"
	}
	return "check failed"
}

// beatWords is a page's message function for a monitor's beats: generic
// words, or with check details the probe's own message. A group's list of
// failing members names only monitors on the same page. "Up" beats never
// carry a message.
func beatWords(d *pageData, mon Monitor) func(Beat) string {
	if !d.page.Options.ShowDetails {
		return publicWords
	}
	return func(b Beat) string {
		if b.Status == Up || b.Message == "" {
			return ""
		}
		if mon.Type == "group" {
			return groupWords(d, b)
		}
		return b.Message
	}
}

// groupWords is a group's "Down: a, b" message with the members not on the
// page left out.
func groupWords(d *pageData, b Beat) string {
	for _, prefix := range []string{"Down: ", "Pending: "} {
		list, ok := strings.CutPrefix(b.Message, prefix)
		if !ok {
			continue
		}
		shown := map[string]string{}
		for _, g := range d.page.Groups {
			for _, pm := range g.Monitors {
				if mon, ok := d.monitors[pm.MonitorID]; ok {
					if _, seen := shown[mon.Name]; !seen {
						shown[mon.Name] = shownName(pm, mon)
					}
				}
			}
		}
		var names []string
		for _, n := range strings.Split(list, ", ") {
			if s, ok := shown[n]; ok {
				names = append(names, s)
			}
		}
		word := strings.TrimSuffix(prefix, ": ")
		if len(names) == 0 {
			return word
		}
		return word + ": " + strings.Join(names, ", ")
	}
	return genericMessage(b.Message, b.Status)
}

// beatMarksN draws the latest n beats, with words for their messages.
func beatMarksN(beats []Beat, n int, words func(Beat) string) []markView {
	if len(beats) > n {
		beats = beats[len(beats)-n:]
	}
	out := make([]markView, 0, n)
	empty := n - len(beats)
	for i := 0; i < n; i++ {
		x := float64(i) * (beatW + beatGap)
		mk := markView{X: num(x), W: num(beatW), Mid: num(x + beatW/2), Inset: num(x + 0.5), InW: num(beatW - 1), State: "empty"}
		if i >= empty {
			b := beats[i-empty]
			mk.State = StatusWord(b.Status)
			mk.Title = when(b.At) + ": " + strings.ToLower(stateWords[mk.State])
			if b.LatencyMs != nil {
				mk.Title += fmt.Sprintf(", %d ms", *b.LatencyMs)
			}
			if msg := words(b); msg != "" {
				mk.Title += " — " + clipText(msg, 140)
			}
			mk.Cross = fmt.Sprintf("M%s 7.5L%s 12.5M%s 7.5L%s 12.5", num(x+1), num(x+beatW-1), num(x+beatW-1), num(x+1))
		}
		out = append(out, mk)
	}
	return out
}

func beatsLabel(name string, beats []Beat) string { return beatsLabelN(name, beats, beatSlots) }

func beatsLabelN(name string, beats []Beat, n int) string {
	if len(beats) > n {
		beats = beats[len(beats)-n:]
	}
	if len(beats) == 0 {
		return name + ": no checks yet"
	}
	counts := map[string]int{}
	for _, b := range beats {
		counts[StatusWord(b.Status)]++
	}
	parts := []string{}
	for _, s := range []string{"up", "down", "pending", "maintenance"} {
		if counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	return fmt.Sprintf("%s: last %d checks, %s", name, len(beats), strings.Join(parts, ", "))
}

// dayStat is one day of a monitor's statistics.
type dayStat struct {
	Day                   time.Time
	Up, Down, Maintenance int64
}

// dayMarks draws the last daySlots days, today last.
func dayMarks(days []dayStat, today time.Time) ([]markView, string) {
	return dayMarksN(days, today, daySlots)
}

// dayMarksN draws the last n days.
func dayMarksN(days []dayStat, today time.Time, n int) ([]markView, string) {
	byDay := map[string]dayStat{}
	for _, d := range days {
		byDay[d.Day.UTC().Format("2006-01-02")] = d
	}
	out := make([]markView, 0, n)
	var up, down int64
	for i := 0; i < n; i++ {
		day := today.AddDate(0, 0, i-n+1)
		x := float64(i) * (dayW + dayGap)
		mk := markView{X: num(x), W: num(dayW), Mid: num(x + dayW/2), Inset: num(x + 0.5), InW: num(dayW - 1), State: "empty"}
		d, ok := byDay[day.Format("2006-01-02")]
		label := day.Format("2 Jan 2006")
		switch {
		case !ok || d.Up+d.Down+d.Maintenance == 0:
			mk.Title = label + ": no data"
		case d.Up+d.Down == 0:
			mk.State, mk.Title = "maintenance", label+": maintenance"
		default:
			r := float64(d.Up) / float64(d.Up+d.Down)
			switch {
			case d.Down == 0:
				mk.State = "up"
			case r >= 0.95:
				mk.State = "degraded"
			default:
				mk.State = "down"
			}
			// The state in the key's words, then the exact share.
			mk.Title = fmt.Sprintf("%s: %s, %s uptime", label, mk.State, percent(r))
			up, down = up+d.Up, down+d.Down
		}
		mk.Cross = fmt.Sprintf("M%s 11L%s 17M%s 11L%s 17", num(x+0.75), num(x+dayW-0.75), num(x+dayW-0.75), num(x+0.75))
		out = append(out, mk)
	}
	if up+down == 0 {
		return out, "No data"
	}
	return out, percent(float64(up)/float64(up+down)) + " uptime"
}

// percent writes a share as a percentage with two decimals, never
// rounding a failure up to 100 %.
func percent(r float64) string {
	p := math.Floor(r*10000) / 100
	if r < 1 && p >= 100 {
		p = 99.99
	}
	return strconv.FormatFloat(p, 'f', 2, 64) + " %"
}

func clipText(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// monitorURL is a monitor's address for "show URL": an http or https URL
// without credentials, query string or fragment, which often carry tokens.
func monitorURL(spec json.RawMessage) string {
	var s map[string]any
	if json.Unmarshal(spec, &s) != nil {
		return ""
	}
	raw, _ := s["url"].(string)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return SafeLink(bareURL(u))
}

// bareURL is u without credentials, query string or fragment.
func bareURL(u *url.URL) string {
	c := *u
	c.User, c.RawQuery, c.ForceQuery, c.Fragment, c.RawFragment = nil, "", false, "", ""
	return c.String()
}

// redactURL is a monitor's address for labels and lists: without
// credentials, query string or fragment, or empty when it does not parse.
func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return bareURL(u)
}

var tagColor = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// pageData is what a page shows, read from the database.
type pageData struct {
	page      Page
	monitors  map[string]Monitor
	days      map[string][]dayStat
	incidents []Incident
	windows   []WindowStatus
	slos      []PublicSLO
	now       time.Time
	// staleMinutes is the age in Status settings (freshness.go).
	staleMinutes int
	// look is the branding of a tenant's page (tenants.go).
	look PageLook
	// layout is the page's sanitized template, parsed, when it has one;
	// findings are what sanitizing it and expanding its slots changed.
	// renderPage expands layout in place, so a pageData renders once.
	layout   *layoutNode
	slotPos  []position
	findings []Finding
	// charts holds response times for <wmi-chart>, by monitor and range.
	charts map[string][]chartPoint
	// preview is an editor's rendering: problems are findings, not logs.
	preview bool
	// inline replaces the page's file URLs with data: URLs in a preview,
	// which an opaque frame shows even before the page is published.
	inline *strings.Replacer
}

// loadPageData reads a published page and everything on it, for the JSON
// routes; loadStatusPage reads it for its HTML.
func (m *Module) loadPageData(ctx context.Context, slug string, beats int) (*pageData, error) {
	p, look, err := m.publicPage(ctx, slug)
	if err != nil {
		return nil, err
	}
	d, err := m.pageDataFor(ctx, p, beats, false)
	if d != nil {
		d.look = look
	}
	return d, err
}

// loadStatusPage reads a published page for its HTML, with what its
// template needs.
func (m *Module) loadStatusPage(ctx context.Context, slug string) (*pageData, error) {
	p, look, err := m.publicPage(ctx, slug)
	if err != nil {
		return nil, err
	}
	d, err := m.pageDataFor(ctx, p, beatSlots, true)
	if d != nil {
		d.look = look
	}
	return d, err
}

// pageDataFor reads everything on page p. With layout, the page's template
// is sanitized and parsed, and what its slots need is loaded too.
func (m *Module) pageDataFor(ctx context.Context, p Page, beats int, layout bool) (*pageData, error) {
	var err error
	d := &pageData{page: p, monitors: map[string]Monitor{}, days: map[string][]dayStat{}, now: m.now(), staleMinutes: m.staleMinutes(ctx)}
	span := daySlots
	var needs slotNeeds
	if layout && strings.TrimSpace(p.Template) != "" {
		if err := d.parseLayout(); err != nil {
			slog.WarnContext(ctx, "Uptime: status page template is left out", "page", p.Slug, "error", err)
		} else {
			needs = findNeeds(d.layout)
			beats = max(beats, needs.beats)
			span = max(span, needs.days)
		}
	}
	ids := pageMonitorIDs(p)
	if len(ids) > 0 {
		list, err := m.load(ctx, `WHERE m.id::text=ANY($1)`, ids)
		if err != nil {
			return nil, err
		}
		if beats > 0 {
			m.addRecent(ctx, list, beats)
		}
		for _, mon := range list {
			d.monitors[mon.ID] = mon
		}
		rows, err := m.DB.Query(ctx, `SELECT monitor_id::text,bucket,up,down,maintenance FROM uptime_stats WHERE period='d' AND monitor_id::text=ANY($1) AND bucket>$2 ORDER BY bucket`,
			ids, d.now.AddDate(0, 0, -span-1))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var s dayStat
			if err := rows.Scan(&id, &s.Day, &s.Up, &s.Down, &s.Maintenance); err != nil {
				rows.Close()
				return nil, err
			}
			d.days[id] = append(d.days[id], s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(needs.charts) > 0 {
			if err := m.loadCharts(ctx, d, needs.charts); err != nil {
				return nil, err
			}
		}
	}
	days := p.Options.IncidentDays
	if days <= 0 {
		days = 14
	}
	if d.incidents, err = m.Incidents(ctx, p.ID, d.now.AddDate(0, 0, -days), 50); err != nil {
		return nil, err
	}
	all, err := m.windowStatus(ctx, 7*24*time.Hour)
	if err != nil {
		return nil, err
	}
	for _, w := range all {
		if slices.ContainsFunc(w.MonitorIDs, func(id string) bool { return slices.Contains(ids, id) }) {
			d.windows = append(d.windows, w)
		}
	}
	d.slos = m.pageSLOs(ctx, p)
	return d, nil
}

func pageMonitorIDs(p Page) []string {
	ids := []string{}
	for _, g := range p.Groups {
		for _, pm := range g.Monitors {
			if !slices.Contains(ids, pm.MonitorID) {
				ids = append(ids, pm.MonitorID)
			}
		}
	}
	return ids
}

// overallVerdict sums up the monitors' states.
func overallVerdict(states []string) verdict {
	counts := map[string]int{}
	n := 0
	for _, s := range states {
		if s == "paused" {
			continue
		}
		counts[s]++
		n++
	}
	v := verdict{}
	switch {
	case n == 0:
		v.State, v.Words = "empty", "No services are monitored here yet"
	case counts["down"] > 0 && counts["down"] == n:
		v.State, v.Words = "major", "Major outage"
	case counts["down"] > 0 || counts["pending"] > 0:
		v.State, v.Words = "partial", "Partial outage"
	case counts["maintenance"] > 0:
		v.State, v.Words = "maintenance", "Under maintenance"
	case counts["unknown"] > 0:
		v.State, v.Words = "unchecked", "Some systems not checked yet"
	default:
		v.State, v.Words = "operational", "All systems operational"
	}
	v.Icon = v.State
	return v
}

// viewOpts are what a monitor line shows: how many recent checks, how many
// days in the daily strip (0 for none) and which uptime range.
type viewOpts struct {
	Bars, Days int
	Uptime     string
}

var defaultViewOpts = viewOpts{Bars: beatSlots, Days: daySlots, Uptime: "24h"}

// Uptime ranges in days, and their words.
var (
	rangeDays  = map[string]int{"24h": 1, "7d": 7, "30d": 30, "90d": 90, "1y": 365}
	rangeWords = map[string]string{"24h": "24 h", "7d": "7 days", "30d": "30 days", "90d": "90 days", "1y": "1 year"}
)

// monitorNames are the names the page shows its monitors by.
func monitorNames(d *pageData) map[string]string {
	names := map[string]string{}
	for _, g := range d.page.Groups {
		for _, pm := range g.Monitors {
			if mon, ok := d.monitors[pm.MonitorID]; ok {
				if _, seen := names[mon.ID]; !seen {
					names[mon.ID] = shownName(pm, mon)
				}
			}
		}
	}
	return names
}

func shownName(pm PageMonitor, mon Monitor) string {
	if pm.DisplayName != "" {
		return pm.DisplayName
	}
	return mon.Name
}

func today(d *pageData) time.Time {
	u := d.now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// uptimeOver is a monitor's uptime over the last n days, today included.
func uptimeOver(days []dayStat, today time.Time, n int) string {
	from := today.AddDate(0, 0, -n+1)
	var up, down int64
	for _, d := range days {
		if !d.Day.UTC().Before(from) && !d.Day.UTC().After(today) {
			up, down = up+d.Up, down+d.Down
		}
	}
	if up+down == 0 {
		return "no data"
	}
	return percent(float64(up) / float64(up+down))
}

// buildGroups builds every group of the page and the states of their
// monitors.
func buildGroups(d *pageData, o viewOpts) ([]groupView, []string) {
	var groups []groupView
	var states []string
	for _, g := range d.page.Groups {
		gv := buildGroup(d, g, o)
		for _, mv := range gv.Monitors {
			states = append(states, mv.State)
		}
		groups = append(groups, gv)
	}
	return groups, states
}

func buildGroup(d *pageData, g PageGroup, o viewOpts) groupView {
	gv := groupView{Name: g.Name}
	gstates := []string{}
	for _, pm := range g.Monitors {
		mon, ok := d.monitors[pm.MonitorID]
		if !ok {
			continue
		}
		mv := buildMonitor(d, pm, mon, o)
		gv.Monitors = append(gv.Monitors, mv)
		gstates = append(gstates, mv.State)
	}
	gverdict := overallVerdict(gstates)
	gv.State = gverdict.State
	switch gverdict.State {
	case "operational":
		gv.Summary = "Operational"
	case "empty":
		gv.Summary = ""
	default:
		gv.Summary = gverdict.Words
	}
	return gv
}

// buildMonitor is one monitor's line.
func buildMonitor(d *pageData, pm PageMonitor, mon Monitor, o viewOpts) monitorView {
	p := d.page
	name := shownName(pm, mon)
	mv := monitorView{ID: mon.ID, Name: name, State: mon.State.Status, DaysSpan: o.Days, BeatsLabel: beatsLabelN(name, mon.State.Recent, max(o.Bars, 1)),
		BeatsWidth: num(float64(o.Bars)*(beatW+beatGap) - beatGap), DaysWidth: num(float64(o.Days)*(dayW+dayGap) - dayGap)}
	if _, known := stateWords[mv.State]; !known {
		mv.State = "unknown"
	}
	mv.Words = stateWords[mv.State]
	if pm.ShowURL {
		mv.URL = monitorURL(mon.Spec)
	}
	if p.Options.ShowTags {
		for _, t := range mon.Tags {
			tv := tagView{Name: t.Name, Value: t.Value}
			if tagColor.MatchString(t.Color) {
				tv.Color = t.Color
			}
			mv.Tags = append(mv.Tags, tv)
		}
	}
	day := today(d)
	if o.Bars > 0 {
		mv.Beats = beatMarksN(mon.State.Recent, o.Bars, beatWords(d, mon))
	}
	if o.Days > 0 {
		mv.Days, mv.Uptime90 = dayMarksN(d.days[mon.ID], day, o.Days)
		mv.DaysLabel = fmt.Sprintf("%s: daily uptime over %d days, %s", name, o.Days, strings.ToLower(mv.Uptime90))
	}
	mv.Uptime24 = "no data"
	if mon.State.Uptime24h != nil {
		mv.Uptime24 = percent(*mon.State.Uptime24h)
	}
	mv.UptimeRange, mv.UptimeLabel, mv.Uptime = o.Uptime, rangeWords[o.Uptime], mv.Uptime24
	if o.Uptime != "24h" {
		mv.Uptime = uptimeOver(d.days[mon.ID], day, rangeDays[o.Uptime])
	}
	if mon.State.AvgLatency24h != nil {
		mv.Response = fmt.Sprintf("%.0f ms average", *mon.State.AvgLatency24h)
	} else if mon.State.LatencyMs != nil {
		mv.Response = fmt.Sprintf("%d ms", *mon.State.LatencyMs)
	}
	if p.Options.ShowCertExpiry && mon.State.Cert != nil && !mon.State.Cert.NotAfter.IsZero() {
		left := certDays(mon.State.Cert.NotAfter, d.now)
		mv.Cert, mv.CertState = fmt.Sprintf("%d days left", left), "ok"
		switch {
		case left < 0:
			mv.Cert, mv.CertState = "expired", "bad"
		case left < 7:
			mv.CertState = "bad"
		case left < 14:
			mv.CertState = "warn"
		}
		if left == 1 {
			mv.Cert = "1 day left"
		}
		if !mon.State.Cert.Valid && left >= 0 {
			mv.Cert, mv.CertState = mv.Cert+", not trusted", "bad"
		}
	}
	return mv
}

// buildView turns page data into what the template shows.
func buildView(d *pageData) *statusView {
	p := d.page
	v := &statusView{Slug: p.Slug, Title: p.Title, Theme: p.Theme, Description: Markdown(p.Description), Footer: Markdown(p.Footer),
		Updated: d.now, PoweredBy: p.Options.ShowPoweredBy, IncidentDays: p.Options.IncidentDays, NoIndex: p.Options.NoIndex,
		FeedRSS: "/status/" + p.Slug + "/feed.rss", FeedAtom: "/status/" + p.Slug + "/feed.atom", Refresh: p.Options.RefreshSeconds}
	if v.IncidentDays <= 0 {
		v.IncidentDays = 14
	}
	if d.look.Logo != "" {
		v.LogoURL = "/status/" + p.Slug + "/assets/" + d.look.Logo
	} else if p.Logo != nil {
		v.LogoURL = "/status/" + p.Slug + "/assets/" + *p.Logo
	}
	v.IconURL = v.LogoURL
	if d.look.Icon != "" {
		v.IconURL = "/status/" + p.Slug + "/assets/" + d.look.Icon
	}
	v.LastCheck, v.Watched, v.Stale = pageFreshness(d.monitors, d.staleMinutes, d.now)
	var states []string
	v.Groups, states = buildGroups(d, defaultViewOpts)
	names := monitorNames(d)
	v.Overall = overallVerdict(states)
	for _, in := range d.incidents {
		iv := incidentView{ID: in.ID, Title: in.Title, Style: in.Style, State: in.State, StateWords: incidentWords[in.State], Started: in.StartedAt,
			Resolved: in.ResolvedAt, Pinned: in.Pinned}
		affected := []string{}
		for _, id := range in.MonitorIDs {
			if n, ok := names[id]; ok {
				affected = append(affected, n)
			}
		}
		iv.Affects = strings.Join(affected, ", ")
		for _, u := range in.Updates {
			iv.Updates = append(iv.Updates, updateView{State: u.State, StateWords: incidentWords[u.State], At: u.At, Body: Markdown(u.Body)})
		}
		if in.ResolvedAt == nil {
			v.Open = append(v.Open, iv)
		} else {
			v.Past = append(v.Past, iv)
		}
	}
	// Pinned open incidents first, then the newest.
	slices.SortStableFunc(v.Open, func(a, b incidentView) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return b.Started.Compare(a.Started)
	})
	for _, w := range d.windows {
		v.Windows = append(v.Windows, windowView{Title: w.Title, Description: Markdown(w.Description), Active: w.On, From: w.From, To: w.To})
	}
	v.SLOs = sloViews(d.slos)
	slices.SortStableFunc(v.Windows, func(a, b windowView) int {
		if a.Active != b.Active {
			if a.Active {
				return -1
			}
			return 1
		}
		if a.From != nil && b.From != nil {
			return a.From.Compare(*b.From)
		}
		return 0
	})
	return v
}

// rendered is a page's HTML with the headers it needs.
type rendered struct {
	pageID string
	body   []byte
	header map[string]string
	at     time.Time
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// analyticsSnippet writes a provider's standard snippet from the page's
// site ID and address, with the origins and inline script hashes the
// policy must allow.
func analyticsSnippet(a *Analytics) (snippet string, origins []string, hashes []string) {
	if a == nil || a.Provider == "" || !analyticsID.MatchString(a.ID) {
		return "", nil, nil
	}
	// A script from anywhere but the provider's own host runs only with
	// its integrity hash, so whoever controls that server cannot change
	// what the page runs. Pages saved before the hash was required load no
	// script until it is given.
	sri := ""
	if !officialAnalytics(a) {
		if !sriPattern.MatchString(a.Integrity) {
			return "", nil, nil
		}
		sri = ` integrity="` + html.EscapeString(a.Integrity) + `" crossorigin="anonymous"`
	}
	attr := html.EscapeString
	jsString := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}
	origin := func(raw string) (string, bool) {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return "", false
		}
		return "https://" + u.Host, true
	}
	switch a.Provider {
	case "google":
		inline := "window.dataLayer=window.dataLayer||[];function gtag(){dataLayer.push(arguments);}gtag('js',new Date());gtag('config'," + jsString(a.ID) + ");"
		snippet = `<script async src="https://www.googletagmanager.com/gtag/js?id=` + attr(url.QueryEscape(a.ID)) + `"></script>` + "\n<script>" + inline + "</script>"
		return snippet, []string{"https://www.googletagmanager.com", "https://www.google-analytics.com", "https://*.google-analytics.com", "https://*.analytics.google.com"}, []string{hashOf(inline)}
	case "umami":
		o, ok := origin(a.URL)
		if !ok {
			return "", nil, nil
		}
		return `<script defer src="` + attr(strings.TrimRight(a.URL, "/")+"/script.js") + `" data-website-id="` + attr(a.ID) + `"` + sri + `></script>`, []string{o}, nil
	case "plausible":
		base := a.URL
		if base == "" {
			base = "https://plausible.io"
		}
		o, ok := origin(base)
		if !ok {
			return "", nil, nil
		}
		return `<script defer data-domain="` + attr(a.ID) + `" src="` + attr(strings.TrimRight(base, "/")+"/js/script.js") + `"` + sri + `></script>`, []string{o}, nil
	case "matomo":
		o, ok := origin(a.URL)
		if !ok {
			return "", nil, nil
		}
		check := ""
		if a.Integrity != "" && sri != "" {
			check = "g.integrity=" + jsString(a.Integrity) + ";g.crossOrigin='anonymous';"
		}
		inline := "var _paq=window._paq=window._paq||[];_paq.push(['trackPageView']);_paq.push(['enableLinkTracking']);(function(){var u=" +
			jsString(strings.TrimRight(a.URL, "/")+"/") + ";_paq.push(['setTrackerUrl',u+'matomo.php']);_paq.push(['setSiteId'," + jsString(a.ID) +
			"]);var d=document,g=d.createElement('script'),s=d.getElementsByTagName('script')[0];g.async=true;" + check + "g.src=u+'matomo.js';s.parentNode.insertBefore(g,s);})();"
		return "<script>" + inline + "</script>", []string{o}, []string{hashOf(inline)}
	}
	return "", nil, nil
}

// renderPage renders a page's HTML and the headers that go with it.
func (m *Module) renderPage(d *pageData) (*rendered, error) {
	v := buildView(d)
	p := d.page
	styles := []string{hashOf(baseCSS)}
	tags := "<style>" + baseCSS + "</style>"
	if css := d.look.css(); css != "" {
		tags += "\n<style>" + css + "</style>"
		styles = append(styles, hashOf(css))
	}
	if p.CSS != "" {
		css, problems := cssFindings(p.CSS, cssOptions{external: p.Options.ExternalImages, slug: p.Slug})
		if len(problems) > 0 {
			d.findings = append(d.findings, problems...)
			if !d.preview {
				slog.Warn("Uptime: status page CSS is left out", "page", p.Slug, "problem", problems[0].Message)
			}
		} else if strings.TrimSpace(css) != "" {
			if d.inline != nil {
				css = d.inline.Replace(css)
			}
			tags += "\n<style>" + css + "</style>"
			styles = append(styles, hashOf(css))
		}
	}
	v.Styles = template.HTML(tags)
	snippet, origins, scripts := analyticsSnippet(p.Options.Analytics)
	v.Analytics = template.HTML(snippet)
	if d.layout == nil && strings.TrimSpace(p.Template) != "" {
		if err := d.parseLayout(); err != nil && !d.preview {
			slog.Warn("Uptime: status page template is left out", "page", p.Slug, "error", err)
		}
	}
	if d.layout != nil {
		body, err := expandSlots(d, v)
		if err != nil {
			return nil, err
		}
		v.Body, v.Custom = template.HTML(body), true
	}
	var buf bytes.Buffer
	if err := pageTemplate.ExecuteTemplate(&buf, "document", v); err != nil {
		return nil, err
	}
	header := statusHeaders(p.Options, styles, origins, scripts)
	body := buf.Bytes()
	if d.inline != nil {
		body = previewDocument(d.inline.Replace(string(body)), header["Content-Security-Policy"])
	}
	return &rendered{pageID: p.ID, body: body, header: header, at: d.now}, nil
}

// previewDocument puts the page's policy into a preview, which the editor
// shows as a srcdoc frame without the page's headers. A <meta> policy adds
// to the app's, so the preview is held to the page's rules too. The
// directives a <meta> cannot carry (frame-ancestors, sandbox) are left
// out: the editor's frame is sandboxed with no permissions at all.
func previewDocument(body, csp string) []byte {
	var kept []string
	for _, d := range strings.Split(csp, ";") {
		if d = strings.TrimSpace(d); d != "" && !strings.HasPrefix(d, "frame-ancestors") && !strings.HasPrefix(d, "sandbox") {
			kept = append(kept, d)
		}
	}
	meta := "<head>\n<meta http-equiv=\"Content-Security-Policy\" content=\"" + template.HTMLEscapeString(strings.Join(kept, "; ")) + "\">"
	return []byte(strings.Replace(body, "<head>", meta, 1))
}

// statusHeaders are the headers of a status page on Core's own host.
func statusHeaders(o PageOptions, styles, origins, scripts []string) map[string]string {
	img := "'self' data:"
	if o.ExternalImages {
		img += " https:"
	}
	script, connect := "'none'", "'none'"
	// Links open outside the sandbox only while the page runs no script:
	// an analytics script could otherwise open a window free of it.
	sandbox := "sandbox allow-popups allow-popups-to-escape-sandbox"
	if len(origins) > 0 {
		script = strings.Join(append(slices.Clone(scripts), origins...), " ")
		connect = strings.Join(origins, " ")
		sandbox = "sandbox allow-popups allow-scripts"
	} else if o.RefreshSeconds > 0 {
		// Chromium skips <meta http-equiv="refresh"> in a sandbox without
		// allow-scripts; script-src 'none' still forbids every script.
		sandbox += " allow-scripts"
	}
	ancestors := "'none'"
	if o.Embed {
		ancestors = "*"
	}
	csp := "default-src 'none'; style-src " + strings.Join(styles, " ") + "; img-src " + img + "; font-src 'self' data:; script-src " + script +
		"; connect-src " + connect + "; base-uri 'none'; form-action 'none'; frame-ancestors " + ancestors + "; " + sandbox
	h := map[string]string{
		"Content-Type":            "text/html; charset=utf-8",
		"Content-Security-Policy": csp,
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"Cache-Control":           "public, max-age=10",
	}
	if !o.Embed {
		h["X-Frame-Options"] = "DENY"
	}
	if o.NoIndex {
		h["X-Robots-Tag"] = "noindex"
	}
	return h
}
