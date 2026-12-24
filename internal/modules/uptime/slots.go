package uptime

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Slots are the wmi-* elements of a page's template. After the template is
// sanitized, each is replaced by the output of one of Core's own templates
// in statuspage/page.html, with the page's data escaped by html/template.
// That output is trusted and inserted as a raw node: it is never parsed as
// the author's HTML. An unknown slot, or a slot with a bad attribute,
// becomes a Finding and renders nothing.

// layoutNode is a parsed template (render.go names it without importing
// x/net/html, whose name clashes with the standard html package there).
type layoutNode = html.Node

// SlotAttribute is one attribute a slot takes, for the editor's reference.
type SlotAttribute struct {
	Name string `json:"name"`
	// Values says in words which values are allowed.
	Values      string `json:"values"`
	Description string `json:"description"`
	valid       func(string) bool
}

// SlotReference describes a slot for the editor.
type SlotReference struct {
	Name        string          `json:"name"`
	Attributes  []SlotAttribute `json:"attributes"`
	Description string          `json:"description"`
	Example     string          `json:"example"`
	// required lists attributes of which one must be given.
	required []string
}

func oneOf(values ...string) func(string) bool {
	return func(v string) bool {
		for _, x := range values {
			if v == x {
				return true
			}
		}
		return false
	}
}

func intIn(lo, hi int) func(string) bool {
	return func(v string) bool {
		n, err := strconv.Atoi(v)
		return err == nil && n >= lo && n <= hi && strconv.Itoa(n) == v
	}
}

func nonEmpty(v string) bool { return strings.TrimSpace(v) != "" && len(v) <= 200 }

var (
	attrBars = SlotAttribute{Name: "bars", Values: "0–100 (default 60)", Description: "How many recent checks the bar of each monitor shows; 0 hides the bar.",
		valid: intIn(0, 100)}
	attrDays = SlotAttribute{Name: "days", Values: "0–90 (default 90)", Description: "How many days the daily uptime strip of each monitor covers; 0 hides the strip.",
		valid: intIn(0, 90)}
	attrUptime = SlotAttribute{Name: "uptime", Values: "24h, 7d, 30d, 90d or 1y (default 24h)", Description: "The uptime range each monitor line shows.",
		valid: oneOf("24h", "7d", "30d", "90d", "1y")}
	attrMonitor = SlotAttribute{Name: "monitor", Values: "a monitor's ID, or the name the page shows it by",
		Description: "Which monitor; only monitors on this page.", valid: nonEmpty}
)

// slotTable is every slot: what it takes and what it shows. The editor's
// Reference is made from it.
var slotTable = []SlotReference{
	{Name: "wmi-overall", Description: "The page's overall state in words (All systems operational, Partial outage, Major outage, Under maintenance) with its icon, the time of the last check and the time the page was made. Classes: .st-overall[data-state] .st-overall-words .st-checked .st-updated.",
		Example: `<wmi-overall></wmi-overall>`},
	{Name: "wmi-groups", Attributes: []SlotAttribute{attrBars, attrDays, attrUptime},
		Description: "Every group of monitors, in the page's order, each monitor with its state, recent checks, daily strip, uptime, response time and, as the page's options allow, tags and certificate expiry. Classes: .st-group .st-monitors .st-monitor[data-state] and the rest of .st-monitor's parts.",
		Example:     `<wmi-groups bars="60" days="90" uptime="24h"></wmi-groups>`},
	{Name: "wmi-group", Attributes: []SlotAttribute{{Name: "name", Values: "a group's name on this page", Description: "Which group.", valid: nonEmpty}, attrBars, attrDays, attrUptime},
		Description: "One group, by its name, laid out as in <wmi-groups>.", Example: `<wmi-group name="Websites" bars="30"></wmi-group>`, required: []string{"name"}},
	{Name: "wmi-monitor", Attributes: []SlotAttribute{{Name: "id", Values: "a monitor's ID", Description: "Which monitor, by ID; only monitors on this page.", valid: nonEmpty},
		{Name: "name", Values: "the name the page shows a monitor by", Description: "Which monitor, by name.", valid: nonEmpty}, attrBars, attrDays, attrUptime},
		Description: "One monitor's line, as in a group, inside ul.st-monitors.st-monitors-single.", Example: `<wmi-monitor name="API" days="30" uptime="30d"></wmi-monitor>`,
		required: []string{"id", "name"}},
	{Name: "wmi-uptime", Attributes: []SlotAttribute{attrMonitor, {Name: "range", Values: "24h, 7d, 30d, 90d or 1y (default 24h)", Description: "Over which period.",
		valid: oneOf("24h", "7d", "30d", "90d", "1y")}},
		Description: "One monitor's uptime as a percentage, in span.st-uptime[data-range].", Example: `<wmi-uptime monitor="API" range="30d"></wmi-uptime>`, required: []string{"monitor"}},
	{Name: "wmi-status", Attributes: []SlotAttribute{attrMonitor},
		Description: "One monitor's state in words with its icon, in span.st-state[data-state].", Example: `<wmi-status monitor="API"></wmi-status>`, required: []string{"monitor"}},
	{Name: "wmi-response", Attributes: []SlotAttribute{attrMonitor},
		Description: "One monitor's average response time over 24 hours, in span.st-response.", Example: `<wmi-response monitor="API"></wmi-response>`, required: []string{"monitor"}},
	{Name: "wmi-chart", Attributes: []SlotAttribute{attrMonitor, {Name: "range", Values: "24h, 7d, 30d or 90d (default 24h)", Description: "Over which period: hourly points for 24h and 7d, daily for 30d and 90d.",
		valid: oneOf("24h", "7d", "30d", "90d")}},
		Description: "One monitor's response time as an inline SVG line chart drawn by Core (no script), in figure.st-chart with .st-chart-line and .st-chart-caption. Up to 20 per page.",
		Example:     `<wmi-chart monitor="API" range="7d"></wmi-chart>`, required: []string{"monitor"}},
	{Name: "wmi-incidents", Attributes: []SlotAttribute{{Name: "limit", Values: "1–50 (default all)", Description: "At most this many incidents.", valid: intIn(1, 50)},
		{Name: "state", Values: "open, resolved or all (default open)", Description: "Open incidents, those resolved within the page's incident days (in a details element), or both.",
			valid: oneOf("open", "resolved", "all")}},
		Description: "Incidents with their updates, newest first, pinned open ones on top. Classes: .st-incidents .st-incident[data-style][data-state] .st-timeline .st-update.",
		Example:     `<wmi-incidents limit="5" state="all"></wmi-incidents>`},
	{Name: "wmi-slos", Description: "The service levels chosen in the page's settings: each one's target, what was achieved and whether it is met. Classes: .st-slos .st-slo[data-state=met|missed|unknown] .st-slo-name .st-slo-result .st-slo-target.",
		Example: `<wmi-slos></wmi-slos>`},
	{Name: "wmi-maintenance", Description: "Maintenance windows of the page's monitors that are on now or start within 7 days. Classes: .st-maintenance .st-window[data-state=active|upcoming].",
		Example: `<wmi-maintenance></wmi-maintenance>`},
	{Name: "wmi-text", Attributes: []SlotAttribute{{Name: "field", Values: "title, description or footer", Description: "Which text: the title as plain text; the description and footer as Markdown in .st-description and .st-footer-text.",
		valid: oneOf("title", "description", "footer")}},
		Description: "One of the page's texts, escaped.", Example: `<h1><wmi-text field="title"></wmi-text></h1>`, required: []string{"field"}},
	{Name: "wmi-logo", Description: "The page's logo, img.st-logo, when it has one.", Example: `<wmi-logo></wmi-logo>`},
	{Name: "wmi-updated", Description: "When the services were last checked, p.st-checked, and when the page was made, p.st-updated.", Example: `<wmi-updated></wmi-updated>`},
	{Name: "wmi-powered-by", Description: "\"Powered by WeManageIt\", p.st-powered, when the page's option is on.", Example: `<wmi-powered-by></wmi-powered-by>`},
	{Name: "wmi-feed-links", Description: "Links to the page's RSS and Atom incident feeds, p.st-feeds.", Example: `<wmi-feed-links></wmi-feed-links>`},
}

func slotSpec(name string) *SlotReference {
	for i := range slotTable {
		if slotTable[i].Name == name {
			return &slotTable[i]
		}
	}
	return nil
}

func (s *SlotReference) attribute(name string) *SlotAttribute {
	for i := range s.Attributes {
		if s.Attributes[i].Name == name {
			return &s.Attributes[i]
		}
	}
	return nil
}

func isSlot(n *html.Node) bool {
	return n.Type == html.ElementNode && n.Namespace == "" && slotElement.MatchString(n.Data)
}

func attrMap(n *html.Node) map[string]string {
	out := map[string]string{}
	for _, a := range n.Attr {
		if a.Namespace == "" {
			if _, dup := out[a.Key]; !dup {
				out[a.Key] = a.Val
			}
		}
	}
	return out
}

// parseLayout sanitizes the page's template and parses the result.
func (d *pageData) parseLayout() error {
	s, err := sanitizeTemplateFull(d.page.Template, tmplOptions{external: d.page.Options.ExternalImages, slug: d.page.Slug})
	if err != nil {
		return err
	}
	d.findings = append(d.findings, s.findings...)
	if strings.TrimSpace(s.html) == "" {
		// Nothing left: the built-in layout.
		return nil
	}
	root, err := parseBody(s.html)
	if err != nil {
		return err
	}
	d.layout, d.slotPos = root, s.slots
	return nil
}

// slotNeeds is what a template's slots need loaded beyond the default.
type slotNeeds struct {
	beats, days int
	charts      []chartReq
}

type chartReq struct{ monitor, rng string }

// maxCharts is how many <wmi-chart> a page draws.
const maxCharts = 20

func walkSlots(n *html.Node, f func(*html.Node)) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isSlot(c) {
			f(c)
		}
		if c.Type == html.ElementNode {
			walkSlots(c, f)
		}
	}
}

func findNeeds(root *html.Node) slotNeeds {
	var n slotNeeds
	walkSlots(root, func(c *html.Node) {
		a := attrMap(c)
		if v, err := strconv.Atoi(a["bars"]); err == nil && v <= 100 {
			n.beats = max(n.beats, v)
		}
		if a["uptime"] == "1y" || a["range"] == "1y" {
			n.days = max(n.days, 365)
		}
		if c.Data == "wmi-chart" && a["monitor"] != "" && len(n.charts) < maxCharts {
			rng := a["range"]
			if rng == "" {
				rng = "24h"
			}
			n.charts = append(n.charts, chartReq{a["monitor"], rng})
		}
	})
	return n
}

// resolveMonitor finds a monitor on the page by ID or shown name.
func resolveMonitor(d *pageData, ref string) (PageMonitor, Monitor, bool) {
	ref = strings.TrimSpace(ref)
	byID := uuidPattern.MatchString(strings.ToLower(ref))
	for _, g := range d.page.Groups {
		for _, pm := range g.Monitors {
			mon, ok := d.monitors[pm.MonitorID]
			if !ok {
				continue
			}
			if byID && strings.EqualFold(pm.MonitorID, ref) || !byID && strings.EqualFold(strings.TrimSpace(shownName(pm, mon)), ref) {
				return pm, mon, true
			}
		}
	}
	return PageMonitor{}, Monitor{}, false
}

// chartPoint is one bucket's average response time.
type chartPoint struct {
	At  time.Time
	Avg float64
	OK  bool
}

// chartSpan is a chart range's bucket period, size and count.
func chartSpan(rng string) (period string, step time.Duration, n int) {
	switch rng {
	case "7d":
		return "h", time.Hour, 168
	case "30d":
		return "d", 24 * time.Hour, 30
	case "90d":
		return "d", 24 * time.Hour, 90
	}
	return "h", time.Hour, 24
}

func chartKey(id, rng string) string { return id + "|" + rng }

// loadCharts reads the response times the page's charts draw.
func (m *Module) loadCharts(ctx context.Context, d *pageData, reqs []chartReq) error {
	d.charts = map[string][]chartPoint{}
	for _, req := range reqs {
		_, mon, ok := resolveMonitor(d, req.monitor)
		if !ok {
			continue
		}
		key := chartKey(mon.ID, req.rng)
		if _, done := d.charts[key]; done {
			continue
		}
		period, step, n := chartSpan(req.rng)
		last := d.now.UTC().Truncate(time.Hour)
		if period == "d" {
			last = today(d)
		}
		first := last.Add(-step * time.Duration(n-1))
		rows, err := m.DB.Query(ctx, `SELECT bucket,latency_sum,latency_n FROM uptime_stats WHERE monitor_id=$1 AND period=$2 AND bucket>=$3 ORDER BY bucket`,
			mon.ID, period, first)
		if err != nil {
			return err
		}
		byBucket := map[int64]float64{}
		for rows.Next() {
			var at time.Time
			var sum int64
			var count int
			if err := rows.Scan(&at, &sum, &count); err != nil {
				rows.Close()
				return err
			}
			if count > 0 {
				byBucket[at.UTC().Unix()] = float64(sum) / float64(count)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		points := make([]chartPoint, n)
		for i := range points {
			at := first.Add(step * time.Duration(i))
			avg, ok := byBucket[at.Unix()]
			points[i] = chartPoint{At: at, Avg: avg, OK: ok}
		}
		d.charts[key] = points
	}
	return nil
}

// chartView is what the "chart" template draws.
type chartView struct {
	ID, Name, Range string
	Width, Height   int
	Line, Area      string
	// Dots mark samples with no neighbour to draw a line to, such as a
	// new monitor's first hour.
	Dots           []chartDot
	Label, Summary string
}

// chartDot is one lone sample.
type chartDot struct{ X, Y string }

const (
	chartW = 600
	chartH = 120
)

// drawChart turns response times into SVG paths.
func drawChart(id, name, rng string, points []chartPoint) chartView {
	v := chartView{ID: id, Name: name, Range: rng, Width: chartW, Height: chartH}
	words := map[string]string{"24h": "24 hours", "7d": "7 days", "30d": "30 days", "90d": "90 days"}[rng]
	top, sum, count := 0.0, 0.0, 0
	for _, p := range points {
		if p.OK {
			top = math.Max(top, p.Avg)
			sum += p.Avg
			count++
		}
	}
	if count == 0 {
		v.Summary = "No response times in the last " + words
		v.Label = name + ": " + strings.ToLower(v.Summary)
		return v
	}
	scale := math.Max(top, 1) * 1.1
	step := float64(chartW)
	if len(points) > 1 {
		step = float64(chartW) / float64(len(points)-1)
	}
	var line, area strings.Builder
	open := false
	runStart, lastX := 0.0, 0.0
	runLen := 0
	var lastY float64
	endRun := func() {
		if runLen == 1 {
			v.Dots = append(v.Dots, chartDot{num(lastX), num(lastY)})
		}
		runLen = 0
	}
	closeArea := func() {
		if open {
			fmt.Fprintf(&area, "L%s %dL%s %dZ", num(lastX), chartH, num(runStart), chartH)
		}
	}
	for i, p := range points {
		x := float64(i) * step
		if !p.OK {
			closeArea()
			endRun()
			open = false
			continue
		}
		y := float64(chartH) - p.Avg/scale*float64(chartH)
		if !open {
			fmt.Fprintf(&line, "M%s %s", num(x), num(y))
			fmt.Fprintf(&area, "M%s %dL%s %s", num(x), chartH, num(x), num(y))
			runStart, open = x, true
		} else {
			fmt.Fprintf(&line, "L%s %s", num(x), num(y))
			fmt.Fprintf(&area, "L%s %s", num(x), num(y))
		}
		lastX, lastY = x, y
		runLen++
	}
	closeArea()
	endRun()
	v.Line, v.Area = line.String(), area.String()
	v.Summary = fmt.Sprintf("Average %.0f ms, highest %.0f ms over %s", sum/float64(count), top, words)
	v.Label = name + ": response time over " + words + ", average " + fmt.Sprintf("%.0f ms, highest %.0f ms", sum/float64(count), top)
	return v
}

// slotContext expands one rendering's slots.
type slotContext struct {
	d        *pageData
	v        *statusView
	index    int
	findings []Finding
	charts   int
}

// expandSlots replaces the slots of the page's parsed template and writes
// it out as the page's body.
func expandSlots(d *pageData, v *statusView) (string, error) {
	sc := &slotContext{d: d, v: v}
	if err := sc.expand(d.layout); err != nil {
		return "", err
	}
	d.findings = append(d.findings, sc.findings...)
	var b bytes.Buffer
	for c := d.layout.FirstChild; c != nil; c = c.NextSibling {
		if err := html.Render(&b, c); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

func (sc *slotContext) expand(n *html.Node) error {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if isSlot(c) {
			p := position{}
			if sc.index < len(sc.d.slotPos) {
				p = sc.d.slotPos[sc.index]
			}
			sc.index++
			if err := sc.expand(c); err != nil {
				return err
			}
			out, err := sc.slot(c, p)
			if err != nil {
				return err
			}
			if out != "" {
				n.InsertBefore(&html.Node{Type: html.RawNode, Data: out}, c)
			}
			// What the author put inside a slot stays, after it (a slot
			// written <wmi-logo/> holds what follows it).
			for k := c.FirstChild; k != nil; {
				kn := k.NextSibling
				c.RemoveChild(k)
				n.InsertBefore(k, c)
				k = kn
			}
			n.RemoveChild(c)
		} else if c.Type == html.ElementNode {
			if err := sc.expand(c); err != nil {
				return err
			}
		}
		c = next
	}
	return nil
}

func (sc *slotContext) add(p position, format string, args ...any) {
	if len(sc.findings) < 200 {
		sc.findings = append(sc.findings, Finding{Kind: "slot", Message: fmt.Sprintf(format, args...), Line: p.line, Column: p.col})
	}
}

func execute(name string, data any) (string, error) {
	var b bytes.Buffer
	if err := pageTemplate.ExecuteTemplate(&b, name, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

func viewOptsOf(a map[string]string) viewOpts {
	o := defaultViewOpts
	if v, err := strconv.Atoi(a["bars"]); err == nil {
		o.Bars = v
	}
	if v, err := strconv.Atoi(a["days"]); err == nil {
		o.Days = v
	}
	if a["uptime"] != "" {
		o.Uptime = a["uptime"]
	}
	return o
}

// slot renders one slot, or nothing with a finding.
func (sc *slotContext) slot(n *html.Node, p position) (string, error) {
	tag := "<" + n.Data + ">"
	spec := slotSpec(n.Data)
	if spec == nil {
		sc.add(p, "Unknown slot %s%s renders nothing; the Reference lists the slots", clipAttr(tag), lineText(p))
		return "", nil
	}
	a := attrMap(n)
	for k, v := range a {
		at := spec.attribute(k)
		if at == nil {
			sc.add(p, "%s%s renders nothing: it does not take %s", tag, lineText(p), k)
			return "", nil
		}
		if !at.valid(v) {
			sc.add(p, "%s%s renders nothing: %s=%s is not allowed (%s)", tag, lineText(p), k, clipURL(v), at.Values)
			return "", nil
		}
	}
	if len(spec.required) > 0 {
		given := false
		for _, r := range spec.required {
			if _, ok := a[r]; ok {
				given = true
			}
		}
		if !given {
			sc.add(p, "%s%s renders nothing: it needs %s", tag, lineText(p), strings.Join(spec.required, " or "))
			return "", nil
		}
	}
	d, v := sc.d, sc.v
	monitor := func(ref string) (PageMonitor, Monitor, bool) {
		pm, mon, ok := resolveMonitor(d, ref)
		if !ok {
			sc.add(p, "%s%s renders nothing: no monitor %s is on this page", tag, lineText(p), clipURL(ref))
		}
		return pm, mon, ok
	}
	switch n.Data {
	case "wmi-overall":
		return execute("overall", v)
	case "wmi-groups":
		gv := *v
		gv.Groups, _ = buildGroups(d, viewOptsOf(a))
		return execute("groups", &gv)
	case "wmi-group":
		for _, g := range d.page.Groups {
			if strings.EqualFold(strings.TrimSpace(g.Name), strings.TrimSpace(a["name"])) {
				return execute("group", buildGroup(d, g, viewOptsOf(a)))
			}
		}
		sc.add(p, "%s%s renders nothing: no group %s is on this page", tag, lineText(p), clipURL(a["name"]))
		return "", nil
	case "wmi-monitor":
		ref := a["id"]
		if ref == "" {
			ref = a["name"]
		}
		pm, mon, ok := monitor(ref)
		if !ok {
			return "", nil
		}
		return execute("monitor-single", buildMonitor(d, pm, mon, viewOptsOf(a)))
	case "wmi-uptime", "wmi-status", "wmi-response":
		pm, mon, ok := monitor(a["monitor"])
		if !ok {
			return "", nil
		}
		o := defaultViewOpts
		o.Bars, o.Days = 0, 0
		if r := a["range"]; r != "" {
			o.Uptime = r
		}
		mv := buildMonitor(d, pm, mon, o)
		return execute(map[string]string{"wmi-uptime": "monitor-uptime", "wmi-status": "monitor-status", "wmi-response": "monitor-response"}[n.Data], mv)
	case "wmi-chart":
		pm, mon, ok := monitor(a["monitor"])
		if !ok {
			return "", nil
		}
		sc.charts++
		if sc.charts > maxCharts {
			sc.add(p, "%s%s renders nothing: a page draws at most %d charts", tag, lineText(p), maxCharts)
			return "", nil
		}
		rng := a["range"]
		if rng == "" {
			rng = "24h"
		}
		return execute("chart", drawChart(mon.ID, shownName(pm, mon), rng, d.charts[chartKey(mon.ID, rng)]))
	case "wmi-incidents":
		iv := *v
		limit := 0
		if l, err := strconv.Atoi(a["limit"]); err == nil {
			limit = l
		}
		cut := func(list []incidentView) []incidentView {
			if limit > 0 && len(list) > limit {
				return list[:limit]
			}
			return list
		}
		var out string
		var err error
		switch a["state"] {
		case "resolved":
			iv.Past = cut(iv.Past)
			out, err = execute("past-incidents", &iv)
		case "all":
			iv.Open = cut(iv.Open)
			iv.Past = cut(iv.Past)
			var open, past string
			if open, err = execute("incidents", &iv); err == nil {
				past, err = execute("past-incidents", &iv)
			}
			out = open + past
		default:
			iv.Open = cut(iv.Open)
			out, err = execute("incidents", &iv)
		}
		return out, err
	case "wmi-maintenance":
		return execute("maintenance", v)
	case "wmi-slos":
		return execute("slos", v)
	case "wmi-text":
		return execute(map[string]string{"title": "title-text", "description": "description", "footer": "footer-text"}[a["field"]], v)
	case "wmi-logo":
		return execute("logo", v)
	case "wmi-updated":
		return execute("updated-at", v)
	case "wmi-powered-by":
		return execute("powered-by", v)
	case "wmi-feed-links":
		return execute("feed-links", v)
	}
	return "", nil
}
