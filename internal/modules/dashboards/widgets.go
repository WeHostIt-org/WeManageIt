package dashboards

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Spec describes one kind of widget: what it shows, the sizes it takes on
// the grid, the lowest role that may use it, how its configuration is
// checked and which API reads give it its data.
type Spec struct {
	Type        string `json:"type"`
	Category    string `json:"category"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// MinW and MinH are the smallest size in columns (of 12) and rows; W
	// and H the size it is added at.
	MinW int `json:"minW"`
	MinH int `json:"minH"`
	W    int `json:"w"`
	H    int `json:"h"`
	// Role is the lowest role that may add the widget: viewer, operator or
	// admin. The data is still read with the viewer's own access.
	Role string `json:"role"`
	// Container widgets hold other widgets.
	Container bool `json:"container,omitempty"`
	// Panel widgets (obs.*) keep a Grafana-shaped panel model and fetch
	// their data from the observability query API in the browser.
	Panel bool `json:"panel,omitempty"`
	// maxConfig limits the settings' size in bytes (0: no own limit).
	maxConfig int
	// needs are the modules beyond the platform whose data the widget
	// reads; an edition without one of them leaves the widget out.
	needs []string
	check func(c config) error
	keys  func(c config) []string
}

// Categories in the order the widget picker shows them.
var Categories = []string{"Overview and attention", "Servers and hosts", "Status", "Alerts", "Services and shortcuts", "Information and personal", "Layout"}

// config is a widget's settings as JSON values.
type config map[string]any

var (
	widgetID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	uuidish    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	tagPattern = regexp.MustCompile(`^[^\x00-\x1f]{1,64}$`)
)

// allow refuses settings the widget does not know.
func (c config) allow(keys ...string) error {
	for k := range c {
		if !slices.Contains(keys, k) {
			return fmt.Errorf("unknown setting %q", k)
		}
	}
	return nil
}

func (c config) text(key string, max int) (string, error) {
	v, ok := c[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be text", key)
	}
	if utf8.RuneCountInString(s) > max {
		return "", fmt.Errorf("%s holds up to %d characters", key, max)
	}
	return s, nil
}

func (c config) number(key string, min, max, fallback int) (int, error) {
	v, ok := c[key]
	if !ok || v == nil {
		return fallback, nil
	}
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) || int(f) < min || int(f) > max {
		return 0, fmt.Errorf("%s must be a whole number from %d to %d", key, min, max)
	}
	return int(f), nil
}

func (c config) flag(key string) error {
	if v, ok := c[key]; ok && v != nil {
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("%s must be true or false", key)
		}
	}
	return nil
}

func (c config) list(key string, max int) ([]string, error) {
	v, ok := c[key]
	if !ok || v == nil {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok || len(items) > max {
		return nil, fmt.Errorf("%s must be a list of up to %d entries", key, max)
	}
	out := []string{}
	for _, it := range items {
		s, ok := it.(string)
		if !ok {
			return nil, fmt.Errorf("%s must be a list of text", key)
		}
		out = append(out, s)
	}
	return out, nil
}

// oneOf checks a list setting against the values it may hold.
func (c config) oneOf(key string, values ...string) ([]string, error) {
	got, err := c.list(key, len(values))
	if err != nil {
		return nil, err
	}
	for _, v := range got {
		if !slices.Contains(values, v) {
			return nil, fmt.Errorf("%s may hold %s", key, strings.Join(values, ", "))
		}
	}
	return got, nil
}

func (c config) choice(key string, values ...string) (string, error) {
	s, err := c.text(key, 40)
	if err != nil {
		return "", err
	}
	if s != "" && !slices.Contains(values, s) {
		return "", fmt.Errorf("%s is one of %s", key, strings.Join(values, ", "))
	}
	return s, nil
}

// limit checks the common row limit.
func limit(c config, max, fallback int) (int, error) { return c.number("limit", 1, max, fallback) }

func checkAll(checks ...error) error { return errors.Join(checks...) }

func ignore[T any](_ T, err error) error { return err }

// linkURL accepts http(s) addresses without credentials.
func linkURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%q is not an http:// or https:// address", raw)
	}
	if u.User != nil {
		return errors.New("addresses may not contain a user name or password")
	}
	if len(raw) > 2000 {
		return errors.New("addresses hold up to 2000 characters")
	}
	return nil
}

func noKeys(config) []string { return nil }

func fixed(paths ...string) func(config) []string {
	return func(config) []string { return paths }
}

// specs is the widget catalog. Each widget's data comes from existing API
// reads, run as the viewer (see data.go).
var specs = []Spec{
	{Type: "estate-summary", Category: "Overview and attention", Name: "Estate Summary",
		Description: "Servers, alerts, image updates and, for administrators, executions, schedules, certificates and backups, in one strip",
		MinW:        3, MinH: 3, W: 12, H: 5, Role: "viewer",
		check: func(c config) error {
			return checkAll(c.allow("cells"), ignore(c.oneOf("cells", "environments", "servers", "alerts", "updates", "attention", "executions", "automation", "schedules", "certificates", "backups")))
		},
		keys: fixed("/api/summary", "/api/attention")},
	{Type: "attention", Category: "Overview and attention", Name: "Needs Attention",
		Description: "The operations queue: alerts, approvals, vulnerabilities and, for administrators, failed executions and expiring certificates, critical first",
		MinW:        4, MinH: 5, W: 6, H: 10, Role: "viewer",
		check: func(c config) error {
			return checkAll(c.allow("limit", "level"), ignore(limit(c, 50, 12)), ignore(c.choice("level", "warning", "critical")))
		},
		keys: fixed("/api/attention")},
	{Type: "verdict", Category: "Overview and attention", Name: "Verdict",
		Description: "One sentence on the state of everything you can see, with what is wrong first",
		MinW:        3, MinH: 2, W: 12, H: 2, Role: "viewer",
		check: func(c config) error { return c.allow() },
		keys:  fixed("/api/summary", "/api/attention", "/api/uptime/overview"), needs: []string{"uptime"}},
	{Type: "recent", Category: "Overview and attention", Name: "Continue Working",
		Description: "Pages and resources you opened recently in this browser",
		MinW:        3, MinH: 4, W: 6, H: 8, Role: "viewer",
		check: func(c config) error { return checkAll(c.allow("limit"), ignore(limit(c, 20, 6))) },
		keys:  noKeys},
	{Type: "approvals", Category: "Overview and attention", Name: "My Approvals",
		Description: "Approvals waiting for an answer, with Approve and Reject where you may respond",
		MinW:        4, MinH: 4, W: 6, H: 6, Role: "viewer",
		check: func(c config) error {
			return checkAll(c.allow("limit", "mine"), ignore(limit(c, 50, 8)), c.flag("mine"))
		},
		keys: fixed("/api/approvals"), needs: []string{"approvals"}},
	{Type: "delivery", Category: "Overview and attention", Name: "Delivery Metrics",
		Description: "Deployment frequency, lead time, change failure rate and time to restore over a period, against the one before",
		MinW:        4, MinH: 3, W: 12, H: 4, Role: "viewer",
		check: func(c config) error {
			_, err := c.number("days", 1, 365, 30)
			return checkAll(c.allow("days"), err)
		},
		keys: func(c config) []string {
			n, _ := c.number("days", 1, 365, 30)
			return []string{"/api/delivery-metrics?days=" + strconv.Itoa(n)}
		}, needs: []string{"deliverymetrics"}},
	{Type: "ai-usage", Category: "Overview and attention", Name: "AI Usage and Spending",
		Description: "What your own AI use cost this month, against your limit, and the models it went to",
		MinW:        3, MinH: 4, W: 4, H: 7, Role: "viewer",
		check: func(c config) error { return checkAll(c.allow("limit"), ignore(limit(c, 10, 3))) },
		keys:  fixed("/api/ai/me"), needs: []string{"ai"}},
	{Type: "costs", Category: "Overview and attention", Name: "Costs",
		Description: "This month's spend, the forecast, last month and budgets, with the Servers that cost most",
		MinW:        4, MinH: 4, W: 6, H: 7, Role: "admin",
		check: func(c config) error { return checkAll(c.allow("limit"), ignore(limit(c, 10, 3))) },
		keys:  fixed("/api/costs/summary"), needs: []string{"costs"}},
	{Type: "work", Category: "Overview and attention", Name: "My Work",
		Description: "Open issues assigned to you, by priority, with their status and due date",
		MinW:        3, MinH: 4, W: 4, H: 7, Role: "viewer",
		check: func(c config) error { return checkAll(c.allow("limit"), ignore(limit(c, 50, 6))) },
		keys:  fixed("/api/work/my-work"), needs: []string{"work"}},
	{Type: "flow-runs", Category: "Overview and attention", Name: "Flow Runs",
		Description: "The newest runs of your Flows, or only the failed ones",
		MinW:        4, MinH: 4, W: 6, H: 7, Role: "admin",
		check: func(c config) error {
			return checkAll(c.allow("limit", "failed"), ignore(limit(c, 50, 6)), c.flag("failed"))
		},
		keys: func(c config) []string {
			if failed, _ := c["failed"].(bool); failed {
				return []string{"/api/jobs?kind=flow.run&state=failed"}
			}
			return []string{"/api/jobs?kind=flow.run"}
		}, needs: []string{"flows"}},
	{Type: "schedules", Category: "Overview and attention", Name: "Upcoming Schedules",
		Description: "What runs next, over the hours you choose",
		MinW:        3, MinH: 4, W: 4, H: 7, Role: "admin",
		check: func(c config) error {
			return checkAll(c.allow("limit", "hours"), ignore(limit(c, 50, 6)), ignore(c.number("hours", 1, 168, 24)))
		},
		keys: func(c config) []string {
			n, _ := c.number("hours", 1, 168, 24)
			return []string{"/api/schedules/timeline?hours=" + strconv.Itoa(n)}
		}},
	{Type: "webanalytics", Category: "Information and personal", Name: "Web Analytics",
		Description: "Visitors, visits, page views, bounce rate and visit duration of one of your websites, against the period before",
		MinW:        4, MinH: 3, W: 12, H: 4, Role: "viewer",
		check: func(c config) error {
			site, err := c.text("site", 36)
			if site != "" && !uuidish.MatchString(site) {
				err = errors.Join(err, errors.New("site must be a site's ID"))
			}
			return checkAll(c.allow("site", "days"), err, ignore(c.number("days", 1, 365, 30)))
		},
		keys: func(c config) []string {
			site, _ := c.text("site", 36)
			if site == "" {
				return nil
			}
			n, _ := c.number("days", 1, 365, 30)
			return []string{"/api/web-analytics/sites/" + site + "/report?days=" + strconv.Itoa(n)}
		}, needs: []string{"webanalytics"}},
	{Type: "errors", Category: "Alerts", Name: "Latest Errors",
		Description: "Unresolved errors of your applications, the latest first, with how often each happened",
		MinW:        4, MinH: 5, W: 6, H: 8, Role: "viewer",
		check: func(c config) error {
			project, err := c.text("project", 36)
			if project != "" && !uuidish.MatchString(project) {
				err = errors.Join(err, errors.New("project must be a project's ID"))
			}
			return checkAll(c.allow("project", "sort", "limit"), err, ignore(c.choice("sort", "last", "first", "events")), ignore(limit(c, 50, 10)))
		},
		keys: func(c config) []string {
			n, _ := limit(c, 50, 10)
			q := url.Values{"limit": {strconv.Itoa(n)}}
			for _, k := range []string{"project", "sort"} {
				if v, _ := c.text(k, 36); v != "" {
					q.Set(k, v)
				}
			}
			return []string{"/api/errors/issues?" + q.Encode()}
		}, needs: []string{"errortracking"}},
	{Type: "estate-health", Category: "Servers and hosts", Name: "Estate Health",
		Description: "Your environments: whether each answers and how many of its workloads run",
		MinW:        4, MinH: 4, W: 8, H: 7, Role: "viewer",
		check: func(c config) error {
			return checkAll(c.allow("limit", "problems"), ignore(limit(c, 100, 50)), c.flag("problems"))
		},
		keys: fixed("/api/environments"), needs: []string{"environments", "containers"}},
	{Type: "backups", Category: "Servers and hosts", Name: "Backups",
		Description: "Backup policies with their last and next run, failed ones first",
		MinW:        4, MinH: 4, W: 6, H: 7, Role: "admin",
		check: func(c config) error {
			return checkAll(c.allow("limit", "problems"), ignore(limit(c, 50, 8)), c.flag("problems"))
		},
		keys: fixed("/api/backup-policies"), needs: []string{"backuppolicies"}},
	{Type: "servers", Category: "Servers and hosts", Name: "Servers",
		Description: "Every server you can see with its state, last check-in and CPU, memory and disk use",
		MinW:        4, MinH: 5, W: 12, H: 8, Role: "viewer",
		check: func(c config) error {
			tags, err := c.list("tags", 20)
			for _, t := range tags {
				if !tagPattern.MatchString(t) {
					err = errors.Join(err, errors.New("tags hold up to 64 characters each"))
				}
			}
			return checkAll(c.allow("tags", "problems", "limit"), err, c.flag("problems"), ignore(limit(c, 200, 50)))
		},
		keys: fixed("/api/environments", "/api/monitoring", "/api/agents"), needs: []string{"environments", "monitoring", "agents"}},
	{Type: "alerts", Category: "Alerts", Name: "Open Alerts",
		Description: "Open alerts with their level, resource and age",
		MinW:        4, MinH: 5, W: 6, H: 8, Role: "viewer",
		check: func(c config) error {
			return checkAll(c.allow("limit", "levels"), ignore(limit(c, 200, 25)), ignore(c.oneOf("levels", "info", "warning", "critical")))
		},
		keys: func(c config) []string {
			n, _ := limit(c, 200, 25)
			return []string{"/api/alerts?state=open&limit=" + strconv.Itoa(n)}
		}},
	{Type: "incidents", Category: "Alerts", Name: "Open Incidents",
		Description: "Open incidents, newest first, and who is on call now",
		MinW:        3, MinH: 4, W: 6, H: 7, Role: "viewer",
		check: func(c config) error {
			return checkAll(c.allow("limit", "onCall"), ignore(limit(c, 50, 6)), c.flag("onCall"))
		},
		keys: func(c config) []string {
			n, _ := limit(c, 50, 6)
			out := []string{"/api/incidents?state=open&limit=" + strconv.Itoa(n)}
			if on, ok := c["onCall"].(bool); on || !ok {
				out = append(out, "/api/oncall/schedules")
			}
			return out
		}, needs: []string{"incidents"}},
	{Type: "readiness", Category: "Status", Name: "Readiness",
		Description: "Services with their readiness score and level, the least ready first",
		MinW:        4, MinH: 4, W: 6, H: 8, Role: "viewer",
		check: func(c config) error {
			owner, err := c.text("owner", 36)
			if owner != "" && owner != "none" && !uuidish.MatchString(owner) {
				err = errors.Join(err, errors.New("owner must be a team's ID or none"))
			}
			return checkAll(c.allow("owner", "tier", "below", "limit"), err, ignore(c.choice("tier", "", "0", "1", "2", "3", "4")), c.flag("below"), ignore(limit(c, 100, 10)))
		},
		keys: func(c config) []string {
			q := url.Values{}
			for _, k := range []string{"owner", "tier"} {
				if v, _ := c.text(k, 36); v != "" {
					q.Set(k, v)
				}
			}
			if on, _ := c["below"].(bool); on {
				q.Set("below", "1")
			}
			path := "/api/readiness/services"
			if len(q) > 0 {
				path += "?" + q.Encode()
			}
			return []string{path}
		}, needs: []string{"readiness"}},
	{Type: "slos", Category: "Status", Name: "Error Budgets",
		Description: "Service level objectives with their target, result and the error budget left",
		MinW:        4, MinH: 4, W: 6, H: 8, Role: "viewer",
		check: func(c config) error {
			service, err := c.text("service", 36)
			if service != "" && !uuidish.MatchString(service) {
				err = errors.Join(err, errors.New("service must be an inventory service's ID"))
			}
			return checkAll(c.allow("service", "states", "limit"), err, ignore(c.oneOf("states", "healthy", "low", "exhausted", "unknown")), ignore(limit(c, 100, 10)))
		},
		keys: func(c config) []string {
			path := "/api/observe/slos"
			if service, _ := c.text("service", 36); service != "" {
				path += "?serviceId=" + service
			}
			return []string{path}
		}, needs: []string{"observability"}},
	{Type: "monitors", Category: "Status", Name: "Monitor List",
		Description: "Uptime monitors with their state, recent checks, uptime and response time",
		MinW:        4, MinH: 5, W: 6, H: 10, Role: "viewer",
		check: func(c config) error {
			tag, err := c.text("tag", 36)
			if tag != "" && !uuidish.MatchString(tag) {
				err = errors.Join(err, errors.New("tag must be a tag's ID"))
			}
			return checkAll(c.allow("tag", "states", "limit", "beats"), err, ignore(c.oneOf("states", "up", "down", "pending", "maintenance", "paused", "unknown")),
				ignore(limit(c, 200, 25)), c.flag("beats"))
		},
		keys: func(c config) []string {
			path := "/api/uptime/monitors?recent=1"
			if tag, _ := c.text("tag", 36); tag != "" {
				path += "&tag=" + tag
			}
			return []string{path}
		}, needs: []string{"uptime"}},
	{Type: "clock", Category: "Information and personal", Name: "Clock",
		Description: "The time and date, here or in other time zones",
		MinW:        2, MinH: 2, W: 3, H: 4, Role: "viewer",
		check: func(c config) error {
			zones, err := c.list("zones", 6)
			for _, z := range zones {
				if _, e := time.LoadLocation(z); e != nil || z == "" || z == "Local" {
					err = errors.Join(err, fmt.Errorf("%q is not a time zone such as Europe/Berlin", z))
				}
			}
			return checkAll(c.allow("zones", "hour12", "seconds", "date"), err, c.flag("hour12"), c.flag("seconds"), c.flag("date"))
		},
		keys: noKeys},
	{Type: "markdown", Category: "Information and personal", Name: "Text",
		Description: "Headings, paragraphs, lists and links written in Markdown",
		MinW:        2, MinH: 2, W: 4, H: 4, Role: "viewer",
		check: func(c config) error { return checkAll(c.allow("text"), ignore(c.text("text", 20000))) },
		keys:  noKeys},
	{Type: "notes", Category: "Information and personal", Name: "Notes",
		Description: "Notes in Markdown that you edit in place, without entering edit mode",
		MinW:        3, MinH: 3, W: 4, H: 6, Role: "viewer",
		check: func(c config) error { return checkAll(c.allow("text"), ignore(c.text("text", 20000))) },
		keys:  noKeys},
	{Type: "bookmarks", Category: "Services and shortcuts", Name: "Bookmarks",
		Description: "Links in folders",
		MinW:        2, MinH: 3, W: 4, H: 6, Role: "viewer",
		check: checkBookmarks, keys: noKeys},
	{Type: "heading", Category: "Layout", Name: "Section Heading",
		Description: "A heading, and an optional note, that divides a dashboard into sections",
		MinW:        2, MinH: 1, W: 12, H: 1, Role: "viewer",
		check: func(c config) error {
			return checkAll(c.allow("text", "note", "level"), ignore(c.text("text", 120)), ignore(c.text("note", 240)), ignore(c.number("level", 2, 3, 2)))
		},
		keys: noKeys},
	{Type: "group", Category: "Layout", Name: "Group",
		Description: "Several widgets in one box, behind tabs or one above another",
		MinW:        4, MinH: 5, W: 6, H: 8, Role: "viewer", Container: true,
		check: func(c config) error {
			return checkAll(c.allow("mode", "children"), ignore(c.choice("mode", "tabs", "stack")))
		},
		keys: noKeys},
}

func checkBookmarks(c config) error {
	if err := c.allow("folders", "newTab"); err != nil {
		return err
	}
	if err := c.flag("newTab"); err != nil {
		return err
	}
	raw, ok := c["folders"]
	if !ok || raw == nil {
		return nil
	}
	folders, ok := raw.([]any)
	if !ok || len(folders) > 20 {
		return errors.New("folders must be a list of up to 20 folders")
	}
	links := 0
	for _, f := range folders {
		folder, ok := f.(map[string]any)
		if !ok {
			return errors.New("each folder has a name and links")
		}
		fc := config(folder)
		if err := fc.allow("name", "links"); err != nil {
			return err
		}
		if _, err := fc.text("name", 60); err != nil {
			return err
		}
		items, ok := folder["links"].([]any)
		if folder["links"] != nil && !ok {
			return errors.New("a folder's links must be a list")
		}
		for _, l := range items {
			link, ok := l.(map[string]any)
			if !ok {
				return errors.New("each link has a title and an address")
			}
			lc := config(link)
			if err := lc.allow("title", "url", "description"); err != nil {
				return err
			}
			if _, err := lc.text("title", 120); err != nil {
				return err
			}
			if _, err := lc.text("description", 240); err != nil {
				return err
			}
			u, err := lc.text("url", 2000)
			if err != nil {
				return err
			}
			if err := linkURL(u); err != nil {
				return err
			}
			links++
		}
	}
	if links > 200 {
		return errors.New("bookmarks hold up to 200 links")
	}
	return nil
}

// Catalog returns the widgets the role may add.
func Catalog(role string) catalogList {
	out := catalogList{}
	for _, s := range specs {
		if roleRank[role] >= roleRank[s.Role] {
			out = append(out, s)
		}
	}
	return out
}

func spec(kind string) (Spec, bool) {
	for _, s := range specs {
		if s.Type == kind {
			return s, true
		}
	}
	return Spec{}, false
}

var roleRank = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

// Widget is one box on a dashboard.
type Widget struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
	// Config holds the widget's own settings; Style how it looks.
	Config json.RawMessage `json:"config,omitempty"`
	Style  json.RawMessage `json:"style,omitempty"`
}

func (w Widget) settings() (config, error) {
	c := config{}
	if len(w.Config) == 0 || string(w.Config) == "null" {
		return c, nil
	}
	if err := json.Unmarshal(w.Config, &c); err != nil || c == nil {
		return nil, errors.New("settings must be a JSON object")
	}
	return c, nil
}

// children are a group's widgets.
func (w Widget) children() ([]Widget, error) {
	var c struct {
		Children []Widget `json:"children"`
	}
	if len(w.Config) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(w.Config, &c); err != nil {
		return nil, errors.New("a group's children must be a list of widgets")
	}
	return c.Children, nil
}

// checkWidget validates one widget; nested says it sits in a group.
func checkWidget(w *Widget, nested bool) error {
	if !widgetID.MatchString(w.ID) {
		return errors.New("each widget needs its own ID of up to 40 letters, digits, dashes and underscores")
	}
	s, ok := spec(w.Type)
	if !ok {
		return fmt.Errorf("widget %s: there is no widget of type %q", w.ID, w.Type)
	}
	w.Title = strings.TrimSpace(w.Title)
	if utf8.RuneCountInString(w.Title) > 80 {
		return fmt.Errorf("widget %s: titles hold up to 80 characters", w.ID)
	}
	if len(w.Style) > 0 && string(w.Style) != "null" {
		var style map[string]any
		if len(w.Style) > 2048 || json.Unmarshal(w.Style, &style) != nil || style == nil {
			return fmt.Errorf("widget %s: style must be a JSON object of up to 2 KiB", w.ID)
		}
	}
	if s.maxConfig > 0 && len(w.Config) > s.maxConfig {
		return fmt.Errorf("%s (%s): settings hold up to %d KiB", s.Name, w.ID, s.maxConfig>>10)
	}
	c, err := w.settings()
	if err != nil {
		return fmt.Errorf("widget %s: %w", w.ID, err)
	}
	if err := s.check(c); err != nil {
		return fmt.Errorf("%s (%s): %w", s.Name, w.ID, err)
	}
	if s.Container {
		if nested {
			return fmt.Errorf("widget %s: a group cannot hold another group", w.ID)
		}
		kids, err := w.children()
		if err != nil {
			return fmt.Errorf("widget %s: %w", w.ID, err)
		}
		if len(kids) > 8 {
			return fmt.Errorf("widget %s: a group holds up to 8 widgets", w.ID)
		}
		seen := map[string]bool{}
		for i := range kids {
			if seen[kids[i].ID] {
				return fmt.Errorf("widget %s: its widgets need their own IDs", w.ID)
			}
			seen[kids[i].ID] = true
			if err := checkWidget(&kids[i], true); err != nil {
				return err
			}
		}
	}
	return nil
}

// keysOf lists the API reads a widget needs, its group's widgets included.
func keysOf(w Widget) []string {
	s, ok := spec(w.Type)
	if !ok {
		return nil
	}
	c, err := w.settings()
	if err != nil {
		return nil
	}
	out := s.keys(c)
	if s.Container {
		kids, _ := w.children()
		for _, k := range kids {
			for _, key := range keysOf(k) {
				if !slices.Contains(out, key) {
					out = append(out, key)
				}
			}
		}
	}
	return out
}
